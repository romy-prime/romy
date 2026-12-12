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

	// 1. Apply deterministic tech/typo pre-cleaning so obvious slips like
	// "opinout" -> "pinout" or "getnoo-kernel" -> "gentoo-kernel" can never be
	// misread by grammar models, Coach, or the answering LLM.
	preCleaned := prompt
	cleanedApplied := false
	grammarCleaned := false
	if prompt != "" && !strings.Contains(prompt, "```") && !looksLikeExplicitProofreadRequest(prompt) {
		if fixed := repairKnownTechTypos(prompt); fixed != "" && fixed != prompt {
			preCleaned = fixed
			effectivePrompt = fixed
			cleanedApplied = true
		}
		// 1b. If a dedicated Grammar/Typo/Punctuation specialist (e.g. GRMR-V3 or an
		// explicit text.proofread assignment) is installed, run a fast single-turn
		// grammar & punctuation cleanup pass (~130ms on CUDA) before Coach routing.
		if gecText, ok := s.cleanInputWithGrammarModel(ctx, preCleaned, refreshedEvals); ok && gecText != "" {
			if gecText != preCleaned {
				preCleaned = gecText
				effectivePrompt = gecText
				cleanedApplied = true
			}
			grammarCleaned = true
		}
	}

	// 2. Run Coach's fast single-pass input cleaner & intent router whenever a
	// managed Coach model is available (preserves original verbatim on code
	// blocks and explicit proofreading requests).
	intentPipeline, intentLabel := classifyUserIntent(preCleaned)

	if preCleaned != "" && !strings.Contains(preCleaned, "```") {
		if llmIntent, llmLabel, cleanedText, cleanedImgPrompt, ok := s.coachNormalizeAndRoute(ctx, preCleaned, refreshedEvals); ok {
			intentPipeline = llmIntent
			intentLabel = llmLabel
			if intentPipeline == "media.image.generate" && cleanedImgPrompt != "" {
				effectivePrompt = cleanedImgPrompt
				cleanedApplied = true
			} else if intentPipeline != "text.proofread" && !grammarCleaned && cleanedText != "" && !strings.EqualFold(cleanedText, preCleaned) {
				effectivePrompt = cleanedText
				cleanedApplied = true
			}
		}
	}

	cleanedNote := ""
	if grammarCleaned && cleanedApplied {
		cleanedNote = " · grammar cleaned"
	} else if cleanedApplied {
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

	// If the user explicitly asked for proofreading and has a managed
	// text.proofread assignment configured, route directly to it.
	if chosenEval.Pipeline.ID == "text.proofread" && strings.TrimSpace(req.BackendID) == "" && strings.TrimSpace(req.Model) == "" {
		cfg := s.Config.Snapshot()
		if assign, ok := cfg.Assignments["text.proofread"]; ok && assign.BackendID != "" && assign.Model != "" {
			if hasManagedRuntime(cfg, assign.BackendID) && !s.IsManagedRuntimeStopped(assign.BackendID) {
				label := assign.BackendID
				if b, found := s.GetBackend(assign.BackendID); found {
					label = s.ComputeBackendDisplayTags(b).DisplayLabel
				}
				return chosenEval.Pipeline.ID, assign.BackendID, assign.Model,
					"coach-auto",
					fmt.Sprintf("Coach routed %s → %s (%s)", intentLabel, label, assign.Model),
					effectivePrompt, refreshedEvals, nil
			}
		}
	}

	// Consult Coach live workload advisor so busy pipes are avoided automatically.
	// Pass the resolved pipeline ID directly so AdvisorRecommend scores models for
	// the exact pipeline Coach chose rather than re-inferring from raw text.
	if strings.TrimSpace(req.BackendID) == "" && strings.TrimSpace(req.Model) == "" {
		advice := s.AdvisorRecommend(ctx, chosenEval.Pipeline.ID)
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
1. "cleaned_prompt": fix obvious typos and spelling mistakes in the user's message (e.g. "inmage"->"image", "teh"->"the", "opinout"->"pinout", "getnoo-kernel"->"gentoo-kernel") while strictly preserving exact meaning, tone, file paths, package names, part numbers, commands, URLs, and technical terms. Never replace a technical term with an unrelated word (e.g. do NOT turn "opinout" into "opinion"). Do not answer the question.
2. "intent":
   - "image": whenever the user asks to generate, draw, paint, render, create, make, or visualize a picture/image/photo/scene/artwork (even with typos). Put a clean, vivid visual prompt in "image_prompt".
   - "code": asking to write, fix, debug, explain, or refactor code or scripts.
   - "proofread": ONLY when the user EXPLICITLY asks to proofread, spell-check, grammar-check, or copy-edit supplied text. NEVER choose "proofread" just because the user's question contains typos!
   - "chat": everything else (including questions with typos).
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
		// Guard against small Coach models mistaking a typo-filled question for a
		// proofreading request (which would suppress memory/KB recall!).
		if !looksLikeExplicitProofreadRequest(prompt) {
			return "chat.general", "conversation" + overflowSuffix, cleaned, "", true
		}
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

// cleanInputWithGrammarModel runs a fast single-turn grammar, typo, and
// punctuation pass through an assigned text.proofread model or auto-detected
// GEC specialist (e.g. GRMR-V3-Q1.7B). Returns (cleaned, true) on success.
func (s *Service) cleanInputWithGrammarModel(ctx context.Context, text string, evals []PipelineEvaluation) (string, bool) {
	backendID, model := s.pickGrammarCleanerTarget(ctx, evals)
	if backendID == "" || model == "" {
		return "", false
	}

	gCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	temp := 0.0
	maxTok := len(text)/2 + 64
	if maxTok < 160 {
		maxTok = 160
	}
	if maxTok > 420 {
		maxTok = 420
	}

	var msgs []connectors.ChatMessage
	if looksLikeGrammarOnlyModel(model) {
		// GRMR-V3 and CoEdit GEC fine-tunes are trained for single-turn direct
		// input -> corrected output with no system prompt and zero AI chatter.
		msgs = []connectors.ChatMessage{
			{Role: "user", Content: text},
		}
	} else {
		msgs = []connectors.ChatMessage{
			{
				Role:    "system",
				Content: "Fix only spelling, typos, grammar, and punctuation in the user's text while strictly preserving exact meaning, tone, file paths, commands, URLs, and technical terms. Do NOT answer the prompt or add commentary. Output ONLY the corrected text.",
			},
			{Role: "user", Content: text},
		}
	}

	res, err := s.GenerateChat(gCtx, backendID, connectors.ChatRequest{
		Model:       model,
		Temperature: &temp,
		MaxTokens:   &maxTok,
		KeepAlive:   "60s",
		Messages:    msgs,
	})
	if err != nil {
		return "", false
	}
	cleaned := sanitizeGrammarOutput(text, res.Message.Content)
	if cleaned == "" {
		return "", false
	}
	return cleaned, true
}

// sanitizeGrammarOutput guards against empty, chattier, or runaway rewrites so
// a grammar pass can never replace a user's question with an answer.
func sanitizeGrammarOutput(original, cleaned string) string {
	cleaned = strings.TrimSpace(cleaned)
	cleaned = strings.Trim(cleaned, "\"`")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return ""
	}
	if strings.Contains(cleaned, "\n\n") && !strings.Contains(original, "\n") {
		return original
	}
	if len(cleaned) > len(original)+len(original)/2+60 {
		return original
	}
	return cleaned
}

func (s *Service) pickGrammarCleanerTarget(ctx context.Context, evals []PipelineEvaluation) (string, string) {
	cfg := s.Config.Snapshot()
	// 1. Honor explicit user assignment for text.proofread when managed & running.
	if assign, ok := cfg.Assignments["text.proofread"]; ok && assign.BackendID != "" && assign.Model != "" {
		if hasManagedRuntime(cfg, assign.BackendID) && !s.IsManagedRuntimeStopped(assign.BackendID) {
			return assign.BackendID, assign.Model
		}
	}
	// 2. Otherwise auto-detect an installed dedicated grammar specialist (e.g. GRMR-V3)
	// on a running managed pipe, preferring CUDA when idle or Coach-only, or Vulkan
	// when CUDA is busy with a larger chat model.
	coachAssign := cfg.Assignments["coach.advise"]
	var bestID, bestModel string
	bestScore := -1
	for _, ev := range evals {
		if ev.Pipeline.ID != "text.proofread" {
			continue
		}
		for _, cand := range ev.Candidates {
			if !cand.Suitable || !looksLikeGrammarOnlyModel(cand.Model) {
				continue
			}
			if s.IsManagedRuntimeStopped(cand.BackendID) {
				continue
			}
			score := 20
			switch strings.ToUpper(cand.ComputeTag) {
			case "CUDA":
				score += 30
				if s.isPipeBusyWithOtherModel(ctx, cand.BackendID, coachAssign.Model) && !s.isPipeRunningModel(ctx, cand.BackendID, cand.Model) {
					score -= 18 // avoid evicting an active chat LLM from 8 GiB VRAM when Vulkan is idle
				}
			case "ROCM", "VULKAN":
				score += 22
			case "CPU":
				score += 8
			}
			if s.isPipeRunningModel(ctx, cand.BackendID, cand.Model) {
				score += 18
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

func (s *Service) isPipeRunningModel(ctx context.Context, backendID, model string) bool {
	if s.Providers == nil || strings.TrimSpace(model) == "" {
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
	if err != nil {
		return false
	}
	for _, m := range running {
		name := strings.TrimSpace(m.Model)
		if name == "" {
			name = strings.TrimSpace(m.Name)
		}
		if strings.EqualFold(name, strings.TrimSpace(model)) {
			return true
		}
	}
	return false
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

	if looksLikeExplicitProofreadRequest(low) {
		return "text.proofread", "proofreading"
	}

	if isCodeQuestion || containsAnyWord(low, "code", "coding", "program", "algorithm", "dockerfile", "ebuild", "cmake", "json", "yaml", "api endpoint", "unit test") {
		return "code.assist", "coding"
	}

	return "chat.general", "conversation"
}

func looksLikeExplicitProofreadRequest(prompt string) bool {
	low := strings.ToLower(strings.TrimSpace(prompt))
	return containsAnyWord(
		low,
		"proofread", "proof read", "grammar", "spell check", "spellcheck",
		"copy edit", "copy-edit", "fix typos", "fix my typos", "polish this text",
		"edit this text", "check my grammar",
	)
}

var exactCommonTypos = map[string]string{
	"teh":      "the",
	"taht":     "that",
	"jsut":     "just",
	"cahnge":   "change",
	"chagne":   "change",
	"witht":    "with",
	"dadapter": "adapter",
	"opinout":  "pinout",
	"getnoo":   "gentoo",
}

var fuzzyTechTerms = []string{
	"pinout", "gentoo", "portage", "schematic", "datasheet",
	"wireguard", "wireless", "bluetooth", "firmware", "ethernet",
}

var neverRewriteWords = map[string]bool{
	"pinot": true, "postage": true, "opinion": true, "opinions": true,
	"merge": true, "merged": true, "point": true, "points": true,
}

// repairKnownTechTypos fixes unambiguous technical/typing slips (including
// single adjacent transpositions like "getnoo" -> "gentoo" and 1-char inserts
// like "opinout" -> "pinout") inside hyphenated or standalone words without
// altering valid English words or code identifiers.
func repairKnownTechTypos(prompt string) string {
	var out strings.Builder
	out.Grow(len(prompt))
	i := 0
	for i < len(prompt) {
		if !isASCIIWordByte(prompt[i]) {
			out.WriteByte(prompt[i])
			i++
			continue
		}
		start := i
		for i < len(prompt) && isASCIIWordByte(prompt[i]) {
			i++
		}
		word := prompt[start:i]
		out.WriteString(repairSingleWord(word))
	}
	return out.String()
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func repairSingleWord(word string) string {
	low := strings.ToLower(word)
	if len(low) < 3 || neverRewriteWords[low] {
		return word
	}
	if fixed, ok := exactCommonTypos[low]; ok {
		return matchLeadCase(word, fixed)
	}
	if len(low) >= 5 {
		for _, term := range fuzzyTechTerms {
			if low == term {
				return word
			}
			if damerauDistAtMostOne(low, term) {
				return matchLeadCase(word, term)
			}
		}
	}
	return word
}

func matchLeadCase(orig, replacement string) string {
	if orig == "" || replacement == "" {
		return replacement
	}
	if orig[0] >= 'A' && orig[0] <= 'Z' {
		if strings.ToUpper(orig) == orig && len(orig) > 1 {
			return strings.ToUpper(replacement)
		}
		return strings.ToUpper(replacement[:1]) + replacement[1:]
	}
	return replacement
}

// damerauDistAtMostOne returns true when ASCII strings a and b differ by at
// most 1 insertion, deletion, substitution, or adjacent-character swap.
func damerauDistAtMostOne(a, b string) bool {
	la, lb := len(a), len(b)
	diff := la - lb
	if diff < -1 || diff > 1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < la && j < lb {
		if a[i] == b[j] {
			i++
			j++
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		// Adjacent transposition (e.g. "getnoo" <-> "gentoo", "pniout" <-> "pinout")
		if la == lb && i+1 < la && a[i] == b[j+1] && a[i+1] == b[j] {
			i += 2
			j += 2
			continue
		}
		if la > lb {
			i++
		} else if lb > la {
			j++
		} else {
			i++
			j++
		}
	}
	if i < la || j < lb {
		edits++
	}
	return edits <= 1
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
