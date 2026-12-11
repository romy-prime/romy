package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestServiceEvaluateAndExecutePipelinesUsesManagedOnlyAndAutoSelectsCoder(t *testing.T) {
	var externalHits atomic.Int32
	managedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.40.18"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []any{
					map[string]any{"name": "nomic-embed-text:latest", "model": "nomic-embed-text:latest", "size": 274_000_000},
					map[string]any{"name": "qwen2.5:3b", "model": "qwen2.5:3b", "size": 1_900_000_000},
					map[string]any{"name": "qwen2.5-coder:7b", "model": "qwen2.5-coder:7b", "size": 4_700_000_000},
				},
			})
		case "/api/chat":
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message":           map[string]string{"role": "assistant", "content": "answered by " + req.Model},
				"done":              true,
				"done_reason":       "stop",
				"prompt_eval_count": 5,
				"eval_count":        4,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedServer.Close()

	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits.Add(1)
		http.Error(w, "external must not be queried", http.StatusInternalServerError)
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
			{ID: "ollama-managed", Name: "Managed Ollama", Provider: "ollama", BaseURL: managedServer.URL, Enabled: true, ExecutionTarget: "gpu"},
			{ID: "ollama-external", Name: "External Ollama", Provider: "ollama", BaseURL: externalServer.URL, Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-managed", Management: "managed", Executable: "/usr/bin/ollama"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	service, err := NewServiceWithProviders(configPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close(context.Background()) }()

	// Passive discovery reports observations without contacting any endpoint.
	discovered := service.DiscoverLocalConnectors(connectors.DiscoverOptions{
		ObservedPorts: []int{11434},
		LookPath:      func(string) (string, error) { return "", http.ErrNotSupported },
	})
	if len(discovered) != 1 || discovered[0].Port != 11434 {
		t.Fatalf("unexpected passive discovery: %#v", discovered)
	}

	evals := service.EvaluatePipelines(context.Background())
	byID := make(map[string]PipelineEvaluation)
	for _, e := range evals {
		byID[e.Pipeline.ID] = e
	}

	codeEval := byID["code.assist"]
	if !codeEval.Available || codeEval.Recommended == nil {
		t.Fatalf("expected code.assist available, got %#v", codeEval)
	}
	if codeEval.Recommended.BackendID != "ollama-managed" || codeEval.Recommended.Model != "qwen2.5-coder:7b" {
		t.Fatalf("expected code.assist to auto-select managed qwen2.5-coder:7b, got %#v", codeEval.Recommended)
	}

	chatEval := byID["chat.general"]
	if !chatEval.Available || chatEval.Recommended == nil {
		t.Fatalf("expected chat.general available, got %#v", chatEval)
	}
	if chatEval.Recommended.Model != "qwen2.5:3b" {
		t.Fatalf("expected chat.general to prefer general chat model qwen2.5:3b over coder model, got %#v", chatEval.Recommended)
	}

	foundEmbedRejected := false
	foundExternalRejected := false
	for _, c := range codeEval.Candidates {
		if c.Model == "nomic-embed-text:latest" && !c.Suitable && strings.Contains(strings.ToLower(c.Reason), "embedding") {
			foundEmbedRejected = true
		}
		if c.BackendID == "ollama-external" && !c.Suitable && strings.Contains(strings.ToLower(c.Reason), "external") {
			foundExternalRejected = true
		}
	}
	if !foundEmbedRejected || !foundExternalRejected {
		t.Fatalf("expected embedding and external rejections: %#v", codeEval.Candidates)
	}

	if byID["media.image.generate"].Available || byID["media.image.generate"].UnavailableReason == "" {
		t.Fatalf("image generation must remain unavailable with reason until adapter exists: %#v", byID["media.image.generate"])
	}

	res, err := service.ExecutePipeline(context.Background(), PipelineExecuteRequest{
		PipelineID: "code.assist",
		Prompt:     "Write a hello function in Go.",
	})
	if err != nil {
		t.Fatalf("ExecutePipeline failed: %v", err)
	}
	if res.SelectionMode != "auto" || res.BackendID != "ollama-managed" || res.Model != "qwen2.5-coder:7b" {
		t.Fatalf("unexpected auto-selection result: %#v", res)
	}
	if res.Output != "answered by qwen2.5-coder:7b" {
		t.Fatalf("unexpected output: %q", res.Output)
	}
	if externalHits.Load() != 0 {
		t.Fatalf("external server was contacted %d times, want 0", externalHits.Load())
	}
}
