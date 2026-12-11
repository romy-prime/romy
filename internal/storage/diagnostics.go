package storage

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"romy/internal/config"
)

type DirectoryStatus struct {
	Label          string `json:"label"`
	Path           string `json:"path"`
	Enabled        bool   `json:"enabled"`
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

type Diagnostics struct {
	Checked []DirectoryStatus `json:"checked"`
}

// Inspect reports where a configured path currently resolves without creating,
// changing or deleting any files. Missing paths are checked against their
// nearest existing ancestor so the UI can show the filesystem that would hold them.
func Inspect(settings config.StorageSettings) Diagnostics {
	locations := make([]config.DirectorySetting, 0, 10)
	if strings.TrimSpace(settings.Root.Path) != "" {
		locations = append(locations, settings.Root)
	}
	locations = append(locations, settings.FastWorkspace)
	if strings.TrimSpace(settings.Contexts.Path) != "" {
		locations = append(locations, settings.Contexts)
	}
	if strings.TrimSpace(settings.ComfyUI.Path) != "" {
		locations = append(locations, settings.ComfyUI)
	}
	if strings.TrimSpace(settings.Runtimes.Path) != "" {
		locations = append(locations, settings.Runtimes)
	}
	locations = append(locations,
		settings.KnowledgeBase,
		settings.RenderStaging,
		settings.Projects,
		settings.DocumentIntake,
		settings.AssetArchive,
	)
	out := Diagnostics{Checked: make([]DirectoryStatus, 0, len(locations))}
	mounts := readMounts("/proc/self/mountinfo")
	for _, loc := range locations {
		status := DirectoryStatus{Label: loc.Label, Path: loc.Path, Enabled: loc.Enabled}
		if !loc.Enabled {
			status.Warning = "This storage location is optional and currently disabled"
			out.Checked = append(out.Checked, status)
			continue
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
			out.Checked = append(out.Checked, status)
			continue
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
		out.Checked = append(out.Checked, status)
	}
	return out
}

type mountEntry struct {
	point  string
	fs     string
	source string
}

func readMounts(path string) []mountEntry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	entries := make([]mountEntry, 0)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		separator := -1
		for i, field := range fields {
			if field == "-" {
				separator = i
				break
			}
		}
		if separator < 0 || len(fields) < 6 || len(fields) <= separator+2 {
			continue
		}
		entries = append(entries, mountEntry{
			point:  unescapeMountField(fields[4]),
			fs:     fields[separator+1],
			source: unescapeMountField(fields[separator+2]),
		})
	}
	return entries
}

func unescapeMountField(value string) string {
	r := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	return r.Replace(value)
}

func findMount(path string, mounts []mountEntry) (point, fs, source string) {
	bestLen := -1
	for _, mount := range mounts {
		if path == mount.point || strings.HasPrefix(path, strings.TrimRight(mount.point, string(os.PathSeparator))+string(os.PathSeparator)) {
			if len(mount.point) > bestLen {
				bestLen = len(mount.point)
				point, fs, source = mount.point, mount.fs, mount.source
			}
		}
	}
	return
}
