package advisor

import (
	"fmt"
	"sort"
	"strings"
)

// LivePipe captures the live state and current workload of one Romy-managed
// backend so Coach can choose the best pipe + model right now.
type LivePipe struct {
	BackendID          string            `json:"backend_id"`
	Name               string            `json:"name"`
	DisplayLabel       string            `json:"display_label"`
	Provider           string            `json:"provider"`
	ComputeTag         string            `json:"compute_tag"`
	State              string            `json:"state"` // running, stopped, error, external
	Managed            bool              `json:"managed"`
	Enabled            bool              `json:"enabled"`
	VRAMBytes          uint64            `json:"vram_bytes,omitempty"`
	ActiveModelCount   int               `json:"active_model_count"`
	ActiveModels       []string          `json:"active_models,omitempty"`
	ActiveVRAMBytes    int64             `json:"active_vram_bytes"`
	InstalledModels    []string          `json:"installed_models,omitempty"`
	ModelSizes         map[string]uint64 `json:"model_sizes,omitempty"`
	SupportedPipelines []string          `json:"supported_pipelines,omitempty"`
}

// ModelPipelinePairing maps one installed model on one Romy-managed pipe to a
// specific Romy pipeline, recording whether it can operate there and why.
type ModelPipelinePairing struct {
	BackendID    string `json:"backend_id"`
	DisplayLabel string `json:"display_label"`
	Provider     string `json:"provider"`
	ComputeTag   string `json:"compute_tag"`
	Model        string `json:"model"`
	PipelineID   string `json:"pipeline_id"`
	PipelineName string `json:"pipeline_name"`
	Suitable     bool   `json:"suitable"`
	Reason       string `json:"reason"`
}

// CoachAdvice is a real-time, workload-aware recommendation from Coach naming
// the best pipe and model for a task at this moment plus all alternatives.
type CoachAdvice struct {
	Task                 string              `json:"task"`
	DetectedPipelineID   string              `json:"detected_pipeline_id"`
	CoachConfigured      bool                `json:"coach_configured"`
	CoachModel           string              `json:"coach_model,omitempty"`
	CoachBackendID       string              `json:"coach_backend_id,omitempty"`
	HasRecommendation    bool                `json:"has_recommendation"`
	RecommendedBackendID string              `json:"recommended_backend_id,omitempty"`
	RecommendedLabel     string              `json:"recommended_label,omitempty"`
	RecommendedModel     string              `json:"recommended_model,omitempty"`
	RecommendedReason    string              `json:"recommended_reason"`
	WorkloadSummary      string              `json:"workload_summary"`
	Alternatives         []CoachCandidateRow `json:"alternatives"`
}

// CoachCandidateRow describes one candidate pipe+model considered by Coach.
type CoachCandidateRow struct {
	BackendID        string `json:"backend_id"`
	DisplayLabel     string `json:"display_label"`
	ComputeTag       string `json:"compute_tag"`
	Model            string `json:"model,omitempty"`
	Selectable       bool   `json:"selectable"`
	ActiveModelCount int    `json:"active_model_count"`
	Reason           string `json:"reason"`
	Score            int    `json:"-"`
}

// InferPipelineFromTask maps a user's plain-English task or pipeline ID to the
// closest Romy pipeline ID.
func InferPipelineFromTask(task string) string {
	low := strings.ToLower(strings.TrimSpace(task))
	switch low {
	case "chat.general", "code.assist", "text.complete", "text.proofread",
		"media.image.generate", "embeddings.generate", "speech.transcribe", "speech.synthesize":
		return low
	}
	switch {
	case strings.Contains(low, "image") || strings.Contains(low, "picture") || strings.Contains(low, "draw") || strings.Contains(low, "render") || strings.Contains(low, "comfy") || strings.Contains(low, "sdxl") || strings.Contains(low, "flux"):
		return "media.image.generate"
	case strings.Contains(low, "code") || strings.Contains(low, "debug") || strings.Contains(low, "refactor") || strings.Contains(low, "program") || strings.Contains(low, "script") || strings.Contains(low, "golang") || strings.Contains(low, "python"):
		return "code.assist"
	case strings.Contains(low, "proofread") || strings.Contains(low, "grammar") || strings.Contains(low, "edit"):
		return "text.proofread"
	case strings.Contains(low, "embed") || strings.Contains(low, "index") || strings.Contains(low, "knowledge"):
		return "embeddings.generate"
	case strings.Contains(low, "transcribe") || strings.Contains(low, "speech to text") || strings.Contains(low, "whisper"):
		return "speech.transcribe"
	case strings.Contains(low, "speak") || strings.Contains(low, "voice") || strings.Contains(low, "tts") || strings.Contains(low, "text to speech"):
		return "speech.synthesize"
	default:
		return "chat.general"
	}
}

// RecommendForTask evaluates every live Romy-managed pipe and its current
// workload to pick the best pipe + model for the requested task right now.
func RecommendForTask(task string, pipes []LivePipe, coachBackendID, coachModel string) CoachAdvice {
	pipelineID := InferPipelineFromTask(task)
	advice := CoachAdvice{
		Task:               strings.TrimSpace(task),
		DetectedPipelineID: pipelineID,
		CoachConfigured:    coachBackendID != "" && coachModel != "",
		CoachBackendID:     coachBackendID,
		CoachModel:         coachModel,
		Alternatives:       make([]CoachCandidateRow, 0),
	}

	busyPipes := 0
	runningPipes := 0
	for _, p := range pipes {
		if p.Managed && p.State == "running" {
			runningPipes++
			if p.ActiveModelCount > 0 {
				busyPipes++
			}
		}
	}
	advice.WorkloadSummary = fmt.Sprintf("%d running managed pipe(s), %d currently holding active model(s)", runningPipes, busyPipes)

	suitable := make([]CoachCandidateRow, 0)
	unsuitable := make([]CoachCandidateRow, 0)

	for _, p := range pipes {
		if !p.Managed {
			unsuitable = append(unsuitable, CoachCandidateRow{
				BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
				Selectable: false, Reason: "External service (observation-only; Romy operates only managed pipes)",
			})
			continue
		}
		if !p.Enabled {
			unsuitable = append(unsuitable, CoachCandidateRow{
				BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
				Selectable: false, Reason: "Pipe is disabled",
			})
			continue
		}
		if !supportsPipeline(p.SupportedPipelines, pipelineID) {
			unsuitable = append(unsuitable, CoachCandidateRow{
				BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
				Selectable: false, Reason: fmt.Sprintf("Provider %s does not support pipeline %s", p.Provider, pipelineID),
			})
			continue
		}
		if len(p.InstalledModels) == 0 {
			unsuitable = append(unsuitable, CoachCandidateRow{
				BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
				Selectable: false, Reason: "No models currently loaded or installed on this pipe",
			})
			continue
		}

		for _, modelID := range p.InstalledModels {
			if isEmbeddingModel(modelID) && pipelineID != "embeddings.generate" {
				unsuitable = append(unsuitable, CoachCandidateRow{
					BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
					Model: modelID, Selectable: false,
					Reason: "Embedding-only model cannot run text or image generation",
				})
				continue
			}
			if isGrammarModel(modelID) && pipelineID != "text.proofread" {
				unsuitable = append(unsuitable, CoachCandidateRow{
					BackendID: p.BackendID, DisplayLabel: p.DisplayLabel, ComputeTag: p.ComputeTag,
					Model: modelID, Selectable: false,
					Reason: "Grammar/typo specialist model (reserved for input cleanup and proofreading)",
				})
				continue
			}

			score := 20
			reasons := make([]string, 0, 4)

			// Compute tier preference
			tierLow := strings.ToLower(p.ComputeTag)
			switch {
			case strings.Contains(tierLow, "cuda"):
				score += 30
				reasons = append(reasons, "CUDA GPU pipe")
			case strings.Contains(tierLow, "gpu") && !strings.Contains(tierLow, "igpu"):
				score += 24
				reasons = append(reasons, "Discrete GPU pipe")
			case strings.Contains(tierLow, "vulkan") || strings.Contains(tierLow, "rocm") || strings.Contains(tierLow, "igpu"):
				score += 18
				reasons = append(reasons, "iGPU/Vulkan pipe")
			default:
				score += 10
				reasons = append(reasons, "CPU pipe")
			}

			// Live workload awareness!
			if p.State == "running" {
				score += 15
			} else {
				score -= 10
				reasons = append(reasons, "stopped (needs start)")
			}
			isWarm := containsFold(p.ActiveModels, modelID)
			otherBusyCount := countOtherActiveModels(p, modelID, coachBackendID, coachModel)
			if isWarm {
				// Already loaded in memory on this pipe — instant response!
				score += 14
				reasons = append(reasons, "already warm in memory")
			} else if otherBusyCount > 0 {
				// Pipe is busy with a different non-Coach model — prefer an idle pipe if available!
				score -= 20
				reasons = append(reasons, fmt.Sprintf("busy (%d other model loaded)", otherBusyCount))
			} else {
				score += 12
				if p.ActiveModelCount > 0 {
					reasons = append(reasons, "ready (Coach cached)")
				} else {
					reasons = append(reasons, "idle pipe")
				}
			}

			// Hardware VRAM-fit & interactive latency scoring so Coach automatically
			// selects fast VRAM-resident 7B-8B models on 8 GiB GPUs instead of spilling
			// 20-26 GiB models (e.g. mixtral / 32b) onto slow Vulkan/CPU RAM.
			modelBytes := lookupModelSizeBytes(p, modelID)
			if isDiscreteGPUPipe(tierLow) && p.VRAMBytes > 0 && modelBytes > 0 {
				if modelBytes <= uint64(float64(p.VRAMBytes)*0.88) {
					score += 18
					reasons = append(reasons, "fits in VRAM")
					if modelBytes <= 5500*miB {
						score += 4
					}
				} else if modelBytes > p.VRAMBytes*2 {
					score -= 42
					reasons = append(reasons, "exceeds VRAM (heavy CPU spill)")
				} else if modelBytes > p.VRAMBytes {
					score -= 18
					reasons = append(reasons, "exceeds VRAM (partial offload)")
				}
			} else if !isDiscreteGPUPipe(tierLow) && modelBytes > 0 {
				if modelBytes >= 15*giB {
					score -= 35
					reasons = append(reasons, "very large model (slow on iGPU/CPU)")
				} else if modelBytes >= 9*giB {
					score -= 12
					reasons = append(reasons, "large model for iGPU/CPU")
				}
			}

			// Model specialization & capability fit
			if isVisionOnlyModel(modelID) && (pipelineID == "chat.general" || pipelineID == "code.assist" || pipelineID == "text.proofread") {
				score -= 45
				reasons = append(reasons, "vision-specialized model (reserved for visual analysis)")
			} else if pipelineID == "text.proofread" && isGrammarModel(modelID) {
				score += 55
				reasons = append(reasons, "dedicated grammar & typo specialist")
			} else if pipelineID == "code.assist" && isCodeModel(modelID) {
				score += 35
				reasons = append(reasons, "code-specialized model")
			} else if (pipelineID == "chat.general" || pipelineID == "text.proofread") && isCodeModel(modelID) {
				score -= 18
			} else if pipelineID == "chat.general" || pipelineID == "text.proofread" {
				score += 15
				reasons = append(reasons, "general chat fit")
				if coachModel != "" && strings.EqualFold(modelID, coachModel) {
					score -= 12
					reasons = append(reasons, "assigned Coach model (prefer larger chat LLM)")
				}
				score += chatCapabilitySizeBonus(modelID)
			}

			suitable = append(suitable, CoachCandidateRow{
				BackendID:        p.BackendID,
				DisplayLabel:     p.DisplayLabel,
				ComputeTag:       p.ComputeTag,
				Model:            modelID,
				Selectable:       true,
				ActiveModelCount: p.ActiveModelCount,
				Reason:           strings.Join(reasons, ", "),
				Score:            score,
			})
		}
	}

	sort.Slice(suitable, func(i, j int) bool {
		if suitable[i].Score != suitable[j].Score {
			return suitable[i].Score > suitable[j].Score
		}
		if suitable[i].BackendID != suitable[j].BackendID {
			return suitable[i].BackendID < suitable[j].BackendID
		}
		return suitable[i].Model < suitable[j].Model
	})

	if len(suitable) > 0 {
		best := suitable[0]
		advice.HasRecommendation = true
		advice.RecommendedBackendID = best.BackendID
		advice.RecommendedLabel = best.DisplayLabel
		advice.RecommendedModel = best.Model
		advice.RecommendedReason = best.Reason
	} else {
		advice.RecommendedReason = fmt.Sprintf("No currently running managed pipe + installed model can run %s; check Sources Catalog to install a compatible option", pipelineID)
	}

	advice.Alternatives = append(advice.Alternatives, suitable...)
	advice.Alternatives = append(advice.Alternatives, unsuitable...)
	return advice
}

func supportsPipeline(supported []string, pipelineID string) bool {
	for _, id := range supported {
		if id == pipelineID {
			return true
		}
	}
	return false
}

func containsFold(items []string, needle string) bool {
	for _, s := range items {
		if strings.EqualFold(strings.TrimSpace(s), strings.TrimSpace(needle)) {
			return true
		}
	}
	return false
}

func countOtherActiveModels(p LivePipe, candidateModel, coachBackendID, coachModel string) int {
	if len(p.ActiveModels) == 0 {
		return p.ActiveModelCount
	}
	count := 0
	for _, am := range p.ActiveModels {
		trimmed := strings.TrimSpace(am)
		if trimmed == "" || strings.EqualFold(trimmed, strings.TrimSpace(candidateModel)) {
			continue
		}
		// Holding lightweight pre-processing helpers (Coach or grammar cleaner)
		// cached on a GPU pipe does not block interactive chat routing onto it.
		if p.BackendID == coachBackendID && coachModel != "" && strings.EqualFold(trimmed, strings.TrimSpace(coachModel)) {
			continue
		}
		if isGrammarModel(trimmed) {
			continue
		}
		count++
	}
	return count
}

func isDiscreteGPUPipe(tierLow string) bool {
	return strings.Contains(tierLow, "cuda") || (strings.Contains(tierLow, "gpu") && !strings.Contains(tierLow, "igpu"))
}

func lookupModelSizeBytes(p LivePipe, modelID string) uint64 {
	if len(p.ModelSizes) > 0 {
		if sz, ok := p.ModelSizes[modelID]; ok && sz > 0 {
			return sz
		}
		low := strings.ToLower(strings.TrimSpace(modelID))
		for k, sz := range p.ModelSizes {
			if sz > 0 && strings.EqualFold(strings.TrimSpace(k), low) {
				return sz
			}
		}
	}
	l := strings.ToLower(modelID)
	switch {
	case strings.Contains(l, "mixtral") || strings.Contains(l, ":46b") || strings.Contains(l, ":47b"):
		return 26 * giB
	case strings.Contains(l, ":70b") || strings.Contains(l, ":72b"):
		return 42 * giB
	case strings.Contains(l, ":32b") || strings.Contains(l, ":33b") || strings.Contains(l, ":34b"):
		return 20 * giB
	case strings.Contains(l, ":24b") || strings.Contains(l, ":27b"):
		return 16 * giB
	case strings.Contains(l, ":14b") || strings.Contains(l, "gemma3n"):
		return 9 * giB
	case strings.Contains(l, ":12b"):
		return 8 * giB
	case strings.Contains(l, "gemma4"):
		return 6500 * miB
	case strings.Contains(l, ":7b") || strings.Contains(l, ":8b") || strings.Contains(l, ":9b") || strings.Contains(l, "llama3"):
		return 4900 * miB
	case strings.Contains(l, ":3b"):
		return 2 * giB
	case strings.Contains(l, ":0.5b") || strings.Contains(l, ":1b") || strings.Contains(l, ":1.5b"):
		return 1 * giB
	default:
		return 0
	}
}

func chatCapabilitySizeBonus(modelID string) int {
	l := strings.ToLower(modelID)
	bonus := 0
	switch {
	case strings.Contains(l, ":0.5b") || strings.Contains(l, ":1b") || strings.Contains(l, ":1.5b"):
		bonus = -12
	case strings.Contains(l, ":24b") || strings.Contains(l, ":27b") || strings.Contains(l, ":32b") || strings.Contains(l, "mixtral"):
		bonus = 20
	case strings.Contains(l, ":12b") || strings.Contains(l, ":14b") || strings.Contains(l, "gemma3n"):
		bonus = 16
	case strings.Contains(l, ":7b") || strings.Contains(l, ":8b") || strings.Contains(l, ":9b") || strings.Contains(l, "gemma4") || strings.Contains(l, "llama3"):
		bonus = 18
	}
	// Slight grounding preference for standard instruct models (e.g. llama3.1:8b with
	// 128K context) over uncensored fine-tunes (e.g. dolphin-llama3 8K context).
	if strings.Contains(l, "llama3.1") || strings.Contains(l, "qwen2.5:7b") || strings.Contains(l, "qwen2.5:14b") {
		bonus += 3
	}
	return bonus
}

func isGrammarModel(modelID string) bool {
	l := strings.ToLower(modelID)
	for _, m := range []string{"grmr", "coedit", "fauxpaslife/properly", ":properly"} {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func isVisionOnlyModel(modelID string) bool {
	l := strings.ToLower(modelID)
	for _, m := range []string{"-vision", "llava", "bakllava", "moondream", "minicpm-v", "pixtral", "qwen2-vl", "qwen2.5vl"} {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func isEmbeddingModel(modelID string) bool {
	low := strings.ToLower(modelID)
	for _, m := range []string{"embed", "bge-", "e5-", "gte-", "rerank"} {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

func isCodeModel(modelID string) bool {
	low := strings.ToLower(modelID)
	for _, m := range []string{"coder", "codellama", "starcoder", "codegemma", "devstral", "codestral", "deepseek-r1"} {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}
