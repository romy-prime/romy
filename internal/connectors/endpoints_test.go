package connectors

import (
	"testing"
)

func testBuiltinEndpointRegistry(t *testing.T) *EndpointRegistry {
	t.Helper()
	registry, err := NewEndpointRegistry(BuiltinRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestEndpointRegistryResolvesBuiltinBindings(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)

	tests := []struct {
		connector string
		operation string
		protocol  string
		method    string
		path      string
		request   string
		response  string
	}{
		{
			connector: "ollama",
			operation: "inference.generate",
			protocol:  "http-json",
			method:    "POST",
			path:      "/api/generate",
			request:   "romy-generation-to-ollama-generate",
			response:  "ollama-generate-to-romy-generation",
		},
		{
			connector: "llama.cpp",
			operation: "inference.generate",
			protocol:  "openai-compatible",
			method:    "POST",
			path:      "/v1/completions",
			request:   "romy-generation-to-openai-completion",
			response:  "openai-completion-to-romy-generation",
		},
	}

	for _, test := range tests {
		t.Run(test.connector, func(t *testing.T) {
			operation, err := registry.Resolve(test.connector, test.operation)
			if err != nil {
				t.Fatal(err)
			}
			if len(operation.Bindings) != 1 {
				t.Fatalf("got %d bindings, want 1", len(operation.Bindings))
			}

			binding := operation.Bindings[0]
			if binding.Protocol != test.protocol ||
				binding.Method != test.method ||
				binding.Path != test.path ||
				binding.RequestTransform != test.request ||
				binding.ResponseTransform != test.response {
				t.Fatalf("unexpected resolved binding: %#v", binding)
			}
		})
	}
}

func TestEndpointRegistryRejectsUnavailableOperations(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)

	tests := []struct {
		connector string
		operation string
	}{
		{"ollama", "connector.health"},
		{"llama.cpp", "resource.models.install"},
		{"ollama", "operation.does-not-exist"},
		{"unknown-connector", "inference.generate"},
	}

	for _, test := range tests {
		if _, err := registry.Resolve(test.connector, test.operation); err == nil {
			t.Errorf(
				"Resolve(%q, %q) unexpectedly succeeded",
				test.connector, test.operation,
			)
		}
	}
}

func TestEndpointRegistryRejectsAmbiguousBindings(t *testing.T) {
	definition, ok := BuiltinRegistry().Get("ollama")
	if !ok {
		t.Fatal("built-in Ollama definition not found")
	}

	for i := range definition.Operations {
		if definition.Operations[i].ID == "inference.generate" {
			definition.Operations[i].Bindings = append(
				definition.Operations[i].Bindings,
				definition.Operations[i].Bindings[0],
			)
			break
		}
	}

	definitions, err := NewRegistry(definition)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewEndpointRegistry(definitions)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := registry.Resolve("ollama", "inference.generate"); err == nil {
		t.Fatal("expected ambiguous endpoint bindings to be rejected")
	}
}

func TestEndpointRegistryReturnsIndependentBindingCopies(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)

	first, err := registry.Resolve("ollama", "inference.generate")
	if err != nil {
		t.Fatal(err)
	}
	first.Bindings[0].Path = "/changed"

	second, err := registry.Resolve("ollama", "inference.generate")
	if err != nil {
		t.Fatal(err)
	}
	if second.Bindings[0].Path != "/api/generate" {
		t.Fatalf("registry was changed through returned binding: %q", second.Bindings[0].Path)
	}
}

func TestBuiltinEndpointRegistryIsShared(t *testing.T) {
	first := BuiltinEndpointRegistry()
	second := BuiltinEndpointRegistry()
	if first == nil || first != second {
		t.Fatal("built-in endpoint resolver is not a shared instance")
	}
}
