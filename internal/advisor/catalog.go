package advisor

import (
	"fmt"
	"sort"
	"strings"
)

// CatalogItem describes one model, runtime, or tool in Romy's Sources Catalog.
type CatalogItem struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`     // model, runtime, tool
	Category       string   `json:"category"` // coach, chat, code, image, embeddings, speech, runtime
	Provider       string   `json:"provider"` // ollama, llama.cpp, comfyui, faster-whisper, kokoro-fastapi
	InstallRef     string   `json:"install_ref"`
	Pipelines      []string `json:"pipelines"`
	MinMemoryBytes uint64   `json:"min_memory_bytes"`
	WeightBytes    uint64   `json:"weight_bytes"`
	MinVRAMBytes   uint64   `json:"min_vram_bytes,omitempty"`
	RequiresGPU    bool     `json:"requires_gpu"`
	RequiresCUDA   bool     `json:"requires_cuda"`
	MaxContext      int      `json:"max_context,omitempty"`
	CoachEligible   bool     `json:"coach_eligible,omitempty"`
	AutoInstallable bool     `json:"auto_installable"`
	DownloadURL     string   `json:"download_url,omitempty"`
	Description     string   `json:"description"`
}

// CatalogFitResult evaluates one Sources Catalog item against this host's real
// hardware and active compute pipes. Incompatible items remain visible so the
// user understands what exists, but Selectable is strictly false with a clear reason.
type CatalogFitResult struct {
	Item                 CatalogItem `json:"item"`
	Compatibility        string      `json:"compatibility"` // recommended, compatible, constrained, incompatible
	TierColor            string      `json:"tier_color"`    // green (all pipes), orange (specific pipe(s)), red (won't run)
	Selectable           bool        `json:"selectable"`
	AlreadyInstalled     bool        `json:"already_installed"`
	InstallState         string      `json:"install_state,omitempty"`    // installed, installing, cancelling, failed
	InstallJobID         string      `json:"install_job_id,omitempty"`   // active job ID for one-click cancellation
	InstallProgress      float64     `json:"install_progress,omitempty"` // 0..100 when installing
	InstallMessage       string      `json:"install_message,omitempty"`
	CompatiblePipesCount int         `json:"compatible_pipes_count"`
	TotalPipesCount      int         `json:"total_pipes_count"`
	CompatiblePipeLabels []string    `json:"compatible_pipe_labels,omitempty"`
	BestPipeID           string      `json:"best_pipe_id,omitempty"`
	BestPipeLabel        string      `json:"best_pipe_label,omitempty"`
	RecommendedContext   int         `json:"recommended_context,omitempty"`
	Reason               string      `json:"reason"`
}

var builtinCatalog = []CatalogItem{
	// Starter Coach & Compact General Models (benchmark-validated Coach hierarchy:
	// qwen2.5:3b default -> qwen2.5:1.5b constrained -> qwen2.5:0.5b ultra-low-RAM).
	{
		ID: "model:qwen2.5:3b", Name: "Qwen 2.5 3B (Recommended Default Coach)", Kind: "model", Category: "coach",
		Provider: "ollama", InstallRef: "qwen2.5:3b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 3600 * miB, WeightBytes: 1900 * miB, MaxContext: 32768, CoachEligible: true,
		Description: "Default recommended Coach (~1.8 GiB Q4). Benchmark winner for strict JSON intent routing, typo cleanup, context enrichment, and curation.",
	},
	{
		ID: "model:qwen2.5:1.5b", Name: "Qwen 2.5 1.5B (Compact Coach)", Kind: "model", Category: "coach",
		Provider: "ollama", InstallRef: "qwen2.5:1.5b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 2200 * miB, WeightBytes: 1000 * miB, MaxContext: 32768, CoachEligible: true,
		Description: "Compact Coach fallback (~0.9 GiB Q4) for 8–12 GiB CPU-only laptops or small 4 GiB GPUs.",
	},
	{
		ID: "model:qwen2.5:0.5b", Name: "Qwen 2.5 0.5B (Ultra-Light Coach)", Kind: "model", Category: "coach",
		Provider: "ollama", InstallRef: "qwen2.5:0.5b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 900 * miB, WeightBytes: 480 * miB, MaxContext: 32768, CoachEligible: true,
		Description: "Ultra-light fallback Coach (~400 MiB Q4) for <=6 GiB CPU-only systems or minimal-footprint routing.",
	},
	{
		ID: "model:grmr-v3-q1.7b", Name: "GRMR-V3 1.7B (Grammar & Typo Specialist)", Kind: "model", Category: "coach",
		Provider: "ollama", InstallRef: "hf.co/qingy2024/GRMR-V3-Q1.7B-GGUF:Q4_K_M", Pipelines: []string{"text.proofread"},
		MinMemoryBytes: 2200 * miB, WeightBytes: 1100 * miB, MaxContext: 8192, CoachEligible: false, AutoInstallable: true,
		Description: "Dedicated Qwen3-1.7B grammatical error correction model (~1.1 GiB Q4). Fixes typos, grammar, and punctuation in ~130ms with zero AI chatter.",
	},
	{
		ID: "model:llama3.2:1b", Name: "Llama 3.2 1B (Quick Chat)", Kind: "model", Category: "chat",
		Provider: "ollama", InstallRef: "llama3.2:1b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 1800 * miB, WeightBytes: 1300 * miB, MaxContext: 16384, CoachEligible: false,
		Description: "Lightweight 1B quick chat model (~1.2 GiB). Available for general chat; not recommended for strict JSON Coach routing.",
	},
	{
		ID: "model:llama3.1:8b", Name: "Llama 3.1 8B Instruct", Kind: "model", Category: "chat",
		Provider: "ollama", InstallRef: "llama3.1:8b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 6200 * miB, WeightBytes: 4900 * miB, MaxContext: 32768,
		Description: "High-quality 8B general chat and writing model (~4.9 GiB Q4).",
	},
	{
		ID: "model:qwen2.5:14b", Name: "Qwen 2.5 14B Instruct", Kind: "model", Category: "chat",
		Provider: "ollama", InstallRef: "qwen2.5:14b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 11 * giB, WeightBytes: 9 * giB, MaxContext: 32768,
		Description: "Strong 14B reasoning & writing model (~9 GiB Q4). Needs 12+ GiB VRAM or 24+ GiB shared/system RAM.",
	},
	{
		ID: "model:qwen2.5:32b", Name: "Qwen 2.5 32B Instruct", Kind: "model", Category: "chat",
		Provider: "ollama", InstallRef: "qwen2.5:32b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 22 * giB, WeightBytes: 19 * giB, MaxContext: 32768,
		Description: "Heavy 32B workstation model (~19 GiB Q4). Requires 24+ GiB VRAM or 48+ GiB RAM.",
	},
	{
		ID: "model:llama3.3:70b", Name: "Llama 3.3 70B Instruct", Kind: "model", Category: "chat",
		Provider: "ollama", InstallRef: "llama3.3:70b", Pipelines: []string{"chat.general", "text.complete", "text.proofread"},
		MinMemoryBytes: 46 * giB, WeightBytes: 42 * giB, MaxContext: 32768,
		Description: "Frontier 70B local model (~42 GiB Q4). Requires high-VRAM multi-GPU or 96+ GiB RAM workstation.",
	},

	// Coding Models
	{
		ID: "model:qwen2.5-coder:1.5b", Name: "Qwen 2.5 Coder 1.5B", Kind: "model", Category: "code",
		Provider: "ollama", InstallRef: "qwen2.5-coder:1.5b", Pipelines: []string{"code.assist", "text.complete"},
		MinMemoryBytes: 2200 * miB, WeightBytes: 1200 * miB, MaxContext: 32768,
		Description: "Fast compact code assistant (~1.2 GiB). Works well on CPU-only laptops and modest GPUs.",
	},
	{
		ID: "model:qwen2.5-coder:7b", Name: "Qwen 2.5 Coder 7B", Kind: "model", Category: "code",
		Provider: "ollama", InstallRef: "qwen2.5-coder:7b", Pipelines: []string{"code.assist", "text.complete"},
		MinMemoryBytes: 6000 * miB, WeightBytes: 4700 * miB, MaxContext: 32768,
		Description: "Dedicated 7B coding model (~4.7 GiB Q4). Great fit for 8 GiB GPUs (CUDA/Vulkan) or 16+ GiB RAM.",
	},
	{
		ID: "model:qwen2.5-coder:32b", Name: "Qwen 2.5 Coder 32B", Kind: "model", Category: "code",
		Provider: "ollama", InstallRef: "qwen2.5-coder:32b", Pipelines: []string{"code.assist", "text.complete"},
		MinMemoryBytes: 22 * giB, WeightBytes: 19 * giB, MaxContext: 32768,
		Description: "Workstation 32B code model (~19 GiB Q4). Requires 24+ GiB VRAM or 48+ GiB RAM.",
	},

	// Embeddings (for Knowledge Library)
	{
		ID: "model:nomic-embed-text", Name: "Nomic Embed Text", Kind: "model", Category: "embeddings",
		Provider: "ollama", InstallRef: "nomic-embed-text", Pipelines: []string{"embeddings.generate"},
		MinMemoryBytes: 600 * miB, WeightBytes: 280 * miB, MaxContext: 8192,
		Description: "Compact semantic embedding model (~280 MiB) for Knowledge Library indexing. Runs on any CPU or GPU.",
	},

	// Image Generation Models & Tools (ComfyUI)
	{
		ID: "model:sd15-checkpoint", Name: "Stable Diffusion 1.5 (512×512)", Kind: "model", Category: "image",
		Provider: "comfyui", InstallRef: "v1-5-pruned-emaonly-fp16.safetensors", Pipelines: []string{"media.image.generate"},
		MinMemoryBytes: 4 * giB, WeightBytes: 2200 * miB, MinVRAMBytes: 4 * giB, RequiresGPU: true, AutoInstallable: true,
		DownloadURL: "https://huggingface.co/Comfy-Org/stable-diffusion-v1-5-archive/resolve/main/v1-5-pruned-emaonly-fp16.safetensors",
		Description: "Fast 512×512 image generation checkpoint (~2.1 GiB). Fits on 4–8 GiB GPUs via ComfyUI.",
	},
	{
		ID: "model:sdxl-base-1.0", Name: "SDXL 1.0 Base (1024×1024)", Kind: "model", Category: "image",
		Provider: "comfyui", InstallRef: "sd_xl_base_1.0.safetensors", Pipelines: []string{"media.image.generate"},
		MinMemoryBytes: 7 * giB, WeightBytes: 6600 * miB, MinVRAMBytes: 7 * giB, RequiresGPU: true, AutoInstallable: true,
		DownloadURL: "https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/resolve/main/sd_xl_base_1.0.safetensors",
		Description: "High-resolution 1024×1024 image generation checkpoint (~6.6 GiB). Requires an 8+ GiB GPU via ComfyUI.",
	},
	{
		ID: "model:flux1-dev", Name: "FLUX.1-dev (FP8 / BF16)", Kind: "model", Category: "image",
		Provider: "comfyui", InstallRef: "flux1-dev.safetensors", Pipelines: []string{"media.image.generate"},
		MinMemoryBytes: 14 * giB, WeightBytes: 12 * giB, MinVRAMBytes: 12 * giB, RequiresGPU: true, RequiresCUDA: true,
		Description: "High-fidelity FLUX.1-dev image model (~12+ GiB). Requires a 12+ GiB NVIDIA CUDA GPU.",
	},

	// Apps / Runtimes / Tools
	{
		ID: "runtime:ollama", Name: "Ollama Inference Runtime", Kind: "runtime", Category: "runtime",
		Provider: "ollama", InstallRef: "sci-ml/romy-ollama", Pipelines: []string{"chat.general", "code.assist", "text.complete", "text.proofread"},
		MinMemoryBytes: 1 * giB, WeightBytes: 256 * miB, AutoInstallable: true,
		Description: "Managed local LLM server with model pull, shared-store locking, and CUDA/Vulkan/CPU support.",
	},
	{
		ID: "runtime:llama.cpp", Name: "llama.cpp Server (GGUF Engine)", Kind: "runtime", Category: "runtime",
		Provider: "llama.cpp", InstallRef: "sci-ml/romy-llama-cpp", Pipelines: []string{"chat.general", "code.assist", "text.complete", "text.proofread"},
		MinMemoryBytes: 1 * giB, WeightBytes: 256 * miB, AutoInstallable: true,
		Description: "Native GGUF inference server supporting CUDA, Vulkan, ROCm, and AVX-512 CPU backends.",
	},
	{
		ID: "runtime:comfyui", Name: "ComfyUI Image Workflow Engine", Kind: "tool", Category: "image",
		Provider: "comfyui", InstallRef: "comfyui", Pipelines: []string{"media.image.generate"},
		MinMemoryBytes: 4 * giB, WeightBytes: 512 * miB, MinVRAMBytes: 4 * giB, RequiresGPU: true, AutoInstallable: true,
		Description: "Node-based local image generation backend for SD1.5, SDXL, and Flux workflows. Installed automatically into Romy's managed workspace and Python venv.",
	},
	{
		ID: "tool:faster-whisper", Name: "faster-whisper (Speech-to-Text)", Kind: "tool", Category: "speech",
		Provider: "faster-whisper", InstallRef: "faster-whisper", Pipelines: []string{"speech.transcribe"},
		MinMemoryBytes: 2 * giB, WeightBytes: 512 * miB,
		Description: "Local speech transcription engine (planned connector adapter; visible for hardware planning).",
	},
	{
		ID: "tool:kokoro-fastapi", Name: "Kokoro-FastAPI (Text-to-Speech)", Kind: "tool", Category: "speech",
		Provider: "kokoro-fastapi", InstallRef: "kokoro-fastapi", Pipelines: []string{"speech.synthesize"},
		MinMemoryBytes: 2 * giB, WeightBytes: 400 * miB,
		Description: "Fast local neural voice synthesis server (planned connector adapter; visible for hardware planning).",
	},
}

// BuiltinCatalog returns a defensive copy of Romy's curated Sources Catalog.
func BuiltinCatalog() []CatalogItem {
	out := make([]CatalogItem, len(builtinCatalog))
	for i, item := range builtinCatalog {
		if item.Kind == "model" && item.Provider == "ollama" {
			item.AutoInstallable = true
		}
		item.Pipelines = append([]string(nil), item.Pipelines...)
		out[i] = item
	}
	return out
}

// LookupCatalogItem finds a curated catalog entry by ID.
func LookupCatalogItem(id string) (CatalogItem, bool) {
	id = strings.TrimSpace(id)
	for _, item := range BuiltinCatalog() {
		if item.ID == id {
			return item, true
		}
	}
	return CatalogItem{}, false
}

// EvaluateCatalog grades every item in the Sources Catalog against the host's
// real hardware profile and installed connector adapters. Results are sorted
// Software-Center style: green (runs on all pipes) -> orange (specific pipes)
// -> red (won't run on this hardware, pushed to the bottom).
func EvaluateCatalog(
	profile HardwareProfile,
	installedModels map[string]bool,
	availableAdapters map[string]bool,
) []CatalogFitResult {
	items := BuiltinCatalog()
	results := make([]CatalogFitResult, 0, len(items))

	for _, item := range items {
		res := evaluateSingleCatalogItem(item, profile, installedModels, availableAdapters)
		results = append(results, res)
	}
	sort.SliceStable(results, func(i, j int) bool {
		return tierSortRank(results[i].TierColor) < tierSortRank(results[j].TierColor)
	})
	return results
}

// EvaluateCatalogItem grades a single catalog entry (builtin or dynamically
// synthesized from a local/library model) against the host hardware profile.
func EvaluateCatalogItem(
	item CatalogItem,
	profile HardwareProfile,
	installedModels map[string]bool,
	availableAdapters map[string]bool,
) CatalogFitResult {
	return evaluateSingleCatalogItem(item, profile, installedModels, availableAdapters)
}

// SortCatalogResults orders evaluated catalog entries in Software-Center
// traffic-light order: green (all pipes) -> orange (specific pipe(s)) -> red.
func SortCatalogResults(results []CatalogFitResult) {
	sort.SliceStable(results, func(i, j int) bool {
		return tierSortRank(results[i].TierColor) < tierSortRank(results[j].TierColor)
	})
}

// SynthesizeOllamaCatalogItem constructs a dynamic CatalogItem for an Ollama
// Library or locally installed non-builtin model (e.g. "dolphin3") so it
// appears in the Software Center with hardware grading and live status.
func SynthesizeOllamaCatalogItem(modelRef string, weightBytes uint64) CatalogItem {
	return SynthesizeCustomModelCatalogItem("ollama", modelRef, weightBytes)
}

// SynthesizeCustomModelCatalogItem builds a dynamic CatalogItem for any custom
// or library-downloaded model so it renders cleanly in the top Software Center.
func SynthesizeCustomModelCatalogItem(provider, modelRef string, weightBytes uint64) CatalogItem {
	ref := strings.TrimSpace(modelRef)
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = "ollama"
	}
	low := strings.ToLower(ref)
	category := "chat"
	pipelines := []string{"chat.general", "text.complete", "text.proofread"}
	maxCtx := 32768
	switch {
	case strings.Contains(low, "embed") || strings.Contains(low, "bge-") || strings.Contains(low, "minilm"):
		category = "embeddings"
		pipelines = []string{"embeddings.generate"}
		maxCtx = 8192
	case strings.Contains(low, "coder") || strings.Contains(low, "codellama") || strings.Contains(low, "starcoder") || strings.Contains(low, "codegemma"):
		category = "code"
		pipelines = []string{"code.assist", "text.complete"}
	}

	estWeight := weightBytes
	if estWeight == 0 {
		estWeight = estimateWeightFromModelRef(low)
	}
	overhead := estWeight / 5
	if overhead < 512*miB {
		overhead = 512 * miB
	}
	minMem := estWeight + overhead

	displayName := ref
	if strings.HasSuffix(strings.ToLower(displayName), ":latest") {
		displayName = displayName[:len(displayName)-len(":latest")]
	}

	desc := fmt.Sprintf("Model from %s library / local managed store (%s).", prov, ref)
	return CatalogItem{
		ID:              "model:" + low,
		Name:            displayName,
		Kind:            "model",
		Category:        category,
		Provider:        prov,
		InstallRef:      ref,
		Pipelines:       pipelines,
		MinMemoryBytes:  minMem,
		WeightBytes:     estWeight,
		MaxContext:      maxCtx,
		AutoInstallable: prov == "ollama",
		Description:     desc,
	}
}

func estimateWeightFromModelRef(lowRef string) uint64 {
	b, _ := EstimateOllamaModelWeight(lowRef, "")
	return b
}

// EstimateOllamaModelWeight estimates Q4 download/memory footprint for an
// arbitrary Ollama Library model ref (with optional Ollama search summary text
// containing parameter size badges like "123b", "8x7b", "70b", "8b").
func EstimateOllamaModelWeight(modelRef, summaryHint string) (uint64, string) {
	lowRef := strings.ToLower(strings.TrimSpace(modelRef))
	lowRef = strings.TrimPrefix(lowRef, "model:")

	// 1. Exact builtin catalog match.
	if item, ok := LookupCatalogItem("model:" + lowRef); ok && item.WeightBytes > 0 {
		return item.WeightBytes, ""
	}
	if strings.HasSuffix(lowRef, ":latest") {
		base := strings.TrimSuffix(lowRef, ":latest")
		if item, ok := LookupCatalogItem("model:" + base); ok && item.WeightBytes > 0 {
			return item.WeightBytes, ""
		}
	}

	// 2. Explicit parameter tag on ref (e.g. ":0.5b", ":3b", ":7b", ":14b", ":32b", ":70b", ":123b", ":8x7b", ":8x22b", ":e4b").
	if idx := strings.LastIndex(lowRef, ":"); idx >= 0 && idx+1 < len(lowRef) {
		tag := lowRef[idx+1:]
		if b, lbl, ok := parseParamSizeToken(tag); ok {
			return b, lbl
		}
	}

	// 3. Well-known untagged Ollama Library families where `:latest` is a known size.
	baseName := lowRef
	if idx := strings.IndexByte(baseName, ':'); idx >= 0 {
		baseName = baseName[:idx]
	}
	knownFamilies := map[string]struct {
		bytes uint64
		label string
	}{
		"mistral-large":   {69 * giB, "123B"},
		"llama3.3":        {42 * giB, "70B"},
		"llama3.1":        {4900 * miB, "8B"},
		"llama3.2":        {2000 * miB, "3B"},
		"llama3":          {4700 * miB, "8B"},
		"mixtral":         {26 * giB, "8x7B"},
		"dolphin-mixtral": {25 * giB, "8x7B"},
		"dolphin3":        {4900 * miB, "8B"},
		"dolphin-llama3":  {4700 * miB, "8B"},
		"command-r-plus":  {59 * giB, "104B"},
		"command-r":       {20 * giB, "35B"},
		"nemotron":        {42 * giB, "70B"},
		"deepseek-v3":     {400 * giB, "671B"},
		"deepseek-r1":     {4700 * miB, "7B"},
		"gemma3n":         {9100 * miB, "E4B"},
		"gemma3":          {3300 * miB, "4B"},
		"gemma2":          {5400 * miB, "9B"},
		"phi4":            {9100 * miB, "14B"},
		"phi3":            {2300 * miB, "3.8B"},
		"qwen2.5":         {4700 * miB, "7B"},
		"qwen2.5-coder":   {4700 * miB, "7B"},
		"qwen3":           {5200 * miB, "8B"},
		"mistral":         {4100 * miB, "7B"},
		"mistral-nemo":    {7100 * miB, "12B"},
		"mistral-small":   {14 * giB, "24B"},
		"codestral":       {13 * giB, "22B"},
		"qwq":             {20 * giB, "32B"},
		"yi-large":        {20 * giB, "34B"},
		"wizardlm2":       {4100 * miB, "7B"},
		"llava":           {4700 * miB, "7B"},
		"nomic-embed-text": {280 * miB, "137M"},
		"mxbai-embed-large": {670 * miB, "335M"},
		"all-minilm":      {46 * miB, "22M"},
	}
	if known, ok := knownFamilies[baseName]; ok {
		return known.bytes, known.label
	}

	// 4. Extract parameter badges from Ollama Library search summary (e.g. "123b", "8x22b", "70b").
	if strings.TrimSpace(summaryHint) != "" {
		// Ollama Library cards list available tags in ascending order (e.g. "7b 14b 32b" or "123b").
		// Use the first/default tag if present, or if only huge tags exist, report that accurately!
		var minBytes uint64
		var minLabel string
		for _, tok := range strings.Fields(strings.ToLower(summaryHint)) {
			tok = strings.Trim(tok, ".,;:()[]")
			if b, lbl, ok := parseParamSizeToken(tok); ok {
				if minBytes == 0 || b < minBytes {
					minBytes = b
					minLabel = lbl
				}
			}
		}
		if minBytes > 0 {
			return minBytes, minLabel
		}
	}

	// Conservative default for unknown untagged Ollama Library pulls (typical 7B–8B Q4).
	return 4500 * miB, "~7-8B"
}

func parseParamSizeToken(raw string) (uint64, string, bool) {
	for _, tok := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool { return r == '-' || r == '_' || r == '/' }) {
		if strings.Contains(tok, "x") && strings.HasSuffix(tok, "b") {
			parts := strings.SplitN(tok[:len(tok)-1], "x", 2)
			var experts, perExpert float64
			if n1, _ := fmt.Sscanf(parts[0], "%f", &experts); n1 == 1 {
				if n2, _ := fmt.Sscanf(parts[1], "%f", &perExpert); n2 == 1 && experts >= 2 && experts <= 64 && perExpert > 0 && perExpert <= 100 {
					// MoE effective Q4 weight is ~0.55 GiB * total params (slightly lower than dense).
					totalB := experts * perExpert
					bytes := uint64(totalB * 0.56 * float64(giB))
					return bytes, strings.ToUpper(tok), true
				}
			}
		}
		if strings.HasPrefix(tok, "e") && strings.HasSuffix(tok, "b") && len(tok) > 2 {
			var eff float64
			if n, err := fmt.Sscanf(tok[1:len(tok)-1], "%f", &eff); err == nil && n == 1 && eff > 0 && eff <= 32 {
				// Gemma3n effective-parameter variants (e2b ~5.6 GiB, e4b ~7.5-9.1 GiB).
				bytes := uint64((eff*1.8 + 1.5) * float64(giB))
				return bytes, strings.ToUpper(tok), true
			}
		}
		if strings.HasSuffix(tok, "b") && len(tok) > 1 {
			numStr := tok[:len(tok)-1]
			var billions float64
			if n, err := fmt.Sscanf(numStr, "%f", &billions); err == nil && n == 1 && billions > 0 && billions <= 700 {
				bytes := uint64(billions * 0.62 * float64(giB))
				if bytes < 450*miB {
					bytes = 450 * miB
				}
				return bytes, strings.ToUpper(tok), true
			}
		}
	}
	return 0, "", false
}

func tierSortRank(color string) int {
	switch color {
	case "green":
		return 0
	case "orange":
		return 1
	default:
		return 2
	}
}

// RecommendCoachModels returns all Coach-eligible starter models graded for
// this exact host, marking the best-fit option as "recommended" and placing it
// first so novice onboarding always defaults to the most reliable Coach.
func RecommendCoachModels(profile HardwareProfile, installedModels map[string]bool, availableAdapters map[string]bool) []CatalogFitResult {
	all := EvaluateCatalog(profile, installedModels, availableAdapters)
	coaches := make([]CatalogFitResult, 0, 4)
	bestIdx := -1
	var bestWeight uint64
	for _, r := range all {
		if !r.Item.CoachEligible {
			continue
		}
		coaches = append(coaches, r)
		idx := len(coaches) - 1
		if r.Selectable {
			// Pick the smartest benchmark-validated Coach that fits cleanly:
			// <=6 GiB CPU-only -> 0.5B; <=10 GiB CPU-only -> 1.5B; >=12 GiB RAM or GPU -> 3B default.
			maxCoachWeight := uint64(2500 * miB)
			if profile.CPUOnly && profile.SystemRAMBytes <= 6*giB {
				maxCoachWeight = 700 * miB
			} else if profile.CPUOnly && profile.SystemRAMBytes <= 10*giB {
				maxCoachWeight = 1400 * miB
			}
			if r.Item.WeightBytes <= maxCoachWeight && r.Item.WeightBytes >= bestWeight {
				bestWeight = r.Item.WeightBytes
				bestIdx = idx
			}
		}
	}
	if bestIdx >= 0 {
		coaches[bestIdx].Compatibility = "recommended"
		coaches[bestIdx].Reason = "Recommended Default Coach for your hardware: " + coaches[bestIdx].Reason
		if bestIdx > 0 {
			rec := coaches[bestIdx]
			copy(coaches[1:bestIdx+1], coaches[0:bestIdx])
			coaches[0] = rec
		}
	}
	return coaches
}

func evaluateSingleCatalogItem(
	item CatalogItem,
	profile HardwareProfile,
	installedModels map[string]bool,
	availableAdapters map[string]bool,
) CatalogFitResult {
	res := CatalogFitResult{
		Item:             item,
		AlreadyInstalled: isModelInstalled(item.InstallRef, installedModels),
		TotalPipesCount:  len(profile.DetectedPipes),
	}

	// Check connector adapter availability for planned tools (e.g. speech adapters not yet wired).
	if item.Kind == "tool" && availableAdapters != nil {
		if !availableAdapters[item.Provider] && (item.Provider == "faster-whisper" || item.Provider == "kokoro-fastapi") {
			res.Compatibility = "incompatible"
			res.TierColor = "red"
			res.Selectable = false
			res.Reason = fmt.Sprintf("Connector adapter for %s is not installed in this Romy build yet", item.Provider)
			return res
		}
	}

	// Evaluate every detected hardware pipe on this machine so we know whether
	// this item runs everywhere (green), on specific pipe(s) only (orange), or
	// nowhere on this hardware (red).
	var bestPipe *DetectedComputePipe
	var bestScore int
	var gpuMemoryMax uint64
	var cudaMemoryMax uint64
	var anyMemoryMax uint64
	var compatLabels []string

	for i := range profile.DetectedPipes {
		p := &profile.DetectedPipes[i]
		if p.UsableMemBytes > anyMemoryMax {
			anyMemoryMax = p.UsableMemBytes
		}
		if p.ComputeClass != "cpu" && p.UsableMemBytes > gpuMemoryMax {
			gpuMemoryMax = p.UsableMemBytes
		}
		if p.ComputeClass == "cuda" && p.UsableMemBytes > cudaMemoryMax {
			cudaMemoryMax = p.UsableMemBytes
		}

		if item.RequiresCUDA && p.ComputeClass != "cuda" {
			continue
		}
		if item.RequiresGPU && p.ComputeClass == "cpu" {
			continue
		}
		if item.MinVRAMBytes > 0 && p.ComputeClass != "cpu" {
			availVRAM := p.VRAMTotalBytes
			if availVRAM == 0 {
				availVRAM = p.UsableMemBytes
			}
			if availVRAM < item.MinVRAMBytes {
				continue
			}
		}
		if p.UsableMemBytes < item.MinMemoryBytes {
			continue
		}

		compatLabels = append(compatLabels, shortPipeClassLabel(*p))
		score := pipeTierScore(p.ComputeClass)
		if bestPipe == nil || score > bestScore || (score == bestScore && p.UsableMemBytes > bestPipe.UsableMemBytes) {
			bestPipe = p
			bestScore = score
		}
	}

	if bestPipe == nil {
		res.Compatibility = "incompatible"
		res.TierColor = "red"
		res.Selectable = false
		switch {
		case item.RequiresCUDA && cudaMemoryMax == 0:
			res.Reason = fmt.Sprintf("Requires an NVIDIA CUDA GPU (%s+ VRAM); no CUDA GPU was detected on this machine", formatGiB(item.MinVRAMBytes))
		case item.RequiresCUDA && cudaMemoryMax < item.MinVRAMBytes:
			res.Reason = fmt.Sprintf("Requires %s+ CUDA VRAM; your CUDA GPU has ~%s usable VRAM", formatGiB(item.MinVRAMBytes), formatGiB(cudaMemoryMax))
		case item.RequiresGPU && profile.CPUOnly:
			res.Reason = fmt.Sprintf("Requires a GPU with %s+ VRAM; this machine is configured for CPU-only operation", formatGiB(item.MinVRAMBytes))
		case item.RequiresGPU && gpuMemoryMax < item.MinMemoryBytes:
			res.Reason = fmt.Sprintf("Requires %s+ GPU memory; your detected GPU pipe has ~%s usable memory", formatGiB(item.MinMemoryBytes), formatGiB(gpuMemoryMax))
		default:
			res.Reason = fmt.Sprintf("Requires ~%s memory; your largest compute pipe has ~%s usable memory", formatGiB(item.MinMemoryBytes), formatGiB(anyMemoryMax))
		}
		return res
	}

	res.Selectable = true
	res.CompatiblePipesCount = len(compatLabels)
	res.CompatiblePipeLabels = compatLabels
	res.BestPipeID = bestPipe.ID
	res.BestPipeLabel = bestPipe.Label
	if item.MaxContext > 0 {
		res.RecommendedContext = SafeContextWindow(item.WeightBytes, bestPipe.UsableMemBytes, item.MaxContext)
	}

	totalPipes := len(profile.DetectedPipes)
	allPipesFit := totalPipes > 0 && res.CompatiblePipesCount >= totalPipes
	headroomRatio := float64(bestPipe.UsableMemBytes) / float64(maxUint64(item.MinMemoryBytes, 1))

	if allPipesFit && (totalPipes > 1 || headroomRatio >= 1.25) {
		res.TierColor = "green"
		res.Compatibility = "compatible"
	} else {
		res.TierColor = "orange"
		res.Compatibility = "constrained"
	}

	pipeSummary := strings.Join(compatLabels, ", ")
	if totalPipes > 1 {
		if res.TierColor == "green" {
			if res.RecommendedContext > 0 {
				res.Reason = fmt.Sprintf("Runs on all %d pipes (%s) · up to %dk context", totalPipes, pipeSummary, res.RecommendedContext/1024)
			} else {
				res.Reason = fmt.Sprintf("Runs on all %d pipes (%s)", totalPipes, pipeSummary)
			}
		} else {
			if res.RecommendedContext > 0 {
				res.Reason = fmt.Sprintf("Runs on %d of %d pipes (%s) · up to %dk context", res.CompatiblePipesCount, totalPipes, pipeSummary, res.RecommendedContext/1024)
			} else {
				res.Reason = fmt.Sprintf("Runs on %d of %d pipes (%s)", res.CompatiblePipesCount, totalPipes, pipeSummary)
			}
		}
	} else {
		if res.RecommendedContext > 0 {
			res.Reason = fmt.Sprintf("Fits on %s (~%s usable) · up to %dk context", bestPipe.Label, formatGiB(bestPipe.UsableMemBytes), res.RecommendedContext/1024)
		} else {
			res.Reason = fmt.Sprintf("Compatible with %s (~%s usable)", bestPipe.Label, formatGiB(bestPipe.UsableMemBytes))
		}
	}
	return res
}

func shortPipeClassLabel(p DetectedComputePipe) string {
	switch strings.ToLower(p.ComputeClass) {
	case "cuda":
		return "CUDA"
	case "rocm":
		return "ROCm"
	case "vulkan":
		if strings.Contains(strings.ToLower(p.Label), "igpu") {
			return "iGPU"
		}
		return "Vulkan"
	case "igpu":
		return "iGPU"
	case "gpu":
		return "GPU"
	default:
		return "CPU"
	}
}

func pipeTierScore(computeClass string) int {
	switch computeClass {
	case "cuda":
		return 50
	case "gpu":
		return 40
	case "rocm":
		return 35
	case "vulkan":
		return 30
	case "igpu":
		return 25
	default:
		return 10
	}
}

func isModelInstalled(ref string, installed map[string]bool) bool {
	if len(installed) == 0 || strings.TrimSpace(ref) == "" {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(ref))
	base := strings.TrimSuffix(low, ":latest")
	if installed[low] || installed[base] || installed[base+":latest"] {
		return true
	}
	for k := range installed {
		if strings.HasSuffix(k, ".part") || strings.HasSuffix(k, ".tmp") {
			continue
		}
		if strings.TrimSuffix(k, ":latest") == base {
			return true
		}
	}
	return false
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}
