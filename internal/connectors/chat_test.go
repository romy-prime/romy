package connectors

import (
	"encoding/json"
	"testing"
)

func TestChatRequestValidation(t *testing.T) {
	valid := ChatRequest{
		Model: "served-model",
		Messages: []ChatMessage{
			{Role: "system", Content: "Be concise."},
			{Role: "user", Content: "Hello."},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid chat request rejected: %v", err)
	}

	badTemperature := -0.1
	cases := []struct {
		name    string
		request ChatRequest
	}{
		{name: "missing model", request: ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "Hi"}}}},
		{name: "missing messages", request: ChatRequest{Model: "model"}},
		{name: "tool role", request: ChatRequest{Model: "model", Messages: []ChatMessage{{Role: "tool", Content: "result"}}}},
		{name: "blank content", request: ChatRequest{Model: "model", Messages: []ChatMessage{{Role: "user", Content: " "}}}},
		{name: "negative temperature", request: ChatRequest{Model: "model", Messages: []ChatMessage{{Role: "user", Content: "Hi"}}, Temperature: &badTemperature}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := test.request.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestChatSchemaReferencesAreRegisteredInBothProfiles(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	for _, connectorID := range []string{"ollama", "llama.cpp"} {
		operation, err := registry.Resolve(connectorID, ChatOperationID)
		if err != nil {
			t.Fatalf("%s chat operation did not resolve: %v", connectorID, err)
		}
		if operation.RequestSchema == nil || operation.ResponseSchema == nil {
			t.Fatalf("%s chat operation has no typed schemas", connectorID)
		}
		if operation.RequestSchema.ID != ChatRequestSchemaID ||
			operation.RequestSchema.Version != ChatSchemaVersion ||
			operation.ResponseSchema.ID != ChatResponseSchemaID ||
			operation.ResponseSchema.Version != ChatSchemaVersion {
			t.Fatalf("%s chat schema references = %#v / %#v", connectorID, operation.RequestSchema, operation.ResponseSchema)
		}
		if err := validateOperationSchemaContract(operation.ID, *operation.RequestSchema, *operation.ResponseSchema); err != nil {
			t.Fatalf("%s chat schema contract: %v", connectorID, err)
		}
	}
}

func TestChatTransformsOllamaAndOpenAICompatibleRequests(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	temperature, topP, maxTokens := 0.25, 0.8, 64
	request := ChatRequest{
		Model: "served-model",
		Messages: []ChatMessage{
			{Role: "system", Content: "Be concise."},
			{Role: "user", Content: "Hello."},
		},
		Temperature: &temperature,
		TopP:        &topP,
		MaxTokens:   &maxTokens,
		Stop:        []string{"END"},
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	for _, connectorID := range []string{"ollama", "llama.cpp"} {
		t.Run(connectorID, func(t *testing.T) {
			operation, err := registry.Resolve(connectorID, ChatOperationID)
			if err != nil {
				t.Fatal(err)
			}
			got, err := registry.TransformRequest(operation.Bindings[0], payload)
			if err != nil {
				t.Fatal(err)
			}
			var native map[string]any
			if err := json.Unmarshal(got, &native); err != nil {
				t.Fatal(err)
			}
			if native["model"] != "served-model" || native["stream"] != false {
				t.Fatalf("unexpected native chat request: %#v", native)
			}
			messages, ok := native["messages"].([]any)
			if !ok || len(messages) != 2 {
				t.Fatalf("native messages = %#v", native["messages"])
			}
			first := messages[0].(map[string]any)
			if first["role"] != "system" || first["content"] != "Be concise." {
				t.Fatalf("first message changed: %#v", first)
			}

			options := native
			tokenField := "max_tokens"
			if connectorID == "ollama" {
				options, ok = native["options"].(map[string]any)
				if !ok {
					t.Fatal("Ollama request is missing options")
				}
				tokenField = "num_predict"
			}
			if options["temperature"] != 0.25 || options["top_p"] != 0.8 ||
				options[tokenField] != float64(64) {
				t.Fatalf("sampling options = %#v", options)
			}
			stops, ok := options["stop"].([]any)
			if !ok || len(stops) != 1 || stops[0] != "END" {
				t.Fatalf("stop sequences = %#v", options["stop"])
			}
		})
	}
}

func TestChatTransformsOllamaAndOpenAICompatibleResponses(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	tests := []struct {
		name      string
		connector string
		payload   json.RawMessage
	}{
		{
			name:      "ollama",
			connector: "ollama",
			payload: json.RawMessage(`{
				"message":{"role":"assistant","content":"Hello from Ollama."},
				"done":true,"done_reason":"stop",
				"prompt_eval_count":4,"eval_count":3
			}`),
		},
		{
			name:      "llama.cpp",
			connector: "llama.cpp",
			payload: json.RawMessage(`{
				"choices":[{"message":{"role":"assistant","content":"Hello from llama.cpp."},"finish_reason":"stop"}],
				"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}
			}`),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			operation, err := registry.Resolve(test.connector, ChatOperationID)
			if err != nil {
				t.Fatal(err)
			}
			normalized, err := registry.TransformResponse(operation.Bindings[0], test.payload)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateResponsePayload(*operation.ResponseSchema, normalized); err != nil {
				t.Fatalf("normalized chat response failed schema validation: %v", err)
			}
			var response ChatResponse
			if err := json.Unmarshal(normalized, &response); err != nil {
				t.Fatal(err)
			}
			if response.Message.Role != "assistant" || response.Message.Content == "" ||
				!response.Done || response.FinishReason != "stop" || response.Usage == nil ||
				response.Usage.PromptTokens != 4 || response.Usage.CompletionTokens != 3 ||
				response.Usage.TotalTokens != 7 {
				t.Fatalf("unexpected normalized chat response: %#v", response)
			}
		})
	}
}

func TestChatRequestPayloadRejectsUnknownFieldsAndToolRoles(t *testing.T) {
	ref := SchemaReference{ID: ChatRequestSchemaID, Version: ChatSchemaVersion}
	if err := validateRequestPayload(ref, json.RawMessage(`{"model":"m","messages":[{"role":"tool","content":"x"}]}`)); err == nil {
		t.Fatal("expected tool role to be rejected by text-only v1 contract")
	}
	if err := validateRequestPayload(ref, json.RawMessage(`{"model":"m","messages":[{"role":"user","content":"x"}],"tools":[]}`)); err == nil {
		t.Fatal("expected unknown tool field to be rejected")
	}
}

func TestChatResponsePayloadRejectsIncompleteNonStreamingResult(t *testing.T) {
	ref := SchemaReference{ID: ChatResponseSchemaID, Version: ChatSchemaVersion}
	payload := json.RawMessage(`{"message":{"role":"assistant","content":"partial"},"done":false}`)
	if err := validateResponsePayload(ref, payload); err == nil {
		t.Fatal("expected an incomplete non-streaming chat response to be rejected")
	}
}

func TestOllamaThinkingFallbackPassesValidation(t *testing.T) {
	registry := BuiltinEndpointRegistry()
	operation, err := registry.Resolve("ollama", ChatOperationID)
	if err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{
		"message":{"role":"assistant","content":"","thinking":"Let me work through the edge cases..."},
		"done":true,"done_reason":"length",
		"prompt_eval_count":10,"eval_count":512
	}`)
	normalized, err := registry.TransformResponse(operation.Bindings[0], payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateResponsePayload(*operation.ResponseSchema, normalized); err != nil {
		t.Fatalf("expected thinking fallback to pass schema validation, got: %v", err)
	}
	var resp ChatResponse
	if err := json.Unmarshal(normalized, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content == "" {
		t.Fatal("expected non-empty content derived from thinking fallback")
	}
}
