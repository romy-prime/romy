package connectors

import "testing"

func TestBuiltinRegistryDescribesOllamaAndLlamaCPP(t *testing.T) {
	registry := BuiltinRegistry()
	ollama, ok := registry.Get("OLLAMA")
	if !ok {
		t.Fatal("Ollama definition missing")
	}
	if len(ollama.Sources) == 0 {
		t.Fatal("Ollama profile must identify its fact sources")
	}
	llama, ok := registry.Get("llama.cpp")
	if !ok {
		t.Fatal("llama.cpp definition missing")
	}
	if len(llama.Sources) == 0 {
		t.Fatal("llama.cpp profile must identify its fact sources")
	}
	if len(registry.List()) != 5 {
		t.Fatalf("expected five built-in definitions (comfyui, llama.cpp, ollama, sglang, vllm), got %d", len(registry.List()))
	}
	for _, id := range []string{"vllm", "sglang"} {
		def, ok := registry.Get(id)
		if !ok {
			t.Fatalf("%s definition missing", id)
		}
		if len(def.Sources) == 0 {
			t.Fatalf("%s profile must identify its fact sources", id)
		}
		if findOperation(def, "inference.chat").Bindings[0].Path != "/v1/chat/completions" {
			t.Fatalf("%s chat mapping missing", id)
		}
		if findOperation(def, "resource.models.install").Support != SupportUnsupported {
			t.Fatalf("%s install must not be represented as Ollama pull", id)
		}
	}
	comfy, ok := registry.Get("comfyui")
	if !ok {
		t.Fatal("ComfyUI definition missing")
	}
	if findOperation(comfy, "media.generate").Support != SupportTranslated {
		t.Fatal("ComfyUI media.generate should be translated")
	}
	if findOperation(ollama, "resource.models.install").Support != SupportNative {
		t.Fatal("Ollama install should be native")
	}
	if findOperation(llama, "resource.models.install").Support != SupportUnsupported {
		t.Fatal("llama.cpp install must not be represented as Ollama pull")
	}
	if findOperation(llama, "inference.chat").Bindings[0].Path != "/v1/chat/completions" {
		t.Fatal("llama.cpp chat mapping missing")
	}
	inventory := findOperation(llama, "resource.models.list")
	if inventory.Support != SupportNative {
		t.Fatal("llama.cpp served-model inventory should be native")
	}

	ollamaGenerate := findOperation(ollama, "inference.generate")
	llamaGenerate := findOperation(llama, "inference.generate")
	if ollamaGenerate.RequestSchema == nil || ollamaGenerate.ResponseSchema == nil ||
		llamaGenerate.RequestSchema == nil || llamaGenerate.ResponseSchema == nil {
		t.Fatal("both connectors must bind inference.generate to typed request and response schemas")
	}
	if *ollamaGenerate.RequestSchema != *llamaGenerate.RequestSchema ||
		*ollamaGenerate.ResponseSchema != *llamaGenerate.ResponseSchema {
		t.Fatal("both connectors must use the same common inference.generate schema versions")
	}
	if len(inventory.Bindings) != 1 || inventory.Bindings[0].Method != "GET" || inventory.Bindings[0].Path != "/v1/models" {
		t.Fatalf("llama.cpp inventory should use only GET /v1/models: %#v", inventory.Bindings)
	}
}

func TestRegistryValidatesPairedKnownVersionedOperationSchemas(t *testing.T) {
	base := Definition{
		ID:                "schema-test",
		DefinitionVersion: "1",
		Operations: []Operation{{
			ID:       "inference.generate",
			Support:  SupportNative,
			Bindings: []NativeBinding{{Protocol: "http-json", Method: "POST", Path: "/generate"}},
		}},
	}

	// Native declaration alone is valid metadata, but is not an executable
	// common Romy operation contract.
	if _, err := NewRegistry(base); err != nil {
		t.Fatalf("native declaration without a common contract should remain valid: %v", err)
	}

	base.Operations[0].RequestSchema = &SchemaReference{
		ID: GenerateRequestSchemaID, Version: GenerateSchemaVersion,
	}
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("request and response schemas must be declared together")
	}

	base.Operations[0].ResponseSchema = &SchemaReference{
		ID: GenerateResponseSchemaID, Version: GenerateSchemaVersion,
	}
	if _, err := NewRegistry(base); err != nil {
		t.Fatalf("registered schema pair rejected: %v", err)
	}

	originalOperationID := base.Operations[0].ID
	base.Operations[0].ID = "resource.models.list"
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("generate schemas must not be accepted for a different operation")
	}
	base.Operations[0].ID = originalOperationID

	base.Operations[0].ResponseSchema.Version = "99"
	if _, err := NewRegistry(base); err == nil {
		t.Fatal("unknown response schema version must be rejected")
	}
}

func TestRegistryRejectsInvalidAndDuplicateDefinitions(t *testing.T) {
	base := Definition{ID: "example", DefinitionVersion: "1", Operations: []Operation{{ID: "x", Support: SupportNative, Bindings: []NativeBinding{{Protocol: "http", Method: "GET", Path: "/health"}}}}}
	if _, err := NewRegistry(base, base); err == nil {
		t.Fatal("expected duplicate definition error")
	}
	invalid := Definition{ID: "bad", DefinitionVersion: "1", Operations: []Operation{{ID: "x", Support: SupportNative}}}
	if _, err := NewRegistry(invalid); err == nil {
		t.Fatal("expected missing endpoint binding error")
	}
	invalid = Definition{ID: "bad", DefinitionVersion: "1", Operations: []Operation{{ID: "x", Support: SupportUnsupported, Bindings: []NativeBinding{{Protocol: "http", Method: "GET", Path: "/"}}}}}
	if _, err := NewRegistry(invalid); err == nil {
		t.Fatal("expected unsupported operation binding error")
	}
}

func TestRegistryReturnsDefensiveCopies(t *testing.T) {
	registry := BuiltinRegistry()
	d, ok := registry.Get("ollama")
	if !ok {
		t.Fatal("Ollama definition missing")
	}
	d.Operations[0].Bindings[0].Path = "/mutated"
	d.Modalities[0] = "mutated"
	for i := range d.Operations {
		if d.Operations[i].ID == "inference.generate" && d.Operations[i].RequestSchema != nil {
			d.Operations[i].RequestSchema.ID = "mutated"
		}
	}
	again, _ := registry.Get("ollama")
	generateSchemaMutated := false
	for _, operation := range again.Operations {
		if operation.ID == "inference.generate" && operation.RequestSchema != nil {
			generateSchemaMutated = operation.RequestSchema.ID == "mutated"
		}
	}
	if generateSchemaMutated || again.Operations[0].Bindings[0].Path == "/mutated" || again.Modalities[0] == "mutated" {
		t.Fatal("registry returned mutable internal definition data")
	}
}

func findOperation(d Definition, id string) Operation {
	for _, op := range d.Operations {
		if op.ID == id {
			return op
		}
	}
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
