package videogen

import "time"

// Status reports live ComfyUI connectivity and detected video/consistency model capabilities.
type Status struct {
	Ready            bool   `json:"ready"`
	ComfyURL         string `json:"comfy_url"`
	ComfyReachable   bool   `json:"comfy_reachable"`
	ComfyVersion     string `json:"comfy_version,omitempty"`
	HasFFmpeg        bool   `json:"has_ffmpeg"`
	HasFluxSchnell   bool   `json:"has_flux_schnell"`
	HasFluxKontext   bool   `json:"has_flux_kontext"`
	HasWanT2V13B     bool   `json:"has_wan_t2v_13b"`
	HasWanI2V14B     bool   `json:"has_wan_i2v_14b"`
	HasCausVid13B    bool   `json:"has_causvid_13b"`
	HasCausVid14B    bool   `json:"has_causvid_14b"`
	HasCLIPVision    bool   `json:"has_clip_vision"`
	HasMMAudio       bool   `json:"has_mmaudio"`
	HasVHSCombine    bool   `json:"has_vhs_combine"`
	FluxSchnellModel string `json:"flux_schnell_model,omitempty"`
	FluxKontextModel string `json:"flux_kontext_model,omitempty"`
	WanT2VModel      string `json:"wan_t2v_model,omitempty"`
	WanI2VModel      string `json:"wan_i2v_model,omitempty"`
	CausVid13BLoRA   string `json:"causvid_13b_lora,omitempty"`
	CausVid14BLoRA   string `json:"causvid_14b_lora,omitempty"`
	WanVAE           string `json:"wan_vae,omitempty"`
	FluxVAE          string `json:"flux_vae,omitempty"`
	WanCLIP          string `json:"wan_clip,omitempty"`
	FluxCLIP1        string `json:"flux_clip1,omitempty"`
	FluxCLIP2        string `json:"flux_clip2,omitempty"`
	CLIPVisionModel  string `json:"clip_vision_model,omitempty"`
	MMAudioModel     string `json:"mmaudio_model,omitempty"`
	MMAudioVAE       string `json:"mmaudio_vae,omitempty"`
	MMAudioSynch     string `json:"mmaudio_synch,omitempty"`
	MMAudioCLIP      string `json:"mmaudio_clip,omitempty"`
	Note             string `json:"note"`
}

// Sheet is a canonical Character or Scene Consistency Bible stored alongside romy-know.
type Sheet struct {
	ID               string    `json:"id"`
	Kind             string    `json:"kind"` // "character" or "scene"
	Name             string    `json:"name"`
	Collection       string    `json:"collection,omitempty"`
	Description      string    `json:"description,omitempty"`
	AppearancePrompt string    `json:"appearance_prompt"` // canonical visual identity tokens
	NegativePrompt   string    `json:"negative_prompt,omitempty"`
	StylePreset      string    `json:"style_preset,omitempty"` // cinematic, anime, noir, photoreal, vintage_film
	Seed             int64     `json:"seed"`
	ImagePath        string    `json:"-"`
	HasImage         bool      `json:"has_image"`
	ImageURL         string    `json:"image_url,omitempty"`
	ComfyImageName   string    `json:"comfy_image_name,omitempty"`
	KnowledgeDocID   string    `json:"knowledge_doc_id,omitempty"`
	AssetID          string    `json:"asset_id,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// UpsertSheetRequest creates or updates a canonical Character/Scene Consistency Sheet.
type UpsertSheetRequest struct {
	ID               string `json:"id,omitempty"`
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	Collection       string `json:"collection,omitempty"`
	Description      string `json:"description,omitempty"`
	AppearancePrompt string `json:"appearance_prompt"`
	NegativePrompt   string `json:"negative_prompt,omitempty"`
	StylePreset      string `json:"style_preset,omitempty"`
	Seed             int64  `json:"seed,omitempty"`
}

// ShotSpec defines one shot in a multi-shot long-form video storyboard.
type ShotSpec struct {
	Title          string   `json:"title,omitempty"`
	Prompt         string   `json:"prompt"`
	CameraMotion   string   `json:"camera_motion,omitempty"`
	DurationSec    float64  `json:"duration_sec,omitempty"`    // default 3.0s (49 frames @ 16fps)
	CharacterIDs   []string `json:"character_ids,omitempty"`   // canonical character sheets locked to this shot
	SceneID        string   `json:"scene_id,omitempty"`        // canonical scene sheet locked to this shot
	ContinuityMode string   `json:"continuity_mode,omitempty"` // "kontext_lock" (default), "chain_last_frame", "fresh_t2v"
	AudioPrompt    string   `json:"audio_prompt,omitempty"`    // optional MMAudio synced foley/SFX cue
	Seed           int64    `json:"seed,omitempty"`
}

// StartJobRequest launches a single-shot or multi-shot consistent video generation job.
type StartJobRequest struct {
	Title          string     `json:"title,omitempty"`
	Engine         string     `json:"engine,omitempty"` // "auto", "wan21_i2v_14b", "wan21_t2v_13b"
	StylePreset    string     `json:"style_preset,omitempty"`
	NegativePrompt string     `json:"negative_prompt,omitempty"`
	Width          int        `json:"width,omitempty"`  // default 832
	Height         int        `json:"height,omitempty"` // default 480
	FPS            int        `json:"fps,omitempty"`    // default 16
	UseCausVid     *bool      `json:"use_causvid,omitempty"`
	GenerateAudio  *bool      `json:"generate_audio,omitempty"`
	Shots          []ShotSpec `json:"shots"`
}

// ShotResult tracks generation status and artifacts for one storyboard shot.
type ShotResult struct {
	Index          int      `json:"index"`
	Title          string   `json:"title"`
	Prompt         string   `json:"prompt"`
	ResolvedPrompt string   `json:"resolved_prompt"`
	CameraMotion   string   `json:"camera_motion,omitempty"`
	ContinuityMode string   `json:"continuity_mode"`
	DurationSec    float64  `json:"duration_sec"`
	Frames         int      `json:"frames"`
	CharacterIDs   []string `json:"character_ids,omitempty"`
	SceneID        string   `json:"scene_id,omitempty"`
	AudioPrompt    string   `json:"audio_prompt,omitempty"`
	Seed           int64    `json:"seed"`
	Status         string   `json:"status"` // pending, keyframe, rendering, completed, failed, cancelled
	EngineUsed     string   `json:"engine_used,omitempty"`
	KeyframePath   string   `json:"-"`
	HasKeyframe    bool     `json:"has_keyframe"`
	KeyframeURL    string   `json:"keyframe_url,omitempty"`
	VideoPath      string   `json:"-"`
	HasVideo       bool     `json:"has_video"`
	VideoURL       string   `json:"video_url,omitempty"`
	LastFramePath  string   `json:"-"`
	ElapsedSec     float64  `json:"elapsed_sec,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// Job represents one video generation / multi-shot storyboard render run.
type Job struct {
	ID             string       `json:"id"`
	Title          string       `json:"title"`
	Status         string       `json:"status"` // queued, running, completed, failed, cancelled
	Engine         string       `json:"engine"`
	StylePreset    string       `json:"style_preset,omitempty"`
	NegativePrompt string       `json:"negative_prompt,omitempty"`
	Width          int          `json:"width"`
	Height         int          `json:"height"`
	FPS            int          `json:"fps"`
	UseCausVid     bool         `json:"use_causvid"`
	GenerateAudio  bool         `json:"generate_audio"`
	ShotsTotal     int          `json:"shots_total"`
	ShotsDone      int          `json:"shots_done"`
	CurrentShot    int          `json:"current_shot"`
	Percent        float64      `json:"percent"`
	Message        string       `json:"message"`
	Error          string       `json:"error,omitempty"`
	Shots          []ShotResult `json:"shots"`
	FinalVideoPath string       `json:"-"`
	HasFinalVideo  bool         `json:"has_final_video"`
	FinalVideoURL  string       `json:"final_video_url,omitempty"`
	TotalDuration  float64      `json:"total_duration_sec,omitempty"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
	FinishedAt     *time.Time   `json:"finished_at,omitempty"`
}

// ProgressCallback lets app.Service mirror live Video Gen progress into Unified Jobs.
type ProgressCallback func(job Job)
