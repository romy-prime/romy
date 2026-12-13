package native

import (
	"context"
	"fmt"
	"net/http"

	"romy/internal/connectors"
)

// LoRAAdapterState represents one runtime-loaded LoRA adapter on a Romy-owned
// llama.cpp server (GET/POST /lora-adapters).
type LoRAAdapterState struct {
	ID    int     `json:"id"`
	Path  string  `json:"path,omitempty"`
	Scale float64 `json:"scale"`
}

// ListLoRAs queries GET /lora-adapters on a Romy-owned llama.cpp server.
func (a LlamaCPP) ListLoRAs(ctx context.Context, baseURL string) ([]LoRAAdapterState, error) {
	var adapters []LoRAAdapterState
	if err := getJSON(ctx, a.client(), baseURL, "/lora-adapters", &adapters); err != nil {
		return nil, fmt.Errorf("llama.cpp list LoRA adapters: %w", err)
	}
	return adapters, nil
}

// ApplyLoRAs hot-swaps active LoRA adapter weights via POST /lora-adapters on
// a Romy-owned llama.cpp server without reloading the base model.
func (a LlamaCPP) ApplyLoRAs(ctx context.Context, baseURL string, updates []LoRAAdapterState) ([]LoRAAdapterState, error) {
	type applyItem struct {
		ID    int     `json:"id"`
		Scale float64 `json:"scale"`
	}
	payload := make([]applyItem, 0, len(updates))
	for _, u := range updates {
		if u.ID < 0 {
			return nil, fmt.Errorf("invalid LoRA adapter id %d", u.ID)
		}
		payload = append(payload, applyItem{ID: u.ID, Scale: u.Scale})
	}
	binding := connectors.NativeBinding{
		Protocol: "http-json",
		Method:   http.MethodPost,
		Path:     "/lora-adapters",
	}
	if err := requestJSON(ctx, a.client(), baseURL, binding, payload, nil); err != nil {
		return nil, fmt.Errorf("llama.cpp apply LoRA adapters: %w", err)
	}
	return a.ListLoRAs(ctx, baseURL)
}
