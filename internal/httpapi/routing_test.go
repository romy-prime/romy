package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/connectors"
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
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("list connector types status = %d, body=%s", response.Code, response.Body.String())
	}
	var listing struct {
		OK    bool `json:"ok"`
		Types []struct {
			ID string `json:"id"`
		} `json:"connector_types"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if !listing.OK || len(listing.Types) != 5 || listing.Types[0].ID != "comfyui" || listing.Types[1].ID != "llama.cpp" || listing.Types[2].ID != "ollama" || listing.Types[3].ID != "sglang" || listing.Types[4].ID != "vllm" {
		t.Fatalf("unexpected connector type list: %#v", listing)
	}

	response = requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types/llama.cpp", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("get llama.cpp type status = %d, body=%s", response.Code, response.Body.String())
	}
	var profile struct {
		ID         string `json:"id"`
		Operations []struct {
			ID            string `json:"id"`
			Support       string `json:"support"`
			RequestSchema *struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			} `json:"request_schema"`
			ResponseSchema *struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			} `json:"response_schema"`
			Bindings []struct {
				Path string `json:"path"`
			} `json:"native_bindings"`
		} `json:"operations"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.ID != "llama.cpp" {
		t.Fatalf("unexpected connector profile: %#v", profile)
	}
	foundChat := false
	foundUnsupportedInstall := false
	foundGenerateContract := false
	for _, operation := range profile.Operations {
		if operation.ID == "inference.chat" && len(operation.Bindings) == 1 && operation.Bindings[0].Path == "/v1/chat/completions" {
			foundChat = true
		}
		if operation.ID == "resource.models.install" && operation.Support == "unsupported" {
			foundUnsupportedInstall = true
		}
		if operation.ID == "inference.generate" &&
			operation.RequestSchema != nil && operation.ResponseSchema != nil &&
			operation.RequestSchema.ID == "romy.inference.generate.request" &&
			operation.RequestSchema.Version == "1" &&
			operation.ResponseSchema.ID == "romy.inference.generate.response" &&
			operation.ResponseSchema.Version == "1" {
			foundGenerateContract = true
		}
	}
	if !foundChat || !foundUnsupportedInstall || !foundGenerateContract {
		t.Fatalf("llama.cpp profile omitted a native mapping, unsupported lifecycle fact, or typed common contract: %#v", profile.Operations)
	}

	response = requestJSON(t, handler, http.MethodGet, "/api/v1/connector-types/not-installed", nil)
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown connector type status = %d, want 404", response.Code)
	}
}

func TestConnectorInstanceAPISeparatesDeclarationFromObservation(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{
			ID: "llama-local", Name: "llama.cpp local", Provider: "llama.cpp",
			BaseURL: "http://user:secret@127.0.0.1:8080", Enabled: true,
		}}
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

	listed := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list connectors status = %d, body=%s", listed.Code, listed.Body.String())
	}
	var response struct {
		Connectors []struct {
			ID           string `json:"id"`
			TypeID       string `json:"type_id"`
			Ownership    string `json:"ownership"`
			Connectivity string `json:"connectivity"`
			BaseURL      string `json:"base_url"`
		} `json:"connectors"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Connectors) != 1 {
		t.Fatalf("unexpected connector instances: %#v", response.Connectors)
	}
	instance := response.Connectors[0]
	if instance.ID != "llama-local" || instance.TypeID != "llama.cpp" || instance.Ownership != "external" || instance.Connectivity != "unknown" {
		t.Fatalf("instance state conflated ownership or verification: %#v", instance)
	}
	if strings.Contains(instance.BaseURL, "secret") {
		t.Fatalf("connector response leaked URL credentials: %q", instance.BaseURL)
	}

	capabilities := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors/llama-local/capabilities", nil)
	if capabilities.Code != http.StatusOK {
		t.Fatalf("connector capabilities status = %d, body=%s", capabilities.Code, capabilities.Body.String())
	}
	var capabilityResponse struct {
		Capabilities []struct {
			OperationID string `json:"operation_id"`
			Declared    string `json:"declared"`
			Observed    string `json:"observed"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(capabilities.Body.Bytes(), &capabilityResponse); err != nil {
		t.Fatal(err)
	}
	foundUnsupportedInstall := false
	for _, capability := range capabilityResponse.Capabilities {
		if capability.OperationID == "resource.models.install" {
			foundUnsupportedInstall = capability.Declared == "unsupported" && capability.Observed == "unknown"
		}
	}
	if !foundUnsupportedInstall {
		t.Fatalf("expected declared unsupported / observed unknown model install capability: %#v", capabilityResponse.Capabilities)
	}
}

func TestConnectorGenerateAPIUsesNativeOllamaAndLlamaCPPAdapters(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	nativeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body["stream"] != false || body["model"] == nil || body["prompt"] == nil {
			http.Error(w, "invalid common generation translation", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": "ollama result", "done": true, "prompt_eval_count": 2, "eval_count": 3,
			})
		case "/v1/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"text": "llama.cpp result", "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 2, "completion_tokens": 3, "total_tokens": 5},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer nativeServer.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-managed", Name: "Ollama", Provider: "ollama", BaseURL: nativeServer.URL, Enabled: true},
			{ID: "llama-managed", Name: "llama.cpp", Provider: "llama.cpp", BaseURL: nativeServer.URL, Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-managed", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "llama-managed", Management: "managed", Executable: "/usr/bin/llama-server"},
		}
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

	request := map[string]any{
		"model": "served-model", "prompt": "hello",
		"temperature": 0.2, "top_p": 0.9, "max_tokens": 48, "stop": []string{"END"},
	}
	for _, test := range []struct {
		id       string
		wantText string
	}{
		{id: "ollama-managed", wantText: "ollama result"},
		{id: "llama-managed", wantText: "llama.cpp result"},
	} {
		response := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/"+test.id+"/inference/generate", request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s generation status = %d, body=%s", test.id, response.Code, response.Body.String())
		}
		var result struct {
			OK     bool                        `json:"ok"`
			Result connectors.GenerateResponse `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !result.OK || result.Result.Text != test.wantText || !result.Result.Done {
			t.Fatalf("%s normalized result = %#v", test.id, result)
		}
	}

	invalid := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-managed/inference/generate", map[string]any{"model": "demo"})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid generation request status = %d, body=%s", invalid.Code, invalid.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/api/generate" || paths[1] != "/v1/completions" {
		t.Fatalf("native endpoint calls = %#v", paths)
	}
}

func TestUnifiedCatalogueAPIIncludesConnectorOnlyLlamaCPPInventory(t *testing.T) {
	nativeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id":   "served-alias",
				"meta": map[string]any{"size": 2_000_000_000, "n_params": 7_000_000_000},
			}},
		})
	}))
	defer nativeServer.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{
			ID: "llama-managed", Name: "llama.cpp", Provider: "llama.cpp",
			BaseURL: nativeServer.URL, Enabled: true,
		}}
		c.Runtime.Providers = []config.ProviderRuntime{{
			BackendID: "llama-managed", Management: "managed", Executable: "/usr/bin/llama-server",
		}}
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

	response := requestJSON(t, handler, http.MethodGet, "/api/v1/models/catalog", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("unified catalogue status = %d, body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		OK        bool `json:"ok"`
		Catalogue struct {
			Entries []struct {
				Name      string `json:"name"`
				Artifacts []struct {
					Providers     []string `json:"providers"`
					ParameterSize string   `json:"parameter_size"`
					Installations []struct {
						BackendID string `json:"backend_id"`
						ModelID   string `json:"model_id"`
					} `json:"installations"`
				} `json:"artifacts"`
			} `json:"entries"`
			Errors []any `json:"errors"`
		} `json:"catalogue"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.OK || len(payload.Catalogue.Errors) != 0 || len(payload.Catalogue.Entries) != 1 {
		t.Fatalf("unexpected catalogue API result: %#v", payload)
	}
	entry := payload.Catalogue.Entries[0]
	if entry.Name != "served-alias" || len(entry.Artifacts) != 1 {
		t.Fatalf("unexpected llama.cpp catalogue entry: %#v", entry)
	}
	artifact := entry.Artifacts[0]
	if len(artifact.Providers) != 1 || artifact.Providers[0] != "llama.cpp" ||
		artifact.ParameterSize != "7.00B" || len(artifact.Installations) != 1 ||
		artifact.Installations[0].BackendID != "llama-managed" ||
		artifact.Installations[0].ModelID != "served-alias" {
		t.Fatalf("unexpected llama.cpp artifact in Manager catalogue response: %#v", artifact)
	}
}
