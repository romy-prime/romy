package connectors

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// PassiveLocalObservation reports strictly informational local metadata
// observed without sending HTTP/API probes or inspecting external processes.
// Discovery creates an opportunity to offer an explicit Manage import; it
// never grants permission to connect to or operate non-owned resources.
type PassiveLocalObservation struct {
	CandidateID       string `json:"candidate_id"`
	Kind              string `json:"kind"`
	Port              int    `json:"port,omitempty"`
	Endpoint          string `json:"endpoint,omitempty"`
	BinaryPath        string `json:"binary_path,omitempty"`
	Ownership         string `json:"ownership"`
	AlreadyRegistered bool   `json:"already_registered"`
	RegisteredID      string `json:"registered_id,omitempty"`
	Declined          bool   `json:"declined,omitempty"`
	ImportAction      string `json:"import_action,omitempty"`
	Detail            string `json:"detail,omitempty"`
}

// DiscoverOptions controls strictly passive local observation.
type DiscoverOptions struct {
	// ObservedPorts overrides /proc/net/tcp scanning when set (useful in tests).
	ObservedPorts []int
	// ExcludePorts skips ports such as Romy Core's own listener.
	ExcludePorts []int
	// LookPath overrides exec.LookPath when set (useful in tests).
	LookPath func(string) (string, error)
}

var passivePortHints = map[int]string{
	11434: "well-known Ollama port (unprobed)",
	11435: "common local inference port (unprobed)",
	11436: "common local inference port (unprobed)",
	11437: "common local inference port (unprobed)",
	8080:  "common llama.cpp server port (unprobed)",
	8188:  "well-known ComfyUI port (unprobed)",
	8000:  "common local inference API port (unprobed)",
}

var passiveBinaries = []struct {
	name string
	kind string
}{
	{name: "ollama", kind: "ollama"},
	{name: "llama-server", kind: "llama.cpp"},
	{name: "llama-cli", kind: "llama.cpp"},
}

// ObserveLocalPassive performs strictly passive local metadata observation:
// active loopback TCP listener ports (via /proc/net/tcp) and installed binary
// paths on PATH. It makes zero HTTP/network requests and touches no external
// processes, stores, or workflows.
func ObserveLocalPassive(opts DiscoverOptions) []PassiveLocalObservation {
	excluded := make(map[int]struct{}, len(opts.ExcludePorts))
	for _, p := range opts.ExcludePorts {
		excluded[p] = struct{}{}
	}

	ports := opts.ObservedPorts
	if ports == nil {
		ports = localListeningPorts()
	}

	out := make([]PassiveLocalObservation, 0)
	seenPorts := make(map[int]struct{})
	for _, p := range ports {
		if p < 1024 || p > 65535 {
			continue
		}
		if _, skip := excluded[p]; skip {
			continue
		}
		if _, dup := seenPorts[p]; dup {
			continue
		}
		hint, known := passivePortHints[p]
		if !known {
			continue
		}
		seenPorts[p] = struct{}{}
		out = append(out, PassiveLocalObservation{
			CandidateID:  fmt.Sprintf("listener:127.0.0.1:%d", p),
			Kind:         "local-listener",
			Port:         p,
			Endpoint:     fmt.Sprintf("http://127.0.0.1:%d", p),
			Ownership:    "unowned",
			ImportAction: "informational_only",
			Detail:       hint + "; Romy never probes non-owned listeners",
		})
	}

	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	for _, bin := range passiveBinaries {
		if path, err := lookPath(bin.name); err == nil && strings.TrimSpace(path) != "" {
			cleanPath := strings.TrimSpace(path)
			out = append(out, PassiveLocalObservation{
				CandidateID:  fmt.Sprintf("binary:%s:%s", bin.name, cleanPath),
				Kind:         bin.kind,
				BinaryPath:   cleanPath,
				Ownership:    "system-binary",
				ImportAction: "register_managed_runtime",
				Detail:       fmt.Sprintf("Installed executable %q detected on PATH (informational only)", bin.name),
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].BinaryPath < out[j].BinaryPath
	})
	return out
}
