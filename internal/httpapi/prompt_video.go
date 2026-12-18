package httpapi

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"romy/internal/app"
	"romy/internal/connectors"
	"romy/internal/videogen"
)

var explicitVideoRequestRE = regexp.MustCompile(`(?i)\b(?:make|create|generate|render|produce)\b.{0,80}\b(?:video|clip|film)\b|\b(?:video|clip|film)\b.{0,50}\b(?:make|create|generate|render|produce)\b`)

func conversationPrompt(request app.PipelineExecuteRequest) string {
	if prompt := strings.TrimSpace(request.Prompt); prompt != "" {
		return prompt
	}
	for i := len(request.Messages) - 1; i >= 0; i-- {
		if request.Messages[i].Role == "user" {
			if prompt := strings.TrimSpace(request.Messages[i].Content); prompt != "" {
				return prompt
			}
		}
	}
	return ""
}

func isExplicitVideoGenerationPrompt(prompt string) bool {
	return explicitVideoRequestRE.MatchString(strings.TrimSpace(prompt))
}

func isConversationalPipeline(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	return id == "auto" || strings.HasPrefix(id, "chat.")
}

// startVideoGenerationFromPrompt routes explicit natural-language video requests
// into the real ComfyUI/Wan renderer. It never asks a chat LLM to pretend it made
// an artifact: unavailable video capability is returned as a hard, visible error.
func (s *Server) startVideoGenerationFromPrompt(ctx context.Context, request app.PipelineExecuteRequest) (app.PipelineExecuteResponse, bool, error) {
	prompt := conversationPrompt(request)
	if !isConversationalPipeline(request.PipelineID) || !isExplicitVideoGenerationPrompt(prompt) {
		return app.PipelineExecuteResponse{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return app.PipelineExecuteResponse{}, true, err
	}

	// Video is an explicit user action, so let Core start its configured
	// Romy-managed ComfyUI runtime on demand before checking model availability.
	// This avoids requiring a separate trip to Manager just to press Start.
	probeCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	status, runtimeErr := s.app.EnsureVideoGenRuntime(probeCtx)
	cancel()
	if runtimeErr != nil {
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render not started: %w", runtimeErr)
	}
	if !status.ComfyReachable {
		reason := strings.TrimSpace(status.Note)
		if reason == "" {
			reason = "ComfyUI is not reachable."
		}
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render not started: %s", reason)
	}
	title := "Romy Video"
	if len([]rune(prompt)) > 56 {
		title = string([]rune(prompt)[:56]) + "…"
	} else if strings.TrimSpace(prompt) != "" {
		title = prompt
	}

	engine := "wan21_t2v_13b"
	continuity := "fresh_t2v"
	characterIDs := []string(nil)
	modelLabel := firstNonEmptyVideoValue(status.WanT2VModel, "Wan 2.1 T2V")
	if !status.HasWanT2V13B {
		// I2V needs an actual starting frame. If this request has none, let
		// Romy create and save a canonical Flux frame before queuing Wan I2V.
		if !status.HasWanI2V14B || !status.HasFluxSchnell {
			return app.PipelineExecuteResponse{}, true, fmt.Errorf(
				"video render not started: no usable text-to-video model was found, and the Flux Schnell + Wan I2V pair needed to create a starting frame is incomplete. Detected status: %s",
				strings.TrimSpace(status.Note),
			)
		}
		sheetCtx, sheetCancel := context.WithTimeout(ctx, 4*time.Minute)
		sheet, err := s.app.UpsertVideoSheet(sheetCtx, videogen.UpsertSheetRequest{
			Kind:             "character",
			Name:             title,
			Collection:       "video-bibles",
			Description:      "Automatically created as the visual starting frame for a chat-requested video.",
			AppearancePrompt: prompt,
			StylePreset:      "cinematic",
		})
		if err == nil {
			sheet, err = s.app.GenerateVideoSheetImage(sheetCtx, sheet.ID)
		}
		sheetCancel()
		if err != nil {
			return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render not started: the Flux starting frame could not be generated: %w", err)
		}
		if !sheet.HasImage {
			return app.PipelineExecuteResponse{}, true, errors.New("video render not started: Flux did not return a usable starting image")
		}
		engine = "wan21_i2v_14b"
		continuity = "kontext_lock"
		characterIDs = []string{sheet.ID}
		modelLabel = firstNonEmptyVideoValue(status.WanI2VModel, "Wan 2.1 I2V")
	}

	renderPrompt := "Photorealistic cinematic video. " + prompt +
		" Show the requested action as one continuous, physically coherent shot. " +
		"Preserve the described character, clothing, props, and environment throughout the motion; " +
		"natural human movement, believable object contact, stable anatomy, no cuts, no morphing."
	// Enable synced sound effects only when the complete MMAudio dependency set
	// is detected. MMAudio supplies ambience/foley, not a composed music score.
	generateAudio := status.HasMMAudio
	audioPrompt := "Synchronized sound effects and ambience for this scene: " + prompt +
		". Match the visible action, location, and movement with natural environmental ambience and physically synchronized foley. No music or intelligible dialogue."
	job, err := s.app.StartVideoGenJob(videogen.StartJobRequest{
		Title:         title,
		Engine:        engine,
		StylePreset:   "cinematic",
		Width:         832,
		Height:        480,
		FPS:           16,
		GenerateAudio: &generateAudio,
		Shots: []videogen.ShotSpec{{
			Title:          title,
			Prompt:         renderPrompt,
			CameraMotion:   "slow cinematic tracking push-in, steady camera, natural movement",
			DurationSec:    5,
			CharacterIDs:   characterIDs,
			ContinuityMode: continuity,
			AudioPrompt:    audioPrompt,
		}},
	})
	if err != nil {
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render was not queued: %w", err)
	}

	statusURL := "/api/v1/videogen/jobs/" + job.ID
	finalURL := statusURL + "/final.mp4"
	renderPath := "Wan 2.1 text-to-video"
	if engine == "wan21_i2v_14b" {
		renderPath = "Flux-generated starting frame + Wan 2.1 image-to-video"
	}
	audioStatus := "No synced audio model was detected; this render will be silent. A separate music-generation capability is not currently wired into this path."
	if generateAudio {
		audioStatus = "MMAudio synced ambience and sound effects are enabled (not a composed music score)."
	}
	message := fmt.Sprintf(
		"Video render submitted to Romy's local ComfyUI renderer using %s. %s The render is **in progress**, not finished yet. Job: [%s](%s). Romy will only report completion after the final MP4 has been saved and verified. The finished video will be available at [the final MP4](%s).",
		renderPath, audioStatus, job.ID, statusURL, finalURL,
	)
	chatMessage := connectors.ChatMessage{Role: "assistant", Content: message}
	return app.PipelineExecuteResponse{
		PipelineID:      "video.generate",
		OperationID:     "video.generate",
		BackendID:       status.ComfyURL,
		Provider:        "comfyui",
		Model:           modelLabel,
		SelectionMode:   "tool-execution",
		SelectionReason: "Explicit video-generation request routed to the local ComfyUI/Wan renderer; uses T2V directly or creates a Flux first-frame for I2V, then verifies the final MP4 artifact.",
		Output:          message,
		Message:         &chatMessage,
		Done:            true,
		FinishReason:    "stop",
		VideoJob:        &app.VideoJobReference{ID: job.ID, StatusURL: statusURL, FinalVideoURL: finalURL},
	}, true, nil
}

func firstNonEmptyVideoValue(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
