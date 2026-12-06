package storage

import (
	"os"
	"path/filepath"
	"testing"

	"romy/internal/config"
)

func TestInspectModelStorageIsReadOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "models")
	settings := config.ModelStorageSettings{
		Root:   config.DirectorySetting{Label: "Model root", Path: root, Enabled: true},
		Stores: []config.ProviderModelStore{{ID: "ollama-main", Provider: "ollama", Label: "Ollama", Path: filepath.Join(root, "providers", "ollama", "models"), Enabled: true, Managed: true}},
	}
	got := InspectModelStorage(settings)
	if got.Root.Exists {
		t.Fatal("diagnostics unexpectedly created the model root")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("root exists after read-only inspection: %v", err)
	}
	if len(got.Stores) != 1 || got.Stores[0].Exists {
		t.Fatalf("unexpected store diagnostics: %#v", got.Stores)
	}
}

func TestPrepareModelStorageRequiresApprovalAndCreatesOnlyConfiguredPaths(t *testing.T) {
	root := t.TempDir()
	modelRoot := filepath.Join(root, "models")
	ollamaPath := filepath.Join(modelRoot, "providers", "ollama", "models")
	externalPath := filepath.Join(root, "existing-provider-store")
	if err := os.Mkdir(externalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := config.ModelStorageSettings{
		Root: config.DirectorySetting{Label: "Model root", Path: modelRoot, Enabled: true},
		Stores: []config.ProviderModelStore{
			{ID: "ollama-main", Provider: "ollama", Path: ollamaPath, Enabled: true, Managed: true},
			{ID: "external", Provider: "llama-cpp", Path: externalPath, Enabled: true, Managed: false, ReadOnly: true},
		},
	}
	if _, err := PrepareModelStorage(settings, false); err == nil {
		t.Fatal("expected explicit approval requirement")
	}
	if _, err := os.Stat(modelRoot); !os.IsNotExist(err) {
		t.Fatal("unapproved prepare created the model root")
	}
	created, err := PrepareModelStorage(settings, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 {
		t.Fatalf("created %d paths, want root and managed store", len(created))
	}
	if info, err := os.Stat(ollamaPath); err != nil || !info.IsDir() {
		t.Fatalf("managed store not created: %v", err)
	}
	if len(created) > 0 && created[1] == externalPath {
		t.Fatal("read-only external store must not be created")
	}
}
