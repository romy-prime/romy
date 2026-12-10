package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

func TestServiceEvaluateAndExecutePipelinesAutoSelectsCoderAndRejectsEmbeddings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				Model    string `json:"model"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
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
	defer server.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-ext", Name: "External Ollama", Provider: "ollama", BaseURL: server.URL, Enabled: true, ExecutionTarget: "gpu"},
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

	// Discovery marks the already-registered endpoint accurately.
	discovered := service.DiscoverLocalConnectors(context.Background(), connectors.DiscoverOptions{
		CandidateURLs: []string{server.URL},
	})
	if len(discovered) != 1 || !discovered[0].AlreadyRegistered || discovered[0].RegisteredID != "ollama-ext" {
		t.Fatalf("unexpected discovery match: %#v", discovered)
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
	if codeEval.Recommended.Model != "qwen2.5-coder:7b" {
		t.Fatalf("expected code.assist to auto-select qwen2.5-coder:7b, got %q", codeEval.Recommended.Model)
	}

	foundEmbedRejected := false
	for _, c := range codeEval.Candidates {
		if c.Model == "nomic-embed-text:latest" && !c.Suitable && strings.Contains(strings.ToLower(c.Reason), "embedding") {
			foundEmbedRejected = true
		}
	}
	if !foundEmbedRejected {
		t.Fatalf("expected nomic-embed-text to be marked unsuitable for code.assist: %#v", codeEval.Candidates)
	}

	if byID["media.image.generate"].Available || byID["media.image.generate"].UnavailableReason == "" {
		t.Fatalf("image generation must remain unavailable with reason until adapter exists: %#v", byID["media.image.generate"])
	}

	// Execute code.assist without specifying backend or model -> auto-selects qwen2.5-coder:7b!
	res, err := service.ExecutePipeline(context.Background(), PipelineExecuteRequest{
		PipelineID: "code.assist",
		Prompt:     "Write a hello function in Go.",
	})
	if err != nil {
		t.Fatalf("ExecutePipeline failed: %v", err)
	}
	if res.SelectionMode != "auto" || res.BackendID != "ollama-ext" || res.Model != "qwen2.5-coder:7b" {
		t.Fatalf("unexpected auto-selection result: %#v", res)
	}
	if res.Output != "answered by qwen2.5-coder:7b" {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}
