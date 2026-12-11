package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const CurrentSchemaVersion = 4

type Backend struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Provider          string `json:"provider"`
	BaseURL           string `json:"base_url"`
	Enabled           bool   `json:"enabled"`
	ExecutionTarget   string `json:"execution_target"` // auto, cpu, igpu, gpu, or unverified
	TargetVerified    bool   `json:"target_verified"`
	TargetSource      string `json:"target_source,omitempty"`
	StoragePath       string `json:"storage_path,omitempty"` // only populated when positively discovered/configured
	StoragePathSource string `json:"storage_path_source,omitempty"`
}

type Assignment struct {
	BackendID string    `json:"backend_id"`
	Model     string    `json:"model"`
	UpdatedAt time.Time `json:"updated_at"`
	Source    string    `json:"source,omitempty"`
}

type DirectorySetting struct {
	Label   string `json:"label"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

type StorageSettings struct {
	Root                 DirectorySetting `json:"root,omitempty"`
	FastWorkspace        DirectorySetting `json:"fast_workspace"`
	Contexts             DirectorySetting `json:"contexts,omitempty"`
	ComfyUI              DirectorySetting `json:"comfyui,omitempty"`
	Runtimes             DirectorySetting `json:"runtimes,omitempty"`
	KnowledgeBase        DirectorySetting `json:"knowledge_base"`
	RenderStaging        DirectorySetting `json:"render_staging"`
	Projects             DirectorySetting `json:"projects"`
	DocumentIntake       DirectorySetting `json:"document_intake"`
	AssetArchive         DirectorySetting `json:"asset_archive"`
	StageArchiveOnDemand bool             `json:"stage_archive_on_demand"`
	StagingCleanupPolicy string           `json:"staging_cleanup_policy"` // manual, after_success, after_delivery
}

// UnifiedStorageLayout describes the complete Romy directory hierarchy derived
// from one user-selected top-level storage root (e.g., on a dedicated fast SSD)
// so models, contexts, runtimes, ComfyUI assets, and workspaces live together
// off the OS root filesystem.
type UnifiedStorageLayout struct {
	Root           string `json:"root"`
	ModelsRoot     string `json:"models_root"`
	OllamaModels   string `json:"ollama_models"`
	LlamaCPPModels string `json:"llama_cpp_models"`
	ComfyUIModels  string `json:"comfyui_models"`
	Contexts       string `json:"contexts"`
	ComfyUI        string `json:"comfyui"`
	Runtimes       string `json:"runtimes"`
	FastWorkspace  string `json:"fast_workspace"`
	RenderStaging  string `json:"render_staging"`
	Projects       string `json:"projects"`
	DocumentIntake string `json:"document_intake"`
	KnowledgeBase  string `json:"knowledge_base"`
	AssetArchive   string `json:"asset_archive,omitempty"`
}

type ProviderModelStore struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	Enabled  bool   `json:"enabled"`
	Managed  bool   `json:"managed"` // true when the path is derived from the configured model root
	ReadOnly bool   `json:"read_only"`
	Source   string `json:"source,omitempty"` // managed, discovered, or user-configured
}

type ModelStorageSettings struct {
	Root   DirectorySetting     `json:"root"`
	Stores []ProviderModelStore `json:"stores"`
}

// ProviderRuntime describes how one provider instance is owned by Romy. A
// missing registration means the backend is external and is never started or
// stopped by Romy. Managed runtimes are started as direct child processes.
type ProviderRuntime struct {
	BackendID        string            `json:"backend_id"`
	Management       string            `json:"management"` // managed or external
	Executable       string            `json:"executable,omitempty"`
	Args             []string          `json:"args,omitempty"`
	Environment      map[string]string `json:"environment,omitempty"`
	WorkingDirectory string            `json:"working_directory,omitempty"`
	LogPath          string            `json:"log_path,omitempty"`
	AutoStart        bool              `json:"auto_start"`
}

type RuntimeSettings struct {
	Mode      string            `json:"mode"` // single-user or system
	Providers []ProviderRuntime `json:"providers"`
}

type Config struct {
	SchemaVersion int                   `json:"schema_version"`
	Backends      []Backend             `json:"backends"`
	Assignments   map[string]Assignment `json:"assignments"`
	Storage       StorageSettings       `json:"storage"`
	ModelStorage  ModelStorageSettings  `json:"model_storage"`
	MemoryTier    MemoryTierSettings    `json:"memory_tier"`
	Runtime       RuntimeSettings       `json:"runtime"`
	ConfigSources []string              `json:"config_sources,omitempty"`
	Migrations    []string              `json:"migrations,omitempty"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	data Config
}

func DefaultConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("ROMY_CONFIG_DIR")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); v != "" {
		return filepath.Join(v, "romy")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "romy-config")
	}
	return filepath.Join(home, ".config", "romy")
}

func DefaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("ROMY_DATA_DIR")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); v != "" {
		return filepath.Join(v, "romy")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "romy-data")
	}
	return filepath.Join(home, ".local", "share", "romy")
}

func DefaultStateDir() string {
	if v := strings.TrimSpace(os.Getenv("ROMY_STATE_DIR")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); v != "" {
		return filepath.Join(v, "romy")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "romy-state")
	}
	return filepath.Join(home, ".local", "state", "romy")
}

func NewStore(path string) (*Store, error) {
	if path == "" {
		path = filepath.Join(DefaultConfigDir(), "config.json")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create config directory: %w", err)
	}
	s := &Store{path: path, data: Config{SchemaVersion: CurrentSchemaVersion, Backends: []Backend{}, Assignments: map[string]Assignment{}, Storage: DefaultStorageSettings(), ModelStorage: DefaultModelStorageSettings(), MemoryTier: DefaultMemoryTierSettings(), Runtime: DefaultRuntimeSettings()}}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, fmt.Errorf("decode config %s: %w", path, err)
		}
		if s.data.SchemaVersion > CurrentSchemaVersion {
			return nil, fmt.Errorf("config schema %d is newer than this Romy build (%d)", s.data.SchemaVersion, CurrentSchemaVersion)
		}
		if s.data.Assignments == nil {
			s.data.Assignments = map[string]Assignment{}
		}
		if s.data.Backends == nil {
			s.data.Backends = []Backend{}
		}
		if s.data.ModelStorage.Stores == nil {
			s.data.ModelStorage.Stores = []ProviderModelStore{}
		}
		if s.data.Runtime.Providers == nil {
			s.data.Runtime.Providers = []ProviderRuntime{}
		}
		migrated := false
		if strings.TrimSpace(s.data.ModelStorage.Root.Path) == "" {
			s.data.ModelStorage = DefaultModelStorageSettings()
			migrated = true
		}
		if s.data.SchemaVersion == 0 {
			s.data.SchemaVersion = CurrentSchemaVersion
		}
		if strings.TrimSpace(s.data.Runtime.Mode) == "" {
			s.data.Runtime = DefaultRuntimeSettings()
			migrated = true
		}
		if strings.TrimSpace(s.data.Storage.FastWorkspace.Path) == "" {
			s.data.Storage = DefaultStorageSettings()
			migrated = true
		}
		if strings.TrimSpace(s.data.Storage.DocumentIntake.Path) == "" {
			s.data.Storage.DocumentIntake = defaultDocumentIntake()
			migrated = true
		}
		if s.data.Storage.StagingCleanupPolicy == "" {
			s.data.Storage.StagingCleanupPolicy = "manual"
			migrated = true
		}
		if migrated || s.data.SchemaVersion < CurrentSchemaVersion {
			s.data.Migrations = append(s.data.Migrations, "initialized configurable storage locations; preserved existing files")
			s.data.SchemaVersion = CurrentSchemaVersion
			if err := writeAtomic(path, s.data); err != nil {
				return nil, fmt.Errorf("persist configuration migration: %w", err)
			}
		}
		return s, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

// ApplyConfHierarchy loads the standard Linux /etc/romycore.conf baseline and
// lexically ordered /etc/romycore.d/*.conf snippets, overlaying them onto the
// live config without losing existing runtime backends or assignments.
func (s *Store) ApplyConfHierarchy(basePath, dropInDir string) (*ConfHierarchy, string, error) {
	h, err := LoadConfHierarchy(basePath, dropInDir)
	if err != nil {
		return nil, "", err
	}
	if len(h.FilesRead) == 0 {
		return h, "", nil
	}
	var listenAddr string
	if err := s.Update(func(c *Config) error {
		addr, applyErr := ApplyConfHierarchy(c, h)
		if applyErr != nil {
			return applyErr
		}
		listenAddr = addr
		return nil
	}); err != nil {
		return nil, "", err
	}
	return h, listenAddr, nil
}

func (s *Store) Snapshot() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.data)
}

func cloneConfig(in Config) Config {
	out := in
	out.Backends = append([]Backend{}, in.Backends...)
	out.Assignments = make(map[string]Assignment, len(in.Assignments))
	for k, v := range in.Assignments {
		out.Assignments[k] = v
	}
	out.Migrations = append([]string{}, in.Migrations...)
	out.ConfigSources = append([]string{}, in.ConfigSources...)
	out.ModelStorage.Stores = append([]ProviderModelStore{}, in.ModelStorage.Stores...)
	out.Runtime.Providers = append([]ProviderRuntime{}, in.Runtime.Providers...)
	for i := range out.Runtime.Providers {
		out.Runtime.Providers[i].Args = append([]string{}, in.Runtime.Providers[i].Args...)
		if in.Runtime.Providers[i].Environment != nil {
			out.Runtime.Providers[i].Environment = make(map[string]string, len(in.Runtime.Providers[i].Environment))
			for k, v := range in.Runtime.Providers[i].Environment {
				out.Runtime.Providers[i].Environment[k] = v
			}
		}
	}
	return out
}

func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate := cloneConfig(s.data)
	if err := fn(&candidate); err != nil {
		return err
	}
	candidate.SchemaVersion = CurrentSchemaVersion
	if candidate.Assignments == nil {
		candidate.Assignments = map[string]Assignment{}
	}
	if candidate.Backends == nil {
		candidate.Backends = []Backend{}
	}
	if candidate.ModelStorage.Stores == nil {
		candidate.ModelStorage.Stores = []ProviderModelStore{}
	}
	if strings.TrimSpace(candidate.ModelStorage.Root.Path) == "" {
		candidate.ModelStorage = DefaultModelStorageSettings()
	}
	if strings.TrimSpace(candidate.Runtime.Mode) == "" {
		candidate.Runtime = DefaultRuntimeSettings()
	}
	if candidate.Runtime.Providers == nil {
		candidate.Runtime.Providers = []ProviderRuntime{}
	}
	if err := ValidateRuntimeSettings(candidate.Runtime); err != nil {
		return err
	}
	if strings.TrimSpace(candidate.Storage.FastWorkspace.Path) == "" {
		candidate.Storage = DefaultStorageSettings()
	}
	if err := writeAtomic(s.path, candidate); err != nil {
		return err
	}
	s.data = candidate
	return nil
}

func writeAtomic(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// DefaultStorageSettings derives portable defaults from the user's home and XDG paths.
// An existing ~/InGest directory is preserved as the legacy PDF/document intake location.
func DefaultStorageSettings() StorageSettings {
	dataRoot := DefaultDataDir()
	fastRoot := defaultFastStorageRoot(dataRoot)
	kbRoot := defaultKnowledgeBaseRoot(dataRoot)
	return StorageSettings{
		Root:                 DirectorySetting{Label: "Unified Romy root", Path: dataRoot, Enabled: true},
		FastWorkspace:        DirectorySetting{Label: "Knowledge and staging SSD", Path: fastRoot, Enabled: true},
		Contexts:             DirectorySetting{Label: "Context & session cache", Path: filepath.Join(dataRoot, "contexts"), Enabled: true},
		ComfyUI:              DirectorySetting{Label: "ComfyUI app & workflows", Path: filepath.Join(dataRoot, "comfyui"), Enabled: true},
		Runtimes:             DirectorySetting{Label: "Managed runtimes & venvs", Path: filepath.Join(dataRoot, "runtimes"), Enabled: true},
		KnowledgeBase:        DirectorySetting{Label: "Knowledge collections", Path: kbRoot, Enabled: true},
		RenderStaging:        DirectorySetting{Label: "Temporary render staging", Path: filepath.Join(fastRoot, "render-staging"), Enabled: true},
		Projects:             DirectorySetting{Label: "Projects", Path: filepath.Join(dataRoot, "workspace", "projects"), Enabled: true},
		DocumentIntake:       defaultDocumentIntake(),
		AssetArchive:         defaultAssetArchive(),
		StageArchiveOnDemand: true,
		StagingCleanupPolicy: "manual",
	}
}

// DeriveUnifiedStorageLayout computes the complete single-root directory layout
// under one user-selected top-level path (e.g. a dedicated fast SSD such as
// /srv/romy or the portable XDG default ~/.local/share/romy) so models,
// contexts, runtimes, ComfyUI, and workspace staging stay off the OS root disk.
func DeriveUnifiedStorageLayout(rootPath string) (UnifiedStorageLayout, error) {
	root, err := ExpandUserPath(rootPath)
	if err != nil {
		return UnifiedStorageLayout{}, fmt.Errorf("unified storage root: %w", err)
	}
	modelsRoot := filepath.Join(root, "models")
	ollamaStore, err := SuggestedProviderStorePath(modelsRoot, "ollama")
	if err != nil {
		return UnifiedStorageLayout{}, err
	}
	llamaStore, err := SuggestedProviderStorePath(modelsRoot, "llama.cpp")
	if err != nil {
		return UnifiedStorageLayout{}, err
	}
	comfyStore, err := SuggestedProviderStorePath(modelsRoot, "comfyui")
	if err != nil {
		return UnifiedStorageLayout{}, err
	}
	workspace := filepath.Join(root, "workspace")
	return UnifiedStorageLayout{
		Root:           root,
		ModelsRoot:     modelsRoot,
		OllamaModels:   ollamaStore,
		LlamaCPPModels: llamaStore,
		ComfyUIModels:  comfyStore,
		Contexts:       filepath.Join(root, "contexts"),
		ComfyUI:        filepath.Join(root, "comfyui"),
		Runtimes:       filepath.Join(root, "runtimes"),
		FastWorkspace:  workspace,
		RenderStaging:  filepath.Join(workspace, "render-staging"),
		Projects:       filepath.Join(workspace, "projects"),
		DocumentIntake: filepath.Join(workspace, "document-intake"),
		KnowledgeBase:  filepath.Join(workspace, "knowledge-base"),
	}, nil
}

// ApplyUnifiedStorageRoot updates Storage and (unless keepExistingModelRoot is
// true) ModelStorage to live cleanly under one user-selected top-level root.
// It never creates, moves, or deletes files on disk.
func ApplyUnifiedStorageRoot(cfg *Config, rootPath string, keepExistingModelRoot bool, assetArchivePath string) (UnifiedStorageLayout, error) {
	layout, err := DeriveUnifiedStorageLayout(rootPath)
	if err != nil {
		return UnifiedStorageLayout{}, err
	}

	nextStorage := cfg.Storage
	nextStorage.Root = DirectorySetting{Label: "Unified Romy root", Path: layout.Root, Enabled: true}
	nextStorage.FastWorkspace = DirectorySetting{Label: "Fast workspace", Path: layout.FastWorkspace, Enabled: true}
	nextStorage.Contexts = DirectorySetting{Label: "Context & session cache", Path: layout.Contexts, Enabled: true}
	nextStorage.ComfyUI = DirectorySetting{Label: "ComfyUI app & workflows", Path: layout.ComfyUI, Enabled: true}
	nextStorage.Runtimes = DirectorySetting{Label: "Managed runtimes & venvs", Path: layout.Runtimes, Enabled: true}
	nextStorage.RenderStaging = DirectorySetting{Label: "Temporary render staging", Path: layout.RenderStaging, Enabled: true}
	nextStorage.Projects = DirectorySetting{Label: "Projects", Path: layout.Projects, Enabled: true}
	nextStorage.DocumentIntake = DirectorySetting{Label: "Document intake", Path: layout.DocumentIntake, Enabled: true}
	nextStorage.KnowledgeBase = DirectorySetting{Label: "Knowledge collections", Path: layout.KnowledgeBase, Enabled: true}

	archiveTrim := strings.TrimSpace(assetArchivePath)
	if archiveTrim != "" {
		nextStorage.AssetArchive = DirectorySetting{
			Label:   "Long-term asset archive",
			Path:    archiveTrim,
			Enabled: true,
		}
		layout.AssetArchive = archiveTrim
	}

	normStorage, err := NormalizeStorageSettings(nextStorage)
	if err != nil {
		return UnifiedStorageLayout{}, err
	}
	if normStorage.AssetArchive.Enabled {
		layout.AssetArchive = normStorage.AssetArchive.Path
	}

	nextModels := cfg.ModelStorage
	if keepExistingModelRoot && strings.TrimSpace(nextModels.Root.Path) != "" {
		existingRoot, expandErr := ExpandUserPath(nextModels.Root.Path)
		if expandErr != nil {
			return UnifiedStorageLayout{}, expandErr
		}
		layout.ModelsRoot = existingRoot
		if p, pErr := SuggestedProviderStorePath(existingRoot, "ollama"); pErr == nil {
			layout.OllamaModels = p
		}
		if p, pErr := SuggestedProviderStorePath(existingRoot, "llama.cpp"); pErr == nil {
			layout.LlamaCPPModels = p
		}
		if p, pErr := SuggestedProviderStorePath(existingRoot, "comfyui"); pErr == nil {
			layout.ComfyUIModels = p
		}
	} else {
		nextModels.Root = DirectorySetting{Label: "Model storage", Path: layout.ModelsRoot, Enabled: true}
		for i := range nextModels.Stores {
			if nextModels.Stores[i].Managed {
				nextModels.Stores[i].Path = ""
			}
		}
	}

	ensureStore := func(id, provider, label string) {
		for _, s := range nextModels.Stores {
			if strings.EqualFold(s.Provider, provider) && s.Enabled {
				return
			}
		}
		nextModels.Stores = append(nextModels.Stores, ProviderModelStore{
			ID:       id,
			Provider: provider,
			Label:    label,
			Enabled:  true,
			Managed:  true,
			Source:   "managed",
		})
	}
	ensureStore("ollama-shared", "ollama", "Ollama shared model store (all compute pipes)")
	ensureStore("llama-cpp-shared", "llama.cpp", "llama.cpp shared GGUF store")
	ensureStore("comfyui-shared", "comfyui", "ComfyUI shared checkpoints & models")

	normModels, err := NormalizeModelStorageSettings(nextModels)
	if err != nil {
		return UnifiedStorageLayout{}, err
	}

	// Keep layout aligned with actual enabled provider store paths (e.g. if a user
	// kept an existing custom/managed store path).
	for _, st := range normModels.Stores {
		if !st.Enabled {
			continue
		}
		switch strings.ToLower(st.Provider) {
		case "ollama":
			layout.OllamaModels = st.Path
		case "llama.cpp":
			layout.LlamaCPPModels = st.Path
		case "comfyui":
			layout.ComfyUIModels = st.Path
		}
	}

	cfg.Storage = normStorage
	cfg.ModelStorage = normModels
	return layout, nil
}

// DefaultModelStorageSettings returns a portable, per-user root. It does not
// assume /srv or any machine-specific mountpoint and does not create directories.
func DefaultModelStorageSettings() ModelStorageSettings {
	root := strings.TrimSpace(os.Getenv("ROMY_MODEL_STORAGE_ROOT"))
	if root == "" {
		root = filepath.Join(DefaultDataDir(), "models")
	}
	if expanded, err := ExpandUserPath(root); err == nil {
		root = expanded
	} else {
		root = filepath.Join(DefaultDataDir(), "models")
	}
	return ModelStorageSettings{
		Root:   DirectorySetting{Label: "Model storage", Path: root, Enabled: true},
		Stores: []ProviderModelStore{},
	}
}

// SuggestedProviderStorePath derives a provider-native store location beneath
// the user's selected model root. Providers may override this with native paths.
func SuggestedProviderStorePath(root, provider string) (string, error) {
	resolved, err := ExpandUserPath(root)
	if err != nil {
		return "", err
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if !validStorageID(provider) {
		return "", fmt.Errorf("invalid provider id %q", provider)
	}
	return filepath.Join(resolved, "providers", provider, "models"), nil
}

func NormalizeModelStorageSettings(in ModelStorageSettings) (ModelStorageSettings, error) {
	defaults := DefaultModelStorageSettings()
	if strings.TrimSpace(in.Root.Path) == "" {
		in.Root = defaults.Root
	}
	if strings.TrimSpace(in.Root.Label) == "" {
		in.Root.Label = "Model storage"
	}
	root, err := ExpandUserPath(in.Root.Path)
	if err != nil {
		return in, fmt.Errorf("model storage root: %w", err)
	}
	in.Root.Path = root
	in.Root.Enabled = true
	if in.Stores == nil {
		in.Stores = []ProviderModelStore{}
	}
	seenIDs := map[string]bool{}
	for i := range in.Stores {
		store := &in.Stores[i]
		store.ID = strings.TrimSpace(store.ID)
		store.Provider = strings.ToLower(strings.TrimSpace(store.Provider))
		if !validStorageID(store.ID) {
			return in, fmt.Errorf("model store has invalid id %q", store.ID)
		}
		if !validStorageID(store.Provider) {
			return in, fmt.Errorf("model store %q has invalid provider id %q", store.ID, store.Provider)
		}
		if seenIDs[store.ID] {
			return in, fmt.Errorf("duplicate model store id %q", store.ID)
		}
		seenIDs[store.ID] = true
		if strings.TrimSpace(store.Label) == "" {
			store.Label = store.Provider + " model store"
		}
		if store.Managed {
			store.Path = filepath.Join(root, "providers", store.Provider, "models")
		} else if strings.TrimSpace(store.Path) == "" {
			return in, fmt.Errorf("model store %q is unmanaged but has no configured path", store.ID)
		}
		store.Path, err = ExpandUserPath(store.Path)
		if err != nil {
			return in, fmt.Errorf("model store %q: %w", store.ID, err)
		}
		if store.Source == "" {
			if store.Managed {
				store.Source = "managed"
			} else {
				store.Source = "user-configured"
			}
		}
	}
	for i := range in.Stores {
		for j := i + 1; j < len(in.Stores); j++ {
			if pathsOverlap(in.Stores[i].Path, in.Stores[j].Path) {
				return in, fmt.Errorf("model stores %q and %q overlap; provider stores must have independent paths", in.Stores[i].ID, in.Stores[j].ID)
			}
		}
	}
	return in, nil
}

func validStorageID(value string) bool {
	if value == "" || len(value) > 80 {
		return false
	}
	for i, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (i > 0 && strings.ContainsRune("._-", r)) {
			continue
		}
		return false
	}
	return true
}

// defaultFastStorageRoot uses a per-user default unless the user explicitly
// chooses another location. Hardware discovery may suggest mounts, but must
// never silently assign them to an application's storage role.
func defaultFastStorageRoot(dataRoot string) string {
	// Discovering a mount does not grant Romy permission to select it. A user
	// chooses fast storage during first-run setup; until then use the portable
	// per-user XDG workspace default.
	if configured := strings.TrimSpace(os.Getenv("ROMY_FAST_STORAGE_ROOT")); configured != "" {
		if resolved, err := ExpandUserPath(configured); err == nil {
			return resolved
		}
		return configured
	}
	return filepath.Join(dataRoot, "workspace")
}

func defaultKnowledgeBaseRoot(dataRoot string) string {
	if configured := strings.TrimSpace(os.Getenv("ROMY_KNOWLEDGE_BASE_DIR")); configured != "" {
		return configured
	}
	legacy := strings.TrimSpace(os.Getenv("ROMY_LEGACY_KB_BASES_DIR"))
	if legacy != "" {
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			return legacy
		}
	}
	return filepath.Join(dataRoot, "workspace", "knowledge-base")
}

// defaultAssetArchive never assumes that a particular mountpoint belongs to
// Romy. Optional archive locations are selected explicitly by each user.
func defaultAssetArchive() DirectorySetting {
	if configured := strings.TrimSpace(os.Getenv("ROMY_ASSET_ARCHIVE_DIR")); configured != "" {
		return DirectorySetting{Label: "Long-term asset archive", Path: configured, Enabled: false}
	}
	return DirectorySetting{Label: "Long-term asset archive", Path: "", Enabled: false}
}

func defaultDocumentIntake() DirectorySetting {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		legacy := filepath.Join(home, "InGest")
		if info, statErr := os.Stat(legacy); statErr == nil && info.IsDir() {
			return DirectorySetting{Label: "Document intake", Path: legacy, Enabled: true}
		}
	}
	return DirectorySetting{Label: "Document intake", Path: filepath.Join(DefaultDataDir(), "workspace", "document-intake"), Enabled: true}
}

// ExpandUserPath expands only a leading ~/ and returns a clean absolute path.
func ExpandUserPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("path is required")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("cannot resolve the current user's home directory")
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, strings.TrimPrefix(raw, "~/"))
		}
	} else if strings.HasPrefix(raw, "~") {
		return "", errors.New("only the current user's ~ and ~/ paths are supported")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", raw, err)
	}
	return filepath.Clean(abs), nil
}

func NormalizeStorageSettings(in StorageSettings) (StorageSettings, error) {
	defaults := DefaultStorageSettings()
	if strings.TrimSpace(in.Root.Path) == "" {
		in.Root = defaults.Root
	}
	if strings.TrimSpace(in.FastWorkspace.Path) == "" {
		in.FastWorkspace = defaults.FastWorkspace
	}
	if strings.TrimSpace(in.KnowledgeBase.Path) == "" {
		in.KnowledgeBase = defaults.KnowledgeBase
	}
	if strings.TrimSpace(in.DocumentIntake.Path) == "" {
		in.DocumentIntake = defaults.DocumentIntake
	}

	rootPath, err := ExpandUserPath(in.Root.Path)
	if err != nil {
		return in, fmt.Errorf("%s: %w", labelOr(in.Root.Label, "Unified Romy root"), err)
	}
	in.Root.Path = rootPath
	in.Root.Enabled = true
	if strings.TrimSpace(in.Root.Label) == "" {
		in.Root.Label = "Unified Romy root"
	}

	if strings.TrimSpace(in.Contexts.Path) == "" {
		in.Contexts.Path = filepath.Join(rootPath, "contexts")
	}
	if strings.TrimSpace(in.ComfyUI.Path) == "" {
		in.ComfyUI.Path = filepath.Join(rootPath, "comfyui")
	}
	if strings.TrimSpace(in.Runtimes.Path) == "" {
		in.Runtimes.Path = filepath.Join(rootPath, "runtimes")
	}

	// Resolve the chosen fast workspace before deriving child defaults. This is
	// important when a user selects a dedicated SSD rather than the XDG default.
	fastPath, err := ExpandUserPath(in.FastWorkspace.Path)
	if err != nil {
		return in, fmt.Errorf("%s: %w", labelOr(in.FastWorkspace.Label, "Fast workspace"), err)
	}
	in.FastWorkspace.Path = fastPath
	if strings.TrimSpace(in.RenderStaging.Path) == "" {
		in.RenderStaging.Path = filepath.Join(fastPath, "render-staging")
	}
	if strings.TrimSpace(in.Projects.Path) == "" {
		in.Projects.Path = filepath.Join(fastPath, "projects")
	}

	if strings.TrimSpace(in.FastWorkspace.Label) == "" {
		in.FastWorkspace.Label = "Fast workspace"
	}
	if strings.TrimSpace(in.Contexts.Label) == "" {
		in.Contexts.Label = "Context & session cache"
	}
	if strings.TrimSpace(in.ComfyUI.Label) == "" {
		in.ComfyUI.Label = "ComfyUI app & workflows"
	}
	if strings.TrimSpace(in.Runtimes.Label) == "" {
		in.Runtimes.Label = "Managed runtimes & venvs"
	}
	if strings.TrimSpace(in.KnowledgeBase.Label) == "" {
		in.KnowledgeBase.Label = "Knowledge base"
	}
	if strings.TrimSpace(in.RenderStaging.Label) == "" {
		in.RenderStaging.Label = "Render staging"
	}
	if strings.TrimSpace(in.Projects.Label) == "" {
		in.Projects.Label = "Projects"
	}
	if strings.TrimSpace(in.DocumentIntake.Label) == "" {
		in.DocumentIntake.Label = "Document intake"
	}
	if strings.TrimSpace(in.AssetArchive.Label) == "" {
		in.AssetArchive.Label = "Asset archive"
	}

	locations := []*DirectorySetting{
		&in.Contexts,
		&in.ComfyUI,
		&in.Runtimes,
		&in.KnowledgeBase,
		&in.RenderStaging,
		&in.Projects,
		&in.DocumentIntake,
	}
	for _, loc := range locations {
		resolved, err := ExpandUserPath(loc.Path)
		if err != nil {
			return in, fmt.Errorf("%s: %w", loc.Label, err)
		}
		loc.Path = resolved
		loc.Enabled = true
	}
	in.FastWorkspace.Enabled = true

	if in.AssetArchive.Enabled {
		resolved, err := ExpandUserPath(in.AssetArchive.Path)
		if err != nil {
			return in, fmt.Errorf("asset archive: %w", err)
		}
		if pathsOverlap(fastPath, resolved) || pathsOverlap(rootPath, resolved) {
			return in, errors.New("asset archive must be separate from the fast workspace; choose a distinct volume or directory")
		}
		in.AssetArchive.Path = resolved
	} else if strings.TrimSpace(in.AssetArchive.Path) != "" {
		resolved, err := ExpandUserPath(in.AssetArchive.Path)
		if err != nil {
			return in, fmt.Errorf("asset archive: %w", err)
		}
		in.AssetArchive.Path = resolved
	}
	if in.StagingCleanupPolicy == "" {
		in.StagingCleanupPolicy = "manual"
	}
	switch in.StagingCleanupPolicy {
	case "manual", "after_success", "after_delivery":
	default:
		return in, fmt.Errorf("invalid staging_cleanup_policy %q", in.StagingCleanupPolicy)
	}
	return in, nil
}

func labelOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func pathsOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	within := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		if err != nil {
			return true
		}
		return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
	}
	return within(a, b) || within(b, a)
}

func DefaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{Mode: "single-user", Providers: []ProviderRuntime{}}
}

func ValidateRuntimeSettings(settings RuntimeSettings) error {
	mode := strings.TrimSpace(settings.Mode)
	if mode != "single-user" && mode != "system" {
		return fmt.Errorf("runtime mode must be single-user or system, got %q", settings.Mode)
	}
	seen := map[string]bool{}
	for _, runtime := range settings.Providers {
		id := strings.TrimSpace(runtime.BackendID)
		if !validStorageID(id) {
			return fmt.Errorf("invalid runtime backend_id %q", runtime.BackendID)
		}
		if seen[id] {
			return fmt.Errorf("runtime for backend %q is registered more than once", id)
		}
		seen[id] = true
		management := strings.TrimSpace(runtime.Management)
		if management != "managed" && management != "external" {
			return fmt.Errorf("runtime %q management must be managed or external", id)
		}
		if management == "managed" && strings.TrimSpace(runtime.Executable) == "" {
			return fmt.Errorf("managed runtime %q requires an executable", id)
		}
		if strings.ContainsRune(runtime.Executable, 0) {
			return fmt.Errorf("runtime %q executable contains a NUL byte", id)
		}
		for _, arg := range runtime.Args {
			if strings.ContainsRune(arg, 0) {
				return fmt.Errorf("runtime %q argument contains a NUL byte", id)
			}
		}
		for key, value := range runtime.Environment {
			if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
				return fmt.Errorf("runtime %q has an invalid environment entry", id)
			}
		}
	}
	return nil
}

// ValidateLocalBackendURL keeps configured execution backends on this
// machine. Remote model/software repositories are handled by acquisition
// integrations and must never be used as inference or tool-execution targets.
func ValidateLocalBackendURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("backend base_url must be an absolute local http:// or https:// URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("backend base_url must not contain credentials, a query or a fragment")
	}
	host := strings.Trim(u.Hostname(), "[]")
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return errors.New("backend service endpoints must be local; remote URLs are reserved for model and software acquisition")
		}
	}
	return nil
}

func ValidateBackend(b Backend) error {
	b.ID = strings.TrimSpace(b.ID)
	if !validStorageID(b.ID) {
		return fmt.Errorf("invalid backend id %q", b.ID)
	}
	if strings.TrimSpace(b.Name) == "" {
		return errors.New("backend name is required")
	}
	provider := strings.ToLower(strings.TrimSpace(b.Provider))
	if !validStorageID(provider) {
		return fmt.Errorf("invalid provider id %q", b.Provider)
	}
	if err := ValidateLocalBackendURL(b.BaseURL); err != nil {
		return err
	}
	switch b.ExecutionTarget {
	case "", "auto", "cpu", "igpu", "gpu", "cuda", "rocm", "vulkan", "unverified":
	default:
		return fmt.Errorf("invalid execution_target %q", b.ExecutionTarget)
	}
	return nil
}
