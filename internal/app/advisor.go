package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"romy/internal/advisor"
	"romy/internal/config"
	"romy/internal/connectors"
)

type installedModelInfo struct {
	Ref       string
	Provider  string
	SizeBytes uint64
}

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
// against the host's live detected hardware and available adapters. Non-builtin
// models that are installed in Romy's managed store or actively downloading
// (e.g. pulled from the Ollama Library) are dynamically included so they show
// live status, size, and hardware compatibility in the Software Center.
func (s *Service) AdvisorCatalog(ctx context.Context, categoryFilter string) AdvisorCatalogResponse {
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	_, installedSet, installedMeta := s.collectLivePipesWithMeta(ctx)
	adapters := s.availableAdapterMap()

	all := advisor.EvaluateCatalog(profile, installedSet, adapters)
	all = s.appendDynamicCatalogModels(all, profile, installedSet, installedMeta, adapters)
	s.annotateCatalogInstallStates(all)
	advisor.SortCatalogResults(all)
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

func canonicalModelRef(ref string) string {
	r := strings.ToLower(strings.TrimSpace(ref))
	r = strings.TrimPrefix(r, "model:")
	r = strings.TrimSuffix(r, ":latest")
	return r
}

func (s *Service) appendDynamicCatalogModels(
	all []advisor.CatalogFitResult,
	profile advisor.HardwareProfile,
	installedSet map[string]bool,
	installedMeta map[string]installedModelInfo,
	adapters map[string]bool,
) []advisor.CatalogFitResult {
	covered := make(map[string]bool, len(all)+len(installedMeta))
	for _, it := range all {
		if k := canonicalModelRef(it.Item.InstallRef); k != "" {
			covered[k] = true
		}
		if k := canonicalModelRef(it.Item.ID); k != "" {
			covered[k] = true
		}
	}

	// 1. Add non-builtin models already installed on Romy-managed pipes (sorted deterministically).
	keys := make([]string, 0, len(installedMeta))
	for k := range installedMeta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		info := installedMeta[k]
		canon := canonicalModelRef(info.Ref)
		if canon == "" || covered[canon] {
			continue
		}
		covered[canon] = true
		dyn := advisor.SynthesizeCustomModelCatalogItem(info.Provider, info.Ref, info.SizeBytes)
		all = append(all, advisor.EvaluateCatalogItem(dyn, profile, installedSet, adapters))
	}

	// 2. Add non-builtin models actively downloading or recently failed (e.g. Ollama Library pulls).
	if s.Jobs != nil {
		for _, j := range s.Jobs.List("", 50) {
			if j.Type != "model.install" {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(j.Status))
			if st != "queued" && st != "running" && st != "cancelling" && st != "failed" {
				continue
			}
			modelRef := strings.TrimSpace(j.Model)
			canon := canonicalModelRef(modelRef)
			if canon == "" || covered[canon] {
				continue
			}
			covered[canon] = true
			var weight uint64
			if j.BytesTotal > 0 {
				weight = uint64(j.BytesTotal)
			}
			dyn := advisor.SynthesizeOllamaCatalogItem(modelRef, weight)
			all = append(all, advisor.EvaluateCatalogItem(dyn, profile, installedSet, adapters))
		}
	}

	return all
}

// annotateCatalogInstallStates enriches each catalog entry with live job
// progress ("installing", "failed", or "installed") so Software Center UI
// updates live while downloads/installs run.
func (s *Service) annotateCatalogInstallStates(items []advisor.CatalogFitResult) {
	var recentJobs []struct {
		id       string
		typ      string
		name     string
		model    string
		status   string
		progress float64
		message  string
		errText  string
	}
	if s.Jobs != nil {
		for _, j := range s.Jobs.List("", 50) {
			if j.Type != "catalog.install" && j.Type != "model.install" {
				continue
			}
			recentJobs = append(recentJobs, struct {
				id       string
				typ      string
				name     string
				model    string
				status   string
				progress float64
				message  string
				errText  string
			}{
				id:       j.ID,
				typ:      j.Type,
				name:     strings.ToLower(strings.TrimSpace(j.Name)),
				model:    strings.ToLower(strings.TrimSpace(j.Model)),
				status:   strings.ToLower(strings.TrimSpace(j.Status)),
				progress: j.Progress,
				message:  strings.TrimSpace(j.Message),
				errText:  strings.TrimSpace(j.Error),
			})
		}
	}

	for i := range items {
		it := &items[i]
		if it.AlreadyInstalled {
			it.InstallState = "installed"
			continue
		}
		idLow := strings.ToLower(strings.TrimSpace(it.Item.ID))
		refLow := strings.ToLower(strings.TrimSpace(it.Item.InstallRef))
		refCanon := canonicalModelRef(it.Item.InstallRef)
		nameLow := strings.ToLower(strings.TrimSpace(it.Item.Name))

		// s.Jobs.List returns newest jobs first; pick the most recent matching job.
		for _, j := range recentJobs {
			jCanon := canonicalModelRef(j.model)
			matched := false
			if j.model != "" && (j.model == idLow || j.model == refLow || (refCanon != "" && jCanon == refCanon)) {
				matched = true
			} else if idLow == "runtime:comfyui" && strings.Contains(j.name, "comfyui") {
				matched = true
			} else if nameLow != "" && strings.Contains(j.name, nameLow) {
				matched = true
			}
			if !matched {
				continue
			}
			switch j.status {
			case "queued", "running":
				it.InstallState = "installing"
				it.InstallJobID = j.id
				it.InstallProgress = j.progress
				it.InstallMessage = j.message
			case "cancelling":
				it.InstallState = "cancelling"
				it.InstallJobID = j.id
				it.InstallProgress = j.progress
				it.InstallMessage = "Cancelling download…"
			case "failed":
				it.InstallState = "failed"
				if j.errText != "" {
					it.InstallMessage = j.errText
				} else {
					it.InstallMessage = j.message
				}
			}
			break
		}
	}
}

// AdvisorReview builds Coach's complete audit of the installed model store:
// workflow breakdown per model, overlap detection, reclaimable space, and an
// optional concise Coach LLM summary when a managed Coach pipe is available.
func (s *Service) AdvisorReview(ctx context.Context) advisor.ModelStoreReview {
	cat := s.AdvisorCatalog(ctx, "")
	cfg := s.Config.Snapshot()
	assignMap := make(map[string]string, len(cfg.Assignments))
	for capID, a := range cfg.Assignments {
		if strings.TrimSpace(a.Model) != "" {
			assignMap[capID] = a.Model
		}
	}
	rev := advisor.BuildModelStoreReview(cat.HardwareProfile, cat.Items, assignMap)

	// Optionally ask Coach for a concise, friendly 3-sentence workflow summary.
	if rev.InstalledCount > 0 {
		runner := serviceModelRunner{svc: s}
		var b strings.Builder
		fmt.Fprintf(&b, "Host hardware: %s\nInstalled models (%d):\n", rev.HardwareTier, rev.InstalledCount)
		for _, it := range rev.Items {
			fmt.Fprintf(&b, "- %s (%s, %.1f GiB, pipes: %s, verdict: %s): %s\n",
				it.Name, it.RoleLabel, float64(it.SizeBytes)/(1024*1024*1024),
				strings.Join(it.CompatiblePipes, "/"), it.Verdict, it.VerdictReason)
		}
		if len(rev.Overlaps) > 0 {
			b.WriteString("\nDetected overlaps:\n")
			for _, ov := range rev.Overlaps {
				fmt.Fprintf(&b, "- %s: keep %s, trim %s (saves %.1f GiB)\n",
					ov.GroupLabel, ov.KeepSuggestion, strings.Join(ov.TrimSuggestions, ", "),
					float64(ov.ReclaimableBytes)/(1024*1024*1024))
			}
		}
		cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		sys := `You are Romy's Coach reviewing the user's installed local AI model store.
Write a warm, personable, grounded 3-4 sentence plain-English summary (neither overly eager nor clinical) highlighting:
1) How well their current models cover their workflows (chat, coding, images, Coach routing),
2) Any overlapping or oversized models they can safely trim to save SSD space, and
3) One practical tip to keep their setup fast. No markdown headings or filler.`
		if res, err := runner.RunRolePrompt(cCtx, "coach.advise", sys, b.String(), 220); err == nil {
			if txt := strings.TrimSpace(res.Content); txt != "" {
				rev.CoachSummary = txt
				rev.UsedCoachLLM = true
				rev.CoachModelUsed = res.Model
			}
		}
	}
	return rev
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

// totalDedicatedVRAMBytes adds distinct dedicated GPU memory budgets. Taking
// only the largest card incorrectly treats multi-GPU hosts (for example, two
// 24 GiB cards) as single-card systems and can force large models onto CPU.
func totalDedicatedVRAMBytes(pipes []advisor.DetectedComputePipe) uint64 {
	var total uint64
	for _, pipe := range pipes {
		if pipe.MemoryBasis == "dedicated_vram" && pipe.VRAMTotalBytes > 0 {
			total += pipe.VRAMTotalBytes
		}
	}
	return total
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
	pipes, installedSet, _ := s.collectLivePipesWithMeta(ctx)
	return pipes, installedSet
}

func (s *Service) collectLivePipesWithMeta(ctx context.Context) ([]advisor.LivePipe, map[string]bool, map[string]installedModelInfo) {
	cfg := s.Config.Snapshot()
	rtSnap := s.RuntimeSnapshot()
	rtStateByID := make(map[string]string, len(rtSnap.Providers))
	for _, p := range rtSnap.Providers {
		rtStateByID[p.BackendID] = p.State
	}

	endpoints := connectors.BuiltinEndpointRegistry()
	pipes := make([]advisor.LivePipe, 0, len(cfg.Backends))
	installedSet := map[string]bool{}
	installedMeta := map[string]installedModelInfo{}

	hwCtx, hwCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	hwProf := advisor.BuildHardwareProfile(s.Hardware(hwCtx))
	hwCancel()
	discreteVRAMBytes := totalDedicatedVRAMBytes(hwProf.DetectedPipes)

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

		var pipeVRAM uint64
		ctLow := strings.ToLower(tags.ComputeTag)
		if strings.Contains(ctLow, "cuda") || (strings.Contains(ctLow, "gpu") && !strings.Contains(ctLow, "igpu")) {
			pipeVRAM = discreteVRAMBytes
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
			VRAMBytes:          pipeVRAM,
			ModelSizes:         map[string]uint64{},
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
						if m.Size > 0 {
							lp.ModelSizes[mid] = uint64(m.Size)
						}
						lowMid := strings.ToLower(mid)
						installedSet[lowMid] = true
						canon := canonicalModelRef(mid)
						if existing, exists := installedMeta[canon]; !exists || (existing.SizeBytes == 0 && m.Size > 0) {
							var sz uint64
							if m.Size > 0 {
								sz = uint64(m.Size)
							}
							installedMeta[canon] = installedModelInfo{
								Ref:       mid,
								Provider:  b.Provider,
								SizeBytes: sz,
							}
						}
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
				if e.IsDir() {
					continue
				}
				name := strings.ToLower(e.Name())
				if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".tmp") {
					continue
				}
				if info, infoErr := e.Info(); infoErr == nil && info.Size() == 0 {
					continue
				}
				installedSet[name] = true
			}
		}
	}

	return pipes, installedSet, installedMeta
}
