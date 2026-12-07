package connectors

import "testing"

func TestBuiltinRegistryDescribesOllamaAndLlamaCPP(t *testing.T) {
	registry := BuiltinRegistry()
	ollama, ok := registry.Get("OLLAMA")
	if !ok { t.Fatal("Ollama definition missing") }
	if len(ollama.Sources) == 0 { t.Fatal("Ollama profile must identify its fact sources") }
	llama, ok := registry.Get("llama.cpp")
	if !ok { t.Fatal("llama.cpp definition missing") }
	if len(llama.Sources) == 0 { t.Fatal("llama.cpp profile must identify its fact sources") }
	if len(registry.List()) != 2 { t.Fatalf("expected two built-in definitions, got %d", len(registry.List())) }
	if findOperation(ollama, "resource.models.install").Support != SupportNative { t.Fatal("Ollama install should be native") }
	if findOperation(llama, "resource.models.install").Support != SupportUnsupported { t.Fatal("llama.cpp install must not be represented as Ollama pull") }
	if findOperation(llama, "inference.chat").Bindings[0].Path != "/v1/chat/completions" { t.Fatal("llama.cpp chat mapping missing") }
	inventory := findOperation(llama, "resource.models.list")
	if inventory.Support != SupportNative { t.Fatal("llama.cpp served-model inventory should be native") }
	if len(inventory.Bindings) != 1 || inventory.Bindings[0].Method != "GET" || inventory.Bindings[0].Path != "/v1/models" {
		t.Fatalf("llama.cpp inventory should use only GET /v1/models: %#v", inventory.Bindings)
	}
}

func TestRegistryRejectsInvalidAndDuplicateDefinitions(t *testing.T) {
	base := Definition{ID:"example", DefinitionVersion:"1", Operations:[]Operation{{ID:"x", Support:SupportNative, Bindings:[]NativeBinding{{Protocol:"http", Method:"GET", Path:"/health"}}}}}
	if _, err := NewRegistry(base, base); err == nil { t.Fatal("expected duplicate definition error") }
	invalid := Definition{ID:"bad", DefinitionVersion:"1", Operations:[]Operation{{ID:"x", Support:SupportNative}}}
	if _, err := NewRegistry(invalid); err == nil { t.Fatal("expected missing endpoint binding error") }
	invalid = Definition{ID:"bad", DefinitionVersion:"1", Operations:[]Operation{{ID:"x", Support:SupportUnsupported, Bindings:[]NativeBinding{{Protocol:"http",Method:"GET",Path:"/"}}}}}
	if _, err := NewRegistry(invalid); err == nil { t.Fatal("expected unsupported operation binding error") }
}

func TestRegistryReturnsDefensiveCopies(t *testing.T) {
	registry := BuiltinRegistry()
	d, ok := registry.Get("ollama")
	if !ok { t.Fatal("Ollama definition missing") }
	d.Operations[0].Bindings[0].Path = "/mutated"
	d.Modalities[0] = "mutated"
	again, _ := registry.Get("ollama")
	if again.Operations[0].Bindings[0].Path == "/mutated" || again.Modalities[0] == "mutated" {
		t.Fatal("registry returned mutable internal definition data")
	}
}

func findOperation(d Definition, id string) Operation {
	for _, op := range d.Operations { if op.ID == id { return op } }
	return Operation{}
}
