package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"romy/internal/capabilities"
	"romy/internal/config"
	"romy/internal/providers"
	"romy/internal/routing"
)

type dispatchModel struct {
	backend config.Backend
	adapter providers.TextGenerator
	model   providers.ModelArtifact
	rank    int
	vram    int64
}

var parameterSizePattern = regexp.MustCompile(`(?i)([0-9]+(?:\.[0-9]+)?)\s*B`)

// PlanTask asks the smallest suitable installed local text model to classify a
// request and propose a pipeline. The proposal is constrained to current
// capabilities and reachable endpoint/model candidates, then validated by
// Core. It never starts a job or performs an operation.
func (s *Service) PlanTask(ctx context.Context, task string) (routing.Plan, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return routing.Plan{}, errors.New("task description is required")
	}
	if len(task) > 8000 {
		return routing.Plan{}, errors.New("task description exceeds 8000 bytes")
	}

	endpoints, backendModels, err := s.routingCandidates(ctx)
	if err != nil {
		return routing.Plan{}, err
	}
	// Image generation is known to be unavailable in this Core build. Report
	// that deterministically rather than asking a small text model to select a
	// substitute capability or relying on the model to follow prompt rules.
	if requestsImageGeneration(task) {
		var proposal routing.Proposal
		applyUnavailableIntegrationGuard(task, &proposal)
		return routing.Plan{
			Task: task, Intent: proposal.Intent, Summary: proposal.Summary,
			Steps: []routing.Step{}, MissingIntegrations: proposal.MissingIntegrations,
			Confidence: 1, RequiresApproval: true, Candidates: endpoints,
			PlannedAt: time.Now().UTC(),
			Warnings: []string{"Core rejected image.intent.classify as a substitute for image generation; the ComfyUI image-generation adapter is unavailable"},
		}, nil
	}
	dispatcher, err := s.selectDispatcher(endpoints, backendModels)
	if err != nil {
		return routing.Plan{}, err
	}
	prompt, err := buildRoutingPrompt(task, endpoints)
	if err != nil {
		return routing.Plan{}, err
	}
	generateCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	response, generationErr := dispatcher.adapter.GenerateText(generateCtx, dispatcher.backend, modelID(dispatcher.model), prompt)
	var proposal routing.Proposal
	var decodeErr error
	if generationErr != nil {
		decodeErr = fmt.Errorf("initial route generation failed: %w", generationErr)
	} else {
		proposal, decodeErr = decodeRoutingProposal(response)
	}
	deterministicFallback := false
	if decodeErr != nil {
		// Very small local models occasionally stop mid-object, even when the
		// provider is asked for JSON. For explicit, high-signal capabilities,
		// retry with a compact endpoint/model-only prompt before using a
		// transparent deterministic fallback. Ambiguous tasks still fail closed.
		capabilityID := explicitCapabilityForTask(task)
		if capabilityID == "" {
			if generationErr != nil {
				return routing.Plan{}, fmt.Errorf("internal route model %q on %s failed: %w", modelID(dispatcher.model), dispatcher.backend.ID, generationErr)
			}
			return routing.Plan{}, fmt.Errorf("internal route model returned invalid plan JSON: %w", decodeErr)
		}
		retryPrompt, promptErr := buildExplicitRoutingPrompt(task, capabilityID, endpoints)
		if promptErr == nil {
			retryResponse, retryErr := dispatcher.adapter.GenerateText(generateCtx, dispatcher.backend, modelID(dispatcher.model), retryPrompt)
			if retryErr == nil {
				proposal, decodeErr = decodeRoutingProposal(retryResponse)
			} else {
				decodeErr = fmt.Errorf("compact route retry failed: %w (initial response: %v)", retryErr, decodeErr)
			}
		}
		if decodeErr != nil {
			proposal, err = deterministicExplicitProposal(capabilityID, endpoints)
			if err != nil {
				return routing.Plan{}, fmt.Errorf("tiny route model returned invalid JSON and no safe explicit fallback is available: %w", decodeErr)
			}
			deterministicFallback = true
		}
	}

	// Tiny local models can emit valid JSON while confusing neighboring text
	// capabilities, adding speculative steps, or turning a generic request for
	// routing advice into a clarification. Core grounds steps and questions in
	// explicit task wording before validating the plan.
	correctedCapability := applyExplicitCapabilityGuard(task, &proposal)
	normalizedExplicitPlan := normalizeExplicitProposal(task, endpoints, &proposal)

	plan := routing.Plan{
		Task: task, Intent: strings.TrimSpace(proposal.Intent), Summary: strings.TrimSpace(proposal.Summary),
		Steps: append([]routing.Step{}, proposal.Steps...), MissingIntegrations: uniqueStrings(proposal.MissingIntegrations),
		Clarification: strings.TrimSpace(proposal.Clarification), Confidence: clampConfidence(proposal.Confidence),
		RequiresApproval: true, DispatcherBackendID: dispatcher.backend.ID, DispatcherModel: modelID(dispatcher.model),
		Candidates: endpoints, PlannedAt: time.Now().UTC(),
	}
	if correctedCapability {
		plan.Warnings = append(plan.Warnings, "Core corrected a mismatched dispatcher capability using explicit task wording")
	}
	if normalizedExplicitPlan {
		plan.Warnings = append(plan.Warnings, "Core normalized the explicit task plan by removing unrequested capabilities or non-actionable clarifications and selecting one resource-ranked endpoint per repeated atomic capability")
	}
	if capabilityID := explicitCapabilityForTask(task); capabilityID != "" && len(plan.Steps) > 0 && plan.Steps[0].CapabilityID == capabilityID {
		// The explicit phrase-to-capability match is deterministic evidence.
		// Do not let a tiny model's omitted or zero confidence erase it.
		if plan.Confidence < 0.80 {
			plan.Confidence = 0.80
		}
	}
	if deterministicFallback {
		plan.Confidence = 0.65
		plan.Warnings = append(plan.Warnings, "Tiny dispatcher failed to produce a valid structured plan after the initial and compact attempts; Core used deterministic resource ranking for this explicit capability. The route remains approval-gated.")
	}
	plan.ValidationErrors = validateRoutingSteps(plan.Steps, endpoints)
	proposedCapabilities := make(map[string]bool, len(plan.Steps))
	for _, step := range plan.Steps {
		proposedCapabilities[step.CapabilityID] = true
	}
	for _, capabilityID := range explicitCapabilitiesForTask(task) {
		if !proposedCapabilities[capabilityID] {
			plan.ValidationErrors = append(plan.ValidationErrors, fmt.Sprintf("explicit task wording requires capability %q, but the dispatcher omitted that step", capabilityID))
		}
	}
	plan.ValidationErrors = uniqueStrings(plan.ValidationErrors)
	for _, step := range plan.Steps {
		for _, endpoint := range endpoints {
			if endpoint.BackendID == step.BackendID && !endpoint.TargetVerified {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("backend %s execution target %q is not currently hardware-verified", endpoint.BackendID, endpoint.ExecutionTarget))
			}
		}
	}
	plan.Warnings = uniqueStrings(plan.Warnings)
	plan.Feasible = len(plan.Steps) > 0 && len(plan.ValidationErrors) == 0 && len(plan.MissingIntegrations) == 0 && plan.Clarification == "" && plan.Confidence >= 0.40
	plan.ReadyToExecute = plan.Feasible
	if len(plan.Steps) == 0 && plan.Clarification == "" && len(plan.MissingIntegrations) == 0 {
		plan.Clarification = "The available capabilities could not form a supported pipeline for this request."
	}
	return plan, nil
}

// applyUnavailableIntegrationGuard prevents a text capability from
// masquerading as an unavailable media-generation adapter. The dispatcher
// prompt already describes this boundary; Core enforces it independently of
// whether the model follows the prompt.
func applyUnavailableIntegrationGuard(task string, proposal *routing.Proposal) bool {
	if proposal == nil || !requestsImageGeneration(task) {
		return false
	}
	proposal.Intent = "image generation"
	proposal.Summary = "Image generation is not available because the ComfyUI image-generation adapter is not implemented in this Core build."
	proposal.Steps = nil
	proposal.Clarification = ""
	proposal.MissingIntegrations = uniqueStrings(append(proposal.MissingIntegrations, "ComfyUI image-generation adapter"))
	return true
}

func requestsImageGeneration(task string) bool {
	t := " " + strings.ToLower(strings.TrimSpace(task)) + " "
	t = strings.NewReplacer("-", " ", "_", " ", "’", "'", "\n", " ", "\t", " ").Replace(t)
	for strings.Contains(t, "  ") {
		t = strings.ReplaceAll(t, "  ", " ")
	}
	// Explicit classification/intent questions are served by the text
	// classifier. They are not requests to generate an image.
	if containsAnyPhrase(t,
		"classify whether", "classification of whether", "determine whether",
		"identify whether", "detect whether", "image intent", "image generation intent",
		"should enter image generation",
	) {
		return false
	}
	verb := containsAnyPhrase(t, " generate ", " create ", " make ", " draw ", " render ", " paint ", " produce ")
	artifact := containsAnyPhrase(t, " image ", " picture ", " illustration ", " artwork ", " painting ", " graphic ")
	return verb && artifact
}

func (s *Service) routingCandidates(ctx context.Context) ([]routing.EndpointCandidate, map[string][]providers.ModelArtifact, error) {
	cfg := s.Config.Snapshot()
	runtimeSnapshot := s.RuntimeSnapshot()
	runtimeByBackend := make(map[string]runtimesStatus, len(runtimeSnapshot.Providers))
	for _, status := range runtimeSnapshot.Providers {
		runtimeByBackend[status.BackendID] = runtimesStatus{management: status.Management, state: status.State}
	}
	runtimeEnvironment := make(map[string]map[string]string, len(cfg.Runtime.Providers))
	for _, runtime := range cfg.Runtime.Providers {
		runtimeEnvironment[runtime.BackendID] = runtime.Environment
	}

	type result struct {
		endpoint routing.EndpointCandidate
		models   []providers.ModelArtifact
	}
	results := make(chan result, len(cfg.Backends))
	semaphore := make(chan struct{}, 8)
	var workers sync.WaitGroup

	for _, backend := range cfg.Backends {
		// Routing may use any enabled local execution backend. Process lifecycle
		// ownership is tracked separately and is never inferred from API use.
		if config.ValidateLocalBackendURL(backend.BaseURL) != nil {
			continue
		}
		adapter, ok := s.providerAdapter(backend.Provider)
		if !ok {
			continue
		}
		info := adapter.Info()
		endpoint := routing.EndpointCandidate{
			BackendID: backend.ID, Name: backend.Name, Provider: backend.Provider,
			ExecutionTarget: targetOrUnverified(backend.ExecutionTarget), TargetVerified: backend.TargetVerified,
			Modalities: append([]string{}, info.Modalities...), Models: []routing.ModelCandidate{},
		}
		if runtime, ok := runtimeByBackend[backend.ID]; ok {
			endpoint.RuntimeManagement, endpoint.RuntimeState = runtime.management, runtime.state
		} else {
			endpoint.RuntimeManagement, endpoint.RuntimeState = "external", "external"
		}
		endpoint.RuntimeHint = runtimeHint(runtimeEnvironment[backend.ID])
		if binding, bindErr := resolveModelStore(cfg, backend); bindErr == nil {
			endpoint.StoreID = binding.ID
		}
		if !backend.Enabled {
			endpoint.Error = "backend is disabled"
			results <- result{endpoint: endpoint}
			continue
		}

		workers.Add(1)
		go func(backend config.Backend, adapter providers.Adapter, endpoint routing.EndpointCandidate) {
			defer workers.Done()
			select {
			case semaphore <- struct{}{}:
			case <-ctx.Done():
				endpoint.Error = ctx.Err().Error()
				results <- result{endpoint: endpoint}
				return
			}
			defer func() { <-semaphore }()

			backendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			_, versionErr := adapter.Version(backendCtx, backend)
			if versionErr != nil {
				endpoint.Error = "version probe failed: " + versionErr.Error()
				results <- result{endpoint: endpoint}
				return
			}
			models, listErr := adapter.ListModels(backendCtx, backend)
			if listErr != nil {
				endpoint.Error = "model inventory failed: " + listErr.Error()
				results <- result{endpoint: endpoint}
				return
			}
			endpoint.Reachable = true
			for _, model := range models {
				endpoint.Models = append(endpoint.Models, routing.ModelCandidate{
					ID: modelID(model), Name: model.Name, SizeBytes: model.Size,
					ParameterSize: model.Details.ParameterSize, Format: model.Details.Format,
					Quantization: model.Details.Quantization, Family: model.Details.Family,
				})
			}
			if running, runErr := adapter.RunningModels(backendCtx, backend); runErr == nil {
				endpoint.RunningModels = len(running)
				for _, model := range running {
					endpoint.RunningVRAMBytes += model.SizeVRAM
				}
			}
			results <- result{endpoint: endpoint, models: models}
		}(backend, adapter, endpoint)
	}

	go func() {
		workers.Wait()
		close(results)
	}()

	endpoints := make([]routing.EndpointCandidate, 0, len(cfg.Backends))
	inventories := make(map[string][]providers.ModelArtifact, len(cfg.Backends))
	for item := range results {
		endpoints = append(endpoints, item.endpoint)
		if item.models != nil {
			inventories[item.endpoint.BackendID] = item.models
		}
	}
	sort.Slice(endpoints, func(i, j int) bool { return endpoints[i].BackendID < endpoints[j].BackendID })
	return endpoints, inventories, nil
}

type runtimesStatus struct {
	management string
	state      string
}

func (s *Service) selectDispatcher(endpoints []routing.EndpointCandidate, inventories map[string][]providers.ModelArtifact) (dispatchModel, error) {
	cfg := s.Config.Snapshot()
	backendByID := make(map[string]config.Backend, len(cfg.Backends))
	for _, backend := range cfg.Backends {
		backendByID[backend.ID] = backend
	}
	adapters := make([]dispatchModel, 0)
	for _, endpoint := range endpoints {
		// RuntimeState is the supervisor's lifecycle view, not endpoint liveness.
		// routingCandidates has already completed a live provider version and model
		// inventory request. If that succeeds, a stale "stopped" supervisor state
		// must not hide a backend feature that is demonstrably reachable.
		if !endpoint.Reachable || endpoint.RuntimeState == "exited" || endpoint.RuntimeState == "error" {
			continue
		}
		backend := backendByID[endpoint.BackendID]
		adapter, ok := s.providerAdapter(backend.Provider)
		if !ok {
			continue
		}
		generator, ok := adapter.(providers.TextGenerator)
		if !ok {
			continue
		}
		for _, model := range inventories[backend.ID] {
			if !isTinyRouterModel(model) {
				continue
			}
			adapters = append(adapters, dispatchModel{backend: backend, adapter: generator, model: model, rank: dispatcherRuntimeRank(endpoint), vram: endpoint.RunningVRAMBytes})
		}
	}
	if len(adapters) == 0 {
		return dispatchModel{}, errors.New("no installed tiny text model is available for internal routing; install a small text model on a reachable text-generation endpoint")
	}
	sort.SliceStable(adapters, func(i, j int) bool {
		if adapters[i].rank != adapters[j].rank {
			return adapters[i].rank < adapters[j].rank
		}
		if adapters[i].vram != adapters[j].vram {
			return adapters[i].vram < adapters[j].vram
		}
		if adapters[i].model.Size != adapters[j].model.Size {
			return adapters[i].model.Size < adapters[j].model.Size
		}
		if strings.EqualFold(modelID(adapters[i].model), "qwen2.5:0.5b") != strings.EqualFold(modelID(adapters[j].model), "qwen2.5:0.5b") {
			return strings.EqualFold(modelID(adapters[i].model), "qwen2.5:0.5b")
		}
		return adapters[i].backend.ID < adapters[j].backend.ID
	})
	return adapters[0], nil
}

func isTinyRouterModel(model providers.ModelArtifact) bool {
	if size := parseParameterSizeB(model.Details.ParameterSize); size > 0 {
		return size <= 1.0
	}
	// When the provider omits parameter metadata, use a conservative artifact
	// size ceiling. This is only auto-discovery for the dispatcher, not a claim
	// about model quality or execution speed.
	return model.Size > 0 && model.Size <= 900*1024*1024
}

func parseParameterSizeB(raw string) float64 {
	match := parameterSizePattern.FindStringSubmatch(raw)
	if len(match) != 2 {
		return 0
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

func dispatcherRuntimeRank(endpoint routing.EndpointCandidate) int {
	// The small router should leave the largest execution resources available
	// for user jobs. Prefer a configured CPU profile, then Vulkan, then CUDA.
	// These are runtime configuration hints, not proof of actual device use.
	hint := strings.ToLower(endpoint.RuntimeHint)
	switch {
	case strings.Contains(hint, "cpu"):
		return 0
	case strings.Contains(hint, "vulkan"):
		return 1
	case strings.Contains(hint, "cuda"):
		return 2
	}
	// Explicit backend preferences are useful as a fallback when a runtime
	// registration does not expose environment hints. They remain unverified.
	switch strings.ToLower(endpoint.ExecutionTarget) {
	case "cpu":
		return 0
	case "igpu":
		return 1
	case "gpu":
		return 2
	}
	return 3
}

func runtimeHint(environment map[string]string) string {
	if environment == nil {
		return ""
	}
	if value, ok := environment["OLLAMA_NUM_GPU"]; ok && value == "0" {
		return "configured CPU mode (hint; not runtime-verified)"
	}
	if environment["OLLAMA_VULKAN"] == "1" && strings.TrimSpace(environment["GGML_VK_VISIBLE_DEVICES"]) != "" {
		return "configured Vulkan device visibility (hint; not runtime-verified)"
	}
	if value, ok := environment["CUDA_VISIBLE_DEVICES"]; ok && strings.TrimSpace(value) != "" && value != "-1" {
		return "configured CUDA device visibility (hint; not runtime-verified)"
	}
	return "configured execution hint unavailable"
}

func buildRoutingPrompt(task string, endpoints []routing.EndpointCandidate) (string, error) {
	caps := make([]routing.Capability, 0)
	for _, capability := range capabilities.All() {
		caps = append(caps, routing.Capability{ID: capability.ID, Name: capability.Name, Description: capability.Description, Modalities: capability.Modalities})
	}
	contextData := map[string]any{
		"task":         task,
		"capabilities": caps,
		"endpoints":    endpoints,
		"planned_integrations_without_adapters": []string{
			"ComfyUI image-generation and visual-workflow adapter is not implemented in this Core build",
			"TTS and speech-processing adapters are not implemented in this Core build",
			"Video-generation and editing adapters are not implemented in this Core build",
		},
	}
	data, err := json.Marshal(contextData)
	if err != nil {
		return "", err
	}
	return `You are Romy's internal task dispatcher. Propose the smallest valid pipeline for the user's task using ONLY the supplied capabilities, reachable endpoints, and installed models.

Rules:
- You are a router, not the executor. Do not claim that a task has been completed.
- Every step must use an exact capability_id, backend_id, and installed model ID from the supplied data.
- Capability meanings are not interchangeable merely because they share a modality: proofreading, spelling and grammar correction use text.proofread; image.intent.classify is only for classifying whether a request should enter image generation.
- A backend is eligible only when reachable=true and the provider advertises every modality required by the capability.
- Prefer the most suitable model and endpoint for the task while considering the configured execution target, runtime hints, current running-model count, and VRAM use. Runtime hints and unverified targets are not proof of physical execution.
- Build a multi-step pipeline only when the steps are genuinely necessary. Keep it as small as possible.
- Do not use image.intent.classify as an image-generation capability. If the task requires ComfyUI, TTS, video, or another adapter listed as unavailable, report it in missing_integrations and do not pretend the task can execute.
- Never invent capabilities, providers, backend IDs, model IDs, hardware, installed models, or integrations.
- If the task is ambiguous, put one concise question in clarification and return no speculative steps.
- Return ONLY a JSON object with this schema: {"intent":"...","summary":"...","steps":[{"capability_id":"...","backend_id":"...","model":"...","purpose":"...","rationale":"..."}],"missing_integrations":["..."],"clarification":"...","confidence":0.0}.
- Confidence must be a number from 0 to 1. Keep summary and rationale brief; do not provide hidden chain-of-thought.

Current Romy routing inventory (JSON):
` + string(data), nil
}

// buildExplicitRoutingPrompt reduces the dispatch decision to choosing an
// eligible endpoint and installed model. Core has already grounded the task
// capability from explicit language, so a tiny model does not need to recreate
// the entire capability taxonomy in its recovery attempt.
func buildExplicitRoutingPrompt(task, capabilityID string, endpoints []routing.EndpointCandidate) (string, error) {
	capability, ok := capabilities.Get(capabilityID)
	if !ok {
		return "", fmt.Errorf("explicit capability %q is not registered", capabilityID)
	}
	type candidateModel struct {
		ID            string `json:"id"`
		SizeBytes     int64  `json:"size_bytes"`
		ParameterSize string `json:"parameter_size,omitempty"`
		Format        string `json:"format,omitempty"`
		Quantization  string `json:"quantization,omitempty"`
	}
	type candidateEndpoint struct {
		BackendID        string           `json:"backend_id"`
		Provider         string           `json:"provider"`
		ExecutionTarget  string           `json:"execution_target"`
		RuntimeHint      string           `json:"runtime_hint,omitempty"`
		RunningModels    int              `json:"running_models"`
		RunningVRAMBytes int64            `json:"running_vram_bytes"`
		Models           []candidateModel `json:"models"`
	}
	var candidates []candidateEndpoint
	for _, endpoint := range endpoints {
		if !endpoint.Reachable || endpoint.RuntimeState == "exited" || endpoint.RuntimeState == "error" {
			continue
		}
		modalities := make(map[string]bool, len(endpoint.Modalities))
		for _, modality := range endpoint.Modalities {
			modalities[strings.ToLower(modality)] = true
		}
		compatible := true
		for _, required := range capability.Modalities {
			if !modalities[strings.ToLower(required)] {
				compatible = false
				break
			}
		}
		if !compatible {

			continue
		}
		candidate := candidateEndpoint{
			BackendID: endpoint.BackendID, Provider: endpoint.Provider,
			ExecutionTarget: endpoint.ExecutionTarget, RuntimeHint: endpoint.RuntimeHint,
			RunningModels: endpoint.RunningModels, RunningVRAMBytes: endpoint.RunningVRAMBytes,
		}
		for _, model := range endpoint.Models {
			candidate.Models = append(candidate.Models, candidateModel{
				ID: model.ID, SizeBytes: model.SizeBytes, ParameterSize: model.ParameterSize,
				Format: model.Format, Quantization: model.Quantization,
			})
		}
		if len(candidate.Models) > 0 {
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		return "", errors.New("no reachable endpoint with installed models is available for compact route selection")
	}
	data, err := json.Marshal(map[string]any{
		"task": task, "fixed_capability_id": capabilityID, "endpoints": candidates,
	})
	if err != nil {
		return "", err
	}
	return `You are Romy's local execution-target selector. Core has already determined the exact capability; do not change it.
Choose exactly one reachable endpoint and one model installed on that endpoint. Prefer an endpoint with fewer running models and less current VRAM use, while respecting the task and available model size. Do not invent IDs. Return only this compact JSON object: {"intent":"...","summary":"...","steps":[{"capability_id":"FIXED_CAPABILITY_ID","backend_id":"EXACT_BACKEND_ID","model":"EXACT_INSTALLED_MODEL_ID","purpose":"...","rationale":"..."}],"missing_integrations":[],"clarification":"","confidence":0.8}.
Use the supplied fixed_capability_id exactly for the step.
Selection inventory (JSON): ` + string(data), nil
}

// deterministicExplicitProposal is a last-resort safety path for explicit
// tasks only. It ranks live, compatible endpoints by current load, then by
// configured runtime preference, and chooses the smallest installed model.
// The caller marks the plan as a deterministic fallback and keeps approval
// required; this never executes work or hides the model failure.
func deterministicExplicitProposal(capabilityID string, endpoints []routing.EndpointCandidate) (routing.Proposal, error) {
	capability, ok := capabilities.Get(capabilityID)
	if !ok {
		return routing.Proposal{}, fmt.Errorf("explicit capability %q is not registered", capabilityID)
	}
	type candidate struct {
		endpoint routing.EndpointCandidate
		model    routing.ModelCandidate
	}
	var candidates []candidate
	for _, endpoint := range endpoints {
		if !endpoint.Reachable || endpoint.RuntimeState == "exited" || endpoint.RuntimeState == "error" {
			continue
		}
		modalities := make(map[string]bool, len(endpoint.Modalities))
		for _, modality := range endpoint.Modalities {
			modalities[strings.ToLower(modality)] = true
		}
		compatible := true
		for _, required := range capability.Modalities {
			if !modalities[strings.ToLower(required)] {
				compatible = false
				break
			}
		}
		if !compatible {
			continue
		}
		for _, model := range endpoint.Models {
			if strings.TrimSpace(model.ID) != "" {
				candidates = append(candidates, candidate{endpoint: endpoint, model: model})
			}
		}
	}
	if len(candidates) == 0 {
		return routing.Proposal{}, errors.New("no reachable compatible endpoint has an installed model")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.endpoint.RunningModels != b.endpoint.RunningModels {
			return a.endpoint.RunningModels < b.endpoint.RunningModels
		}
		if a.endpoint.RunningVRAMBytes != b.endpoint.RunningVRAMBytes {
			return a.endpoint.RunningVRAMBytes < b.endpoint.RunningVRAMBytes
		}
		if dispatcherRuntimeRank(a.endpoint) != dispatcherRuntimeRank(b.endpoint) {
			return dispatcherRuntimeRank(a.endpoint) < dispatcherRuntimeRank(b.endpoint)
		}
		if a.model.SizeBytes != b.model.SizeBytes {
			return a.model.SizeBytes < b.model.SizeBytes
		}
		if a.endpoint.BackendID != b.endpoint.BackendID {
			return a.endpoint.BackendID < b.endpoint.BackendID
		}
		return a.model.ID < b.model.ID
	})
	selected := candidates[0]
	return routing.Proposal{
		Intent:  capability.Name,
		Summary: "Core selected a compatible endpoint and installed model using live resource ranking after the tiny dispatcher returned invalid structured output.",
		Steps: []routing.Step{{
			CapabilityID: capabilityID, BackendID: selected.endpoint.BackendID, Model: selected.model.ID,
			Purpose:   capability.Description,
			Rationale: "Deterministic fallback selected a reachable compatible endpoint with the lowest observed workload and an installed model.",
		}},
		Confidence: 0.65,
	}, nil
}

// applyExplicitCapabilityGuard corrects only high-precision, unambiguous
// capability matches. The model remains responsible for proposing endpoint,
// model and pipeline choices; Core prevents an unrelated registered text
// capability from being substituted for an explicitly requested operation.
func applyExplicitCapabilityGuard(task string, proposal *routing.Proposal) bool {
	if proposal == nil || len(proposal.Steps) == 0 {
		return false
	}
	explicit := explicitCapabilitiesForTask(task)
	if len(explicit) != 1 {
		return false
	}
	// Do not rewrite a proposal that already contains the explicit task
	// capability. Other steps are filtered by normalizeExplicitProposal.
	for _, step := range proposal.Steps {
		if step.CapabilityID == explicit[0] {
			return false
		}
	}
	capability, ok := capabilities.Get(explicit[0])
	if !ok {
		return false
	}
	proposal.Steps[0].CapabilityID = explicit[0]
	proposal.Steps[0].Purpose = capability.Description
	proposal.Steps[0].Rationale = "Core matched the explicit task wording to the registered capability"
	return true
}

// normalizeExplicitProposal enforces capabilities explicitly requested by
// high-signal task wording. It removes speculative, unrequested capabilities,
// keeps genuinely distinct explicitly requested capabilities, and chooses one
// resource-ranked endpoint/model for each repeated atomic capability.
func normalizeExplicitProposal(task string, endpoints []routing.EndpointCandidate, proposal *routing.Proposal) bool {
	if proposal == nil {
		return false
	}
	explicit := explicitCapabilitiesForTask(task)
	if len(explicit) == 0 {
		return false
	}
	changed := false
	if clarification := strings.TrimSpace(proposal.Clarification); clarification != "" && !isActionableClarificationQuestion(clarification) {
		proposal.Clarification = ""
		changed = true
	}

	requested := make(map[string]bool, len(explicit))
	for _, capabilityID := range explicit {
		requested[capabilityID] = true
	}
	matchedRequestedCapability := false
	removedUnrequestedCapability := false
	capabilityOrder := make([]string, 0, len(explicit))
	groupedSteps := make(map[string][]routing.Step, len(explicit))
	for _, step := range proposal.Steps {
		if !requested[step.CapabilityID] {
			removedUnrequestedCapability = true
			continue
		}
		matchedRequestedCapability = true
		if _, exists := groupedSteps[step.CapabilityID]; !exists {
			capabilityOrder = append(capabilityOrder, step.CapabilityID)
		}
		groupedSteps[step.CapabilityID] = append(groupedSteps[step.CapabilityID], step)
	}
	// If the model did not propose any explicitly grounded operation, leave
	// its proposal intact for ordinary validation rather than inventing a route.
	if !matchedRequestedCapability {
		return changed
	}
	if removedUnrequestedCapability {
		changed = true
	}

	endpointByID := make(map[string]routing.EndpointCandidate, len(endpoints))
	for _, endpoint := range endpoints {
		endpointByID[endpoint.BackendID] = endpoint
	}
	var normalized []routing.Step
	for _, capabilityID := range capabilityOrder {
		capabilitySteps := groupedSteps[capabilityID]
		usable := filterUsableExplicitSteps(capabilitySteps, endpointByID)
		if len(usable) == 0 {
			// Keep the requested proposal so deterministic validation exposes
			// its endpoint/model problem instead of silently fabricating a route.
			normalized = append(normalized, capabilitySteps...)
			continue
		}
		sort.SliceStable(usable, func(i, j int) bool {
			a := endpointByID[usable[i].BackendID]
			b := endpointByID[usable[j].BackendID]
			if a.RunningModels != b.RunningModels {
				return a.RunningModels < b.RunningModels
			}
			if a.RunningVRAMBytes != b.RunningVRAMBytes {
				return a.RunningVRAMBytes < b.RunningVRAMBytes
			}
			if dispatcherRuntimeRank(a) != dispatcherRuntimeRank(b) {
				return dispatcherRuntimeRank(a) < dispatcherRuntimeRank(b)
			}
			modelSize := func(endpoint routing.EndpointCandidate, modelID string) int64 {
				for _, model := range endpoint.Models {
					if strings.EqualFold(model.ID, modelID) || strings.EqualFold(model.Name, modelID) {
						return model.SizeBytes
					}
				}
				return int64(^uint64(0) >> 1)
			}
			aSize, bSize := modelSize(a, usable[i].Model), modelSize(b, usable[j].Model)
			if aSize != bSize {
				return aSize < bSize
			}
			return usable[i].BackendID < usable[j].BackendID
		})
		selected := usable[0]
		capability, ok := capabilities.Get(capabilityID)
		if ok && strings.TrimSpace(selected.Purpose) != capability.Description {
			selected.Purpose = capability.Description
			selected.Rationale = "Core retained the explicitly requested capability and corrected its description"
			changed = true
		}
		normalized = append(normalized, selected)
		if len(capabilitySteps) > 1 || len(usable) != len(capabilitySteps) {
			changed = true
		}
	}
	if len(normalized) > 0 {
		if len(normalized) != len(proposal.Steps) {
			changed = true
		}
		proposal.Steps = normalized
	}
	return changed
}

// isActionableClarificationQuestion distinguishes user decisions from generic
// dispatcher questions. A request for the model to suggest a pipeline is not
// missing information from the user and must not block an explicit task.
func isActionableClarificationQuestion(clarification string) bool {
	q := strings.ToLower(strings.TrimSpace(clarification))
	if !strings.Contains(q, "?") {
		return false
	}
	// Broad requests for more context are not actionable decisions. A real
	// clarification identifies the specific choice or missing requirement.
	if containsAnyPhrase(q,
		"can you suggest a pipeline", "could you suggest a pipeline",
		"can you propose a pipeline", "could you propose a pipeline",
		"can you recommend a pipeline", "could you recommend a pipeline",
		"suggest a pipeline that", "propose a pipeline that", "recommend a pipeline that",
		"can you provide more details", "could you provide more details",
		"please provide more details", "can you give more details",
		"could you give more details", "please give more details",
		"can you provide additional information", "could you provide additional information",
		"please provide additional information", "can you clarify the task",
		"could you clarify the task", "please clarify the task",
		"can you clarify the prompt", "could you clarify the prompt",
		"please clarify the prompt",
		// These questions ask the dispatcher to confirm generic model feasibility;
		// they do not identify a missing user decision or task requirement.
		"is it possible to use the model to achieve this",
		"is it possible to use the model to do this",
		"is it possible for the model to achieve this",
		"can the model achieve this", "can the model do this",
		"can the model be used for this", "can this be done with the model",
		"can this task be done with the model", "is this possible with the model",
		"the task is ambiguous",
		"the prompt is ambiguous", "need more information about the task",
		"need more information about the prompt",
	) {
		return false
	}
	return true
}

func filterUsableExplicitSteps(steps []routing.Step, endpointByID map[string]routing.EndpointCandidate) []routing.Step {
	usable := make([]routing.Step, 0, len(steps))
	for _, step := range steps {
		endpoint, ok := endpointByID[step.BackendID]
		if !ok || !endpoint.Reachable || endpoint.RuntimeState == "exited" || endpoint.RuntimeState == "error" {
			continue
		}
		modelFound := false
		for _, model := range endpoint.Models {
			if strings.EqualFold(model.ID, step.Model) || strings.EqualFold(model.Name, step.Model) {
				modelFound = true
				break
			}
		}
		if modelFound {
			usable = append(usable, step)
		}
	}
	return usable
}

func explicitCapabilityForTask(task string) string {
	explicit := explicitCapabilitiesForTask(task)
	if len(explicit) == 0 {
		return ""
	}
	return explicit[0]
}

func explicitCapabilitiesForTask(task string) []string {
	t := " " + strings.ToLower(strings.TrimSpace(task)) + " "
	t = strings.NewReplacer("-", " ", "_", " ", "’", "'", "\n", " ", "\t", " ").Replace(t)
	for strings.Contains(t, "  ") {
		t = strings.ReplaceAll(t, "  ", " ")
	}
	var explicit []string
	if containsAnyPhrase(t,
		"proofread", "proof reading", "proofreading", "spell check", "spellcheck",
		"grammar check", "check grammar", "spelling", "punctuation", "typo", "typos",
		"correct the grammar", "correct spelling", "fix grammar", "fix spelling",
		"fix the grammar", "fix the spelling",
	) {
		explicit = append(explicit, "text.proofread")
	}
	if containsAnyPhrase(t, "synthesize", "synthesise", "synthesis", "synthesizing", "synthesising", "combine research notes", "combine the findings", "synthesize the findings", "synthesise the findings") {
		explicit = append(explicit, "research.synthesize")
	}
	if strings.Contains(t, " extract ") && containsAnyPhrase(t, "source", "document", "article", "pdf", "facts", "key points", "notes", "content") {
		explicit = append(explicit, "research.extract")
	}
	if containsAnyPhrase(t,
		"image intent", "image generation intent",
		"classify whether this prompt expresses image generation",
		"classify whether this request should enter image generation",
		"determine whether this request should enter image generation",
	) {
		explicit = append(explicit, "image.intent.classify")
	}
	return uniqueStrings(explicit)
}

func containsAnyPhrase(value string, phrases ...string) bool {
	for _, phrase := range phrases {
		if strings.Contains(value, phrase) {
			return true
		}
	}
	return false
}

func decodeRoutingProposal(raw string) (routing.Proposal, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)
	var proposal routing.Proposal
	if err := json.Unmarshal([]byte(raw), &proposal); err != nil {
		return routing.Proposal{}, err
	}
	if len(proposal.Steps) > 12 {
		return routing.Proposal{}, errors.New("route proposal contains more than 12 pipeline steps")
	}
	return proposal, nil
}

func validateRoutingSteps(steps []routing.Step, endpoints []routing.EndpointCandidate) []string {
	endpointByID := make(map[string]routing.EndpointCandidate, len(endpoints))
	for _, endpoint := range endpoints {
		endpointByID[endpoint.BackendID] = endpoint
	}
	var problems []string
	for i, step := range steps {
		capability, ok := capabilities.Get(step.CapabilityID)
		if !ok {
			problems = append(problems, fmt.Sprintf("step %d uses unknown capability %q", i+1, step.CapabilityID))
			continue
		}
		endpoint, ok := endpointByID[step.BackendID]
		if !ok {
			problems = append(problems, fmt.Sprintf("step %d selected unknown backend %q", i+1, step.BackendID))
			continue
		}
		if !endpoint.Reachable {
			problems = append(problems, fmt.Sprintf("step %d selected unreachable backend %q", i+1, step.BackendID))
			continue
		}
		modalities := make(map[string]bool, len(endpoint.Modalities))
		for _, modality := range endpoint.Modalities {
			modalities[strings.ToLower(modality)] = true
		}
		for _, required := range capability.Modalities {
			if !modalities[strings.ToLower(required)] {
				problems = append(problems, fmt.Sprintf("step %d backend %q does not support required modality %q", i+1, step.BackendID, required))
			}
		}
		modelFound := false
		for _, model := range endpoint.Models {
			if strings.EqualFold(model.ID, step.Model) || strings.EqualFold(model.Name, step.Model) {
				modelFound = true
				break
			}
		}
		if !modelFound {
			problems = append(problems, fmt.Sprintf("step %d selected model %q is not installed on backend %q", i+1, step.Model, step.BackendID))
		}
	}
	return uniqueStrings(problems)
}

func targetOrUnverified(target string) string {
	if strings.TrimSpace(target) == "" {
		return "unverified"
	}
	return target
}

func modelID(model providers.ModelArtifact) string {
	if strings.TrimSpace(model.Model) != "" {
		return strings.TrimSpace(model.Model)
	}
	return strings.TrimSpace(model.Name)
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func clampConfidence(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}
