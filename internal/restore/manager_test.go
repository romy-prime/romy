package restore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCountTargetVideos(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clip1.mpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clip2.AVI"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	n, isDir, err := countTargetVideos(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !isDir || n != 2 {
		t.Fatalf("expected isDir=true, n=2; got isDir=%v, n=%d", isDir, n)
	}

	nFile, isDirFile, err := countTargetVideos(filepath.Join(dir, "clip1.mpg"))
	if err != nil {
		t.Fatalf("unexpected error for single file: %v", err)
	}
	if isDirFile || nFile != 1 {
		t.Fatalf("expected isDir=false, n=1; got isDir=%v, n=%d", isDirFile, nFile)
	}
}

func TestEmbeddedScriptStagingAndSync(t *testing.T) {
	if len(embeddedRestorePy) < 5000 {
		t.Fatalf("embedded romy_restore.py unexpectedly small (%d bytes)", len(embeddedRestorePy))
	}
	mgr := NewManager(t.TempDir(), t.TempDir(), t.TempDir())
	p, err := mgr.scriptPath()
	if err != nil {
		t.Fatalf("scriptPath failed: %v", err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Size() != int64(len(embeddedRestorePy)) {
		t.Fatalf("staged script mismatch: err=%v size=%d want=%d", err, st.Size(), len(embeddedRestorePy))
	}

	// Ensure CLI copy stays identical to embedded engine when running inside the repo.
	cliCopy, err := os.ReadFile(filepath.Join("..", "..", "tools", "restore-video", "romy_restore.py"))
	if err == nil && string(cliCopy) != string(embeddedRestorePy) {
		t.Fatalf("tools/restore-video/romy_restore.py differs from internal/restore/romy_restore.py")
	}
}

func TestManagerStatusAndValidation(t *testing.T) {
	mgr := NewManager(t.TempDir(), t.TempDir(), t.TempDir())
	st := mgr.Status()
	if st.ModelsDir == "" || st.OutputDir == "" {
		t.Fatalf("expected non-empty ModelsDir and OutputDir, got %+v", st)
	}
	if _, err := mgr.StartJob(StartRequest{}, nil); err == nil {
		t.Fatalf("expected error on empty input_path")
	}
	if _, ok := mgr.GetJob("does-not-exist"); ok {
		t.Fatalf("expected missing job to return ok=false")
	}
	if _, err := mgr.ResolveOutputFile("does-not-exist", 0, false); err == nil {
		t.Fatalf("expected error resolving unknown job")
	}
}
