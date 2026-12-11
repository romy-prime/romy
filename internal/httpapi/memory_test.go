package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"romy/internal/app"
)

func TestMemoryAndKnowledgeHTTPAPI(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. GET /api/v1/memory/status
	res := doJSON(http.MethodGet, "/api/v1/memory/status", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("memory status failed: %d %s", res.Code, res.Body.String())
	}
	var stBody struct {
		OK     bool `json:"ok"`
		Memory struct {
			Ready  bool  `json:"ready"`
			Layers []any `json:"layers"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &stBody); err != nil || !stBody.Memory.Ready || len(stBody.Memory.Layers) != 5 {
		t.Fatalf("unexpected memory status body: %s", res.Body.String())
	}

	// 2. POST /api/v1/memory/records (with PNG visual media → WebP + original)
	img := image.NewRGBA(image.Rect(0, 0, 128, 96))
	img.Set(10, 10, color.RGBA{R: 56, G: 189, B: 248, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	createRes := doJSON(http.MethodPost, "/api/v1/memory/records", map[string]any{
		"kind":           "media",
		"title":          "Sunset Lake Reference",
		"content":        "Visual reference showing calm alpine lake at dusk",
		"tags":           []string{"lake", "reference"},
		"media_filename": "lake.png",
		"media_mime_type": "image/png",
		"media_base64":   base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		"stage_hot":      true,
	})
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create memory record failed: %d %s", createRes.Code, createRes.Body.String())
	}
	var created struct {
		Detail struct {
			Record struct {
				ID    string `json:"id"`
				Media struct {
					ID string `json:"id"`
				} `json:"media"`
			} `json:"record"`
		} `json:"detail"`
	}
	_ = json.Unmarshal(createRes.Body.Bytes(), &created)
	if created.Detail.Record.ID == "" || created.Detail.Record.Media.ID == "" {
		t.Fatalf("expected record and media IDs, got: %s", createRes.Body.String())
	}

	// 3. Fetch both WebP preview and Original bytes via GET /api/v1/memory/media/{media_id}
	webpReq := httptest.NewRequest(http.MethodGet, "/api/v1/memory/media/"+created.Detail.Record.Media.ID+"?variant=webp", nil)
	webpRec := httptest.NewRecorder()
	handler.ServeHTTP(webpRec, webpReq)
	if webpRec.Code != http.StatusOK || webpRec.Body.Len() == 0 {
		t.Fatalf("GET media webp failed: %d", webpRec.Code)
	}
	origReq := httptest.NewRequest(http.MethodGet, "/api/v1/memory/media/"+created.Detail.Record.Media.ID+"?variant=original", nil)
	origRec := httptest.NewRecorder()
	handler.ServeHTTP(origRec, origReq)
	if origRec.Code != http.StatusOK || origRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET media original failed: %d ct=%s", origRec.Code, origRec.Header().Get("Content-Type"))
	}

	// 4. PATCH non-destructive correction + pin
	patchRes := doJSON(http.MethodPatch, "/api/v1/memory/records/"+created.Detail.Record.ID, map[string]any{
		"pinned":          true,
		"correction_text": "Visual reference showing calm alpine lake at golden hour dusk",
		"rationale":       "Refined lighting description",
	})
	if patchRes.Code != http.StatusOK {
		t.Fatalf("PATCH memory record failed: %d %s", patchRes.Code, patchRes.Body.String())
	}

	// 5. POST /api/v1/knowledge/ingest + GET /api/v1/knowledge/search
	ingRes := doJSON(http.MethodPost, "/api/v1/knowledge/ingest", map[string]any{
		"collection": "projects",
		"title":      "ZN2 Architecture Notes",
		"content":    "Romy on ZN2 uses a 4 GiB volatile tmpfs working-memory tier and Warm SSD SQLite FTS5.",
		"tags":       []string{"zn2", "memory"},
	})
	if ingRes.Code != http.StatusCreated {
		t.Fatalf("knowledge ingest failed: %d %s", ingRes.Code, ingRes.Body.String())
	}

	searchRes := doJSON(http.MethodGet, "/api/v1/knowledge/search?q=tmpfs+FTS5", nil)
	if searchRes.Code != http.StatusOK || !bytes.Contains(searchRes.Body.Bytes(), []byte("ZN2 Architecture Notes")) {
		t.Fatalf("knowledge search failed: %d %s", searchRes.Code, searchRes.Body.String())
	}

	// 6. POST /api/v1/memory/recall across memory + romy-know
	recallRes := doJSON(http.MethodPost, "/api/v1/memory/recall", map[string]any{
		"query": "alpine lake golden hour tmpfs ZN2",
		"limit": 5,
	})
	if recallRes.Code != http.StatusOK || !bytes.Contains(recallRes.Body.Bytes(), []byte("romy_context")) {
		t.Fatalf("memory recall failed: %d %s", recallRes.Code, recallRes.Body.String())
	}

	// 7. POST /api/v1/memory/consolidate + POST /api/v1/memory/lifecycle/run
	sessRes := doJSON(http.MethodPost, "/api/v1/sessions", map[string]any{"title": "Memory Test"})
	var createdSess struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	_ = json.Unmarshal(sessRes.Body.Bytes(), &createdSess)
	_ = doJSON(http.MethodPost, "/api/v1/sessions/"+createdSess.Session.ID+"/messages", map[string]any{
		"messages": []map[string]any{
			{"role": "user", "content": "Remember that I prefer concise Gentoo ebuild workflows with zero bloat."},
			{"role": "assistant", "content": "Noted — concise Gentoo ebuild workflows with minimal dependencies."},
		},
	})
	consRes := doJSON(http.MethodPost, "/api/v1/memory/consolidate", map[string]any{"session_id": createdSess.Session.ID})
	if consRes.Code != http.StatusOK || !bytes.Contains(consRes.Body.Bytes(), []byte(`"records_created":1`)) {
		t.Fatalf("consolidate failed: %d %s", consRes.Code, consRes.Body.String())
	}

	lifeRes := doJSON(http.MethodPost, "/api/v1/memory/lifecycle/run", nil)
	if lifeRes.Code != http.StatusOK {
		t.Fatalf("lifecycle run failed: %d %s", lifeRes.Code, lifeRes.Body.String())
	}
}
