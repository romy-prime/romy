package ownership

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func writeMinimalGGUF(t *testing.T, path string) {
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
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeMinimalSafetensors(t *testing.T, path string) {
	t.Helper()
	header := []byte(`{"weight":{"dtype":"F16","shape":[1],"data_offsets":[0,2]}}`)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint64(len(header)))
	buf.Write(header)
	buf.Write([]byte{0x00, 0x3c})
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLedgerPersistenceAndVerifyRecord(t *testing.T) {
	root := t.TempDir()
	managedRoot := filepath.Join(root, "models")
	managedDir := filepath.Join(managedRoot, "providers", "llama.cpp", "models")
	if err := os.MkdirAll(managedDir, 0o700); err != nil {
		t.Fatal(err)
	}

	ggufPath := filepath.Join(managedDir, "tiny.gguf")
	writeMinimalGGUF(t, ggufPath)
	digest, size, err := HashFileSHA256(context.Background(), ggufPath)
	if err != nil {
		t.Fatal(err)
	}

	ledgerPath := filepath.Join(root, "ownership-ledger.json")
	ledger, err := NewLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}

	rec, err := ledger.PutRecord(Record{
		ResourceKind:      ResourceModelArtifact,
		Provider:          "llama.cpp",
		TargetPath:        ggufPath,
		Format:            "gguf",
		OriginKind:        OriginImported,
		SourcePath:        filepath.Join(root, "external", "tiny.gguf"),
		SourceDisposition: DispositionRetained,
		SHA256:            digest,
		SizeBytes:         size,
		EstablishedBy:     "manage-import",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reload from disk to verify atomic persistence.
	reloaded, err := NewLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.GetRecord(rec.ID)
	if !ok {
		t.Fatalf("expected persisted record %q", rec.ID)
	}

	res := VerifyRecord(context.Background(), got, []string{managedRoot})
	if res.Status != StatusVerified {
		t.Fatalf("expected verified status, got %q: %s", res.Status, res.Detail)
	}

	// Verification must fail if artifact is outside Romy's managed root.
	outsideRes := VerifyRecord(context.Background(), got, []string{filepath.Join(root, "other-root")})
	if outsideRes.Status != StatusFailed {
		t.Fatalf("expected failure when target is outside managed root, got %q", outsideRes.Status)
	}

	// Verification must fail if content is modified after import.
	if err := os.WriteFile(ggufPath, []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	tamperedRes := VerifyRecord(context.Background(), got, []string{managedRoot})
	if tamperedRes.Status != StatusFailed {
		t.Fatalf("expected failure on tampered file, got %q", tamperedRes.Status)
	}
}

func TestInspectSafetensorsAndRejectSymlinks(t *testing.T) {
	dir := t.TempDir()
	stPath := filepath.Join(dir, "flux.safetensors")
	writeMinimalSafetensors(t, stPath)

	insp, err := InspectModelArtifact(stPath)
	if err != nil {
		t.Fatalf("expected valid safetensors, got error: %v", err)
	}
	if insp.Format != "safetensors" || !insp.Valid || insp.TensorCount != 1 {
		t.Fatalf("unexpected safetensors inspection: %+v", insp)
	}

	linkPath := filepath.Join(dir, "link.safetensors")
	if err := os.Symlink(stPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectModelArtifact(linkPath); err == nil {
		t.Fatal("expected symlink inspection to be rejected")
	}
}

func TestDeclineAndRestoreCandidate(t *testing.T) {
	ledger, err := NewLedger(filepath.Join(t.TempDir(), "ownership-ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.DeclineCandidate(DeclinedCandidate{
		CandidateID: "listener:127.0.0.1:11437",
		Kind:        "local-listener",
		Label:       "http://127.0.0.1:11437",
		Reason:      "external test instance",
	}); err != nil {
		t.Fatal(err)
	}
	if !ledger.IsDeclined("listener:127.0.0.1:11437") {
		t.Fatal("expected candidate to be marked declined")
	}
	if err := ledger.RestoreCandidate("listener:127.0.0.1:11437"); err != nil {
		t.Fatal(err)
	}
	if ledger.IsDeclined("listener:127.0.0.1:11437") {
		t.Fatal("expected candidate decline to be cleared after restore")
	}
}
