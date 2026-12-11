package connectors

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type stubNonStreamingAdapter struct {
	typeID string
}

func (s stubNonStreamingAdapter) TypeID() string { return s.typeID }

func (stubNonStreamingAdapter) Execute(context.Context, Instance, Operation, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

type stubStreamingAdapter struct {
	typeID string
	events []StreamEvent
}

func (s stubStreamingAdapter) TypeID() string { return s.typeID }

func (stubStreamingAdapter) Execute(context.Context, Instance, Operation, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (s stubStreamingAdapter) ExecuteStream(_ context.Context, _ Instance, _ Operation, _ json.RawMessage, emit StreamCallback) error {
	for _, ev := range s.events {
		if err := emit(ev); err != nil {
			return err
		}
	}
	return nil
}

func TestExecutionRegistryExecuteStreamValidation(t *testing.T) {
	defs := BuiltinRegistry()
	reg, err := NewExecutionRegistry(
		defs,
		stubStreamingAdapter{
			typeID: "ollama",
			events: []StreamEvent{
				{Event: "delta", Delta: "hi"},
				{Event: "done", Text: "hi", Done: true},
			},
		},
		stubNonStreamingAdapter{typeID: "llama.cpp"},
	)
	if err != nil {
		t.Fatalf("NewExecutionRegistry: %v", err)
	}

	validBody := json.RawMessage(`{"model":"qwen2.5:3b","prompt":"hello"}`)

	t.Run("rejects non-loopback endpoint", func(t *testing.T) {
		err := reg.ExecuteStream(context.Background(), Instance{
			ID:      "ollama-remote",
			TypeID:  "ollama",
			BaseURL: "http://10.0.0.5:11434",
		}, "inference.generate", validBody, func(StreamEvent) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Fatalf("expected loopback error, got %v", err)
		}
	})

	t.Run("rejects non-streaming adapter", func(t *testing.T) {
		err := reg.ExecuteStream(context.Background(), Instance{
			ID:      "llama-local",
			TypeID:  "llama.cpp",
			BaseURL: "http://127.0.0.1:8080",
		}, "inference.generate", validBody, func(StreamEvent) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "does not implement streaming") {
			t.Fatalf("expected non-streaming error, got %v", err)
		}
	})

	t.Run("rejects invalid request payload", func(t *testing.T) {
		err := reg.ExecuteStream(context.Background(), Instance{
			ID:      "ollama-local",
			TypeID:  "ollama",
			BaseURL: "http://127.0.0.1:11434",
		}, "inference.generate", json.RawMessage(`{"model":"qwen2.5:3b"}`), func(StreamEvent) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "prompt") {
			t.Fatalf("expected missing prompt error, got %v", err)
		}
	})

	t.Run("rejects cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := reg.ExecuteStream(ctx, Instance{
			ID:      "ollama-local",
			TypeID:  "ollama",
			BaseURL: "http://127.0.0.1:11434",
		}, "inference.generate", validBody, func(StreamEvent) error { return nil })
		if err == nil {
			t.Fatal("expected cancellation error")
		}
	})

	t.Run("streams normalized events", func(t *testing.T) {
		var got []StreamEvent
		err := reg.ExecuteStream(context.Background(), Instance{
			ID:      "ollama-local",
			TypeID:  "ollama",
			BaseURL: "http://127.0.0.1:11434",
		}, "inference.generate", validBody, func(ev StreamEvent) error {
			got = append(got, ev)
			return nil
		})
		if err != nil {
			t.Fatalf("ExecuteStream: %v", err)
		}
		if len(got) != 2 || got[0].Delta != "hi" || !got[1].Done {
			t.Fatalf("unexpected events: %+v", got)
		}
	})
}
