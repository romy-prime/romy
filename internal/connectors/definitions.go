// Package connectors contains versioned facts about connector types.
// Definitions describe native API behavior; they do not represent configured
// instances or claim that a remote service is currently reachable.
package connectors

import (
	"errors"
	"fmt"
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
	Protocol string \`json:"protocol"\`
	Method string \`json:"method"\`
	Path string \`json:"path"\`
	RequestTransform string \`json:"request_transform,omitempty"\`
	ResponseTransform string \`json:"response_transform,omitempty"\`
	Streaming bool \`json:"streaming,omitempty"\`
	Conditions []string \`json:"conditions,omitempty"\`
}
type Operation struct {
	ID string \`json:"id"\`
	Support Support \`json:"support"\`
	Modality string \`json:"modality"\`
	Description string \`json:"description,omitempty"\`
	Bindings []NativeBinding \`json:"native_bindings,omitempty"\`
	Limitations []string \`json:"limitations,omitempty"\`
}
type Lifecycle struct {
	Start bool \`json:"start"\`
	Stop bool \`json:"stop"\`
	Install bool \`json:"install"\`
	Update bool \`json:"update"\`
}
type Definition struct {
	ID string \`json:"id"\`
	Name string \`json:"name"\`
	Category Category \`json:"category"\`
	DefinitionVersion string \`json:"definition_version"\`
	Description string \`json:"description"\`
	Protocols []string \`json:"protocols"\`
	Modalities []string \`json:"modalities"\`
	Resources []string \`json:"resources"\`
	Operations []Operation \`json:"operations"\`
	Limitations []string \`json:"limitations"\`
	Lifecycle Lifecycle \`json:"lifecycle"\`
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
	out.Operations = append([]Operation(nil), in.Operations...)
	for i := range out.Operations {
		out.Operations[i].Bindings = append([]NativeBinding(nil), in.Operations[i].Bindings...)
		out.Operations[i].Limitations = append([]string(nil), in.Operations[i].Limitations...)
		for j := range out.Operations[i].Bindings { out.Operations[i].Bindings[j].Conditions = append([]string(nil), in.Operations[i].Bindings[j].Conditions...) }
	}
	return out
}

// BuiltinRegistry returns connector type facts, not active endpoint instances.
func BuiltinRegistry() *Registry {
	r, err := NewRegistry(ollamaDefinition(), llamaCPPDefinition())
	if err != nil { panic(err) }
	return r
}
func ollamaDefinition() Definition {
	return Definition{
		ID:"ollama", Name:"Ollama", Category:CategoryInference, DefinitionVersion:DefinitionVersion,
		Description:"Ollama native HTTP API for model inventory, lifecycle and inference.",
		Protocols:[]string{"http-json"}, Modalities:[]string{"text","image-input","embeddings"}, Resources:[]string{"models","running-models"},
		Operations:[]Operation{
			{ID:"connector.version",Support:SupportNative,Modality:"metadata",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/api/version"}}},
			{ID:"connector.health",Support:SupportConditional,Modality:"health",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/api/version",ResponseTransform:"version-response-as-connectivity",Conditions:[]string{"API responds; not a dedicated readiness endpoint"}}}},
			{ID:"resource.models.list",Support:SupportNative,Modality:"models",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/api/tags"}}},
			{ID:"resource.models.running",Support:SupportNative,Modality:"models",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/api/ps"}}},
			{ID:"inference.generate",Support:SupportNative,Modality:"text",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"POST",Path:"/api/generate",Streaming:true}}},
			{ID:"inference.chat",Support:SupportNative,Modality:"text",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"POST",Path:"/api/chat",Streaming:true}}},
			{ID:"inference.embed",Support:SupportNative,Modality:"embeddings",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"POST",Path:"/api/embed"}}},
			{ID:"resource.models.install",Support:SupportNative,Modality:"models",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"POST",Path:"/api/pull",Streaming:true}}},
			{ID:"resource.models.delete",Support:SupportNative,Modality:"models",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"DELETE",Path:"/api/delete"}}},
		},
		Limitations:[]string{"Image input and embeddings require compatible models.","Inventory and lifecycle use Ollama's native model store and naming rules."},
		Lifecycle:Lifecycle{Install:true},
	}
}
func llamaCPPDefinition() Definition {
	return Definition{
		ID:"llama.cpp", Name:"llama.cpp server", Category:CategoryInference, DefinitionVersion:DefinitionVersion,
		Description:"llama-server native and OpenAI-compatible HTTP APIs.",
		Protocols:[]string{"http-json","openai-compatible"}, Modalities:[]string{"text","image-input","audio-input","audio-output","embeddings"}, Resources:[]string{"served-model"},
		Operations:[]Operation{
			{ID:"connector.health",Support:SupportNative,Modality:"health",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/health"}}},
			{ID:"resource.models.list",Support:SupportConditional,Modality:"models",Bindings:[]NativeBinding{
				{Protocol:"openai-compatible",Method:"GET",Path:"/v1/models",ResponseTransform:"openai-model-list-to-romy-resources",Conditions:[]string{"Reports served/routed models, not a filesystem-wide model catalogue"}},
				{Protocol:"http-json",Method:"GET",Path:"/props",ResponseTransform:"single-served-model-properties"},
			}},
			{ID:"inference.generate",Support:SupportTranslated,Modality:"text",Bindings:[]NativeBinding{{Protocol:"openai-compatible",Method:"POST",Path:"/v1/completions",RequestTransform:"romy-generation-to-openai-completion",ResponseTransform:"openai-completion-to-romy-generation"}}},
			{ID:"inference.chat",Support:SupportTranslated,Modality:"text",Bindings:[]NativeBinding{{Protocol:"openai-compatible",Method:"POST",Path:"/v1/chat/completions",RequestTransform:"romy-chat-to-openai-chat-completion",ResponseTransform:"openai-chat-completion-to-romy-chat"}}},
			{ID:"inference.embed",Support:SupportConditional,Modality:"embeddings",Bindings:[]NativeBinding{{Protocol:"openai-compatible",Method:"POST",Path:"/v1/embeddings",Conditions:[]string{"Depends on server build and loaded model"}}}},
			{ID:"resource.models.install",Support:SupportUnsupported,Modality:"models",Limitations:[]string{"Model files are selected/configured at server launch; no Ollama-style pull operation."}},
			{ID:"resource.models.delete",Support:SupportUnsupported,Modality:"models",Limitations:[]string{"No model deletion operation is exposed by this server API."}},
			{ID:"resource.models.running",Support:SupportConditional,Modality:"models",Bindings:[]NativeBinding{{Protocol:"http-json",Method:"GET",Path:"/slots",Conditions:[]string{"Requires slot monitoring support"}}}},
		},
		Limitations:[]string{
			"Standard single-model server reports the served model, not every GGUF file on disk.",
			"Multimodal behavior depends on model architecture, server build and launch configuration.",
			"Native /completion is not OpenAI-compatible; /v1 routes use a separate compatibility contract.",
			"Process lifecycle and model-file installation/deletion are outside this HTTP API.",
		},
	}
}
