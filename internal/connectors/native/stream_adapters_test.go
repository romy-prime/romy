package native

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"romy/internal/connectors"
)

func TestOllamaAndLlamaCPPStreamChatAndGenerate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body["stream"] != true {
			http.Error(w, "expected stream=true", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/chat":
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"Hello "},"done":false}`)
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"Ollama!"},"done":false}`)
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":4,"eval_count":2}`)
		case "/api/generate":
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"response":"Gen ","done":false}`)
			fmt.Fprintln(w, `{"response":"done","done":true,"done_reason":"stop","prompt_eval_count":3,"eval_count":2}`)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Hello "}}]}`)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"llama.cpp!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`)
			fmt.Fprintln(w, `data: [DONE]`)
		case "/v1/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, `data: {"choices":[{"text":"Comp "}]}`)
			fmt.Fprintln(w, `data: {"choices":[{"text":"ok","finish_reason":"stop"}]}`)
			fmt.Fprintln(w, `data: [DONE]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	registry, err := connectors.NewExecutionRegistry(
		connectors.BuiltinRegistry(),
		Ollama{HTTPClient: server.Client()},
		LlamaCPP{HTTPClient: server.Client()},
	)
	if err != nil {
		t.Fatal(err)
	}

	chatInput := json.RawMessage(`{"model":"demo","messages":[{"role":"user","content":"Hi"}]}`)
	genInput := json.RawMessage(`{"model":"demo","prompt":"Hi"}`)

	for _, tc := range []struct {
		typeID   string
		opID     string
		input    json.RawMessage
		wantText string
	}{
		{"ollama", connectors.ChatOperationID, chatInput, "Hello Ollama!"},
		{"ollama", connectors.GenerateOperationID, genInput, "Gen done"},
		{"llama.cpp", connectors.ChatOperationID, chatInput, "Hello llama.cpp!"},
		{"llama.cpp", connectors.GenerateOperationID, genInput, "Comp ok"},
	} {
		var deltas []string
		var doneEvent *connectors.StreamEvent
		err := registry.ExecuteStream(context.Background(), connectors.Instance{
			ID: tc.typeID + "-test", TypeID: tc.typeID, BaseURL: server.URL,
		}, tc.opID, tc.input, func(ev connectors.StreamEvent) error {
			switch ev.Event {
			case "delta":
				deltas = append(deltas, ev.Delta)
			case "done":
				copyEv := ev
				doneEvent = &copyEv
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s %s stream failed: %v", tc.typeID, tc.opID, err)
		}
		if strings.Join(deltas, "") != tc.wantText {
			t.Fatalf("%s %s deltas = %q, want %q", tc.typeID, tc.opID, strings.Join(deltas, ""), tc.wantText)
		}
		if doneEvent == nil || !doneEvent.Done || doneEvent.Text != tc.wantText {
			t.Fatalf("%s %s done event = %#v, want text %q", tc.typeID, tc.opID, doneEvent, tc.wantText)
		}
	}
}
