package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultStorageUsesDedicatedKnowledgeSSDAndSuggestsArchive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("ROMY_FAST_STORAGE_ROOT", "/srv/kb")
	t.Setenv("ROMY_KNOWLEDGE_BASE_DIR", "/srv/kb/bases")
	t.Setenv("ROMY_ASSET_ARCHIVE_DIR", "/srv/aistor/assets")

	got := DefaultStorageSettings()
	if got.FastWorkspace.Path != "/srv/kb" {
		t.Fatalf("FastWorkspace.Path = %q, want /srv/kb", got.FastWorkspace.Path)
	}
	if got.KnowledgeBase.Path != "/srv/kb/bases" {
		t.Fatalf("KnowledgeBase.Path = %q, want /srv/kb/bases", got.KnowledgeBase.Path)
	}
	if got.RenderStaging.Path != "/srv/kb/render-staging" {
		t.Fatalf("RenderStaging.Path = %q, want /srv/kb/render-staging", got.RenderStaging.Path)
	}
	if got.AssetArchive.Path != "/srv/aistor/assets" || got.AssetArchive.Enabled {
		t.Fatalf("asset archive must be suggested but disabled: %#v", got.AssetArchive)
	}
	if got.Projects.Path != filepath.Join(home, ".local", "share", "romy", "workspace", "projects") {
		t.Fatalf("Projects.Path unexpectedly moved onto the knowledge SSD: %q", got.Projects.Path)
	}
}

func TestDefaultFastStorageFallsBackToXDGWhenNoSSDIsSelected(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("ROMY_FAST_STORAGE_ROOT", "")
	t.Setenv("ROMY_KNOWLEDGE_BASE_DIR", "")

	got := DefaultStorageSettings()
	want := filepath.Join(home, ".local", "share", "romy", "workspace")
	if got.FastWorkspace.Path != want {
		t.Fatalf("FastWorkspace.Path = %q, want fallback %q", got.FastWorkspace.Path, want)
	}
	if got.RenderStaging.Path != filepath.Join(want, "render-staging") {
		t.Fatalf("RenderStaging.Path = %q", got.RenderStaging.Path)
	}
}

func TestDefaultDocumentIntakePreservesExistingInGest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	legacy := filepath.Join(home, "InGest")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}

	got := DefaultStorageSettings()
	if got.DocumentIntake.Path != legacy {
		t.Fatalf("DocumentIntake.Path = %q, want preserved legacy path %q", got.DocumentIntake.Path, legacy)
	}
	if got.DocumentIntake.Label != "Document intake" {
		t.Fatalf("DocumentIntake.Label = %q, want user-facing label", got.DocumentIntake.Label)
	}
	if got.AssetArchive.Enabled {
		t.Fatal("asset archive must be optional and disabled by default")
	}
}

func TestDefaultDocumentIntakeUsesFriendlyDirectoryWhenLegacyMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	got := DefaultStorageSettings()
	want := filepath.Join(home, ".local", "share", "romy", "workspace", "document-intake")
	if got.DocumentIntake.Path != want {
		t.Fatalf("DocumentIntake.Path = %q, want %q", got.DocumentIntake.Path, want)
	}
}

func TestNormalizeStorageSettingsExpandsTildeAndKeepsArchiveOptional(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	settings := DefaultStorageSettings()
	settings.FastWorkspace.Path = "~/Fast Workspace"
	settings.DocumentIntake.Path = "~/Incoming PDFs"
	settings.AssetArchive = DirectorySetting{Label: "Long-term asset archive", Path: "", Enabled: false}

	got, err := NormalizeStorageSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if got.FastWorkspace.Path != filepath.Join(home, "Fast Workspace") {
		t.Fatalf("FastWorkspace.Path = %q", got.FastWorkspace.Path)
	}
	if got.DocumentIntake.Path != filepath.Join(home, "Incoming PDFs") {
		t.Fatalf("DocumentIntake.Path = %q", got.DocumentIntake.Path)
	}
	if got.AssetArchive.Enabled || got.AssetArchive.Path != "" {
		t.Fatalf("optional archive unexpectedly enabled/configured: %#v", got.AssetArchive)
	}
}

func TestNormalizeStorageSettingsRejectsOtherUsersHomeSyntax(t *testing.T) {
	settings := DefaultStorageSettings()
	settings.DocumentIntake.Path = "~somebody/Incoming"
	if _, err := NormalizeStorageSettings(settings); err == nil {
		t.Fatal("expected unsupported ~other-user path to be rejected")
	}
}

func TestStoreMigratesOldConfigAndPreservesExistingInGest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	legacyIngest := filepath.Join(home, "InGest")
	if err := os.MkdirAll(legacyIngest, 0o755); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "config.json")
	old := map[string]any{
		"schema_version": 1,
		"backends": []any{map[string]any{
			"id": "existing-ollama", "name": "Existing Ollama", "provider": "ollama",
			"base_url": "http://127.0.0.1:11434", "enabled": true,
		}},
		"assignments": map[string]any{},
	}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := store.Snapshot()
	if got.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", got.SchemaVersion, CurrentSchemaVersion)
	}
	if len(got.Backends) != 1 || got.Backends[0].ID != "existing-ollama" {
		t.Fatalf("existing backend was not preserved: %#v", got.Backends)
	}
	if got.Storage.DocumentIntake.Path != legacyIngest {
		t.Fatalf("legacy intake path not preserved: %q", got.Storage.DocumentIntake.Path)
	}
	if len(got.Migrations) == 0 {
		t.Fatal("expected migration history")
	}
}

func TestNormalizeStorageDerivesWorkspaceChildrenFromSelectedSSDPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	settings := DefaultStorageSettings()
	settings.FastWorkspace.Path = "/mnt/fast-ssd/romy"
	settings.RenderStaging.Path = ""
	settings.Projects.Path = ""

	got, err := NormalizeStorageSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if want := "/mnt/fast-ssd/romy/render-staging"; got.RenderStaging.Path != want {
		t.Fatalf("RenderStaging.Path = %q, want %q", got.RenderStaging.Path, want)
	}
	if want := "/mnt/fast-ssd/romy/projects"; got.Projects.Path != want {
		t.Fatalf("Projects.Path = %q, want %q", got.Projects.Path, want)
	}
}

func TestNormalizeStorageRejectsArchiveInsideFastWorkspace(t *testing.T) {
	settings := DefaultStorageSettings()
	settings.FastWorkspace.Path = "/mnt/ssd/romy"
	settings.AssetArchive = DirectorySetting{Label: "Asset archive", Path: "/mnt/ssd/romy/archive", Enabled: true}
	if _, err := NormalizeStorageSettings(settings); err == nil {
		t.Fatal("expected archive nested inside fast workspace to be rejected")
	}
}

func TestNormalizeStorageAcceptsSeparateOptionalArchiveVolume(t *testing.T) {
	settings := DefaultStorageSettings()
	settings.FastWorkspace.Path = "/mnt/ssd/romy"
	settings.AssetArchive = DirectorySetting{Label: "Asset archive", Path: "/mnt/archive/romy-assets", Enabled: true}
	got, err := NormalizeStorageSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AssetArchive.Enabled || got.AssetArchive.Path != "/mnt/archive/romy-assets" {
		t.Fatalf("unexpected archive setting: %#v", got.AssetArchive)
	}
}

func TestDefaultStorageDoesNotAutoSelectMachineSpecificMounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("ROMY_FAST_STORAGE_ROOT", "")
	t.Setenv("ROMY_KNOWLEDGE_BASE_DIR", "")
	t.Setenv("ROMY_LEGACY_KB_BASES_DIR", "")
	t.Setenv("ROMY_ASSET_ARCHIVE_DIR", "")
	got := DefaultStorageSettings()
	if got.FastWorkspace.Path != filepath.Join(home, ".local", "share", "romy", "workspace") {
		t.Fatalf("fast workspace unexpectedly selected a machine path: %q", got.FastWorkspace.Path)
	}
	if got.AssetArchive.Enabled || got.AssetArchive.Path != "" {
		t.Fatalf("archive must remain unselected on a fresh install: %#v", got.AssetArchive)
	}
}

func TestStoreMigratesRuntimeSettingsToSingleUserWithoutTouchingBackends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	old := map[string]any{
		"schema_version": 3,
		"backends": []any{map[string]any{
			"id": "existing-ollama", "name": "Existing Ollama", "provider": "ollama",
			"base_url": "http://127.0.0.1:11437", "enabled": true,
		}},
		"assignments": map[string]any{},
	}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := store.Snapshot()
	if got.SchemaVersion != 4 {
		t.Fatalf("schema version = %d, want 4", got.SchemaVersion)
	}
	if got.Runtime.Mode != "single-user" || len(got.Runtime.Providers) != 0 {
		t.Fatalf("legacy configuration should default to single-user with no managed runtimes: %#v", got.Runtime)
	}
	if len(got.Backends) != 1 || got.Backends[0].ID != "existing-ollama" {
		t.Fatalf("existing backend was not preserved: %#v", got.Backends)
	}
}

func TestRuntimeSettingsValidateModesAndManagement(t *testing.T) {
	valid := DefaultRuntimeSettings()
	valid.Providers = []ProviderRuntime{{BackendID: "ollama-local", Management: "managed", Executable: "/usr/bin/ollama", Args: []string{"serve"}}}
	if err := ValidateRuntimeSettings(valid); err != nil {
		t.Fatalf("valid runtime settings rejected: %v", err)
	}

	invalid := valid
	invalid.Mode = "per-provider-user"
	if err := ValidateRuntimeSettings(invalid); err == nil {
		t.Fatal("expected unknown runtime mode to be rejected")
	}
	invalid = valid
	invalid.Providers = []ProviderRuntime{{BackendID: "ollama-local", Management: "managed"}}
	if err := ValidateRuntimeSettings(invalid); err == nil {
		t.Fatal("expected managed runtime without executable to be rejected")
	}
	invalid = valid
	invalid.Providers = []ProviderRuntime{{BackendID: "ollama-local", Management: "managed", Executable: "/usr/bin/ollama"}, {BackendID: "ollama-local", Management: "external"}}
	if err := ValidateRuntimeSettings(invalid); err == nil {
		t.Fatal("expected duplicate runtime registration to be rejected")
	}
}

func TestRuntimeSettingsSnapshotDeepCopiesEnvironment(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *Config) error {
		c.Runtime.Providers = []ProviderRuntime{{BackendID: "ollama-local", Management: "managed", Executable: "/usr/bin/ollama", Environment: map[string]string{"OLLAMA_MODELS": "/models"}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	copy := store.Snapshot()
	copy.Runtime.Providers[0].Environment["OLLAMA_MODELS"] = "/changed"
	if got := store.Snapshot().Runtime.Providers[0].Environment["OLLAMA_MODELS"]; got != "/models" {
		t.Fatalf("snapshot mutation escaped into store: %q", got)
	}
}


func TestValidateLocalBackendURLAcceptsLoopbackAndRejectsRemoteSources(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:11434",
		"http://localhost:8080",
		"http://[::1]:8080",
	} {
		if err := ValidateLocalBackendURL(raw); err != nil {
			t.Errorf("ValidateLocalBackendURL(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{
		"https://example.com/api",
		"http://192.0.2.10:11434",
		"http://user:secret@127.0.0.1:11434",
		"http://127.0.0.1:11434?model=x",
	} {
		if err := ValidateLocalBackendURL(raw); err == nil {
			t.Errorf("ValidateLocalBackendURL(%q) unexpectedly succeeded", raw)
		}
	}
}
