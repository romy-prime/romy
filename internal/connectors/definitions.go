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

const (
	CategoryInference Category = "inference"
	CategoryMedia     Category = "media"
)

type Support string

const (
	SupportNative      Support = "native"
	SupportTranslated  Support = "translated"
	SupportConditional Support = "conditional"
	SupportUnsupported Support = "unsupported"
)

// IntegrationMethod describes how Romy installs, initializes or invokes a
// local resource. Repository acquisition is modelled separately below.
type IntegrationMethod string

const (
	IntegrationLocalHTTP       IntegrationMethod = "local-http-service"
	IntegrationCLI             IntegrationMethod = "cli"
	IntegrationNativeLibrary   IntegrationMethod = "native-library"
	IntegrationPythonRuntime   IntegrationMethod = "python-runtime"
	IntegrationArtifactHandler IntegrationMethod = "artifact-handler"
)

type AcquisitionSource struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	URL         string   `json:"url"`
	Actions     []string `json:"actions,omitempty"`
	Description string   `json:"description,omitempty"`
}

type InstallOption struct {
	Manager  string   `json:"manager"`
	Package  string   `json:"package"`
	Version  string   `json:"version,omitempty"`
	Optional bool     `json:"optional,omitempty"`
	Feature  string   `json:"feature,omitempty"`
	UseFlags []string `json:"use_flags,omitempty"`
	Notes    string   `json:"notes,omitempty"`
}

type InitializationStep struct {
	ID          string `json:"id"`
	Method      string `json:"method"`
	Description string `json:"description"`
	Optional    bool   `json:"optional,omitempty"`
}

type NativeBinding struct {
	Protocol          string   `json:"protocol"`
	Method            string   `json:"method"`
	Path              string   `json:"path"`
	RequestTransform  string   `json:"request_transform,omitempty"`
	ResponseTransform string   `json:"response_transform,omitempty"`
	Streaming         bool     `json:"streaming,omitempty"`
	Conditions        []string `json:"conditions,omitempty"`
}
type SchemaReference struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type Operation struct {
	ID             string           `json:"id"`
	Support        Support          `json:"support"`
	Modality       string           `json:"modality"`
	Description    string           `json:"description,omitempty"`
	RequestSchema  *SchemaReference `json:"request_schema,omitempty"`
	ResponseSchema *SchemaReference `json:"response_schema,omitempty"`
	Bindings       []NativeBinding  `json:"native_bindings,omitempty"`
	Limitations    []string         `json:"limitations,omitempty"`
}
type Lifecycle struct {
	Start   bool `json:"start"`
	Stop    bool `json:"stop"`
	Install bool `json:"install"`
	Update  bool `json:"update"`
}
type Definition struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Category          Category `json:"category"`
	DefinitionVersion string   `json:"definition_version"`
	Description       string   `json:"description"`
	// IntegrationMethods enumerate local execution mechanisms. A profile may
	// provide several methods when the same software exposes an API, CLI and
	// library interface.
	IntegrationMethods []IntegrationMethod `json:"integration_methods,omitempty"`
	// AcquisitionSources describe remote repositories used only to search,
	// inspect metadata and acquire local software/model artifacts.
	AcquisitionSources []AcquisitionSource  `json:"acquisition_sources,omitempty"`
	InstallOptions     []InstallOption      `json:"install_options,omitempty"`
	Initialization     []InitializationStep `json:"initialization,omitempty"`
	Protocols          []string             `json:"protocols,omitempty"`
	Modalities         []string             `json:"modalities,omitempty"`
	Resources          []string             `json:"resources,omitempty"`
	Operations         []Operation          `json:"operations,omitempty"`
	Limitations        []string             `json:"limitations,omitempty"`
	// Sources are technical documentation references, not runtime endpoints.
	Sources   []string  `json:"sources,omitempty"`
	Lifecycle Lifecycle `json:"lifecycle"`
}
type Registry struct{ definitions map[string]Definition }

func NewRegistry(definitions ...Definition) (*Registry, error) {
	r := &Registry{definitions: make(map[string]Definition, len(definitions))}
	for _, d := range definitions {
		d.ID = strings.ToLower(strings.TrimSpace(d.ID))
		if d.ID == "" {
			return nil, errors.New("connector definition id is required")
		}
		if d.DefinitionVersion == "" {
			return nil, fmt.Errorf("connector %q has no definition version", d.ID)
		}
		if _, ok := r.definitions[d.ID]; ok {
			return nil, fmt.Errorf("connector definition %q is registered more than once", d.ID)
		}
		if err := validateDefinition(d); err != nil {
			return nil, fmt.Errorf("connector %q: %w", d.ID, err)
		}
		r.definitions[d.ID] = cloneDefinition(d)
	}
	return r, nil
}
func validateDefinition(d Definition) error {
	seenMethods := map[IntegrationMethod]bool{}
	for _, method := range d.IntegrationMethods {
		switch method {
		case IntegrationLocalHTTP, IntegrationCLI, IntegrationNativeLibrary, IntegrationPythonRuntime, IntegrationArtifactHandler:
		default:
			return fmt.Errorf("invalid local integration method %q", method)
		}
		if seenMethods[method] {
			return fmt.Errorf("duplicate local integration method %q", method)
		}
		seenMethods[method] = true
	}
	seenSources := map[string]bool{}
	for _, source := range d.AcquisitionSources {
		if strings.TrimSpace(source.ID) == "" || strings.TrimSpace(source.Kind) == "" || strings.TrimSpace(source.URL) == "" {
			return errors.New("acquisition source requires id, kind and URL")
		}
		if seenSources[source.ID] {
			return fmt.Errorf("duplicate acquisition source %q", source.ID)
		}
		seenSources[source.ID] = true
	}
	for _, option := range d.InstallOptions {
		if strings.TrimSpace(option.Manager) == "" || strings.TrimSpace(option.Package) == "" {
			return errors.New("install option requires manager and package")
		}
		if option.Optional && strings.TrimSpace(option.Feature) == "" {
			return errors.New("optional install option requires a feature identifier")
		}
	}
	seenInitialization := map[string]bool{}
	for _, step := range d.Initialization {
		if strings.TrimSpace(step.ID) == "" || strings.TrimSpace(step.Method) == "" || strings.TrimSpace(step.Description) == "" {
			return errors.New("initialization step requires id, method and description")
		}
		if seenInitialization[step.ID] {
			return fmt.Errorf("duplicate initialization step %q", step.ID)
		}
		seenInitialization[step.ID] = true
	}
	seen := map[string]bool{}
	for _, op := range d.Operations {
		if strings.TrimSpace(op.ID) == "" {
			return errors.New("operation id is required")
		}
		if seen[op.ID] {
			return fmt.Errorf("duplicate operation %q", op.ID)
		}
		seen[op.ID] = true
		switch op.Support {
		case SupportNative, SupportTranslated, SupportConditional, SupportUnsupported:
		default:
			return fmt.Errorf("operation %q has invalid support %q", op.ID, op.Support)
		}
		if op.Support == SupportUnsupported && len(op.Bindings) > 0 {
			return fmt.Errorf("unsupported operation %q cannot have native bindings", op.ID)
		}
		if op.Support != SupportUnsupported && len(op.Bindings) == 0 {
			return fmt.Errorf("supported operation %q must have a native binding", op.ID)
		}
		if (op.RequestSchema == nil) != (op.ResponseSchema == nil) {
			return fmt.Errorf("operation %q must declare request and response schemas together", op.ID)
		}
		if op.Support == SupportUnsupported && op.RequestSchema != nil {
			return fmt.Errorf("unsupported operation %q cannot declare an executable Romy contract", op.ID)
		}
		if op.RequestSchema != nil {
			if err := validateOperationSchemaContract(op.ID, *op.RequestSchema, *op.ResponseSchema); err != nil {
				return fmt.Errorf("operation %q schema contract: %w", op.ID, err)
			}
			if err := validateRequestSchemaReference(*op.RequestSchema); err != nil {
				return fmt.Errorf("operation %q request schema: %w", op.ID, err)
			}
			if err := validateResponseSchemaReference(*op.ResponseSchema); err != nil {
				return fmt.Errorf("operation %q response schema: %w", op.ID, err)
			}
		}
		for _, b := range op.Bindings {
			if b.Protocol == "" || b.Method == "" || b.Path == "" {
				return fmt.Errorf("operation %q has incomplete native binding", op.ID)
			}
		}
	}
	return nil
}
func (r *Registry) Get(id string) (Definition, bool) {
	if r == nil {
		return Definition{}, false
	}
	d, ok := r.definitions[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return Definition{}, false
	}
	return cloneDefinition(d), true
}
func (r *Registry) List() []Definition {
	if r == nil {
		return []Definition{}
	}
	out := make([]Definition, 0, len(r.definitions))
	for _, d := range r.definitions {
		out = append(out, cloneDefinition(d))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func cloneDefinition(in Definition) Definition {
	out := in
	out.IntegrationMethods = append([]IntegrationMethod(nil), in.IntegrationMethods...)
	out.AcquisitionSources = append([]AcquisitionSource(nil), in.AcquisitionSources...)
	for i := range out.AcquisitionSources {
		out.AcquisitionSources[i].Actions = append([]string(nil), in.AcquisitionSources[i].Actions...)
	}
	out.InstallOptions = append([]InstallOption(nil), in.InstallOptions...)
	for i := range out.InstallOptions {
		out.InstallOptions[i].UseFlags = append([]string(nil), in.InstallOptions[i].UseFlags...)
	}
	out.Initialization = append([]InitializationStep(nil), in.Initialization...)
	out.Protocols = append([]string(nil), in.Protocols...)
	out.Modalities = append([]string(nil), in.Modalities...)
	out.Resources = append([]string(nil), in.Resources...)
	out.Limitations = append([]string(nil), in.Limitations...)
	out.Sources = append([]string(nil), in.Sources...)
	out.Operations = append([]Operation(nil), in.Operations...)
	for i := range out.Operations {
		out.Operations[i].Bindings = append([]NativeBinding(nil), in.Operations[i].Bindings...)
		out.Operations[i].Limitations = append([]string(nil), in.Operations[i].Limitations...)
		if in.Operations[i].RequestSchema != nil {
			ref := *in.Operations[i].RequestSchema
			out.Operations[i].RequestSchema = &ref
		}
		if in.Operations[i].ResponseSchema != nil {
			ref := *in.Operations[i].ResponseSchema
			out.Operations[i].ResponseSchema = &ref
		}
		for j := range out.Operations[i].Bindings {
			out.Operations[i].Bindings[j].Conditions = append([]string(nil), in.Operations[i].Bindings[j].Conditions...)
		}
	}
	return out
}

//go:embed profiles/*.json
var profileFiles embed.FS

// BuiltinRegistry loads the local declarative connector fact files. They are
// embedded for reproducible installs but remain separate from adapter code.
func BuiltinRegistry() *Registry {
	entries, err := fs.ReadDir(profileFiles, "profiles")
	if err != nil {
		panic(err)
	}
	definitions := make([]Definition, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := profileFiles.ReadFile("profiles/" + entry.Name())
		if err != nil {
			panic(err)
		}
		var definition Definition
		if err := json.Unmarshal(data, &definition); err != nil {
			panic(fmt.Errorf("decode connector profile %s: %w", entry.Name(), err))
		}
		definitions = append(definitions, definition)
	}
	registry, err := NewRegistry(definitions...)
	if err != nil {
		panic(err)
	}
	return registry
}
