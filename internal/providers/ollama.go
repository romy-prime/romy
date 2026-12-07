package providers

import (
	"context"

	"romy/internal/config"
	"romy/internal/ollama"
)

type OllamaAdapter struct{}

func (OllamaAdapter) Info() Info {
	return Info{
		ID: "ollama", Name: "Ollama", Description: "Local model serving with provider-managed model storage",
		Status: "available", Modalities: []string{"text", "vision-input", "embeddings"},
		Operations: []string{"probe", "inventory", "install", "delete", "running-models", "generate"}, ModelFormats: []string{"gguf"},
	}
}

func (OllamaAdapter) ValidateModelID(modelID string) error { return ollama.ValidateModelName(modelID) }

func (OllamaAdapter) NormalizeModelID(modelID string) string {
	return ollama.NormalizeModelName(modelID)
}

func (OllamaAdapter) Version(ctx context.Context, backend config.Backend) (string, error) {
	version, err := ollama.New(backend.BaseURL).Version(ctx)
	return version.Version, err
}

func (OllamaAdapter) ListModels(ctx context.Context, backend config.Backend) ([]ModelArtifact, error) {
	models, err := ollama.New(backend.BaseURL).ListModels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ModelArtifact, 0, len(models))
	for _, model := range models {
		out = append(out, ModelArtifact{
			Name: model.Name, Model: model.Model, ModifiedAt: model.ModifiedAt, Size: model.Size, Digest: model.Digest,
			Details: ModelDetails{ParentModel: model.Details.ParentModel, Format: model.Details.Format, Family: model.Details.Family,
				Families: append([]string(nil), model.Details.Families...), ParameterSize: model.Details.ParameterSize, Quantization: model.Details.Quantization},
		})
	}
	return out, nil
}

func (OllamaAdapter) RunningModels(ctx context.Context, backend config.Backend) ([]RunningModel, error) {
	models, err := ollama.New(backend.BaseURL).RunningModels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RunningModel, 0, len(models))
	for _, model := range models {
		out = append(out, RunningModel{Name: model.Name, Model: model.Model, Size: model.Size, SizeVRAM: model.SizeVRAM, ExpiresAt: model.ExpiresAt})
	}
	return out, nil
}

func (OllamaAdapter) Pull(ctx context.Context, backend config.Backend, modelID string, progress func(PullProgress)) error {
	return ollama.New(backend.BaseURL).Pull(ctx, modelID, func(event ollama.PullEvent) {
		if progress != nil {
			progress(PullProgress{Status: event.Status, Digest: event.Digest, Total: event.Total, Completed: event.Completed, Error: event.Error})
		}
	})
}

func (OllamaAdapter) Delete(ctx context.Context, backend config.Backend, modelID string) error {
	return ollama.New(backend.BaseURL).DeleteModel(ctx, modelID)
}

func (OllamaAdapter) GenerateText(ctx context.Context, backend config.Backend, modelID, prompt string) (string, error) {
	return ollama.New(backend.BaseURL).GenerateJSON(ctx, modelID, prompt)
}
