package native

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"romy/internal/connectors"
)

func TestVLLMAndSGLangAdaptersHealthInventoryChatAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": "list",
				"data": []map[string]any{
					{"id": "Qwen/Qwen2.5-Coder-7B-Instruct", "object": "model"},
					{"id": "gentoo-portage-lora", "object": "model"},
				},
			})
		case "/v1/chat/completions":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if stream, _ := req["stream"].(bool); stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"},\"finish_reason\":null}]}\n\n"))
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Romy\"},\"finish_reason\":\"stop\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": "Hello Romy"}, "finish_reason": "stop"},
				},
				"usage": map[string]any{"prompt_tokens": 9, "completion_tokens": 3, "total_tokens": 12},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapters := []struct {
		typeID  string
		adapter interface {
			connectors.Adapter
			connectors.StreamingAdapter
			CheckHealth(context.Context, connectors.Instance, connectors.Operation) (connectors.HealthCheckResult, error)
			connectors.ModelInventoryAdapter
		}
	}{
		{"vllm", VLLM{HTTPClient: srv.Client()}},
		{"sglang", SGLang{HTTPClient: srv.Client()}},
	}

	for _, tc := range adapters {
		t.Run(tc.typeID, func(t *testing.T) {
			inst := connectors.Instance{ID: tc.typeID + "-test", TypeID: tc.typeID, BaseURL: srv.URL}

			health, err := tc.adapter.CheckHealth(context.Background(), inst, resolveBuiltinOperation(t, tc.typeID, connectors.HealthOperationID))
			if err != nil || health.Readiness != connectors.ReadinessReady {
				t.Fatalf("CheckHealth = %+v, err=%v", health, err)
			}

			inv, err := tc.adapter.ListModelResources(context.Background(), inst, resolveBuiltinOperation(t, tc.typeID, "resource.models.list"))
			if err != nil || len(inv) != 2 {
				t.Fatalf("ListModelResources = %+v, err=%v", inv, err)
			}

			chatIn, _ := json.Marshal(connectors.ChatRequest{
				Model:    "Qwen/Qwen2.5-Coder-7B-Instruct",
				Messages: []connectors.ChatMessage{{Role: "user", Content: "hi"}},
			})
			rawOut, err := tc.adapter.Execute(context.Background(), inst, resolveBuiltinOperation(t, tc.typeID, connectors.ChatOperationID), chatIn)
			if err != nil {
				t.Fatalf("Execute chat: %v", err)
			}
			var chatOut connectors.ChatResponse
			if err := json.Unmarshal(rawOut, &chatOut); err != nil || chatOut.Message.Content != "Hello Romy" {
				t.Fatalf("unexpected chatOut: %+v (%v)", chatOut, err)
			}

			var streamed strings.Builder
			if err := tc.adapter.ExecuteStream(context.Background(), inst, resolveBuiltinOperation(t, tc.typeID, connectors.ChatOperationID), chatIn, func(ev connectors.StreamEvent) error {
				streamed.WriteString(ev.Delta)
				return nil
			}); err != nil {
				t.Fatalf("ExecuteStream: %v", err)
			}
			if streamed.String() != "Hello Romy" {
				t.Fatalf("streamed = %q, want Hello Romy", streamed.String())
			}
		})
	}
}
