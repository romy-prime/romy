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
	"romy/internal/providers"
)

func TestPipelinesAPIListsSuitabilityAndExecutesAutoSelectedManagedModel(t *testing.T) {
	nativeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []any{
					map[string]any{"name": "qwen2.5-coder:7b", "model": "qwen2.5-coder:7b", "size": 4_700_000_000},
				},
			})
		case "/api/chat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message":           map[string]string{"role": "assistant", "content": "func main() {}"},
				"done":              true,
				"done_reason":       "stop",
				"prompt_eval_count": 6,
				"eval_count":        5,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer nativeServer.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-managed", Name: "Ollama Managed", Provider: "ollama", BaseURL: nativeServer.URL, Enabled: true},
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

	listed := requestJSON(t, handler, http.MethodGet, "/api/v1/pipelines", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/pipelines status = %d, body=%s", listed.Code, listed.Body.String())
	}
	var listPayload struct {
		OK        bool                     `json:"ok"`
		Pipelines []app.PipelineEvaluation `json:"pipelines"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listPayload); err != nil {
		t.Fatal(err)
	}
	if !listPayload.OK || len(listPayload.Pipelines) < 4 {
		t.Fatalf("unexpected pipelines payload: %#v", listPayload)
	}

	execResp := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute", map[string]any{
		"pipeline_id": "code.assist",
		"prompt":      "Write a Go main function.",
	})
	if execResp.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/pipelines/execute status = %d, body=%s", execResp.Code, execResp.Body.String())
	}
	var execPayload struct {
		OK     bool                        `json:"ok"`
		Result app.PipelineExecuteResponse `json:"result"`
	}
	if err := json.Unmarshal(execResp.Body.Bytes(), &execPayload); err != nil {
		t.Fatal(err)
	}
	if !execPayload.OK || execPayload.Result.SelectionMode != "auto" || execPayload.Result.Model != "qwen2.5-coder:7b" {
		t.Fatalf("unexpected execute payload: %#v", execPayload)
	}

	unavail := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute", map[string]any{
		"pipeline_id": "media.image.generate",
		"prompt":      "draw a cat",
	})
	if unavail.Code != http.StatusConflict {
		t.Fatalf("unavailable pipeline status = %d, want 409 (body=%s)", unavail.Code, unavail.Body.String())
	}

	disc := requestJSON(t, handler, http.MethodGet, "/api/v1/connectors/discover", nil)
	if disc.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/connectors/discover status = %d, body=%s", disc.Code, disc.Body.String())
	}
	var discPayload struct {
		OK       bool `json:"ok"`
		ReadOnly bool `json:"read_only"`
		Passive  bool `json:"passive"`
	}
	if err := json.Unmarshal(disc.Body.Bytes(), &discPayload); err != nil {
		t.Fatal(err)
	}
	if !discPayload.OK || !discPayload.ReadOnly || !discPayload.Passive {
		t.Fatalf("unexpected discover payload: %#v", discPayload)
	}
}
