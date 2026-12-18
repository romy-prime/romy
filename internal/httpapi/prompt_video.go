package httpapi

import (
	"context"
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

	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	status := s.app.VideoGenStatus(probeCtx)
	cancel()
	if !status.ComfyReachable {
		reason := strings.TrimSpace(status.Note)
		if reason == "" {
			reason = "ComfyUI is not reachable."
		}
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render not started: %s", reason)
	}
	// A text-only request needs Wan T2V. An I2V-only installation needs a
	// canonical starting image; this chat request did not supply one, so do not
	// enqueue a job which can only fail when the worker tries to render it.
	if !status.HasWanT2V13B {
		return app.PipelineExecuteResponse{}, true, fmt.Errorf(
			"video render not started: ComfyUI is reachable, but no Wan 2.1 Text-to-Video model is available for a text-only request. Install/enable Wan 2.1 T2V 1.3B, or provide a canonical image reference for an I2V render. Detected status: %s",
			strings.TrimSpace(status.Note),
		)
	}

	title := "Romy Video"
	if len([]rune(prompt)) > 56 {
		title = string([]rune(prompt)[:56]) + "…"
	} else if strings.TrimSpace(prompt) != "" {
		title = prompt
	}
	renderPrompt := "Photorealistic cinematic video. " + prompt +
		" Show the requested action as one continuous, physically coherent shot. " +
		"Preserve the described character, clothing, props, and environment throughout the motion; " +
		"natural human movement, believable object contact, stable anatomy, no cuts, no morphing."
	job, err := s.app.StartVideoGenJob(videogen.StartJobRequest{
		Title:       title,
		Engine:      "wan21_t2v_13b",
		StylePreset: "cinematic",
		Width:       832,
		Height:      480,
		FPS:         16,
		Shots: []videogen.ShotSpec{{
			Title:          title,
			Prompt:         renderPrompt,
			CameraMotion:   "slow cinematic tracking push-in, steady camera, natural movement",
			DurationSec:    5,
			ContinuityMode: "fresh_t2v",
			AudioPrompt:    "natural environmental ambience and subtle physical movement sounds",
		}},
	})
	if err != nil {
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("video render was not queued: %w", err)
	}

	statusURL := "/api/v1/videogen/jobs/" + job.ID
	finalURL := statusURL + "/final.mp4"
	message := fmt.Sprintf(
		"Video render submitted to Romy's local ComfyUI/Wan 2.1 renderer. The render is **in progress**, not finished yet. Job: [%s](%s). Romy will only report completion after the final MP4 has been saved and verified. The finished video will be available at [the final MP4](%s).",
		job.ID, statusURL, finalURL,
	)
	chatMessage := connectors.ChatMessage{Role: "assistant", Content: message}
	return app.PipelineExecuteResponse{
		PipelineID:      "video.generate",
		OperationID:     "video.generate",
		BackendID:       status.ComfyURL,
		Provider:        "comfyui",
		Model:           firstNonEmptyVideoValue(status.WanT2VModel, "Wan 2.1 T2V"),
		SelectionMode:   "tool-execution",
		SelectionReason: "Explicit video-generation request routed to the local ComfyUI/Wan renderer; artifact availability is checked by the render job.",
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
