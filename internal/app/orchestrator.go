package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"romy/internal/connectors"
)

const overflowCoachIdleTTL = 30 * time.Second

type coachIntentResult struct {
	Intent        string `json:"intent"`
	CleanedPrompt string `json:"cleaned_prompt"`
	ImagePrompt   string `json:"image_prompt"`
}

// resolveOrchestratedPipeline runs Romy's Coach input pass on natural-language
// requests: light AI typo/autocorrection + intent classification (chat, code,
// proofread, or ComfyUI image generation) + idle compute pipe selection.
func (s *Service) resolveOrchestratedPipeline(
	ctx context.Context,
	req PipelineExecuteRequest,
	evals []PipelineEvaluation,
) (pipelineID string, backendID string, model string, selectionMode string, selectionReason string, effectivePrompt string, refreshedEvals []PipelineEvaluation, err error) {
	refreshedEvals = evals
	prompt := extractLatestUserText(req)
	effectivePrompt = prompt

	// 1. Run Coach's fast single-pass input cleaner & intent router whenever a
	// managed Coach model is available (preserves original verbatim on code
	// blocks and explicit proofreading requests).
	intentPipeline, intentLabel := classifyUserIntent(prompt)
	cleanedApplied := false

	if prompt != "" && !strings.Contains(prompt, "```") {
		if llmIntent, llmLabel, cleanedText, cleanedImgPrompt, ok := s.coachNormalizeAndRoute(ctx, prompt, refreshedEvals); ok {
			intentPipeline = llmIntent
			intentLabel = llmLabel
			if intentPipeline == "media.image.generate" && cleanedImgPrompt != "" {
				effectivePrompt = cleanedImgPrompt
				cleanedApplied = true
			} else if intentPipeline != "text.proofread" && cleanedText != "" && !strings.EqualFold(cleanedText, prompt) {
				effectivePrompt = cleanedText
				cleanedApplied = true
			}
		}
	}

	cleanedNote := ""
	if cleanedApplied {
		cleanedNote = " · input normalized"
	}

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
		var comfyStartErr error
		if ev == nil || !ev.Available {
			var started bool
			started, comfyStartErr = s.tryStartStoppedComfyUI(ctx)
			if started {
				refreshedEvals = s.EvaluatePipelines(ctx)
				ev = findEval(refreshedEvals, "media.image.generate")
			}
		}
		if ev == nil || !ev.Available || ev.Recommended == nil {
			if activeMsg, isFailed := s.activeComfyInstallStatus(); activeMsg != "" {
				if isFailed {
					return "", "", "", "", "", effectivePrompt, refreshedEvals, fmt.Errorf(
						"ComfyUI setup did not finish (%s). Open Romy Manager → Models & Tools and click Install ComfyUI to resume and complete setup",
						activeMsg,
					)
				}
				return "", "", "", "", "", effectivePrompt, refreshedEvals, fmt.Errorf(
					"ComfyUI image engine is currently installing (%s). Try your image request again once installation finishes",
					activeMsg,
				)
			}
			if comfyStartErr != nil {
				return "", "", "", "", "", effectivePrompt, refreshedEvals, fmt.Errorf(
					"ComfyUI image engine could not start automatically (%v)",
					comfyStartErr,
				)
			}
			reason := "ComfyUI image engine or an image checkpoint is not ready yet"
			if ev != nil && strings.TrimSpace(ev.UnavailableReason) != "" {
				reason = ev.UnavailableReason
			}
			return "", "", "", "", "", effectivePrompt, refreshedEvals, fmt.Errorf(
				"image generation is not ready yet (%s). Open Romy Manager → Models & Tools to install ComfyUI and a checkpoint such as Stable Diffusion 1.5",
				reason,
			)
		}
		return "media.image.generate", ev.Recommended.BackendID, ev.Recommended.Model,
			"coach-auto",
			fmt.Sprintf("Coach detected %s%s → %s (%s)", intentLabel, cleanedNote, ev.Recommended.DisplayLabel, ev.Recommended.Model),
			effectivePrompt, refreshedEvals, nil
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
		return "", "", "", "", "", effectivePrompt, refreshedEvals, fmt.Errorf(
			"no Romy-managed pipeline is currently ready; start a compute pipe or install a model in Romy Manager",
		)
	}

	// Consult Coach live workload advisor so busy pipes are avoided automatically.
	if strings.TrimSpace(req.BackendID) == "" && strings.TrimSpace(req.Model) == "" && effectivePrompt != "" {
		advice := s.AdvisorRecommend(ctx, effectivePrompt)
		if advice.HasRecommendation && advice.RecommendedBackendID != "" {
			for _, cand := range chosenEval.Candidates {
				if !cand.Suitable {
					continue
				}
				if cand.BackendID == advice.RecommendedBackendID &&
					(advice.RecommendedModel == "" || strings.EqualFold(cand.Model, advice.RecommendedModel)) {
					return chosenEval.Pipeline.ID, cand.BackendID, cand.Model,
						"coach-auto",
						fmt.Sprintf("Coach routed %s%s → %s (%s)", intentLabel, cleanedNote, cand.DisplayLabel, cand.Model),
						effectivePrompt, refreshedEvals, nil
				}
			}
		}
	}

	return chosenEval.Pipeline.ID, chosenEval.Recommended.BackendID, chosenEval.Recommended.Model,
		"coach-auto",
		fmt.Sprintf("Coach routed %s%s → %s (%s)", intentLabel, cleanedNote, chosenEval.Recommended.DisplayLabel, chosenEval.Recommended.Model),
		effectivePrompt, refreshedEvals, nil
}

// coachNormalizeAndRoute asks the assigned Coach model in one fast zero-temp
// pass to: (1) gently fix spelling/typing errors while preserving exact intent,
// technical names, and paths, and (2) classify which Romy pipeline should handle
// the request (chat, code, proofread, or image generation).
//
// Elastic overflow: if the primary Coach pipe is currently busy, Core spills
// the Coach pass onto an idle secondary managed pipe (using the shared model
// store) with a short idle TTL and automatically drops/unloads the extra Coach
// once the burst ends so VRAM/RAM is reclaimed.
func (s *Service) coachNormalizeAndRoute(
	ctx context.Context,
	prompt string,
	evals []PipelineEvaluation,
) (pipelineID string, label string, cleanedPrompt string, imagePrompt string, ok bool) {
	coachBackendID, coachModel, isOverflow, release := s.acquireCoachSlot(ctx, evals)
	if coachBackendID == "" || coachModel == "" {
		return "", "", "", "", false
	}
	defer release()

	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	temp := 0.0
	maxTok := 220
	chatReq := connectors.ChatRequest{
		Model:       coachModel,
		Temperature: &temp,
		MaxTokens:   &maxTok,
		Messages: []connectors.ChatMessage{
			{
				Role: "system",
				Content: `You are Romy's input cleaner and intent router. Return ONE valid JSON object only, with no markdown or commentary:
{"intent":"chat"|"code"|"proofread"|"image","cleaned_prompt":"","image_prompt":""}
Rules:
1. "cleaned_prompt": fix obvious typos and spelling mistakes in the user's message (e.g. "inmage"->"image", "teh"->"the") while strictly preserving exact meaning, tone, file paths, commands, URLs, and technical terms. Do not answer the question.
2. "intent":
   - "image": whenever the user asks to generate, draw, paint, render, create, make, or visualize a picture/image/photo/scene/artwork (even with typos). Put a clean, vivid visual prompt in "image_prompt".
   - "code": asking to write, fix, debug, explain, or refactor code or scripts.
   - "proofread": explicitly asking to proofread, spell-check, or copy-edit supplied text.
   - "chat": everything else.
Output valid JSON only.`,
			},
			{
				Role:    "user",
				Content: prompt,
			},
		},
	}
	if isOverflow {
		// Keep overflow Coach warm only briefly during a burst, then unload automatically.
		chatReq.KeepAlive = "30s"
	}

	res, err := s.GenerateChat(cctx, coachBackendID, chatReq)
	if err != nil {
		return "", "", "", "", false
	}

	parsed, parseOK := parseCoachIntentJSON(res.Message.Content)
	if !parseOK {
		return "", "", "", "", false
	}

	cleaned := sanitizeCleanedPrompt(prompt, parsed.CleanedPrompt)
	imgPrompt := strings.TrimSpace(parsed.ImagePrompt)
	if imgPrompt == "" {
		imgPrompt = cleaned
	}

	overflowSuffix := ""
	if isOverflow {
		overflowSuffix = " via overflow Coach"
	}

	switch strings.ToLower(strings.TrimSpace(parsed.Intent)) {
	case "image":
		return "media.image.generate", "image request" + overflowSuffix, cleaned, imgPrompt, true
	case "code":
		return "code.assist", "coding" + overflowSuffix, cleaned, "", true
	case "proofread":
		return "text.proofread", "proofreading" + overflowSuffix, prompt, "", true
	case "chat":
		return "chat.general", "conversation" + overflowSuffix, cleaned, "", true
	default:
		return "", "", "", "", false
	}
}

// acquireCoachSlot selects the primary Coach pipe when idle, or elastically
// spills over to an idle secondary managed pipe when the primary Coach is busy.
// When an overflow slot finishes and stays idle for overflowCoachIdleTTL, Core
// automatically unloads the extra Coach model to reclaim VRAM/RAM.
func (s *Service) acquireCoachSlot(ctx context.Context, evals []PipelineEvaluation) (backendID string, model string, isOverflow bool, release func()) {
	primaryID, primaryModel := s.pickCoachClassifierTarget(evals)
	if primaryID == "" || primaryModel == "" {
		return "", "", false, func() {}
	}

	s.coachMu.Lock()
	if s.coachInFlight == nil {
		s.coachInFlight = map[string]int{}
	}
	if s.coachOverflowTimers == nil {
		s.coachOverflowTimers = map[string]*time.Timer{}
	}
	primaryInFlight := s.coachInFlight[primaryID]
	s.coachMu.Unlock()

	primaryBusy := primaryInFlight > 0 || s.isPipeBusyWithOtherModel(ctx, primaryID, primaryModel)
	chosenID := primaryID
	chosenModel := primaryModel

	if primaryBusy {
		if secID, secModel := s.pickOverflowCoachTarget(evals, primaryID, primaryModel); secID != "" && secModel != "" {
			chosenID = secID
			chosenModel = secModel
			isOverflow = true
		}
	}

	s.coachMu.Lock()
	s.coachInFlight[chosenID]++
	if isOverflow {
		if t, ok := s.coachOverflowTimers[chosenID]; ok && t != nil {
			t.Stop()
			delete(s.coachOverflowTimers, chosenID)
		}
	}
	s.coachMu.Unlock()

	release = func() {
		s.coachMu.Lock()
		if s.coachInFlight[chosenID] > 0 {
			s.coachInFlight[chosenID]--
		}
		remaining := s.coachInFlight[chosenID]
		if isOverflow && remaining == 0 {
			if prev, ok := s.coachOverflowTimers[chosenID]; ok && prev != nil {
				prev.Stop()
			}
			dropBackend := chosenID
			dropModel := chosenModel
			s.coachOverflowTimers[dropBackend] = time.AfterFunc(overflowCoachIdleTTL, func() {
				s.dropIdleOverflowCoach(dropBackend, dropModel)
			})
		}
		s.coachMu.Unlock()
	}
	return chosenID, chosenModel, isOverflow, release
}

func (s *Service) isPipeBusyWithOtherModel(ctx context.Context, backendID, coachModel string) bool {
	if s.Providers == nil {
		return false
	}
	b, ok := s.GetBackend(backendID)
	if !ok {
		return false
	}
	adapter, ok := s.Providers.Get(b.Provider)
	if !ok {
		return false
	}
	psCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	running, err := adapter.RunningModels(psCtx, b)
	if err != nil || len(running) == 0 {
		return false
	}
	for _, m := range running {
		name := strings.TrimSpace(m.Model)
		if name == "" {
			name = strings.TrimSpace(m.Name)
		}
		if name != "" && !strings.EqualFold(name, strings.TrimSpace(coachModel)) {
			return true
		}
	}
	return false
}

func (s *Service) pickOverflowCoachTarget(evals []PipelineEvaluation, primaryID, primaryModel string) (string, string) {
	s.coachMu.Lock()
	inFlightSnapshot := make(map[string]int, len(s.coachInFlight))
	for k, v := range s.coachInFlight {
		inFlightSnapshot[k] = v
	}
	s.coachMu.Unlock()

	var bestID, bestModel string
	bestScore := -1
	for _, ev := range evals {
		if ev.Pipeline.ID != "chat.general" {
			continue
		}
		for _, cand := range ev.Candidates {
			if !cand.Suitable || cand.BackendID == primaryID {
				continue
			}
			if s.IsManagedRuntimeStopped(cand.BackendID) {
				continue
			}
			score := 10
			if inFlightSnapshot[cand.BackendID] == 0 {
				score += 100
			}
			// Prefer the exact same Coach model on a secondary pipe (already in shared store).
			if strings.EqualFold(cand.Model, primaryModel) {
				score += 50
			}
			// Prefer GPU/iGPU over CPU when available.
			switch strings.ToUpper(cand.ComputeTag) {
			case "CUDA":
				score += 30
			case "ROCM", "VULKAN":
				score += 20
			case "CPU":
				score += 10
			}
			if score > bestScore {
				bestScore = score
				bestID = cand.BackendID
				bestModel = cand.Model
			}
		}
	}
	return bestID, bestModel
}

// dropIdleOverflowCoach unloads the temporary overflow Coach model from the
// secondary pipe once no overflow traffic has arrived during the idle TTL.
func (s *Service) dropIdleOverflowCoach(backendID, model string) {
	s.coachMu.Lock()
	if s.coachInFlight[backendID] > 0 {
		s.coachMu.Unlock()
		return
	}
	delete(s.coachOverflowTimers, backendID)
	s.coachMu.Unlock()

	b, ok := s.GetBackend(backendID)
	if !ok || !strings.EqualFold(b.Provider, "ollama") {
		return
	}
	if s.IsManagedRuntimeStopped(backendID) {
		return
	}
	unloadCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]any{
		"model":      model,
		"prompt":     "",
		"stream":     false,
		"keep_alive": 0,
	})
	req, err := http.NewRequestWithContext(unloadCtx, http.MethodPost, strings.TrimRight(b.BaseURL, "/")+"/api/generate", bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

// sanitizeCleanedPrompt guards against runaway LLM rewrites (if the cleaned text
// is empty or vastly longer than the user's input, keep the original safely).
func sanitizeCleanedPrompt(original, cleaned string) string {
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return original
	}
	if len(cleaned) > len(original)*2+80 {
		return original
	}
	return cleaned
}

func (s *Service) pickCoachClassifierTarget(evals []PipelineEvaluation) (string, string) {
	cfg := s.Config.Snapshot()
	if assign, ok := cfg.Assignments["coach.advise"]; ok && assign.BackendID != "" && assign.Model != "" {
		if hasManagedRuntime(cfg, assign.BackendID) && !s.IsManagedRuntimeStopped(assign.BackendID) {
			return assign.BackendID, assign.Model
		}
	}
	for _, ev := range evals {
		if ev.Pipeline.ID == "chat.general" && ev.Available && ev.Recommended != nil {
			return ev.Recommended.BackendID, ev.Recommended.Model
		}
	}
	return "", ""
}

func parseCoachIntentJSON(raw string) (coachIntentResult, bool) {
	clean := strings.TrimSpace(raw)
	if start := strings.IndexByte(clean, '{'); start >= 0 {
		if end := strings.LastIndexByte(clean, '}'); end > start {
			clean = clean[start : end+1]
		}
	}
	var out coachIntentResult
	if err := json.Unmarshal([]byte(clean), &out); err != nil {
		return coachIntentResult{}, false
	}
	if strings.TrimSpace(out.Intent) == "" {
		return coachIntentResult{}, false
	}
	return out, true
}

func (s *Service) activeComfyInstallStatus() (string, bool) {
	if s.Jobs == nil {
		return "", false
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "catalog.install" && strings.Contains(strings.ToLower(j.Name), "comfyui") {
			if j.Status == "queued" || j.Status == "running" {
				return fmt.Sprintf("%.0f%% — %s", j.Progress, j.Message), false
			}
			if j.Status == "succeeded" {
				return "", false
			}
			if j.Status == "failed" && j.Error != "" {
				return j.Error, true
			}
		}
	}
	return "", false
}

func (s *Service) tryStartStoppedComfyUI(ctx context.Context) (bool, error) {
	cfg := s.Config.Snapshot()
	var lastErr error
	for _, b := range cfg.Backends {
		if !b.Enabled || !strings.EqualFold(b.Provider, "comfyui") {
			continue
		}
		if !hasManagedRuntime(cfg, b.ID) {
			continue
		}
		if !s.IsManagedRuntimeStopped(b.ID) {
			// Already running — refresh health observation in case it was previously marked unreachable.
			_, _ = s.CheckConnectorHealth(ctx, b.ID)
			return true, nil
		}
		if _, err := s.StartRuntime(ctx, b.ID); err != nil {
			errLow := strings.ToLower(err.Error())
			if strings.Contains(errLow, "already occupied") || strings.Contains(errLow, "address already in use") {
				// Respect Romy's boundary: never touch the external listener; move
				// Romy's managed ComfyUI onto a free local port and start cleanly.
				freePort := pickFreeLocalPort(8188, 8199)
				if updErr := s.reassignManagedComfyPort(b.ID, freePort); updErr == nil {
					if _, retryErr := s.StartRuntime(ctx, b.ID); retryErr == nil {
						_, _ = s.CheckConnectorHealth(ctx, b.ID)
						return true, nil
					} else {
						lastErr = retryErr
						continue
					}
				}
			}
			lastErr = err
			continue
		}
		_, _ = s.CheckConnectorHealth(ctx, b.ID)
		return true, nil
	}
	return false, lastErr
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
	if strings.HasPrefix(low, "how does ") || strings.HasPrefix(low, "what is ") || strings.HasPrefix(low, "explain ") {
		return false
	}
	imageVerbs := []string{
		"generate ", "create ", "draw ", "paint ", "render ", "make ", "illustrate ", "sketch ", "design ", "produce ", "visualize ",
	}
	imageNouns := []string{
		"image", "inmage", "imge", "imagne", "picture", "picutre", "pic ", "photo", "photograph",
		"illustration", "artwork", "painting", "paitning", "portrait", "wallpaper", "drawing", "sketch", "logo", "poster", "scene of", "art of",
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
