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


func TestConnectorTypeAPIListsProfilesAndReturnsNativeMappings(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types", nil)
	if response.Code != http.StatusOK { t.Fatalf("list connector types status = %d, body=%s", response.Code, response.Body.String()) }
	var listing struct {
		OK bool `json:"ok"`
		Types []struct { ID string `json:"id"` } `json:"connector_types"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil { t.Fatal(err) }
	if !listing.OK || len(listing.Types) != 2 || listing.Types[0].ID != "llama.cpp" || listing.Types[1].ID != "ollama" {
		t.Fatalf("unexpected connector type list: %#v", listing)
	}

	response = requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types/llama.cpp", nil)
	if response.Code != http.StatusOK { t.Fatalf("get llama.cpp type status = %d, body=%s", response.Code, response.Body.String()) }
	var profile struct {
		ID string `json:"id"`
		Operations []struct {
			ID string `json:"id"`
			Support string `json:"support"`
			Bindings []struct { Path string `json:"path"` } `json:"native_bindings"`
		} `json:"operations"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil { t.Fatal(err) }
	if profile.ID != "llama.cpp" { t.Fatalf("unexpected connector profile: %#v", profile) }
	foundChat := false
	foundUnsupportedInstall := false
	for _, operation := range profile.Operations {
		if operation.ID == "inference.chat" && len(operation.Bindings) == 1 && operation.Bindings[0].Path == "/v1/chat/completions" { foundChat = true }
		if operation.ID == "resource.models.install" && operation.Support == "unsupported" { foundUnsupportedInstall = true }
	}
	if !foundChat || !foundUnsupportedInstall { t.Fatalf("llama.cpp profile omitted native mapping or unsupported lifecycle fact: %#v", profile.Operations) }

	response = requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types/not-installed", nil)
	if response.Code != http.StatusNotFound { t.Fatalf("unknown connector type status = %d, want 404", response.Code) }
}
