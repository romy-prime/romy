package app

import (
	"fmt"
	"strings"

	"romy/internal/config"
	"romy/internal/connectors"
)

// BackendDisplayTags holds additive, Core-computed human-readable compute and
// pipeline tags so Manage, Romy-Face, and romyctl can distinguish backends
// without relying on port numbers while preserving existing names intact.
type BackendDisplayTags struct {
	ComputeTag   string   `json:"compute_tag"`
	PipelineTags []string `json:"pipeline_tags,omitempty"`
	TagBadge     string   `json:"tag_badge,omitempty"`
	DisplayLabel string   `json:"display_label"`
}

// ComputeBackendDisplayTags derives compute-tier and pipeline-role display tags
// for a configured backend without probing external services.
func (s *Service) ComputeBackendDisplayTags(backend config.Backend) BackendDisplayTags {
	var rt *config.ProviderRuntime
	if s != nil && s.Config != nil {
		cfg := s.Config.Snapshot()
		for i := range cfg.Runtime.Providers {
			if cfg.Runtime.Providers[i].BackendID == backend.ID && strings.EqualFold(cfg.Runtime.Providers[i].Management, "managed") {
				cp := cfg.Runtime.Providers[i]
				rt = &cp
				break
			}
		}
	}
	return computeBackendDisplayTags(backend, rt)
}

func computeBackendDisplayTags(backend config.Backend, managedRuntime *config.ProviderRuntime) BackendDisplayTags {
	computeTag := deriveComputeTag(backend, managedRuntime)
	pipelineTags := derivePipelineTags(backend.Provider)

	badgeParts := make([]string, 0, 2)
	if computeTag != "" {
		badgeParts = append(badgeParts, computeTag)
	}
	if len(pipelineTags) > 0 {
		badgeParts = append(badgeParts, strings.Join(pipelineTags, "/"))
	}
	badge := ""
	if len(badgeParts) > 0 {
		badge = "[" + strings.Join(badgeParts, " · ") + "]"
	}

	baseName := strings.TrimSpace(backend.Name)
	if baseName == "" {
		baseName = backend.ID
	}
	display := baseName
	if badge != "" && !strings.Contains(baseName, badge) {
		display = fmt.Sprintf("%s %s", baseName, badge)
	}
	return BackendDisplayTags{
		ComputeTag:   computeTag,
		PipelineTags: pipelineTags,
		TagBadge:     badge,
		DisplayLabel: display,
	}
}

func deriveComputeTag(backend config.Backend, rt *config.ProviderRuntime) string {
	target := strings.ToLower(strings.TrimSpace(backend.ExecutionTarget))
	envHint := runtimeComputeHint(rt)

	switch target {
	case "cuda":
		return "CUDA"
	case "rocm":
		return "ROCm"
	case "vulkan":
		return "Vulkan"
	case "cpu":
		return "CPU"
	case "gpu":
		if envHint == "CUDA" || envHint == "ROCm" || envHint == "Vulkan" {
			return "GPU/" + envHint
		}
		return "GPU"
	case "igpu":
		if envHint == "ROCm" || envHint == "Vulkan" {
			return "iGPU/" + envHint
		}
		return "iGPU"
	case "auto":
		if envHint != "" {
			return envHint
		}
		return "Auto"
	default:
		if envHint != "" {
			return envHint
		}
		lowerName := strings.ToLower(backend.Name + " " + backend.ID)
		switch {
		case strings.Contains(lowerName, "cuda"):
			return "CUDA"
		case strings.Contains(lowerName, "rocm"):
			return "ROCm"
		case strings.Contains(lowerName, "vulkan"):
			return "Vulkan"
		case strings.Contains(lowerName, "igpu"):
			return "iGPU"
		case strings.Contains(lowerName, "gpu"):
			return "GPU"
		case strings.Contains(lowerName, "cpu"):
			return "CPU"
		}
		return "Unverified"
	}
}

func runtimeComputeHint(rt *config.ProviderRuntime) string {
	if rt == nil {
		return ""
	}
	if v := strings.TrimSpace(rt.Environment["OLLAMA_NUM_GPU"]); v == "0" {
		return "CPU"
	}
	if v := strings.ToLower(strings.TrimSpace(rt.Environment["OLLAMA_LLM_LIBRARY"])); strings.HasPrefix(v, "cpu") {
		return "CPU"
	}
	if v := strings.TrimSpace(rt.Environment["CUDA_VISIBLE_DEVICES"]); v != "" && v != "-1" && !strings.EqualFold(v, "none") {
		return "CUDA"
	}
	if v := strings.TrimSpace(rt.Environment["ROCR_VISIBLE_DEVICES"]); v != "" && v != "-1" {
		return "ROCm"
	}
	if v := strings.TrimSpace(rt.Environment["HIP_VISIBLE_DEVICES"]); v != "" && v != "-1" {
		return "ROCm"
	}
	if v := strings.TrimSpace(rt.Environment["GGML_VK_VISIBLE_DEVICES"]); v != "" && v != "-1" {
		return "Vulkan"
	}
	if v := strings.ToLower(strings.TrimSpace(rt.Environment["OLLAMA_VULKAN"])); v == "1" || v == "true" {
		return "Vulkan"
	}
	for i := 0; i < len(rt.Args); i++ {
		arg := strings.TrimSpace(rt.Args[i])
		next := ""
		if i+1 < len(rt.Args) {
			next = strings.TrimSpace(rt.Args[i+1])
		}
		if (arg == "-ngl" || arg == "--gpu-layers" || arg == "--n-gpu-layers") && next == "0" {
			return "CPU"
		}
		if arg == "-dev" || arg == "--device" {
			lower := strings.ToLower(next)
			switch {
			case strings.Contains(lower, "cuda"):
				return "CUDA"
			case strings.Contains(lower, "rocm") || strings.Contains(lower, "hip"):
				return "ROCm"
			case strings.Contains(lower, "vulkan"):
				return "Vulkan"
			case lower == "none" || lower == "cpu":
				return "CPU"
			}
		}
	}
	return ""
}

func derivePipelineTags(provider string) []string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return nil
	}
	endpoints := connectors.BuiltinEndpointRegistry()
	seen := map[string]bool{}
	tags := make([]string, 0, 4)
	for _, p := range builtinPipelines {
		op, err := endpoints.Resolve(provider, p.RequiredOperation)
		if err != nil || op.RequestSchema == nil || op.ResponseSchema == nil {
			continue
		}
		label := shortPipelineTag(p.ID)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		tags = append(tags, label)
	}
	return tags
}

func shortPipelineTag(pipelineID string) string {
	switch pipelineID {
	case "chat.general":
		return "Chat"
	case "code.assist":
		return "Code"
	case "text.complete":
		return "Text"
	case "media.image.generate":
		return "Image"
	case "embeddings.generate":
		return "Embed"
	case "speech.transcribe":
		return "STT"
	case "speech.synthesize":
		return "TTS"
	default:
		return ""
	}
}
