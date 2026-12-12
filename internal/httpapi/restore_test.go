package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"romy/internal/app"
	"romy/internal/httpapi"
)

func TestRestoreStatusAndJobsAPI(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	h := httpapi.New(svc, nil)

	// GET /api/v1/restore/status
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/restore/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/restore/status = %d (%s)", rec.Code, rec.Body.String())
	}
	var stBody struct {
		OK      bool `json:"ok"`
		Restore struct {
			ModelsDir string `json:"models_dir"`
			OutputDir string `json:"output_dir"`
		} `json:"restore"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stBody); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !stBody.OK || stBody.Restore.ModelsDir == "" {
		t.Fatalf("unexpected status payload: %+v", stBody)
	}

	// GET /api/v1/restore/jobs
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/restore/jobs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/restore/jobs = %d", rec.Code)
	}

	// POST /api/v1/restore/jobs with empty input_path returns 400
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/restore/jobs", bytes.NewBufferString(`{"input_path":""}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty input_path, got %d", rec.Code)
	}

	// GET missing job returns 404
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/restore/jobs/missing-id", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown job, got %d", rec.Code)
	}
}
