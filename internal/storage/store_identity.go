package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PhysicalStoreIdentity identifies an existing provider directory by its
// filesystem object when the OS exposes that information. CanonicalPath is
// retained for display and for paths that do not exist yet.
type PhysicalStoreIdentity struct {
	Provider      string `json:"provider"`
	CanonicalPath string `json:"canonical_path"`
	Key           string `json:"key"`
	Source        string `json:"source"` // filesystem-object or canonical-path
	Device        uint64 `json:"device,omitempty"`
	Inode         uint64 `json:"inode,omitempty"`
}

// CanonicalPath makes a path absolute, cleans it and resolves existing
// symlinks. It does not create the path or otherwise modify the filesystem.
func CanonicalPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("store path is empty")
	}
	abs, err := filepath.Abs(filepath.Clean(raw))
	if err != nil {
		return "", fmt.Errorf("resolve store path %q: %w", raw, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve store path symlinks for %q: %w", raw, err)
	}
	return filepath.Clean(abs), nil
}

// IdentifyPhysicalStore uses device+inode identity for an existing directory.
// This recognizes symlink aliases and bind-mounted references to the same
// directory. If the path does not exist yet, it falls back to canonical path
// identity and reports that weaker evidence explicitly.
func IdentifyPhysicalStore(provider, rawPath string) (PhysicalStoreIdentity, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return PhysicalStoreIdentity{}, fmt.Errorf("store provider is empty")
	}
	canonical, err := CanonicalPath(rawPath)
	if err != nil {
		return PhysicalStoreIdentity{}, err
	}
	identity := PhysicalStoreIdentity{Provider: provider, CanonicalPath: canonical, Source: "canonical-path"}
	if info, statErr := os.Stat(canonical); statErr == nil {
		if !info.IsDir() {
			return PhysicalStoreIdentity{}, fmt.Errorf("store path %q exists but is not a directory", canonical)
		}
		device, inode, ok := filesystemObjectIdentity(info)
		if ok {
			identity.Device, identity.Inode = device, inode
			identity.Source = "filesystem-object"
			identity.Key = fmt.Sprintf("%s:dev=%x:ino=%x", provider, device, inode)
			return identity, nil
		}
	} else if !os.IsNotExist(statErr) {
		return PhysicalStoreIdentity{}, fmt.Errorf("inspect store path %q: %w", canonical, statErr)
	}
	identity.Key = provider + ":path=" + canonical
	return identity, nil
}

// FileIdentity returns the OS device and inode identity for an existing
// filesystem entry when supported on the current platform.
func FileIdentity(info os.FileInfo) (device, inode uint64, ok bool) {
	if info == nil {
		return 0, 0, false
	}
	return filesystemObjectIdentity(info)
}
