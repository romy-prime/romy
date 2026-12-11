package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/app"
)

func TestSessionsHTTPAPILifecycle(t *testing.T) {
	root := t.TempDir()
	svc, err := app.NewService(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	handler := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	created := requestJSON(t, handler, http.MethodPost, "/api/v1/sessions", map[string]any{
		"pipeline_id": "chat.general",
		"backend_id":  "llama-cuda",
		"model":       "qwen2.5-0.5b",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var createResp struct {
		Session struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"session"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	id := createResp.Session.ID

	appended := requestJSON(t, handler, http.MethodPost, "/api/v1/sessions/"+id+"/messages", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "Explain Vulkan compute"},
			{"role": "assistant", "content": "Vulkan compute shaders run on GPUs.", "meta": "llama-igpu · 0.5s"},
		},
	})
	if appended.Code != http.StatusOK {
		t.Fatalf("append status=%d body=%s", appended.Code, appended.Body.String())
	}
	if !strings.Contains(appended.Body.String(), `"title":"Explain Vulkan compute"`) {
		t.Fatalf("expected auto-title in append response: %s", appended.Body.String())
	}

	listed := requestJSON(t, handler, http.MethodGet, "/api/v1/sessions", nil)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), id) {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}

	patched := requestJSON(t, handler, http.MethodPatch, "/api/v1/sessions/"+id, map[string]any{
		"title": "Vulkan Notes",
	})
	if patched.Code != http.StatusOK || !strings.Contains(patched.Body.String(), `"title":"Vulkan Notes"`) {
		t.Fatalf("patch status=%d body=%s", patched.Code, patched.Body.String())
	}

	fetched := requestJSON(t, handler, http.MethodGet, "/api/v1/sessions/"+id, nil)
	if fetched.Code != http.StatusOK || !strings.Contains(fetched.Body.String(), "Vulkan compute shaders") {
		t.Fatalf("get status=%d body=%s", fetched.Code, fetched.Body.String())
	}

	deleted := requestJSON(t, handler, http.MethodDelete, "/api/v1/sessions/"+id, nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}

	missing := requestJSON(t, handler, http.MethodGet, "/api/v1/sessions/"+id, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", missing.Code)
	}
}
