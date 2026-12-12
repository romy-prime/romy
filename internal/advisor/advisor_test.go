package advisor

import (
	"testing"

	"romy/internal/hardware"
)

func TestCPUOnlySystemRecommendsSmallCoachAndBlocksGPUOnlyItems(t *testing.T) {
	report := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "Intel Core i5", LogicalCPUs: 8},
		Memory: hardware.Memory{TotalBytes: 8 * giB, AvailableBytes: 5 * giB},
		GPUs:   []hardware.Device{},
	}

	profile := BuildHardwareProfile(report)
	if !profile.CPUOnly || len(profile.DetectedPipes) != 1 || profile.DetectedPipes[0].ComputeClass != "cpu" {
		t.Fatalf("expected single CPU-only pipe, got %+v", profile)
	}

	coaches := RecommendCoachModels(profile, nil, map[string]bool{"ollama": true, "llama.cpp": true, "comfyui": true})
	foundRecommended := false
	for _, c := range coaches {
		if c.Compatibility == "recommended" && c.Selectable {
			foundRecommended = true
			if c.Item.WeightBytes > 1500*miB {
				t.Fatalf("CPU-only 8 GiB machine should recommend compact <=1.5 GiB Coach, got %s", c.Item.Name)
			}
		}
	}
	if !foundRecommended {
		t.Fatalf("expected a recommended Coach model for CPU-only host: %+v", coaches)
	}

	catalog := EvaluateCatalog(profile, nil, map[string]bool{"ollama": true, "llama.cpp": true, "comfyui": true})
	var foundFlux, found70B, foundComfy bool
	for _, entry := range catalog {
		switch entry.Item.ID {
		case "model:flux1-dev":
			foundFlux = true
			if entry.Selectable {
				t.Fatalf("FLUX.1-dev must not be selectable on CPU-only host: %+v", entry)
			}
		case "model:llama3.3:70b":
			found70B = true
			if entry.Selectable {
				t.Fatalf("Llama 3.3 70B must not be selectable on 8 GiB CPU-only host: %+v", entry)
			}
		case "runtime:comfyui":
			foundComfy = true
			if entry.Selectable {
				t.Fatalf("ComfyUI tool must not be selectable on CPU-only host: %+v", entry)
			}
		}
	}
	if !foundFlux || !found70B || !foundComfy {
		t.Fatalf("incompatible catalog items must still be visible (flux=%v 70b=%v comfy=%v)", foundFlux, found70B, foundComfy)
	}
}

func TestWorkstationWithRTX4060AndIGPUAndWorkloadAwareCoach(t *testing.T) {
	report := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "AMD Ryzen 9 9950X", LogicalCPUs: 32},
		Memory: hardware.Memory{TotalBytes: 64 * giB, AvailableBytes: 50 * giB},
		GPUs: []hardware.Device{
			{ID: "0000:01:00.0", Vendor: "NVIDIA", Role: "gpu", RuntimeName: "NVIDIA GeForce RTX 4060", VRAMTotalBytes: 8 * giB, VRAMFreeBytes: 7500 * miB},
			{ID: "0000:10:00.0", Vendor: "AMD", Role: "igpu", RuntimeName: "AMD Radeon Graphics"},
		},
		Runtimes: []hardware.RuntimeCheck{
			{Name: "NVIDIA management/driver interface", Status: "available"},
			{Name: "Vulkan", Status: "available"},
		},
	}

	profile := BuildHardwareProfile(report)
	if profile.CPUOnly || !profile.HasDiscreteGPU || !profile.HasIntegratedGPU || len(profile.DetectedPipes) != 3 {
		t.Fatalf("expected 3 pipes (CUDA + iGPU + CPU), got %+v", profile)
	}

	catalog := EvaluateCatalog(profile, nil, map[string]bool{"ollama": true, "llama.cpp": true, "comfyui": true})
	lastRank := -1
	for _, entry := range catalog {
		rank := tierSortRank(entry.TierColor)
		if rank < lastRank {
			t.Fatalf("catalog must be sorted green -> orange -> red, saw %s after rank %d (%+v)", entry.TierColor, lastRank, entry)
		}
		lastRank = rank

		if entry.Item.ID == "model:qwen2.5:3b" && (entry.TierColor != "green" || entry.CompatiblePipesCount != 3) {
			t.Fatalf("qwen2.5:3b should be green (3/3 pipes) on 3-pipe host: %+v", entry)
		}
		if entry.Item.ID == "model:qwen2.5:14b" && (entry.TierColor != "orange" || entry.CompatiblePipesCount != 2) {
			t.Fatalf("qwen2.5:14b should be orange (2/3 pipes: iGPU + CPU) on 8 GiB dGPU host: %+v", entry)
		}
		if entry.Item.ID == "model:sdxl-base-1.0" && (!entry.Selectable || entry.TierColor != "orange") {
			t.Fatalf("SDXL should be orange (GPU-only subset) and selectable on 8 GiB RTX 4060: %+v", entry)
		}
		if entry.Item.ID == "model:flux1-dev" && (entry.Selectable || entry.TierColor != "red") {
			t.Fatalf("FLUX.1-dev (12+ GiB CUDA) must be red, pushed to bottom, and unselectable on 8 GiB RTX 4060: %+v", entry)
		}
	}

	// Live workload test: CUDA pipe is busy with another model while Vulkan pipe is idle with qwen2.5:3b.
	pipes := []LivePipe{
		{
			BackendID: "ollama-cuda", DisplayLabel: "Ollama (:11434) [CUDA · Chat/Code/Text]", Provider: "ollama", ComputeTag: "CUDA",
			State: "running", Managed: true, Enabled: true,
			ActiveModelCount: 1, ActiveModels: []string{"codellama:latest"},
			InstalledModels: []string{"qwen2.5:3b", "codellama:latest"}, SupportedPipelines: []string{"chat.general", "code.assist"},
		},
		{
			BackendID: "ollama-vulkan", DisplayLabel: "Ollama (:11435) [Vulkan · Chat/Code/Text]", Provider: "ollama", ComputeTag: "Vulkan",
			State: "running", Managed: true, Enabled: true,
			ActiveModelCount: 0,
			InstalledModels:  []string{"qwen2.5:3b"}, SupportedPipelines: []string{"chat.general", "code.assist"},
		},
		{
			BackendID: "ollama-ext", DisplayLabel: "External (:11437)", Provider: "ollama", ComputeTag: "Unverified",
			State: "external", Managed: false, Enabled: true,
			InstalledModels: []string{"qwen2.5:3b"}, SupportedPipelines: []string{"chat.general"},
		},
	}

	advice := RecommendForTask("Write a quick summary of my notes", pipes, "ollama-vulkan", "qwen2.5:3b")
	if !advice.HasRecommendation {
		t.Fatalf("expected live recommendation, got %+v", advice)
	}
	if advice.RecommendedBackendID != "ollama-vulkan" {
		t.Fatalf("expected Coach to pick idle Vulkan pipe over busy CUDA pipe, got %s (%s)", advice.RecommendedBackendID, advice.RecommendedReason)
	}
}

func TestSynthesizeAndEvaluateDynamicOllamaModel(t *testing.T) {
	hw := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "AMD Ryzen 9 9950X", LogicalCPUs: 32},
		Memory: hardware.Memory{TotalBytes: 64 * giB, AvailableBytes: 50 * giB},
		GPUs: []hardware.Device{
			{ID: "0000:01:00.0", Vendor: "NVIDIA", Role: "gpu", RuntimeName: "NVIDIA GeForce RTX 4060", VRAMTotalBytes: 8 * giB, VRAMFreeBytes: 7500 * miB},
		},
		Runtimes: []hardware.RuntimeCheck{
			{Name: "NVIDIA management/driver interface", Status: "available"},
		},
	}
	profile := BuildHardwareProfile(hw)

	dolphin := SynthesizeOllamaCatalogItem("dolphin3:latest", 4683075271)
	if dolphin.Name != "dolphin3" || dolphin.Category != "chat" || dolphin.WeightBytes != 4683075271 || !dolphin.AutoInstallable {
		t.Fatalf("unexpected synthesized dolphin3 item: %+v", dolphin)
	}

	fit := EvaluateCatalogItem(dolphin, profile, map[string]bool{"dolphin3:latest": true}, map[string]bool{"ollama": true})
	if !fit.AlreadyInstalled || !fit.Selectable || fit.TierColor != "green" {
		t.Fatalf("expected installed dolphin3 to be selectable green on 8 GiB GPU + 60 GiB host, got %+v", fit)
	}

	coder := SynthesizeOllamaCatalogItem("deepseek-coder:33b", 0)
	if coder.Category != "code" || coder.WeightBytes < 18*1024*1024*1024 {
		t.Fatalf("expected 33b coder model category=code and estimated weight >=18 GiB, got %+v", coder)
	}

	// Incomplete .part checkpoint downloads must never be treated as installed.
	if isModelInstalled("v1-5-pruned-emaonly-fp16.safetensors", map[string]bool{
		"v1-5-pruned-emaonly-fp16.safetensors.part": true,
	}) {
		t.Fatal("incomplete .part checkpoint must not be marked as installed")
	}
}

func TestCoachPrefersVRAMFit8BOnCUDAOverCoachModelAndSlowVulkanMixtral(t *testing.T) {
	sizes := map[string]uint64{
		"qwen2.5:3b":             1929912432,
		"llama3.1:8b":            4920753328,
		"dolphin-llama3:latest":  4661235994,
		"gemma4:latest":          6583656505,
		"qwen2.5:14b":            8988124069,
		"qwen2.5:32b":            19851349669,
		"dolphin-mixtral:latest": 26443614406,
	}
	installed := []string{
		"qwen2.5:3b", "llama3.1:8b", "dolphin-llama3:latest",
		"gemma4:latest", "qwen2.5:14b", "qwen2.5:32b", "dolphin-mixtral:latest",
	}
	pipes := []LivePipe{
		{
			BackendID: "ollama-local", DisplayLabel: "Ollama (local) [CUDA]", Provider: "ollama", ComputeTag: "CUDA",
			State: "running", Managed: true, Enabled: true, VRAMBytes: 8 * giB,
			// Coach model qwen2.5:3b is warm on CUDA — this must NOT mark CUDA busy!
			ActiveModelCount: 1, ActiveModels: []string{"qwen2.5:3b"},
			InstalledModels: installed, ModelSizes: sizes, SupportedPipelines: []string{"chat.general", "code.assist", "text.proofread"},
		},
		{
			BackendID: "ollama-vulkan", DisplayLabel: "Ollama (:11435) [Vulkan]", Provider: "ollama", ComputeTag: "Vulkan",
			State: "running", Managed: true, Enabled: true,
			ActiveModelCount: 1, ActiveModels: []string{"dolphin-mixtral:latest"},
			InstalledModels: installed, ModelSizes: sizes, SupportedPipelines: []string{"chat.general", "code.assist", "text.proofread"},
		},
		{
			BackendID: "ollama-cpu", DisplayLabel: "Ollama (:11436) [CPU]", Provider: "ollama", ComputeTag: "CPU",
			State: "running", Managed: true, Enabled: true,
			ActiveModelCount: 0,
			InstalledModels:  installed, ModelSizes: sizes, SupportedPipelines: []string{"chat.general", "code.assist", "text.proofread"},
		},
	}

	advice := RecommendForTask("chat.general", pipes, "ollama-local", "qwen2.5:3b")
	if !advice.HasRecommendation {
		t.Fatalf("expected recommendation, got %+v", advice)
	}
	if advice.RecommendedBackendID != "ollama-local" || advice.RecommendedModel != "llama3.1:8b" {
		t.Fatalf("expected CUDA llama3.1:8b (4.9 GiB VRAM-fit), got %s / %s (%s)",
			advice.RecommendedBackendID, advice.RecommendedModel, advice.RecommendedReason)
	}

	// Dedicated grammar specialist (GRMR-V3) must win text.proofread, stay off chat.general,
	// and never mark CUDA busy when cached alongside Coach!
	grmrModel := "hf.co/qingy2024/GRMR-V3-Q1.7B-GGUF:Q4_K_M"
	pipes[0].InstalledModels = append(pipes[0].InstalledModels, grmrModel)
	pipes[0].ModelSizes[grmrModel] = 1106956896
	pipes[0].ActiveModels = []string{"qwen2.5:3b", grmrModel}
	pipes[0].ActiveModelCount = 2

	proofAdvice := RecommendForTask("text.proofread", pipes, "ollama-local", "qwen2.5:3b")
	if proofAdvice.RecommendedModel != grmrModel || proofAdvice.RecommendedBackendID != "ollama-local" {
		t.Fatalf("expected GRMR-V3 on CUDA for text.proofread, got %s / %s (%s)",
			proofAdvice.RecommendedBackendID, proofAdvice.RecommendedModel, proofAdvice.RecommendedReason)
	}

	chatAfterGRMR := RecommendForTask("chat.general", pipes, "ollama-local", "qwen2.5:3b")
	if chatAfterGRMR.RecommendedBackendID != "ollama-local" || chatAfterGRMR.RecommendedModel != "llama3.1:8b" {
		t.Fatalf("GRMR-V3 cached on CUDA must not block CUDA llama3.1:8b for chat.general, got %s / %s (%s)",
			chatAfterGRMR.RecommendedBackendID, chatAfterGRMR.RecommendedModel, chatAfterGRMR.RecommendedReason)
	}
}
