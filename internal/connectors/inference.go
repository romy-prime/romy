package connectors

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	Text         string         `json:"text"`
	Done         bool           `json:"done"`
	FinishReason string         `json:"finish_reason,omitempty"`
	Usage        *GenerateUsage `json:"usage,omitempty"`
}

const (
	GenerateOperationID      = "inference.generate"
	GenerateSchemaVersion    = "1"
	GenerateRequestSchemaID  = "romy.inference.generate.request"
	GenerateResponseSchemaID = "romy.inference.generate.response"
)

type operationSchemaContract struct {
	Request  SchemaReference
	Response SchemaReference
}

var operationSchemaContracts = map[string]operationSchemaContract{
	GenerateOperationID: {
		Request:  SchemaReference{ID: GenerateRequestSchemaID, Version: GenerateSchemaVersion},
		Response: SchemaReference{ID: GenerateResponseSchemaID, Version: GenerateSchemaVersion},
	},
}

func validateOperationSchemaContract(operationID string, request, response SchemaReference) error {
	contract, ok := operationSchemaContracts[operationID]
	if !ok {
		return fmt.Errorf("operation %q has no registered versioned schema contract", operationID)
	}
	if request != contract.Request {
		return fmt.Errorf("operation %q request schema does not match its registered contract", operationID)
	}
	if response != contract.Response {
		return fmt.Errorf("operation %q response schema does not match its registered contract", operationID)
	}
	return nil
}

func validateRequestSchemaReference(reference SchemaReference) error {
	if reference.ID != GenerateRequestSchemaID || reference.Version != GenerateSchemaVersion {
		return fmt.Errorf("unknown request schema %q version %q", reference.ID, reference.Version)
	}
	return nil
}

func validateResponseSchemaReference(reference SchemaReference) error {
	if reference.ID != GenerateResponseSchemaID || reference.Version != GenerateSchemaVersion {
		return fmt.Errorf("unknown response schema %q version %q", reference.ID, reference.Version)
	}
	return nil
}

func validateRequestPayload(reference SchemaReference, payload json.RawMessage) error {
	if err := validateRequestSchemaReference(reference); err != nil {
		return err
	}

	var request GenerateRequest
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return fmt.Errorf("decode %s v%s: %w", reference.ID, reference.Version, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("request must contain exactly one JSON value")
		}
		return fmt.Errorf("decode trailing request data: %w", err)
	}
	if err := request.Validate(); err != nil {
		return err
	}
	return nil
}

func validateResponsePayload(reference SchemaReference, payload json.RawMessage) error {
	if err := validateResponseSchemaReference(reference); err != nil {
		return err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return fmt.Errorf("decode %s v%s: %w", reference.ID, reference.Version, err)
	}
	if fields == nil {
		return errors.New("generation response must be a JSON object")
	}

	for _, required := range []string{"text", "done"} {
		value, ok := fields[required]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("generation response is missing required field %q", required)
		}
	}

	var response GenerateResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		return fmt.Errorf("decode normalized generation response: %w", err)
	}
	if response.Usage != nil &&
		(response.Usage.PromptTokens < 0 ||
			response.Usage.CompletionTokens < 0 ||
			response.Usage.TotalTokens < 0) {
		return errors.New("generation response token usage cannot be negative")
	}
	return nil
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
	for _, stop := range r.Stop {
		if strings.TrimSpace(stop) == "" {
			return errors.New("stop sequences cannot be empty")
		}
	}
	return nil
}
