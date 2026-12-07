package connectors

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
)

// EndpointRegistry resolves native endpoint bindings from connector definitions.
// It does not authorize callers or grant lifecycle ownership.
type EndpointRegistry struct {
	definitions        *Registry
	requestTransforms  map[string]payloadTransform
	responseTransforms map[string]payloadTransform
}

func NewEndpointRegistry(definitions *Registry) (*EndpointRegistry, error) {
	if definitions == nil {
		return nil, errors.New("connector definition registry is required")
	}
	return &EndpointRegistry{
		definitions:        definitions,
		requestTransforms:  builtinRequestTransforms(),
		responseTransforms: builtinResponseTransforms(),
	}, nil
}

// Resolve returns the declared operation and its single unambiguous binding.
// Conditional operations remain blocked until instance-specific verification.
func (r *EndpointRegistry) Resolve(connectorID, operationID string) (Operation, error) {
	if r == nil || r.definitions == nil {
		return Operation{}, errors.New("connector endpoint registry is not initialized")
	}

	connectorID = strings.ToLower(strings.TrimSpace(connectorID))
	operationID = strings.TrimSpace(operationID)
	if connectorID == "" || operationID == "" {
		return Operation{}, errors.New("connector type and operation ids are required")
	}

	definition, ok := r.definitions.Get(connectorID)
	if !ok {
		return Operation{}, fmt.Errorf("connector type %q is not registered", connectorID)
	}

	for _, operation := range definition.Operations {
		if operation.ID != operationID {
			continue
		}
		switch operation.Support {
		case SupportNative, SupportTranslated:
		case SupportConditional:
			return Operation{}, fmt.Errorf(
				"operation %q requires instance-specific capability verification",
				operation.ID,
			)
		case SupportUnsupported:
			return Operation{}, fmt.Errorf(
				"connector %q does not support operation %q",
				connectorID, operation.ID,
			)
		default:
			return Operation{}, fmt.Errorf(
				"operation %q has invalid support declaration %q",
				operation.ID, operation.Support,
			)
		}
		if len(operation.Bindings) != 1 {
			return Operation{}, fmt.Errorf(
				"operation %q must have exactly one endpoint binding; found %d",
				operation.ID, len(operation.Bindings),
			)
		}
		return operation, nil
	}

	return Operation{}, fmt.Errorf(
		"operation %q is not declared by connector %q",
		operationID, connectorID,
	)
}

// ResolveBindingURL combines a configured local service URL with a profile
// binding. The binding supplies the path and HTTP method; callers do not.
func ResolveBindingURL(baseURL string, binding NativeBinding) (string, error) {
	if err := ValidateLocalBaseURL(baseURL); err != nil {
		return "", err
	}

	switch binding.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
	default:
		return "", fmt.Errorf("unsupported endpoint HTTP method %q", binding.Method)
	}

	if binding.Path == "" ||
		!strings.HasPrefix(binding.Path, "/") ||
		strings.HasPrefix(binding.Path, "//") ||
		strings.ContainsAny(binding.Path, "?#\\") {
		return "", errors.New("endpoint path must be an absolute path without query or fragment")
	}
	for _, segment := range strings.Split(binding.Path, "/") {
		if segment == "." || segment == ".." {
			return "", errors.New("endpoint path cannot contain traversal segments")
		}
	}

	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", errors.New("connector base URL must be an absolute local HTTP or HTTPS URL")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + binding.Path
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

var builtinEndpointOnce sync.Once
var builtinEndpoint *EndpointRegistry

// BuiltinEndpointRegistry returns the shared immutable resolver for built-in
// connector profiles.
func BuiltinEndpointRegistry() *EndpointRegistry {
	builtinEndpointOnce.Do(func() {
		registry, err := NewEndpointRegistry(BuiltinRegistry())
		if err != nil {
			panic(fmt.Errorf("initialize built-in endpoint registry: %w", err))
		}
		builtinEndpoint = registry
	})
	return builtinEndpoint
}
