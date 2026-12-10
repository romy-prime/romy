package native

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"romy/internal/connectors"
)

func TestOllamaAndLlamaCPPExecuteTypedChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if request["model"] != "served-model" || request["stream"] != false {
			t.Errorf("unexpected chat request: %#v", request)
		}
		switch r.URL.Path {
		case "/api/chat":
			options, ok := request["options"].(map[string]any)
			if !ok || options["num_predict"] != float64(32) {
				t.Errorf("Ollama chat options = %#v", request["options"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{"role": "assistant", "content": "Ollama chat result"},
				"done":    true, "done_reason": "stop",
				"prompt_eval_count": 2, "eval_count": 3,
			})
		case "/v1/chat/completions":
			if request["max_tokens"] != float64(32) {
				t.Errorf("llama.cpp max_tokens = %v", request["max_tokens"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message":       map[string]any{"role": "assistant", "content": "llama.cpp chat result"},
					"finish_reason": "stop",
				}},
				"usage": map[string]any{"prompt_tokens": 2, "completion_tokens": 3, "total_tokens": 5},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	input := json.RawMessage(`{
		"model":"served-model",
		"messages":[{"role":"system","content":"Be concise."},{"role":"user","content":"Hello."}],
		"max_tokens":32
	}`)
	for _, test := range []struct {
		name      string
		adapter   connectors.Adapter
		connector string
		want      string
	}{
		{name: "Ollama", adapter: Ollama{}, connector: "ollama", want: "Ollama chat result"},
		{name: "llama.cpp", adapter: LlamaCPP{}, connector: "llama.cpp", want: "llama.cpp chat result"},
	} {
		t.Run(test.name, func(t *testing.T) {
			operation, err := connectors.BuiltinEndpointRegistry().Resolve(test.connector, connectors.ChatOperationID)
			if err != nil {
				t.Fatal(err)
			}
			output, err := test.adapter.Execute(context.Background(), connectors.Instance{
				ID: "test", TypeID: test.connector, BaseURL: server.URL,
			}, operation, input)
			if err != nil {
				t.Fatal(err)
			}
			var response connectors.ChatResponse
			if err := json.Unmarshal(output, &response); err != nil {
				t.Fatal(err)
			}
			if response.Message.Role != "assistant" || response.Message.Content != test.want || !response.Done {
				t.Fatalf("unexpected normalized chat response: %#v", response)
			}
		})
	}
}
