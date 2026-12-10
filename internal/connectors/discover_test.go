package connectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverLocalIdentifiesOllamaLlamaCPPAndComfyUI(t *testing.T) {
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			w.Header().Set("X-Romy-Model-Store-Lock", "flock-directory-v1")
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.40.18"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []any{
					map[string]string{"name": "qwen2.5-coder:7b"},
					map[string]string{"name": "qwen2.5:0.5b"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollamaSrv.Close()

	llamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]string{"id": "qwen2.5-coder-7b-q4"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer llamaSrv.Close()

	comfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/system_stats" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"system":  map[string]any{"os": "posix", "comfyui_version": "0.3.10"},
				"devices": []any{map[string]any{"name": "cuda:0"}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer comfySrv.Close()

	unrelatedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("plain text service"))
	}))
	defer unrelatedSrv.Close()

	results := DiscoverLocal(context.Background(), DiscoverOptions{
		CandidateURLs: []string{
			ollamaSrv.URL,
			llamaSrv.URL,
			comfySrv.URL,
			unrelatedSrv.URL,
			"http://example.com:11434", // remote must be ignored
		},
	})

	if len(results) != 3 {
		t.Fatalf("discovered %d endpoints, want 3: %#v", len(results), results)
	}

	byType := make(map[string]DiscoveredEndpoint)
	for _, r := range results {
		byType[r.TypeID] = r
	}

	ollama := byType["ollama"]
	if ollama.Version != "0.40.18" || ollama.ProviderLock != "flock-directory-v1" || ollama.ModelCount != 2 || !ollama.AdapterInstalled {
		t.Fatalf("unexpected Ollama discovery: %#v", ollama)
	}
	llama := byType["llama.cpp"]
	if llama.Readiness != ReadinessReady || llama.ModelCount != 1 || !llama.AdapterInstalled {
		t.Fatalf("unexpected llama.cpp discovery: %#v", llama)
	}
	comfy := byType["comfyui"]
	if comfy.Version != "0.3.10" || comfy.AdapterInstalled || comfy.ProtectionLevel != "level-4" {
		t.Fatalf("unexpected ComfyUI discovery: %#v", comfy)
	}
}
