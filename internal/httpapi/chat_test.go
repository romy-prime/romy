package httpapi

import (
	"context"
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

func TestConnectorChatAPIRejectsExternalOllamaAndLlamaCPP(t *testing.T) {
	requestPaths := []string{}
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPaths = append(requestPaths, r.URL.Path)
		http.Error(w, "unexpected external request", http.StatusInternalServerError)
	}))
	defer native.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-external", Name: "External Ollama", Provider: "ollama", BaseURL: native.URL, Enabled: true},
			{ID: "llama-external", Name: "External llama.cpp", Provider: "llama.cpp", BaseURL: native.URL, Enabled: true},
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
		"model": "served-model",
		"messages": []any{
			map[string]any{"role": "system", "content": "Be concise."},
			map[string]any{"role": "user", "content": "Hello."},
		},
		"max_tokens": 48,
	}
	for _, id := range []string{"ollama-external", "llama-external"} {
		response := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/"+id+"/inference/chat", request)
		if response.Code != http.StatusConflict {
			t.Fatalf("%s chat status = %d, want %d; body=%s", id, response.Code, http.StatusConflict, response.Body.String())
		}
	}
	if len(requestPaths) != 0 {
		t.Fatalf("external endpoints were contacted despite ownership rejection: %#v", requestPaths)
	}
}
