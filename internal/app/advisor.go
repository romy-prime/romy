package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/advisor"
	"romy/internal/config"
	"romy/internal/connectors"
)

// AdvisorSetupPlan is returned by GET /api/v1/advisor/setup to drive
// hardware-adaptive first-run onboarding and Coach setup in Romy Manager.
type AdvisorSetupPlan struct {
	HardwareProfile   advisor.HardwareProfile     `json:"hardware_profile"`
	ManagedPipesCount int                         `json:"managed_pipes_count"`
	RunningPipesCount int                         `json:"running_pipes_count"`
	NeedsSetup        bool                        `json:"needs_setup"`
	CoachAssigned     bool                        `json:"coach_assigned"`
	CoachBackendID    string                      `json:"coach_backend_id,omitempty"`
	CoachModel        string                      `json:"coach_model,omitempty"`
	RecommendedCoach  *advisor.CatalogFitResult   `json:"recommended_coach,omitempty"`
	CoachOptions      []advisor.CatalogFitResult  `json:"coach_options"`
	LivePipes         []advisor.LivePipe          `json:"live_pipes"`
	StorageRoot             string                      `json:"storage_root"`
	ExistingModelRoot       string                      `json:"existing_model_root,omitempty"`
	ExistingModelRootExists bool                        `json:"existing_model_root_exists"`
	StorageLayout           config.UnifiedStorageLayout `json:"storage_layout"`
	Capabilities      []WizardCapabilityOption    `json:"capabilities"`
	DiscoveredCount   int                         `json:"discovered_count"`
}

// AdvisorCatalogResponse returns all curated Sources Catalog items graded for
// this host's actual hardware. Incompatible items stay visible with
// selectable=false and an explicit reason.
type AdvisorCatalogResponse struct {
	HardwareProfile   advisor.HardwareProfile    `json:"hardware_profile"`
	Items             []advisor.CatalogFitResult `json:"items"`
	SelectableCount   int                        `json:"selectable_count"`
	IncompatibleCount int                        `json:"incompatible_count"`
}

// AdvisorMatrixResponse maps every installed model across Romy-managed pipes
// to every Romy pipeline alongside live workload telemetry.
type AdvisorMatrixResponse struct {
	LivePipes []advisor.LivePipe             `json:"live_pipes"`
	Pipelines []PipelineEvaluation           `json:"pipelines"`
	Pairings  []advisor.ModelPipelinePairing `json:"pairings"`
}

// AdvisorSetup builds the hardware-aware onboarding & Coach recommendation plan.
func (s *Service) AdvisorSetup(ctx context.Context) AdvisorSetupPlan {
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	livePipes, installedSet := s.collectLivePipes(ctx)
	adapters := s.availableAdapterMap()

	cfg := s.Config.Snapshot()
	coachAssign, hasCoach := cfg.Assignments["coach.advise"]
	if !hasCoach || strings.TrimSpace(coachAssign.BackendID) == "" || strings.TrimSpace(coachAssign.Model) == "" {
		hasCoach = false
	}

	managedCount := 0
	runningCount := 0
	for _, p := range livePipes {
		if p.Managed {
			managedCount++
			if p.State == "running" {
				runningCount++
			}
		}
	}

	coachOptions := advisor.RecommendCoachModels(profile, installedSet, adapters)
	catalogItems := advisor.EvaluateCatalog(profile, installedSet, adapters)
	discovered := s.DiscoverLocalConnectors(connectors.DiscoverOptions{})
	unownedDiscovered := 0
	for _, obs := range discovered {
		if !obs.Declined && obs.Ownership != "romy-managed" {
			unownedDiscovered++
		}
	}

	existingRoot := strings.TrimSpace(cfg.ModelStorage.Root.Path)
	existingRootExists := false
	if existingRoot != "" {
		if info, err := os.Stat(existingRoot); err == nil && info.IsDir() {
			existingRootExists = true
		}
	}

	return AdvisorSetupPlan{
		HardwareProfile:         profile,
		ManagedPipesCount:       managedCount,
		RunningPipesCount:       runningCount,
		NeedsSetup:              managedCount == 0 || !hasCoach,
		CoachAssigned:           hasCoach,
		CoachBackendID:          coachAssign.BackendID,
		CoachModel:              coachAssign.Model,
		RecommendedCoach:        pickRecommendedCoach(coachOptions),
		CoachOptions:            coachOptions,
		LivePipes:               livePipes,
		StorageRoot:             effectiveStorageRoot(cfg),
		ExistingModelRoot:       existingRoot,
		ExistingModelRootExists: existingRootExists,
		StorageLayout:           currentStorageLayout(cfg),
		Capabilities:            buildWizardCapabilities(catalogItems),
		DiscoveredCount:         unownedDiscovered,
	}
}

// AdvisorCatalog evaluates every model/tool/runtime in Romy's Sources Catalog
// against the host's live detected hardware and available adapters.
func (s *Service) AdvisorCatalog(ctx context.Context, categoryFilter string) AdvisorCatalogResponse {
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	_, installedSet := s.collectLivePipes(ctx)
	adapters := s.availableAdapterMap()

	all := advisor.EvaluateCatalog(profile, installedSet, adapters)
	categoryFilter = strings.ToLower(strings.TrimSpace(categoryFilter))
	filtered := make([]advisor.CatalogFitResult, 0, len(all))
	selectable := 0
	incompatible := 0
	for _, item := range all {
		if categoryFilter != "" && !strings.EqualFold(item.Item.Category, categoryFilter) {
			continue
		}
		filtered = append(filtered, item)
		if item.Selectable {
			selectable++
		} else {
			incompatible++
		}
	}
	return AdvisorCatalogResponse{
		HardwareProfile:   profile,
		Items:             filtered,
		SelectableCount:   selectable,
		IncompatibleCount: incompatible,
	}
}

// AdvisorMatrix returns live compute-pipe workloads and the full installed-model
// to pipeline possibility matrix.
func (s *Service) AdvisorMatrix(ctx context.Context) AdvisorMatrixResponse {
	livePipes, _ := s.collectLivePipes(ctx)
	evals := s.EvaluatePipelines(ctx)

	pairings := make([]advisor.ModelPipelinePairing, 0)
	for _, eval := range evals {
		for _, cand := range eval.Candidates {
			if cand.Model == "" {
				continue
			}
			pairings = append(pairings, advisor.ModelPipelinePairing{
				BackendID:    cand.BackendID,
				DisplayLabel: cand.DisplayLabel,
				Provider:     cand.Provider,
				ComputeTag:   cand.ComputeTag,
				Model:        cand.Model,
				PipelineID:   eval.Pipeline.ID,
				PipelineName: eval.Pipeline.Name,
				Suitable:     cand.Suitable,
				Reason:       cand.Reason,
			})
		}
	}
	return AdvisorMatrixResponse{
		LivePipes: livePipes,
		Pipelines: evals,
		Pairings:  pairings,
	}
}

// AdvisorRecommend runs live workload-aware Coach routing for a task or pipeline.
func (s *Service) AdvisorRecommend(ctx context.Context, task string) advisor.CoachAdvice {
	livePipes, _ := s.collectLivePipes(ctx)
	cfg := s.Config.Snapshot()
	coach := cfg.Assignments["coach.advise"]
	return advisor.RecommendForTask(task, livePipes, coach.BackendID, coach.Model)
}

func (s *Service) availableAdapterMap() map[string]bool {
	out := map[string]bool{}
	for _, p := range s.ProviderInfos() {
		if strings.EqualFold(p.Status, "available") {
			out[strings.ToLower(p.ID)] = true
		}
	}
	for _, ct := range connectors.BuiltinRegistry().List() {
		if s.ConnectorExecution != nil && s.ConnectorExecution.HasAdapter(ct.ID) {
			out[strings.ToLower(ct.ID)] = true
		}
	}
	return out
}

// collectLivePipes inspects ONLY Romy-managed runtimes for live model inventory
// and active workloads. External registrations receive zero network requests.
func (s *Service) collectLivePipes(ctx context.Context) ([]advisor.LivePipe, map[string]bool) {
	cfg := s.Config.Snapshot()
	rtSnap := s.RuntimeSnapshot()
	rtStateByID := make(map[string]string, len(rtSnap.Providers))
	for _, p := range rtSnap.Providers {
		rtStateByID[p.BackendID] = p.State
	}

	endpoints := connectors.BuiltinEndpointRegistry()
	pipes := make([]advisor.LivePipe, 0, len(cfg.Backends))
	installedSet := map[string]bool{}

	for _, b := range cfg.Backends {
		managed := hasManagedRuntime(cfg, b.ID)
		tags := s.ComputeBackendDisplayTags(b)
		state := rtStateByID[b.ID]
		if !managed {
			state = "external"
		} else if state == "" {
			state = "stopped"
		}

		supportedPipelines := make([]string, 0, 4)
		for _, p := range builtinPipelines {
			op, err := endpoints.Resolve(b.Provider, p.RequiredOperation)
			if err == nil && op.RequestSchema != nil && op.ResponseSchema != nil {
				supportedPipelines = append(supportedPipelines, p.ID)
			}
		}

		lp := advisor.LivePipe{
			BackendID:          b.ID,
			Name:               b.Name,
			DisplayLabel:       tags.DisplayLabel,
			Provider:           b.Provider,
			ComputeTag:         tags.ComputeTag,
			State:              state,
			Managed:            managed,
			Enabled:            b.Enabled,
			SupportedPipelines: supportedPipelines,
		}

		if managed {
			switch strings.ToLower(b.Provider) {
			case "ollama":
				installedSet["sci-ml/romy-ollama"] = true
			case "llama.cpp":
				installedSet["sci-ml/romy-llama-cpp"] = true
			case "comfyui":
				installedSet["comfyui"] = true
			}
		}

		// Strictly skip all network queries for external or disabled backends.
		if managed && b.Enabled {
			listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			models, err := s.ListModels(listCtx, b.ID)
			cancel()
			if err == nil {
				for _, m := range models {
					mid := strings.TrimSpace(m.Model)
					if mid == "" {
						mid = strings.TrimSpace(m.Name)
					}
					if mid != "" {
						lp.InstalledModels = append(lp.InstalledModels, mid)
						installedSet[strings.ToLower(mid)] = true
					}
				}
			}
			if adapter, ok := s.providerAdapter(b.Provider); ok {
				runCtx, runCancel := context.WithTimeout(ctx, 5*time.Second)
				running, runErr := adapter.RunningModels(runCtx, config.Backend(b))
				runCancel()
				if runErr == nil {
					lp.ActiveModelCount = len(running)
					for _, rm := range running {
						name := strings.TrimSpace(rm.Model)
						if name == "" {
							name = strings.TrimSpace(rm.Name)
						}
						if name != "" {
							lp.ActiveModels = append(lp.ActiveModels, name)
						}
						lp.ActiveVRAMBytes += rm.SizeVRAM
					}
				}
			}
		}
		pipes = append(pipes, lp)
	}
	// Also recognize downloaded ComfyUI checkpoints & completed ComfyUI install on disk.
	// Require the completion marker (written only after venv + PyTorch + runtime registration)
	// so an interrupted partial git clone is never falsely reported as Installed.
	layout := currentStorageLayout(cfg)
	if layout.ComfyUI != "" {
		if _, err := os.Stat(filepath.Join(layout.ComfyUI, ".romy-installed")); err == nil {
			installedSet["comfyui"] = true
		}
	}
	if layout.ComfyUIModels != "" {
		if entries, err := os.ReadDir(filepath.Join(layout.ComfyUIModels, "checkpoints")); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					installedSet[strings.ToLower(e.Name())] = true
				}
			}
		}
	}

	return pipes, installedSet
}
