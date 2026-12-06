// Package routing defines the constrained, provider-neutral task-routing
// contract used by Romy's internal small-model dispatcher.
package routing

import "time"

type ModelCandidate struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SizeBytes     int64  `json:"size_bytes"`
	ParameterSize string `json:"parameter_size,omitempty"`
	Format        string `json:"format,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
	Family        string `json:"family,omitempty"`
}

type EndpointCandidate struct {
	BackendID         string           `json:"backend_id"`
	Name              string           `json:"name"`
	Provider          string           `json:"provider"`
	Reachable         bool             `json:"reachable"`
	Error             string           `json:"error,omitempty"`
	ExecutionTarget   string           `json:"execution_target"`
	TargetVerified    bool             `json:"target_verified"`
	RuntimeManagement string           `json:"runtime_management,omitempty"`
	RuntimeState      string           `json:"runtime_state,omitempty"`
	RuntimeHint       string           `json:"runtime_hint,omitempty"`
	RunningModels     int              `json:"running_models"`
	RunningVRAMBytes  int64            `json:"running_vram_bytes"`
	StoreID           string           `json:"store_id,omitempty"`
	Modalities        []string         `json:"modalities"`
	Models            []ModelCandidate `json:"models"`
}

type Capability struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Modalities  []string `json:"modalities"`
}

type Step struct {
	CapabilityID string `json:"capability_id"`
	BackendID    string `json:"backend_id"`
	Model        string `json:"model"`
	Purpose      string `json:"purpose,omitempty"`
	Rationale    string `json:"rationale,omitempty"`
}

type Proposal struct {
	Intent              string   `json:"intent"`
	Summary             string   `json:"summary"`
	Steps               []Step   `json:"steps"`
	MissingIntegrations []string `json:"missing_integrations,omitempty"`
	Clarification       string   `json:"clarification,omitempty"`
	Confidence          float64  `json:"confidence"`
}

type Plan struct {
	Task                string              `json:"task"`
	Intent              string              `json:"intent,omitempty"`
	Summary             string              `json:"summary,omitempty"`
	Steps               []Step              `json:"steps"`
	Feasible            bool                `json:"feasible"`
	ReadyToExecute      bool                `json:"ready_to_execute"`
	RequiresApproval    bool                `json:"requires_approval"`
	MissingIntegrations []string            `json:"missing_integrations,omitempty"`
	Clarification       string              `json:"clarification,omitempty"`
	Confidence          float64             `json:"confidence"`
	ValidationErrors    []string            `json:"validation_errors,omitempty"`
	Warnings            []string            `json:"warnings,omitempty"`
	DispatcherBackendID string              `json:"dispatcher_backend_id"`
	DispatcherModel     string              `json:"dispatcher_model"`
	Candidates          []EndpointCandidate `json:"candidates"`
	PlannedAt           time.Time           `json:"planned_at"`
}
