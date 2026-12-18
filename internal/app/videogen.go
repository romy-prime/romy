package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/intake"
	"romy/internal/jobs"
	"romy/internal/memory"
	"romy/internal/videogen"
)

func (s *Service) videogenManager() *videogen.Manager {
	if s == nil {
		return nil
	}
	s.videogenMu.Lock()
	defer s.videogenMu.Unlock()
	if s.videogenMgr != nil {
		return s.videogenMgr
	}
	baseDir := ""
	if strings.TrimSpace(s.stateDir) != "" {
		baseDir = filepath.Join(s.stateDir, "videogen")
	}
	s.videogenMgr = videogen.NewManager(baseDir, s.resolveComfyUIURL)
	return s.videogenMgr
}

func (s *Service) resolveComfyUIURL() string {
	if s == nil {
		return "http://127.0.0.1:8188"
	}
	for _, b := range s.Backends() {
		if b.Provider == "comfyui" && b.Enabled && strings.TrimSpace(b.BaseURL) != "" {
			return strings.TrimRight(strings.TrimSpace(b.BaseURL), "/")
		}
	}
	for _, b := range s.Backends() {
		if b.Provider == "comfyui" && strings.TrimSpace(b.BaseURL) != "" {
			return strings.TrimRight(strings.TrimSpace(b.BaseURL), "/")
		}
	}
	return "http://127.0.0.1:8188"
}

// VideoGenStatus probes ComfyUI and reports installed video & character consistency capabilities.
func (s *Service) VideoGenStatus(ctx context.Context) videogen.Status {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Status{Note: "Romy Core service is not initialized"}
	}
	return mgr.ProbeStatus(ctx)
}

// EnsureVideoGenRuntime makes the local renderer available when a user invokes
// a video capability. It starts only the first configured, enabled ComfyUI
// backend when Romy explicitly owns that runtime. External services are probed
// but never started, stopped, or adopted by Romy.
func (s *Service) EnsureVideoGenRuntime(ctx context.Context) (videogen.Status, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Status{}, errors.New("Romy Core service is not initialized")
	}
	if ctx == nil {
		return videogen.Status{}, errors.New("video runtime startup requires a context")
	}

	status := mgr.ProbeStatus(ctx)
	if !status.ComfyReachable {
		// A cached negative result can outlive an externally started service.
		// Re-probe once before deciding that Romy needs to launch its own child.
		mgr.InvalidateStatus()
		status = mgr.ProbeStatus(ctx)
	}
	if status.ComfyReachable {
		return status, nil
	}

	backendID := ""
	for _, backend := range s.Backends() {
		if !strings.EqualFold(strings.TrimSpace(backend.Provider), "comfyui") || !backend.Enabled {
			continue
		}
		backendID = backend.ID
		if !s.IsManagedBackend(backend.ID) {
			return status, fmt.Errorf(
				"ComfyUI at %s is configured as externally managed. Romy will not start or control an external service; register it as a Romy-managed runtime to enable on-demand startup",
				status.ComfyURL,
			)
		}
		break
	}
	if backendID == "" {
		return status, fmt.Errorf(
			"ComfyUI is not reachable at %s and no enabled ComfyUI backend is configured. Register the renderer once in Romy Manager; Romy will then start it automatically when video is requested",
			status.ComfyURL,
		)
	}
	if s.RuntimeManager == nil {
		return status, errors.New("Romy runtime supervisor is unavailable; cannot start the managed ComfyUI renderer")
	}

	if _, err := s.RuntimeManager.Start(ctx, backendID); err != nil {
		lower := strings.ToLower(err.Error())
		if !strings.Contains(lower, "already starting") && !strings.Contains(lower, "already running") {
			return status, fmt.Errorf("Romy could not start its managed ComfyUI runtime %q: %w", backendID, err)
		}

		// Another request may already be starting this same runtime. Wait for
		// the actual ComfyUI API to become healthy instead of asking the user
		// to press Start or launching a second process.
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			mgr.InvalidateStatus()
			status = mgr.ProbeStatus(ctx)
			if status.ComfyReachable {
				return status, nil
			}
			select {
			case <-ctx.Done():
				return status, fmt.Errorf("waiting for the managed ComfyUI runtime %q to become ready: %w", backendID, ctx.Err())
			case <-ticker.C:
			}
		}
	}

	mgr.InvalidateStatus()
	status = mgr.ProbeStatus(ctx)
	if !status.ComfyReachable {
		return status, fmt.Errorf("Romy started ComfyUI runtime %q, but its API did not become reachable at %s", backendID, status.ComfyURL)
	}
	return status, nil
}

func (s *Service) ListVideoSheets(kind string) []videogen.Sheet {
	mgr := s.videogenManager()
	if mgr == nil {
		return []videogen.Sheet{}
	}
	return mgr.ListSheets(kind)
}

func (s *Service) GetVideoSheet(id string) (videogen.Sheet, bool) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Sheet{}, false
	}
	return mgr.GetSheet(id)
}

// UpsertVideoSheet saves a canonical Character or Scene Consistency Sheet and
// automatically indexes a structured Markdown bible into romy-know!
func (s *Service) UpsertVideoSheet(ctx context.Context, req videogen.UpsertSheetRequest) (videogen.Sheet, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Sheet{}, errors.New("video generation manager unavailable")
	}
	sh, err := mgr.UpsertSheet(req)
	if err != nil {
		return videogen.Sheet{}, err
	}
	s.syncVideoSheetToKnowledge(ctx, &sh, nil)
	return sh, nil
}

func (s *Service) DeleteVideoSheet(id string) error {
	mgr := s.videogenManager()
	if mgr == nil {
		return errors.New("video generation manager unavailable")
	}
	return mgr.DeleteSheet(id)
}

// GenerateVideoSheetImage renders a canonical Flux.1 Schnell reference portrait/environment
// sheet via ComfyUI, attaches it to the sheet, and preserves it as a vivid asset in romy-know!
func (s *Service) GenerateVideoSheetImage(ctx context.Context, id string) (videogen.Sheet, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Sheet{}, errors.New("video generation manager unavailable")
	}
	if _, err := s.EnsureVideoGenRuntime(ctx); err != nil {
		return videogen.Sheet{}, fmt.Errorf("start the video renderer: %w", err)
	}
	sh, imgBytes, err := mgr.GenerateSheetImage(ctx, id)
	if err != nil {
		return videogen.Sheet{}, err
	}
	s.syncVideoSheetToKnowledge(ctx, &sh, imgBytes)
	return sh, nil
}

// UploadVideoSheetImage attaches a user-supplied portrait or scene plate to a Sheet
// and indexes it into romy-know + Visual Gallery.
func (s *Service) UploadVideoSheetImage(ctx context.Context, id string, imgBytes []byte) (videogen.Sheet, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Sheet{}, errors.New("video generation manager unavailable")
	}
	sh, err := mgr.SaveSheetImage(id, imgBytes)
	if err != nil {
		return videogen.Sheet{}, err
	}
	s.syncVideoSheetToKnowledge(ctx, &sh, imgBytes)
	return sh, nil
}

func (s *Service) VideoSheetImagePath(id string) (string, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return "", errors.New("video generation manager unavailable")
	}
	return mgr.SheetImagePath(id)
}

func (s *Service) syncVideoSheetToKnowledge(ctx context.Context, sh *videogen.Sheet, imgBytes []byte) {
	if s == nil || sh == nil {
		return
	}
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return
	}
	col := strings.TrimSpace(sh.Collection)
	if col == "" {
		col = "video-bibles"
	}

	sourceRef := sh.ImageURL
	assetID := sh.AssetID
	if len(imgBytes) > 0 {
		proc := intake.ProcessedFile{
			Filename:     sh.ID + ".png",
			Ext:          ".png",
			Category:     "image",
			StorageMode:  "vivid",
			KeepOriginal: true,
			Visuals: []intake.VisualFrame{{
				Label:    sh.Name + " canonical sheet",
				MIMEType: "image/png",
				Data:     imgBytes,
			}},
		}
		if meta, err := s.saveVividAsset(ctx, proc, imgBytes, sh.KnowledgeDocID, col); err == nil && meta.ID != "" {
			assetID = meta.ID
			sourceRef = "/api/v1/knowledge/assets/" + meta.ID
		}
	}

	kindLabel := "Character"
	tag := "character-sheet"
	if sh.Kind == "scene" {
		kindLabel = "Scene"
		tag = "scene-sheet"
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("# %s Consistency Sheet: %s\n\n", kindLabel, sh.Name))
	md.WriteString(fmt.Sprintf("- **Sheet ID:** `%s`\n", sh.ID))
	md.WriteString(fmt.Sprintf("- **Kind:** `%s`\n", sh.Kind))
	md.WriteString(fmt.Sprintf("- **Style Preset:** `%s`\n", sh.StylePreset))
	md.WriteString(fmt.Sprintf("- **Canonical Seed:** `%d`\n", sh.Seed))
	if sh.Description != "" {
		md.WriteString(fmt.Sprintf("\n## Notes & Bio\n\n%s\n", sh.Description))
	}
	md.WriteString(fmt.Sprintf("\n## Canonical Appearance Lock Prompt\n\n%s\n", sh.AppearancePrompt))
	if sh.NegativePrompt != "" {
		md.WriteString(fmt.Sprintf("\n## Negative Constraints\n\n%s\n", sh.NegativePrompt))
	}

	doc, _, err := eng.Know().Ingest(memory.KnowledgeIngestInput{
		Collection: col,
		Title:      fmt.Sprintf("[%s Sheet] %s", kindLabel, sh.Name),
		Content:    md.String(),
		SourceType: "media_meta",
		SourceRef:  sourceRef,
		Tags:       []string{"video-studio", tag, sh.StylePreset},
		ChangeNote: "Canonical consistency sheet synced from Video Studio",
		Provenance: "romy-video-studio",
	})
	if err == nil && doc.ID != "" {
		sh.KnowledgeDocID = doc.ID
		sh.AssetID = assetID
		if mgr := s.videogenManager(); mgr != nil {
			mgr.SetSheetKnowledgeLinks(sh.ID, doc.ID, assetID)
		}
	}
}

// StoryboardPlanRequest expands a concept + selected Character/Scene sheets into a multi-shot storyboard.
type StoryboardPlanRequest struct {
	Idea         string   `json:"idea"`
	ShotCount    int      `json:"shot_count,omitempty"`
	StylePreset  string   `json:"style_preset,omitempty"`
	CharacterIDs []string `json:"character_ids,omitempty"`
	SceneID      string   `json:"scene_id,omitempty"`
}

// PlanVideoStoryboard uses Romy's local CUDA LLM (with deterministic fallback) to expand
// a brief film idea + canonical Character/Scene sheets into a cohesive multi-shot storyboard.
func (s *Service) PlanVideoStoryboard(ctx context.Context, req StoryboardPlanRequest) (title string, shots []videogen.ShotSpec, planner string, err error) {
	idea := strings.TrimSpace(req.Idea)
	if idea == "" {
		return "", nil, "", errors.New("story idea is required")
	}
	n := req.ShotCount
	if n <= 0 {
		n = 4
	}
	if n < 2 {
		n = 2
	}
	if n > 8 {
		n = 8
	}

	mgr := s.videogenManager()
	var charDesc []string
	for _, cid := range req.CharacterIDs {
		if mgr != nil {
			if sh, ok := mgr.GetSheet(cid); ok {
				charDesc = append(charDesc, fmt.Sprintf("- %s (%s): %s", sh.Name, sh.ID, sh.AppearancePrompt))
			}
		}
	}
	sceneDesc := ""
	if req.SceneID != "" && mgr != nil {
		if sh, ok := mgr.GetSheet(req.SceneID); ok {
			sceneDesc = fmt.Sprintf("%s (%s): %s", sh.Name, sh.ID, sh.AppearancePrompt)
		}
	}

	// Attempt local Ollama structured JSON storyboard generation first
	ollamaURL, model := s.findFastStoryboardLLM(ctx)
	if ollamaURL != "" && model != "" {
		sysPrompt := `You are a cinema storyboard director. Return ONLY valid JSON with shape:
{"title":"Short film title","shots":[{"title":"Shot title","prompt":"concise vivid visual action description for this 3-second shot","camera_motion":"camera movement","continuity_mode":"kontext_lock or chain_last_frame","audio_prompt":"subtle ambient sound effects / foley cue"}]}
Rules:
- Use "kontext_lock" for establishing shots or angle changes featuring a locked character.
- Use "chain_last_frame" for seamless continuous motion extending directly from the previous shot.
- Keep each shot prompt focused on clear physical motion suitable for a 3-second Wan 2.1 video clip.`
		var userMsg strings.Builder
		userMsg.WriteString(fmt.Sprintf("Create a %d-shot storyboard for: %s\n", n, idea))
		if req.StylePreset != "" {
			userMsg.WriteString("Visual style: " + req.StylePreset + "\n")
		}
		if len(charDesc) > 0 {
			userMsg.WriteString("Locked Characters:\n" + strings.Join(charDesc, "\n") + "\n")
		}
		if sceneDesc != "" {
			userMsg.WriteString("Locked Scene:\n- " + sceneDesc + "\n")
		}

		if t, sh, ok := callOllamaStoryboardJSON(ctx, ollamaURL, model, sysPrompt, userMsg.String()); ok && len(sh) > 0 {
			for i := range sh {
				sh[i].CharacterIDs = append([]string(nil), req.CharacterIDs...)
				sh[i].SceneID = req.SceneID
				if sh[i].DurationSec <= 0 {
					sh[i].DurationSec = 3.0
				}
			}
			return t, sh, model, nil
		}
	}

	// Clean deterministic cinematic fallback (never blocks the user even if Ollama is busy)
	beats := []struct {
		title string
		act   string
		cam   string
		mode  string
		sfx   string
	}{
		{"Establishing Beat", "Establishing wide view introducing the scene and mood: " + idea, "slow sweeping dolly in", "kontext_lock", "subtle room ambience and atmospheric wind"},
		{"Character Focus", "Medium close-up revealing character expression and subtle motion as the moment unfolds: " + idea, "gentle push-in, shallow depth of field", "kontext_lock", "soft footsteps and quiet breathing"},
		{"Action Continuation", "Continuous fluid motion carrying the action forward seamlessly: " + idea, "smooth tracking shot", "chain_last_frame", "natural movement foley and ambient acoustics"},
		{"Closing Resonance", "Expressive closing beat holding on the key visual detail before fading out: " + idea, "slow pull-back crane", "chain_last_frame", "lingering cinematic ambience"},
		{"Reverse Angle", "Dramatic reverse angle highlighting environment depth and lighting: " + idea, "slow pan left", "kontext_lock", "ambient environment texture"},
		{"Final Beat", "Calm resolving frame locking character silhouette against the backdrop: " + idea, "static locked tripod", "chain_last_frame", "soft fading room tone"},
	}
	out := make([]videogen.ShotSpec, 0, n)
	for i := 0; i < n; i++ {
		b := beats[i%len(beats)]
		out = append(out, videogen.ShotSpec{
			Title:          fmt.Sprintf("Shot %d — %s", i+1, b.title),
			Prompt:         b.act,
			CameraMotion:   b.cam,
			DurationSec:    3.0,
			CharacterIDs:   append([]string(nil), req.CharacterIDs...),
			SceneID:        req.SceneID,
			ContinuityMode: b.mode,
			AudioPrompt:    b.sfx,
		})
	}
	title = idea
	if len(title) > 56 {
		title = title[:56] + "…"
	}
	return title, out, "deterministic-director", nil
}

func (s *Service) findFastStoryboardLLM(ctx context.Context) (string, string) {
	if s == nil {
		return "", ""
	}
	if ep, mdl, ok := s.findFastDialogueTranslator(ctx); ok && ep != "" && mdl != "" {
		return ep, mdl
	}
	return "", ""
}

func callOllamaStoryboardJSON(ctx context.Context, baseURL, model, sysPrompt, userPrompt string) (string, []videogen.ShotSpec, bool) {
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"model":  model,
		"stream": false,
		"format": "json",
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
		"options": map[string]any{"temperature": 0.55},
	})
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
	if err != nil {
		return "", nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", nil, false
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var chatResp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &chatResp) != nil || strings.TrimSpace(chatResp.Message.Content) == "" {
		return "", nil, false
	}
	var parsed struct {
		Title string              `json:"title"`
		Shots []videogen.ShotSpec `json:"shots"`
	}
	content := strings.TrimSpace(chatResp.Message.Content)
	if idx := strings.Index(content, "{"); idx >= 0 {
		if end := strings.LastIndex(content, "}"); end > idx {
			content = content[idx : end+1]
		}
	}
	if json.Unmarshal([]byte(content), &parsed) != nil || len(parsed.Shots) == 0 {
		return "", nil, false
	}
	return strings.TrimSpace(parsed.Title), parsed.Shots, true
}

// StartVideoGenJob launches a multi-shot consistent video render and mirrors it into Unified Jobs.
func (s *Service) StartVideoGenJob(req videogen.StartJobRequest) (videogen.Job, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Job{}, errors.New("video generation manager unavailable")
	}

	var coreJobID string
	if s.Jobs != nil {
		title := strings.TrimSpace(req.Title)
		if title == "" && len(req.Shots) > 0 {
			title = strings.TrimSpace(req.Shots[0].Title)
		}
		if title == "" {
			title = "Storyboard Film"
		}
		if cj, err := s.Jobs.Create(jobs.Job{
			Type:      "video.gen",
			Name:      "Video Studio: " + title,
			Status:    "running",
			StartedAt: time.Now().UTC(),
			Message:   fmt.Sprintf("Starting %d-shot consistent video render…", len(req.Shots)),
		}); err == nil {
			coreJobID = cj.ID
		}
	}

	vJob, err := mgr.StartJob(req, func(vj videogen.Job) {
		if s.Jobs == nil || coreJobID == "" {
			return
		}
		_ = s.Jobs.Update(coreJobID, func(j *jobs.Job) {
			j.Progress = vj.Percent
			j.Message = vj.Message
			switch vj.Status {
			case "completed":
				j.Status = "succeeded"
				j.Progress = 100
				j.FinishedAt = time.Now().UTC()
			case "failed":
				j.Status = "failed"
				j.Error = vj.Error
				j.FinishedAt = time.Now().UTC()
			case "cancelled":
				j.Status = "cancelled"
				j.Error = vj.Error
				j.FinishedAt = time.Now().UTC()
			}
		})
	})
	if err != nil && s.Jobs != nil && coreJobID != "" {
		_ = s.Jobs.Update(coreJobID, func(j *jobs.Job) {
			j.Status = "failed"
			j.Error = err.Error()
			j.FinishedAt = time.Now().UTC()
		})
	}
	return vJob, err
}

func (s *Service) ListVideoGenJobs() []videogen.Job {
	mgr := s.videogenManager()
	if mgr == nil {
		return []videogen.Job{}
	}
	return mgr.ListJobs()
}

func (s *Service) GetVideoGenJob(id string) (videogen.Job, bool) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Job{}, false
	}
	return mgr.GetJob(id)
}

func (s *Service) CancelVideoGenJob(id string) (videogen.Job, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return videogen.Job{}, errors.New("video generation manager unavailable")
	}
	return mgr.CancelJob(id)
}

func (s *Service) VideoGenShotFilePath(jobID string, shotIndex int, kind string) (string, error) {
	mgr := s.videogenManager()
	if mgr == nil {
		return "", errors.New("video generation manager unavailable")
	}
	return mgr.ShotFilePath(jobID, shotIndex, kind)
}
