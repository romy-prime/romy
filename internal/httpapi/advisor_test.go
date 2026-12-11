package httpapi

import (
	"context"
	"encoding/json"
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
)

func TestAdvisorEndpointsAndZeroExternalProbing(t *testing.T) {
	var externalHits atomic.Int32
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits.Add(1)
		http.Error(w, "must never be called", http.StatusInternalServerError)
	}))
	defer extSrv.Close()

	managedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []any{
					map[string]any{"name": "qwen2.5:1.5b", "model": "qwen2.5:1.5b", "size": 1_200_000_000},
					map[string]any{"name": "qwen2.5-coder:7b", "model": "qwen2.5-coder:7b", "size": 4_700_000_000},
				},
			})
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedSrv.Close()

	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "managed-gpu", Name: "Managed GPU", Provider: "ollama", BaseURL: managedSrv.URL, Enabled: true, ExecutionTarget: "cuda"},
			{ID: "ext-ollama", Name: "External Ollama", Provider: "ollama", BaseURL: extSrv.URL, Enabled: true},
		}
		c.Runtime = config.RuntimeSettings{
			Mode: "single-user",
			Providers: []config.ProviderRuntime{
				{BackendID: "managed-gpu", Management: "managed", Executable: "/usr/bin/ollama"},
				{BackendID: "ext-ollama", Management: "external"},
			},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	svc, err := app.NewService(configPath, filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	handler := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	setupRec := requestJSON(t, handler, http.MethodGet, "/api/v1/advisor/setup", nil)
	if setupRec.Code != http.StatusOK || !strings.Contains(setupRec.Body.String(), `"coach_options"`) {
		t.Fatalf("setup status=%d body=%s", setupRec.Code, setupRec.Body.String())
	}

	catRec := requestJSON(t, handler, http.MethodGet, "/api/v1/advisor/catalog", nil)
	if catRec.Code != http.StatusOK || !strings.Contains(catRec.Body.String(), `"selectable"`) {
		t.Fatalf("catalog status=%d body=%s", catRec.Code, catRec.Body.String())
	}

	matRec := requestJSON(t, handler, http.MethodGet, "/api/v1/advisor/matrix", nil)
	if matRec.Code != http.StatusOK || !strings.Contains(matRec.Body.String(), `"pairings"`) {
		t.Fatalf("matrix status=%d body=%s", matRec.Code, matRec.Body.String())
	}

	advRec := requestJSON(t, handler, http.MethodPost, "/api/v1/advisor/recommend", map[string]any{
		"task": "help me write a python script",
	})
	if advRec.Code != http.StatusOK || !strings.Contains(advRec.Body.String(), `"detected_pipeline_id":"code.assist"`) {
		t.Fatalf("recommend status=%d body=%s", advRec.Code, advRec.Body.String())
	}

	if externalHits.Load() != 0 {
		t.Fatalf("external backend received %d requests; must be 0", externalHits.Load())
	}
}
