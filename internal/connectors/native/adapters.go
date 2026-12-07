// Package native contains native API adapters for built-in connector types.
package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"romy/internal/connectors"
)

const maxResponseBytes = 4 << 20
const maxErrorBytes = 64 << 10

type Ollama struct {
	HTTPClient *http.Client
}

func (Ollama) TypeID() string { return "ollama" }

func (a Ollama) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	if operation.ID != connectors.GenerateOperationID && operation.ID != connectors.ChatOperationID {
		return nil, fmt.Errorf("Ollama adapter does not implement operation %q", operation.ID)
	}
	if len(operation.Bindings) != 1 {
		return nil, fmt.Errorf("Ollama inference.generate requires one resolved endpoint binding")
	}

	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodPost {
		return nil, fmt.Errorf("Ollama inference.generate has an unsupported endpoint binding")
	}

	response, err := executeTranslatedJSON(
		ctx, a.client(), instance.BaseURL, binding, input,
	)
	if err != nil {
		return nil, fmt.Errorf("Ollama inference.generate: %w", err)
	}
	return response, nil
}

// executeTranslatedJSON applies the endpoint registry's request and response
// mappings around the shared native JSON transport.
func executeTranslatedJSON(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	binding connectors.NativeBinding,
	input json.RawMessage,
) (json.RawMessage, error) {
	registry := connectors.BuiltinEndpointRegistry()

	nativeRequest, err := registry.TransformRequest(binding, input)
	if err != nil {
		return nil, fmt.Errorf("translate common request: %w", err)
	}

	var nativeResponse json.RawMessage
	if err := requestJSON(
		ctx, client, baseURL, binding, nativeRequest, &nativeResponse,
	); err != nil {
		return nil, err
	}

	normalized, err := registry.TransformResponse(binding, nativeResponse)
	if err != nil {
		return nil, fmt.Errorf("translate native response: %w", err)
	}
	return normalized, nil
}

func (a Ollama) client() *http.Client { return clientOrDefault(a.HTTPClient) }

type LlamaCPP struct {
	HTTPClient *http.Client
}

func (LlamaCPP) TypeID() string { return "llama.cpp" }

func (a LlamaCPP) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	if operation.ID != connectors.GenerateOperationID && operation.ID != connectors.ChatOperationID {
		return nil, fmt.Errorf("llama.cpp adapter does not implement operation %q", operation.ID)
	}
	if len(operation.Bindings) != 1 {
		return nil, fmt.Errorf("llama.cpp inference.generate requires one resolved endpoint binding")
	}

	binding := operation.Bindings[0]
	if binding.Protocol != "openai-compatible" || binding.Method != http.MethodPost {
		return nil, fmt.Errorf("llama.cpp inference.generate has an unsupported endpoint binding")
	}

	response, err := executeTranslatedJSON(
		ctx, a.client(), instance.BaseURL, binding, input,
	)
	if err != nil {
		return nil, fmt.Errorf("llama.cpp inference.generate: %w", err)
	}
	return response, nil
}

// ListModelResources reads the model or models served by this llama.cpp
// endpoint. Standard llama-server /v1/models reports the served model, not a
// filesystem-wide inventory; metadata may be absent while the model loads.

func (a LlamaCPP) ListModelResources(ctx context.Context, instance connectors.Instance, operation connectors.Operation) ([]connectors.ModelResource, error) {
	if len(operation.Bindings) != 1 {
		return nil, fmt.Errorf("llama.cpp model inventory requires one resolved endpoint binding")
	}

	binding := operation.Bindings[0]
	if binding.Protocol != "openai-compatible" || binding.Method != http.MethodGet {
		return nil, fmt.Errorf("llama.cpp model inventory has an unsupported endpoint binding")
	}

	var nativeResponse json.RawMessage
	if err := requestJSON(
		ctx, a.client(), instance.BaseURL, binding, nil, &nativeResponse,
	); err != nil {
		return nil, fmt.Errorf("llama.cpp model inventory: %w", err)
	}

	normalized, err := connectors.BuiltinEndpointRegistry().TransformResponse(
		binding, nativeResponse,
	)
	if err != nil {
		return nil, fmt.Errorf("llama.cpp model inventory translation: %w", err)
	}

	var resources []connectors.ModelResource
	if err := json.Unmarshal(normalized, &resources); err != nil {
		return nil, fmt.Errorf("decode normalized llama.cpp model inventory: %w", err)
	}
	return resources, nil
}

func (a LlamaCPP) client() *http.Client { return clientOrDefault(a.HTTPClient) }

// Builtins returns the first executable adapters. The initial operation set
// includes typed text generation and llama.cpp's read-only served-model inventory.
func Builtins() []connectors.Adapter {
	return []connectors.Adapter{Ollama{}, LlamaCPP{}}
}

func clientOrDefault(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func getJSON(ctx context.Context, client *http.Client, baseURL, endpoint string, output any) error {
	target, err := endpointURL(baseURL, endpoint)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("create native request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
		return fmt.Errorf("native API returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode native response: %w", err)
	}
	return nil
}

func postJSON(ctx context.Context, client *http.Client, baseURL, endpoint string, input any, output any) error {
	target, err := endpointURL(baseURL, endpoint)
	if err != nil {
		return err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode native request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create native request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
		return fmt.Errorf("native API returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode native response: %w", err)
	}
	return nil
}

func endpointURL(baseURL, endpoint string) (string, error) {
	if err := connectors.ValidateLocalBaseURL(baseURL); err != nil {
		return "", err
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", errors.New("connector base URL must be an absolute local HTTP or HTTPS URL")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + endpoint
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

// requestJSON sends JSON through a connector profile's resolved endpoint binding.
func requestJSON(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	binding connectors.NativeBinding,
	input any,
	output any,
) error {
	target, err := connectors.ResolveBindingURL(baseURL, binding)
	if err != nil {
		return err
	}

	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("encode native request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, binding.Method, target, body)
	if err != nil {
		return fmt.Errorf("create native request: %w", err)
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
		return fmt.Errorf(
			"native API returned HTTP %d: %s",
			response.StatusCode, strings.TrimSpace(string(message)),
		)
	}

	if output == nil {
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode native response: %w", err)
	}
	return nil
}
