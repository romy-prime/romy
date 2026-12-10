package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	HealthOperationID  = "connector.health"
	VersionOperationID = "connector.version"
)

// HealthCheckResult is the normalized result of a safe, read-only connector
// connectivity/health check. Unreachable endpoints produce a valid result with
// ConnectivityUnreachable rather than discarding the observation.
type HealthCheckResult struct {
	Connectivity ConnectivityState       `json:"connectivity"`
	Readiness    ReadinessState          `json:"readiness,omitempty"`
	Version      string                  `json:"version,omitempty"`
	Evidence     string                  `json:"evidence,omitempty"`
	Detail       string                  `json:"detail,omitempty"`
	Capabilities []CapabilityObservation `json:"capabilities,omitempty"`
}

// HealthCheckAdapter is an optional connector capability for safe, read-only
// connectivity, readiness, and version observation without taking lifecycle
// ownership.
type HealthCheckAdapter interface {
	CheckHealth(context.Context, Instance, Operation) (HealthCheckResult, error)
}

// CheckHealth executes a safe, read-only health/connectivity check through the
// connector's resolved native binding. For connectors where connector.health is
// conditional (for example Ollama, whose /api/version proves connectivity but
// not dedicated readiness), CheckHealth resolves the native connector.version
// binding while keeping EndpointRegistry.Resolve strict for normal execution.
func (r *ExecutionRegistry) CheckHealth(ctx context.Context, instance Instance) (HealthCheckResult, error) {
	if r == nil || r.definitions == nil || r.endpoints == nil {
		return HealthCheckResult{}, errors.New("connector execution registry is not initialized")
	}
	if ctx == nil {
		return HealthCheckResult{}, errors.New("connector health check context is required")
	}
	if err := ctx.Err(); err != nil {
		return HealthCheckResult{}, err
	}

	instance.ID = strings.TrimSpace(instance.ID)
	instance.TypeID = strings.ToLower(strings.TrimSpace(instance.TypeID))
	instance.BaseURL = strings.TrimSpace(instance.BaseURL)
	if instance.ID == "" {
		return HealthCheckResult{}, errors.New("connector instance id is required")
	}
	if instance.TypeID == "" {
		return HealthCheckResult{}, errors.New("connector instance type id is required")
	}
	if err := validateInstanceBaseURL(instance.BaseURL); err != nil {
		return HealthCheckResult{}, err
	}

	operation, err := r.resolveHealthProbeOperation(instance.TypeID)
	if err != nil {
		return HealthCheckResult{}, err
	}

	adapter, ok := r.adapters[instance.TypeID]
	if !ok {
		return HealthCheckResult{}, fmt.Errorf("connector %q has no executable adapter installed", instance.TypeID)
	}
	healthAdapter, ok := adapter.(HealthCheckAdapter)
	if !ok {
		return HealthCheckResult{}, fmt.Errorf("connector %q has no health check adapter", instance.TypeID)
	}

	result, err := healthAdapter.CheckHealth(ctx, instance, operation)
	if err != nil {
		return HealthCheckResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return HealthCheckResult{}, err
	}
	if result.Connectivity == "" {
		result.Connectivity = ConnectivityUnknown
	}
	if result.Readiness == "" {
		result.Readiness = ReadinessUnknown
	}
	if len(result.Capabilities) > 0 {
		copied := make([]CapabilityObservation, len(result.Capabilities))
		copy(copied, result.Capabilities)
		result.Capabilities = copied
	}
	return result, nil
}

func (r *ExecutionRegistry) resolveHealthProbeOperation(typeID string) (Operation, error) {
	operation, err := r.endpoints.Resolve(typeID, HealthOperationID)
	if err == nil {
		return operation, nil
	}

	definition, ok := r.definitions.Get(typeID)
	if !ok {
		return Operation{}, err
	}
	for _, declared := range definition.Operations {
		if declared.ID == HealthOperationID && declared.Support == SupportConditional {
			if versionOp, versionErr := r.endpoints.Resolve(typeID, VersionOperationID); versionErr == nil {
				return versionOp, nil
			}
			break
		}
	}
	return Operation{}, err
}

// OperationEvidence returns a short factual evidence label (such as
// "POST /api/chat") for a resolved connector operation binding.
func (r *ExecutionRegistry) OperationEvidence(typeID, operationID string) string {
	if r == nil || r.endpoints == nil {
		return ""
	}
	operation, err := r.endpoints.Resolve(typeID, operationID)
	if err != nil || len(operation.Bindings) != 1 {
		return ""
	}
	binding := operation.Bindings[0]
	return strings.TrimSpace(binding.Method + " " + binding.Path)
}
