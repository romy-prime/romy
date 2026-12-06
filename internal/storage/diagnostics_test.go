package storage

import (
	"os"
	"path/filepath"
	"testing"

	"romy/internal/config"
)

func TestInspectReportsDirectoriesWithoutCreatingThem(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	intake := filepath.Join(root, "incoming-pdfs")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := config.StorageSettings{
		FastWorkspace:  config.DirectorySetting{Label: "Fast workspace", Path: workspace, Enabled: true},
		KnowledgeBase:  config.DirectorySetting{Label: "Knowledge base", Path: filepath.Join(workspace, "kb"), Enabled: true},
		RenderStaging:  config.DirectorySetting{Label: "Render staging", Path: filepath.Join(workspace, "staging"), Enabled: true},
		Projects:       config.DirectorySetting{Label: "Projects", Path: filepath.Join(workspace, "projects"), Enabled: true},
		DocumentIntake: config.DirectorySetting{Label: "Document intake", Path: intake, Enabled: true},
		AssetArchive:   config.DirectorySetting{Label: "Asset archive", Path: "", Enabled: false},
	}

	got := Inspect(settings)
	if len(got.Checked) != 6 {
		t.Fatalf("got %d locations, want 6", len(got.Checked))
	}
	if !got.Checked[0].Exists || !got.Checked[0].IsDirectory {
		t.Fatalf("workspace not reported as existing directory: %#v", got.Checked[0])
	}
	if got.Checked[1].Exists {
		t.Fatalf("diagnostics unexpectedly created knowledge-base directory: %#v", got.Checked[1])
	}
	if !got.Checked[1].WarningIsMissingDirectory() {
		t.Fatalf("missing directory warning not reported: %#v", got.Checked[1])
	}
	if _, err := os.Stat(intake); !os.IsNotExist(err) {
		t.Fatalf("inspection created intake directory: stat err = %v", err)
	}
	if got.Checked[5].Enabled || got.Checked[5].Warning == "" {
		t.Fatalf("disabled archive should be reported without probing: %#v", got.Checked[5])
	}
}

func (d DirectoryStatus) WarningIsMissingDirectory() bool {
	return !d.Exists && d.CheckedPath != "" && d.Warning != ""
}
