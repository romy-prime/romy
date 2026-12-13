package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/connectors/native"
)

// ExecuteConnectorOperation is the Core dispatch boundary for native connector
// operations. Instance lookup and authorization happen here; adapters receive
// only the resolved instance and a definition-validated operation.
func (s *Service) ExecuteConnectorOperation(
	ctx context.Context,
	backendID string,
	operationID string,
	input json.RawMessage,
) (json.RawMessage, error) {
	if s == nil {
		return nil, errors.New("Romy Core service is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("connector operation context is required")
	}
	backend, ok := s.GetBackend(backendID)
	if !ok {
		return nil, fmt.Errorf("connector instance %q not found", backendID)
	}
	if !backend.Enabled {
		return nil, fmt.Errorf("connector instance %q is disabled", backendID)
	}

	// Connector operations are permitted only for a provider runtime whose
	// complete lifecycle is owned and managed by Romy. A configured or enabled
	// endpoint is not permission to interact with an external service.
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return nil, err
	}
	if s.ConnectorExecution == nil {
		return nil, errors.New("connector execution is not configured")
	}

	output, err := s.ConnectorExecution.Execute(ctx, connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
		CPUOnly: s.isCPUOnlyBackend(backend),
	}, operationID, input)
	if err != nil {
		return nil, err
	}
	s.recordVerifiedCapability(backend, operationID)
	return output, nil
}

// CheckConnectorHealth performs a safe, read-only connectivity/version check
// for an enabled, Romy-owned managed connector instance and records the
// resulting observation in Core. Non-owned external endpoints are never probed.
func (s *Service) CheckConnectorHealth(ctx context.Context, backendID string) (connectors.InstanceObservation, error) {
	if s == nil {
		return connectors.InstanceObservation{}, errors.New("Romy Core service is not initialized")
	}
	if ctx == nil {
		return connectors.InstanceObservation{}, errors.New("connector health check context is required")
	}
	backend, ok := s.GetBackend(backendID)
	if !ok {
		return connectors.InstanceObservation{}, fmt.Errorf("connector instance %q not found", backendID)
	}
	if !backend.Enabled {
		return connectors.InstanceObservation{}, fmt.Errorf("connector instance %q is disabled", backendID)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return connectors.InstanceObservation{}, err
	}
	if s.ConnectorExecution == nil {
		return connectors.InstanceObservation{}, errors.New("connector execution is not configured")
	}

	instance := connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
	}
	result, err := s.ConnectorExecution.CheckHealth(ctx, instance)
	if err != nil {
		return connectors.InstanceObservation{}, err
	}

	now := time.Now().UTC()
	if s.ConnectorObservations == nil {
		s.ConnectorObservations = connectors.NewObservationStore()
	}
	return s.ConnectorObservations.RecordHealth(instance, result, now), nil
}

// ConnectorObservation returns the most recent runtime observation recorded by
// Core for a connector instance without performing network I/O.
func (s *Service) ConnectorObservation(backendID string) (connectors.InstanceObservation, bool) {
	if s == nil || s.ConnectorObservations == nil {
		return connectors.InstanceObservation{}, false
	}
	return s.ConnectorObservations.Get(backendID)
}

// DiscoverLocalConnectors performs strictly passive local metadata observation
// (active loopback listener ports and PATH binaries) without sending any HTTP
// requests to external services, annotating matches against Romy's own config.
func (s *Service) DiscoverLocalConnectors(opts connectors.DiscoverOptions) []connectors.PassiveLocalObservation {
	found := connectors.ObserveLocalPassive(opts)
	if s == nil {
		return found
	}

	backends := s.Backends()
	for i := range found {
		if s.Ownership != nil && found[i].CandidateID != "" {
			found[i].Declined = s.Ownership.IsDeclined(found[i].CandidateID)
		}
		if found[i].Endpoint == "" {
			continue
		}
		discoveredURL := normalizeCompareURL(found[i].Endpoint)
		for _, b := range backends {
			if normalizeCompareURL(b.BaseURL) == discoveredURL {
				found[i].AlreadyRegistered = true
				found[i].RegisteredID = b.ID
				if s.IsManagedBackend(b.ID) {
					found[i].Ownership = "managed"
					found[i].Detail = fmt.Sprintf("Romy-managed %s runtime (%s)", b.Provider, b.Name)
				} else {
					found[i].Ownership = "external"
					found[i].Detail = fmt.Sprintf("External registration (%s); Romy does not probe or operate non-owned services", b.Name)
				}
				break
			}
		}
	}
	return found
}

func normalizeCompareURL(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(strings.ToLower(raw)), "/")
	s = strings.Replace(s, "://localhost:", "://127.0.0.1:", 1)
	s = strings.Replace(s, "://[::1]:", "://127.0.0.1:", 1)
	return s
}

func (s *Service) recordVerifiedCapability(backend config.Backend, operationID string) {
	if s == nil || s.ConnectorObservations == nil {
		return
	}
	evidence := ""
	if s.ConnectorExecution != nil {
		evidence = s.ConnectorExecution.OperationEvidence(backend.Provider, operationID)
	}
	s.ConnectorObservations.RecordCapability(connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
	}, connectors.CapabilityObservation{
		OperationID: operationID,
		State:       connectors.ObservedVerified,
		CheckedAt:   time.Now().UTC(),
		Evidence:    evidence,
	})
}

// GenerateChat executes the versioned, non-streaming text-only inference.chat
// contract and returns a connector-neutral assistant message to Core clients.
func (s *Service) GenerateChat(ctx context.Context, backendID string, request connectors.ChatRequest) (connectors.ChatResponse, error) {
	if err := request.Validate(); err != nil {
		return connectors.ChatResponse{}, err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return connectors.ChatResponse{}, fmt.Errorf("encode Romy chat request: %w", err)
	}
	output, err := s.ExecuteConnectorOperation(ctx, backendID, connectors.ChatOperationID, input)
	if err != nil {
		return connectors.ChatResponse{}, err
	}
	var response connectors.ChatResponse
	if err := json.Unmarshal(output, &response); err != nil {
		return connectors.ChatResponse{}, fmt.Errorf("decode Romy chat response: %w", err)
	}
	return response, nil
}

// GenerateText executes the versioned, non-streaming inference.generate contract
// and returns a connector-neutral response to Core clients.
func (s *Service) GenerateText(ctx context.Context, backendID string, request connectors.GenerateRequest) (connectors.GenerateResponse, error) {
	if err := request.Validate(); err != nil {
		return connectors.GenerateResponse{}, err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return connectors.GenerateResponse{}, fmt.Errorf("encode Romy generation request: %w", err)
	}
	output, err := s.ExecuteConnectorOperation(ctx, backendID, "inference.generate", input)
	if err != nil {
		return connectors.GenerateResponse{}, err
	}
	var response connectors.GenerateResponse
	if err := json.Unmarshal(output, &response); err != nil {
		return connectors.GenerateResponse{}, fmt.Errorf("decode Romy generation response: %w", err)
	}
	return response, nil
}

// GenerateImage executes the versioned media.generate v1 contract against a
// Romy-managed media connector (such as ComfyUI) and returns normalized images.
func (s *Service) GenerateImage(ctx context.Context, backendID string, request connectors.ImageGenerateRequest) (connectors.ImageGenerateResponse, error) {
	if err := request.Validate(); err != nil {
		return connectors.ImageGenerateResponse{}, err
	}
	input, err := json.Marshal(request)
	if err != nil {
		return connectors.ImageGenerateResponse{}, fmt.Errorf("encode Romy media generation request: %w", err)
	}
	output, err := s.ExecuteConnectorOperation(ctx, backendID, connectors.MediaGenerateOperationID, input)
	if err != nil {
		return connectors.ImageGenerateResponse{}, err
	}
	var response connectors.ImageGenerateResponse
	if err := json.Unmarshal(output, &response); err != nil {
		return connectors.ImageGenerateResponse{}, fmt.Errorf("decode Romy media generation response: %w", err)
	}
	return response, nil
}

// ListConnectorLoRAs lists runtime LoRA adapters on a Romy-owned llama.cpp
// connector instance. Non-owned external instances are rejected.
func (s *Service) ListConnectorLoRAs(ctx context.Context, backendID string) ([]native.LoRAAdapterState, error) {
	if s == nil {
		return nil, errors.New("Romy Core service is not initialized")
	}
	backend, ok := s.GetBackend(backendID)
	if !ok {
		return nil, fmt.Errorf("connector instance %q not found", backendID)
	}
	if !backend.Enabled {
		return nil, fmt.Errorf("connector instance %q is disabled", backendID)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(backend.Provider), "llama.cpp") {
		return nil, fmt.Errorf("runtime LoRA adapter inspection is currently supported on Romy-owned llama.cpp connectors (got %q)", backend.Provider)
	}
	return (native.LlamaCPP{}).ListLoRAs(ctx, backend.BaseURL)
}

// ApplyConnectorLoRAs hot-swaps active LoRA adapter weights on a Romy-owned
// llama.cpp connector instance without reloading the base GGUF model.
func (s *Service) ApplyConnectorLoRAs(ctx context.Context, backendID string, updates []native.LoRAAdapterState) ([]native.LoRAAdapterState, error) {
	if s == nil {
		return nil, errors.New("Romy Core service is not initialized")
	}
	backend, ok := s.GetBackend(backendID)
	if !ok {
		return nil, fmt.Errorf("connector instance %q not found", backendID)
	}
	if !backend.Enabled {
		return nil, fmt.Errorf("connector instance %q is disabled", backendID)
	}
	if err := requireManagedBackend(s.Config.Snapshot(), backendID); err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(backend.Provider), "llama.cpp") {
		return nil, fmt.Errorf("runtime LoRA hot-swap is currently supported on Romy-owned llama.cpp connectors (got %q)", backend.Provider)
	}
	return (native.LlamaCPP{}).ApplyLoRAs(ctx, backend.BaseURL, updates)
}

func (s *Service) isCPUOnlyBackend(backend config.Backend) bool {
	if strings.EqualFold(strings.TrimSpace(backend.ExecutionTarget), "cpu") {
		return true
	}
	if s == nil || s.Config == nil {
		return false
	}
	cfg := s.Config.Snapshot()
	for _, rt := range cfg.Runtime.Providers {
		if rt.BackendID == backend.ID {
			if strings.TrimSpace(rt.Environment["OLLAMA_NUM_GPU"]) == "0" {
				return true
			}
			break
		}
	}
	return false
}
