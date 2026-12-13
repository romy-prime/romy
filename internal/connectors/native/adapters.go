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
		return nil, fmt.Errorf("Ollama %s requires one resolved endpoint binding", operation.ID)
	}

	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodPost {
		return nil, fmt.Errorf("Ollama %s has an unsupported endpoint binding", operation.ID)
	}

	response, err := executeTranslatedJSONWithMutator(
		ctx, a.client(), instance.BaseURL, binding, input,
		func(raw []byte) ([]byte, error) {
			return injectOllamaRuntimeOptions(raw, instance.CPUOnly)
		},
	)
	if err != nil {
		return nil, fmt.Errorf("Ollama %s: %w", operation.ID, err)
	}
	return response, nil
}

// CheckHealth probes Ollama's native GET /api/version endpoint and translates
// it into a connectivity/version observation without claiming dedicated
// readiness.
func (a Ollama) CheckHealth(ctx context.Context, instance connectors.Instance, operation connectors.Operation) (connectors.HealthCheckResult, error) {
	if len(operation.Bindings) != 1 {
		return connectors.HealthCheckResult{}, fmt.Errorf("Ollama health check requires one resolved endpoint binding")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return connectors.HealthCheckResult{}, fmt.Errorf("Ollama health check has an unsupported endpoint binding")
	}

	evidence := strings.TrimSpace(binding.Method + " " + binding.Path)
	unreachable := func(detail string) connectors.HealthCheckResult {
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityUnreachable,
			Readiness:    connectors.ReadinessUnavailable,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.VersionOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: detail},
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: detail},
			},
		}
	}

	statusCode, body, err := requestRaw(ctx, a.client(), instance.BaseURL, binding)
	if err != nil {
		if ctx.Err() != nil {
			return connectors.HealthCheckResult{}, ctx.Err()
		}
		return unreachable(err.Error()), nil
	}
	if statusCode < 200 || statusCode >= 300 {
		detail := formatHTTPStatusDetail(statusCode, body)
		return unreachable(detail), nil
	}

	normalized, err := connectors.BuiltinEndpointRegistry().TransformResponse(
		connectors.NativeBinding{ResponseTransform: connectors.TransformVersionAsConnectivity},
		json.RawMessage(body),
	)
	if err != nil {
		detail := fmt.Sprintf("invalid version response: %v", err)
		return unreachable(detail), nil
	}

	var result connectors.HealthCheckResult
	if err := json.Unmarshal(normalized, &result); err != nil {
		detail := fmt.Sprintf("decode normalized health response: %v", err)
		return unreachable(detail), nil
	}
	result.Evidence = evidence
	healthEvidence := evidence + " (" + connectors.TransformVersionAsConnectivity + ")"
	result.Capabilities = []connectors.CapabilityObservation{
		{
			OperationID: connectors.VersionOperationID,
			State:       connectors.ObservedVerified,
			Evidence:    evidence,
			Detail:      "version " + result.Version,
		},
		{
			OperationID: connectors.HealthOperationID,
			State:       connectors.ObservedDetected,
			Evidence:    healthEvidence,
			Detail:      result.Detail,
		},
	}
	return result, nil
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
	return executeTranslatedJSONWithMutator(ctx, client, baseURL, binding, input, nil)
}

func executeTranslatedJSONWithMutator(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	binding connectors.NativeBinding,
	input json.RawMessage,
	mutate func([]byte) ([]byte, error),
) (json.RawMessage, error) {
	registry := connectors.BuiltinEndpointRegistry()

	nativeRequest, err := registry.TransformRequest(binding, input)
	if err != nil {
		return nil, fmt.Errorf("translate common request: %w", err)
	}
	if mutate != nil {
		mutated, mErr := mutate(nativeRequest)
		if mErr != nil {
			return nil, fmt.Errorf("apply adapter request options: %w", mErr)
		}
		nativeRequest = mutated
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
		return nil, fmt.Errorf("llama.cpp %s requires one resolved endpoint binding", operation.ID)
	}

	binding := operation.Bindings[0]
	if binding.Protocol != "openai-compatible" || binding.Method != http.MethodPost {
		return nil, fmt.Errorf("llama.cpp %s has an unsupported endpoint binding", operation.ID)
	}

	response, err := executeTranslatedJSON(
		ctx, a.client(), instance.BaseURL, binding, input,
	)
	if err != nil {
		return nil, fmt.Errorf("llama.cpp %s: %w", operation.ID, err)
	}
	return response, nil
}

// CheckHealth probes llama.cpp's native GET /health endpoint. HTTP 200 with
// status "ok" verifies readiness; HTTP 503 indicates the endpoint is reachable
// while loading a model.
func (a LlamaCPP) CheckHealth(ctx context.Context, instance connectors.Instance, operation connectors.Operation) (connectors.HealthCheckResult, error) {
	if len(operation.Bindings) != 1 {
		return connectors.HealthCheckResult{}, fmt.Errorf("llama.cpp health check requires one resolved endpoint binding")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return connectors.HealthCheckResult{}, fmt.Errorf("llama.cpp health check has an unsupported endpoint binding")
	}

	evidence := strings.TrimSpace(binding.Method + " " + binding.Path)
	unreachable := func(detail string) connectors.HealthCheckResult {
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityUnreachable,
			Readiness:    connectors.ReadinessUnavailable,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: detail},
			},
		}
	}

	statusCode, body, err := requestRaw(ctx, a.client(), instance.BaseURL, binding)
	if err != nil {
		if ctx.Err() != nil {
			return connectors.HealthCheckResult{}, ctx.Err()
		}
		return unreachable(err.Error()), nil
	}

	if statusCode == http.StatusServiceUnavailable {
		detail := extractLlamaHealthError(statusCode, body)
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessLoading,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedDetected, Evidence: evidence, Detail: detail},
			},
		}, nil
	}
	if statusCode < 200 || statusCode >= 300 {
		return unreachable(formatHTTPStatusDetail(statusCode, body)), nil
	}

	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return unreachable(fmt.Sprintf("decode native health response: %v", err)), nil
	}
	status := strings.TrimSpace(payload.Status)
	switch strings.ToLower(status) {
	case "ok":
		detail := "status=" + status
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessReady,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedVerified, Evidence: evidence, Detail: detail},
			},
		}, nil
	case "loading", "loading model":
		detail := "status=" + status
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessLoading,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedDetected, Evidence: evidence, Detail: detail},
			},
		}, nil
	default:
		detail := fmt.Sprintf("unexpected health status %q", status)
		if status == "" {
			detail = "health response omitted status"
		}
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessUnavailable,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: detail},
			},
		}, nil
	}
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

// Builtins returns the built-in executable connector adapters.
func Builtins() []connectors.Adapter {
	return []connectors.Adapter{Ollama{}, LlamaCPP{}, ComfyUI{}, VLLM{}, SGLang{}}
}

func clientOrDefault(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: 10 * time.Minute}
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

func requestRaw(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	binding connectors.NativeBinding,
) (int, []byte, error) {
	target, err := connectors.ResolveBindingURL(baseURL, binding)
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, binding.Method, target, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("create native request: %w", err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("send native request: %w", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBytes))
	if err != nil {
		return response.StatusCode, nil, fmt.Errorf("read native response: %w", err)
	}
	return response.StatusCode, body, nil
}

func formatHTTPStatusDetail(statusCode int, body []byte) string {
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Sprintf("native API returned HTTP %d", statusCode)
	}
	return fmt.Sprintf("native API returned HTTP %d: %s", statusCode, msg)
}

func extractLlamaHealthError(statusCode int, body []byte) string {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil && strings.TrimSpace(envelope.Error.Message) != "" {
		return fmt.Sprintf("HTTP %d: %s", statusCode, strings.TrimSpace(envelope.Error.Message))
	}
	return formatHTTPStatusDetail(statusCode, body)
}
