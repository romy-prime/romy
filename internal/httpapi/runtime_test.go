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
)

func newRuntimeTestHandler(t *testing.T) http.Handler {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{ID: "test-ollama", Name: "Test Ollama", Provider: "ollama", BaseURL: "http://127.0.0.1:1", Enabled: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestRuntimeAPIKeepsExistingBackendsExternalByDefault(t *testing.T) {
	handler := newRuntimeTestHandler(t)
	got := requestJSON(t, handler, http.MethodGet, "/api/v1/runtime", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", got.Code, got.Body.String())
	}
	var response struct {
		Runtime struct {
			Mode      string `json:"mode"`
			Providers []struct {
				BackendID  string `json:"backend_id"`
				Management string `json:"management"`
				State      string `json:"state"`
			} `json:"providers"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Runtime.Mode != "single-user" {
		t.Fatalf("mode = %q", response.Runtime.Mode)
	}
	if len(response.Runtime.Providers) != 1 || response.Runtime.Providers[0].Management != "external" || response.Runtime.Providers[0].State != "external" {
		t.Fatalf("existing endpoint should be external by default: %#v", response.Runtime.Providers)
	}
}

func TestRuntimeAPIRegistersAndRefusesLifecycleForExternalBackend(t *testing.T) {
	handler := newRuntimeTestHandler(t)
	registered := requestJSON(t, handler, http.MethodPost, "/api/v1/runtime/providers", config.ProviderRuntime{BackendID: "test-ollama", Management: "external"})
	if registered.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body=%s", registered.Code, registered.Body.String())
	}
	started := requestJSON(t, handler, http.MethodPost, "/api/v1/runtime/providers/test-ollama/start", map[string]any{})
	if started.Code != http.StatusConflict {
		t.Fatalf("start status = %d, want 409, body=%s", started.Code, started.Body.String())
	}
	stopped := requestJSON(t, handler, http.MethodPost, "/api/v1/runtime/providers/test-ollama/stop", map[string]any{})
	if stopped.Code != http.StatusConflict {
		t.Fatalf("stop status = %d, want 409, body=%s", stopped.Code, stopped.Body.String())
	}
}

func TestRuntimeAPIRejectsUnsafeManagedEnvironment(t *testing.T) {
	handler := newRuntimeTestHandler(t)
	registered := requestJSON(t, handler, http.MethodPost, "/api/v1/runtime/providers", config.ProviderRuntime{
		BackendID: "test-ollama", Management: "managed", Executable: "/usr/bin/ollama",
		Environment: map[string]string{"LD_PRELOAD": "/tmp/inject.so"},
	})
	if registered.Code != http.StatusBadRequest {
		t.Fatalf("register status = %d, want 400, body=%s", registered.Code, registered.Body.String())
	}

func TestExternalBackendIsAwarenessOnlyAcrossManagerAPIs(t *testing.T) {
	requestCount := 0
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	}))
	defer external.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{{
			ID: "external-ollama", Name: "External Ollama", Provider: "ollama",
			BaseURL: external.URL, Enabled: true,
		}}
		c.Runtime = config.RuntimeSettings{
			Mode: "system",
			Providers: []config.ProviderRuntime{{
				BackendID: "external-ollama", Management: "external",
			}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service, err := app.NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/backends/external-ollama/probe", nil},
		{http.MethodGet, "/api/v1/backends/external-ollama/models", nil},
		{http.MethodPost, "/api/v1/backends/external-ollama/models/install", map[string]any{"model": "mistral", "approved": true}},
		{http.MethodPost, "/api/v1/backends/external-ollama/models/delete", map[string]any{"model": "mistral", "approved": true}},
		{http.MethodPut, "/api/v1/models/assignments/conversation.respond", map[string]any{"backend_id": "external-ollama", "model": "mistral"}},
	} {
		got := requestJSON(t, handler, tc.method, tc.path, tc.body)
		if got.Code != http.StatusConflict {
			t.Fatalf("%s %s status = %d, want 409, body=%s", tc.method, tc.path, got.Code, got.Body.String())
		}
	}

	for _, path := range []string{
		"/api/v1/models",
		"/api/v1/models/catalog",
		"/api/v1/settings/model-storage/discovery",
		"/api/v1/router/plan",
	} {
		method := http.MethodGet
		var body any
		if path == "/api/v1/router/plan" {
			method = http.MethodPost
			body = map[string]any{"task": "write a short note"}
		}
		got := requestJSON(t, handler, method, path, body)
		if got.Code != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200, body=%s", method, path, got.Code, got.Body.String())
		}
	}
	if requestCount != 0 {
		t.Fatalf("Romy made %d requests to the external service; expected none", requestCount)
	}
}

}
