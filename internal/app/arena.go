package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"romy/internal/advisor"
	"romy/internal/capabilities"
	"romy/internal/config"
	"romy/internal/hardware"
	"romy/internal/modelcatalog"
	"romy/internal/providers"
	"romy/internal/runtimes"
)

const arenaSnapshotSchemaVersion = 1
const arenaScorecardSchemaVersion = 1

type ArenaHiveStatus struct {
	GPUCount             int      `json:"gpu_count"`
	DiscreteGPUCount     int      `json:"discrete_gpu_count"`
	WorkingPipeCount     int      `json:"working_pipe_count"`
	ManagedPipeCount     int      `json:"managed_pipe_count"`
	EnabledPipeCount     int      `json:"enabled_pipe_count"`
	StoppedPipeCount     int      `json:"stopped_pipe_count"`
	FailedPipeCount      int      `json:"failed_pipe_count"`
	InstalledModelCopies int      `json:"installed_model_copies"`
	InventoryErrors      int      `json:"inventory_errors"`
	CanBenchmark         bool     `json:"can_benchmark"`
	Blockers             []string `json:"blockers"`
}

type ArenaBackendStatus struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Provider            string `json:"provider"`
	Enabled             bool   `json:"enabled"`
	Managed             bool   `json:"managed"`
	ExecutionTarget     string `json:"execution_target"`
	TargetVerified      bool   `json:"target_verified"`
	ComputeTag          string `json:"compute_tag,omitempty"`
	State               string `json:"state"`
	RuntimeVersion      string `json:"runtime_version,omitempty"`
	RuntimeConnectivity string `json:"runtime_connectivity,omitempty"`
	RuntimeReadiness    string `json:"runtime_readiness,omitempty"`
}

type ArenaCandidate struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	BackendID     string `json:"backend_id"`
	BackendName   string `json:"backend_name"`
	ModelID       string `json:"model_id"`
	ArtifactID    string `json:"artifact_id"`
	ArtifactDigest string `json:"artifact_digest,omitempty"`
	Format        string `json:"format,omitempty"`
	SizeBytes     int64  `json:"size_bytes"`
	Family        string `json:"family,omitempty"`
	ParameterSize string `json:"parameter_size,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
}

type ArenaSnapshot struct {
	SchemaVersion     int                      `json:"schema_version"`
	// HiveStatus is deliberately the first substantive field: reviewers see
	// GPUs and working pipes before model runs, rankings, or detailed inventory.
	HiveStatus        ArenaHiveStatus          `json:"hive_status"`
	SnapshotID        string                   `json:"snapshot_id"`
	Fingerprint       string                   `json:"fingerprint"`
	CapturedAt        time.Time                `json:"captured_at"`
	Hardware          hardware.Report          `json:"hardware"`
	HardwareProfile   advisor.HardwareProfile  `json:"hardware_profile"`
	Pipes             []advisor.LivePipe       `json:"pipes"`
	Backends          []ArenaBackendStatus     `json:"backends"`
	Runtime           runtimes.Snapshot        `json:"runtime"`
	Providers         []providers.Info         `json:"providers"`
	InstalledModels   modelcatalog.Snapshot    `json:"installed_models"`
	Assignments       map[string]config.Assignment `json:"assignments"`
	Candidates        []ArenaCandidate         `json:"candidates"`
	Complete          bool                     `json:"complete"`
}

type ArenaCandidateScore struct {
	CandidateID string             `json:"candidate_id"`
	Role        string             `json:"role"`
	Scores      map[string]float64 `json:"scores"`
	Overall     float64            `json:"overall"`
	Strengths   []string           `json:"strengths,omitempty"`
	Weaknesses  []string           `json:"weaknesses,omitempty"`
	Notes       string             `json:"notes,omitempty"`
}

type ArenaPrompt struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	Rubric string `json:"rubric"`
}

type ArenaRunResult struct {
	Candidate     ArenaCandidate `json:"candidate"`
	PromptID      string         `json:"prompt_id"`
	PromptName    string         `json:"prompt_name"`
	Prompt        string         `json:"prompt"`
	Rubric        string         `json:"rubric"`
	Response      string         `json:"response,omitempty"`
	ElapsedMS     int64          `json:"elapsed_ms"`
	FinishReason  string         `json:"finish_reason,omitempty"`
	Usage         map[string]int64 `json:"usage,omitempty"`
	Error         string         `json:"error,omitempty"`
	OK            bool           `json:"ok"`
}

type ArenaRun struct {
	ID         string              `json:"id"`
	Role       string              `json:"role"`
	StartedAt  time.Time           `json:"started_at"`
	FinishedAt time.Time           `json:"finished_at"`
	Candidates []ArenaCandidate    `json:"candidates"`
	Prompts    []ArenaPrompt       `json:"prompts"`
	Results    []ArenaRunResult    `json:"results"`
}

type ArenaRunReport struct {
	SchemaVersion  int            `json:"schema_version"`
	HiveStatus     ArenaHiveStatus `json:"hive_status"`
	Snapshot       ArenaSnapshot  `json:"snapshot"`
	Run            ArenaRun       `json:"run"`
	EvidenceDigest string         `json:"evidence_digest,omitempty"`
}

type ArenaStoredRun struct {
	RunID                 string    `json:"run_id"`
	SnapshotID            string    `json:"snapshot_id"`
	SnapshotFingerprint   string    `json:"snapshot_fingerprint"`
	EvidenceDigest        string    `json:"evidence_digest"`
	StoredAt              time.Time `json:"stored_at"`
	Role                  string    `json:"role"`
	CandidateIDs          []string  `json:"candidate_ids"`
	ResultCount           int       `json:"result_count"`
	Report                ArenaRunReport `json:"report"`
}

type ArenaRunEvidenceRef struct {
	RunID              string `json:"run_id"`
	EvidenceDigest     string `json:"evidence_digest"`
	SnapshotID         string `json:"snapshot_id"`
	SnapshotFingerprint string `json:"snapshot_fingerprint"`
	Role               string `json:"role"`
}

type ArenaScorecard struct {
	SchemaVersion          int                    `json:"schema_version"`
	ID                     string                 `json:"id"`
	// RunID/EvidenceDigest are retained as a single-run shorthand. Multi-role
	// reviews should use RunEvidence to bind each role to its own evidence set.
	RunID                  string                 `json:"run_id,omitempty"`
	EvidenceDigest         string                 `json:"evidence_digest,omitempty"`
	RunEvidence            []ArenaRunEvidenceRef  `json:"run_evidence,omitempty"`
	SnapshotID             string                 `json:"snapshot_id"`
	SnapshotFingerprint    string                 `json:"snapshot_fingerprint"`
	ReviewedAt             time.Time              `json:"reviewed_at"`
	Evaluator              string                 `json:"evaluator"`
	Summary                string                 `json:"summary"`
	CandidateScores        []ArenaCandidateScore  `json:"candidate_scores"`
	RecommendedAssignments map[string]string     `json:"recommended_assignments,omitempty"`
	Conditions             []string               `json:"conditions,omitempty"`
}

type ArenaReviewStatus struct {
	State          string          `json:"state"` // missing, fresh, stale, blocked
	Reason         string          `json:"reason,omitempty"`
	LatestScorecard *ArenaScorecard `json:"latest_scorecard,omitempty"`
	CurrentSnapshot ArenaSnapshot  `json:"current_snapshot"`
}

type arenaGPUIdentity struct {
	ID             string `json:"id"`
	VendorID       string `json:"vendor_id,omitempty"`
	DeviceID       string `json:"device_id,omitempty"`
	Vendor         string `json:"vendor,omitempty"`
	Driver         string `json:"driver,omitempty"`
	Role           string `json:"role"`
	RuntimeName    string `json:"runtime_name,omitempty"`
	VRAMTotalBytes uint64 `json:"vram_total_bytes,omitempty"`
}

type arenaPipeIdentity struct {
	BackendID  string   `json:"backend_id"`
	Provider   string   `json:"provider"`
	ComputeTag string   `json:"compute_tag"`
	State      string   `json:"state"`
	Managed    bool     `json:"managed"`
	Enabled    bool     `json:"enabled"`
	Models     []string `json:"models,omitempty"`
}

type arenaRuntimeIdentity struct {
	BackendID  string `json:"backend_id"`
	Provider   string `json:"provider"`
	Management string `json:"management"`
	State      string `json:"state"`
	AutoStart  bool   `json:"auto_start"`
}

type arenaHardwareRuntimeIdentity struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
}

type arenaProviderIdentity struct {
	ID           string   `json:"id"`
	Status       string   `json:"status"`
	Operations   []string `json:"operations"`
	Modalities   []string `json:"modalities"`
	ModelFormats []string `json:"model_formats,omitempty"`
}

type arenaModelIdentity struct {
	EntryID      string                 `json:"entry_id"`
	Name         string                 `json:"name"`
	Family       string                 `json:"family,omitempty"`
	Artifact     modelcatalog.Artifact  `json:"artifact"`
}

// CaptureArenaSnapshot puts the current hive status ahead of the installed-model
// inventory and the model-run evidence. It is a read-only observation.
func (s *Service) CaptureArenaSnapshot(ctx context.Context) (ArenaSnapshot, error) {
	if s == nil {
		return ArenaSnapshot{}, errors.New("Romy Core service is not initialized")
	}
	if ctx == nil {
		return ArenaSnapshot{}, errors.New("Arena snapshot context is required")
	}

	cfg := s.Config.Snapshot()
	hw := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hw)
	pipes, _ := s.collectLivePipes(ctx)
	runtimeSnapshot := s.RuntimeSnapshot()
	models := s.ModelCatalogue(ctx)

	backendByID := make(map[string]config.Backend, len(cfg.Backends))
	for _, backend := range cfg.Backends {
		backendByID[backend.ID] = backend
	}

	runtimeByID := make(map[string]runtimes.ProviderStatus, len(runtimeSnapshot.Providers))
	for _, runtime := range runtimeSnapshot.Providers {
		runtimeByID[runtime.BackendID] = runtime
	}

	backends := make([]ArenaBackendStatus, 0, len(cfg.Backends))
	working, managed, enabled, stopped, failed := 0, 0, 0, 0, 0
	for _, backend := range cfg.Backends {
		isManaged := s.IsManagedBackend(backend.ID)
		state := "external"
		if runtime, ok := runtimeByID[backend.ID]; ok {
			state = runtime.State
		} else if isManaged {
			state = "stopped"
		}
		tags := s.ComputeBackendDisplayTags(backend)
		backendStatus := ArenaBackendStatus{
			ID: backend.ID, Name: backend.Name, Provider: backend.Provider,
			Enabled: backend.Enabled, Managed: isManaged,
			ExecutionTarget: backend.ExecutionTarget, TargetVerified: backend.TargetVerified,
			ComputeTag: tags.ComputeTag, State: state,
		}
		if observation, ok := s.ConnectorObservations.Get(backend.ID); ok {
			backendStatus.RuntimeVersion = observation.Version
			backendStatus.RuntimeConnectivity = string(observation.Connectivity)
			backendStatus.RuntimeReadiness = string(observation.Readiness)
		}
		backends = append(backends, backendStatus)
		if isManaged {
			managed++
			if backend.Enabled {
				enabled++
			}
			switch state {
			case "running":
				if backend.Enabled { working++ }
			case "stopped", "starting":
				stopped++
			case "error", "exited":
				failed++
			}
		}
	}
	sort.Slice(backends, func(i, j int) bool { return backends[i].ID < backends[j].ID })

	candidates := make([]ArenaCandidate, 0)
	installedCopies := 0
	modelIdentities := make([]arenaModelIdentity, 0)
	for _, entry := range models.Entries {
		for _, artifact := range entry.Artifacts {
			modelIdentities = append(modelIdentities, arenaModelIdentity{
				EntryID: entry.ID, Name: entry.Name, Family: entry.Family, Artifact: artifact,
			})
			for _, install := range artifact.Installations {
				backend, ok := backendByID[install.BackendID]
				if !ok || !s.IsManagedBackend(install.BackendID) {
					continue
				}
				installedCopies++
				candidateID, err := arenaCandidateID(install.Provider, install.BackendID, install.ModelID, artifact.Digest, artifact.Format)
				if err != nil { return ArenaSnapshot{}, err }
				candidates = append(candidates, ArenaCandidate{
					ID: candidateID, Name: entry.Name, Provider: install.Provider,
					BackendID: install.BackendID, BackendName: backend.Name, ModelID: install.ModelID,
					ArtifactID: entry.ID, ArtifactDigest: artifact.Digest, Format: artifact.Format,
					SizeBytes: artifact.SizeBytes, Family: entry.Family,
					ParameterSize: artifact.ParameterSize, Quantization: artifact.Quantization,
				})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if strings.ToLower(candidates[i].Name) != strings.ToLower(candidates[j].Name) {
			return strings.ToLower(candidates[i].Name) < strings.ToLower(candidates[j].Name)
		}
		if candidates[i].BackendID != candidates[j].BackendID { return candidates[i].BackendID < candidates[j].BackendID }
		return candidates[i].ModelID < candidates[j].ModelID
	})

	gpuCount, discreteGPUCount := len(hw.GPUs), 0
	for _, gpu := range hw.GPUs {
		if strings.EqualFold(gpu.Role, "gpu") { discreteGPUCount++ }
	}
	blockers := make([]string, 0)
	if working == 0 {
		blockers = append(blockers, "No enabled Romy-managed compute pipe is currently running.")
	}
	if len(models.Errors) > 0 {
		for _, inventoryError := range models.Errors {
			blockers = append(blockers, fmt.Sprintf("Model inventory unavailable on %s: %s", inventoryError.BackendID, inventoryError.Error))
		}
	}
	if len(candidates) < 2 {
		blockers = append(blockers, "At least two installed managed model copies are required for a comparative Arena run.")
	}

	snapshot := ArenaSnapshot{
		SchemaVersion: arenaSnapshotSchemaVersion,
		CapturedAt: time.Now().UTC(),
		HiveStatus: ArenaHiveStatus{
			GPUCount: gpuCount, DiscreteGPUCount: discreteGPUCount,
			WorkingPipeCount: working, ManagedPipeCount: managed,
			EnabledPipeCount: enabled, StoppedPipeCount: stopped, FailedPipeCount: failed,
			InstalledModelCopies: installedCopies, InventoryErrors: len(models.Errors),
			CanBenchmark: working > 0 && len(models.Errors) == 0 && len(candidates) >= 2,
			Blockers: blockers,
		},
		Hardware: hw, HardwareProfile: profile, Pipes: pipes, Backends: backends,
		Runtime: runtimeSnapshot, Providers: s.ProviderInfos(), InstalledModels: models,
		Assignments: cfg.Assignments, Candidates: candidates,
		Complete: len(models.Errors) == 0,
	}
	fingerprint, err := arenaSnapshotFingerprint(snapshot)
	if err != nil { return ArenaSnapshot{}, err }
	snapshot.Fingerprint = fingerprint
	snapshot.SnapshotID = "hive-" + strings.TrimPrefix(fingerprint, "sha256:")[:16]
	return snapshot, nil
}

func arenaCandidateID(provider, backendID, modelID, digest, format string) (string, error) {
	raw := strings.Join([]string{
		strings.ToLower(strings.TrimSpace(provider)),
		strings.TrimSpace(backendID),
		strings.ToLower(strings.TrimSpace(modelID)),
		strings.ToLower(strings.TrimSpace(digest)),
		strings.ToLower(strings.TrimSpace(format)),
	}, "\x00")
	sum := sha256.Sum256([]byte(raw))
	return "candidate-" + hex.EncodeToString(sum[:12]), nil
}

func arenaSnapshotFingerprint(snapshot ArenaSnapshot) (string, error) {
	gpus := make([]arenaGPUIdentity, 0, len(snapshot.Hardware.GPUs))
	for _, gpu := range snapshot.Hardware.GPUs {
		gpus = append(gpus, arenaGPUIdentity{
			ID: gpu.ID, VendorID: gpu.VendorID, DeviceID: gpu.DeviceID,
			Vendor: gpu.Vendor, Driver: gpu.Driver, Role: gpu.Role,
			RuntimeName: gpu.RuntimeName, VRAMTotalBytes: gpu.VRAMTotalBytes,
		})
	}
	sort.Slice(gpus, func(i, j int) bool { return gpus[i].ID < gpus[j].ID })

	pipes := make([]arenaPipeIdentity, 0, len(snapshot.Pipes))
	for _, pipe := range snapshot.Pipes {
		models := append([]string(nil), pipe.InstalledModels...)
		sort.Strings(models)
		pipes = append(pipes, arenaPipeIdentity{
			BackendID: pipe.BackendID, Provider: pipe.Provider, ComputeTag: pipe.ComputeTag,
			State: pipe.State, Managed: pipe.Managed, Enabled: pipe.Enabled, Models: models,
		})
	}
	sort.Slice(pipes, func(i, j int) bool { return pipes[i].BackendID < pipes[j].BackendID })

	runtimeIDs := make([]arenaRuntimeIdentity, 0, len(snapshot.Runtime.Providers))
	for _, runtime := range snapshot.Runtime.Providers {
		runtimeIDs = append(runtimeIDs, arenaRuntimeIdentity{
			BackendID: runtime.BackendID, Provider: runtime.Provider,
			Management: runtime.Management, State: runtime.State, AutoStart: runtime.AutoStart,
		})
	}
	sort.Slice(runtimeIDs, func(i, j int) bool { return runtimeIDs[i].BackendID < runtimeIDs[j].BackendID })
	hardwareRuntimeIDs := make([]arenaHardwareRuntimeIdentity, 0, len(snapshot.Hardware.Runtimes))
	for _, runtime := range snapshot.Hardware.Runtimes {
		hardwareRuntimeIDs = append(hardwareRuntimeIDs, arenaHardwareRuntimeIdentity{
			Name: runtime.Name, Status: runtime.Status, Version: runtime.Version,
		})
	}
	sort.Slice(hardwareRuntimeIDs, func(i, j int) bool {
		if hardwareRuntimeIDs[i].Name != hardwareRuntimeIDs[j].Name {
			return hardwareRuntimeIDs[i].Name < hardwareRuntimeIDs[j].Name
		}
		return hardwareRuntimeIDs[i].Version < hardwareRuntimeIDs[j].Version
	})
	providerIDs := make([]arenaProviderIdentity, 0, len(snapshot.Providers))
	for _, provider := range snapshot.Providers {
		operations := append([]string(nil), provider.Operations...)
		modalities := append([]string(nil), provider.Modalities...)
		formats := append([]string(nil), provider.ModelFormats...)
		sort.Strings(operations)
		sort.Strings(modalities)
		sort.Strings(formats)
		providerIDs = append(providerIDs, arenaProviderIdentity{
			ID: provider.ID, Status: provider.Status,
			Operations: operations, Modalities: modalities, ModelFormats: formats,
		})
	}
	sort.Slice(providerIDs, func(i, j int) bool { return providerIDs[i].ID < providerIDs[j].ID })

	models := make([]arenaModelIdentity, 0)
	for _, entry := range snapshot.InstalledModels.Entries {
		for _, artifact := range entry.Artifacts {
			installations := append([]modelcatalog.Installation(nil), artifact.Installations...)
			sort.Slice(installations, func(i, j int) bool {
				if installations[i].BackendID != installations[j].BackendID { return installations[i].BackendID < installations[j].BackendID }
				return installations[i].ModelID < installations[j].ModelID
			})
			artifact.Installations = installations
			providersList := append([]string(nil), artifact.Providers...)
			sort.Strings(providersList)
			artifact.Providers = providersList
			models = append(models, arenaModelIdentity{EntryID: entry.ID, Name: entry.Name, Family: entry.Family, Artifact: artifact})
		}
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].EntryID != models[j].EntryID { return models[i].EntryID < models[j].EntryID }
		if models[i].Artifact.Digest != models[j].Artifact.Digest { return models[i].Artifact.Digest < models[j].Artifact.Digest }
		return models[i].Artifact.Format < models[j].Artifact.Format
	})

	backends := append([]ArenaBackendStatus(nil), snapshot.Backends...)
	sort.Slice(backends, func(i, j int) bool { return backends[i].ID < backends[j].ID })
	assignments := snapshot.Assignments
	if assignments == nil { assignments = map[string]config.Assignment{} }
	material := struct {
		OS string `json:"os"`
		CPU hardware.CPU `json:"cpu"`
		SystemRAM uint64 `json:"system_ram_bytes"`
		GPUs []arenaGPUIdentity `json:"gpus"`
		Backends []ArenaBackendStatus `json:"backends"`
		Pipes []arenaPipeIdentity `json:"pipes"`
		Runtimes []arenaRuntimeIdentity `json:"runtimes"`
		Models []arenaModelIdentity `json:"models"`
		HardwareRuntimes []arenaHardwareRuntimeIdentity `json:"hardware_runtimes"`
		ProviderAdapters []arenaProviderIdentity `json:"provider_adapters"`
		Assignments map[string]config.Assignment `json:"assignments"`
	}{snapshot.Hardware.OS, snapshot.Hardware.CPU, snapshot.Hardware.Memory.TotalBytes,
		gpus, backends, pipes, runtimeIDs, models, hardwareRuntimeIDs, providerIDs, assignments}
	data, err := json.Marshal(material)
	if err != nil { return "", fmt.Errorf("encode hive snapshot fingerprint: %w", err) }
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}


func (s *Service) arenaRunPath() (string, error) {
	if strings.TrimSpace(s.stateDir) == "" {
		return "", errors.New("persistent Romy state directory is not configured; Arena evidence cannot be registered safely")
	}
	return filepath.Join(s.stateDir, "arena-runs.json"), nil
}

func arenaRunDigest(report ArenaRunReport) (string, error) {
	report.EvidenceDigest = ""
	data, err := json.Marshal(report)
	if err != nil { return "", fmt.Errorf("encode Arena evidence digest: %w", err) }
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (s *Service) readArenaRunsLocked() ([]ArenaStoredRun, error) {
	path, err := s.arenaRunPath()
	if err != nil { return nil, err }
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) { return []ArenaStoredRun{}, nil }
	if err != nil { return nil, fmt.Errorf("read Arena evidence: %w", err) }
	var runs []ArenaStoredRun
	if err := json.Unmarshal(data, &runs); err != nil {
		return nil, fmt.Errorf("decode persisted Arena evidence: %w", err)
	}
	return runs, nil
}

func (s *Service) writeArenaRunsLocked(runs []ArenaStoredRun) error {
	path, err := s.arenaRunPath()
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create Arena evidence directory: %w", err)
	}
	data, err := json.MarshalIndent(runs, "", "  ")
	if err != nil { return fmt.Errorf("encode Arena evidence: %w", err) }
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write Arena evidence temporary file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit Arena evidence: %w", err)
	}
	return nil
}

// RegisterArenaRun stores the exact prompts and responses that will be reviewed
// externally. The run is accepted only when its full hive snapshot still matches
// Core's live state at registration time.
func sameArenaHiveStatus(a, b ArenaHiveStatus) bool {
	if a.GPUCount != b.GPUCount ||
		a.DiscreteGPUCount != b.DiscreteGPUCount ||
		a.WorkingPipeCount != b.WorkingPipeCount ||
		a.ManagedPipeCount != b.ManagedPipeCount ||
		a.EnabledPipeCount != b.EnabledPipeCount ||
		a.StoppedPipeCount != b.StoppedPipeCount ||
		a.FailedPipeCount != b.FailedPipeCount ||
		a.InstalledModelCopies != b.InstalledModelCopies ||
		a.InventoryErrors != b.InventoryErrors ||
		a.CanBenchmark != b.CanBenchmark ||
		len(a.Blockers) != len(b.Blockers) {
		return false
	}
	for i := range a.Blockers {
		if a.Blockers[i] != b.Blockers[i] { return false }
	}
	return true
}

func (s *Service) RegisterArenaRun(ctx context.Context, report ArenaRunReport) (ArenaStoredRun, error) {
	if report.SchemaVersion != arenaSnapshotSchemaVersion {
		return ArenaStoredRun{}, fmt.Errorf("unsupported Arena evidence schema %d", report.SchemaVersion)
	}
	if strings.TrimSpace(report.Run.ID) == "" || report.Run.StartedAt.IsZero() || report.Run.FinishedAt.IsZero() {
		return ArenaStoredRun{}, errors.New("Arena run id, start time and finish time are required")
	}
	if report.Run.FinishedAt.Before(report.Run.StartedAt) {
		return ArenaStoredRun{}, errors.New("Arena run finish time precedes its start time")
	}
	if report.Run.Role != "coach" && report.Run.Role != "coding" && report.Run.Role != "reasoning" && report.Run.Role != "general" {
		return ArenaStoredRun{}, fmt.Errorf("unsupported Arena evaluation role %q", report.Run.Role)
	}
	if !report.Snapshot.Complete || !report.Snapshot.HiveStatus.CanBenchmark {
		return ArenaStoredRun{}, errors.New("Arena evidence snapshot is incomplete or not benchmark-ready")
	}
	fingerprint, err := arenaSnapshotFingerprint(report.Snapshot)
	if err != nil { return ArenaStoredRun{}, err }
	if fingerprint != report.Snapshot.Fingerprint ||
		report.Snapshot.SnapshotID != "hive-"+strings.TrimPrefix(fingerprint, "sha256:")[:16] {
		return ArenaStoredRun{}, errors.New("Arena evidence snapshot fingerprint is invalid")
	}
	if !sameArenaHiveStatus(report.HiveStatus, report.Snapshot.HiveStatus) {
		return ArenaStoredRun{}, errors.New("top-level hive status does not match the captured snapshot")
	}
	if len(report.Run.Candidates) < 2 || len(report.Run.Prompts) == 0 {
		return ArenaStoredRun{}, errors.New("Arena evidence requires at least two candidates and one prompt")
	}

	snapshotCandidates := make(map[string]ArenaCandidate, len(report.Snapshot.Candidates))
	for _, candidate := range report.Snapshot.Candidates { snapshotCandidates[candidate.ID] = candidate }
	selected := make(map[string]bool, len(report.Run.Candidates))
	candidateIDs := make([]string, 0, len(report.Run.Candidates))
	for _, candidate := range report.Run.Candidates {
		current, ok := snapshotCandidates[candidate.ID]
		if !ok || current.BackendID != candidate.BackendID || current.ModelID != candidate.ModelID ||
			current.Provider != candidate.Provider || current.ArtifactDigest != candidate.ArtifactDigest ||
			current.Format != candidate.Format {
			return ArenaStoredRun{}, fmt.Errorf("Arena run candidate %q does not match an installed copy in its captured snapshot", candidate.ID)
		}
		if selected[candidate.ID] { return ArenaStoredRun{}, fmt.Errorf("Arena run repeats candidate %q", candidate.ID) }
		selected[candidate.ID] = true
		candidateIDs = append(candidateIDs, candidate.ID)
	}
	promptIDs := make(map[string]bool, len(report.Run.Prompts))
	for _, prompt := range report.Run.Prompts {
		if strings.TrimSpace(prompt.ID) == "" || strings.TrimSpace(prompt.Prompt) == "" {
			return ArenaStoredRun{}, errors.New("Arena prompt id and text are required")
		}
		if promptIDs[prompt.ID] { return ArenaStoredRun{}, fmt.Errorf("Arena run repeats prompt %q", prompt.ID) }
		promptIDs[prompt.ID] = true
	}
	if len(report.Run.Results) != len(report.Run.Candidates)*len(report.Run.Prompts) {
		return ArenaStoredRun{}, fmt.Errorf("Arena evidence has %d results; expected %d candidate/prompt results", len(report.Run.Results), len(report.Run.Candidates)*len(report.Run.Prompts))
	}
	seenPairs := make(map[string]bool, len(report.Run.Results))
	for _, result := range report.Run.Results {
		if !selected[result.Candidate.ID] || !promptIDs[result.PromptID] {
			return ArenaStoredRun{}, errors.New("Arena result references a candidate or prompt outside this run")
		}
		pair := result.Candidate.ID + "\x00" + result.PromptID
		if seenPairs[pair] { return ArenaStoredRun{}, fmt.Errorf("Arena run repeats result for candidate %s prompt %s", result.Candidate.ID, result.PromptID) }
		seenPairs[pair] = true
		if result.ElapsedMS < 0 { return ArenaStoredRun{}, errors.New("Arena result elapsed time cannot be negative") }
		if result.OK && strings.TrimSpace(result.Response) == "" { return ArenaStoredRun{}, fmt.Errorf("successful Arena result %s/%s has no response", result.Candidate.ID, result.PromptID) }
		if !result.OK && strings.TrimSpace(result.Error) == "" { return ArenaStoredRun{}, fmt.Errorf("failed Arena result %s/%s has no error detail", result.Candidate.ID, result.PromptID) }
	}

	current, err := s.CaptureArenaSnapshot(ctx)
	if err != nil { return ArenaStoredRun{}, err }
	if current.Fingerprint != report.Snapshot.Fingerprint ||
		!sameArenaHiveStatus(current.HiveStatus, report.Snapshot.HiveStatus) {
		return ArenaStoredRun{}, fmt.Errorf("hive changed during the Arena run or its status summary is inconsistent: evidence is %s but current hive is %s; rerun before review", report.Snapshot.SnapshotID, current.SnapshotID)
	}
	digest, err := arenaRunDigest(report)
	if err != nil { return ArenaStoredRun{}, err }
	if report.EvidenceDigest != "" && report.EvidenceDigest != digest {
		return ArenaStoredRun{}, errors.New("Arena evidence digest does not match the submitted prompts and responses")
	}
	report.EvidenceDigest = digest

	record := ArenaStoredRun{
		RunID: report.Run.ID, SnapshotID: report.Snapshot.SnapshotID,
		SnapshotFingerprint: report.Snapshot.Fingerprint, EvidenceDigest: digest,
		StoredAt: time.Now().UTC(), Role: report.Run.Role,
		CandidateIDs: candidateIDs, ResultCount: len(report.Run.Results), Report: report,
	}

	s.arenaMu.Lock()
	defer s.arenaMu.Unlock()
	runs, err := s.readArenaRunsLocked()
	if err != nil { return ArenaStoredRun{}, err }
	for _, existing := range runs {
		if existing.RunID == record.RunID { return ArenaStoredRun{}, fmt.Errorf("Arena run %q is already registered", record.RunID) }
	}
	runs = append(runs, record)
	if len(runs) > 25 { runs = append([]ArenaStoredRun(nil), runs[len(runs)-25:]...) }
	if err := s.writeArenaRunsLocked(runs); err != nil { return ArenaStoredRun{}, err }
	return record, nil
}

func (s *Service) arenaScorecardPath() (string, error) {
	if strings.TrimSpace(s.stateDir) == "" {
		return "", errors.New("persistent Romy state directory is not configured; Arena scorecards cannot be stored safely")
	}
	return filepath.Join(s.stateDir, "arena-scorecards.json"), nil
}

func (s *Service) readArenaScorecardsLocked() ([]ArenaScorecard, error) {
	path, err := s.arenaScorecardPath()
	if err != nil { return nil, err }
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) { return []ArenaScorecard{}, nil }
	if err != nil { return nil, fmt.Errorf("read Arena scorecards: %w", err) }
	var cards []ArenaScorecard
	if err := json.Unmarshal(data, &cards); err != nil {
		return nil, fmt.Errorf("decode persisted Arena scorecards: %w", err)
	}
	return cards, nil
}

func (s *Service) writeArenaScorecardsLocked(cards []ArenaScorecard) error {
	path, err := s.arenaScorecardPath()
	if err != nil { return err }
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create Arena scorecard directory: %w", err)
	}
	data, err := json.MarshalIndent(cards, "", "  ")
	if err != nil { return fmt.Errorf("encode Arena scorecards: %w", err) }
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write Arena scorecard temporary file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit Arena scorecards: %w", err)
	}
	return nil
}

func arenaRoleForCapability(capabilityID string) string {
	id := strings.ToLower(strings.TrimSpace(capabilityID))
	switch {
	case strings.HasPrefix(id, "coach."), id == "text.proofread":
		return "coach"
	case strings.HasPrefix(id, "code."), strings.HasPrefix(id, "coder."):
		return "coding"
	case strings.HasPrefix(id, "context."), strings.HasPrefix(id, "research."):
		return "reasoning"
	case id == "conversation.respond", id == "image.intent.classify", strings.HasPrefix(id, "studio.prompt."):
		return "general"
	default:
		return ""
	}
}

func (s *Service) ImportArenaScorecard(ctx context.Context, card ArenaScorecard, approved bool) (ArenaScorecard, error) {
	if !approved {
		return ArenaScorecard{}, errors.New("approved=true is required before importing an external Arena scorecard")
	}
	if card.SchemaVersion != arenaScorecardSchemaVersion {
		return ArenaScorecard{}, fmt.Errorf("unsupported Arena scorecard schema %d", card.SchemaVersion)
	}
	if strings.TrimSpace(card.Evaluator) == "" || strings.TrimSpace(card.Summary) == "" {
		return ArenaScorecard{}, errors.New("scorecard evaluator and summary are required")
	}
	if card.ReviewedAt.IsZero() {
		return ArenaScorecard{}, errors.New("scorecard reviewed_at timestamp is required")
	}
	// Accept a single-run shorthand or an evidence bundle containing several
	// role-specific shootouts captured against the same hive fingerprint.
	runEvidence := append([]ArenaRunEvidenceRef(nil), card.RunEvidence...)
	if len(runEvidence) == 0 && strings.TrimSpace(card.RunID) != "" && strings.TrimSpace(card.EvidenceDigest) != "" {
		runEvidence = append(runEvidence, ArenaRunEvidenceRef{
			RunID: card.RunID, EvidenceDigest: card.EvidenceDigest,
			SnapshotID: card.SnapshotID, SnapshotFingerprint: card.SnapshotFingerprint,
		})
	}
	if len(runEvidence) == 0 {
		return ArenaScorecard{}, errors.New("scorecard must reference at least one Core-registered Arena run and evidence digest")
	}
	if len(card.CandidateScores) < 2 {
		return ArenaScorecard{}, errors.New("scorecard must compare at least two installed model copies")
	}

	// A scorecard must be grounded in Core-registered runs containing the exact
	// prompts and responses exported to the independent reviewer.
	s.arenaMu.Lock()
	storedRuns, runReadErr := s.readArenaRunsLocked()
	s.arenaMu.Unlock()
	if runReadErr != nil {
		return ArenaScorecard{}, runReadErr
	}
	storedByID := make(map[string]ArenaStoredRun, len(storedRuns))
	for _, run := range storedRuns {
		storedByID[run.RunID] = run
	}
	registeredRuns := make(map[string]ArenaStoredRun, len(runEvidence))
	usedRuns := make(map[string]bool, len(runEvidence))
	for i := range runEvidence {
		reference := runEvidence[i]
		if strings.TrimSpace(reference.RunID) == "" || strings.TrimSpace(reference.EvidenceDigest) == "" {
			return ArenaScorecard{}, errors.New("each scorecard run_evidence entry requires run_id and evidence_digest")
		}
		if usedRuns[reference.RunID] {
			return ArenaScorecard{}, fmt.Errorf("scorecard repeats Arena run %q", reference.RunID)
		}
		usedRuns[reference.RunID] = true
		registeredRun, exists := storedByID[reference.RunID]
		if !exists {
			return ArenaScorecard{}, fmt.Errorf("Arena run %q was not registered by Core; refusing an untraceable scorecard", reference.RunID)
		}
		if registeredRun.EvidenceDigest != reference.EvidenceDigest {
			return ArenaScorecard{}, fmt.Errorf("evidence digest for Arena run %q does not match the prompts and responses registered by Core", reference.RunID)
		}
		if reference.Role == "" && len(card.RunEvidence) == 0 {
			// Populate the role for the single-run shorthand.
			reference.Role = registeredRun.Role
			runEvidence[i].Role = registeredRun.Role
		}
		if registeredRun.SnapshotID != reference.SnapshotID ||
			registeredRun.SnapshotFingerprint != reference.SnapshotFingerprint ||
			registeredRun.Role != reference.Role {
			return ArenaScorecard{}, fmt.Errorf("snapshot or role reference for Arena run %q does not match Core's registered evidence", reference.RunID)
		}
		if card.SnapshotID != reference.SnapshotID || card.SnapshotFingerprint != reference.SnapshotFingerprint {
			return ArenaScorecard{}, errors.New("all reviewed runs and the scorecard must reference the same hive snapshot")
		}
		registeredRuns[reference.RunID] = registeredRun
	}
	if card.RunID != "" || card.EvidenceDigest != "" {
		foundPrimary := false
		for _, reference := range runEvidence {
			if reference.RunID == card.RunID && reference.EvidenceDigest == card.EvidenceDigest {
				foundPrimary = true
				break
			}
		}
		if !foundPrimary {
			return ArenaScorecard{}, errors.New("primary run_id/evidence_digest must identify one of the run_evidence entries")
		}
	}

	current, err := s.CaptureArenaSnapshot(ctx)
	if err != nil {
		return ArenaScorecard{}, err
	}
	if !current.Complete {
		return ArenaScorecard{}, errors.New("current hive inventory is incomplete; refusing to import a scorecard against partial status")
	}
	if card.SnapshotID != current.SnapshotID || card.SnapshotFingerprint != current.Fingerprint {
		return ArenaScorecard{}, fmt.Errorf("scorecard is stale: it was reviewed against %s, but the current hive is %s; run a new Arena comparison and review that report first", card.SnapshotID, current.SnapshotID)
	}

	validCandidates := make(map[string]ArenaCandidate, len(current.Candidates))
	for _, candidate := range current.Candidates {
		validCandidates[candidate.ID] = candidate
	}
	candidateRoles := make(map[string]map[string]bool)
	for _, registeredRun := range registeredRuns {
		for _, candidateID := range registeredRun.CandidateIDs {
			if candidateRoles[candidateID] == nil {
				candidateRoles[candidateID] = make(map[string]bool)
			}
			candidateRoles[candidateID][registeredRun.Role] = true
		}
	}
	seenScores := make(map[string]bool, len(card.CandidateScores))
	roleCounts := make(map[string]int)
	for _, score := range card.CandidateScores {
		if _, ok := validCandidates[score.CandidateID]; !ok {
			return ArenaScorecard{}, fmt.Errorf("scorecard candidate %q is not an installed model copy in the current hive snapshot", score.CandidateID)
		}
		if !candidateRoles[score.CandidateID][score.Role] {
			return ArenaScorecard{}, fmt.Errorf("candidate %s was not evaluated for role %q in any registered Arena run", score.CandidateID, score.Role)
		}
		key := score.CandidateID + "\x00" + score.Role
		if seenScores[key] {
			return ArenaScorecard{}, fmt.Errorf("scorecard contains duplicate candidate %q for role %q", score.CandidateID, score.Role)
		}
		seenScores[key] = true
		roleCounts[score.Role]++
		if math.IsNaN(score.Overall) || math.IsInf(score.Overall, 0) || score.Overall < 0 || score.Overall > 100 {
			return ArenaScorecard{}, fmt.Errorf("candidate %s overall score must be between 0 and 100", score.CandidateID)
		}
		if len(score.Scores) == 0 {
			return ArenaScorecard{}, fmt.Errorf("candidate %s has no scored evaluation dimensions", score.CandidateID)
		}
		for metric, value := range score.Scores {
			if strings.TrimSpace(metric) == "" || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100 {
				return ArenaScorecard{}, fmt.Errorf("candidate %s has an invalid score for %q", score.CandidateID, metric)
			}
		}
	}
	for role, count := range roleCounts {
		if count < 2 {
			return ArenaScorecard{}, fmt.Errorf("scorecard role %q compares fewer than two model copies", role)
		}
	}
	for capabilityID, candidateID := range card.RecommendedAssignments {
		expectedRole := arenaRoleForCapability(capabilityID)
		foundScore := false
		for _, score := range card.CandidateScores {
			if score.CandidateID != candidateID {
				continue
			}
			if expectedRole == "" || score.Role == expectedRole {
				foundScore = true
				break
			}
		}
		if strings.TrimSpace(capabilityID) == "" || !foundScore {
			return ArenaScorecard{}, fmt.Errorf("recommended assignment %q references a candidate without a matching role score", capabilityID)
		}
	}

	// Store the first run as the shorthand primary reference while retaining
	// the full evidence bundle for multi-role reviews.
	if len(runEvidence) > 0 {
		card.RunEvidence = runEvidence
		if card.RunID == "" {
			card.RunID = runEvidence[0].RunID
			card.EvidenceDigest = runEvidence[0].EvidenceDigest
		}
	}

	card.ID = strings.TrimSpace(card.ID)
	if card.ID == "" {
		sum := sha256.Sum256([]byte(card.SnapshotID + "|" + card.Evaluator + "|" + card.ReviewedAt.UTC().Format(time.RFC3339Nano)))
		card.ID = "review-" + hex.EncodeToString(sum[:10])
	}
	card.SnapshotID = current.SnapshotID
	card.SnapshotFingerprint = current.Fingerprint
	card.ReviewedAt = card.ReviewedAt.UTC()

	s.arenaMu.Lock()
	defer s.arenaMu.Unlock()
	cards, err := s.readArenaScorecardsLocked()
	if err != nil { return ArenaScorecard{}, err }
	for _, existing := range cards {
		if existing.ID == card.ID { return ArenaScorecard{}, fmt.Errorf("Arena scorecard %q already exists", card.ID) }
	}
	cards = append(cards, card)
	if len(cards) > 100 { cards = append([]ArenaScorecard(nil), cards[len(cards)-100:]...) }
	if err := s.writeArenaScorecardsLocked(cards); err != nil { return ArenaScorecard{}, err }
	return card, nil
}

func (s *Service) ArenaReviewStatus(ctx context.Context) (ArenaReviewStatus, error) {
	current, err := s.CaptureArenaSnapshot(ctx)
	if err != nil { return ArenaReviewStatus{}, err }
	status := ArenaReviewStatus{State: "missing", CurrentSnapshot: current}
	if !current.Complete {
		status.State = "blocked"
		status.Reason = "Hive inventory is incomplete; a reliable Arena review cannot be applied."
		return status, nil
	}

	s.arenaMu.Lock()
	cards, readErr := s.readArenaScorecardsLocked()
	s.arenaMu.Unlock()
	if readErr != nil {
		status.State = "blocked"
		status.Reason = readErr.Error()
		return status, nil
	}
	if len(cards) == 0 {
		status.Reason = "No externally reviewed Arena scorecard has been imported. Automatic configuration changes are locked."
		return status, nil
	}
	latest := cards[len(cards)-1]
	status.LatestScorecard = &latest
	if latest.SnapshotID != current.SnapshotID || latest.SnapshotFingerprint != current.Fingerprint {
		status.State = "stale"
		status.Reason = fmt.Sprintf("The latest scorecard describes %s, but the hive is now %s. Review the new hive snapshot before changing automatic assignments.", latest.SnapshotID, current.SnapshotID)
		return status, nil
	}
	status.State = "fresh"
	status.Reason = "An externally reviewed scorecard matches the current hive configuration."
	return status, nil
}

func (s *Service) RequireFreshArenaScorecard(ctx context.Context) error {
	status, err := s.ArenaReviewStatus(ctx)
	if err != nil { return fmt.Errorf("cannot verify Arena review gate: %w", err) }
	if status.State != "fresh" {
		reason := status.Reason
		if reason == "" { reason = "a current external Arena scorecard is required" }
		return fmt.Errorf("automatic configuration change refused: %s", reason)
	}
	return nil
}

func (s *Service) ApplyArenaScorecard(ctx context.Context, cardID string, selected map[string]string, approved bool) (map[string]config.Assignment, error) {
	if !approved {
		return nil, errors.New("approved=true is required before applying Arena recommendations")
	}
	if strings.TrimSpace(cardID) == "" || len(selected) == 0 {
		return nil, errors.New("scorecard_id and at least one reviewed capability assignment are required")
	}
	status, err := s.ArenaReviewStatus(ctx)
	if err != nil { return nil, err }
	if status.State != "fresh" || status.LatestScorecard == nil {
		return nil, fmt.Errorf("Arena apply refused: %s", status.Reason)
	}
	card := status.LatestScorecard
	if card.ID != cardID {
		return nil, fmt.Errorf("Arena apply refused: scorecard %q is not the latest accepted review", cardID)
	}

	candidateByID := make(map[string]ArenaCandidate, len(status.CurrentSnapshot.Candidates))
	for _, candidate := range status.CurrentSnapshot.Candidates { candidateByID[candidate.ID] = candidate }

	type pendingAssignment struct {
		capabilityID string
		candidate ArenaCandidate
	}
	pending := make([]pendingAssignment, 0, len(selected))
	for capabilityID, candidateID := range selected {
		recommended, exists := card.RecommendedAssignments[capabilityID]
		if !exists || recommended != candidateID {
			return nil, fmt.Errorf("Arena apply refused: %s is not the reviewed recommendation for %s", candidateID, capabilityID)
		}
		candidate, exists := candidateByID[candidateID]
		if !exists {
			return nil, fmt.Errorf("Arena apply refused: candidate %s is no longer installed in this hive snapshot", candidateID)
		}
		pending = append(pending, pendingAssignment{capabilityID: capabilityID, candidate: candidate})
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].capabilityID < pending[j].capabilityID })

	// Validate every recommendation before writing any of them. The final
	// config update is atomic, so a partial scorecard application cannot occur.
	next := make(map[string]config.Assignment, len(pending))
	now := time.Now().UTC()
	for _, item := range pending {
		capability, ok := capabilities.Get(item.capabilityID)
		if !ok { return nil, fmt.Errorf("unknown Romy function %q", item.capabilityID) }
		backend, ok := s.GetBackend(item.candidate.BackendID)
		if !ok || !backend.Enabled || !s.IsManagedBackend(item.candidate.BackendID) {
			return nil, fmt.Errorf("recommended pipe %q is no longer an enabled Romy-managed runtime", item.candidate.BackendID)
		}
		adapter, ok := s.providerAdapter(backend.Provider)
		if !ok { return nil, fmt.Errorf("provider %q has no installed model adapter", backend.Provider) }
		info := adapter.Info()
		modalities := make(map[string]bool, len(info.Modalities))
		for _, modality := range info.Modalities { modalities[strings.ToLower(modality)] = true }
		for _, required := range capability.Modalities {
			if !modalities[strings.ToLower(required)] {
				return nil, fmt.Errorf("provider %q does not support %q required by %s", backend.Provider, required, item.capabilityID)
			}
		}
		if err := adapter.ValidateModelID(item.candidate.ModelID); err != nil { return nil, err }
		listCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		models, listErr := adapter.ListModels(listCtx, backend)
		cancel()
		if listErr != nil { return nil, fmt.Errorf("cannot re-verify model %q on %s: %w", item.candidate.ModelID, backend.Name, listErr) }
		found := false
		for _, model := range models {
			if providerModelIDsEqual(adapter, model.Name, item.candidate.ModelID) || providerModelIDsEqual(adapter, model.Model, item.candidate.ModelID) {
				found = true
				break
			}
		}
		if !found { return nil, fmt.Errorf("model %q is no longer installed on %s", item.candidate.ModelID, backend.Name) }
		next[item.capabilityID] = config.Assignment{
			BackendID: item.candidate.BackendID, Model: item.candidate.ModelID,
			UpdatedAt: now, Source: "arena-scorecard:" + card.ID,
		}
	}

	if err := s.Config.Update(func(cfg *config.Config) error {
		for capabilityID, assignment := range next {
			cfg.Assignments[capabilityID] = assignment
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("commit reviewed Arena assignments: %w", err)
	}
	return next, nil
}
