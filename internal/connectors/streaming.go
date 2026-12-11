package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// StreamEvent is one connector-neutral incremental inference or media event.
type StreamEvent struct {
	Event        string           `json:"event"` // "delta" | "done" | "error"
	Delta        string           `json:"delta,omitempty"`
	Text         string           `json:"text,omitempty"`
	Message      *ChatMessage     `json:"message,omitempty"`
	Images       []GeneratedImage `json:"images,omitempty"`
	PromptID     string           `json:"prompt_id,omitempty"`
	Seed         int64            `json:"seed,omitempty"`
	Done         bool             `json:"done,omitempty"`
	FinishReason string           `json:"finish_reason,omitempty"`
	Usage        *GenerateUsage   `json:"usage,omitempty"`
	Error        string           `json:"error,omitempty"`
}

// StreamCallback receives normalized incremental events in order. Returning a
// non-nil error terminates streaming immediately.
type StreamCallback func(StreamEvent) error

// StreamingAdapter is an optional connector capability for streaming inference
// operations (such as inference.chat and inference.generate).
type StreamingAdapter interface {
	ExecuteStream(context.Context, Instance, Operation, json.RawMessage, StreamCallback) error
}

// ExecuteStream validates the connector instance, operation contract, and
// common request payload, then streams normalized events from the native
// adapter through emit.
func (r *ExecutionRegistry) ExecuteStream(
	ctx context.Context,
	instance Instance,
	operationID string,
	input json.RawMessage,
	emit StreamCallback,
) error {
	if r == nil || r.definitions == nil || r.endpoints == nil {
		return errors.New("connector execution registry is not initialized")
	}
	if ctx == nil {
		return errors.New("connector operation context is required")
	}
	if emit == nil {
		return errors.New("stream callback is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	instance.ID = strings.TrimSpace(instance.ID)
	instance.TypeID = strings.ToLower(strings.TrimSpace(instance.TypeID))
	instance.BaseURL = strings.TrimSpace(instance.BaseURL)
	if instance.ID == "" {
		return errors.New("connector instance id is required")
	}
	if instance.TypeID == "" {
		return errors.New("connector instance type id is required")
	}
	if err := validateInstanceBaseURL(instance.BaseURL); err != nil {
		return err
	}

	operation, err := r.endpoints.Resolve(instance.TypeID, operationID)
	if err != nil {
		return err
	}
	if operation.RequestSchema == nil || operation.ResponseSchema == nil {
		return fmt.Errorf(
			"connector %q declares operation %q without a versioned Romy request/response contract",
			instance.TypeID, operation.ID,
		)
	}

	adapter, ok := r.adapters[instance.TypeID]
	if !ok {
		return fmt.Errorf("connector %q has no executable adapter installed", instance.TypeID)
	}
	streamer, ok := adapter.(StreamingAdapter)
	if !ok {
		return fmt.Errorf("connector %q does not implement streaming execution", instance.TypeID)
	}

	if !json.Valid(input) && len(input) != 0 {
		return errors.New("connector operation input must be valid JSON")
	}
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if err := validateRequestPayload(*operation.RequestSchema, input); err != nil {
		return fmt.Errorf("validate connector request: %w", err)
	}

	return streamer.ExecuteStream(ctx, instance, operation, append(json.RawMessage(nil), input...), emit)
}
