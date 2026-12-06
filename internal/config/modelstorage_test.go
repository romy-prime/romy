package config

import (
	"path/filepath"
	"testing"
)

func TestDefaultModelStorageUsesXDGAndDoesNotAssumeMachineMountpoints(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", "")
	got := DefaultModelStorageSettings()
	want := filepath.Join(home, ".local", "share", "romy", "models")
	if got.Root.Path != want {
		t.Fatalf("model root = %q, want %q", got.Root.Path, want)
	}
	if len(got.Stores) != 0 {
		t.Fatalf("fresh install should not invent provider stores: %#v", got.Stores)
	}
}

func TestNormalizeModelStorageDerivesManagedProviderPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	settings := ModelStorageSettings{
		Root:   DirectorySetting{Label: "Model storage", Path: "~/AI Models", Enabled: true},
		Stores: []ProviderModelStore{{ID: "ollama-main", Provider: "Ollama", Label: "Ollama", Enabled: true, Managed: true}},
	}
	got, err := NormalizeModelStorageSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if got.Root.Path != filepath.Join(home, "AI Models") {
		t.Fatalf("root path = %q", got.Root.Path)
	}
	want := filepath.Join(home, "AI Models", "providers", "ollama", "models")
	if got.Stores[0].Path != want {
		t.Fatalf("store path = %q, want %q", got.Stores[0].Path, want)
	}
}

func TestNormalizeModelStorageKeepsExternalProviderPath(t *testing.T) {
	settings := ModelStorageSettings{
		Root:   DirectorySetting{Label: "Model storage", Path: t.TempDir(), Enabled: true},
		Stores: []ProviderModelStore{{ID: "ollama-existing", Provider: "ollama", Path: "/var/lib/ollama/.ollama/models", Enabled: true, Managed: false, ReadOnly: true}},
	}
	got, err := NormalizeModelStorageSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if got.Stores[0].Path != "/var/lib/ollama/.ollama/models" || !got.Stores[0].ReadOnly {
		t.Fatalf("external store was changed: %#v", got.Stores[0])
	}
}

func TestNormalizeModelStorageRejectsUnsafeIDsAndOverlappingStores(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name   string
		stores []ProviderModelStore
	}{
		{"traversal provider", []ProviderModelStore{{ID: "bad", Provider: "../ollama", Enabled: true, Managed: true}}},
		{"overlapping stores", []ProviderModelStore{
			{ID: "one", Provider: "ollama", Path: filepath.Join(root, "same"), Enabled: true},
			{ID: "two", Provider: "comfyui", Path: filepath.Join(root, "same", "nested"), Enabled: true},
		}},
		{"unmanaged store without path", []ProviderModelStore{{ID: "external", Provider: "ollama", Enabled: true, Managed: false}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := ModelStorageSettings{Root: DirectorySetting{Label: "Root", Path: root, Enabled: true}, Stores: tc.stores}
			if _, err := NormalizeModelStorageSettings(settings); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestDefaultModelStorageHonorsExplicitRootOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ROMY_MODEL_STORAGE_ROOT", "~/dedicated-models")
	got := DefaultModelStorageSettings()
	if want := filepath.Join(home, "dedicated-models"); got.Root.Path != want {
		t.Fatalf("model root = %q, want %q", got.Root.Path, want)
	}
}

func TestFreshConfigSnapshotUsesEmptyCollectionsNotNull(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := store.Snapshot()
	if got.Backends == nil {
		t.Fatal("fresh backend list should be an empty array, not nil")
	}
	if got.ModelStorage.Stores == nil {
		t.Fatal("fresh provider store list should be an empty array, not nil")
	}
	if got.Assignments == nil {
		t.Fatal("fresh assignments should be an empty map, not nil")
	}
}
