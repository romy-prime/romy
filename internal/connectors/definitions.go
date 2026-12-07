// Package connectors contains versioned facts about connector types.
// Definitions describe native API behavior; they do not represent configured
// instances or claim that a remote service is currently reachable.
package connectors

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

const DefinitionVersion = "1"

type Category string
const CategoryInference Category = "inference"

type Support string
const (
	SupportNative Support = "native"
	SupportTranslated Support = "translated"
	SupportConditional Support = "conditional"
	SupportUnsupported Support = "unsupported"
)

type NativeBinding struct {
	Protocol string `json:"protocol"`
	Method string `json:"method"`
	Path string `json:"path"`
	RequestTransform string `json:"request_transform,omitempty"`
	ResponseTransform string `json:"response_transform,omitempty"`
	Streaming bool `json:"streaming,omitempty"`
	Conditions []string `json:"conditions,omitempty"`
}
type Operation struct {
	ID string `json:"id"`
	Support Support `json:"support"`
	Modality string `json:"modality"`
	Description string `json:"description,omitempty"`
	Bindings []NativeBinding `json:"native_bindings,omitempty"`
	Limitations []string `json:"limitations,omitempty"`
}
type Lifecycle struct {
	Start bool `json:"start"`
	Stop bool `json:"stop"`
	Install bool `json:"install"`
	Update bool `json:"update"`
}
type Definition struct {
	ID string `json:"id"`
	Name string `json:"name"`
	Category Category `json:"category"`
	DefinitionVersion string `json:"definition_version"`
	Description string `json:"description"`
	Protocols []string `json:"protocols"`
	Modalities []string `json:"modalities"`
	Resources []string `json:"resources"`
	Operations []Operation `json:"operations"`
	Limitations []string `json:"limitations"`
	Sources []string `json:"sources"`
	Lifecycle Lifecycle `json:"lifecycle"`
}
type Registry struct { definitions map[string]Definition }

func NewRegistry(definitions ...Definition) (*Registry, error) {
	r := &Registry{definitions: make(map[string]Definition, len(definitions))}
	for _, d := range definitions {
		d.ID = strings.ToLower(strings.TrimSpace(d.ID))
		if d.ID == "" { return nil, errors.New("connector definition id is required") }
		if d.DefinitionVersion == "" { return nil, fmt.Errorf("connector %q has no definition version", d.ID) }
		if _, ok := r.definitions[d.ID]; ok { return nil, fmt.Errorf("connector definition %q is registered more than once", d.ID) }
		if err := validateDefinition(d); err != nil { return nil, fmt.Errorf("connector %q: %w", d.ID, err) }
		r.definitions[d.ID] = cloneDefinition(d)
	}
	return r, nil
}
func validateDefinition(d Definition) error {
	seen := map[string]bool{}
	for _, op := range d.Operations {
		if strings.TrimSpace(op.ID) == "" { return errors.New("operation id is required") }
		if seen[op.ID] { return fmt.Errorf("duplicate operation %q", op.ID) }
		seen[op.ID] = true
		switch op.Support { case SupportNative, SupportTranslated, SupportConditional, SupportUnsupported: default: return fmt.Errorf("operation %q has invalid support %q", op.ID, op.Support) }
		if op.Support == SupportUnsupported && len(op.Bindings) > 0 { return fmt.Errorf("unsupported operation %q cannot have native bindings", op.ID) }
		if op.Support != SupportUnsupported && len(op.Bindings) == 0 { return fmt.Errorf("supported operation %q must have a native binding", op.ID) }
		for _, b := range op.Bindings { if b.Protocol == "" || b.Method == "" || b.Path == "" { return fmt.Errorf("operation %q has incomplete native binding", op.ID) } }
	}
	return nil
}
func (r *Registry) Get(id string) (Definition, bool) {
	if r == nil { return Definition{}, false }
	d, ok := r.definitions[strings.ToLower(strings.TrimSpace(id))]
	if !ok { return Definition{}, false }
	return cloneDefinition(d), true
}
func (r *Registry) List() []Definition {
	if r == nil { return []Definition{} }
	out := make([]Definition, 0, len(r.definitions))
	for _, d := range r.definitions { out = append(out, cloneDefinition(d)) }
	sort.Slice(out, func(i,j int) bool { return out[i].ID < out[j].ID })
	return out
}
func cloneDefinition(in Definition) Definition {
	out := in
	out.Protocols = append([]string(nil), in.Protocols...)
	out.Modalities = append([]string(nil), in.Modalities...)
	out.Resources = append([]string(nil), in.Resources...)
	out.Limitations = append([]string(nil), in.Limitations...)
	out.Sources = append([]string(nil), in.Sources...)
	out.Operations = append([]Operation(nil), in.Operations...)
	for i := range out.Operations {
		out.Operations[i].Bindings = append([]NativeBinding(nil), in.Operations[i].Bindings...)
		out.Operations[i].Limitations = append([]string(nil), in.Operations[i].Limitations...)
		for j := range out.Operations[i].Bindings { out.Operations[i].Bindings[j].Conditions = append([]string(nil), in.Operations[i].Bindings[j].Conditions...) }
	}
	return out
}

//go:embed profiles/*.json
var profileFiles embed.FS

// BuiltinRegistry loads the local declarative connector fact files. They are
// embedded for reproducible installs but remain separate from adapter code.
func BuiltinRegistry() *Registry {
	entries, err := fs.ReadDir(profileFiles, "profiles")
	if err != nil { panic(err) }
	definitions := make([]Definition, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() { continue }
		data, err := profileFiles.ReadFile("profiles/" + entry.Name())
		if err != nil { panic(err) }
		var definition Definition
		if err := json.Unmarshal(data, &definition); err != nil {
			panic(fmt.Errorf("decode connector profile %s: %w", entry.Name(), err))
		}
		definitions = append(definitions, definition)
	}
	registry, err := NewRegistry(definitions...)
	if err != nil { panic(err) }
	return registry
}
