package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/providers"
)

func TestStreamingSSEEndpointsStreamManagedAndRejectExternal(t *testing.T) {
	var externalHits atomic.Int32

	managedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []any{
					map[string]any{"name": "qwen2.5-coder:7b", "model": "qwen2.5-coder:7b", "size": 4_700_000_000},
				},
			})
		case "/api/chat":
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"Stream "},"done":false}`)
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"works!"},"done":false}`)
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":5,"eval_count":2}`)
		case "/api/generate":
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"response":"Token1 ","done":false}`)
			fmt.Fprintln(w, `{"response":"Token2","done":true,"done_reason":"stop","prompt_eval_count":3,"eval_count":2}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedServer.Close()

	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits.Add(1)
		http.Error(w, "external must not be contacted", http.StatusInternalServerError)
	}))
	defer externalServer.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-managed", Name: "Managed Ollama", Provider: "ollama", BaseURL: managedServer.URL, Enabled: true},
			{ID: "ollama-external", Name: "External Ollama", Provider: "ollama", BaseURL: externalServer.URL, Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-managed", Management: "managed", Executable: "/usr/bin/ollama"},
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

	// 1. Pipeline SSE streaming auto-selects managed coder model and emits selected, delta, done.
	pipeResp := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute/stream", map[string]any{
		"pipeline_id": "code.assist",
		"prompt":      "hello stream",
	})
	if pipeResp.Code != http.StatusOK {
		t.Fatalf("pipeline stream status = %d, body=%s", pipeResp.Code, pipeResp.Body.String())
	}
	if ct := pipeResp.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("pipeline stream Content-Type = %q", ct)
	}
	body := pipeResp.Body.String()
	if !strings.Contains(body, "event: selected\n") || !strings.Contains(body, "event: delta\n") || !strings.Contains(body, "event: done\n") {
		t.Fatalf("missing expected SSE events in pipeline stream:\n%s", body)
	}
	if !strings.Contains(body, "Stream works!") {
		t.Fatalf("expected accumulated final text in done event:\n%s", body)
	}

	// 2. Direct connector generate stream works for managed instance.
	genResp := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-managed/inference/generate/stream", map[string]any{
		"model":  "qwen2.5-coder:7b",
		"prompt": "hello",
	})
	if genResp.Code != http.StatusOK || !strings.Contains(genResp.Body.String(), "Token1 Token2") {
		t.Fatalf("generate stream failed: status=%d body=%s", genResp.Code, genResp.Body.String())
	}

	// 3. External connector stream is rejected with 409 before switching to SSE, with zero outbound calls.
	extResp := requestJSON(t, handler, http.MethodPost, "/api/v1/connectors/ollama-external/inference/chat/stream", map[string]any{
		"model":    "demo",
		"messages": []any{map[string]string{"role": "user", "content": "hi"}},
	})
	if extResp.Code != http.StatusConflict {
		t.Fatalf("external chat stream status = %d, want 409 (body=%s)", extResp.Code, extResp.Body.String())
	}
	if externalHits.Load() != 0 {
		t.Fatalf("external server contacted %d times, want 0", externalHits.Load())
	}
}
