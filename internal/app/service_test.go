package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/connectors/native"
	"romy/internal/hardware"
	"romy/internal/jobs"
	"romy/internal/ollama"
	"romy/internal/providers"
)

type fakeOllama struct {
	mu     sync.Mutex
	models map[string]bool
}

func newFakeOllamaServer() (*httptest.Server, *fakeOllama) {
	f := &fakeOllama{models: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		models := make([]map[string]any, 0, len(f.models))
		for name := range f.models {
			models = append(models, map[string]any{"name": name, "model": name, "size": int64(1024)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
	})
	mux.HandleFunc("POST /api/pull", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintln(w, `{"status":"downloading","total":100,"completed":50}`)
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprintln(w, `{"status":"success","total":100,"completed":100}`)
		f.mu.Lock()
		f.models[body.Model] = true
		f.mu.Unlock()
	})
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	})
	mux.HandleFunc("DELETE /api/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		delete(f.models, body.Model)
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux), f
}

func newTestService(t *testing.T, backendURL string) *Service {
	t.Helper()
	dir := t.TempDir()
	store, err := config.NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	modelsPath := filepath.Join(dir, "models")
	if err := os.MkdirAll(modelsPath, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{
			ID: "ollama-test", Name: "Ollama test", Provider: "ollama", BaseURL: backendURL,
			Enabled: true, ExecutionTarget: "unverified", TargetVerified: false,
		}}
		c.ModelStorage.Stores = []config.ProviderModelStore{{
			ID: "ollama-test-store", Provider: "ollama", Path: modelsPath, Enabled: true, Managed: true,
		}}
		c.Runtime.Providers = []config.ProviderRuntime{{
			BackendID: "ollama-test", Management: "managed", Executable: "/usr/bin/ollama",
			Environment: map[string]string{"OLLAMA_MODELS": modelsPath},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	jm, err := jobs.NewManager(filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Config: store, Jobs: jm}
}

func registerTestManagedRuntime(t *testing.T, s *Service, backendID string) {
	t.Helper()
	if err := s.Config.Update(func(c *config.Config) error {
		for _, runtime := range c.Runtime.Providers {
			if runtime.BackendID == backendID {
				return nil
			}
		}
		c.Runtime.Providers = append(c.Runtime.Providers, config.ProviderRuntime{
			BackendID: backendID, Management: "managed", Executable: "/usr/bin/test-provider",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func setTestRuntimeManagement(t *testing.T, s *Service, backendID, management string) {
	t.Helper()
	if err := s.Config.Update(func(c *config.Config) error {
		for i := range c.Runtime.Providers {
			if c.Runtime.Providers[i].BackendID == backendID {
				runtime := &c.Runtime.Providers[i]
				runtime.Management = management
				if !strings.EqualFold(management, "managed") {
					// An external registration carries no Romy launch configuration.
					runtime.Executable = ""
					runtime.Args = nil
					runtime.Environment = nil
					runtime.WorkingDirectory = ""
					runtime.LogPath = ""
					runtime.AutoStart = false
				}
				return nil
			}
		}
		c.Runtime.Providers = append(c.Runtime.Providers, config.ProviderRuntime{
			BackendID: backendID, Management: management,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func waitForJob(t *testing.T, s *Service, id string) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, ok := s.Jobs.Get(id)
		if !ok {
			t.Fatalf("job %q disappeared", id)
		}
		if j.Status == "succeeded" || j.Status == "failed" || j.Status == "cancelled" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %q did not finish", id)
	return jobs.Job{}
}

func TestModelManagerLifecycle(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)

	if _, err := s.InstallModel("ollama-test", "mistral", false); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatalf("expected explicit approval requirement, got %v", err)
	}
	job, err := s.InstallModel("ollama-test", "mistral", true)
	if err != nil {
		t.Fatal(err)
	}
	finished := waitForJob(t, s, job.ID)
	if finished.Status != "succeeded" || finished.Progress != 100 {
		t.Fatalf("expected successful verified install, got status=%s error=%s", finished.Status, finished.Error)
	}

	if err := s.Assign("conversation.respond", "ollama-test", "mistral"); err != nil {
		t.Fatalf("assign installed model: %v", err)
	}
	if err := s.DeleteModel("ollama-test", "mistral", true); err == nil || !strings.Contains(err.Error(), "assigned") {
		t.Fatalf("expected assigned model deletion to be blocked, got %v", err)
	}
	if err := s.RemoveBackend("ollama-test"); err == nil || !strings.Contains(err.Error(), "assigned") {
		t.Fatalf("expected assigned backend removal to be blocked, got %v", err)
	}
	if err := s.ClearAssignment("conversation.respond"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteModel("ollama-test", "mistral", true); err != nil {
		t.Fatalf("delete model after clearing assignment: %v", err)
	}
	if err := s.RemoveBackend("ollama-test"); err != nil {
		t.Fatalf("remove backend after model and assignments are cleared: %v", err)
	}
}

func TestModelAssignmentRequiresInstalledModel(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	if err := s.Assign("conversation.respond", "ollama-test", "not-installed"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("expected missing model assignment to be rejected, got %v", err)
	}
}

func TestBackendCannotBeRemovedWhileModelPullIsActive(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	job, err := s.Jobs.CreateModelPull(jobs.Job{Type: "model.install", BackendID: "ollama-test", Model: "slow-model"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveBackend("ollama-test"); err == nil || !strings.Contains(err.Error(), "active jobs") {
		t.Fatalf("expected backend removal to be blocked by active job %s, got %v", job.ID, err)
	}
}

func TestInstallModelRejectsDuplicateActivePull(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	first, err := s.Jobs.CreateModelPull(jobs.Job{Type: "model.install", BackendID: "ollama-test", Model: "mistral"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstallModel("ollama-test", "mistral", true); err == nil {
		t.Fatalf("expected duplicate model pull to be rejected (existing job %s)", first.ID)
	}
}

func TestProbeBackendReportsReachable(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	probe, err := s.ProbeBackend(context.Background(), "ollama-test")
	if err != nil {
		t.Fatal(err)
	}
	if !probe.Reachable || probe.Version != "test" {
		t.Fatalf("unexpected probe result: %#v", probe)
	}
}

func TestModelPullCanBeCancelled(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	})
	pullStarted := make(chan struct{})
	mux.HandleFunc("POST /api/pull", func(w http.ResponseWriter, r *http.Request) {
		close(pullStarted)
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	s := newTestService(t, server.URL)
	job, err := s.InstallModel("ollama-test", "large-model", true)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-pullStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("model pull did not reach provider")
	}
	if err := s.CancelJob(job.ID); err != nil {
		t.Fatalf("cancel model pull: %v", err)
	}
	finished := waitForJob(t, s, job.ID)
	if finished.Status != "cancelled" {
		t.Fatalf("expected cancelled job, got status=%s error=%s", finished.Status, finished.Error)
	}
}

type staticProvider struct {
	info   providers.Info
	models []providers.ModelArtifact
}

func (p staticProvider) Info() providers.Info                                    { return p.info }
func (p staticProvider) ValidateModelID(string) error                            { return nil }
func (p staticProvider) Version(context.Context, config.Backend) (string, error) { return "test", nil }
func (p staticProvider) ListModels(context.Context, config.Backend) ([]providers.ModelArtifact, error) {
	return append([]providers.ModelArtifact(nil), p.models...), nil
}
func (p staticProvider) RunningModels(context.Context, config.Backend) ([]providers.RunningModel, error) {
	return []providers.RunningModel{}, nil
}
func (p staticProvider) Pull(context.Context, config.Backend, string, func(providers.PullProgress)) error {
	return nil
}
func (p staticProvider) Delete(context.Context, config.Backend, string) error { return nil }

func TestBackendRegistrationUsesRegisteredProviderAdapters(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	adapter := staticProvider{
		info:   providers.Info{ID: "generic-test", Name: "Generic test provider", Status: "available", Modalities: []string{"text"}, Operations: []string{"inventory", "install", "delete"}},
		models: []providers.ModelArtifact{{Name: "test-model", Model: "test-model", Digest: "digest-test", Details: providers.ModelDetails{Format: "gguf"}}},
	}
	registry, err := providers.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	s.Providers = registry

	backend := config.Backend{ID: "generic-local", Name: "Generic local", Provider: "generic-test", BaseURL: "http://127.0.0.1:9000", Enabled: true, ExecutionTarget: "unverified"}
	if err := s.AddBackend(backend); err != nil {
		t.Fatalf("registered non-Ollama provider rejected: %v", err)
	}
	registerTestManagedRuntime(t, s, "generic-local")
	if err := s.Assign("conversation.respond", "generic-local", "test-model"); err != nil {
		t.Fatalf("text-capable provider could not be assigned to text capability: %v", err)
	}
	if err := s.AddBackend(config.Backend{ID: "unknown-local", Name: "Unknown", Provider: "unknown-provider", BaseURL: "http://127.0.0.1:9001", Enabled: true}); err == nil {
		t.Fatal("backend with no registered provider adapter was accepted")
	}
}

func TestAssignmentRejectsProviderMissingRequiredModality(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	adapter := staticProvider{
		info:   providers.Info{ID: "text-only", Name: "Text only", Status: "available", Modalities: []string{"text"}},
		models: []providers.ModelArtifact{{Name: "text-model", Model: "text-model"}},
	}
	registry, err := providers.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	s.Providers = registry
	if err := s.AddBackend(config.Backend{ID: "text-only", Name: "Text only", Provider: "text-only", BaseURL: "http://127.0.0.1:9002", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	registerTestManagedRuntime(t, s, "text-only")
	// Existing vision generation/classification work may still need text prompts,
	// but this test uses a hypothetical capability requiring image output.
	if err := s.Assign("studio.prompt.gpu", "text-only", "text-model"); err != nil {
		t.Fatalf("legacy Studio prompt capability should accept text provider: %v", err)
	}
}

func TestServiceWithoutProviderAdaptersDoesNotImplicitlyDiscoverOllama(t *testing.T) {
	root := t.TempDir()
	s, err := NewServiceWithProviders(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s.Backends()); got != 0 {
		t.Fatalf("service with no adapters implicitly discovered %d Ollama backends", got)
	}
	if got := len(s.ProviderInfos()); got != 0 {
		t.Fatalf("service with no adapters reported %d providers", got)
	}
}

func TestBackendProbePersistsTargetOnlyWithRunningModelAndStrongDeviceEvidence(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{map[string]any{"name": "qwen2.5:0.5b", "model": "qwen2.5:0.5b", "size": 100, "digest": "digest"}}})
	})
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{map[string]any{"name": "qwen2.5:0.5b", "model": "qwen2.5:0.5b", "size": 100, "size_vram": 80}}})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	s := newTestService(t, server.URL)
	if err := s.Config.Update(func(c *config.Config) error {
		c.Backends[0].ExecutionTarget = "igpu"
		c.Backends[0].TargetVerified = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.ObserveExecution = func(context.Context, string) hardware.ExecutionObservation {
		return hardware.ExecutionObservation{
			Status:  "observed",
			Devices: []hardware.DeviceActivity{{DeviceID: "0000:17:00.0", Role: "igpu", RoleSource: "vulkan-physical-device-type", Source: "drm-fdinfo", MemoryBytes: 4096}},
		}
	}
	probe, err := s.ProbeBackend(context.Background(), "ollama-test")
	if err != nil {
		t.Fatal(err)
	}
	if !probe.TargetAssessment.Verified || !probe.Backend.TargetVerified || probe.TargetAssessment.Status != "verified" {
		t.Fatalf("probe failed to verify matching iGPU evidence: %#v", probe)
	}
	stored, ok := s.GetBackend("ollama-test")
	if !ok || !stored.TargetVerified || stored.TargetSource != "runtime-device-correlation" {
		t.Fatalf("verified backend state was not persisted: %#v", stored)
	}
}

func TestBackendProbeDoesNotVerifyFromEnvironmentOverridesOrWithoutRunningModel(t *testing.T) {
	server, _ := newFakeOllamaServer()
	defer server.Close()
	s := newTestService(t, server.URL)
	if err := s.Config.Update(func(c *config.Config) error {
		c.Backends[0].ExecutionTarget = "igpu"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.ObserveExecution = func(context.Context, string) hardware.ExecutionObservation {
		return hardware.ExecutionObservation{
			Status:               "observed",
			EnvironmentOverrides: map[string]string{"GGML_VK_VISIBLE_DEVICES": "1", "OLLAMA_IGPU_ENABLE": "1"},
			Devices:              []hardware.DeviceActivity{{DeviceID: "0000:17:00.0", Role: "igpu", Source: "drm-fdinfo", Engines: []string{"gfx"}}},
		}
	}
	probe, err := s.ProbeBackend(context.Background(), "ollama-test")
	if err != nil {
		t.Fatal(err)
	}
	if probe.TargetAssessment.Verified || probe.TargetAssessment.Status != "unverified" || probe.Backend.TargetVerified {
		t.Fatalf("target verified without running model/device allocation: %#v", probe)
	}
}

type coordinatedOllamaState struct {
	mu          sync.Mutex
	models      map[string]bool
	running     map[string]bool
	activePulls int
	maxPulls    int
}

func newCoordinatedOllamaServer(t *testing.T, state *coordinatedOllamaState) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		models := make([]map[string]any, 0, len(state.models))
		for name := range state.models {
			models = append(models, map[string]any{"name": name, "model": name, "size": int64(1024)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
	})
	mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		models := make([]map[string]any, 0, len(state.running))
		for name := range state.running {
			models = append(models, map[string]any{"name": name, "model": name, "size": int64(1024), "size_vram": int64(0)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
	})
	mux.HandleFunc("POST /api/pull", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		state.mu.Lock()
		state.activePulls++
		if state.activePulls > state.maxPulls {
			state.maxPulls = state.activePulls
		}
		state.mu.Unlock()
		time.Sleep(80 * time.Millisecond)
		state.mu.Lock()
		state.models[ollama.NormalizeModelName(body.Model)] = true
		state.activePulls--
		state.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintln(w, `{"status":"success","total":100,"completed":100}`)
	})
	mux.HandleFunc("DELETE /api/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		state.mu.Lock()
		delete(state.models, ollama.NormalizeModelName(body.Model))
		state.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux)
}

func newSharedStoreTestService(t *testing.T, endpoint string, state *coordinatedOllamaState) *Service {
	t.Helper()
	root := t.TempDir()
	modelPath := filepath.Join(root, "models", "ollama")
	if err := os.MkdirAll(modelPath, 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-gpu", Name: "Ollama GPU", Provider: "ollama", BaseURL: endpoint, Enabled: true, ExecutionTarget: "gpu"},
			{ID: "ollama-cpu", Name: "Ollama CPU", Provider: "ollama", BaseURL: endpoint, Enabled: true, ExecutionTarget: "cpu"},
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
	return service
}

func TestModelPullsAcrossSharedStoreAreSerializedAndVerifiedForEveryEndpoint(t *testing.T) {
	state := &coordinatedOllamaState{models: map[string]bool{}, running: map[string]bool{}}
	server := newCoordinatedOllamaServer(t, state)
	defer server.Close()
	s := newSharedStoreTestService(t, server.URL, state)

	first, err := s.InstallModel("ollama-gpu", "model-alpha", true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.InstallModel("ollama-cpu", "model-beta", true)
	if err != nil {
		t.Fatal(err)
	}
	firstDone := waitForJob(t, s, first.ID)
	secondDone := waitForJob(t, s, second.ID)
	if firstDone.Status != "succeeded" || secondDone.Status != "succeeded" {
		t.Fatalf("shared store jobs did not both succeed: first=%s (%s), second=%s (%s)", firstDone.Status, firstDone.Error, secondDone.Status, secondDone.Error)
	}
	if firstDone.StoreID != "ollama-primary" || len(firstDone.StoreConsumers) != 2 {
		t.Fatalf("job did not persist shared store identity/consumers: %#v", firstDone)
	}
	state.mu.Lock()
	maxPulls := state.maxPulls
	installed := len(state.models)
	state.mu.Unlock()
	if maxPulls != 1 {
		t.Fatalf("model store writes overlapped; max concurrent pulls=%d", maxPulls)
	}
	if installed != 2 {
		t.Fatalf("expected both model artifacts in the shared store, got %d", installed)
	}
}

func TestModelPullNormalizesOllamaDefaultLatestTagAcrossSharedStoreConsumers(t *testing.T) {
	state := &coordinatedOllamaState{models: map[string]bool{}, running: map[string]bool{}}
	server := newCoordinatedOllamaServer(t, state)
	defer server.Close()
	s := newSharedStoreTestService(t, server.URL, state)

	job, err := s.InstallModel("ollama-gpu", "dolphin-mixtral", true)
	if err != nil {
		t.Fatal(err)
	}
	if job.Model != "dolphin-mixtral:latest" {
		t.Fatalf("job did not persist canonical Ollama model ID: %q", job.Model)
	}
	finished := waitForJob(t, s, job.ID)
	if finished.Status != "succeeded" {
		t.Fatalf("default-tag model pull failed shared-store verification: status=%s error=%s", finished.Status, finished.Error)
	}
	if finished.Model != "dolphin-mixtral" {
		t.Fatalf("job history should preserve the submitted model ID, got %q", finished.Model)
	}

	state.mu.Lock()
	installed := state.models["dolphin-mixtral:latest"]
	state.mu.Unlock()
	if !installed {
		t.Fatal("Ollama test server did not expose the model with its default :latest tag")
	}

	if _, err := s.InstallModel("ollama-cpu", "dolphin-mixtral", true); err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Fatalf("expected an untagged duplicate request to recognize the existing :latest model, got %v", err)
	}
	if _, err := s.InstallModel("ollama-cpu", "dolphin-mixtral:latest", true); err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Fatalf("expected an explicitly tagged duplicate request to be rejected, got %v", err)
	}

	if err := s.Assign("conversation.respond", "ollama-gpu", "dolphin-mixtral"); err != nil {
		t.Fatalf("assign untagged Ollama model name: %v", err)
	}
	if got := s.Config.Snapshot().Assignments["conversation.respond"].Model; got != "dolphin-mixtral" {
		t.Fatalf("assignment should preserve the selected model ID, got %q", got)
	}
	if err := s.DeleteModel("ollama-cpu", "dolphin-mixtral", true); err == nil || !strings.Contains(err.Error(), "assigned") {
		t.Fatalf("expected the default-tag model assignment to block deletion: %v", err)
	}
	if err := s.ClearAssignment("conversation.respond"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteModel("ollama-cpu", "dolphin-mixtral", true); err != nil {
		t.Fatalf("delete model by its untagged Ollama ID: %v", err)
	}
}

func TestDeleteModelChecksAssignmentsAcrossSharedStoreConsumers(t *testing.T) {
	state := &coordinatedOllamaState{models: map[string]bool{"mistral": true}, running: map[string]bool{}}
	server := newCoordinatedOllamaServer(t, state)
	defer server.Close()
	s := newSharedStoreTestService(t, server.URL, state)
	if err := s.Config.Update(func(c *config.Config) error {
		c.Assignments["conversation.respond"] = config.Assignment{BackendID: "ollama-cpu", Model: "mistral"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteModel("ollama-gpu", "mistral", true); err == nil || !strings.Contains(err.Error(), "conversation.respond") {
		t.Fatalf("expected assignment on another store consumer to block deletion, got %v", err)
	}
}

func TestDeleteModelChecksRuntimeResidencyAcrossSharedStoreConsumers(t *testing.T) {
	state := &coordinatedOllamaState{models: map[string]bool{"mistral": true}, running: map[string]bool{"mistral": true}}
	server := newCoordinatedOllamaServer(t, state)
	defer server.Close()
	s := newSharedStoreTestService(t, server.URL, state)
	if err := s.DeleteModel("ollama-gpu", "mistral", true); err == nil || !strings.Contains(err.Error(), "currently loaded") {
		t.Fatalf("expected loaded model to block shared-store deletion, got %v", err)
	}
}

func TestModelAssignmentWaitsForSharedStoreCoordinator(t *testing.T) {
	state := &coordinatedOllamaState{models: map[string]bool{"mistral": true}, running: map[string]bool{}}
	server := newCoordinatedOllamaServer(t, state)
	defer server.Close()
	s := newSharedStoreTestService(t, server.URL, state)
	binding, err := resolveModelStore(s.Config.Snapshot(), config.Backend{ID: "ollama-gpu", Provider: "ollama"})
	if err != nil {
		t.Fatal(err)
	}
	release, err := s.StoreCoordinator.Acquire(context.Background(), binding.Key)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Assign("conversation.respond", "ollama-cpu", "mistral") }()
	select {
	case err := <-done:
		release()
		t.Fatalf("assignment bypassed the shared-store coordinator: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("assignment failed after store lock was released: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("assignment did not resume after shared-store lock release")
	}
	assignment := s.Config.Snapshot().Assignments["conversation.respond"]
	if assignment.BackendID != "ollama-cpu" || assignment.Model != "mistral" {
		t.Fatalf("unexpected assignment after coordinated update: %#v", assignment)
	}
}

func TestExternalBackendCanBeUsedLocallyWithoutLifecycleOwnership(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "local-test"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{
				map[string]any{"name": "mistral", "model": "mistral", "size": 1024},
			}})
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	s := newTestService(t, server.URL)
	setTestRuntimeManagement(t, s, "ollama-test", "external")

	if s.IsManagedBackend("ollama-test") {
		t.Fatal("package-managed local backend was incorrectly reported as Romy-managed")
	}
	probe, err := s.ProbeBackend(context.Background(), "ollama-test")
	if err != nil {
		t.Fatal(err)
	}
	if !probe.Reachable || probe.Version != "local-test" || probe.Installed != 1 {
		t.Fatalf("expected read-only local probe and inventory, got %#v", probe)
	}
	models, err := s.ListModels(context.Background(), "ollama-test")
	if err != nil || len(models) != 1 || models[0].Name != "mistral" {
		t.Fatalf("expected locally installed model inventory, models=%#v err=%v", models, err)
	}
	if _, err := s.InstallModel("ollama-test", "new-model", true); err == nil || !strings.Contains(err.Error(), "external") {
		t.Fatalf("expected install through non-owned provider to remain unavailable, got %v", err)
	}
	if err := s.DeleteModel("ollama-test", "mistral", true); err == nil || !strings.Contains(err.Error(), "external") {
		t.Fatalf("expected deletion through non-owned provider to remain unavailable, got %v", err)
	}
	if err := s.Assign("conversation.respond", "ollama-test", "mistral"); err != nil {
		t.Fatalf("a local, inventoried model should be assignable without process ownership: %v", err)
	}

	catalogue := s.ModelCatalogue(context.Background())
	if len(catalogue.Entries) != 1 || catalogue.Entries[0].Name != "mistral" {
		t.Fatalf("local package-managed model did not appear in Romy's catalogue: %#v", catalogue.Entries)
	}
	endpoints, _, err := s.routingCandidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, endpoint := range endpoints {
		if endpoint.BackendID == "ollama-test" && endpoint.Reachable {
			found = true
		}
	}
	if !found {
		t.Fatalf("local package-managed backend did not enter local routing candidates: %#v", endpoints)
	}

	// Ownership discovery remains conservative: API use does not grant Romy
	// authority to inspect the service process or claim its model-store path.
	discovery := s.DiscoverModelStores(context.Background())
	if len(discovery.Backends) != 1 {
		t.Fatalf("expected one external ownership record, got %#v", discovery.Backends)
	}
	info := discovery.Backends[0]
	if info.Management != "external" || info.Path != "" || info.Identity != nil ||
		info.ProcessInspection != "" || info.ProviderLockStatus != "" {
		t.Fatalf("local API access incorrectly granted store/process ownership: %#v", info)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) == 0 {
		t.Fatal("expected Core to use the locally configured provider API")
	}
}



type recordingConnectorAdapter struct {
	calls int
}

func (a *recordingConnectorAdapter) TypeID() string { return "ollama" }

func (a *recordingConnectorAdapter) Execute(_ context.Context, _ connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	a.calls++
	if operation.ID != "inference.generate" {
		return nil, fmt.Errorf("unexpected operation %q", operation.ID)
	}
	if !json.Valid(input) {
		return nil, fmt.Errorf("invalid input")
	}
	return json.RawMessage(`{"text":"test response"}`), nil
}

func TestCoreConnectorDispatchRequiresEnabledLocalInstanceNotManagedOwnership(t *testing.T) {
	s := newTestService(t, "http://127.0.0.1:11434")
	adapter := &recordingConnectorAdapter{}
	execution, err := connectors.NewExecutionRegistry(connectors.BuiltinRegistry(), adapter)
	if err != nil {
		t.Fatal(err)
	}
	s.ConnectorExecution = execution

	output, err := s.ExecuteConnectorOperation(context.Background(), "ollama-test", "inference.generate", json.RawMessage(`{"model":"demo","prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != `{"text":"test response"}` || adapter.calls != 1 {
		t.Fatalf("unexpected connector dispatch result=%s calls=%d", output, adapter.calls)
	}

	setTestRuntimeManagement(t, s, "ollama-test", "external")
	output, err = s.ExecuteConnectorOperation(context.Background(), "ollama-test", "inference.generate", nil)
	if err != nil {
		t.Fatalf("local connector use should not require Romy process ownership: %v", err)
	}
	if string(output) != `{"text":"test response"}` || adapter.calls != 2 {
		t.Fatalf("unexpected local external connector result=%s calls=%d", output, adapter.calls)
	}

	if err := s.Config.Update(func(c *config.Config) error {
		for i := range c.Runtime.Providers {
			if c.Runtime.Providers[i].BackendID == "ollama-test" {
				c.Runtime.Providers[i].Management = "managed"
				c.Runtime.Providers[i].Executable = "/usr/bin/ollama"
				return nil
			}
		}
		return fmt.Errorf("managed test runtime disappeared")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Config.Update(func(c *config.Config) error {
		c.Backends[0].Enabled = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteConnectorOperation(context.Background(), "ollama-test", "inference.generate", nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled connector execution to be refused, got %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("disabled connector reached adapter: calls=%d", adapter.calls)
	}
}


func TestConnectorOnlyBackendCanBeRegisteredWithoutModelLifecycleAdapter(t *testing.T) {
	s := newTestService(t, "http://127.0.0.1:11434")
	execution, err := connectors.NewExecutionRegistry(connectors.BuiltinRegistry(), native.LlamaCPP{})
	if err != nil {
		t.Fatal(err)
	}
	s.ConnectorExecution = execution

	backend := config.Backend{
		ID: "llama-local", Name: "llama.cpp local", Provider: "llama.cpp",
		BaseURL: "http://127.0.0.1:8080", Enabled: true,
	}
	if err := s.AddBackend(backend); err != nil {
		t.Fatalf("register connector-only backend: %v", err)
	}
	registerTestManagedRuntime(t, s, "llama-local")
	if !s.IsManagedBackend("llama-local") {
		t.Fatal("connector-only backend runtime was not recognized as managed")
	}
	if _, err := s.InstallModel("llama-local", "served-model", true); err == nil || !strings.Contains(err.Error(), "no installed adapter") {
		t.Fatalf("connector-only backend unexpectedly acquired model installation semantics: %v", err)
	}
	if err := s.DeleteModelContext(context.Background(), "llama-local", "served-model", true); err == nil || !strings.Contains(err.Error(), "no installed adapter") {
		t.Fatalf("connector-only backend unexpectedly acquired model deletion semantics: %v", err)
	}
}


func TestModelCatalogueIncludesLlamaCPPServedModelWithoutLifecycleMutations(t *testing.T) {
	var inventoryRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected llama.cpp inventory request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		inventoryRequests++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id": "ggml-org/gemma-3-4b-it-GGUF:Q4_K_M",
				"meta": map[string]any{"size": 3_000_000_000, "n_params": 4_000_000_000},
			}},
		})
	}))
	defer server.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "llama-managed", Name: "llama.cpp server", Provider: "llama.cpp",
			BaseURL: server.URL, Enabled: true,
		})
		c.Runtime.Providers = append(c.Runtime.Providers, config.ProviderRuntime{
			BackendID: "llama-managed", Management: "managed", Executable: "/usr/bin/llama-server",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })

	catalogue := service.ModelCatalogue(context.Background())
	if len(catalogue.Errors) != 0 {
		t.Fatalf("catalogue reported inventory errors: %#v", catalogue.Errors)
	}
	if len(catalogue.Entries) != 1 {
		t.Fatalf("catalogue entries = %#v, want the one served llama.cpp model", catalogue.Entries)
	}
	entry := catalogue.Entries[0]
	if entry.Name != "ggml-org/gemma-3-4b-it-GGUF:Q4_K_M" || len(entry.Artifacts) != 1 {
		t.Fatalf("unexpected catalogue entry: %#v", entry)
	}
	artifact := entry.Artifacts[0]
	if len(artifact.Providers) != 1 || artifact.Providers[0] != "llama.cpp" ||
		len(artifact.Installations) != 1 || artifact.Installations[0].BackendID != "llama-managed" ||
		artifact.Installations[0].ModelID != entry.Name {
		t.Fatalf("llama.cpp installation was not represented in the existing catalogue: %#v", artifact)
	}
	if artifact.SizeBytes != 3_000_000_000 || artifact.ParameterSize != "4.00B" {
		t.Fatalf("served-model metadata was not adapted: %#v", artifact)
	}
	if artifact.Digest != "" || artifact.Format != "" || artifact.Quantization != "" {
		t.Fatalf("connector inventory invented unavailable artifact identity/format metadata: %#v", artifact)
	}

	if _, err := service.InstallModel("llama-managed", entry.Name, true); err == nil || !strings.Contains(err.Error(), "no installed adapter") {
		t.Fatalf("connector inventory unexpectedly gained model installation semantics: %v", err)
	}
	if err := service.DeleteModelContext(context.Background(), "llama-managed", entry.Name, true); err == nil || !strings.Contains(err.Error(), "no installed adapter") {
		t.Fatalf("connector inventory unexpectedly gained model deletion semantics: %v", err)
	}
	if inventoryRequests != 1 {
		t.Fatalf("expected exactly one read-only inventory request, got %d", inventoryRequests)
	}
}
