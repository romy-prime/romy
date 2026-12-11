package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"romy/internal/config"
)

type ModelStoreStatus struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	Label          string `json:"label"`
	Path           string `json:"path"`
	Enabled        bool   `json:"enabled"`
	Managed        bool   `json:"managed"`
	ReadOnly       bool   `json:"read_only"`
	Exists         bool   `json:"exists"`
	IsDirectory    bool   `json:"is_directory"`
	Writable       bool   `json:"writable"`
	CheckedPath    string `json:"checked_path,omitempty"`
	MountPoint     string `json:"mount_point,omitempty"`
	Filesystem     string `json:"filesystem,omitempty"`
	MountSource    string `json:"mount_source,omitempty"`
	TotalBytes     uint64 `json:"total_bytes,omitempty"`
	AvailableBytes uint64 `json:"available_bytes,omitempty"`
	Warning        string `json:"warning,omitempty"`
}

type ModelStorageDiagnostics struct {
	Root   DirectoryStatus    `json:"root"`
	Stores []ModelStoreStatus `json:"stores"`
}

// InspectModelStorage is strictly read-only. For missing paths it reports the
// nearest existing parent and never creates directories.
func InspectModelStorage(settings config.ModelStorageSettings) ModelStorageDiagnostics {
	mounts := readMounts("/proc/self/mountinfo")
	root := inspectDirectory(config.DirectorySetting{Label: settings.Root.Label, Path: settings.Root.Path, Enabled: settings.Root.Enabled}, mounts)
	out := ModelStorageDiagnostics{Root: root, Stores: make([]ModelStoreStatus, 0, len(settings.Stores))}
	for _, store := range settings.Stores {
		status := ModelStoreStatus{
			ID: store.ID, Provider: store.Provider, Label: store.Label, Path: store.Path,
			Enabled: store.Enabled, Managed: store.Managed, ReadOnly: store.ReadOnly,
		}
		if !store.Enabled {
			status.Warning = "Provider store is disabled"
			out.Stores = append(out.Stores, status)
			continue
		}
		loc := inspectDirectory(config.DirectorySetting{Label: store.Label, Path: store.Path, Enabled: true}, mounts)
		status.Exists, status.IsDirectory, status.Writable = loc.Exists, loc.IsDirectory, loc.Writable
		status.CheckedPath, status.MountPoint, status.Filesystem, status.MountSource = loc.CheckedPath, loc.MountPoint, loc.Filesystem, loc.MountSource
		status.TotalBytes, status.AvailableBytes, status.Warning = loc.TotalBytes, loc.AvailableBytes, loc.Warning
		if store.ReadOnly && status.Warning == "" {
			status.Warning = "Provider store is registered read-only; Romy will not prepare or modify it"
		}
		out.Stores = append(out.Stores, status)
	}
	return out
}

func inspectDirectory(loc config.DirectorySetting, mounts []mountEntry) DirectoryStatus {
	status := DirectoryStatus{Label: loc.Label, Path: loc.Path, Enabled: loc.Enabled}
	if !loc.Enabled {
		status.Warning = "This storage location is disabled"
		return status
	}
	probePath := filepath.Clean(loc.Path)
	info, err := os.Stat(probePath)
	if err == nil {
		status.Exists = true
		status.IsDirectory = info.IsDir()
		status.CheckedPath = probePath
	} else {
		ancestor := probePath
		for {
			parent := filepath.Dir(ancestor)
			if parent == ancestor {
				break
			}
			ancestor = parent
			if parentInfo, parentErr := os.Stat(ancestor); parentErr == nil && parentInfo.IsDir() {
				status.CheckedPath = ancestor
				status.Warning = "Configured directory does not exist yet; filesystem information is from its nearest existing parent"
				break
			}
		}
	}
	if status.CheckedPath == "" {
		status.Warning = "No existing parent directory could be inspected"
		return status
	}
	status.Writable = syscall.Access(status.CheckedPath, 2) == nil
	var fs syscall.Statfs_t
	if syscall.Statfs(status.CheckedPath, &fs) == nil {
		status.TotalBytes = fs.Blocks * uint64(fs.Bsize)
		status.AvailableBytes = fs.Bavail * uint64(fs.Bsize)
	}
	status.MountPoint, status.Filesystem, status.MountSource = findMount(status.CheckedPath, mounts)
	if status.Exists && !status.IsDirectory {
		status.Warning = "Configured path exists but is not a directory"
	}
	if !status.Writable {
		if status.Warning != "" {
			status.Warning += "; "
		}
		status.Warning += "Romy cannot currently confirm write access to the inspected path"
	}
	return status
}

// PrepareModelStorage creates only the explicitly configured root and enabled,
// writable provider stores. It never moves, imports or deletes existing files.
func PrepareModelStorage(settings config.ModelStorageSettings, approved bool) ([]string, error) {
	if !approved {
		return nil, errors.New("explicit approval is required before creating model-storage directories")
	}
	if settings.Root.Path == "" {
		return nil, errors.New("model storage root is not configured")
	}
	paths := []string{settings.Root.Path}
	for _, store := range settings.Stores {
		if store.Enabled && !store.ReadOnly {
			paths = append(paths, store.Path)
		}
	}
	created := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" {
			return created, errors.New("model storage contains an empty path")
		}
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				return created, fmt.Errorf("model storage path %q exists but is not a directory", path)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return created, fmt.Errorf("inspect model storage path %q: %w", path, err)
		}
		if err := os.MkdirAll(path, 0o750); err != nil {
			return created, fmt.Errorf("create model storage path %q: %w", path, err)
		}
		created = append(created, path)
	}
	return created, nil
}

// PrepareUnifiedStorage creates all enabled unified Romy directories under the
// chosen top-level root (models, contexts, comfyui, runtimes, workspace, etc.)
// only after explicit approval. Existing files are never moved or deleted.
func PrepareUnifiedStorage(storageCfg config.StorageSettings, modelCfg config.ModelStorageSettings, approved bool) ([]string, error) {
	if !approved {
		return nil, errors.New("explicit approval is required before creating unified Romy storage directories")
	}
	candidates := []config.DirectorySetting{
		storageCfg.Root,
		storageCfg.Contexts,
		storageCfg.ComfyUI,
		storageCfg.Runtimes,
		storageCfg.FastWorkspace,
		storageCfg.RenderStaging,
		storageCfg.Projects,
		storageCfg.DocumentIntake,
	}
	if storageCfg.AssetArchive.Enabled && storageCfg.AssetArchive.Path != "" {
		candidates = append(candidates, storageCfg.AssetArchive)
	}

	seen := map[string]bool{}
	created := make([]string, 0, len(candidates)+4)
	for _, loc := range candidates {
		if !loc.Enabled || loc.Path == "" {
			continue
		}
		clean := filepath.Clean(loc.Path)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		info, err := os.Stat(clean)
		if err == nil {
			if !info.IsDir() {
				return created, fmt.Errorf("storage path %q exists but is not a directory", clean)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return created, fmt.Errorf("inspect storage path %q: %w", clean, err)
		}
		if err := os.MkdirAll(clean, 0o750); err != nil {
			return created, fmt.Errorf("create storage path %q: %w", clean, err)
		}
		created = append(created, clean)
	}

	modelCreated, err := PrepareModelStorage(modelCfg, approved)
	if err != nil {
		return created, err
	}
	for _, p := range modelCreated {
		clean := filepath.Clean(p)
		if !seen[clean] {
			seen[clean] = true
			created = append(created, clean)
		}
	}
	return created, nil
}

// CheckPathWritable verifies (read-only) that the current Romy Core process can
// stat and write to targetPath (or its nearest existing ancestor if targetPath
// does not exist yet). Returns an empty string when accessible, or a clear
// plain-English diagnostic explaining permission / systemd sandbox blockers.
func CheckPathWritable(targetPath string) string {
	clean := filepath.Clean(targetPath)
	if clean == "" || clean == "." {
		return "Storage path is empty."
	}
	probe := clean
	for {
		info, err := os.Stat(probe)
		if err == nil {
			if !info.IsDir() {
				return fmt.Sprintf("Path %q exists but is not a directory.", probe)
			}
			if syscall.Access(probe, 2) != nil {
				return fmt.Sprintf(
					"Romy Core cannot write to %q (permission denied). Ensure the romycore service user owns or has group write access, and if running under systemd (romy.service) check ReadWritePaths= and ProtectHome=.",
					probe,
				)
			}
			return ""
		}
		if errors.Is(err, os.ErrPermission) {
			return fmt.Sprintf(
				"Romy Core cannot access %q (%v). If running under systemd (romy.service), ProtectHome=true blocks paths under /home unless a drop-in sets ProtectHome=read-only and ReadWritePaths=%s.",
				probe, err, clean,
			)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Sprintf("Cannot inspect %q: %v", probe, err)
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return fmt.Sprintf("No existing parent directory found for %q.", clean)
		}
		probe = parent
	}
}
