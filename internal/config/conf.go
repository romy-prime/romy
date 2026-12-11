package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	DefaultSystemConfFile = "/etc/romycore.conf"
	DefaultSystemConfDir  = "/etc/romycore.d"
	DefaultSystemRoot     = "/var/lib/romycore"
)

// MemoryTierSettings configures Romy's 5-layer Memory, Context & Knowledge Engine:
// the volatile RAM working-memory tier (tmpfs), warm/deep retention policy,
// active enrichment & background curation behavior, modality-preserving media
// defaults, and optional external Knowledge Library endpoint.
type MemoryTierSettings struct {
	Enabled                   bool   `json:"enabled"`
	Backend                   string `json:"backend"`     // tmpfs (default) or zram
	MountPoint                string `json:"mount_point"` // e.g. /run/romycore/working-memory
	MaxSizeMB                 int    `json:"max_size_mb"` // hardware-aware cap, e.g. 4096
	Volatile                  bool   `json:"volatile"`    // always true for RAM acceleration layer
	WarmRetentionDays         int    `json:"warm_retention_days,omitempty"`
	IdleConsolidateSeconds    int    `json:"idle_consolidate_seconds,omitempty"`
	EnrichmentEnabled         *bool  `json:"enrichment_enabled,omitempty"`
	BackgroundCurationEnabled *bool  `json:"background_curation_enabled,omitempty"`
	MediaWebPMaxEdge          int    `json:"media_webp_max_edge,omitempty"`
	MediaWebPQuality          int    `json:"media_webp_quality,omitempty"`
	KnowledgeLibraryURL       string `json:"knowledge_library_url,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func DefaultMemoryTierSettings() MemoryTierSettings {
	return MemoryTierSettings{
		Enabled:                   false,
		Backend:                   "tmpfs",
		MountPoint:                "/run/romycore/working-memory",
		MaxSizeMB:                 4096,
		Volatile:                  true,
		WarmRetentionDays:         90,
		IdleConsolidateSeconds:    120,
		EnrichmentEnabled:         boolPtr(true),
		BackgroundCurationEnabled: boolPtr(true),
		MediaWebPMaxEdge:          1280,
		MediaWebPQuality:          82,
	}
}

// EffectiveWarmRetentionDays returns the warm SSD aging threshold in days.
func (m MemoryTierSettings) EffectiveWarmRetentionDays() int {
	if m.WarmRetentionDays <= 0 {
		return 90
	}
	return m.WarmRetentionDays
}

// EffectiveIdleConsolidateSeconds returns the idle threshold before romy-learn
// batches active session context for curation.
func (m MemoryTierSettings) EffectiveIdleConsolidateSeconds() int {
	if m.IdleConsolidateSeconds <= 0 {
		return 120
	}
	return m.IdleConsolidateSeconds
}

// IsEnrichmentEnabled reports whether active conversational context enrichment
// (romy-think) is enabled (defaults to true).
func (m MemoryTierSettings) IsEnrichmentEnabled() bool {
	if m.EnrichmentEnabled == nil {
		return true
	}
	return *m.EnrichmentEnabled
}

// IsBackgroundCurationEnabled reports whether asynchronous curation & lifecycle
// processing (romy-learn / Context Manager) is enabled (defaults to true).
func (m MemoryTierSettings) IsBackgroundCurationEnabled() bool {
	if m.BackgroundCurationEnabled == nil {
		return true
	}
	return *m.BackgroundCurationEnabled
}

// EffectiveMediaWebPMaxEdge returns the maximum pixel edge for stored WebP previews.
func (m MemoryTierSettings) EffectiveMediaWebPMaxEdge() int {
	if m.MediaWebPMaxEdge <= 0 {
		return 1280
	}
	return m.MediaWebPMaxEdge
}

// EffectiveMediaWebPQuality returns the WebP encoding quality (1-100).
func (m MemoryTierSettings) EffectiveMediaWebPQuality() int {
	if m.MediaWebPQuality <= 0 || m.MediaWebPQuality > 100 {
		return 82
	}
	return m.MediaWebPQuality
}

// ConfHierarchy represents the merged Linux /etc/romycore.conf baseline plus
// lexically ordered /etc/romycore.d/*.conf override snippets.
type ConfHierarchy struct {
	BasePath   string                       `json:"base_path"`
	DropInDir  string                       `json:"drop_in_dir"`
	FilesRead  []string                     `json:"files_read"`
	Values     map[string]map[string]string `json:"values"`
	Provenance map[string]string            `json:"provenance"`
}

// ConfEntry is one ordered key = value pair for deterministic .conf generation.
type ConfEntry struct {
	Key     string
	Value   string
	Comment string
}

// ConfSection is one ordered [section] block for deterministic .conf generation.
type ConfSection struct {
	Name    string
	Comment string
	Entries []ConfEntry
}

// ParseConf parses a standard Linux INI/.conf file with [section] headers and
// key = value lines. Comments begin with # or ;.
func ParseConf(r io.Reader, source string) (map[string]map[string]string, error) {
	sections := map[string]map[string]string{}
	currentSection := ""
	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := strings.Index(line, "]")
			if end <= 1 {
				return nil, fmt.Errorf("%s:%d: malformed section header %q", source, lineNo, line)
			}
			trailing := strings.TrimSpace(line[end+1:])
			if trailing != "" && !strings.HasPrefix(trailing, "#") && !strings.HasPrefix(trailing, ";") {
				return nil, fmt.Errorf("%s:%d: unexpected trailing text after section header %q", source, lineNo, line)
			}
			name := strings.ToLower(strings.TrimSpace(line[1:end]))
			if !validConfName(name) {
				return nil, fmt.Errorf("%s:%d: invalid section name %q", source, lineNo, name)
			}
			currentSection = name
			if _, ok := sections[currentSection]; !ok {
				sections[currentSection] = map[string]string{}
			}
			continue
		}
		if currentSection == "" {
			return nil, fmt.Errorf("%s:%d: key/value entry appears before any [section] header", source, lineNo)
		}
		eq := strings.IndexRune(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("%s:%d: expected 'key = value', got %q", source, lineNo, line)
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if !validConfName(key) {
			return nil, fmt.Errorf("%s:%d: invalid key name %q", source, lineNo, key)
		}
		val, err := parseConfValue(strings.TrimSpace(line[eq+1:]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", source, lineNo, err)
		}
		sections[currentSection][key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", source, err)
	}
	return sections, nil
}

func validConfName(s string) bool {
	if s == "" || len(s) > 120 {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func parseConfValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if raw[0] == '"' || raw[0] == '\'' {
		quote := raw[0]
		var out strings.Builder
		escaped := false
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if escaped {
				out.WriteByte(ch)
				escaped = false
				continue
			}
			if quote == '"' && ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				rest := strings.TrimSpace(raw[i+1:])
				if rest != "" && !strings.HasPrefix(rest, "#") && !strings.HasPrefix(rest, ";") {
					return "", fmt.Errorf("unexpected trailing characters after quoted value: %q", rest)
				}
				return out.String(), nil
			}
			out.WriteByte(ch)
		}
		return "", fmt.Errorf("unterminated quoted value %q", raw)
	}
	// Strip inline comment when preceded by whitespace.
	for i := 0; i < len(raw); i++ {
		if (raw[i] == '#' || raw[i] == ';') && i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimSpace(raw[:i]), nil
		}
	}
	return strings.TrimSpace(raw), nil
}

// LoadConfHierarchy loads basePath (typically /etc/romycore.conf) followed by
// all *.conf files in dropInDir (typically /etc/romycore.d/) in strict lexical
// order. Later files deterministically override earlier values for the same
// section.key while preserving provenance.
func LoadConfHierarchy(basePath, dropInDir string) (*ConfHierarchy, error) {
	h := &ConfHierarchy{
		BasePath:   basePath,
		DropInDir:  dropInDir,
		FilesRead:  []string{},
		Values:     map[string]map[string]string{},
		Provenance: map[string]string{},
	}

	mergeFile := func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		parsed, err := ParseConf(f, path)
		if err != nil {
			return err
		}
		h.FilesRead = append(h.FilesRead, path)
		for sec, kvs := range parsed {
			if _, ok := h.Values[sec]; !ok {
				h.Values[sec] = map[string]string{}
			}
			for k, v := range kvs {
				h.Values[sec][k] = v
				h.Provenance[sec+"."+k] = path
			}
		}
		return nil
	}

	if strings.TrimSpace(basePath) != "" {
		if _, err := os.Stat(basePath); err == nil {
			if err := mergeFile(basePath); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("stat %s: %w", basePath, err)
		}
	}

	if strings.TrimSpace(dropInDir) != "" {
		entries, err := os.ReadDir(dropInDir)
		if err == nil {
			var names []string
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				if strings.HasSuffix(name, ".conf") && !strings.HasPrefix(name, ".") {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				full := filepath.Join(dropInDir, name)
				if err := mergeFile(full); err != nil {
					return nil, err
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read drop-in directory %s: %w", dropInDir, err)
		}
	}

	if err := ValidateConfHierarchy(h); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *ConfHierarchy) Get(section, key string) (string, bool) {
	if h == nil {
		return "", false
	}
	sec, ok := h.Values[strings.ToLower(section)]
	if !ok {
		return "", false
	}
	v, ok := sec[strings.ToLower(key)]
	return v, ok
}

// ValidateConfHierarchy checks semantic constraints across the merged .conf hierarchy.
func ValidateConfHierarchy(h *ConfHierarchy) error {
	if h == nil {
		return nil
	}
	if mode, ok := h.Get("core", "runtime_mode"); ok && mode != "" {
		if mode != "single-user" && mode != "system" {
			return fmt.Errorf("core.runtime_mode (%s): must be 'single-user' or 'system', got %q", h.Provenance["core.runtime_mode"], mode)
		}
	}
	if policy, ok := h.Get("storage", "staging_cleanup_policy"); ok && policy != "" {
		switch policy {
		case "manual", "after_success", "after_delivery":
		default:
			return fmt.Errorf("storage.staging_cleanup_policy (%s): invalid value %q", h.Provenance["storage.staging_cleanup_policy"], policy)
		}
	}
	for _, boolKey := range [][2]string{
		{"storage", "asset_archive_enabled"},
		{"storage", "stage_archive_on_demand"},
		{"memory_tier", "enabled"},
		{"memory_tier", "volatile"},
		{"memory_tier", "enrichment_enabled"},
		{"memory_tier", "background_curation_enabled"},
		{"memory", "enabled"},
		{"memory", "volatile"},
		{"memory", "enrichment_enabled"},
		{"memory", "background_curation_enabled"},
	} {
		if raw, ok := h.Get(boolKey[0], boolKey[1]); ok && raw != "" {
			if _, err := parseConfBool(raw); err != nil {
				id := boolKey[0] + "." + boolKey[1]
				return fmt.Errorf("%s (%s): %w", id, h.Provenance[id], err)
			}
		}
	}
	for _, sec := range []string{"memory_tier", "memory"} {
		if backend, ok := h.Get(sec, "backend"); ok && backend != "" {
			switch strings.ToLower(backend) {
			case "tmpfs", "zram":
			default:
				return fmt.Errorf("%s.backend (%s): must be 'tmpfs' or 'zram', got %q", sec, h.Provenance[sec+".backend"], backend)
			}
		}
		for _, intKey := range []struct {
			key   string
			label string
			min   int
			max   int
		}{
			{"max_size_mb", "non-negative integer in MiB", 0, 1048576},
			{"warm_retention_days", "positive integer days", 1, 3650},
			{"idle_consolidate_seconds", "positive integer seconds", 5, 86400},
			{"media_webp_max_edge", "integer pixels (128-8192)", 128, 8192},
			{"media_webp_quality", "integer quality (1-100)", 1, 100},
		} {
			if rawVal, ok := h.Get(sec, intKey.key); ok && rawVal != "" {
				n, err := strconv.Atoi(rawVal)
				if err != nil || n < intKey.min || n > intKey.max {
					id := sec + "." + intKey.key
					return fmt.Errorf("%s (%s): must be a %s, got %q", id, h.Provenance[id], intKey.label, rawVal)
				}
			}
		}
	}
	return nil
}

func parseConfBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "on", "1":
		return true, nil
	case "false", "no", "off", "0":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q (expected true/false or yes/no)", raw)
	}
}

// ApplyConfHierarchy overlays the merged /etc/romycore.conf + /etc/romycore.d/*.conf
// settings onto cfg while preserving existing runtime backends, assignments, and
// unmanaged model stores. Returns any configured [core] listen_addr.
func ApplyConfHierarchy(cfg *Config, h *ConfHierarchy) (string, error) {
	if cfg == nil || h == nil || len(h.FilesRead) == 0 {
		return "", nil
	}
	if err := ValidateConfHierarchy(h); err != nil {
		return "", err
	}

	var listenAddr string
	if v, ok := h.Get("core", "listen_addr"); ok && strings.TrimSpace(v) != "" {
		listenAddr = strings.TrimSpace(v)
	}
	if v, ok := h.Get("core", "runtime_mode"); ok && strings.TrimSpace(v) != "" {
		cfg.Runtime.Mode = strings.TrimSpace(v)
	}

	// Storage topology & paths.
	rootVal, hasRoot := h.Get("storage", "root")
	fastRootVal, hasFastRoot := h.Get("storage", "fast_root")
	archiveVal, hasArchive := h.Get("storage", "asset_archive")
	archiveEnabledVal, hasArchiveEnabled := h.Get("storage", "asset_archive_enabled")

	effectiveRoot := strings.TrimSpace(rootVal)
	if hasFastRoot && strings.TrimSpace(fastRootVal) != "" {
		effectiveRoot = strings.TrimSpace(fastRootVal)
	}

	if hasRoot && strings.TrimSpace(rootVal) != "" || (hasFastRoot && strings.TrimSpace(fastRootVal) != "") {
		archivePath := ""
		if hasArchive && strings.TrimSpace(archiveVal) != "" {
			enabled := true
			if hasArchiveEnabled && strings.TrimSpace(archiveEnabledVal) != "" {
				if parsed, err := parseConfBool(archiveEnabledVal); err == nil {
					enabled = parsed
				}
			}
			if enabled {
				archivePath = strings.TrimSpace(archiveVal)
			}
		}
		if _, err := ApplyUnifiedStorageRoot(cfg, effectiveRoot, false, archivePath); err != nil {
			return "", fmt.Errorf("apply storage root from .conf: %w", err)
		}
		// If both primary root and separate fast_root were specified, keep primary
		// root recorded on Storage.Root while fast workspace/models/contexts stay
		// on fast_root.
		if hasRoot && strings.TrimSpace(rootVal) != "" && hasFastRoot && strings.TrimSpace(fastRootVal) != "" {
			if absRoot, err := ExpandUserPath(rootVal); err == nil {
				cfg.Storage.Root.Path = absRoot
			}
		}
	}

	// Explicit per-directory overrides from [storage].
	setDir := func(key string, dst *DirectorySetting) error {
		if v, ok := h.Get("storage", key); ok && strings.TrimSpace(v) != "" {
			abs, err := ExpandUserPath(v)
			if err != nil {
				return fmt.Errorf("storage.%s: %w", key, err)
			}
			dst.Path = abs
			dst.Enabled = true
		}
		return nil
	}
	for _, pair := range []struct {
		key string
		dst *DirectorySetting
	}{
		{"contexts", &cfg.Storage.Contexts},
		{"comfyui", &cfg.Storage.ComfyUI},
		{"runtimes", &cfg.Storage.Runtimes},
		{"fast_workspace", &cfg.Storage.FastWorkspace},
		{"render_staging", &cfg.Storage.RenderStaging},
		{"projects", &cfg.Storage.Projects},
		{"document_intake", &cfg.Storage.DocumentIntake},
		{"knowledge_base", &cfg.Storage.KnowledgeBase},
	} {
		if err := setDir(pair.key, pair.dst); err != nil {
			return "", err
		}
	}
	if v, ok := h.Get("storage", "models_root"); ok && strings.TrimSpace(v) != "" {
		abs, err := ExpandUserPath(v)
		if err != nil {
			return "", fmt.Errorf("storage.models_root: %w", err)
		}
		cfg.ModelStorage.Root.Path = abs
		cfg.ModelStorage.Root.Enabled = true
		for i := range cfg.ModelStorage.Stores {
			if cfg.ModelStorage.Stores[i].Managed {
				cfg.ModelStorage.Stores[i].Path = ""
			}
		}
		normModels, err := NormalizeModelStorageSettings(cfg.ModelStorage)
		if err != nil {
			return "", err
		}
		cfg.ModelStorage = normModels
	}
	if hasArchive {
		if strings.TrimSpace(archiveVal) == "" {
			cfg.Storage.AssetArchive.Path = ""
			cfg.Storage.AssetArchive.Enabled = false
		} else {
			abs, err := ExpandUserPath(archiveVal)
			if err != nil {
				return "", fmt.Errorf("storage.asset_archive: %w", err)
			}
			cfg.Storage.AssetArchive.Path = abs
			if hasArchiveEnabled && strings.TrimSpace(archiveEnabledVal) != "" {
				b, _ := parseConfBool(archiveEnabledVal)
				cfg.Storage.AssetArchive.Enabled = b
			} else {
				cfg.Storage.AssetArchive.Enabled = true
			}
		}
	} else if hasArchiveEnabled && strings.TrimSpace(archiveEnabledVal) != "" {
		b, _ := parseConfBool(archiveEnabledVal)
		cfg.Storage.AssetArchive.Enabled = b
	}
	if v, ok := h.Get("storage", "stage_archive_on_demand"); ok && strings.TrimSpace(v) != "" {
		b, _ := parseConfBool(v)
		cfg.Storage.StageArchiveOnDemand = b
	}
	if v, ok := h.Get("storage", "staging_cleanup_policy"); ok && strings.TrimSpace(v) != "" {
		cfg.Storage.StagingCleanupPolicy = strings.TrimSpace(v)
	}

	normStorage, err := NormalizeStorageSettings(cfg.Storage)
	if err != nil {
		return "", err
	}
	cfg.Storage = normStorage

	// If managed runtimes still point to a retired/non-existent model store path
	// while a unified .conf models_root is configured, heal their store paths so
	// auto-started pipes do not crash-loop on boot.
	var ollamaManagedPath, llamaManagedPath string
	for _, st := range cfg.ModelStorage.Stores {
		if !st.Enabled {
			continue
		}
		switch strings.ToLower(st.Provider) {
		case "ollama":
			ollamaManagedPath = st.Path
		case "llama.cpp":
			llamaManagedPath = st.Path
		}
	}
	if ollamaManagedPath != "" || llamaManagedPath != "" {
		for i := range cfg.Runtime.Providers {
			rt := &cfg.Runtime.Providers[i]
			if !strings.EqualFold(rt.Management, "managed") {
				continue
			}
			var backend *Backend
			for j := range cfg.Backends {
				if cfg.Backends[j].ID == rt.BackendID {
					backend = &cfg.Backends[j]
					break
				}
			}
			if backend == nil {
				continue
			}
			switch strings.ToLower(backend.Provider) {
			case "ollama":
				if ollamaManagedPath == "" {
					continue
				}
				cur := strings.TrimSpace(rt.Environment["OLLAMA_MODELS"])
				if cur != "" {
					if _, statErr := os.Stat(cur); errors.Is(statErr, os.ErrNotExist) {
						if rt.Environment == nil {
							rt.Environment = map[string]string{}
						}
						rt.Environment["OLLAMA_MODELS"] = ollamaManagedPath
						backend.StoragePath = ollamaManagedPath
					}
				}
			case "llama.cpp":
				if llamaManagedPath == "" {
					continue
				}
				cur := strings.TrimSpace(backend.StoragePath)
				if cur != "" {
					if _, statErr := os.Stat(cur); errors.Is(statErr, os.ErrNotExist) {
						backend.StoragePath = llamaManagedPath
					}
				}
			}
		}
	}

	// Volatile RAM working-memory tier & memory engine settings.
	// Supports both [memory_tier] and [memory] sections for operator convenience.
	if cfg.MemoryTier.Backend == "" {
		cfg.MemoryTier = DefaultMemoryTierSettings()
	}
	for _, sec := range []string{"memory_tier", "memory"} {
		if v, ok := h.Get(sec, "enabled"); ok && strings.TrimSpace(v) != "" {
			b, _ := parseConfBool(v)
			cfg.MemoryTier.Enabled = b
		}
		if v, ok := h.Get(sec, "backend"); ok && strings.TrimSpace(v) != "" {
			cfg.MemoryTier.Backend = strings.ToLower(strings.TrimSpace(v))
		}
		if v, ok := h.Get(sec, "mount_point"); ok && strings.TrimSpace(v) != "" {
			abs, err := ExpandUserPath(v)
			if err != nil {
				return "", fmt.Errorf("%s.mount_point: %w", sec, err)
			}
			cfg.MemoryTier.MountPoint = abs
		}
		if v, ok := h.Get(sec, "max_size_mb"); ok && strings.TrimSpace(v) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			cfg.MemoryTier.MaxSizeMB = n
		}
		if v, ok := h.Get(sec, "volatile"); ok && strings.TrimSpace(v) != "" {
			b, _ := parseConfBool(v)
			cfg.MemoryTier.Volatile = b
		}
		if v, ok := h.Get(sec, "warm_retention_days"); ok && strings.TrimSpace(v) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			cfg.MemoryTier.WarmRetentionDays = n
		}
		if v, ok := h.Get(sec, "idle_consolidate_seconds"); ok && strings.TrimSpace(v) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			cfg.MemoryTier.IdleConsolidateSeconds = n
		}
		if v, ok := h.Get(sec, "enrichment_enabled"); ok && strings.TrimSpace(v) != "" {
			b, _ := parseConfBool(v)
			cfg.MemoryTier.EnrichmentEnabled = boolPtr(b)
		}
		if v, ok := h.Get(sec, "background_curation_enabled"); ok && strings.TrimSpace(v) != "" {
			b, _ := parseConfBool(v)
			cfg.MemoryTier.BackgroundCurationEnabled = boolPtr(b)
		}
		if v, ok := h.Get(sec, "media_webp_max_edge"); ok && strings.TrimSpace(v) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			cfg.MemoryTier.MediaWebPMaxEdge = n
		}
		if v, ok := h.Get(sec, "media_webp_quality"); ok && strings.TrimSpace(v) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			cfg.MemoryTier.MediaWebPQuality = n
		}
	}
	if v, ok := h.Get("knowledge", "external_library_url"); ok {
		cfg.MemoryTier.KnowledgeLibraryURL = strings.TrimSpace(v)
	}

	cfg.ConfigSources = append([]string{}, h.FilesRead...)
	return listenAddr, nil
}

// RenderConfFile formats sections in clean, standard Linux /etc .conf style.
func RenderConfFile(headerComment string, sections []ConfSection) string {
	var b strings.Builder
	if strings.TrimSpace(headerComment) != "" {
		for _, line := range strings.Split(strings.TrimSpace(headerComment), "\n") {
			if strings.TrimSpace(line) == "" {
				b.WriteString("#\n")
			} else {
				b.WriteString("# ")
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
		b.WriteByte('\n')
	}
	for i, sec := range sections {
		if i > 0 {
			b.WriteByte('\n')
		}
		if strings.TrimSpace(sec.Comment) != "" {
			for _, line := range strings.Split(strings.TrimSpace(sec.Comment), "\n") {
				b.WriteString("# ")
				b.WriteString(line)
				b.WriteByte('\n')
			}
		}
		b.WriteByte('[')
		b.WriteString(sec.Name)
		b.WriteString("]\n")
		for _, entry := range sec.Entries {
			if strings.TrimSpace(entry.Comment) != "" {
				b.WriteString("# ")
				b.WriteString(entry.Comment)
				b.WriteByte('\n')
			}
			b.WriteString(entry.Key)
			b.WriteString(" = ")
			b.WriteString(formatConfValue(entry.Value))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func formatConfValue(v string) string {
	if v == "" {
		return ""
	}
	if strings.ContainsAny(v, "#;\"") || strings.HasPrefix(v, " ") || strings.HasSuffix(v, " ") {
		escaped := strings.ReplaceAll(v, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return v
}
