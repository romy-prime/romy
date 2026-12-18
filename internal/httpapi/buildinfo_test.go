package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"romy/internal/app"
)

func TestHealthReportsRunningBuildIdentity(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		OK      bool         `json:"ok"`
		Service string       `json:"service"`
		Build   BuildIdentity `json:"build"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if !response.OK || response.Service != "romy-core" {
		t.Fatalf("unexpected health identity: %+v", response)
	}
	if response.Build.Version == "" {
		t.Fatalf("health response did not include a build identity: %s", rec.Body.String())
	}
}
