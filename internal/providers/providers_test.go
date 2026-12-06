package providers

import (
	"context"
	"testing"

	"romy/internal/config"
)

type testAdapter struct{ info Info }

func (a testAdapter) Info() Info                                              { return a.info }
func (a testAdapter) ValidateModelID(string) error                            { return nil }
func (a testAdapter) Version(context.Context, config.Backend) (string, error) { return "1", nil }
func (a testAdapter) ListModels(context.Context, config.Backend) ([]ModelArtifact, error) {
	return nil, nil
}
func (a testAdapter) RunningModels(context.Context, config.Backend) ([]RunningModel, error) {
	return nil, nil
}
func (a testAdapter) Pull(context.Context, config.Backend, string, func(PullProgress)) error {
	return nil
}
func (a testAdapter) Delete(context.Context, config.Backend, string) error { return nil }

func TestRegistryRejectsDuplicateAndNilAdapters(t *testing.T) {
	if _, err := NewRegistry(nil); err == nil {
		t.Fatal("expected nil adapter rejection")
	}
	a := testAdapter{info: Info{ID: "example"}}
	if _, err := NewRegistry(a, a); err == nil {
		t.Fatal("expected duplicate provider rejection")
	}
}

func TestRegistryListIsSortedAndDefensivelyCopiesSlices(t *testing.T) {
	a := testAdapter{info: Info{ID: "zeta", Modalities: []string{"text"}, Operations: []string{"inventory"}, ModelFormats: []string{"gguf"}}}
	b := testAdapter{info: Info{ID: "alpha"}}
	registry, err := NewRegistry(a, b)
	if err != nil {
		t.Fatal(err)
	}
	got := registry.List()
	if len(got) != 2 || got[0].ID != "alpha" || got[1].ID != "zeta" {
		t.Fatalf("unexpected provider order: %#v", got)
	}
	got[1].Modalities[0] = "mutated"
	again, _ := registry.Get("zeta")
	if again.Info().Modalities[0] != "text" {
		t.Fatal("registry exposed mutable provider metadata")
	}
}
