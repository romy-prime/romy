package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"romy/internal/config"
	"romy/internal/ownership"
)

func writeTestGGUF(t *testing.T, path string, name string) {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("GGUF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(2))
	for _, kv := range [][2]string{
		{"general.name", name},
		{"general.architecture", "llama"},
	} {
		_ = binary.Write(&buf, binary.LittleEndian, uint64(len(kv[0])))
		buf.WriteString(kv[0])
		_ = binary.Write(&buf, binary.LittleEndian, uint32(8))
		_ = binary.Write(&buf, binary.LittleEndian, uint64(len(kv[1])))
		buf.WriteString(kv[1])
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitForImportStatus(t *testing.T, svc *Service, importID string) ownership.ImportRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		imp, ok := svc.GetImport(importID)
		if ok && imp.Status != ownership.ImportQueued && imp.Status != ownership.ImportCopying && imp.Status != ownership.ImportVerifying {
			return imp
		}
		time.Sleep(20 * time.Millisecond)
	}
	imp, _ := svc.GetImport(importID)
	t.Fatalf("timed out waiting for import %q; last status=%q err=%q", importID, imp.Status, imp.Error)
	return imp
}

func TestManageImportRetainAndSeparateVerifiedRemoval(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "romy-models")
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", managedRoot)

	svc, err := NewService(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	externalSource := filepath.Join(root, "external-downloads", "qwen-test.gguf")
	writeTestGGUF(t, externalSource, "Qwen Test")

	// Step 1: Preview is strictly read-only.
	preview, err := svc.PreviewModelImport(ModelImportPreviewRequest{
		Provider:   "llama.cpp",
		SourcePath: externalSource,
	})
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if !preview.SafeToImport || preview.Format != "gguf" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if _, statErr := os.Stat(preview.DestinationPath); !os.IsNotExist(statErr) {
		t.Fatalf("preview must not create destination file")
	}

	// Step 2: Unapproved import must be rejected.
	if _, err := svc.StartModelImport(ModelImportRequest{
		Provider:   "llama.cpp",
		SourcePath: externalSource,
		Approved:   false,
	}); err == nil {
		t.Fatal("expected unapproved import to fail")
	}

	// Step 3: Approved import copies and verifies while leaving original untouched.
	started, err := svc.StartModelImport(ModelImportRequest{
		Provider:   "llama.cpp",
		SourcePath: externalSource,
		Approved:   true,
	})
	if err != nil {
		t.Fatalf("start import failed: %v", err)
	}
	done := waitForImportStatus(t, svc, started.Import.ID)
	if done.Status != ownership.ImportVerifiedRetained {
		t.Fatalf("expected verified_retained, got %q (err=%q)", done.Status, done.Error)
	}
	if _, err := os.Stat(externalSource); err != nil {
		t.Fatalf("original source must remain untouched after import: %v", err)
	}
	if _, err := os.Stat(done.DestinationPath); err != nil {
		t.Fatalf("Romy-owned destination copy missing: %v", err)
	}

	// Ownership verification must pass on the imported copy.
	report := svc.VerifyOwnership(context.Background())
	if report.Verified < 1 || report.Failed != 0 {
		t.Fatalf("expected verified ownership report, got %+v", report)
	}

	// Step 4: Separate removal rejects missing approval or mismatched confirmation path.
	if _, err := svc.RemoveImportedSource(context.Background(), done.ID, RemoveImportedSourceRequest{
		Approved:          false,
		ConfirmSourcePath: externalSource,
	}); err == nil {
		t.Fatal("expected unapproved source removal to fail")
	}
	if _, err := svc.RemoveImportedSource(context.Background(), done.ID, RemoveImportedSourceRequest{
		Approved:          true,
		ConfirmSourcePath: filepath.Join(root, "wrong.gguf"),
	}); err == nil {
		t.Fatal("expected mismatched confirm_source_path to fail")
	}

	// Step 5: Valid separate removal removes ONLY the verified original after re-verifying Romy's copy.
	removed, err := svc.RemoveImportedSource(context.Background(), done.ID, RemoveImportedSourceRequest{
		Approved:          true,
		ConfirmSourcePath: externalSource,
	})
	if err != nil {
		t.Fatalf("separate source removal failed: %v", err)
	}
	if removed.Status != ownership.ImportVerifiedSourceRemoved {
		t.Fatalf("expected verified_source_removed, got %q", removed.Status)
	}
	if _, err := os.Stat(externalSource); !os.IsNotExist(err) {
		t.Fatalf("expected original file to be removed, stat err=%v", err)
	}
	if _, err := os.Stat(done.DestinationPath); err != nil {
		t.Fatalf("Romy-owned destination copy must remain intact: %v", err)
	}
	rec, ok := svc.Ownership.GetRecord(done.OwnershipRecordID)
	if !ok || rec.SourceDisposition != ownership.DispositionRemovedAfterVerify {
		t.Fatalf("expected ownership record disposition removed_after_verify, got %+v", rec)
	}
}

func TestRemoveImportedSourceRefusesIfRomyCopyCorrupted(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "romy-models")
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", managedRoot)

	svc, err := NewService(filepath.Join(root, "config.json"), filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	externalSource := filepath.Join(root, "external", "model.gguf")
	writeTestGGUF(t, externalSource, "Model")

	started, err := svc.StartModelImport(ModelImportRequest{
		Provider:   "llama.cpp",
		SourcePath: externalSource,
		Approved:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitForImportStatus(t, svc, started.Import.ID)
	if done.Status != ownership.ImportVerifiedRetained {
		t.Fatalf("expected verified_retained, got %q", done.Status)
	}

	// Corrupt the Romy-owned copy before requesting source removal.
	if err := os.WriteFile(done.DestinationPath, []byte("corrupted-copy"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.RemoveImportedSource(context.Background(), done.ID, RemoveImportedSourceRequest{
		Approved:          true,
		ConfirmSourcePath: externalSource,
	}); err == nil {
		t.Fatal("expected removal to be refused when Romy-owned copy fails re-verification")
	}
	if _, err := os.Stat(externalSource); err != nil {
		t.Fatalf("original file must remain untouched when Romy-owned copy fails verification: %v", err)
	}
}

func TestRuntimeOwnershipAttestationAndExternalBoundary(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "romy-models")
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", managedRoot)

	configPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(configPath)
	if err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(root, "fake-ollama")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "legacy-managed", Name: "Legacy Managed", Provider: "ollama", BaseURL: "http://127.0.0.1:11434", Enabled: true},
			{ID: "external-test", Name: "External Test", Provider: "ollama", BaseURL: "http://127.0.0.1:11437", Enabled: true},
		}
		c.Runtime = config.RuntimeSettings{
			Mode: "single-user",
			Providers: []config.ProviderRuntime{
				{
					BackendID:  "legacy-managed",
					Management: "managed",
					Executable: fakeBin,
					Args:       []string{"serve"},
					Environment: map[string]string{
						"OLLAMA_MODELS": filepath.Join(managedRoot, "providers", "ollama", "models"),
					},
				},
				{BackendID: "external-test", Management: "external"},
			},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	svc, err := NewService(configPath, filepath.Join(root, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	legacyStatus, ok := svc.RuntimeOwnershipStatus("legacy-managed")
	if !ok || legacyStatus.Status != ownership.StatusLegacyUnattested {
		t.Fatalf("expected legacy_unattested before attestation, got %+v", legacyStatus)
	}
	extStatus, ok := svc.RuntimeOwnershipStatus("external-test")
	if !ok || extStatus.Status != ownership.StatusUnowned {
		t.Fatalf("expected unowned for external backend, got %+v", extStatus)
	}

	// External backend cannot be attested.
	if _, err := svc.AttestManagedRuntime("external-test"); err == nil {
		t.Fatal("expected external backend attestation to be rejected")
	}

	// Attesting the managed runtime verifies executable + managed store and transitions to verified.
	attested, err := svc.AttestManagedRuntime("legacy-managed")
	if err != nil {
		t.Fatalf("attest managed runtime failed: %v", err)
	}
	if attested.Status != ownership.StatusVerified || !attested.StoreWithinManaged {
		t.Fatalf("expected verified runtime with managed store, got %+v", attested)
	}
}
