package config

import (
	"path/filepath"
	"testing"
)

func TestDeriveUnifiedStorageLayoutPlacesAllHeavyDirsUnderOneRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ssd-romy")
	layout, err := DeriveUnifiedStorageLayout(root)
	if err != nil {
		t.Fatalf("DeriveUnifiedStorageLayout: %v", err)
	}
	wantPairs := map[string]string{
		"Root":           root,
		"ModelsRoot":     filepath.Join(root, "models"),
		"OllamaModels":   filepath.Join(root, "models", "providers", "ollama", "models"),
		"LlamaCPPModels": filepath.Join(root, "models", "providers", "llama.cpp", "models"),
		"ComfyUIModels":  filepath.Join(root, "models", "providers", "comfyui", "models"),
		"Contexts":       filepath.Join(root, "contexts"),
		"ComfyUI":        filepath.Join(root, "comfyui"),
		"Runtimes":       filepath.Join(root, "runtimes"),
		"FastWorkspace":  filepath.Join(root, "workspace"),
		"RenderStaging":  filepath.Join(root, "workspace", "render-staging"),
		"Projects":       filepath.Join(root, "workspace", "projects"),
		"DocumentIntake": filepath.Join(root, "workspace", "document-intake"),
	}
	gotPairs := map[string]string{
		"Root":           layout.Root,
		"ModelsRoot":     layout.ModelsRoot,
		"OllamaModels":   layout.OllamaModels,
		"LlamaCPPModels": layout.LlamaCPPModels,
		"ComfyUIModels":  layout.ComfyUIModels,
		"Contexts":       layout.Contexts,
		"ComfyUI":        layout.ComfyUI,
		"Runtimes":       layout.Runtimes,
		"FastWorkspace":  layout.FastWorkspace,
		"RenderStaging":  layout.RenderStaging,
		"Projects":       layout.Projects,
		"DocumentIntake": layout.DocumentIntake,
	}
	for k, want := range wantPairs {
		if gotPairs[k] != want {
			t.Errorf("%s = %q, want %q", k, gotPairs[k], want)
		}
	}
}

func TestApplyUnifiedStorageRootUnifiesModelsAndContextsAndPreservesExistingOption(t *testing.T) {
	base := t.TempDir()
	ssdRoot := filepath.Join(base, "fast-ssd")
	existingModels := filepath.Join(base, "existing-models")
	archiveHDD := filepath.Join(base, "archive-hdd")

	cfg := Config{
		Storage:      DefaultStorageSettings(),
		ModelStorage: ModelStorageSettings{Root: DirectorySetting{Label: "Model storage", Path: existingModels, Enabled: true}},
	}

	// Keep existing model root while placing contexts/comfyui/runtimes/workspace under ssdRoot.
	layoutKeep, err := ApplyUnifiedStorageRoot(&cfg, ssdRoot, true, archiveHDD)
	if err != nil {
		t.Fatalf("ApplyUnifiedStorageRoot keepExisting: %v", err)
	}
	if layoutKeep.ModelsRoot != existingModels {
		t.Fatalf("expected existing model root %q preserved, got %q", existingModels, layoutKeep.ModelsRoot)
	}
	if cfg.Storage.Contexts.Path != filepath.Join(ssdRoot, "contexts") {
		t.Fatalf("contexts = %q", cfg.Storage.Contexts.Path)
	}
	if cfg.Storage.ComfyUI.Path != filepath.Join(ssdRoot, "comfyui") {
		t.Fatalf("comfyui = %q", cfg.Storage.ComfyUI.Path)
	}
	if cfg.Storage.AssetArchive.Path != archiveHDD || !cfg.Storage.AssetArchive.Enabled {
		t.Fatalf("archive = %#v", cfg.Storage.AssetArchive)
	}

	// Now unify models under the same top-level SSD root too.
	layoutAll, err := ApplyUnifiedStorageRoot(&cfg, ssdRoot, false, "")
	if err != nil {
		t.Fatalf("ApplyUnifiedStorageRoot unify all: %v", err)
	}
	if layoutAll.ModelsRoot != filepath.Join(ssdRoot, "models") {
		t.Fatalf("models root = %q, want %q", layoutAll.ModelsRoot, filepath.Join(ssdRoot, "models"))
	}
	if cfg.ModelStorage.Root.Path != filepath.Join(ssdRoot, "models") {
		t.Fatalf("cfg.ModelStorage.Root = %q", cfg.ModelStorage.Root.Path)
	}
	if len(cfg.ModelStorage.Stores) < 3 {
		t.Fatalf("expected shared ollama, llama.cpp, and comfyui stores, got %d", len(cfg.ModelStorage.Stores))
	}
}
