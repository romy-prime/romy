package app

import (
	"context"
	"fmt"
	"strings"

	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/providers"
)

// listConnectorModels adapts a connector's read-only inventory into the
// existing provider-neutral model catalogue input. It does not grant provider
// lifecycle methods to connector-only backends.
func (s *Service) listConnectorModels(ctx context.Context, backend config.Backend) ([]providers.ModelArtifact, error) {
	if err := requireManagedBackend(s.Config.Snapshot(), backend.ID); err != nil {
		return nil, err
	}
	if s.ConnectorExecution == nil {
		return nil, fmt.Errorf("provider %q has no installed adapter or connector inventory capability", backend.Provider)
	}
	resources, err := s.ConnectorExecution.ListModelResources(ctx, connectors.Instance{
		ID:      backend.ID,
		TypeID:  backend.Provider,
		BaseURL: backend.BaseURL,
	})
	if err != nil {
		return nil, err
	}
	s.recordVerifiedCapability(backend, "resource.models.list")
	artifacts := make([]providers.ModelArtifact, 0, len(resources))
	for _, resource := range resources {
		name := strings.TrimSpace(resource.Name)
		modelID := strings.TrimSpace(resource.ID)
		if name == "" {
			name = modelID
		}
		details := providers.ModelDetails{}
		if resource.ParameterCount > 0 {
			details.ParameterSize = formatParameterSize(resource.ParameterCount)
		}
		artifacts = append(artifacts, providers.ModelArtifact{
			Name:    name,
			Model:   modelID,
			Size:    resource.SizeBytes,
			Details: details,
		})
	}
	return artifacts, nil
}

func formatParameterSize(count int64) string {
	switch {
	case count >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(count)/1_000_000_000)
	case count >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(count)/1_000_000)
	case count >= 1_000:
		return fmt.Sprintf("%.1fK", float64(count)/1_000)
	default:
		return fmt.Sprintf("%d", count)
	}
}
