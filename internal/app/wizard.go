package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"romy/internal/advisor"
	"romy/internal/config"
	"romy/internal/storage"
)

// WizardCapabilityOption represents one high-level capability checkbox shown in
// the Coach first-run Setup Wizard (Chat, Code, Image, Embeddings, Speech).
// Incompatible capabilities stay visible with Selectable=false and a clear reason.
type WizardCapabilityOption struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Selectable    bool   `json:"selectable"`
	DefaultOn     bool   `json:"default_on"`
	BestFitModel  string `json:"best_fit_model,omitempty"`
	BestFitName   string `json:"best_fit_name,omitempty"`
	Reason        string `json:"reason"`
	RequiresSetup string `json:"requires_setup,omitempty"`
}

// WizardPipePlan describes a compute pipe that either already exists as a
// Romy-managed pipe or will be provisioned automatically by the Setup Wizard.
type WizardPipePlan struct {
	BackendID       string            `json:"backend_id"`
	Name            string            `json:"name"`
	Provider        string            `json:"provider"`
	ComputeClass    string            `json:"compute_class"`
	BaseURL         string            `json:"base_url"`
	Port            int               `json:"port"`
	SharedStorePath string            `json:"shared_store_path"`
	AlreadyManaged  bool              `json:"already_managed"`
	WillCreate      bool              `json:"will_create"`
	AutoStart       bool              `json:"auto_start"`
	Environment     map[string]string `json:"environment,omitempty"`
	Summary         string            `json:"summary"`
}

// WizardPreviewRequest carries the user's choices from the Setup Wizard for
// a read-only preview before applying any changes.
type WizardPreviewRequest struct {
	StorageRoot           string   `json:"storage_root"`
	KeepExistingModelRoot bool     `json:"keep_existing_model_root,omitempty"`
	AssetArchivePath      string   `json:"asset_archive_path,omitempty"`
	SelectedCapabilities  []string `json:"selected_capabilities,omitempty"`
	CoachModelOverride    string   `json:"coach_model_override,omitempty"`
}

// WizardPreview separates the few decisions the user makes from everything
// Romy Core and Coach handle automatically.
type WizardPreview struct {
	StorageLayout        config.UnifiedStorageLayout `json:"storage_layout"`
	KeepExistingModels   bool                        `json:"keep_existing_models"`
	SelectedCapabilities []string                    `json:"selected_capabilities"`
	SelectedCoach        *advisor.CatalogFitResult   `json:"selected_coach,omitempty"`
	CoachAutoSelected    bool                        `json:"coach_auto_selected"`
	PlannedPipes         []WizardPipePlan            `json:"planned_pipes"`
	UserChoices          []string                    `json:"user_choices"`
	HandledAutomatically []string                    `json:"handled_automatically"`
	StorageBlockers      []string                    `json:"storage_blockers,omitempty"`
	Warnings             []string                    `json:"warnings,omitempty"`
}

// WizardApplyRequest applies the Setup Wizard plan through Core after explicit
// user approval.
type WizardApplyRequest struct {
	Approved              bool     `json:"approved"`
	StorageRoot           string   `json:"storage_root"`
	KeepExistingModelRoot bool     `json:"keep_existing_model_root,omitempty"`
	AssetArchivePath      string   `json:"asset_archive_path,omitempty"`
	SelectedCapabilities  []string `json:"selected_capabilities,omitempty"`
	CoachModelOverride    string   `json:"coach_model_override,omitempty"`
	AutoStartPipes        bool     `json:"auto_start_pipes"`
	PullCoachModel        bool     `json:"pull_coach_model"`
}

// WizardApplyResult reports every concrete action Core executed during setup.
type WizardApplyResult struct {
	StorageLayout        config.UnifiedStorageLayout `json:"storage_layout"`
	CreatedDirectories   []string                    `json:"created_directories"`
	RegisteredPipes      []string                    `json:"registered_pipes"`
	StartedPipes         []string                    `json:"started_pipes"`
	CoachStatus          string                      `json:"coach_status"` // assigned, pulling_and_will_auto_assign, pending_pipe_start, skipped
	CoachBackendID       string                      `json:"coach_backend_id,omitempty"`
	CoachModel           string                      `json:"coach_model,omitempty"`
	CoachJobID           string                      `json:"coach_job_id,omitempty"`
	UserChoices          []string                    `json:"user_choices"`
	HandledAutomatically []string                    `json:"handled_automatically"`
	Warnings             []string                    `json:"warnings,omitempty"`
}

// PreviewSetupWizard computes a complete read-only setup plan without touching
// config or creating directories on disk.
func (s *Service) PreviewSetupWizard(ctx context.Context, req WizardPreviewRequest) (WizardPreview, error) {
	cfg := s.Config.Snapshot()
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	livePipes, installedSet := s.collectLivePipes(ctx)
	adapters := s.availableAdapterMap()

	rootPath := strings.TrimSpace(req.StorageRoot)
	if rootPath == "" {
		rootPath = effectiveStorageRoot(cfg)
	}

	// Simulate ApplyUnifiedStorageRoot on a copy so preview is 100% read-only.
	simCfg := cfg
	simCfg.ModelStorage.Stores = append([]config.ProviderModelStore{}, cfg.ModelStorage.Stores...)
	layout, err := config.ApplyUnifiedStorageRoot(&simCfg, rootPath, req.KeepExistingModelRoot, req.AssetArchivePath)
	if err != nil {
		return WizardPreview{}, err
	}

	coachOptions := advisor.RecommendCoachModels(profile, installedSet, adapters)
	selectedCoach, autoSelected, coachWarn := selectWizardCoach(coachOptions, req.CoachModelOverride)

	catalogItems := advisor.EvaluateCatalog(profile, installedSet, adapters)
	capOptions := buildWizardCapabilities(catalogItems)
	selectedCaps := normalizeSelectedCapabilities(req.SelectedCapabilities, capOptions)

	plannedPipes := s.buildWizardPipePlans(cfg, profile, layout.OllamaModels)

	userChoices := []string{
		fmt.Sprintf("Unified storage root: %s (models, contexts, ComfyUI, runtimes, and workspace live together off the OS disk)", layout.Root),
	}
	if req.KeepExistingModelRoot && cfg.ModelStorage.Root.Path != "" {
		userChoices = append(userChoices, fmt.Sprintf("Model store kept at existing location: %s", layout.ModelsRoot))
	}
	if layout.AssetArchive != "" {
		userChoices = append(userChoices, fmt.Sprintf("Optional archive volume: %s", layout.AssetArchive))
	}
	if len(selectedCaps) > 0 {
		userChoices = append(userChoices, fmt.Sprintf("Enabled capabilities: %s (you can add or change models anytime in Sources & Catalog)", strings.Join(selectedCaps, ", ")))
	}
	if selectedCoach != nil {
		if autoSelected {
			userChoices = append(userChoices, fmt.Sprintf("Coach model: %s (auto-selected for your hardware — override anytime if desired)", selectedCoach.Item.Name))
		} else {
			userChoices = append(userChoices, fmt.Sprintf("Coach model override: %s", selectedCoach.Item.Name))
		}
	}

	handled := []string{
		fmt.Sprintf("Prepare unified subdirectories under %s: models/, contexts/, comfyui/, runtimes/, workspace/", layout.Root),
		fmt.Sprintf("Share one hardened Ollama model store (%s) across all compute pipes so models are never duplicated", layout.OllamaModels),
	}

	newPipeCount := 0
	existingPipeCount := 0
	for _, p := range plannedPipes {
		if p.WillCreate {
			newPipeCount++
		} else if p.AlreadyManaged {
			existingPipeCount++
		}
	}
	if newPipeCount > 0 {
		handled = append(handled, fmt.Sprintf("Configure %d new Romy-managed compute pipe(s) matched to your detected hardware (%s)", newPipeCount, profile.TierLabel))
	}
	if existingPipeCount > 0 {
		handled = append(handled, fmt.Sprintf("Preserve %d existing Romy-managed compute pipe(s) untouched", existingPipeCount))
	}
	if selectedCoach != nil {
		if selectedCoach.AlreadyInstalled {
			handled = append(handled, fmt.Sprintf("Automatically assign %s as your Romy Coach (already installed — no download needed)", selectedCoach.Item.InstallRef))
		} else {
			handled = append(handled, fmt.Sprintf("Download %s once into the shared store and automatically assign it as your Romy Coach", selectedCoach.Item.InstallRef))
		}
	}

	var storageBlockers []string
	if msg := storage.CheckPathWritable(layout.Root); msg != "" {
		storageBlockers = append(storageBlockers, msg)
	}
	if !req.KeepExistingModelRoot && layout.ModelsRoot != "" && !strings.HasPrefix(layout.ModelsRoot, layout.Root+string(filepath.Separator)) && layout.ModelsRoot != layout.Root {
		if msg := storage.CheckPathWritable(layout.ModelsRoot); msg != "" {
			storageBlockers = append(storageBlockers, msg)
		}
	}
	if layout.AssetArchive != "" {
		if msg := storage.CheckPathWritable(layout.AssetArchive); msg != "" {
			storageBlockers = append(storageBlockers, msg)
		}
	}

	var warnings []string
	if coachWarn != "" {
		warnings = append(warnings, coachWarn)
	}
	for _, lp := range livePipes {
		if !lp.Managed {
			warnings = append(warnings, fmt.Sprintf("External service %q (%s) is outside Romy's ownership and will not be touched", lp.Name, lp.BackendID))
		}
	}

	return WizardPreview{
		StorageLayout:        layout,
		KeepExistingModels:   req.KeepExistingModelRoot,
		SelectedCapabilities: selectedCaps,
		SelectedCoach:        selectedCoach,
		CoachAutoSelected:    autoSelected,
		PlannedPipes:         plannedPipes,
		UserChoices:          userChoices,
		HandledAutomatically: handled,
		StorageBlockers:      storageBlockers,
		Warnings:             warnings,
	}, nil
}

// ApplySetupWizard executes the explicitly approved unified storage + compute
// pipe + automatic Coach assignment flow inside Core.
func (s *Service) ApplySetupWizard(ctx context.Context, req WizardApplyRequest) (WizardApplyResult, error) {
	if !req.Approved {
		return WizardApplyResult{}, errors.New("approved=true is required before Romy applies Setup Wizard changes")
	}

	preview, err := s.PreviewSetupWizard(ctx, WizardPreviewRequest{
		StorageRoot:           req.StorageRoot,
		KeepExistingModelRoot: req.KeepExistingModelRoot,
		AssetArchivePath:      req.AssetArchivePath,
		SelectedCapabilities:  req.SelectedCapabilities,
		CoachModelOverride:    req.CoachModelOverride,
	})
	if err != nil {
		return WizardApplyResult{}, err
	}

	rootPath := strings.TrimSpace(req.StorageRoot)
	if rootPath == "" {
		rootPath = preview.StorageLayout.Root
	}

	var finalLayout config.UnifiedStorageLayout
	if err := s.Config.Update(func(c *config.Config) error {
		layout, applyErr := config.ApplyUnifiedStorageRoot(c, rootPath, req.KeepExistingModelRoot, req.AssetArchivePath)
		if applyErr != nil {
			return applyErr
		}
		finalLayout = layout
		return nil
	}); err != nil {
		return WizardApplyResult{}, fmt.Errorf("save unified storage settings: %w", err)
	}

	snap := s.Config.Snapshot()
	createdDirs, err := storage.PrepareUnifiedStorage(snap.Storage, snap.ModelStorage, true)
	if err != nil {
		return WizardApplyResult{}, fmt.Errorf("prepare unified storage directories: %w", err)
	}
	s.recordPreparedStoreOwnership()

	result := WizardApplyResult{
		StorageLayout:        finalLayout,
		CreatedDirectories:   createdDirs,
		RegisteredPipes:      []string{},
		StartedPipes:         []string{},
		CoachStatus:          "skipped",
		UserChoices:          preview.UserChoices,
		HandledAutomatically: preview.HandledAutomatically,
		Warnings:             append([]string{}, preview.Warnings...),
	}

	// When unifying models under the chosen top-level root (not keeping an older
	// model root), point existing Romy-managed Ollama and llama.cpp pipes at the
	// new shared model stores and restart/start managed Ollama pipes cleanly.
	if !req.KeepExistingModelRoot && strings.TrimSpace(finalLayout.OllamaModels) != "" {
		newOllamaStore := filepath.Clean(finalLayout.OllamaModels)
		newLlamaStore := filepath.Clean(finalLayout.LlamaCPPModels)
		updatedSet := map[string]bool{}
		if updateErr := s.Config.Update(func(c *config.Config) error {
			for i := range c.Runtime.Providers {
				rt := &c.Runtime.Providers[i]
				if !strings.EqualFold(rt.Management, "managed") {
					continue
				}
				var backend *config.Backend
				for j := range c.Backends {
					if c.Backends[j].ID == rt.BackendID {
						backend = &c.Backends[j]
						break
					}
				}
				if backend == nil {
					continue
				}
				switch strings.ToLower(backend.Provider) {
				case "ollama":
					if rt.Environment == nil {
						rt.Environment = map[string]string{}
					}
					prev := filepath.Clean(strings.TrimSpace(rt.Environment["OLLAMA_MODELS"]))
					if prev != newOllamaStore || filepath.Clean(strings.TrimSpace(backend.StoragePath)) != newOllamaStore {
						rt.Environment["OLLAMA_MODELS"] = newOllamaStore
						backend.StoragePath = newOllamaStore
						backend.StoragePathSource = "coach-wizard-shared-store"
						updatedSet[backend.ID] = true
					}
				case "llama.cpp":
					if newLlamaStore != "" && newLlamaStore != "." {
						changed := false
						if filepath.Clean(strings.TrimSpace(backend.StoragePath)) != newLlamaStore {
							backend.StoragePath = newLlamaStore
							backend.StoragePathSource = "coach-wizard-shared-store"
							changed = true
						}
						for k := 0; k < len(rt.Args); k++ {
							if (rt.Args[k] == "--models-dir" || rt.Args[k] == "--model-dir") && k+1 < len(rt.Args) {
								if filepath.Clean(rt.Args[k+1]) != newLlamaStore {
									rt.Args[k+1] = newLlamaStore
									changed = true
								}
							}
						}
						if changed {
							updatedSet[backend.ID] = true
						}
					}
				}
			}
			return nil
		}); updateErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Could not update existing managed compute pipes to %s: %v", newOllamaStore, updateErr))
		} else {
			rtSnap := s.RuntimeSnapshot()
			stateByID := map[string]string{}
			for _, st := range rtSnap.Providers {
				stateByID[st.BackendID] = st.State
			}
			snapAfter := s.Config.Snapshot()
			for _, rt := range snapAfter.Runtime.Providers {
				if !strings.EqualFold(rt.Management, "managed") {
					continue
				}
				var backend *config.Backend
				for j := range snapAfter.Backends {
					if snapAfter.Backends[j].ID == rt.BackendID {
						backend = &snapAfter.Backends[j]
						break
					}
				}
				if backend == nil || !backend.Enabled {
					continue
				}
				st := stateByID[rt.BackendID]
				if updatedSet[rt.BackendID] && st == "running" {
					_ = s.StopRuntime(ctx, rt.BackendID)
					if req.AutoStartPipes {
						if _, startErr := s.StartRuntime(ctx, rt.BackendID); startErr != nil {
							result.Warnings = append(result.Warnings, fmt.Sprintf("Re-pointed %s to new store, but restart failed: %v", rt.BackendID, startErr))
						} else {
							result.StartedPipes = append(result.StartedPipes, rt.BackendID)
						}
					}
				} else if req.AutoStartPipes && strings.EqualFold(backend.Provider, "ollama") && st != "running" {
					// Ensure stopped/exited managed Ollama pipes are started so
					// shared-store downloads and Coach assignment work immediately.
					if _, startErr := s.StartRuntime(ctx, rt.BackendID); startErr != nil {
						result.Warnings = append(result.Warnings, fmt.Sprintf("Could not start managed pipe %s: %v", rt.BackendID, startErr))
					} else {
						result.StartedPipes = append(result.StartedPipes, rt.BackendID)
					}
				}
			}
		}
	}

	// Register any missing detected compute pipes wired to the shared model store.
	ollamaExec := "ollama"
	if resolved, lookErr := exec.LookPath("ollama"); lookErr == nil && resolved != "" {
		ollamaExec = resolved
	}

	for _, plan := range preview.PlannedPipes {
		if !plan.WillCreate {
			continue
		}
		backend := config.Backend{
			ID:                plan.BackendID,
			Name:              plan.Name,
			Provider:          plan.Provider,
			BaseURL:           plan.BaseURL,
			Enabled:           true,
			ExecutionTarget:   plan.ComputeClass,
			StoragePath:       plan.SharedStorePath,
			StoragePathSource: "coach-wizard-shared-store",
		}
		if addErr := s.AddBackend(backend); addErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Skipped registering pipe %s: %v", plan.BackendID, addErr))
			continue
		}
		env := make(map[string]string, len(plan.Environment))
		for k, v := range plan.Environment {
			env[k] = v
		}
		rt := config.ProviderRuntime{
			BackendID:   plan.BackendID,
			Management:  "managed",
			Executable:  ollamaExec,
			Args:        []string{"serve"},
			Environment: env,
			AutoStart:   plan.AutoStart,
		}
		if regErr := s.RegisterRuntime(rt); regErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Pipe %s registered but runtime setup failed: %v", plan.BackendID, regErr))
			continue
		}
		result.RegisteredPipes = append(result.RegisteredPipes, plan.BackendID)

		if req.AutoStartPipes {
			if _, startErr := s.StartRuntime(ctx, plan.BackendID); startErr != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("Pipe %s created but could not start automatically: %v", plan.BackendID, startErr))
			} else {
				result.StartedPipes = append(result.StartedPipes, plan.BackendID)
			}
		}
	}

	// Automatically wire the Coach model without requiring manual user assignment.
	if preview.SelectedCoach != nil {
		coachModel := preview.SelectedCoach.Item.InstallRef
		targetBackendID, targetRunning := s.pickPrimaryCoachBackend(ctx, preview.SelectedCoach.Item.Provider)
		result.CoachModel = coachModel
		result.CoachBackendID = targetBackendID

		if targetBackendID == "" {
			result.CoachStatus = "pending_pipe_start"
			result.Warnings = append(result.Warnings, "No enabled Romy-managed pipe is available yet to assign the Coach model.")
		} else if err := s.Assign("coach.advise", targetBackendID, coachModel); err == nil {
			result.CoachStatus = "assigned"
		} else if req.PullCoachModel && targetRunning {
			job, pullErr := s.InstallModelAndAssign(targetBackendID, coachModel, "coach.advise", true)
			if pullErr != nil {
				result.CoachStatus = "pending_pipe_start"
				result.Warnings = append(result.Warnings, fmt.Sprintf("Could not start automatic Coach download (%s): %v", coachModel, pullErr))
			} else {
				result.CoachStatus = "pulling_and_will_auto_assign"
				result.CoachJobID = job.ID
			}
		} else {
			result.CoachStatus = "pending_pipe_start"
			result.Warnings = append(result.Warnings, fmt.Sprintf("Coach model %s will be assigned once pipe %s is running and has the model.", coachModel, targetBackendID))
		}
	}

	return result, nil
}

func effectiveStorageRoot(cfg config.Config) string {
	if p := strings.TrimSpace(cfg.Storage.Root.Path); p != "" {
		return p
	}
	return config.DefaultDataDir()
}

func currentStorageLayout(cfg config.Config) config.UnifiedStorageLayout {
	root := effectiveStorageRoot(cfg)
	layout, err := config.DeriveUnifiedStorageLayout(root)
	if err != nil {
		layout = config.UnifiedStorageLayout{Root: root}
	}
	if p := strings.TrimSpace(cfg.ModelStorage.Root.Path); p != "" {
		layout.ModelsRoot = p
		if s, sErr := config.SuggestedProviderStorePath(p, "ollama"); sErr == nil {
			layout.OllamaModels = s
		}
		if s, sErr := config.SuggestedProviderStorePath(p, "llama.cpp"); sErr == nil {
			layout.LlamaCPPModels = s
		}
		if s, sErr := config.SuggestedProviderStorePath(p, "comfyui"); sErr == nil {
			layout.ComfyUIModels = s
		}
	}
	for _, st := range cfg.ModelStorage.Stores {
		if !st.Enabled {
			continue
		}
		switch strings.ToLower(st.Provider) {
		case "ollama":
			layout.OllamaModels = st.Path
		case "llama.cpp":
			layout.LlamaCPPModels = st.Path
		case "comfyui":
			layout.ComfyUIModels = st.Path
		}
	}
	if p := strings.TrimSpace(cfg.Storage.Contexts.Path); p != "" {
		layout.Contexts = p
	}
	if p := strings.TrimSpace(cfg.Storage.ComfyUI.Path); p != "" {
		layout.ComfyUI = p
	}
	if p := strings.TrimSpace(cfg.Storage.Runtimes.Path); p != "" {
		layout.Runtimes = p
	}
	if p := strings.TrimSpace(cfg.Storage.FastWorkspace.Path); p != "" {
		layout.FastWorkspace = p
	}
	if p := strings.TrimSpace(cfg.Storage.RenderStaging.Path); p != "" {
		layout.RenderStaging = p
	}
	if p := strings.TrimSpace(cfg.Storage.Projects.Path); p != "" {
		layout.Projects = p
	}
	if p := strings.TrimSpace(cfg.Storage.DocumentIntake.Path); p != "" {
		layout.DocumentIntake = p
	}
	if p := strings.TrimSpace(cfg.Storage.KnowledgeBase.Path); p != "" {
		layout.KnowledgeBase = p
	}
	if cfg.Storage.AssetArchive.Enabled && strings.TrimSpace(cfg.Storage.AssetArchive.Path) != "" {
		layout.AssetArchive = cfg.Storage.AssetArchive.Path
	}
	return layout
}

func selectWizardCoach(options []advisor.CatalogFitResult, override string) (*advisor.CatalogFitResult, bool, string) {
	override = strings.TrimSpace(override)
	if override != "" {
		for i := range options {
			if strings.EqualFold(options[i].Item.InstallRef, override) || strings.EqualFold(options[i].Item.ID, override) {
				if options[i].Selectable {
					chosen := options[i]
					return &chosen, false, ""
				}
				return pickRecommendedCoach(options), true, fmt.Sprintf("Requested Coach override %q does not fit this host (%s); fell back to auto-selected Coach", override, options[i].Reason)
			}
		}
	}
	return pickRecommendedCoach(options), true, ""
}

func pickRecommendedCoach(options []advisor.CatalogFitResult) *advisor.CatalogFitResult {
	// 1. Prefer the hardware-recommended Coach (e.g. qwen2.5:3b) when already installed.
	for i := range options {
		if options[i].Selectable && options[i].AlreadyInstalled && strings.EqualFold(options[i].Compatibility, "recommended") {
			chosen := options[i]
			return &chosen
		}
	}
	// 2. Otherwise pick the top hardware-recommended Coach so novice users always
	// get a reliable Coach (qwen2.5:3b) rather than settling for an inferior tiny model.
	for i := range options {
		if options[i].Selectable && strings.EqualFold(options[i].Compatibility, "recommended") {
			chosen := options[i]
			return &chosen
		}
	}
	// 3. Fallback to the highest-capability installed selectable Coach model.
	bestInstalled := -1
	for i := range options {
		if options[i].Selectable && options[i].AlreadyInstalled {
			if bestInstalled < 0 || options[i].Item.WeightBytes > options[bestInstalled].Item.WeightBytes {
				bestInstalled = i
			}
		}
	}
	if bestInstalled >= 0 {
		chosen := options[bestInstalled]
		return &chosen
	}
	// 4. Fallback to any selectable Coach model.
	for i := range options {
		if options[i].Selectable {
			chosen := options[i]
			return &chosen
		}
	}
	return nil
}

func buildWizardCapabilities(catalog []advisor.CatalogFitResult) []WizardCapabilityOption {
	specs := []struct {
		id          string
		category    string
		title       string
		description string
		defaultOn   bool
		extra       string
	}{
		{"chat", "chat", "Everyday Chat & Writing", "General conversation, summarizing, brainstorming, and Q&A.", true, ""},
		{"code", "code", "Coding & Debugging", "Writing, refactoring, and explaining code with syntax-highlighted output.", true, ""},
		{"image", "image", "Image Generation (ComfyUI)", "Generate images locally using ComfyUI workflows and checkpoints stored in your unified models folder.", false, "Requires ComfyUI runtime"},
		{"embeddings", "embeddings", "Search & Knowledge Embeddings", "Local vector embeddings for document search and Knowledge Library.", true, ""},
		{"speech", "speech", "Voice & Speech (STT / TTS)", "Speech-to-text transcription and natural voice output.", false, "Speech connector adapter"},
	}

	out := make([]WizardCapabilityOption, 0, len(specs))
	for _, spec := range specs {
		opt := WizardCapabilityOption{
			ID:            spec.id,
			Title:         spec.title,
			Description:   spec.description,
			DefaultOn:     spec.defaultOn,
			RequiresSetup: spec.extra,
		}
		var best *advisor.CatalogFitResult
		var firstReason string
		for i := range catalog {
			item := catalog[i]
			if !strings.EqualFold(item.Item.Category, spec.category) {
				continue
			}
			if item.Selectable {
				itemRec := strings.EqualFold(item.Compatibility, "recommended")
				bestRec := best != nil && strings.EqualFold(best.Compatibility, "recommended")
				if best == nil || (itemRec && !bestRec) || (item.AlreadyInstalled && !best.AlreadyInstalled) {
					c := item
					best = &c
				}
			} else if firstReason == "" {
				firstReason = item.Reason
			}
		}
		if best != nil {
			opt.Selectable = true
			opt.BestFitModel = best.Item.InstallRef
			opt.BestFitName = best.Item.Name
			opt.Reason = best.Reason
		} else {
			opt.Selectable = false
			opt.DefaultOn = false
			if firstReason != "" {
				opt.Reason = firstReason
			} else {
				opt.Reason = "No compatible models or adapters available for this capability on this hardware"
			}
		}
		out = append(out, opt)
	}
	return out
}

func normalizeSelectedCapabilities(requested []string, available []WizardCapabilityOption) []string {
	selectable := map[string]bool{}
	defaults := []string{}
	for _, opt := range available {
		if opt.Selectable {
			selectable[opt.ID] = true
			if opt.DefaultOn {
				defaults = append(defaults, opt.ID)
			}
		}
	}
	if len(requested) == 0 {
		return defaults
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(requested))
	for _, r := range requested {
		id := strings.ToLower(strings.TrimSpace(r))
		if selectable[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Service) buildWizardPipePlans(cfg config.Config, profile advisor.HardwareProfile, sharedOllamaStore string) []WizardPipePlan {
	plans := make([]WizardPipePlan, 0, len(cfg.Backends)+len(profile.DetectedPipes))
	usedPorts := map[int]bool{}
	usedIDs := map[string]bool{}
	existingManagedOllamaTargets := map[string]bool{}

	for _, b := range cfg.Backends {
		usedIDs[strings.ToLower(b.ID)] = true
		if port := extractURLPort(b.BaseURL); port > 0 {
			usedPorts[port] = true
		}
		if hasManagedRuntime(cfg, b.ID) {
			tags := s.ComputeBackendDisplayTags(b)
			effectiveTarget := normalizeTargetClass(b.ExecutionTarget)
			if effectiveTarget == "auto" {
				effectiveTarget = normalizeTargetClass(tags.ComputeTag)
			}
			if strings.EqualFold(b.Provider, "ollama") {
				existingManagedOllamaTargets[effectiveTarget] = true
			}
			plans = append(plans, WizardPipePlan{
				BackendID:       b.ID,
				Name:            b.Name,
				Provider:        b.Provider,
				ComputeClass:    effectiveTarget,
				BaseURL:         b.BaseURL,
				Port:            extractURLPort(b.BaseURL),
				SharedStorePath: b.StoragePath,
				AlreadyManaged:  true,
				WillCreate:      false,
				Summary:         "Existing Romy-managed pipe (preserved)",
			})
		}
	}

	nextPort := 11434
	allocPort := func(preferred int) int {
		if preferred > 0 && !usedPorts[preferred] {
			usedPorts[preferred] = true
			return preferred
		}
		for usedPorts[nextPort] {
			nextPort++
		}
		p := nextPort
		usedPorts[p] = true
		nextPort++
		return p
	}

	for _, dp := range profile.DetectedPipes {
		normClass := normalizeTargetClass(dp.ComputeClass)
		if existingManagedOllamaTargets[normClass] {
			continue
		}
		port := allocPort(dp.RecommendedPort)
		baseID := "ollama-" + normClass
		id := baseID
		for suffix := 2; usedIDs[strings.ToLower(id)]; suffix++ {
			id = fmt.Sprintf("%s-%d", baseID, suffix)
		}
		usedIDs[strings.ToLower(id)] = true

		env := map[string]string{
			"OLLAMA_HOST":   fmt.Sprintf("127.0.0.1:%d", port),
			"OLLAMA_MODELS": filepath.Clean(sharedOllamaStore),
		}
		switch normClass {
		case "cuda":
			env["CUDA_VISIBLE_DEVICES"] = "0"
		case "vulkan":
			env["OLLAMA_VULKAN"] = "1"
			env["CUDA_VISIBLE_DEVICES"] = "-1"
			env["ROCR_VISIBLE_DEVICES"] = "-1"
		case "cpu":
			env["OLLAMA_NUM_GPU"] = "0"
			env["OLLAMA_VULKAN"] = "0"
			env["CUDA_VISIBLE_DEVICES"] = "-1"
			env["ROCR_VISIBLE_DEVICES"] = "-1"
		}

		plans = append(plans, WizardPipePlan{
			BackendID:       id,
			Name:            fmt.Sprintf("Ollama (%s)", strings.ToUpper(normClass)),
			Provider:        "ollama",
			ComputeClass:    dp.ComputeClass,
			BaseURL:         fmt.Sprintf("http://127.0.0.1:%d", port),
			Port:            port,
			SharedStorePath: filepath.Clean(sharedOllamaStore),
			AlreadyManaged:  false,
			WillCreate:      true,
			AutoStart:       true,
			Environment:     env,
			Summary:         fmt.Sprintf("%s — wired to shared locked model store", dp.Summary),
		})
	}
	return plans
}

func normalizeTargetClass(target string) string {
	lower := strings.ToLower(strings.TrimSpace(target))
	switch {
	case lower == "cuda" || lower == "gpu" || strings.Contains(lower, "cuda"):
		return "cuda"
	case lower == "vulkan" || lower == "igpu" || strings.Contains(lower, "vulkan"):
		return "vulkan"
	case lower == "rocm" || strings.Contains(lower, "rocm"):
		return "rocm"
	case lower == "cpu":
		return "cpu"
	default:
		return "auto"
	}
}

func extractURLPort(raw string) int {
	idx := strings.LastIndex(raw, ":")
	if idx < 0 || idx+1 >= len(raw) {
		return 0
	}
	portStr := strings.TrimRight(raw[idx+1:], "/")
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)
	return port
}

func (s *Service) pickPrimaryCoachBackend(ctx context.Context, provider string) (string, bool) {
	cfg := s.Config.Snapshot()
	rtSnap := s.RuntimeSnapshot()
	stateByID := map[string]string{}
	for _, p := range rtSnap.Providers {
		stateByID[p.BackendID] = p.State
	}

	var fallbackID string
	var fallbackRunning bool
	bestScore := -1
	bestID := ""
	bestRunning := false

	for _, b := range cfg.Backends {
		if !b.Enabled || !hasManagedRuntime(cfg, b.ID) {
			continue
		}
		if provider != "" && !strings.EqualFold(b.Provider, provider) {
			continue
		}
		running := stateByID[b.ID] == "running"
		score := 0
		if running {
			score += 100
		}
		switch normalizeTargetClass(b.ExecutionTarget) {
		case "cuda":
			score += 40
		case "rocm":
			score += 35
		case "vulkan":
			score += 25
		case "cpu":
			score += 10
		}
		if score > bestScore {
			bestScore = score
			bestID = b.ID
			bestRunning = running
		}
		if fallbackID == "" {
			fallbackID = b.ID
			fallbackRunning = running
		}
	}
	if bestID != "" {
		return bestID, bestRunning
	}
	return fallbackID, fallbackRunning
}
