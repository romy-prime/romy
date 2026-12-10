package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestConnectorChatAPIUsesExternalOllamaAndLlamaCPP(t *testing.T) {
	var mu sync.Mutex
	var calledPaths []string
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calledPaths = append(calledPaths, r.URL.Path)
		mu.Unlock()
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body["model"] != "served-model" || body["stream"] != false {
			http.Error(w, "invalid native chat request", http.StatusBadRequest)
			return
		}
		messages, ok := body["messages"].([]any)
		if !ok || len(messages) != 2 {
			http.Error(w, "invalid messages", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/chat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{"role": "assistant", "content": "external Ollama answer"},
				"done":    true, "done_reason": "stop", "prompt_eval_count": 2, "eval_count": 2,
			})
		case "/v1/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message":       map[string]any{"role": "assistant", "content": "external llama.cpp answer"},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{"prompt_tokens": 2, "completion_tokens": 2, "total_tokens": 4},
			})
		default:
			http.NotFound(w, r)
		}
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
	for _, test := range []struct {
		id   string
		want string
	}{
		{id: "ollama-external", want: "external Ollama answer"},
		{id: "llama-external", want: "external llama.cpp answer"},
	} {
		response := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/"+test.id+"/inference/chat", request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s chat status = %d, body=%s", test.id, response.Code, response.Body.String())
		}
		var result struct {
			OK     bool                    `json:"ok"`
			Result connectors.ChatResponse `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !result.OK || result.Result.Message.Role != "assistant" ||
			result.Result.Message.Content != test.want || !result.Result.Done {
			t.Fatalf("%s chat result = %#v", test.id, result)
		}
	}
	invalid := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-external/inference/chat", map[string]any{
		"model": "served-model", "messages": []any{map[string]any{"role": "tool", "content": "not in v1"}},
	})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid external chat request status = %d, body=%s", invalid.Code, invalid.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calledPaths) != 2 || calledPaths[0] != "/api/chat" || calledPaths[1] != "/v1/chat/completions" {
		t.Fatalf("native chat endpoints called = %#v", calledPaths)
	}
}
