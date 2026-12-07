package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/providers"
)

func TestRouterPlanAPIIsReadOnlyAndReportsDispatcher(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "test"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{
				map[string]any{"name": "qwen2.5:0.5b", "model": "qwen2.5:0.5b", "size": 400_000_000, "details": map[string]any{"format": "gguf", "parameter_size": "0.5B"}},
				map[string]any{"name": "qwen2.5-coder:1.5b", "model": "qwen2.5-coder:1.5b", "size": 980_000_000, "details": map[string]any{"format": "gguf", "parameter_size": "1.5B"}},
			}})
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		case "/api/generate":
			var request struct {
				Model  string         `json:"model"`
				Format map[string]any `json:"format"`
				Stream bool           `json:"stream"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if request.Model != "qwen2.5:0.5b" || request.Format["type"] != "object" || request.Stream {
				http.Error(w, "unexpected dispatcher request", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"response": `{"intent":"proofread","summary":"Use the local text capability","steps":[{"capability_id":"text.proofread","backend_id":"test-backend","model":"qwen2.5-coder:1.5b"}],"confidence":0.9}`})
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
		c.Backends = []config.Backend{{ID: "test-backend", Name: "Test backend", Provider: "ollama", BaseURL: backend.URL, Enabled: true, ExecutionTarget: "cpu"}}
		modelPath := filepath.Join(root, "models")
		c.ModelStorage.Stores = []config.ProviderModelStore{{ID: "test-store", Provider: "ollama", Path: modelPath, Enabled: true, Managed: true}}
		c.Runtime = config.RuntimeSettings{Mode: "system", Providers: []config.ProviderRuntime{{
			BackendID: "test-backend", Management: "managed", Executable: "/usr/bin/ollama",
			Environment: map[string]string{"OLLAMA_MODELS": modelPath},
		}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := requestJSON(t, handler, http.MethodPost, "/api/v1/router/plan", map[string]string{"task": "Proofread this text and preserve the meaning."})
	if response.Code != http.StatusOK {
		t.Fatalf("router plan status = %d, body=%s", response.Code, response.Body.String())
	}
	var result struct {
		OK               bool `json:"ok"`
		ExecutionStarted bool `json:"execution_started"`
		Plan             struct {
			Feasible            bool   `json:"feasible"`
			RequiresApproval    bool   `json:"requires_approval"`
			DispatcherBackendID string `json:"dispatcher_backend_id"`
			DispatcherModel     string `json:"dispatcher_model"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.ExecutionStarted || !result.Plan.Feasible || !result.Plan.RequiresApproval {
		t.Fatalf("router endpoint must return an approval-gated read-only plan: %#v", result)
	}
	if result.Plan.DispatcherBackendID != "test-backend" || result.Plan.DispatcherModel != "qwen2.5:0.5b" {
		t.Fatalf("unexpected dispatcher selection: %#v", result.Plan)
	}
}
