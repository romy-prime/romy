package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"romy/internal/connectors"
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

	return s.ConnectorExecution.Execute(ctx, connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
	}, operationID, input)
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
