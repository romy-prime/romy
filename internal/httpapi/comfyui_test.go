package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
)

func TestComfyUIPipelineAndManagedOnlyBoundary(t *testing.T) {
	tinyPNG := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
		0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
		0x44, 0xae, 0x42, 0x60, 0x82,
	}

	managedComfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system_stats":
			_, _ = w.Write([]byte(`{"system":{"comfyui_version":"0.3.27"},"devices":[{"name":"NVIDIA RTX","type":"cuda"}]}`))
		case "/object_info/CheckpointLoaderSimple":
			_, _ = w.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["sd_xl_base_1.0.safetensors"]]}}}}`))
		case "/prompt":
			_, _ = w.Write([]byte(`{"prompt_id":"p-1","number":1,"node_errors":{}}`))
		case "/history/p-1":
			_, _ = w.Write([]byte(`{"p-1":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"romy_00001_.png","subfolder":"","type":"output"}]}}}}`))
		case "/view":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedComfy.Close()

	var externalHits atomic.Int32
	externalComfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		externalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer externalComfy.Close()

	tmp := t.TempDir()
	svc, err := app.NewService(filepath.Join(tmp, "config.json"), filepath.Join(tmp, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddBackend(config.Backend{
		ID: "comfy-managed", Name: "Managed ComfyUI", Provider: "comfyui",
		BaseURL: managedComfy.URL, Enabled: true, ExecutionTarget: "gpu",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterRuntime(config.ProviderRuntime{
		BackendID: "comfy-managed", Management: "managed", Executable: "/usr/bin/python3", Args: []string{"main.py"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddBackend(config.Backend{
		ID: "comfy-external", Name: "External ComfyUI", Provider: "comfyui",
		BaseURL: externalComfy.URL, Enabled: true, ExecutionTarget: "gpu",
	}); err != nil {
		t.Fatal(err)
	}

	handler := New(svc, nil)

	// 1. External ComfyUI must return 409 Conflict with zero outbound hits.
	extReq := httptest.NewRequest(http.MethodPost, "/api/v1/connectors/comfy-external/media/generate",
		bytes.NewBufferString(`{"model":"sd_xl_base_1.0.safetensors","prompt":"test"}`))
	extRec := httptest.NewRecorder()
	handler.ServeHTTP(extRec, extReq)
	if extRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for external comfyui, got %d body=%s", extRec.Code, extRec.Body.String())
	}
	if externalHits.Load() != 0 {
		t.Fatalf("external ComfyUI received %d unexpected requests", externalHits.Load())
	}

	// 2. Pipeline execution (auto-selects comfy-managed + sd_xl_base_1.0.safetensors).
	pipeReq := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines/execute",
		bytes.NewBufferString(`{"pipeline_id":"media.image.generate","prompt":"sunset over mountains","width":512,"height":512,"steps":10,"seed":77}`))
	pipeRec := httptest.NewRecorder()
	handler.ServeHTTP(pipeRec, pipeReq)
	if pipeRec.Code != http.StatusOK {
		t.Fatalf("execute media.image.generate status=%d body=%s", pipeRec.Code, pipeRec.Body.String())
	}
	var pipeResp struct {
		OK     bool `json:"ok"`
		Result struct {
			BackendID string `json:"backend_id"`
			Model     string `json:"model"`
			Images    []struct {
				Filename   string `json:"filename"`
				MIMEType   string `json:"mime_type"`
				DataBase64 string `json:"data_base64"`
			} `json:"images"`
		} `json:"result"`
	}
	if err := json.Unmarshal(pipeRec.Body.Bytes(), &pipeResp); err != nil {
		t.Fatal(err)
	}
	if !pipeResp.OK || pipeResp.Result.BackendID != "comfy-managed" || len(pipeResp.Result.Images) != 1 || pipeResp.Result.Images[0].MIMEType != "image/png" {
		t.Fatalf("unexpected media pipeline response: %s", pipeRec.Body.String())
	}

	// 3. SSE pipeline stream returns selected, delta, and done with images.
	sseReq := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines/execute/stream",
		bytes.NewBufferString(`{"pipeline_id":"media.image.generate","prompt":"neon city","width":512,"height":512,"steps":8,"seed":88}`))
	sseRec := httptest.NewRecorder()
	handler.ServeHTTP(sseRec, sseReq)
	if sseRec.Code != http.StatusOK {
		t.Fatalf("SSE media.image.generate status=%d body=%s", sseRec.Code, sseRec.Body.String())
	}
	body := sseRec.Body.String()
	if !strings.Contains(body, "event: selected") || !strings.Contains(body, "event: done") || !strings.Contains(body, `"data_base64"`) {
		t.Fatalf("unexpected SSE media stream body:\n%s", body)
	}
}
