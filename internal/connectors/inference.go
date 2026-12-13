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
	KeepAlive   string   `json:"keep_alive,omitempty"`
}

// ChatMessage is one text-only message in a common chat conversation.
// Tool messages and multimodal content require separate typed contracts.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest is the versioned, non-streaming common chat request.
type ChatRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Temperature *float64      `json:"temperature,omitempty"`
	TopP        *float64      `json:"top_p,omitempty"`
	MaxTokens   *int          `json:"max_tokens,omitempty"`
	Stop        []string      `json:"stop,omitempty"`
	KeepAlive   string        `json:"keep_alive,omitempty"`
	Think       *bool         `json:"think,omitempty"`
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

// ChatResponse is the normalized non-streaming assistant message.
type ChatResponse struct {
	Message      ChatMessage    `json:"message"`
	Done         bool           `json:"done"`
	FinishReason string         `json:"finish_reason,omitempty"`
	Usage        *GenerateUsage `json:"usage,omitempty"`
}

const (
	GenerateOperationID      = "inference.generate"
	GenerateSchemaVersion    = "1"
	GenerateRequestSchemaID  = "romy.inference.generate.request"
	GenerateResponseSchemaID = "romy.inference.generate.response"
	ChatOperationID          = "inference.chat"
	ChatSchemaVersion        = "1"
	ChatRequestSchemaID      = "romy.inference.chat.request"
	ChatResponseSchemaID     = "romy.inference.chat.response"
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
	ChatOperationID: {
		Request:  SchemaReference{ID: ChatRequestSchemaID, Version: ChatSchemaVersion},
		Response: SchemaReference{ID: ChatResponseSchemaID, Version: ChatSchemaVersion},
	},
	MediaGenerateOperationID: {
		Request:  SchemaReference{ID: MediaGenerateRequestSchemaID, Version: MediaGenerateSchemaVersion},
		Response: SchemaReference{ID: MediaGenerateResponseSchemaID, Version: MediaGenerateSchemaVersion},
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
	switch reference.ID {
	case GenerateRequestSchemaID:
		if reference.Version == GenerateSchemaVersion {
			return nil
		}
	case ChatRequestSchemaID:
		if reference.Version == ChatSchemaVersion {
			return nil
		}
	case MediaGenerateRequestSchemaID:
		if reference.Version == MediaGenerateSchemaVersion {
			return nil
		}
	}
	return fmt.Errorf("unknown request schema %q version %q", reference.ID, reference.Version)
}

func validateResponseSchemaReference(reference SchemaReference) error {
	switch reference.ID {
	case GenerateResponseSchemaID:
		if reference.Version == GenerateSchemaVersion {
			return nil
		}
	case ChatResponseSchemaID:
		if reference.Version == ChatSchemaVersion {
			return nil
		}
	case MediaGenerateResponseSchemaID:
		if reference.Version == MediaGenerateSchemaVersion {
			return nil
		}
	}
	return fmt.Errorf("unknown response schema %q version %q", reference.ID, reference.Version)
}

func validateRequestPayload(reference SchemaReference, payload json.RawMessage) error {
	if err := validateRequestSchemaReference(reference); err != nil {
		return err
	}

	var target any
	switch reference.ID {
	case GenerateRequestSchemaID:
		target = &GenerateRequest{}
	case ChatRequestSchemaID:
		target = &ChatRequest{}
	case MediaGenerateRequestSchemaID:
		target = &ImageGenerateRequest{}
	default:
		return fmt.Errorf("unknown request schema %q", reference.ID)
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode %s v%s: %w", reference.ID, reference.Version, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("request must contain exactly one JSON value")
		}
		return fmt.Errorf("decode trailing request data: %w", err)
	}
	switch request := target.(type) {
	case *GenerateRequest:
		return request.Validate()
	case *ChatRequest:
		return request.Validate()
	case *ImageGenerateRequest:
		return request.Validate()
	default:
		return fmt.Errorf("request schema %q has no validator", reference.ID)
	}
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
		return fmt.Errorf("%s response must be a JSON object", reference.ID)
	}

	required := []string{"text", "done"}
	if reference.ID == ChatResponseSchemaID {
		required = []string{"message", "done"}
	} else if reference.ID == MediaGenerateResponseSchemaID {
		required = []string{"images", "done"}
	}
	for _, field := range required {
		value, ok := fields[field]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("%s response is missing required field %q", reference.ID, field)
		}
	}

	switch reference.ID {
	case GenerateResponseSchemaID:
		var response GenerateResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			return fmt.Errorf("decode normalized generation response: %w", err)
		}
		return validateUsage(response.Usage)
	case ChatResponseSchemaID:
		var response ChatResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			return fmt.Errorf("decode normalized chat response: %w", err)
		}
		if response.Message.Role != "assistant" {
			return errors.New("chat response message role must be assistant")
		}
		if strings.TrimSpace(response.Message.Content) == "" {
			return errors.New("chat response message content is required")
		}
		if !response.Done {
			return errors.New("non-streaming chat response must be complete")
		}
		return validateUsage(response.Usage)
	case MediaGenerateResponseSchemaID:
		var response ImageGenerateResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			return fmt.Errorf("decode normalized media generation response: %w", err)
		}
		return response.Validate()
	default:
		return fmt.Errorf("response schema %q has no validator", reference.ID)
	}
}

func validateUsage(usage *GenerateUsage) error {
	if usage != nil &&
		(usage.PromptTokens < 0 ||
			usage.CompletionTokens < 0 ||
			usage.TotalTokens < 0) {
		return errors.New("response token usage cannot be negative")
	}
	return nil
}

func (r GenerateRequest) Validate() error {
	if strings.TrimSpace(r.Model) == "" {
		return errors.New("model is required")
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return errors.New("prompt is required")
	}
	return validateSamplingOptions(r.Temperature, r.TopP, r.MaxTokens, r.Stop)
}

// Validate checks the shared text-only chat subset. Tool calls, image/audio
// content and streaming are deliberately outside this contract version.
func (r ChatRequest) Validate() error {
	if strings.TrimSpace(r.Model) == "" {
		return errors.New("model is required")
	}
	if len(r.Messages) == 0 {
		return errors.New("at least one chat message is required")
	}
	for index, message := range r.Messages {
		switch message.Role {
		case "system", "user", "assistant":
		default:
			return fmt.Errorf("chat message %d has unsupported role %q", index, message.Role)
		}
		if strings.TrimSpace(message.Content) == "" {
			return fmt.Errorf("chat message %d content is required", index)
		}
	}
	return validateSamplingOptions(r.Temperature, r.TopP, r.MaxTokens, r.Stop)
}

func validateSamplingOptions(temperature, topP *float64, maxTokens *int, stop []string) error {
	if temperature != nil && (math.IsNaN(*temperature) || math.IsInf(*temperature, 0) || *temperature < 0) {
		return errors.New("temperature must be a finite non-negative number")
	}
	if topP != nil && (math.IsNaN(*topP) || math.IsInf(*topP, 0) || *topP < 0 || *topP > 1) {
		return errors.New("top_p must be between 0 and 1")
	}
	if maxTokens != nil && *maxTokens <= 0 {
		return errors.New("max_tokens must be greater than zero")
	}
	for _, sequence := range stop {
		if strings.TrimSpace(sequence) == "" {
			return errors.New("stop sequences cannot be empty")
		}
	}
	return nil
}
