package connectors

import (
	"strings"
	"sync"
	"time"
)

// ConnectivityState represents the observed network reachability of a
// configured connector instance. It is separate from lifecycle ownership.
type ConnectivityState string

const (
	ConnectivityUnknown     ConnectivityState = "unknown"
	ConnectivityReachable   ConnectivityState = "reachable"
	ConnectivityUnreachable ConnectivityState = "unreachable"
)

// ReadinessState distinguishes confirmed service readiness from basic API
// reachability (for example, llama.cpp loading a model or Ollama's version
// endpoint not being a dedicated readiness check).
type ReadinessState string

const (
	ReadinessUnknown     ReadinessState = "unknown"
	ReadinessReady       ReadinessState = "ready"
	ReadinessLoading     ReadinessState = "loading"
	ReadinessNotReported ReadinessState = "not_reported"
	ReadinessUnavailable ReadinessState = "unavailable"
)

// ObservedCapabilityState separates runtime observation from profile declaration.
type ObservedCapabilityState string

const (
	ObservedUnknown     ObservedCapabilityState = "unknown"
	ObservedDetected    ObservedCapabilityState = "detected"
	ObservedVerified    ObservedCapabilityState = "verified"
	ObservedUnavailable ObservedCapabilityState = "unavailable"
)

// CapabilityObservation records the most recent runtime evidence for one
// operation on a specific connector instance.
type CapabilityObservation struct {
	OperationID string                  `json:"operation_id"`
	State       ObservedCapabilityState `json:"observed"`
	CheckedAt   time.Time               `json:"checked_at"`
	Evidence    string                  `json:"evidence,omitempty"`
	Detail      string                  `json:"detail,omitempty"`
}

// InstanceObservation stores runtime connectivity, version and per-operation
// evidence for one configured connector instance. A failed probe changes the
// observed state without erasing declared capabilities.
type InstanceObservation struct {
	InstanceID   string                           `json:"instance_id"`
	TypeID       string                           `json:"type_id"`
	Connectivity ConnectivityState                `json:"connectivity"`
	Readiness    ReadinessState                   `json:"readiness,omitempty"`
	Version      string                           `json:"version,omitempty"`
	CheckedAt    time.Time                        `json:"checked_at,omitempty"`
	Evidence     string                           `json:"evidence,omitempty"`
	Detail       string                           `json:"detail,omitempty"`
	Capabilities map[string]CapabilityObservation `json:"capabilities,omitempty"`
}

// ObservationStore maintains ephemeral, in-memory runtime observations keyed by
// connector instance ID.
type ObservationStore struct {
	mu           sync.RWMutex
	observations map[string]InstanceObservation
}

func NewObservationStore() *ObservationStore {
	return &ObservationStore{
		observations: make(map[string]InstanceObservation),
	}
}

func (s *ObservationStore) Get(instanceID string) (InstanceObservation, bool) {
	if s == nil {
		return InstanceObservation{}, false
	}
	id := strings.TrimSpace(instanceID)
	if id == "" {
		return InstanceObservation{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	obs, ok := s.observations[id]
	if !ok {
		return InstanceObservation{}, false
	}
	return cloneInstanceObservation(obs), true
}

func (s *ObservationStore) RecordHealth(instance Instance, result HealthCheckResult, checkedAt time.Time) InstanceObservation {
	if s == nil {
		return InstanceObservation{}
	}
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	} else {
		checkedAt = checkedAt.UTC()
	}
	id := strings.TrimSpace(instance.ID)
	typeID := strings.ToLower(strings.TrimSpace(instance.TypeID))

	connectivity := result.Connectivity
	if connectivity == "" {
		connectivity = ConnectivityUnknown
	}
	readiness := result.Readiness
	if readiness == "" {
		readiness = ReadinessUnknown
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing := s.observations[id]
	caps := make(map[string]CapabilityObservation, len(existing.Capabilities)+len(result.Capabilities))
	if existing.TypeID == typeID {
		for k, v := range existing.Capabilities {
			caps[k] = v
		}
	}
	for _, capObs := range result.Capabilities {
		opID := strings.TrimSpace(capObs.OperationID)
		if opID == "" {
			continue
		}
		if capObs.State == "" {
			capObs.State = ObservedUnknown
		}
		if capObs.CheckedAt.IsZero() {
			capObs.CheckedAt = checkedAt
		} else {
			capObs.CheckedAt = capObs.CheckedAt.UTC()
		}
		capObs.OperationID = opID
		caps[opID] = capObs
	}

	updated := InstanceObservation{
		InstanceID:   id,
		TypeID:       typeID,
		Connectivity: connectivity,
		Readiness:    readiness,
		Version:      strings.TrimSpace(result.Version),
		CheckedAt:    checkedAt,
		Evidence:     strings.TrimSpace(result.Evidence),
		Detail:       strings.TrimSpace(result.Detail),
		Capabilities: caps,
	}
	if connectivity == ConnectivityUnreachable {
		updated.Version = ""
	}
	s.observations[id] = updated
	return cloneInstanceObservation(updated)
}

func (s *ObservationStore) RecordCapability(instance Instance, obs CapabilityObservation) InstanceObservation {
	if s == nil {
		return InstanceObservation{}
	}
	id := strings.TrimSpace(instance.ID)
	typeID := strings.ToLower(strings.TrimSpace(instance.TypeID))
	opID := strings.TrimSpace(obs.OperationID)
	if id == "" || opID == "" {
		return InstanceObservation{}
	}
	if obs.CheckedAt.IsZero() {
		obs.CheckedAt = time.Now().UTC()
	} else {
		obs.CheckedAt = obs.CheckedAt.UTC()
	}
	if obs.State == "" {
		obs.State = ObservedUnknown
	}
	obs.OperationID = opID

	s.mu.Lock()
	defer s.mu.Unlock()

	current, exists := s.observations[id]
	if !exists || current.TypeID != typeID {
		current = InstanceObservation{
			InstanceID:   id,
			TypeID:       typeID,
			Connectivity: ConnectivityUnknown,
			Capabilities: make(map[string]CapabilityObservation),
		}
	} else if current.Capabilities == nil {
		current.Capabilities = make(map[string]CapabilityObservation)
	}

	current.Capabilities[opID] = obs
	if obs.State == ObservedVerified {
		current.Connectivity = ConnectivityReachable
		if obs.CheckedAt.After(current.CheckedAt) {
			current.CheckedAt = obs.CheckedAt
		}
	}
	s.observations[id] = current
	return cloneInstanceObservation(current)
}

func (s *ObservationStore) Clear(instanceID string) {
	if s == nil {
		return
	}
	id := strings.TrimSpace(instanceID)
	if id == "" {
		return
	}
	s.mu.Lock()
	delete(s.observations, id)
	s.mu.Unlock()
}

func cloneInstanceObservation(in InstanceObservation) InstanceObservation {
	out := in
	if in.Capabilities != nil {
		out.Capabilities = make(map[string]CapabilityObservation, len(in.Capabilities))
		for k, v := range in.Capabilities {
			out.Capabilities[k] = v
		}
	}
	return out
}
