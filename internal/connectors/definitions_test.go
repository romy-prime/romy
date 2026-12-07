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


func TestDefinitionCatalogsMultipleLocalIntegrationMethodsAndSeparateAcquisition(t *testing.T) {
	definition := Definition{
		ID: "creative-runtime", DefinitionVersion: "1",
		IntegrationMethods: []IntegrationMethod{
			IntegrationCLI, IntegrationNativeLibrary, IntegrationPythonRuntime, IntegrationLocalHTTP, IntegrationArtifactHandler,
		},
		AcquisitionSources: []AcquisitionSource{{
			ID: "model-repository", Kind: "model-repository", URL: "https://models.example.invalid",
			Actions: []string{"search", "metadata", "download", "verify-revision"},
		}},
		InstallOptions: []InstallOption{{
			Manager: "gentoo-portage", Package: "sci-ml/example-runtime",
		}, {
			Manager: "python", Package: "example-runtime", Optional: true,
			Feature: "python-integration", UseFlags: []string{"python"},
		}},
		Initialization: []InitializationStep{{
			ID: "prepare-runtime", Method: "create-isolated-runtime",
			Description: "Create and validate a local runtime environment",
		}},
	}
	registry, err := NewRegistry(definition)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := registry.Get(definition.ID)
	if !ok {
		t.Fatal("catalogue definition missing")
	}
	if len(got.IntegrationMethods) != 5 || len(got.AcquisitionSources) != 1 ||
		len(got.InstallOptions) != 2 || len(got.Initialization) != 1 {
		t.Fatalf("mixed integration definition was not retained: %#v", got)
	}
	got.AcquisitionSources[0].Actions[0] = "mutated"
	got.InstallOptions[1].UseFlags[0] = "mutated"
	again, _ := registry.Get(definition.ID)
	if again.AcquisitionSources[0].Actions[0] != "search" || again.InstallOptions[1].UseFlags[0] != "python" {
		t.Fatal("registry returned mutable acquisition/install metadata")
	}
}

func TestDefinitionRejectsInvalidIntegrationAndInitializationMetadata(t *testing.T) {
	base := Definition{ID: "invalid", DefinitionVersion: "1"}
	base.IntegrationMethods = []IntegrationMethod{"remote-inference"}
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("expected unsupported local integration method to fail")
	}
	base.IntegrationMethods = nil
	base.InstallOptions = []InstallOption{{Manager: "python", Package: "some-package", Optional: true}}
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("expected optional install without feature identifier to fail")
	}
	base.InstallOptions = nil
	base.Initialization = []InitializationStep{{ID: "prepare", Method: "runtime", Description: ""}}
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("expected incomplete initialization step to fail")
	}
}
