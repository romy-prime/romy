package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"romy/internal/app"
	"romy/internal/config"
	"romy/web"
)

func writeHTTPTestGGUF(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("GGUF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(1))
	key := "general.architecture"
	_ = binary.Write(&buf, binary.LittleEndian, uint64(len(key)))
	buf.WriteString(key)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(8))
	val := "llama"
	_ = binary.Write(&buf, binary.LittleEndian, uint64(len(val)))
	buf.WriteString(val)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestManageImportWorkflowAndOwnershipAPI(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "romy-models")
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", managedRoot)

	svc, err := app.NewService(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	handler := New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	extFile := filepath.Join(root, "external", "demo.gguf")
	writeHTTPTestGGUF(t, extFile)

	// 1. Preview is read-only.
	previewRec := requestJSON(t, handler, http.MethodPost, "/api/v1/manage/imports/preview", map[string]any{
		"provider":    "llama.cpp",
		"source_path": extFile,
	})
	if previewRec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", previewRec.Code, previewRec.Body.String())
	}

	// 2. Unapproved import is rejected with 400.
	unapproved := requestJSON(t, handler, http.MethodPost, "/api/v1/manage/imports", map[string]any{
		"provider":    "llama.cpp",
		"source_path": extFile,
		"approved":    false,
	})
	if unapproved.Code != http.StatusBadRequest {
		t.Fatalf("unapproved status=%d want 400 body=%s", unapproved.Code, unapproved.Body.String())
	}

	// 3. Approved import returns 202 and completes with verified_retained.
	started := requestJSON(t, handler, http.MethodPost, "/api/v1/manage/imports", map[string]any{
		"provider":    "llama.cpp",
		"source_path": extFile,
		"approved":    true,
	})
	if started.Code != http.StatusAccepted {
		t.Fatalf("start status=%d want 202 body=%s", started.Code, started.Body.String())
	}
	var startResp struct {
		Import struct {
			ID              string `json:"id"`
			DestinationPath string `json:"destination_path"`
		} `json:"import"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &startResp); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	verified := false
	for time.Now().Before(deadline) {
		listRec := requestJSON(t, handler, http.MethodGet, "/api/v1/manage/imports", nil)
		if listRec.Code != http.StatusOK {
			t.Fatalf("list imports status=%d", listRec.Code)
		}
		if strings.Contains(listRec.Body.String(), `"verified_retained"`) {
			verified = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !verified {
		t.Fatal("timed out waiting for import verified_retained")
	}

	// 4. Verify ownership endpoint confirms the imported copy.
	verifyRec := requestJSON(t, handler, http.MethodPost, "/api/v1/ownership/verify", map[string]any{})
	if verifyRec.Code != http.StatusOK {
		t.Fatalf("verify ownership status=%d body=%s", verifyRec.Code, verifyRec.Body.String())
	}
	if !strings.Contains(verifyRec.Body.String(), `"verified":1`) {
		t.Fatalf("expected verified:1 in report: %s", verifyRec.Body.String())
	}

	// 5. Original still exists until separately confirmed for removal.
	if _, err := os.Stat(extFile); err != nil {
		t.Fatalf("original file should still exist: %v", err)
	}
	rmRec := requestJSON(t, handler, http.MethodPost, "/api/v1/manage/imports/"+startResp.Import.ID+"/remove-source", map[string]any{
		"approved":            true,
		"confirm_source_path": extFile,
	})
	if rmRec.Code != http.StatusOK {
		t.Fatalf("remove-source status=%d body=%s", rmRec.Code, rmRec.Body.String())
	}
	if _, err := os.Stat(extFile); !os.IsNotExist(err) {
		t.Fatalf("expected original file to be removed, err=%v", err)
	}
	if _, err := os.Stat(startResp.Import.DestinationPath); err != nil {
		t.Fatalf("expected Romy-owned copy to remain: %v", err)
	}

	// 6. Decline and restore flow.
	decRec := requestJSON(t, handler, http.MethodPost, "/api/v1/manage/imports/decline", map[string]any{
		"candidate_id": "listener:127.0.0.1:11437",
		"kind":         "local-listener",
		"label":        "http://127.0.0.1:11437",
	})
	if decRec.Code != http.StatusOK {
		t.Fatalf("decline status=%d body=%s", decRec.Code, decRec.Body.String())
	}
	resRec := requestJSON(t, handler, http.MethodDelete, "/api/v1/manage/imports/decline/listener:127.0.0.1:11437", nil)
	if resRec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", resRec.Code, resRec.Body.String())
	}
}

func TestRuntimeAttestRejectsExternalAndVerifiesManaged(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "romy-models")
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", managedRoot)

	fakeBin := filepath.Join(root, "fake-ollama")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "managed-ollama", Name: "Managed Ollama", Provider: "ollama", BaseURL: "http://127.0.0.1:11434", Enabled: true},
			{ID: "ext-ollama", Name: "External Ollama", Provider: "ollama", BaseURL: "http://127.0.0.1:11437", Enabled: true},
		}
		c.Runtime = config.RuntimeSettings{
			Mode: "single-user",
			Providers: []config.ProviderRuntime{
				{BackendID: "managed-ollama", Management: "managed", Executable: fakeBin, Args: []string{"serve"}},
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

	extAttest := requestJSON(t, handler, http.MethodPost, "/api/v1/ownership/runtimes/ext-ollama/attest", map[string]any{})
	if extAttest.Code != http.StatusConflict {
		t.Fatalf("external attest status=%d want 409 body=%s", extAttest.Code, extAttest.Body.String())
	}

	okAttest := requestJSON(t, handler, http.MethodPost, "/api/v1/ownership/runtimes/managed-ollama/attest", map[string]any{})
	if okAttest.Code != http.StatusOK {
		t.Fatalf("managed attest status=%d body=%s", okAttest.Code, okAttest.Body.String())
	}
	if !strings.Contains(okAttest.Body.String(), `"status":"verified"`) {
		t.Fatalf("expected verified runtime status: %s", okAttest.Body.String())
	}
}

func TestRomyFaceNeverExposesManageImportOrCleanupActions(t *testing.T) {
	err := fs.WalkDir(web.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := fs.ReadFile(web.FS(), path)
		if readErr != nil {
			return readErr
		}
		text := strings.ToLower(string(data))
		for _, forbidden := range []string{"/manage/imports", "remove-source", "/ownership/runtimes"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("Romy-Face asset %s must not reference Manage-only endpoint %q", path, forbidden)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
