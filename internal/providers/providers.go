// Package providers defines the provider-neutral contract used by Romy Core.
// Provider-specific APIs and storage conventions remain inside adapters.
package providers

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"romy/internal/config"
)

type Info struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Status       string   `json:"status"` // available, planned, unavailable
	Modalities   []string `json:"modalities"`
	Operations   []string `json:"operations"`
	ModelFormats []string `json:"model_formats,omitempty"`
}

type ModelDetails struct {
	ParentModel   string   `json:"parent_model,omitempty"`
	Format        string   `json:"format,omitempty"`
	Family        string   `json:"family,omitempty"`
	Families      []string `json:"families,omitempty"`
	ParameterSize string   `json:"parameter_size,omitempty"`
	Quantization  string   `json:"quantization_level,omitempty"`
}

type ModelArtifact struct {
	Name       string       `json:"name"`
	Model      string       `json:"model,omitempty"`
	ModifiedAt string       `json:"modified_at,omitempty"`
	Size       int64        `json:"size"`
	Digest     string       `json:"digest,omitempty"`
	Details    ModelDetails `json:"details,omitempty"`
}

type RunningModel struct {
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	Size      int64  `json:"size"`
	SizeVRAM  int64  `json:"size_vram"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

type PullProgress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ModelIDNormalizer is an optional provider capability for canonicalizing
// provider-specific model identifiers before persistence and comparison.
// Providers that do not implement it retain exact, case-insensitive matching.
type ModelIDNormalizer interface {
	NormalizeModelID(modelID string) string
}

// Adapter is the minimum model lifecycle contract. New providers implement
// this interface without changing the model manager, CLI, API or GUI.
type Adapter interface {
	Info() Info
	ValidateModelID(modelID string) error
	Version(ctx context.Context, backend config.Backend) (string, error)
	ListModels(ctx context.Context, backend config.Backend) ([]ModelArtifact, error)
	RunningModels(ctx context.Context, backend config.Backend) ([]RunningModel, error)
	Pull(ctx context.Context, backend config.Backend, modelID string, progress func(PullProgress)) error
	Delete(ctx context.Context, backend config.Backend, modelID string) error
}

// TextGenerator is an optional provider capability used by local orchestration
// features such as the tiny-model task router. It is separate from Adapter so
// providers without text generation can still implement model lifecycle.
type TextGenerator interface {
	GenerateText(ctx context.Context, backend config.Backend, modelID, prompt string) (string, error)
}

type Registry struct {
	adapters map[string]Adapter
}

func NewRegistry(adapters ...Adapter) (*Registry, error) {
	r := &Registry{adapters: make(map[string]Adapter)}
	for _, adapter := range adapters {
		if adapter == nil {
			return nil, errors.New("provider adapter cannot be nil")
		}
		info := adapter.Info()
		id := strings.ToLower(strings.TrimSpace(info.ID))
		if id == "" {
			return nil, errors.New("provider adapter has an empty id")
		}
		if _, exists := r.adapters[id]; exists {
			return nil, fmt.Errorf("provider adapter %q is registered more than once", id)
		}
		r.adapters[id] = adapter
	}
	return r, nil
}

func (r *Registry) Get(id string) (Adapter, bool) {
	if r == nil {
		return nil, false
	}
	a, ok := r.adapters[strings.ToLower(strings.TrimSpace(id))]
	return a, ok
}

func (r *Registry) List() []Info {
	if r == nil {
		return []Info{}
	}
	out := make([]Info, 0, len(r.adapters))
	for _, adapter := range r.adapters {
		info := adapter.Info()
		info.ID = strings.ToLower(strings.TrimSpace(info.ID))
		info.Modalities = append([]string(nil), info.Modalities...)
		info.Operations = append([]string(nil), info.Operations...)
		info.ModelFormats = append([]string(nil), info.ModelFormats...)
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
