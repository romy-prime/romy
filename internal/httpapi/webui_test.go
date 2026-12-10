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
	"testing"

	"romy/internal/app"
	"romy/internal/providers"
)

func TestWebUIServesRomyFaceWithoutShadowingAPIRoutes(t *testing.T) {
	root := t.TempDir()
	service, err := app.NewServiceWithProviders(
		filepath.Join(root, "config.json"),
		filepath.Join(root, "jobs.json"),
		providers.OllamaAdapter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	handler := New(service, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for _, test := range []struct {
		path        string
		wantTypeSub string
		wantBodySub string
	}{
		{path: "/", wantTypeSub: "text/html", wantBodySub: "Romy-Face"},
		{path: "/styles.css", wantTypeSub: "text/css", wantBodySub: "--bg"},
		{path: "/src/app.js", wantTypeSub: "javascript", wantBodySub: "RomyCoreClient"},
		{path: "/src/api.js", wantTypeSub: "javascript", wantBodySub: "/api/v1"},
		{path: "/favicon.svg", wantTypeSub: "image/svg+xml", wantBodySub: "<svg"},
	} {
		req := httptest.NewRequest(http.MethodGet, test.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", test.path, rec.Code)
		}
		if gotType := rec.Header().Get("Content-Type"); !strings.Contains(gotType, test.wantTypeSub) {
			t.Errorf("GET %s Content-Type = %q, want substring %q", test.path, gotType, test.wantTypeSub)
		}
		if !strings.Contains(rec.Body.String(), test.wantBodySub) {
			t.Errorf("GET %s body missing %q", test.path, test.wantBodySub)
		}
	}

	// Unknown API endpoints must still return JSON 404, never HTML.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown API status = %d, want 404", rec.Code)
	}
	var apiErr struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &apiErr); err != nil {
		t.Fatalf("unknown API response must be JSON: %v (body=%q)", err, rec.Body.String())
	}
	if apiErr.OK || apiErr.Error == "" {
		t.Fatalf("unexpected unknown API error payload: %#v", apiErr)
	}
}
