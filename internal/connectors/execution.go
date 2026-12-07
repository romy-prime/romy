package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"net"
	"sort"
	"strings"
)

// Instance is the minimum endpoint information an adapter needs to execute a
// connector operation. Core resolves and authorizes configured instances before
// passing one to an ExecutionRegistry.
type Instance struct {
	ID      string
	TypeID  string
	BaseURL string
}

// Adapter owns native request/response translation for one connector type.
// It is deliberately separate from providers.Adapter: connectors need not
// implement model installation, deletion, or process lifecycle operations.
type Adapter interface {
	TypeID() string
	Execute(context.Context, Instance, Operation, json.RawMessage) (json.RawMessage, error)
}

// ExecutionRegistry resolves a connector definition and dispatches an
// operation to the matching native adapter. It does not resolve configured
// instances, authorize callers, or change process/model ownership.
type ExecutionRegistry struct {
	definitions *Registry
	adapters    map[string]Adapter
}

// NewExecutionRegistry binds executable adapters to the immutable definition
// registry. An adapter may implement only a subset of a connector's declared
// operations; unsupported execution is reported at dispatch time.
func NewExecutionRegistry(definitions *Registry, adapters ...Adapter) (*ExecutionRegistry, error) {
	if definitions == nil {
		return nil, errors.New("connector definition registry is required")
	}
	registry := &ExecutionRegistry{
		definitions: definitions,
		adapters:    make(map[string]Adapter, len(adapters)),
	}
	for _, adapter := range adapters {
		if adapter == nil {
			return nil, errors.New("connector adapter cannot be nil")
		}
		typeID := strings.ToLower(strings.TrimSpace(adapter.TypeID()))
		if typeID == "" {
			return nil, errors.New("connector adapter type id is required")
		}
		if _, exists := registry.adapters[typeID]; exists {
			return nil, fmt.Errorf("connector adapter %q is registered more than once", typeID)
		}
		if _, exists := definitions.Get(typeID); !exists {
			return nil, fmt.Errorf("connector adapter %q has no registered definition", typeID)
		}
		registry.adapters[typeID] = adapter
	}
	return registry, nil
}

// Execute dispatches a declared native or translated operation. Conditional
// operations are intentionally blocked until Core supplies instance-specific
// verification; declaration alone is not proof that the operation is usable.
func (r *ExecutionRegistry) Execute(
	ctx context.Context,
	instance Instance,
	operationID string,
	input json.RawMessage,
) (json.RawMessage, error) {
	if r == nil || r.definitions == nil {
		return nil, errors.New("connector execution registry is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("connector operation context is required")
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

	definition, ok := r.definitions.Get(instance.TypeID)
	if !ok {
		return nil, fmt.Errorf("connector type %q is not registered", instance.TypeID)
	}
	var operation Operation
	found := false
	for _, candidate := range definition.Operations {
		if candidate.ID == strings.TrimSpace(operationID) {
			operation = candidate
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("operation %q is not declared by connector %q", operationID, instance.TypeID)
	}
	switch operation.Support {
	case SupportUnsupported:
		return nil, fmt.Errorf("connector %q does not support operation %q", instance.TypeID, operation.ID)
	case SupportConditional:
		return nil, fmt.Errorf("operation %q requires instance-specific capability verification", operation.ID)
	case SupportNative, SupportTranslated:
		// Dispatch below.
	default:
		return nil, fmt.Errorf("operation %q has invalid support declaration %q", operation.ID, operation.Support)
	}

	adapter, ok := r.adapters[instance.TypeID]
	if !ok {
		return nil, fmt.Errorf("connector %q has no executable adapter installed", instance.TypeID)
	}
	if !json.Valid(input) && len(input) != 0 {
		return nil, errors.New("connector operation input must be valid JSON")
	}
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}

	output, err := adapter.Execute(ctx, instance, operation, append(json.RawMessage(nil), input...))
	if err != nil {
		return nil, err
	}
	if !json.Valid(output) {
		return nil, fmt.Errorf("connector %q returned an invalid JSON response for %q", instance.TypeID, operation.ID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(json.RawMessage(nil), output...), nil
}

// HasAdapter reports whether an executable adapter is registered for a
// connector type. It does not imply that every declared operation is implemented.
func (r *ExecutionRegistry) HasAdapter(typeID string) bool {
	if r == nil {
		return false
	}
	_, ok := r.adapters[strings.ToLower(strings.TrimSpace(typeID))]
	return ok
}

// TypeIDs returns the connector types for which executable adapters are
// installed. It does not imply that every declared operation is implemented.
func (r *ExecutionRegistry) TypeIDs() []string {
	if r == nil {
		return []string{}
	}
	out := make([]string, 0, len(r.adapters))
	for typeID := range r.adapters {
		out = append(out, typeID)
	}
	sort.Strings(out)
	return out
}

// ValidateLocalBaseURL validates a local service endpoint. Remote URLs belong
// to acquisition/source adapters, never to local inference or tool execution.
func ValidateLocalBaseURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("local connector base URL must be an absolute HTTP or HTTPS URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("local connector base URL cannot contain credentials, a query or a fragment")
	}
	host := strings.Trim(parsed.Hostname(), "[]")
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return errors.New("connector service endpoints must be local loopback addresses; remote URLs are reserved for model and software acquisition")
		}
	}
	return nil
}

func validateInstanceBaseURL(raw string) error {
	return ValidateLocalBaseURL(raw)
}
