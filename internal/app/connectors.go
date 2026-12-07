package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"romy/internal/connectors"
	"romy/internal/config"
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

	// Backends are local execution targets. Process ownership is independent:
	// a locally running package-managed service may be used without Romy
	// acquiring authority to start, stop or mutate its lifecycle.
	if err := config.ValidateLocalBackendURL(backend.BaseURL); err != nil {
		return nil, fmt.Errorf("backend %q is not a local execution target: %w", backend.ID, err)
	}
	if s.ConnectorExecution == nil {
		return nil, errors.New("connector execution is not configured")
	}

	return s.ConnectorExecution.Execute(ctx, connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
	}, operationID, input)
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
