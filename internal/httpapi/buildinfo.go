package httpapi

import (
	"runtime/debug"
	"strconv"
	"strings"
)

// BuildIdentity identifies the exact Core binary answering health checks.
// VCS data comes from Go's embedded build information when available.
type BuildIdentity struct {
	Version  string `json:"version"`
	Commit   string `json:"commit,omitempty"`
	BuiltAt  string `json:"built_at,omitempty"`
	Modified bool   `json:"modified"`
}

func currentBuildIdentity() BuildIdentity {
	identity := BuildIdentity{Version: "unknown"}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return identity
	}
	if version := strings.TrimSpace(info.Main.Version); version != "" {
		identity.Version = version
	}
	settings := make(map[string]string, len(info.Settings))
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	identity.Commit = strings.TrimSpace(settings["vcs.revision"])
	if modified, err := strconv.ParseBool(settings["vcs.modified"]); err == nil {
		identity.Modified = modified
	}
	identity.BuiltAt = strings.TrimSpace(settings["vcs.time"])
	return identity
}
