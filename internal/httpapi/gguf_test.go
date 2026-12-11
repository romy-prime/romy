package httpapi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"romy/internal/app"
	"romy/internal/config"
)

func minimalGGUFBytes() []byte {
	var buf bytes.Buffer
	buf.WriteString("GGUF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(2))
	writeStr := func(s string) {
		_ = binary.Write(&buf, binary.LittleEndian, uint64(len(s)))
		buf.WriteString(s)
	}
	writeStr("general.architecture")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(8))
	writeStr("llama")
	writeStr("general.name")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(8))
	writeStr("Test GGUF 3B")
	return buf.Bytes()
}

func TestManagedGGUFEndpointAndLlamaCPPRuntimeRegistration(t *testing.T) {
	tmp := t.TempDir()
	modelRoot := filepath.Join(tmp, "models")
	llamaStore := filepath.Join(modelRoot, "providers", "llama.cpp", "models")
	if err := os.MkdirAll(llamaStore, 0o700); err != nil {
		t.Fatal(err)
	}
	ggufPath := filepath.Join(llamaStore, "test-3b-q4_k_m.gguf")
	if err := os.WriteFile(ggufPath, minimalGGUFBytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	svc, err := app.NewService(filepath.Join(tmp, "config.json"), filepath.Join(tmp, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateModelStorage(config.ModelStorageSettings{
		Root: config.DirectorySetting{Label: "Models", Path: modelRoot, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}

	handler := New(svc, nil)

	// 1. Verify suggested_provider_paths includes llama.cpp.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/model-storage", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET model-storage status=%d body=%s", rec.Code, rec.Body.String())
	}
	var storageResp struct {
		OK                     bool              `json:"ok"`
		SuggestedProviderPaths map[string]string `json:"suggested_provider_paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &storageResp); err != nil {
		t.Fatal(err)
	}
	if storageResp.SuggestedProviderPaths["llama.cpp"] != llamaStore {
		t.Fatalf("suggested llama.cpp path = %q, want %q", storageResp.SuggestedProviderPaths["llama.cpp"], llamaStore)
	}

	// 2. Verify GET /api/v1/settings/model-storage/gguf returns parsed GGUF file.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings/model-storage/gguf", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET gguf status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ggufResp struct {
		OK       bool `json:"ok"`
		ReadOnly bool `json:"read_only"`
		GGUF     struct {
			Models []struct {
				Path        string `json:"path"`
				ValidHeader bool   `json:"valid_header"`
				Launchable  bool   `json:"launchable"`
				Metadata    struct {
					Name         string `json:"name"`
					Architecture string `json:"architecture"`
				} `json:"metadata"`
			} `json:"models"`
		} `json:"gguf"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ggufResp); err != nil {
		t.Fatal(err)
	}
	if !ggufResp.OK || !ggufResp.ReadOnly || len(ggufResp.GGUF.Models) != 1 {
		t.Fatalf("unexpected gguf response: %s", rec.Body.String())
	}
	m := ggufResp.GGUF.Models[0]
	if !m.ValidHeader || !m.Launchable || m.Metadata.Name != "Test GGUF 3B" || m.Metadata.Architecture != "llama" {
		t.Fatalf("unexpected GGUF entry: %+v", m)
	}

	// 3. Register a llama.cpp backend and a managed runtime registration via HTTP.
	addBackendBody := `{"id":"llama-gpu","name":"Llama GPU","provider":"llama.cpp","base_url":"http://127.0.0.1:18088","enabled":true,"execution_target":"gpu"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/backends", bytes.NewBufferString(addBackendBody))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST backend status=%d body=%s", rec.Code, rec.Body.String())
	}

	regBody, _ := json.Marshal(map[string]any{
		"backend_id": "llama-gpu",
		"management": "managed",
		"executable": "llama-server",
		"args":       []string{"-m", ggufPath, "--ctx-size", "8192", "-ngl", "99"},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/runtime/providers", bytes.NewReader(regBody))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST runtime/providers status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !svc.IsManagedBackend("llama-gpu") {
		t.Fatal("llama-gpu should be recognized as managed after runtime registration")
	}
}
