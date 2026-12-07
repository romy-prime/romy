package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"romy/internal/config"
	"romy/internal/providers"
)

type routerFake struct {
	mu         sync.Mutex
	response   string
	modelUsed  string
	promptUsed string
	calls      int
	models     []map[string]any
}

func newRouterFakeServer(state *routerFake) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"models": state.models})
	})
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	})
	mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string         `json:"model"`
			Prompt string         `json:"prompt"`
			Format map[string]any `json:"format"`
			Stream bool           `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		state.mu.Lock()
		state.modelUsed, state.promptUsed = body.Model, body.Prompt
		state.calls++
		response := state.response
		state.mu.Unlock()
		if body.Format["type"] != "object" || body.Stream {
			http.Error(w, "router request must be constrained JSON", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"response": response})
	})
	return httptest.NewServer(mux)
}

func newRoutingTestService(t *testing.T, endpoint, routerResponse string) (*Service, *routerFake) {
	t.Helper()
	root := t.TempDir()
	fake := &routerFake{
		response: routerResponse,
		models: []map[string]any{
			{"name": "qwen2.5:0.5b", "model": "qwen2.5:0.5b", "size": int64(400_000_000), "details": map[string]any{"format": "gguf", "family": "qwen2", "parameter_size": "0.5B", "quantization_level": "Q4_K_M"}},
			{"name": "qwen2.5-coder:1.5b", "model": "qwen2.5-coder:1.5b", "size": int64(980_000_000), "details": map[string]any{"format": "gguf", "family": "qwen2", "parameter_size": "1.5B", "quantization_level": "Q4_K_M"}},
		},
	}
	server := newRouterFakeServer(fake)
	t.Cleanup(server.Close)
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	modelPath := filepath.Join(root, "models", "ollama")
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-gpu", Name: "Ollama CUDA", Provider: "ollama", BaseURL: server.URL, Enabled: true, ExecutionTarget: "gpu", TargetVerified: false},
			{ID: "ollama-cpu", Name: "Ollama CPU", Provider: "ollama", BaseURL: server.URL, Enabled: true, ExecutionTarget: "cpu", TargetVerified: false},
		}
		c.ModelStorage.Stores = []config.ProviderModelStore{{ID: "ollama-primary", Provider: "ollama", Label: "Shared Ollama store", Path: modelPath, Enabled: true, Managed: true}}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{
			{BackendID: "ollama-gpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": modelPath}},
			{BackendID: "ollama-cpu", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": modelPath}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service, fake
}

func TestPlanTaskUsesTinyDispatcherAndValidatesRouteAgainstLiveCandidates(t *testing.T) {
	response := `{"intent":"proofread text","summary":"Use the local proofreading capability","steps":[{"capability_id":"text.proofread","backend_id":"ollama-gpu","model":"qwen2.5-coder:1.5b","purpose":"Correct spelling and grammar","rationale":"Installed text model on a reachable endpoint"}],"confidence":0.91}`
	s, fake := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph and preserve its meaning.")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's runtime supervisor has not launched these processes, so it
	// reports "stopped". The successful live provider probe must still make the
	// backend feature available to the read-only dispatcher.
	dispatcherWasReachableWhileStopped := false
	for _, candidate := range plan.Candidates {
		if candidate.BackendID == plan.DispatcherBackendID && candidate.Reachable && candidate.RuntimeState == "stopped" {
			dispatcherWasReachableWhileStopped = true
			break
		}
	}
	if !dispatcherWasReachableWhileStopped {
		t.Fatalf("expected the selected dispatcher to be live-reachable while its supervisor state is stopped: %#v", plan.Candidates)
	}
	if fake.modelUsed != "qwen2.5:0.5b" {
		t.Fatalf("dispatcher should select the installed 0.5B router model, got %q", fake.modelUsed)
	}
	if !strings.Contains(fake.promptUsed, "ollama-gpu") || !strings.Contains(fake.promptUsed, "ollama-cpu") {
		t.Fatalf("dispatcher prompt did not receive all endpoints: %s", fake.promptUsed)
	}
	if plan.DispatcherBackendID != "ollama-cpu" {
		t.Fatalf("tiny router should prefer the CPU execution hint to preserve GPU resources, got %q", plan.DispatcherBackendID)
	}
	if !plan.Feasible || !plan.ReadyToExecute || len(plan.Steps) != 1 || plan.Steps[0].BackendID != "ollama-gpu" {
		t.Fatalf("unexpected validated plan: %#v", plan)
	}
	if !plan.RequiresApproval {
		t.Fatal("route plans must remain approval-gated before execution")
	}
}

func TestPlanTaskCorrectsTinyModelCapabilityMismatchForExplicitProofreading(t *testing.T) {
	// This reproduces the ZN2 result: the tiny model picked the internal image
	// intent classifier for a proofreading request and returned confidence 0.
	response := `{"intent":"Proofread the paragraph","summary":"Correct spelling and grammar","steps":[{"capability_id":"image.intent.classify","backend_id":"ollama-gpu","model":"qwen2.5:0.5b","purpose":"Correct spelling and grammar while preserving meaning"}],"confidence":0}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph, correct spelling and grammar, and preserve the original meaning.")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].CapabilityID != "text.proofread" {
		t.Fatalf("Core should correct the explicit proofreading capability, got %#v", plan.Steps)
	}
	if plan.Confidence < 0.80 {
		t.Fatalf("explicit intent match should not inherit zero tiny-model confidence, got %.2f", plan.Confidence)
	}
	if !plan.Feasible || !plan.ReadyToExecute || len(plan.ValidationErrors) != 0 {
		t.Fatalf("corrected, valid proofreading route should be feasible: %#v", plan)
	}
	if !plan.RequiresApproval {
		t.Fatal("corrected route must remain approval-gated")
	}
}

func TestPlanTaskRecoversFromMalformedTinyModelJSONForExplicitProofreading(t *testing.T) {
	// Simulate the live ZN2 failure: the 0.5B router stops before completing
	// its JSON object on both the full and compact prompts.
	s, fake := newRoutingTestService(t, "", `{"intent":"proofread","steps":[`)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph and preserve its meaning.")
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("expected one compact model retry before fallback, got %d generation calls", fake.calls)
	}
	if !strings.Contains(fake.promptUsed, "fixed_capability_id") {
		t.Fatalf("second attempt should use compact endpoint-selection prompt, got %s", fake.promptUsed)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].CapabilityID != "text.proofread" {
		t.Fatalf("fallback should retain the explicit proofreading capability: %#v", plan.Steps)
	}
	if !plan.Feasible || !plan.ReadyToExecute || !plan.RequiresApproval {
		t.Fatalf("safe explicit fallback should be feasible but remain approval-gated: %#v", plan)
	}
	if plan.Confidence != 0.65 {
		t.Fatalf("fallback confidence should be conservative and explicit, got %.2f", plan.Confidence)
	}
	foundFallbackWarning := false
	for _, warning := range plan.Warnings {
		if strings.Contains(warning, "deterministic resource ranking") {
			foundFallbackWarning = true
		}
	}
	if !foundFallbackWarning {
		t.Fatalf("fallback source must be disclosed in plan warnings: %#v", plan.Warnings)
	}
}

func TestPlanTaskFailsClosedOnMalformedTinyModelJSONForAmbiguousTask(t *testing.T) {
	s, fake := newRoutingTestService(t, "", `{"intent":"unclear","steps":[`)
	if _, err := s.PlanTask(context.Background(), "Do something useful with this machine."); err == nil || !strings.Contains(err.Error(), "invalid plan JSON") {
		t.Fatalf("ambiguous task must fail closed rather than invent a route, got %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("ambiguous task should not use explicit-intent retry or fallback, got %d calls", fake.calls)
	}
}

func TestPlanTaskDropsParaphraseClarificationAndSelectsOneEndpointForAtomicTask(t *testing.T) {
	response := `{"intent":"proofread","summary":"Proofread the paragraph","steps":[{"capability_id":"text.proofread","backend_id":"ollama-gpu","model":"qwen2.5-coder:1.5b","purpose":"Proofread the text"},{"capability_id":"text.proofread","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Proofread the text"}],"clarification":"The task is to proofread the paragraph and preserve its meaning.","confidence":1.0}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph, correct spelling and grammar, and preserve its original meaning.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Clarification != "" {
		t.Fatalf("declarative paraphrase must not block an explicit task, got clarification %q", plan.Clarification)
	}
	if len(plan.Steps) != 1 {
		t.Fatalf("atomic proofreading task must resolve to one endpoint, got %d steps: %#v", len(plan.Steps), plan.Steps)
	}
	if plan.Steps[0].CapabilityID != "text.proofread" {
		t.Fatalf("capability = %q, want text.proofread", plan.Steps[0].CapabilityID)
	}
	if plan.Steps[0].BackendID != "ollama-cpu" || plan.Steps[0].Model != "qwen2.5:0.5b" {
		t.Fatalf("resource-ranked route = %#v, want lowest-load CPU endpoint and tiny model", plan.Steps[0])
	}
	if !plan.Feasible || !plan.ReadyToExecute || !plan.RequiresApproval {
		t.Fatalf("normalized explicit plan should be feasible and approval-gated: %#v", plan)
	}
	if !strings.Contains(strings.Join(plan.Warnings, " "), "normalized the explicit task plan") {
		t.Fatalf("expected explicit normalization warning, got %#v", plan.Warnings)
	}
}

func TestPlanTaskDropsUnrequestedCapabilityAndGenericPipelineQuestion(t *testing.T) {
	response := `{"intent":"proofread","summary":"Proofread the supplied paragraph","steps":[{"capability_id":"text.proofread","backend_id":"ollama-gpu","model":"qwen2.5-coder:1.5b","purpose":"Correct spelling and grammar"},{"capability_id":"image.intent.classify","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Classify image-generation intent"}],"clarification":"The user wants to proofread the paragraph and preserve its original meaning. Can you suggest a pipeline that meets these requirements?","confidence":0.9}`
	s, _ := newRoutingTestService(t, "", response)
	task := "Proofread this paragraph, correct spelling and grammar, and preserve its original meaning: Romy should choose the best available model and runtime for each task."
	plan, err := s.PlanTask(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Clarification != "" {
		t.Fatalf("generic dispatcher pipeline request must not block an explicit task: %q", plan.Clarification)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].CapabilityID != "text.proofread" {
		t.Fatalf("explicit atomic proofreading task must retain only its requested capability: %#v", plan.Steps)
	}
	if !plan.Feasible || !plan.ReadyToExecute || !plan.RequiresApproval {
		t.Fatalf("normalized proofreading plan should be feasible and approval-gated: %#v", plan)
	}
}

func TestPlanTaskPreservesDistinctExplicitCapabilities(t *testing.T) {
	response := `{"intent":"research extraction and synthesis","summary":"Extract source facts and synthesize them","steps":[{"capability_id":"research.extract","backend_id":"ollama-gpu","model":"qwen2.5-coder:1.5b","purpose":"Extract key facts from the PDF"},{"capability_id":"research.synthesize","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Synthesize the extracted findings"}],"confidence":0.9}`
	s, _ := newRoutingTestService(t, "", response)
	task := "Extract the key facts from this PDF and synthesize the findings into a final answer."
	plan, err := s.PlanTask(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 2 || plan.Steps[0].CapabilityID != "research.extract" || plan.Steps[1].CapabilityID != "research.synthesize" {
		t.Fatalf("distinct explicitly requested capabilities must remain in pipeline order: %#v", plan.Steps)
	}
	if !plan.Feasible || !plan.ReadyToExecute || !plan.RequiresApproval {
		t.Fatalf("explicit multi-capability plan should remain feasible and approval-gated: %#v", plan)
	}
}

func TestPlanTaskPreservesActualClarificationQuestion(t *testing.T) {
	response := `{"intent":"proofread","summary":"Proofread text","steps":[{"capability_id":"text.proofread","backend_id":"ollama-cpu","model":"qwen2.5:0.5b"}],"clarification":"Should I use US or UK spelling?","confidence":0.9}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph and preserve its meaning.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Clarification != "Should I use US or UK spelling?" || plan.Feasible {
		t.Fatalf("a real clarification question must remain approval-blocking: %#v", plan)
	}
}

func TestPlanTaskDropsGenericModelFeasibilityClarification(t *testing.T) {
	response := `{"intent":"proofread","summary":"Proofread the given sentence","steps":[{"capability_id":"text.proofread","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Proofread text"}],"clarification":"The user wants to proofread the given sentence and ensure its meaning is preserved. Is it possible to use the model to achieve this?","confidence":0.9}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread the given sentence and ensure its meaning is preserved.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Clarification != "" {
		t.Fatalf("generic model-feasibility question must not block an explicit proofreading task: %q", plan.Clarification)
	}
	if !plan.Feasible || !plan.ReadyToExecute || !plan.RequiresApproval {
		t.Fatalf("explicit proofreading plan should be feasible and approval-gated after dropping generic feasibility question: %#v", plan)
	}
}

func TestPlanTaskGroundsConfidenceWhenTinyModelChoosesExplicitCapabilityCorrectly(t *testing.T) {
	response := `{"intent":"proofread text","summary":"Correct grammar","steps":[{"capability_id":"text.proofread","backend_id":"ollama-gpu","model":"qwen2.5:0.5b","purpose":"Proofread text","rationale":"Installed model"}],"confidence":0}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Confidence < 0.80 || !plan.Feasible {
		t.Fatalf("explicit capability match must not inherit zero tiny-model confidence: %#v", plan)
	}
}

func TestExplicitCapabilityResolverDoesNotTreatImageIntentAsProofreading(t *testing.T) {
	if got := explicitCapabilityForTask("Classify whether this prompt expresses image-generation intent"); got != "image.intent.classify" {
		t.Fatalf("expected image.intent.classify rather than a proofreading rewrite, got %q", got)
	}
	if got := explicitCapabilitiesForTask("Proofread this description and classify whether the prompt expresses image-generation intent"); len(got) != 2 || got[0] != "text.proofread" || got[1] != "image.intent.classify" {
		t.Fatalf("both explicitly requested capabilities should be grounded in task wording, got %#v", got)
	}
	if got := explicitCapabilityForTask("Extract the key facts from this PDF"); got != "research.extract" {
		t.Fatalf("expected research.extract, got %q", got)
	}
	if got := explicitCapabilityForTask("Synthesize these research notes into a conclusion"); got != "research.synthesize" {
		t.Fatalf("expected research.synthesize, got %q", got)
	}
}

func TestPlanTaskRejectsIncompleteExplicitMultiCapabilityProposal(t *testing.T) {
	response := `{"intent":"research extraction","summary":"Extract key facts","steps":[{"capability_id":"research.extract","backend_id":"ollama-gpu","model":"qwen2.5-coder:1.5b","purpose":"Extract key facts from the PDF"}],"confidence":0.9}`
	s, _ := newRoutingTestService(t, "", response)
	task := "Extract the key facts from this PDF and synthesize the findings into a final answer."
	plan, err := s.PlanTask(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Feasible || plan.ReadyToExecute {
		t.Fatalf("dispatcher must not mark an incomplete explicit multi-capability task feasible: %#v", plan)
	}
	if !strings.Contains(strings.Join(plan.ValidationErrors, " "), "research.synthesize") {
		t.Fatalf("validation should identify the omitted explicit synthesis step: %#v", plan.ValidationErrors)
	}
}

func TestPlanTaskRejectsInventedBackendAndModel(t *testing.T) {
	response := `{"intent":"proofread text","steps":[{"capability_id":"text.proofread","backend_id":"ollama-nonexistent","model":"made-up-model"}],"confidence":0.99}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Proofread this paragraph.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Feasible || plan.ReadyToExecute || len(plan.ValidationErrors) == 0 {
		t.Fatalf("invented endpoint must be rejected by deterministic validation: %#v", plan)
	}
}

func TestPlanTaskReportsMissingComfyUIIntegrationInsteadOfRoutingToTextModel(t *testing.T) {
	response := `{"intent":"image generation","summary":"ComfyUI is required","steps":[],"missing_integrations":["ComfyUI image-generation adapter"],"confidence":0.97}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Generate a cinematic image of a mountain observatory.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Feasible || plan.ReadyToExecute || len(plan.Steps) != 0 || len(plan.MissingIntegrations) != 1 {
		t.Fatalf("unsupported integration should be reported, not invented: %#v", plan)
	}
}

func TestPlanTaskRejectsImageIntentClassifierForImageGenerationRequest(t *testing.T) {
	// The live small model sometimes ignores the prompt rule and proposes the
	// text-only intent classifier as if it could generate an image.
	response := `{"intent":"image generation","summary":"Generate the requested image","steps":[{"capability_id":"image.intent.classify","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Generate a cinematic image"}],"confidence":0.9}`
	s, fake := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Generate a cinematic image of a mountain observatory at night.")
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 0 {
		t.Fatalf("known-unavailable image generation should be resolved without invoking the text dispatcher; calls=%d", fake.calls)
	}
	if len(plan.Steps) != 0 {
		t.Fatalf("text-only image intent classifier must not be used as an image generator: %#v", plan.Steps)
	}
	if !containsAnyPhrase(strings.ToLower(strings.Join(plan.MissingIntegrations, " ")), "comfyui image-generation adapter") {
		t.Fatalf("image generation must report its missing ComfyUI integration: %#v", plan.MissingIntegrations)
	}
	if plan.Feasible || plan.ReadyToExecute || plan.Clarification != "" {
		t.Fatalf("unsupported image generation must be clearly unavailable, not executable or clarification-blocked: %#v", plan)
	}
	if !containsAnyPhrase(strings.ToLower(strings.Join(plan.Warnings, " ")), "rejected image.intent.classify") {
		t.Fatalf("Core should disclose rejection of the classifier substitution: %#v", plan.Warnings)
	}
}

func TestPlanTaskKeepsExplicitImageIntentClassificationAvailable(t *testing.T) {
	response := `{"intent":"image intent classification","summary":"Classify the prompt intent","steps":[{"capability_id":"image.intent.classify","backend_id":"ollama-cpu","model":"qwen2.5:0.5b","purpose":"Determine whether image generation is requested"}],"clarification":"The task is ambiguous, and we need to clarify the intent of the prompt. Can you provide more details about the prompt?","confidence":0.95}`
	s, _ := newRoutingTestService(t, "", response)
	plan, err := s.PlanTask(context.Background(), "Classify whether this prompt expresses image-generation intent.")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].CapabilityID != "image.intent.classify" {
		t.Fatalf("explicit image intent classification should still use its registered capability: %#v", plan.Steps)
	}
	if plan.Steps[0].Purpose != "Determine whether a request should enter image generation" ||
		plan.Steps[0].Rationale != "Core retained the explicitly requested capability and corrected its description" {
		t.Fatalf("Core should standardize the purpose and rationale for the grounded classifier capability: %#v", plan.Steps[0])
	}
	if plan.Clarification != "" {
		t.Fatalf("generic request for more prompt details must not block explicit image-intent classification: %q", plan.Clarification)
	}
	if len(plan.MissingIntegrations) != 0 || !plan.Feasible || !plan.RequiresApproval {
		t.Fatalf("intent classification must remain distinct from unsupported image generation: %#v", plan)
	}
}

func TestPlanTaskFailsClearlyWhenNoTinyTextModelIsInstalled(t *testing.T) {
	s, _ := newRoutingTestService(t, "", `{}`)
	if err := s.Config.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{ID: "ollama-gpu", Name: "Ollama CUDA", Provider: "ollama", BaseURL: "http://127.0.0.1:1", Enabled: true}}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{{
			BackendID: "ollama-gpu", Management: "managed", Executable: "/usr/bin/ollama",
		}}}
		c.ModelStorage.Stores = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlanTask(context.Background(), "Proofread this text."); err == nil || !strings.Contains(err.Error(), "no installed tiny text model") {
		t.Fatalf("expected actionable missing-router-model error, got %v", err)
	}
}

func TestRoutingCandidateInventoryProbesBackendsConcurrently(t *testing.T) {
	var active atomic.Int32
	var maximum atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			current := active.Add(1)
			for previous := maximum.Load(); current > previous; previous = maximum.Load() {
				if maximum.CompareAndSwap(previous, current) {
					break
				}
			}
			time.Sleep(60 * time.Millisecond)
			active.Add(-1)
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-one", Name: "One", Provider: "ollama", BaseURL: backend.URL, Enabled: true},
			{ID: "ollama-two", Name: "Two", Provider: "ollama", BaseURL: backend.URL, Enabled: true},
			{ID: "ollama-three", Name: "Three", Provider: "ollama", BaseURL: backend.URL, Enabled: true},
		}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{
			{BackendID: "ollama-one", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "ollama-two", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "ollama-three", Management: "managed", Executable: "/usr/bin/ollama"},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(context.Background())

	endpoints, _, err := service.routingCandidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 3 {
		t.Fatalf("expected all configured endpoints in route inventory, got %d", len(endpoints))
	}
	if maximum.Load() < 2 {
		t.Fatalf("backend inventory probes were not concurrent; maximum simultaneous version probes=%d", maximum.Load())
	}
}
