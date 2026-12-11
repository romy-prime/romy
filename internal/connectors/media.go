package connectors

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	MediaGenerateOperationID      = "media.generate"
	MediaGenerateSchemaVersion    = "1"
	MediaGenerateRequestSchemaID  = "romy.media.generate.request"
	MediaGenerateResponseSchemaID = "romy.media.generate.response"
)

// ImageGenerateRequest is Romy's versioned v1 contract for headless local image
// generation (e.g. ComfyUI). When Workflow is omitted, the connector translates
// the common prompt/checkpoint/sampling fields into a standard workflow graph.
type ImageGenerateRequest struct {
	Model          string          `json:"model,omitempty"`
	Prompt         string          `json:"prompt"`
	NegativePrompt string          `json:"negative_prompt,omitempty"`
	Width          int             `json:"width,omitempty"`
	Height         int             `json:"height,omitempty"`
	Steps          int             `json:"steps,omitempty"`
	CFGScale       *float64        `json:"cfg_scale,omitempty"`
	Seed           *int64          `json:"seed,omitempty"`
	Sampler        string          `json:"sampler,omitempty"`
	Scheduler      string          `json:"scheduler,omitempty"`
	BatchSize      int             `json:"batch_size,omitempty"`
	Workflow       json.RawMessage `json:"workflow,omitempty"`
}

// GeneratedImage is one normalized image artifact returned by a media connector.
type GeneratedImage struct {
	Filename   string `json:"filename"`
	Subfolder  string `json:"subfolder,omitempty"`
	Type       string `json:"type,omitempty"`
	MIMEType   string `json:"mime_type"`
	DataBase64 string `json:"data_base64"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// ImageGenerateResponse is the normalized result of media.generate v1.
type ImageGenerateResponse struct {
	PromptID string           `json:"prompt_id,omitempty"`
	Model    string           `json:"model,omitempty"`
	Seed     int64            `json:"seed,omitempty"`
	Images   []GeneratedImage `json:"images"`
	Done     bool             `json:"done"`
}

// Validate checks ImageGenerateRequest fields and bounds.
func (r ImageGenerateRequest) Validate() error {
	hasWorkflow := len(r.Workflow) > 0 && strings.TrimSpace(string(r.Workflow)) != "" && strings.TrimSpace(string(r.Workflow)) != "null"
	if hasWorkflow {
		if !json.Valid(r.Workflow) {
			return errors.New("workflow must be valid JSON")
		}
		var obj map[string]any
		if err := json.Unmarshal(r.Workflow, &obj); err != nil || len(obj) == 0 {
			return errors.New("workflow must be a non-empty JSON object")
		}
	} else {
		if strings.TrimSpace(r.Model) == "" {
			return errors.New("model checkpoint is required unless a custom workflow is provided")
		}
		if strings.TrimSpace(r.Prompt) == "" {
			return errors.New("prompt is required")
		}
	}
	if r.Width != 0 && (r.Width < 64 || r.Width > 4096 || r.Width%8 != 0) {
		return errors.New("width must be between 64 and 4096 and divisible by 8")
	}
	if r.Height != 0 && (r.Height < 64 || r.Height > 4096 || r.Height%8 != 0) {
		return errors.New("height must be between 64 and 4096 and divisible by 8")
	}
	if r.Steps != 0 && (r.Steps < 1 || r.Steps > 150) {
		return errors.New("steps must be between 1 and 150")
	}
	if r.CFGScale != nil && (math.IsNaN(*r.CFGScale) || math.IsInf(*r.CFGScale, 0) || *r.CFGScale < 0 || *r.CFGScale > 30) {
		return errors.New("cfg_scale must be a finite number between 0 and 30")
	}
	if r.Seed != nil && *r.Seed < 0 {
		return errors.New("seed must be non-negative")
	}
	if r.BatchSize != 0 && (r.BatchSize < 1 || r.BatchSize > 4) {
		return errors.New("batch_size must be between 1 and 4")
	}
	return nil
}

// Validate checks normalized ImageGenerateResponse completeness.
func (r ImageGenerateResponse) Validate() error {
	if !r.Done {
		return errors.New("media.generate response must be complete")
	}
	if len(r.Images) == 0 {
		return errors.New("media.generate response returned no images")
	}
	for i, img := range r.Images {
		if strings.TrimSpace(img.Filename) == "" {
			return fmt.Errorf("generated image %d is missing filename", i)
		}
		if strings.TrimSpace(img.MIMEType) == "" {
			return fmt.Errorf("generated image %d is missing mime_type", i)
		}
		if strings.TrimSpace(img.DataBase64) == "" {
			return fmt.Errorf("generated image %d is missing data_base64", i)
		}
	}
	return nil
}
