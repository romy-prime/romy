package connectors

import (
	"errors"
	"math"
	"strings"
)

// GenerateRequest is the first versioned common text-completion request.
// Fields map to the common subset shared by the built-in Ollama and llama.cpp
// completion APIs. Chat, image input, structured output and streaming are
// intentionally separate operations.
type GenerateRequest struct {
	Model       string   `json:"model"`
	Prompt      string   `json:"prompt"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	MaxTokens   *int     `json:"max_tokens,omitempty"`
	Stop        []string `json:"stop,omitempty"`
}

// GenerateUsage contains token counts when the native connector reports them.
type GenerateUsage struct {
	PromptTokens     int64 `json:"prompt_tokens,omitempty"`
	CompletionTokens int64 `json:"completion_tokens,omitempty"`
	TotalTokens      int64 `json:"total_tokens,omitempty"`
}

// GenerateResponse is the normalized non-streaming completion result.
type GenerateResponse struct {
	Text         string        `json:"text"`
	Done         bool          `json:"done"`
	FinishReason string        `json:"finish_reason,omitempty"`
	Usage        GenerateUsage `json:"usage,omitempty"`
}

// Validate checks only common contract invariants. Connector-specific limits
// remain the native API's responsibility and are returned as adapter errors.
func (r GenerateRequest) Validate() error {
	if strings.TrimSpace(r.Model) == "" {
		return errors.New("model is required")
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return errors.New("prompt is required")
	}
	if r.Temperature != nil && (math.IsNaN(*r.Temperature) || math.IsInf(*r.Temperature, 0) || *r.Temperature < 0) {
		return errors.New("temperature must be a finite non-negative number")
	}
	if r.TopP != nil && (math.IsNaN(*r.TopP) || math.IsInf(*r.TopP, 0) || *r.TopP < 0 || *r.TopP > 1) {
		return errors.New("top_p must be between 0 and 1")
	}
	if r.MaxTokens != nil && *r.MaxTokens <= 0 {
		return errors.New("max_tokens must be greater than zero")
	}
	for i, stop := range r.Stop {
		if strings.TrimSpace(stop) == "" {
			return errors.New("stop sequences cannot be empty")
		}
		_ = i
	}
	return nil
}
