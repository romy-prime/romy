package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"romy/internal/config"
	"romy/internal/runtimes"
	"romy/internal/storage"
)

// ManagedGGUFInventory reports GGUF model files found inside Romy's own
// configured/managed llama.cpp model storage locations.
type ManagedGGUFInventory struct {
	SearchedDirectories []string                `json:"searched_directories"`
	SuggestedDirectory  string                  `json:"suggested_directory,omitempty"`
	Models              []storage.GGUFModelFile `json:"models"`
	Warnings            []string                `json:"warnings,omitempty"`
}

// ListManagedGGUFModels scans strictly Romy's configured llama.cpp model stores,
// the suggested managed llama.cpp store beneath ModelStorage.Root, and model
// directories explicitly referenced by Romy-managed llama.cpp runtimes.
// Non-owned external directories are never scanned.
func (s *Service) ListManagedGGUFModels() ManagedGGUFInventory {
	cfg := s.Config.Snapshot()
	inv := ManagedGGUFInventory{
		SearchedDirectories: make([]string, 0),
		Models:              make([]storage.GGUFModelFile, 0),
	}

	seenDirs := map[string]bool{}
	addDir := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		canonical, err := storage.CanonicalPath(raw)
		if err != nil {
			inv.Warnings = append(inv.Warnings, fmt.Sprintf("skipping invalid GGUF store path %q: %v", raw, err))
			return
		}
		if seenDirs[canonical] {
			return
		}
		seenDirs[canonical] = true
		inv.SearchedDirectories = append(inv.SearchedDirectories, canonical)
	}

	if suggested, err := config.SuggestedProviderStorePath(cfg.ModelStorage.Root.Path, "llama.cpp"); err == nil {
		inv.SuggestedDirectory = suggested
		addDir(suggested)
	}

	for _, store := range cfg.ModelStorage.Stores {
		if store.Enabled && strings.EqualFold(store.Provider, "llama.cpp") {
			addDir(store.Path)
		}
	}

	backendsByID := make(map[string]config.Backend, len(cfg.Backends))
	for _, b := range cfg.Backends {
		backendsByID[b.ID] = b
	}
	for _, rt := range cfg.Runtime.Providers {
		if !strings.EqualFold(rt.Management, "managed") {
			continue
		}
		b, ok := backendsByID[rt.BackendID]
		if !ok || !strings.EqualFold(b.Provider, "llama.cpp") {
			continue
		}
		modelFile, modelsDir := runtimes.ExtractLlamaCPPModelLocation(rt.Args, rt.Environment)
		if modelsDir != "" {
			addDir(modelsDir)
		} else if modelFile != "" {
			if expanded, err := config.ExpandUserPath(modelFile); err == nil {
				addDir(filepath.Dir(expanded))
			}
		}
	}

	sort.Strings(inv.SearchedDirectories)
	seenFiles := map[string]bool{}
	for _, dir := range inv.SearchedDirectories {
		files, err := storage.ScanGGUFDirectory(dir)
		if err != nil {
			inv.Warnings = append(inv.Warnings, fmt.Sprintf("%s: %v", dir, err))
			continue
		}
		for _, f := range files {
			if seenFiles[f.Path] {
				continue
			}
			seenFiles[f.Path] = true
			inv.Models = append(inv.Models, f)
		}
	}
	sort.Slice(inv.Models, func(i, j int) bool {
		return inv.Models[i].Path < inv.Models[j].Path
	})
	return inv
}
