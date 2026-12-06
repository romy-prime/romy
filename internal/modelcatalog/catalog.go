// Package modelcatalog builds a provider-neutral view from provider-specific
// model inventories. It only merges artifacts when content identity is exact.
package modelcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"romy/internal/config"
	"romy/internal/providers"
)

type Installation struct {
	Provider  string `json:"provider"`
	BackendID string `json:"backend_id"`
	ModelID   string `json:"model_id"`
}

type Artifact struct {
	// Provider is populated only when this exact artifact is installed through
	// one provider. Providers is authoritative when the artifact is shared by
	// multiple provider adapters.
	Provider      string         `json:"provider,omitempty"`
	Providers     []string       `json:"providers"`
	Digest        string         `json:"digest,omitempty"`
	Format        string         `json:"format,omitempty"`
	SizeBytes     int64          `json:"size_bytes"`
	ParameterSize string         `json:"parameter_size,omitempty"`
	Quantization  string         `json:"quantization,omitempty"`
	Installations []Installation `json:"installations"`
}

type Entry struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Aliases    []string   `json:"aliases,omitempty"`
	Family     string     `json:"family,omitempty"`
	Artifacts  []Artifact `json:"artifacts"`
	Discovered time.Time  `json:"discovered_at"`
}

type BackendError struct {
	BackendID string `json:"backend_id"`
	Provider  string `json:"provider"`
	Error     string `json:"error"`
}

type Snapshot struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Entries     []Entry        `json:"entries"`
	Errors      []BackendError `json:"errors"`
}

type artifactAccumulator struct {
	entry         Entry
	artifact      Artifact
	nameSet       map[string]bool
	providerSet   map[string]bool
	installations map[string]bool
}

// Build merges exact artifacts (same digest and format) across provider
// installations. The provider remains attached to each installation; the
// catalogue never implies that different providers share physical files.
// If a provider does not expose a digest, its namespace and provider-native
// model ID are used so Romy never guesses cross-provider identity.
func Build(backends []config.Backend, inventories map[string][]providers.ModelArtifact, inventoryErrors map[string]error) Snapshot {
	generatedAt := time.Now().UTC()
	groups := map[string]*artifactAccumulator{}
	errorsOut := make([]BackendError, 0, len(inventoryErrors))
	for _, backend := range backends {
		if err := inventoryErrors[backend.ID]; err != nil {
			errorsOut = append(errorsOut, BackendError{BackendID: backend.ID, Provider: backend.Provider, Error: err.Error()})
			continue
		}
		for _, model := range inventories[backend.ID] {
			provider := strings.ToLower(strings.TrimSpace(backend.Provider))
			modelID := strings.TrimSpace(model.Model)
			if modelID == "" {
				modelID = strings.TrimSpace(model.Name)
			}
			if modelID == "" {
				continue
			}
			name := strings.TrimSpace(model.Name)
			if name == "" {
				name = modelID
			}
			format := strings.ToLower(strings.TrimSpace(model.Details.Format))
			digest := strings.ToLower(strings.TrimSpace(model.Digest))
			identity := ""
			if digest != "" {
				identity = "digest:" + digest + "|format:" + format
			} else {
				// Without a digest, even two endpoints for the same provider may
				// point at different files. Keep each backend installation separate.
				identity = "provider:" + provider + "|backend:" + backend.ID + "|model:" + strings.ToLower(modelID) + "|format:" + format
			}
			acc := groups[identity]
			if acc == nil {
				hash := sha256.Sum256([]byte(identity))
				id := "model-" + hex.EncodeToString(hash[:8])
				acc = &artifactAccumulator{
					entry: Entry{ID: id, Name: name, Family: strings.TrimSpace(model.Details.Family), Discovered: generatedAt, Artifacts: []Artifact{}},
					artifact: Artifact{Digest: digest, Format: format, SizeBytes: model.Size,
						ParameterSize: model.Details.ParameterSize, Quantization: model.Details.Quantization,
						Providers: []string{}, Installations: []Installation{}},
					nameSet: map[string]bool{}, providerSet: map[string]bool{}, installations: map[string]bool{},
				}
				groups[identity] = acc
			}
			if name != "" {
				acc.nameSet[name] = true
			}
			if provider != "" {
				acc.providerSet[provider] = true
			}
			installationKey := provider + "\x00" + backend.ID + "\x00" + modelID
			if !acc.installations[installationKey] {
				acc.installations[installationKey] = true
				acc.artifact.Installations = append(acc.artifact.Installations, Installation{Provider: provider, BackendID: backend.ID, ModelID: modelID})
			}
		}
	}

	entries := make([]Entry, 0, len(groups))
	for _, acc := range groups {
		for name := range acc.nameSet {
			acc.entry.Aliases = append(acc.entry.Aliases, name)
		}
		sort.Slice(acc.entry.Aliases, func(i, j int) bool {
			return strings.ToLower(acc.entry.Aliases[i]) < strings.ToLower(acc.entry.Aliases[j])
		})
		if len(acc.entry.Aliases) > 0 {
			acc.entry.Name = acc.entry.Aliases[0]
			if len(acc.entry.Aliases) == 1 {
				acc.entry.Aliases = nil
			} else {
				acc.entry.Aliases = acc.entry.Aliases[1:]
			}
		}
		for provider := range acc.providerSet {
			acc.artifact.Providers = append(acc.artifact.Providers, provider)
		}
		sort.Strings(acc.artifact.Providers)
		if len(acc.artifact.Providers) == 1 {
			acc.artifact.Provider = acc.artifact.Providers[0]
		}
		sort.Slice(acc.artifact.Installations, func(i, j int) bool {
			if acc.artifact.Installations[i].Provider != acc.artifact.Installations[j].Provider {
				return acc.artifact.Installations[i].Provider < acc.artifact.Installations[j].Provider
			}
			if acc.artifact.Installations[i].BackendID != acc.artifact.Installations[j].BackendID {
				return acc.artifact.Installations[i].BackendID < acc.artifact.Installations[j].BackendID
			}
			return acc.artifact.Installations[i].ModelID < acc.artifact.Installations[j].ModelID
		})
		acc.entry.Artifacts = []Artifact{acc.artifact}
		entries = append(entries, acc.entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if strings.EqualFold(entries[i].Name, entries[j].Name) {
			return entries[i].ID < entries[j].ID
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	sort.Slice(errorsOut, func(i, j int) bool { return errorsOut[i].BackendID < errorsOut[j].BackendID })
	return Snapshot{GeneratedAt: generatedAt, Entries: entries, Errors: errorsOut}
}

func (s Snapshot) Summary() string {
	return fmt.Sprintf("%d unique model artifacts; %d backend inventory errors", len(s.Entries), len(s.Errors))
}
