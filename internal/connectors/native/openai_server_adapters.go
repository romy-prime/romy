package native

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"romy/internal/connectors"
)

// VLLM implements Romy's typed connector contract for a Romy-owned vLLM
// OpenAI-compatible serving instance (scope resource I5).
type VLLM struct {
	HTTPClient *http.Client
}

func (VLLM) TypeID() string { return "vllm" }

func (a VLLM) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).Execute(ctx, instance, operation, input)
}

func (a VLLM) ExecuteStream(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage, emit connectors.StreamCallback) error {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).ExecuteStream(ctx, instance, operation, input, emit)
}

func (a VLLM) CheckHealth(ctx context.Context, instance connectors.Instance, operation connectors.Operation) (connectors.HealthCheckResult, error) {
	return checkSimpleHTTPHealth(ctx, clientOrDefault(a.HTTPClient), "vLLM", instance.BaseURL, operation)
}

func (a VLLM) ListModelResources(ctx context.Context, instance connectors.Instance, operation connectors.Operation) ([]connectors.ModelResource, error) {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).ListModelResources(ctx, instance, operation)
}

// SGLang implements Romy's typed connector contract for a Romy-owned SGLang
// serving instance (scope resource I6).
type SGLang struct {
	HTTPClient *http.Client
}

func (SGLang) TypeID() string { return "sglang" }

func (a SGLang) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).Execute(ctx, instance, operation, input)
}

func (a SGLang) ExecuteStream(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage, emit connectors.StreamCallback) error {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).ExecuteStream(ctx, instance, operation, input, emit)
}

func (a SGLang) CheckHealth(ctx context.Context, instance connectors.Instance, operation connectors.Operation) (connectors.HealthCheckResult, error) {
	return checkSimpleHTTPHealth(ctx, clientOrDefault(a.HTTPClient), "SGLang", instance.BaseURL, operation)
}

func (a SGLang) ListModelResources(ctx context.Context, instance connectors.Instance, operation connectors.Operation) ([]connectors.ModelResource, error) {
	return (LlamaCPP{HTTPClient: a.HTTPClient}).ListModelResources(ctx, instance, operation)
}

// checkSimpleHTTPHealth probes a standard GET /health endpoint (200 = ready,
// 503 = loading/starting) without inventing unsupported lifecycle semantics.
func checkSimpleHTTPHealth(
	ctx context.Context,
	client *http.Client,
	label string,
	baseURL string,
	operation connectors.Operation,
) (connectors.HealthCheckResult, error) {
	if len(operation.Bindings) != 1 {
		return connectors.HealthCheckResult{}, fmt.Errorf("%s health check requires one resolved endpoint binding", label)
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return connectors.HealthCheckResult{}, fmt.Errorf("%s health check has an unsupported endpoint binding", label)
	}
	evidence := binding.Method + " " + binding.Path
	statusCode, body, err := requestRaw(ctx, client, baseURL, binding)
	if err != nil {
		if ctx.Err() != nil {
			return connectors.HealthCheckResult{}, ctx.Err()
		}
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityUnreachable,
			Readiness:    connectors.ReadinessUnavailable,
			Evidence:     evidence,
			Detail:       err.Error(),
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: err.Error()},
			},
		}, nil
	}
	if statusCode == http.StatusOK {
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessReady,
			Evidence:     evidence,
			Detail:       fmt.Sprintf("%s health OK", label),
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedVerified, Evidence: evidence, Detail: "HTTP 200"},
			},
		}, nil
	}
	if statusCode == http.StatusServiceUnavailable {
		detail := formatHTTPStatusDetail(statusCode, body)
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityReachable,
			Readiness:    connectors.ReadinessLoading,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedVerified, Evidence: evidence, Detail: detail},
			},
		}, nil
	}
	detail := formatHTTPStatusDetail(statusCode, body)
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
