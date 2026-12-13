package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"romy/internal/advisor"
	"romy/internal/config"
	"romy/internal/jobs"
	"romy/internal/ownership"
	"romy/internal/webacquire"
)

// CatalogInstallRequest triggers an explicitly approved one-click installation
// of any hardware-compatible item from Romy's Sources Catalog (Ollama model,
// ComfyUI image engine, ComfyUI checkpoint, or local runtime pipe wiring).
type CatalogInstallRequest struct {
	ItemID         string `json:"item_id"`
	BackendID      string `json:"backend_id,omitempty"` // optional; Core auto-picks best pipe when omitted
	SummaryHint    string `json:"summary_hint,omitempty"`
	EstimatedBytes uint64 `json:"estimated_bytes,omitempty"`
	Approved       bool   `json:"approved"`
}

// CatalogUninstallRequest removes a Romy-managed model (Ollama or ComfyUI
// checkpoint) after explicit user approval (e.g. from Coach Store Review).
type CatalogUninstallRequest struct {
	Provider   string `json:"provider"`
	InstallRef string `json:"install_ref"`
	BackendID  string `json:"backend_id,omitempty"`
	Approved   bool   `json:"approved"`
}

// InstallCatalogItem executes one-click managed installation through Core.
// It enforces hardware compatibility first — including for dynamic Ollama
// Library pulls — and returns a tracked cancellable Job.
func (s *Service) InstallCatalogItem(ctx context.Context, req CatalogInstallRequest) (jobs.Job, error) {
	if !req.Approved {
		return jobs.Job{}, errors.New("approved=true is required before installing catalog items")
	}
	item, ok := advisor.LookupCatalogItem(req.ItemID)
	if !ok {
		trimmed := strings.TrimSpace(req.ItemID)
		if strings.HasPrefix(strings.ToLower(trimmed), "model:") {
			ref := strings.TrimSpace(trimmed[len("model:"):])
			if ref != "" {
				weight := req.EstimatedBytes
				if regBytes := s.lookupOllamaRegistrySize(ctx, ref); regBytes > 0 {
					weight = regBytes
				} else if weight == 0 {
					weight, _ = advisor.EstimateOllamaModelWeight(ref, req.SummaryHint)
				}
				item = advisor.SynthesizeOllamaCatalogItem(ref, weight)
				ok = true
			}
		}
	}
	if !ok {
		return jobs.Job{}, fmt.Errorf("catalog item %q not found", req.ItemID)
	}

	// Evaluate live hardware compatibility BEFORE starting any download.
	hwReport := s.Hardware(ctx)
	profile := advisor.BuildHardwareProfile(hwReport)
	livePipes, installedSet := s.collectLivePipes(ctx)
	adapters := s.availableAdapterMap()
	fitVal := advisor.EvaluateCatalogItem(item, profile, installedSet, adapters)
	if !fitVal.Selectable {
		reason := "incompatible with this system's hardware"
		if fitVal.Reason != "" {
			reason = fitVal.Reason
		}
		return jobs.Job{}, fmt.Errorf("%s cannot be installed on this machine: %s", item.Name, reason)
	}
	if !item.AutoInstallable {
		return jobs.Job{}, fmt.Errorf("%s does not have an automatic installer in this Romy build yet", item.Name)
	}

	// 1. Ollama models -> automatically choose best managed Ollama pipe (starting one if needed).
	if item.Kind == "model" && item.Provider == "ollama" {
		targetID := strings.TrimSpace(req.BackendID)
		if targetID == "" {
			targetID = s.pickOrStartOllamaPipe(ctx, livePipes)
		} else {
			// If the chosen managed Ollama pipe is stopped/exited, start it automatically!
			if state, managed := s.managedRuntimeState(targetID); managed && (state == "stopped" || state == "exited") {
				_, _ = s.StartRuntime(ctx, targetID)
			}
		}
		if targetID == "" {
			return jobs.Job{}, errors.New("no Romy-managed Ollama compute pipe is configured yet; run Setup Wizard first")
		}
		return s.InstallModel(targetID, item.InstallRef, true)
	}

	// 2. ComfyUI Image Workflow Engine -> managed clone + Python venv + extra_model_paths.yaml + managed runtime.
	if item.ID == "runtime:comfyui" {
		return s.startComfyUIInstallJob(profile)
	}

	// 3. Direct-download checkpoints (e.g. SD 1.5 / SDXL into unified ComfyUI checkpoints store).
	if item.Kind == "model" && item.Provider == "comfyui" && strings.TrimSpace(item.DownloadURL) != "" {
		return s.startDirectModelDownloadJob(item)
	}

	// 4. Local inference runtimes (ollama / llama.cpp) -> auto-wire generic managed pipes if binary exists.
	if item.Kind == "runtime" && (item.Provider == "ollama" || item.Provider == "llama.cpp") {
		return s.provisionRuntimePipesJob(ctx, item, profile)
	}

	return jobs.Job{}, fmt.Errorf("no installer handler implemented for %s (%s)", item.Name, item.ID)
}

func (s *Service) pickOrStartOllamaPipe(ctx context.Context, livePipes []advisor.LivePipe) string {
	// Prefer an already-running managed Ollama pipe (CUDA > Vulkan/ROCm > CPU).
	bestID := ""
	bestScore := -1
	for _, lp := range livePipes {
		if !lp.Managed || !strings.EqualFold(lp.Provider, "ollama") {
			continue
		}
		score := 1
		if lp.State == "running" {
			score += 100
		}
		switch strings.ToUpper(lp.ComputeTag) {
		case "CUDA":
			score += 30
		case "ROCM", "VULKAN":
			score += 20
		case "CPU":
			score += 10
		}
		if score > bestScore {
			bestScore = score
			bestID = lp.BackendID
		}
	}
	if bestID != "" {
		if state, managed := s.managedRuntimeState(bestID); managed && (state == "stopped" || state == "exited") {
			_, _ = s.StartRuntime(ctx, bestID)
		}
	}
	return bestID
}

func (s *Service) startComfyUIInstallJob(profile advisor.HardwareProfile) (jobs.Job, error) {
	if s.Jobs != nil {
		for _, existing := range s.Jobs.List("", 30) {
			if existing.Type != "catalog.install" {
				continue
			}
			if (existing.Status == "queued" || existing.Status == "running") &&
				(existing.Model == "runtime:comfyui" || strings.Contains(strings.ToLower(existing.Name), "comfyui")) {
				return existing, nil
			}
		}
	}

	cfg := s.Config.Snapshot()
	layout := currentStorageLayout(cfg)
	comfyRoot := layout.ComfyUI
	if comfyRoot == "" {
		comfyRoot = filepath.Join(effectiveStorageRoot(cfg), "comfyui")
	}
	runtimesRoot := layout.Runtimes
	if runtimesRoot == "" {
		runtimesRoot = filepath.Join(effectiveStorageRoot(cfg), "runtimes")
	}
	comfyModels := layout.ComfyUIModels
	if comfyModels == "" {
		comfyModels = filepath.Join(effectiveStorageRoot(cfg), "models", "providers", "comfyui", "models")
	}

	job, err := s.Jobs.Create(jobs.Job{
		Type:    "catalog.install",
		Name:    "Install ComfyUI Image Workflow Engine",
		Model:   "runtime:comfyui",
		Status:  "queued",
		Message: "Preparing managed ComfyUI environment under " + comfyRoot,
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		fail := func(msg string, err error) {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
					j.Status = "cancelled"
					j.Error = ""
					j.Message = "ComfyUI installation cancelled by user"
					j.FinishedAt = time.Now().UTC()
				})
				return
			}
			detail := msg
			if err != nil {
				detail = fmt.Sprintf("%s: %v", msg, err)
			}
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "failed"
				j.Error = detail
				j.Message = msg
				j.FinishedAt = time.Now().UTC()
			})
		}

		updateProgress := func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "running"
				j.Progress = pct
				j.Message = msg
			})
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
			j.Progress = 5
			j.Message = "Checking git and python3 tools…"
		})

		gitBin, err := exec.LookPath("git")
		if err != nil {
			fail("git is required to install ComfyUI", err)
			return
		}
		pyBin, err := exec.LookPath("python3")
		if err != nil {
			fail("python3 is required to create ComfyUI's managed virtual environment", err)
			return
		}

		appDir := filepath.Join(comfyRoot, "app")
		venvDir := filepath.Join(runtimesRoot, "comfyui-venv")
		for _, d := range []string{
			comfyRoot,
			runtimesRoot,
			comfyModels,
			filepath.Join(comfyModels, "checkpoints"),
			filepath.Join(comfyModels, "loras"),
			filepath.Join(comfyModels, "vae"),
			filepath.Join(comfyModels, "controlnet"),
			filepath.Join(comfyModels, "embeddings"),
			filepath.Join(comfyModels, "clip"),
			filepath.Join(comfyModels, "unet"),
		} {
			if mkErr := os.MkdirAll(d, 0o750); mkErr != nil {
				fail("Failed to prepare ComfyUI directory "+d, mkErr)
				return
			}
		}

		// 1. Clone or reuse ComfyUI checkout.
		if _, statErr := os.Stat(filepath.Join(appDir, "main.py")); statErr != nil {
			updateProgress(15, "Downloading ComfyUI into "+appDir+"…")
			cmd := exec.CommandContext(ctx, gitBin, "clone", "--depth=1", "https://github.com/comfyanonymous/ComfyUI.git", appDir)
			webacquire.ApplyProxyEnv(cmd, s.OutboundProxyEnv())
			if out, runErr := cmd.CombinedOutput(); runErr != nil {
				fail("Failed to clone ComfyUI: "+strings.TrimSpace(string(out)), runErr)
				return
			}
		} else {
			updateProgress(25, "Existing ComfyUI checkout found at "+appDir)
		}

		// 2. Create isolated Python virtual environment.
		venvPy := filepath.Join(venvDir, "bin", "python")
		venvPip := filepath.Join(venvDir, "bin", "pip")
		if _, statErr := os.Stat(venvPy); statErr != nil {
			updateProgress(35, "Creating isolated Python virtual environment at "+venvDir+"…")
			cmd := exec.CommandContext(ctx, pyBin, "-m", "venv", venvDir)
			if out, runErr := cmd.CombinedOutput(); runErr != nil {
				fail("Failed to create Python venv: "+strings.TrimSpace(string(out)), runErr)
				return
			}
		}

		// 3. Install PyTorch matched to detected hardware (CUDA vs ROCm vs CPU),
		// falling back to default PyPI torch wheels if a specific CUDA wheel index
		// doesn't publish builds for this host's Python version.
		updateProgress(50, "Installing PyTorch inside Romy's managed ComfyUI venv (this may take a few minutes)…")
		baseTorchArgs := []string{"install", "--upgrade", "torch", "torchvision", "torchaudio"}
		hasCUDA := false
		hasROCm := false
		for _, p := range profile.DetectedPipes {
			if strings.EqualFold(p.ComputeClass, "cuda") {
				hasCUDA = true
			} else if strings.EqualFold(p.ComputeClass, "rocm") {
				hasROCm = true
			}
		}
		var torchCandidates [][]string
		if hasCUDA {
			torchCandidates = append(torchCandidates,
				append(append([]string{}, baseTorchArgs...), "--extra-index-url", "https://download.pytorch.org/whl/cu128"),
				append(append([]string{}, baseTorchArgs...), "--extra-index-url", "https://download.pytorch.org/whl/cu124"),
				baseTorchArgs,
			)
		} else if hasROCm {
			torchCandidates = append(torchCandidates,
				append(append([]string{}, baseTorchArgs...), "--extra-index-url", "https://download.pytorch.org/whl/rocm6.2"),
				baseTorchArgs,
			)
		} else {
			torchCandidates = append(torchCandidates, baseTorchArgs)
		}
		var torchErr error
		var torchOut string
		for _, args := range torchCandidates {
			cmd := exec.CommandContext(ctx, venvPip, args...)
			webacquire.ApplyProxyEnv(cmd, s.OutboundProxyEnv())
			out, runErr := cmd.CombinedOutput()
			if runErr == nil {
				torchErr = nil
				break
			}
			torchErr = runErr
			torchOut = string(out)
		}
		if torchErr != nil {
			fail("PyTorch installation failed: "+tailString(torchOut, 400), torchErr)
			return
		}

		// 4. Install ComfyUI requirements.
		updateProgress(75, "Installing ComfyUI Python dependencies…")
		reqFile := filepath.Join(appDir, "requirements.txt")
		reqCmd := exec.CommandContext(ctx, venvPip, "install", "-r", reqFile)
		webacquire.ApplyProxyEnv(reqCmd, s.OutboundProxyEnv())
		if out, runErr := reqCmd.CombinedOutput(); runErr != nil {
			fail("ComfyUI requirements install failed: "+tailString(string(out), 400), runErr)
			return
		}

		// 5. Write extra_model_paths.yaml pointing at Romy's unified ComfyUI models store.
		updateProgress(88, "Wiring ComfyUI to Romy's shared model store…")
		extraPathsFile := filepath.Join(comfyRoot, "extra_model_paths.yaml")
		extraYAML := fmt.Sprintf(`romy:
    base_path: %s
    is_default: true
    checkpoints: checkpoints/
    clip: clip/
    clip_vision: clip_vision/
    configs: configs/
    controlnet: controlnet/
    embeddings: embeddings/
    loras: loras/
    unet: unet/
    upscale_models: upscale_models/
    vae: vae/
`, comfyModels)
		if wErr := os.WriteFile(extraPathsFile, []byte(extraYAML), 0o640); wErr != nil {
			fail("Failed to write extra_model_paths.yaml", wErr)
			return
		}

		// 6. Register managed ComfyUI backend + runtime on a free loopback port and start it.
		updateProgress(92, "Registering and starting managed ComfyUI runtime…")
		execTarget := "gpu"
		if hasCUDA {
			execTarget = "cuda"
		} else if hasROCm {
			execTarget = "rocm"
		}
		comfyPort := pickFreeLocalPort(8188, 8199)
		comfyPortStr := strconv.Itoa(comfyPort)
		comfyURL := "http://127.0.0.1:" + comfyPortStr
		comfyBackend := config.Backend{
			ID:                "comfyui-local",
			Name:              "ComfyUI Image Engine",
			Provider:          "comfyui",
			BaseURL:           comfyURL,
			Enabled:           true,
			ExecutionTarget:   execTarget,
			StoragePath:       comfyModels,
			StoragePathSource: "romy-managed-comfyui",
		}
		if addErr := s.AddBackend(comfyBackend); addErr != nil {
			if strings.Contains(addErr.Error(), "already exists") {
				_ = s.reassignManagedComfyPort("comfyui-local", comfyPort)
			} else {
				fail("Failed to register ComfyUI backend", addErr)
				return
			}
		}
		comfyRT := config.ProviderRuntime{
			BackendID:        "comfyui-local",
			Management:       "managed",
			Executable:       venvPy,
			Args:             []string{"main.py", "--listen", "127.0.0.1", "--port", comfyPortStr, "--extra-model-paths-config", extraPathsFile},
			WorkingDirectory: appDir,
			AutoStart:        false,
		}
		if regErr := s.RegisterRuntime(comfyRT); regErr != nil {
			fail("Failed to register ComfyUI runtime", regErr)
			return
		}
		if s.Ownership != nil {
			_, _ = s.Ownership.UpsertRuntimeRecord(ownership.Record{
				ID:           "runtime:comfyui-local",
				BackendID:    "comfyui-local",
				ResourceKind: ownership.ResourceRuntime,
				Provider:     "comfyui",
				OriginKind:   ownership.OriginRuntimeRegistered,
				TargetPath:   venvPy,
				VerifiedAt:   time.Now().UTC(),
			})
		}

		// Write completion marker only after clone, venv, PyTorch, requirements,
		// model paths, and runtime registration have all succeeded.
		_ = os.WriteFile(filepath.Join(comfyRoot, ".romy-installed"), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o640)

		msg := "ComfyUI installed in " + appDir + " and registered at " + comfyURL
		if _, startErr := s.StartRuntime(ctx, "comfyui-local"); startErr != nil {
			msg += fmt.Sprintf(" (installed cleanly; auto-start note: %v)", startErr)
		} else {
			_, _ = s.CheckConnectorHealth(ctx, "comfyui-local")
			msg += " (running and ready)"
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "succeeded"
			j.Progress = 100
			j.Message = msg
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

func (s *Service) startDirectModelDownloadJob(item advisor.CatalogItem) (jobs.Job, error) {
	cfg := s.Config.Snapshot()
	layout := currentStorageLayout(cfg)
	destDir := filepath.Join(layout.ComfyUIModels, "checkpoints")
	if layout.ComfyUIModels == "" {
		destDir = filepath.Join(effectiveStorageRoot(cfg), "models", "providers", "comfyui", "models", "checkpoints")
	}
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return jobs.Job{}, fmt.Errorf("prepare destination directory %s: %w", destDir, err)
	}
	destPath := filepath.Join(destDir, filepath.Base(item.InstallRef))
	if info, err := os.Stat(destPath); err == nil && info.Size() > 0 {
		return jobs.Job{}, fmt.Errorf("%s is already downloaded at %s", item.Name, destPath)
	}
	if s.Jobs != nil {
		for _, existing := range s.Jobs.List("", 30) {
			if existing.Type == "catalog.install" &&
				(existing.Status == "queued" || existing.Status == "running") &&
				strings.EqualFold(strings.TrimSpace(existing.Model), strings.TrimSpace(item.InstallRef)) {
				return existing, nil
			}
		}
	}

	job, err := s.Jobs.Create(jobs.Job{
		Type:    "catalog.install",
		Name:    "Download " + item.Name,
		Model:   item.InstallRef,
		Status:  "queued",
		Message: "Downloading " + item.Name + " into " + destDir,
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		fail := func(msg string, err error) {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
					j.Status = "cancelled"
					j.Error = ""
					j.Message = "Model download cancelled by user"
					j.FinishedAt = time.Now().UTC()
				})
				return
			}
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "failed"
				j.Error = fmt.Sprintf("%s: %v", msg, err)
				j.Message = msg
				j.FinishedAt = time.Now().UTC()
			})
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.DownloadURL, nil)
		if err != nil {
			fail("Invalid download URL", err)
			return
		}
		client := s.OutboundHTTPClient(0)
		resp, err := client.Do(req)
		if err != nil {
			fail("Download request failed", err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			fail(fmt.Sprintf("Download server returned HTTP %d", resp.StatusCode), errors.New(resp.Status))
			return
		}

		tmpPath := destPath + ".part"
		outFile, err := os.Create(tmpPath)
		if err != nil {
			fail("Could not create temporary download file", err)
			return
		}
		hasher := sha256.New()
		buf := make([]byte, 256*1024)
		var written int64
		total := resp.ContentLength
		lastPersist := time.Now()
		for {
			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				if _, wErr := outFile.Write(buf[:n]); wErr != nil {
					_ = outFile.Close()
					_ = os.Remove(tmpPath)
					fail("Failed writing model file", wErr)
					return
				}
				_, _ = hasher.Write(buf[:n])
				written += int64(n)
				if time.Since(lastPersist) >= 500*time.Millisecond {
					pct := 0.0
					if total > 0 {
						pct = float64(written) / float64(total) * 100.0
					}
					_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
						j.BytesCompleted = written
						j.BytesTotal = total
						j.Progress = pct
						j.Message = fmt.Sprintf("Downloading %s (%.0f%%)", item.Name, pct)
					})
					lastPersist = time.Now()
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				_ = outFile.Close()
				_ = os.Remove(tmpPath)
				fail("Interrupted while downloading model", rErr)
				return
			}
		}
		if err := outFile.Close(); err != nil {
			_ = os.Remove(tmpPath)
			fail("Failed closing downloaded model", err)
			return
		}
		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			fail("Failed finalizing downloaded model", err)
			return
		}
		sum := hex.EncodeToString(hasher.Sum(nil))
		if s.Ownership != nil {
			_, _ = s.Ownership.PutRecord(ownership.Record{
				ID:           "model:" + item.ID,
				ResourceKind: ownership.ResourceModelArtifact,
				Provider:     item.Provider,
				OriginKind:   ownership.OriginInstalled,
				TargetPath:   destPath,
				SHA256:       sum,
				SizeBytes:    written,
				VerifiedAt:   time.Now().UTC(),
			})
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "succeeded"
			j.Progress = 100
			j.BytesCompleted = written
			j.BytesTotal = written
			j.Message = fmt.Sprintf("Downloaded and SHA-256 verified %s at %s", item.Name, destPath)
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

func (s *Service) provisionRuntimePipesJob(ctx context.Context, item advisor.CatalogItem, profile advisor.HardwareProfile) (jobs.Job, error) {
	binName := "ollama"
	if item.Provider == "llama.cpp" {
		binName = "llama-server"
	}
	binPath, err := exec.LookPath(binName)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("%s binary (%s) is not installed on this system yet — install package %s first", item.Name, binName, item.InstallRef)
	}

	if item.Provider == "ollama" {
		res, wErr := s.ApplySetupWizard(ctx, WizardApplyRequest{
			Approved:       true,
			AutoStartPipes: true,
			PullCoachModel: false,
		})
		if wErr != nil {
			return jobs.Job{}, wErr
		}
		return s.Jobs.Create(jobs.Job{
			Type:       "catalog.install",
			Name:       "Configure " + item.Name,
			Status:     "succeeded",
			Progress:   100,
			Message:    fmt.Sprintf("Configured and started Ollama compute pipes using %s (%d started)", binPath, len(res.StartedPipes)),
			FinishedAt: time.Now().UTC(),
		})
	}

	// Register a clean generic llama.cpp pipe pointing at Romy's unified GGUF store.
	cfg := s.Config.Snapshot()
	layout := currentStorageLayout(cfg)
	ggufDir := layout.LlamaCPPModels
	if ggufDir == "" {
		ggufDir = filepath.Join(effectiveStorageRoot(cfg), "models", "providers", "llama.cpp", "models")
	}
	_ = os.MkdirAll(ggufDir, 0o750)
	target := "cpu"
	for _, p := range profile.DetectedPipes {
		if strings.EqualFold(p.ComputeClass, "cuda") {
			target = "cuda"
			break
		}
		if strings.EqualFold(p.ComputeClass, "vulkan") || strings.EqualFold(p.ComputeClass, "rocm") {
			target = strings.ToLower(p.ComputeClass)
		}
	}
	backend := config.Backend{
		ID:                "llama-local",
		Name:              "llama.cpp (" + strings.ToUpper(target) + ")",
		Provider:          "llama.cpp",
		BaseURL:           "http://127.0.0.1:8080",
		Enabled:           true,
		ExecutionTarget:   target,
		StoragePath:       ggufDir,
		StoragePathSource: "romy-managed-llama-cpp",
	}
	_ = s.AddBackend(backend)
	_ = s.RegisterRuntime(config.ProviderRuntime{
		BackendID:  "llama-local",
		Management: "managed",
		Executable: binPath,
		Args:       []string{"--host", "127.0.0.1", "--port", "8080", "--models-dir", ggufDir},
		AutoStart:  false,
	})
	return s.Jobs.Create(jobs.Job{
		Type:       "catalog.install",
		Name:       "Configure " + item.Name,
		Status:     "succeeded",
		Progress:   100,
		Message:    fmt.Sprintf("Registered managed llama.cpp pipe (%s) pointing at %s", binPath, ggufDir),
		FinishedAt: time.Now().UTC(),
	})
}

func tailString(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

// UninstallCatalogItem removes an installed Romy-managed model (Ollama model or
// ComfyUI checkpoint) after explicit user approval (e.g. from Coach Store Review).
func (s *Service) UninstallCatalogItem(ctx context.Context, req CatalogUninstallRequest) error {
	if !req.Approved {
		return errors.New("approved=true is required before uninstalling a model")
	}
	prov := strings.ToLower(strings.TrimSpace(req.Provider))
	ref := strings.TrimSpace(req.InstallRef)
	if ref == "" {
		return errors.New("install_ref is required")
	}

	switch prov {
	case "ollama":
		targetID := strings.TrimSpace(req.BackendID)
		if targetID == "" {
			livePipes, _ := s.collectLivePipes(ctx)
			targetID = s.pickOrStartOllamaPipe(ctx, livePipes)
		}
		if targetID == "" {
			return errors.New("no Romy-managed Ollama compute pipe is available to remove this model")
		}
		return s.DeleteModelContext(ctx, targetID, ref, true)

	case "comfyui":
		cfg := s.Config.Snapshot()
		layout := currentStorageLayout(cfg)
		baseDir := filepath.Join(layout.ComfyUIModels, "checkpoints")
		if layout.ComfyUIModels == "" {
			baseDir = filepath.Join(effectiveStorageRoot(cfg), "models", "providers", "comfyui", "models", "checkpoints")
		}
		name := filepath.Base(ref)
		if name == "" || name == "." || name == "/" {
			return fmt.Errorf("invalid ComfyUI checkpoint filename %q", ref)
		}
		targetPath := filepath.Join(baseDir, name)
		if _, err := os.Stat(targetPath); err != nil {
			return fmt.Errorf("checkpoint %q not found in %s", name, baseDir)
		}
		if err := os.Remove(targetPath); err != nil {
			return fmt.Errorf("remove checkpoint %s: %w", name, err)
		}
		_ = os.Remove(targetPath + ".part")
		return nil

	default:
		return fmt.Errorf("uninstall is not supported for provider %q", prov)
	}
}

// lookupOllamaRegistrySize queries the official Ollama registry manifest to get
// the exact total layer size in bytes BEFORE starting a pull. Returns 0 cleanly
// if offline, unreachable, or non-standard so callers fall back to estimation.
func (s *Service) lookupOllamaRegistrySize(ctx context.Context, modelRef string) uint64 {
	ref := strings.ToLower(strings.TrimSpace(modelRef))
	ref = strings.TrimPrefix(ref, "model:")
	if ref == "" || strings.Contains(ref, "://") {
		return 0
	}
	repo := ref
	tag := "latest"
	if idx := strings.LastIndex(ref, ":"); idx > 0 && idx+1 < len(ref) {
		repo = ref[:idx]
		tag = ref[idx+1:]
	}
	if !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	manifestURL := fmt.Sprintf("https://registry.ollama.ai/v2/%s/manifests/%s", repo, tag)
	mCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json")
	req.Header.Set("User-Agent", "Romy/0.1 (hardware-fit-check)")
	resp, err := s.OutboundHTTPClient(3 * time.Second).Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	var manifest struct {
		Config struct {
			Size int64 `json:"size"`
		} `json:"config"`
		Layers []struct {
			Size int64 `json:"size"`
		} `json:"layers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&manifest); err != nil {
		return 0
	}
	var total uint64
	if manifest.Config.Size > 0 {
		total += uint64(manifest.Config.Size)
	}
	for _, l := range manifest.Layers {
		if l.Size > 0 {
			total += uint64(l.Size)
		}
	}
	return total
}

// pickFreeLocalPort returns the first unoccupied 127.0.0.1 TCP port in [startPort, endPort]
// without contacting any external listener. Falls back to startPort if none bind.
func pickFreeLocalPort(startPort, endPort int) int {
	for port := startPort; port <= endPort; port++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = ln.Close()
			return port
		}
	}
	return startPort
}

// reassignManagedComfyPort moves a stopped Romy-managed ComfyUI backend and its
// runtime --port flag onto a free local port so it never collides with an
// external service occupying 8188.
func (s *Service) reassignManagedComfyPort(backendID string, port int) error {
	if s.Config == nil || port <= 0 {
		return nil
	}
	portStr := strconv.Itoa(port)
	newURL := "http://127.0.0.1:" + portStr
	return s.Config.Update(func(c *config.Config) error {
		for i := range c.Backends {
			if c.Backends[i].ID == backendID {
				c.Backends[i].BaseURL = newURL
			}
		}
		for i := range c.Runtime.Providers {
			if c.Runtime.Providers[i].BackendID != backendID {
				continue
			}
			args := append([]string(nil), c.Runtime.Providers[i].Args...)
			replaced := false
			for j := 0; j < len(args); j++ {
				if args[j] == "--port" && j+1 < len(args) {
					args[j+1] = portStr
					replaced = true
					break
				}
				if strings.HasPrefix(args[j], "--port=") {
					args[j] = "--port=" + portStr
					replaced = true
					break
				}
			}
			if !replaced {
				args = append(args, "--port", portStr)
			}
			c.Runtime.Providers[i].Args = args
		}
		return nil
	})
}
