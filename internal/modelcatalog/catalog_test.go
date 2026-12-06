package modelcatalog

import (
	"testing"

	"romy/internal/config"
	"romy/internal/providers"
)

func TestBuildDeduplicatesExactArtifactAcrossProvidersWithoutLosingInstallations(t *testing.T) {
	backends := []config.Backend{
		{ID: "ollama-gpu", Provider: "ollama"},
		{ID: "llamacpp-local", Provider: "llama-cpp"},
	}
	inventories := map[string][]providers.ModelArtifact{
		"ollama-gpu":     {{Name: "qwen:7b", Model: "qwen:7b", Digest: "ABC123", Size: 700, Details: providers.ModelDetails{Format: "GGUF", Family: "qwen"}}},
		"llamacpp-local": {{Name: "Qwen 7B Q4", Model: "qwen7b-q4.gguf", Digest: "abc123", Size: 700, Details: providers.ModelDetails{Format: "gguf", Family: "qwen"}}},
	}

	got := Build(backends, inventories, nil)
	if len(got.Entries) != 1 {
		t.Fatalf("got %d entries, want 1 exact artifact", len(got.Entries))
	}
	artifact := got.Entries[0].Artifacts[0]
	if len(artifact.Providers) != 2 || artifact.Providers[0] != "llama-cpp" || artifact.Providers[1] != "ollama" {
		t.Fatalf("providers not retained and sorted: %#v", artifact.Providers)
	}
	if artifact.Provider != "" {
		t.Fatalf("single provider compatibility field should be empty for multi-provider artifact, got %q", artifact.Provider)
	}
	if len(artifact.Installations) != 2 || artifact.Installations[0].Provider != "llama-cpp" || artifact.Installations[1].Provider != "ollama" {
		t.Fatalf("provider-specific installations were lost: %#v", artifact.Installations)
	}
	if got.Entries[0].Name != "Qwen 7B Q4" || len(got.Entries[0].Aliases) != 1 || got.Entries[0].Aliases[0] != "qwen:7b" {
		t.Fatalf("aliases were not retained deterministically: %#v", got.Entries[0])
	}
}

func TestBuildDoesNotMergeDifferentDigests(t *testing.T) {
	backends := []config.Backend{{ID: "a", Provider: "ollama"}, {ID: "b", Provider: "ollama"}}
	inventories := map[string][]providers.ModelArtifact{
		"a": {{Name: "model:latest", Model: "model:latest", Digest: "digest-one", Details: providers.ModelDetails{Format: "gguf"}}},
		"b": {{Name: "model:latest", Model: "model:latest", Digest: "digest-two", Details: providers.ModelDetails{Format: "gguf"}}},
	}
	got := Build(backends, inventories, nil)
	if len(got.Entries) != 2 {
		t.Fatalf("got %d entries, want 2 different artifacts", len(got.Entries))
	}
}

func TestBuildDoesNotMergeDigestlessArtifactsAcrossProvidersOrBackends(t *testing.T) {
	backends := []config.Backend{{ID: "a", Provider: "ollama"}, {ID: "b", Provider: "comfyui"}}
	inventories := map[string][]providers.ModelArtifact{
		"a": {{Name: "shared-name", Model: "shared-name"}},
		"b": {{Name: "shared-name", Model: "shared-name"}},
	}
	got := Build(backends, inventories, nil)
	if len(got.Entries) != 2 {
		t.Fatalf("digestless artifacts from different providers were incorrectly merged: got %d", len(got.Entries))
	}
	backends = append(backends, config.Backend{ID: "ollama-secondary", Provider: "ollama"})
	inventories["ollama-secondary"] = []providers.ModelArtifact{{Name: "shared-name", Model: "shared-name"}}
	got = Build(backends, inventories, nil)
	if len(got.Entries) != 3 {
		t.Fatalf("digestless artifacts from separate endpoints were incorrectly merged: got %d", len(got.Entries))
	}
}

func TestBuildReportsBackendFailures(t *testing.T) {
	backends := []config.Backend{{ID: "offline", Provider: "ollama"}}
	got := Build(backends, nil, map[string]error{"offline": contextError{}})
	if len(got.Errors) != 1 || got.Errors[0].BackendID != "offline" {
		t.Fatalf("backend error not reported: %#v", got.Errors)
	}
}

type contextError struct{}

func (contextError) Error() string { return "offline" }
