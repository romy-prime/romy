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

func TestConversationResearchStartsDurableAgentJob(t *testing.T) {
	root := t.TempDir()
	service, err := app.NewServiceWithProviders(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	resp := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute", map[string]any{
		"pipeline_id": "chat.general",
		"prompt": "Romy, research SQLite FTS5 and safely crawl official documentation for later retrieval.",
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("research chat request status = %d, body=%s", resp.Code, resp.Body.String())
	}
	var payload struct {
		OK bool `json:"ok"`
		Result app.PipelineExecuteResponse `json:"result"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &payload); err != nil { t.Fatal(err) }
	if !payload.OK || payload.Result.PipelineID != "agent.run" || payload.Result.AgentJob == nil {
		t.Fatalf("conversation research did not start the agent: %#v", payload)
	}
	if payload.Result.AgentJob.ID == "" || payload.Result.AgentJob.StatusURL != "/api/v1/jobs/"+payload.Result.AgentJob.ID {
		t.Fatalf("invalid agent job reference: %#v", payload.Result.AgentJob)
	}

	jobResp := requestJSON(t, handler, http.MethodGet, payload.Result.AgentJob.StatusURL, nil)
	if jobResp.Code != http.StatusOK {
		t.Fatalf("agent job status request = %d, body=%s", jobResp.Code, jobResp.Body.String())
	}
	var jobPayload struct {
		OK bool `json:"ok"`
		Job struct { ID string `json:"id"`; Type string `json:"type"` } `json:"job"`
	}
	if err := json.Unmarshal(jobResp.Body.Bytes(), &jobPayload); err != nil { t.Fatal(err) }
	if !jobPayload.OK || jobPayload.Job.ID != payload.Result.AgentJob.ID || jobPayload.Job.Type != "agent.run" {
		t.Fatalf("agent job is not visible through status API: %#v", jobPayload)
	}

	// Stop any job that has not already completed; the test must not leave a
	// long-running research worker behind in the test process.
	var state struct { Job struct { Status string `json:"status"` } `json:"job"` }
	if err := json.Unmarshal(jobResp.Body.Bytes(), &state); err == nil && (state.Job.Status == "queued" || state.Job.Status == "running") {
		_ = service.CancelJob(payload.Result.AgentJob.ID)
	}
}
