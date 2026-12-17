package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"romy/internal/app"
)

func TestCoderHTTPEndpoints(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "main.py"), []byte("print('hello romy')\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc, err := app.NewService(filepath.Join(tmp, "config.json"), filepath.Join(tmp, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	srv := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 1. Lock workspace directory
	body, _ := json.Marshal(map[string]string{"path": ws})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/coder/workspace", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("set workspace failed (%d): %s", rec.Code, rec.Body.String())
	}

	// 2. Open file into shared Canvas
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/coder/file?path=main.py&open_canvas=1", nil)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("read file failed (%d): %s", rec2.Code, rec2.Body.String())
	}

	// 3. Queue git push -> HTTP 202 pending approval
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/coder/git/push", bytes.NewReader([]byte(`{"remote":"origin"}`)))
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for git push approval, got %d: %s", rec3.Code, rec3.Body.String())
	}
	var pushResp struct {
		Pending  bool `json:"pending"`
		Approval struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"approval"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &pushResp); err != nil || !pushResp.Pending || pushResp.Approval.ID == "" {
		t.Fatalf("unexpected push response: %s", rec3.Body.String())
	}

	// 4. Reject approval
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/coder/approvals/"+pushResp.Approval.ID+"/reject", nil)
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("reject failed (%d): %s", rec4.Code, rec4.Body.String())
	}

	// 5. Pools & WebBridge telemetry endpoint responds 200
	req5 := httptest.NewRequest(http.MethodGet, "/api/v1/coder/pools", nil)
	rec5 := httptest.NewRecorder()
	srv.ServeHTTP(rec5, req5)
	if rec5.Code != http.StatusOK {
		t.Fatalf("coder pools failed (%d): %s", rec5.Code, rec5.Body.String())
	}

	// 6. Engineering benchmark results endpoint is available without running a model.
	req6 := httptest.NewRequest(http.MethodGet, "/api/v1/coder/engineering-benchmark", nil)
	rec6 := httptest.NewRecorder()
	srv.ServeHTTP(rec6, req6)
	if rec6.Code != http.StatusOK {
		t.Fatalf("engineering benchmark results failed (%d): %s", rec6.Code, rec6.Body.String())
	}
}
