package connectors

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ModelResource is connector-neutral, read-only information about a model
// exposed by a connector's inventory API. It does not imply that the model is
// stored in a Romy-managed model store or that Romy can install/delete it.
type ModelResource struct {
	ID             string
	Name           string
	SizeBytes      int64
	ParameterCount int64
}

// ModelInventoryAdapter is an optional connector capability. It is separate
// from providers.Adapter, whose contract includes model lifecycle mutations.
type ModelInventoryAdapter interface {
	ListModelResources(context.Context, Instance, Operation) ([]ModelResource, error)
}

// ListModelResources executes the connector's declared native/translated
// resource.models.list operation through its read-only inventory capability.
func (r *ExecutionRegistry) ListModelResources(ctx context.Context, instance Instance) ([]ModelResource, error) {
	if r == nil || r.definitions == nil || r.endpoints == nil {
		return nil, errors.New("connector execution registry is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("connector inventory context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	instance.ID = strings.TrimSpace(instance.ID)
	instance.TypeID = strings.ToLower(strings.TrimSpace(instance.TypeID))
	instance.BaseURL = strings.TrimSpace(instance.BaseURL)
	if instance.ID == "" {
		return nil, errors.New("connector instance id is required")
	}
	if instance.TypeID == "" {
		return nil, errors.New("connector instance type id is required")
	}
	if err := validateInstanceBaseURL(instance.BaseURL); err != nil {
		return nil, err
	}

	operation, err := r.endpoints.Resolve(instance.TypeID, "resource.models.list")
	if err != nil {
		return nil, err
	}
	adapter, ok := r.adapters[instance.TypeID]
	if !ok {
		return nil, fmt.Errorf("connector %q has no executable adapter installed", instance.TypeID)
	}
	inventory, ok := adapter.(ModelInventoryAdapter)
	if !ok {
		return nil, fmt.Errorf("connector %q has no read-only model inventory adapter", instance.TypeID)
	}
	resources, err := inventory.ListModelResources(ctx, instance, operation)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	out := make([]ModelResource, 0, len(resources))
	for _, resource := range resources {
		resource.ID = strings.TrimSpace(resource.ID)
		resource.Name = strings.TrimSpace(resource.Name)
		if resource.ID == "" {
			return nil, fmt.Errorf("connector %q returned a model resource without an id", instance.TypeID)
		}
		if resource.Name == "" {
			resource.Name = resource.ID
		}
		if resource.SizeBytes < 0 || resource.ParameterCount < 0 {
			return nil, fmt.Errorf("connector %q returned negative model metadata for %q", instance.TypeID, resource.ID)
		}
		out = append(out, resource)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out, nil
}
