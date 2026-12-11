package app

import (
	"context"
	"fmt"
	"strings"
)

// ResolveAutoPipeline uses Romy's Coach/orchestrator logic to pick the right
// pipeline (chat, code, proofread, or ComfyUI image generation) and preferred
// idle compute pipe from the user's natural-language request.
func (s *Service) resolveOrchestratedPipeline(
	ctx context.Context,
	req PipelineExecuteRequest,
	evals []PipelineEvaluation,
) (pipelineID string, backendID string, model string, selectionMode string, selectionReason string, refreshedEvals []PipelineEvaluation, err error) {
	refreshedEvals = evals
	prompt := extractLatestUserText(req)
	intentPipeline, intentLabel := classifyUserIntent(prompt)

	findEval := func(list []PipelineEvaluation, id string) *PipelineEvaluation {
		for i := range list {
			if list[i].Pipeline.ID == id {
				return &list[i]
			}
		}
		return nil
	}

	// If the user asked to create/draw an image and a managed ComfyUI runtime
	// is installed but currently stopped, start it automatically on demand.
	if intentPipeline == "media.image.generate" {
		ev := findEval(refreshedEvals, "media.image.generate")
		if ev == nil || !ev.Available {
			if started := s.tryStartStoppedComfyUI(ctx); started {
				refreshedEvals = s.EvaluatePipelines(ctx)
				ev = findEval(refreshedEvals, "media.image.generate")
			}
		}
		if ev == nil || !ev.Available || ev.Recommended == nil {
			reason := "ComfyUI image engine or an image checkpoint is not ready yet"
			if ev != nil && strings.TrimSpace(ev.UnavailableReason) != "" {
				reason = ev.UnavailableReason
			}
			return "", "", "", "", "", refreshedEvals, fmt.Errorf(
				"image generation is not ready yet (%s). Open Romy Manager → Models & Tools to install ComfyUI and a checkpoint such as Stable Diffusion 1.5",
				reason,
			)
		}
		return "media.image.generate", ev.Recommended.BackendID, ev.Recommended.Model,
			"coach-auto",
			fmt.Sprintf("Coach detected %s → %s (%s)", intentLabel, ev.Recommended.DisplayLabel, ev.Recommended.Model),
			refreshedEvals, nil
	}

	// Select target text/code/proofread pipeline, falling back cleanly to chat.general.
	chosenEval := findEval(refreshedEvals, intentPipeline)
	if chosenEval == nil || !chosenEval.Available {
		chosenEval = findEval(refreshedEvals, "chat.general")
	}
	if chosenEval == nil || !chosenEval.Available {
		for i := range refreshedEvals {
			if refreshedEvals[i].Available && refreshedEvals[i].Pipeline.Modality == "text" {
				chosenEval = &refreshedEvals[i]
				break
			}
		}
	}
	if chosenEval == nil || !chosenEval.Available || chosenEval.Recommended == nil {
		return "", "", "", "", "", refreshedEvals, fmt.Errorf(
			"no Romy-managed pipeline is currently ready; start a compute pipe or install a model in Romy Manager",
		)
	}

	// Consult Coach live workload advisor so busy pipes are avoided automatically.
	if strings.TrimSpace(req.BackendID) == "" && strings.TrimSpace(req.Model) == "" && prompt != "" {
		advice := s.AdvisorRecommend(ctx, prompt)
		if advice.HasRecommendation && advice.RecommendedBackendID != "" {
			for _, cand := range chosenEval.Candidates {
				if !cand.Suitable {
					continue
				}
				if cand.BackendID == advice.RecommendedBackendID &&
					(advice.RecommendedModel == "" || strings.EqualFold(cand.Model, advice.RecommendedModel)) {
					return chosenEval.Pipeline.ID, cand.BackendID, cand.Model,
						"coach-auto",
						fmt.Sprintf("Coach routed %s → %s (%s)", intentLabel, cand.DisplayLabel, cand.Model),
						refreshedEvals, nil
				}
			}
		}
	}

	return chosenEval.Pipeline.ID, chosenEval.Recommended.BackendID, chosenEval.Recommended.Model,
		"coach-auto",
		fmt.Sprintf("Coach routed %s → %s (%s)", intentLabel, chosenEval.Recommended.DisplayLabel, chosenEval.Recommended.Model),
		refreshedEvals, nil
}

func (s *Service) tryStartStoppedComfyUI(ctx context.Context) bool {
	cfg := s.Config.Snapshot()
	for _, b := range cfg.Backends {
		if !b.Enabled || !strings.EqualFold(b.Provider, "comfyui") {
			continue
		}
		if !hasManagedRuntime(cfg, b.ID) {
			continue
		}
		if s.IsManagedRuntimeStopped(b.ID) {
			if _, err := s.StartRuntime(ctx, b.ID); err == nil {
				return true
			}
		}
	}
	return false
}

func extractLatestUserText(req PipelineExecuteRequest) string {
	if p := strings.TrimSpace(req.Prompt); p != "" {
		return p
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if strings.EqualFold(req.Messages[i].Role, "user") && strings.TrimSpace(req.Messages[i].Content) != "" {
			return strings.TrimSpace(req.Messages[i].Content)
		}
	}
	return ""
}

// classifyUserIntent maps a natural-language user prompt to the right Romy
// pipeline without requiring the user to click manual mode tabs.
func classifyUserIntent(prompt string) (pipelineID string, label string) {
	low := strings.ToLower(strings.TrimSpace(prompt))
	if low == "" {
		return "chat.general", "chat"
	}

	// Avoid false-positive image routing on code/explanation questions.
	isCodeQuestion := strings.Contains(low, "```") ||
		containsAnyWord(low, "python", "golang", "javascript", "typescript", "c++", "rust", "bash", "sql", "html", "css", "regex", "refactor", "debug", "compile", "traceback", "stack trace", "function", "script")

	if !isCodeQuestion && looksLikeImageRequest(low) {
		return "media.image.generate", "image request"
	}

	if containsAnyWord(low, "proofread", "grammar", "spell check", "spellcheck", "copy edit", "fix typos", "polish this text") {
		return "text.proofread", "proofreading"
	}

	if isCodeQuestion || containsAnyWord(low, "code", "coding", "program", "algorithm", "dockerfile", "ebuild", "cmake", "json", "yaml", "api endpoint", "unit test") {
		return "code.assist", "coding"
	}

	return "chat.general", "conversation"
}

func looksLikeImageRequest(low string) bool {
	// Skip questions asking *about* image generation rather than requesting an image.
	if strings.HasPrefix(low, "how does ") || strings.HasPrefix(low, "what is ") || strings.HasPrefix(low, "explain ") {
		return false
	}
	imageVerbs := []string{
		"generate ", "create ", "draw ", "paint ", "render ", "make ", "illustrate ", "sketch ", "design ", "produce ",
	}
	imageNouns := []string{
		"image", "picture", "photo", "photograph", "illustration", "artwork", "painting", "portrait", "wallpaper", "drawing", "sketch", "logo", "poster", "scene of", "art of",
	}
	hasVerb := false
	for _, v := range imageVerbs {
		if strings.Contains(low, v) {
			hasVerb = true
			break
		}
	}
	if !hasVerb {
		return false
	}
	for _, n := range imageNouns {
		if strings.Contains(low, n) {
			return true
		}
	}
	// Direct "draw me a ..." / "paint me a ..." requests.
	if strings.HasPrefix(low, "draw ") || strings.HasPrefix(low, "paint ") || strings.HasPrefix(low, "sketch ") || strings.HasPrefix(low, "illustrate ") {
		return true
	}
	return false
}

func containsAnyWord(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
