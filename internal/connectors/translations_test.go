package connectors

import (
	"encoding/json"
	"testing"
)

func TestEndpointRegistryTransformsGenerationRequests(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)

	payload := json.RawMessage(`{
		"model": "test-model",
		"prompt": "hello",
		"temperature": 0.25,
		"top_p": 0.8,
		"max_tokens": 64,
		"stop": ["END"]
	}`)

	tests := []struct {
		name      string
		connector string
	}{
		{name: "ollama", connector: "ollama"},
		{name: "llama.cpp", connector: "llama.cpp"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			operation, err := registry.Resolve(
				test.connector,
				GenerateOperationID,
			)
			if err != nil {
				t.Fatal(err)
			}

			got, err := registry.TransformRequest(
				operation.Bindings[0],
				payload,
			)
			if err != nil {
				t.Fatal(err)
			}

			var native map[string]any
			if err := json.Unmarshal(got, &native); err != nil {
				t.Fatal(err)
			}

			if native["model"] != "test-model" {
				t.Errorf("model = %v", native["model"])
			}
			if native["prompt"] != "hello" {
				t.Errorf("prompt = %v", native["prompt"])
			}
			if native["stream"] != false {
				t.Errorf("stream = %v, want false", native["stream"])
			}

			options := native
			if test.connector == "ollama" {
				var ok bool
				options, ok = native["options"].(map[string]any)
				if !ok {
					t.Fatal("Ollama request has no options object")
				}
			}

			for field, want := range map[string]float64{
				"temperature": 0.25,
				"top_p":       0.8,
			} {
				if got := options[field]; got != want {
					t.Errorf("%s = %v, want %v", field, got, want)
				}
			}

			tokenField := "max_tokens"
			if test.connector == "ollama" {
				tokenField = "num_predict"
			}
			if got := options[tokenField]; got != float64(64) {
				t.Errorf("%s = %v, want 64", tokenField, got)
			}

			stops, ok := options["stop"].([]any)
			if !ok || len(stops) != 1 || stops[0] != "END" {
				t.Errorf("stop = %v, want [END]", options["stop"])
			}
		})
	}
}

func TestEndpointRegistryTransformsGenerationResponses(t *testing.T) {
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
				"response": "hello",
				"done": true,
				"prompt_eval_count": 3,
				"eval_count": 2
			}`),
		},
		{
			name:      "llama.cpp",
			connector: "llama.cpp",
			payload: json.RawMessage(`{
				"choices": [
					{"text": "hello", "finish_reason": "stop"}
				],
				"usage": {
					"prompt_tokens": 3,
					"completion_tokens": 2,
					"total_tokens": 5
				}
			}`),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			operation, err := registry.Resolve(
				test.connector,
				GenerateOperationID,
			)
			if err != nil {
				t.Fatal(err)
			}

			got, err := registry.TransformResponse(
				operation.Bindings[0],
				test.payload,
			)
			if err != nil {
				t.Fatal(err)
			}

			var response GenerateResponse
			if err := json.Unmarshal(got, &response); err != nil {
				t.Fatal(err)
			}

			if response.Text != "hello" {
				t.Errorf("text = %q, want hello", response.Text)
			}
			if !response.Done {
				t.Error("Done = false, want true")
			}
			if response.FinishReason != "stop" {
				t.Errorf("finish reason = %q, want stop", response.FinishReason)
			}
			if response.Usage == nil {
				t.Fatal("usage is nil")
			}
			if response.Usage.PromptTokens != 3 ||
				response.Usage.CompletionTokens != 2 ||
				response.Usage.TotalTokens != 5 {
				t.Errorf("unexpected usage: %#v", response.Usage)
			}
		})
	}
}

func TestEndpointRegistryRejectsUnknownTransform(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	payload := json.RawMessage(`{"model":"test-model","prompt":"hello"}`)

	binding := NativeBinding{
		RequestTransform: "unregistered-transform",
	}
	if _, err := registry.TransformRequest(binding, payload); err == nil {
		t.Fatal("expected unknown request transform to fail")
	}

	binding = NativeBinding{
		ResponseTransform: "unregistered-transform",
	}
	if _, err := registry.TransformResponse(binding, payload); err == nil {
		t.Fatal("expected unknown response transform to fail")
	}
}

func TestEndpointRegistryPassesThroughUnmappedPayload(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	payload := json.RawMessage(`{"value":42}`)
	binding := NativeBinding{}

	request, err := registry.TransformRequest(binding, payload)
	if err != nil {
		t.Fatal(err)
	}
	if string(request) != string(payload) {
		t.Errorf("request passthrough = %s, want %s", request, payload)
	}

	response, err := registry.TransformResponse(binding, payload)
	if err != nil {
		t.Fatal(err)
	}
	if string(response) != string(payload) {
		t.Errorf("response passthrough = %s, want %s", response, payload)
	}
}

func TestEndpointRegistryRejectsOpenAICompletionWithoutChoices(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	operation, err := registry.Resolve("llama.cpp", GenerateOperationID)
	if err != nil {
		t.Fatal(err)
	}

	payload := json.RawMessage(`{"choices":[]}`)
	if _, err := registry.TransformResponse(
		operation.Bindings[0],
		payload,
	); err == nil {
		t.Fatal("expected response without choices to fail")
	}
}

func TestEndpointRegistryTransformsServedModelInventory(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	binding := NativeBinding{
		ResponseTransform: transformServedModelsToResourcesID,
	}

	payload := json.RawMessage(`{
		"object": "list",
		"data": [
			{
				"id": "served-model",
				"meta": {"size": 4096, "n_params": 7000000}
			},
			{"id": "metadata-unavailable", "meta": null},
			{"id": "   "}
		]
	}`)

	got, err := registry.TransformResponse(binding, payload)
	if err != nil {
		t.Fatal(err)
	}

	var resources []ModelResource
	if err := json.Unmarshal(got, &resources); err != nil {
		t.Fatal(err)
	}
	if len(resources) != 2 {
		t.Fatalf("got %d resources, want 2: %#v", len(resources), resources)
	}
	if resources[0].ID != "served-model" ||
		resources[0].Name != "served-model" ||
		resources[0].SizeBytes != 4096 ||
		resources[0].ParameterCount != 7000000 {
		t.Errorf("unexpected first resource: %#v", resources[0])
	}
	if resources[1].ID != "metadata-unavailable" ||
		resources[1].SizeBytes != 0 ||
		resources[1].ParameterCount != 0 {
		t.Errorf("unexpected resource with unavailable metadata: %#v", resources[1])
	}
}

func TestEndpointRegistryRejectsServedModelInventoryWithoutData(t *testing.T) {
	registry := testBuiltinEndpointRegistry(t)
	binding := NativeBinding{
		ResponseTransform: transformServedModelsToResourcesID,
	}

	if _, err := registry.TransformResponse(
		binding, json.RawMessage(`{"object":"list"}`),
	); err == nil {
		t.Fatal("expected missing data array to fail")
	}
}
