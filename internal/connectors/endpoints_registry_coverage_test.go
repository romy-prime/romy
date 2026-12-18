package connectors

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuiltinEndpointRegistryCoversDeclaredBindings(t *testing.T) {
	definitions := BuiltinRegistry().List()
	if len(definitions) == 0 {
		t.Fatal("built-in connector registry is empty")
	}

	endpoints := BuiltinEndpointRegistry()
	for _, definition := range definitions {
		definition := definition
		t.Run(definition.ID, func(t *testing.T) {
			for _, declared := range definition.Operations {
				declared := declared
				t.Run(declared.ID, func(t *testing.T) {
					if declared.Support == SupportUnsupported {
						if len(declared.Bindings) != 0 {
							t.Fatalf("unsupported operation has %d native bindings", len(declared.Bindings))
						}
						return
					}
					if len(declared.Bindings) != 1 {
						t.Fatalf("declared operation has %d native bindings, want exactly one", len(declared.Bindings))
					}

					binding := declared.Bindings[0]
					if _, err := ResolveBindingURL("http://127.0.0.1:11434", binding); err != nil {
						t.Fatalf("invalid endpoint binding: %v", err)
					}
					if name := binding.RequestTransform; name != "" {
						if _, ok := endpoints.requestTransforms[name]; !ok {
							t.Errorf("request transform %q is not registered", name)
						}
					}
					if name := binding.ResponseTransform; name != "" {
						if _, ok := endpoints.responseTransforms[name]; !ok {
							t.Errorf("response transform %q is not registered", name)
						}
					}

					resolved, err := endpoints.Resolve(definition.ID, declared.ID)
					switch declared.Support {
					case SupportNative, SupportTranslated:
						if err != nil {
							t.Fatalf("supported operation did not resolve: %v", err)
						}
						if len(resolved.Bindings) != 1 || !reflect.DeepEqual(resolved.Bindings[0], binding) {
							t.Fatalf("resolved binding differs from definition: got %#v, want %#v", resolved.Bindings, binding)
						}
					case SupportConditional:
						if err == nil {
							t.Fatal("conditional operation resolved without instance-specific verification")
						}
						if !strings.Contains(err.Error(), "requires instance-specific capability verification") {
							t.Fatalf("conditional operation failed for the wrong reason: %v", err)
						}
					default:
						t.Fatalf("unexpected support declaration %q", declared.Support)
					}
				})
			}
		})
	}
}
