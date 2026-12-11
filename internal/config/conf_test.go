package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndMergeConfHierarchyPrecedence(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "romycore.conf")
	dropInDir := filepath.Join(dir, "romycore.d")
	if err := os.MkdirAll(dropInDir, 0o755); err != nil {
		t.Fatal(err)
	}

	baseContent := `# Universal default configuration
[core]
listen_addr = 127.0.0.1:8092
runtime_mode = system

[storage]
root = /var/lib/romycore
staging_cleanup_policy = manual

[memory_tier]
enabled = true
backend = tmpfs
mount_point = /run/romycore/working-memory
max_size_mb = 2048
volatile = true
`
	if err := os.WriteFile(basePath, []byte(baseContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 10-storage.conf overrides root and adds fast_root + HDD archive.
	storageSnippet := `[storage]
fast_root = /mnt/ai_ssd
asset_archive = /mnt/ai_hdd/archive
asset_archive_enabled = true
`
	if err := os.WriteFile(filepath.Join(dropInDir, "10-storage.conf"), []byte(storageSnippet), 0o644); err != nil {
		t.Fatal(err)
	}

	// 20-memory.conf raises working memory cap to 4096 MiB.
	memorySnippet := `[memory_tier]
max_size_mb = 4096 # 4 GiB volatile RAM tier
`
	if err := os.WriteFile(filepath.Join(dropInDir, "20-memory.conf"), []byte(memorySnippet), 0o644); err != nil {
		t.Fatal(err)
	}

	// 90-local.conf overrides listen_addr deterministically after 10/20.
	localSnippet := `[core]
listen_addr = 127.0.0.1:18092
`
	if err := os.WriteFile(filepath.Join(dropInDir, "90-local.conf"), []byte(localSnippet), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-.conf file must be ignored.
	if err := os.WriteFile(filepath.Join(dropInDir, "README.txt"), []byte("not valid conf syntax"), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := LoadConfHierarchy(basePath, dropInDir)
	if err != nil {
		t.Fatalf("LoadConfHierarchy failed: %v", err)
	}
	if len(h.FilesRead) != 4 {
		t.Fatalf("expected 4 files read, got %v", h.FilesRead)
	}
	if !strings.HasSuffix(h.Provenance["core.listen_addr"], "90-local.conf") {
		t.Fatalf("expected 90-local.conf provenance for listen_addr, got %q", h.Provenance["core.listen_addr"])
	}
	if !strings.HasSuffix(h.Provenance["memory_tier.max_size_mb"], "20-memory.conf") {
		t.Fatalf("expected 20-memory.conf provenance for max_size_mb, got %q", h.Provenance["memory_tier.max_size_mb"])
	}

	storePath := filepath.Join(dir, "state", "config.json")
	store, err := NewStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	_, addr, err := store.ApplyConfHierarchy(basePath, dropInDir)
	if err != nil {
		t.Fatalf("ApplyConfHierarchy failed: %v", err)
	}
	if addr != "127.0.0.1:18092" {
		t.Fatalf("expected listen addr 127.0.0.1:18092, got %q", addr)
	}
	snap := store.Snapshot()
	if snap.Runtime.Mode != "system" {
		t.Fatalf("expected system mode, got %q", snap.Runtime.Mode)
	}
	if snap.Storage.Root.Path != "/var/lib/romycore" {
		t.Fatalf("expected primary root /var/lib/romycore, got %q", snap.Storage.Root.Path)
	}
	if snap.ModelStorage.Root.Path != "/mnt/ai_ssd/models" {
		t.Fatalf("expected models under fast_root /mnt/ai_ssd/models, got %q", snap.ModelStorage.Root.Path)
	}
	if !snap.Storage.AssetArchive.Enabled || snap.Storage.AssetArchive.Path != "/mnt/ai_hdd/archive" {
		t.Fatalf("expected enabled HDD archive /mnt/ai_hdd/archive, got %+v", snap.Storage.AssetArchive)
	}
	if !snap.MemoryTier.Enabled || snap.MemoryTier.MaxSizeMB != 4096 || snap.MemoryTier.Backend != "tmpfs" || !snap.MemoryTier.Volatile {
		t.Fatalf("unexpected memory tier config: %+v", snap.MemoryTier)
	}
	if len(snap.ConfigSources) != 4 {
		t.Fatalf("expected 4 config sources recorded, got %v", snap.ConfigSources)
	}
}

func TestParseConfRejectsInvalidSyntaxAndValues(t *testing.T) {
	if _, err := ParseConf(strings.NewReader("key = value\n"), "bad.conf"); err == nil {
		t.Fatal("expected error when key appears before any [section]")
	}
	if _, err := ParseConf(strings.NewReader("[core]\nnot_a_pair\n"), "bad.conf"); err == nil {
		t.Fatal("expected error for missing '='")
	}

	dir := t.TempDir()
	badPath := filepath.Join(dir, "romycore.conf")
	if err := os.WriteFile(badPath, []byte("[core]\nruntime_mode = invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfHierarchy(badPath, ""); err == nil {
		t.Fatal("expected validation failure for invalid runtime_mode")
	}
}

func TestRenderConfRoundTrip(t *testing.T) {
	rendered := RenderConfFile("Romy test header", []ConfSection{
		{
			Name: "core",
			Entries: []ConfEntry{
				{Key: "listen_addr", Value: "127.0.0.1:8092"},
				{Key: "runtime_mode", Value: "system"},
			},
		},
		{
			Name: "storage",
			Entries: []ConfEntry{
				{Key: "root", Value: "/var/lib/romycore"},
				{Key: "note", Value: "value with # hash"},
			},
		},
	})
	parsed, err := ParseConf(strings.NewReader(rendered), "rendered.conf")
	if err != nil {
		t.Fatalf("round-trip ParseConf failed: %v\n%s", err, rendered)
	}
	if parsed["core"]["runtime_mode"] != "system" || parsed["storage"]["note"] != "value with # hash" {
		t.Fatalf("unexpected parsed values: %#v", parsed)
	}
}

func TestMemoryAndKnowledgePolicyConf(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "romycore.conf")
	content := `[memory]
enabled = true
backend = tmpfs
mount_point = /run/romycore/working-memory
max_size_mb = 4096
warm_retention_days = 120
idle_consolidate_seconds = 45
enrichment_enabled = true
background_curation_enabled = false
media_webp_max_edge = 1024
media_webp_quality = 85

[knowledge]
external_library_url = http://127.0.0.1:8120
`
	if err := os.WriteFile(basePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ApplyConfHierarchy(basePath, ""); err != nil {
		t.Fatalf("ApplyConfHierarchy failed: %v", err)
	}
	m := store.Snapshot().MemoryTier
	if !m.Enabled || m.MaxSizeMB != 4096 || m.EffectiveWarmRetentionDays() != 120 || m.EffectiveIdleConsolidateSeconds() != 45 {
		t.Fatalf("unexpected memory policy: %+v", m)
	}
	if !m.IsEnrichmentEnabled() || m.IsBackgroundCurationEnabled() {
		t.Fatalf("unexpected enrichment/curation booleans: enrich=%v curate=%v", m.IsEnrichmentEnabled(), m.IsBackgroundCurationEnabled())
	}
	if m.EffectiveMediaWebPMaxEdge() != 1024 || m.EffectiveMediaWebPQuality() != 85 {
		t.Fatalf("unexpected media policy: edge=%d quality=%d", m.EffectiveMediaWebPMaxEdge(), m.EffectiveMediaWebPQuality())
	}
	if m.KnowledgeLibraryURL != "http://127.0.0.1:8120" {
		t.Fatalf("unexpected knowledge_library_url: %q", m.KnowledgeLibraryURL)
	}
}
