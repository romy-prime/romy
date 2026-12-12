package videogen

import (
	"fmt"
	"math"
	"strings"
)

// DefaultNegativePrompt suppresses common diffusion video artifacts while preserving cinema fidelity.
const DefaultNegativePrompt = "blurry, deformed face, extra limbs, morphing identity, flickering, watermark, text overlay, low resolution, jpeg artifacts, overexposed, plastic skin"

// StyleSuffix expands a clean style preset into cohesive cinema prompt tokens.
func StyleSuffix(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "anime":
		return "high-budget Japanese cel animation, clean linework, rich cinema lighting, consistent character design"
	case "noir":
		return "35mm film noir cinematography, dramatic chiaroscuro lighting, crisp contrast, subtle silver halide grain"
	case "photoreal":
		return "photorealistic 35mm cinema lens, natural skin texture, shallow depth of field, realistic lighting"
	case "vintage_film":
		return "1970s 35mm Kodak film stock, warm natural color grade, authentic film grain, anamorphic bokeh"
	default:
		return "cinematic 35mm film photography, cohesive lighting, sharp focus, consistent visual continuity"
	}
}

// FramesForDuration computes a Wan 2.1 valid frame count (4*k + 1) clamped to RTX 4060-safe bounds.
func FramesForDuration(durationSec float64, fps int) int {
	if fps <= 0 {
		fps = 16
	}
	if durationSec <= 0 {
		durationSec = 3.0
	}
	if durationSec < 1.0 {
		durationSec = 1.0
	}
	if durationSec > 6.0 {
		durationSec = 6.0
	}
	raw := int(math.Round(durationSec * float64(fps)))
	// Wan 2.1 requires length == 4*k + 1 (e.g. 17, 25, 33, 49, 65, 81)
	k := (raw - 1) / 4
	if k < 4 {
		k = 4 // 17 frames minimum (~1.06s)
	}
	if k > 20 {
		k = 20 // 81 frames max (~5.06s per shot, chain multiple shots for long-form)
	}
	return 4*k + 1
}

// BuildCanonicalShotPrompt fuses linked canonical Character Sheet(s), Scene Sheet,
// shot action, camera motion, and style preset into one rock-solid consistency prompt.
func BuildCanonicalShotPrompt(shot ShotSpec, chars []Sheet, scene *Sheet, stylePreset string) string {
	parts := make([]string, 0, 6)
	for _, ch := range chars {
		desc := strings.TrimSpace(ch.AppearancePrompt)
		if desc != "" {
			parts = append(parts, fmt.Sprintf("Character %s: %s", ch.Name, desc))
		}
	}
	if scene != nil {
		sdesc := strings.TrimSpace(scene.AppearancePrompt)
		if sdesc != "" {
			parts = append(parts, fmt.Sprintf("Setting (%s): %s", scene.Name, sdesc))
		}
	}
	if p := strings.TrimSpace(shot.Prompt); p != "" {
		parts = append(parts, p)
	}
	if cam := strings.TrimSpace(shot.CameraMotion); cam != "" {
		parts = append(parts, "Camera: "+cam)
	}
	if sp := StyleSuffix(stylePreset); sp != "" {
		parts = append(parts, sp)
	}
	return strings.Join(parts, ". ")
}

// BuildFluxSchnellSheetWorkflow generates a clean canonical Character or Scene Reference Sheet
// using Flux.1 Schnell GGUF (4 steps, crisp studio framing for Kontext identity locking).
func BuildFluxSchnellSheetWorkflow(st Status, prompt string, width, height int, seed int64, prefix string) map[string]any {
	if width <= 0 {
		width = 832
	}
	if height <= 0 {
		height = 832
	}
	unet := st.FluxSchnellModel
	if unet == "" {
		unet = "flux1-schnell-Q4_K_S.gguf"
	}
	clip1 := st.FluxCLIP1
	if clip1 == "" {
		clip1 = "clip_l.safetensors"
	}
	clip2 := st.FluxCLIP2
	if clip2 == "" {
		clip2 = "t5xxl_fp8_e4m3fn.safetensors"
	}
	vae := st.FluxVAE
	if vae == "" {
		vae = "ae.safetensors"
	}

	return map[string]any{
		"1": map[string]any{
			"class_type": "UnetLoaderGGUF",
			"inputs":     map[string]any{"unet_name": unet},
		},
		"2": map[string]any{
			"class_type": "DualCLIPLoader",
			"inputs": map[string]any{
				"clip_name1": clip1,
				"clip_name2": clip2,
				"type":       "flux",
				"device":     "default",
			},
		},
		"3": map[string]any{
			"class_type": "VAELoader",
			"inputs":     map[string]any{"vae_name": vae},
		},
		"4": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": prompt,
				"clip": []any{"2", 0},
			},
		},
		"5": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": "",
				"clip": []any{"2", 0},
			},
		},
		"6": map[string]any{
			"class_type": "EmptySD3LatentImage",
			"inputs": map[string]any{
				"width":      width,
				"height":     height,
				"batch_size": 1,
			},
		},
		"7": map[string]any{
			"class_type": "KSampler",
			"inputs": map[string]any{
				"seed":         seed,
				"steps":        4,
				"cfg":          1.0,
				"sampler_name": "euler",
				"scheduler":    "simple",
				"denoise":      1.0,
				"model":        []any{"1", 0},
				"positive":     []any{"4", 0},
				"negative":     []any{"5", 0},
				"latent_image": []any{"6", 0},
			},
		},
		"8": map[string]any{
			"class_type": "VAEDecode",
			"inputs": map[string]any{
				"samples": []any{"7", 0},
				"vae":     []any{"3", 0},
			},
		},
		"9": map[string]any{
			"class_type": "SaveImage",
			"inputs": map[string]any{
				"filename_prefix": prefix,
				"images":          []any{"8", 0},
			},
		},
	}
}

// BuildFluxKontextKeyframeWorkflow locks a canonical Character/Scene Reference Sheet image
// via Flux.1 Kontext Dev (FluxKontextImageScale -> VAEEncode -> ReferenceLatent -> FluxGuidance)
// to synthesize a character-consistent starting keyframe for the next video shot.
func BuildFluxKontextKeyframeWorkflow(st Status, refImageName, prompt string, width, height int, seed int64, prefix string) map[string]any {
	if width <= 0 {
		width = 832
	}
	if height <= 0 {
		height = 480
	}
	unet := st.FluxKontextModel
	if unet == "" {
		unet = "flux1-kontext-dev-Q4_K_S.gguf"
	}
	clip1 := st.FluxCLIP1
	if clip1 == "" {
		clip1 = "clip_l.safetensors"
	}
	clip2 := st.FluxCLIP2
	if clip2 == "" {
		clip2 = "t5xxl_fp8_e4m3fn.safetensors"
	}
	vae := st.FluxVAE
	if vae == "" {
		vae = "ae.safetensors"
	}

	return map[string]any{
		"1": map[string]any{
			"class_type": "UnetLoaderGGUF",
			"inputs":     map[string]any{"unet_name": unet},
		},
		"2": map[string]any{
			"class_type": "DualCLIPLoader",
			"inputs": map[string]any{
				"clip_name1": clip1,
				"clip_name2": clip2,
				"type":       "flux",
				"device":     "default",
			},
		},
		"3": map[string]any{
			"class_type": "VAELoader",
			"inputs":     map[string]any{"vae_name": vae},
		},
		"4": map[string]any{
			"class_type": "LoadImage",
			"inputs":     map[string]any{"image": refImageName},
		},
		"5": map[string]any{
			"class_type": "FluxKontextImageScale",
			"inputs":     map[string]any{"image": []any{"4", 0}},
		},
		"6": map[string]any{
			"class_type": "VAEEncode",
			"inputs": map[string]any{
				"pixels": []any{"5", 0},
				"vae":    []any{"3", 0},
			},
		},
		"7": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": prompt,
				"clip": []any{"2", 0},
			},
		},
		"8": map[string]any{
			"class_type": "ReferenceLatent",
			"inputs": map[string]any{
				"conditioning": []any{"7", 0},
				"latent":       []any{"6", 0},
			},
		},
		"9": map[string]any{
			"class_type": "FluxGuidance",
			"inputs": map[string]any{
				"conditioning": []any{"8", 0},
				"guidance":     2.5,
			},
		},
		"10": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": "",
				"clip": []any{"2", 0},
			},
		},
		"11": map[string]any{
			"class_type": "EmptySD3LatentImage",
			"inputs": map[string]any{
				"width":      width,
				"height":     height,
				"batch_size": 1,
			},
		},
		"12": map[string]any{
			"class_type": "KSampler",
			"inputs": map[string]any{
				"seed":         seed,
				"steps":        16,
				"cfg":          1.0,
				"sampler_name": "euler",
				"scheduler":    "simple",
				"denoise":      1.0,
				"model":        []any{"1", 0},
				"positive":     []any{"9", 0},
				"negative":     []any{"10", 0},
				"latent_image": []any{"11", 0},
			},
		},
		"13": map[string]any{
			"class_type": "VAEDecode",
			"inputs": map[string]any{
				"samples": []any{"12", 0},
				"vae":     []any{"3", 0},
			},
		},
		"14": map[string]any{
			"class_type": "SaveImage",
			"inputs": map[string]any{
				"filename_prefix": prefix,
				"images":          []any{"13", 0},
			},
		},
	}
}

// WanVideoParams configures one Wan 2.1 video render graph (I2V or T2V + optional CausVid + MMAudio).
type WanVideoParams struct {
	StartImageName string // non-empty => Wan 2.1 14B I2V; empty => Wan 2.1 1.3B T2V
	Prompt         string
	NegativePrompt string
	AudioPrompt    string
	Width          int
	Height         int
	Frames         int
	FPS            int
	Seed           int64
	UseCausVid     bool
	GenerateAudio  bool
	Prefix         string
}

// BuildWan21VideoWorkflow builds a complete ComfyUI API graph for either:
//   - Wan 2.1 14B Image-to-Video (GGUF Q4_K_S + CLIPVision + CausVid LoRA), OR
//   - Wan 2.1 1.3B Text-to-Video (FP16 + CausVid LoRA)
// with optional MMAudio 44k v2 synced video-to-audio foley and VHS_VideoCombine H.264 MP4 output.
func BuildWan21VideoWorkflow(st Status, p WanVideoParams) map[string]any {
	if p.Width <= 0 {
		p.Width = 832
	}
	if p.Height <= 0 {
		p.Height = 480
	}
	if p.FPS <= 0 {
		p.FPS = 16
	}
	if p.Frames <= 0 {
		p.Frames = 49
	}
	if strings.TrimSpace(p.NegativePrompt) == "" {
		p.NegativePrompt = DefaultNegativePrompt
	}

	wanCLIP := st.WanCLIP
	if wanCLIP == "" {
		wanCLIP = "umt5_xxl_fp8_e4m3fn_scaled.safetensors"
	}
	wanVAE := st.WanVAE
	if wanVAE == "" {
		wanVAE = "wan_2.1_vae.safetensors"
	}

	useI2V := strings.TrimSpace(p.StartImageName) != "" && st.HasWanI2V14B

	wf := map[string]any{
		"2": map[string]any{
			"class_type": "CLIPLoader",
			"inputs": map[string]any{
				"clip_name": wanCLIP,
				"type":      "wan",
				"device":    "default",
			},
		},
		"3": map[string]any{
			"class_type": "VAELoader",
			"inputs":     map[string]any{"vae_name": wanVAE},
		},
		"4": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": p.Prompt,
				"clip": []any{"2", 0},
			},
		},
		"5": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": p.NegativePrompt,
				"clip": []any{"2", 0},
			},
		},
	}

	var modelRef []any
	steps := 20
	cfg := 6.0
	shift := 8.0

	if useI2V {
		i2vModel := st.WanI2VModel
		if i2vModel == "" {
			i2vModel = "wan2.1-i2v-14b-480p-Q4_K_S.gguf"
		}
		wf["1"] = map[string]any{
			"class_type": "UnetLoaderGGUF",
			"inputs":     map[string]any{"unet_name": i2vModel},
		}
		modelRef = []any{"1", 0}
		if p.UseCausVid && st.HasCausVid14B && st.CausVid14BLoRA != "" {
			wf["1a"] = map[string]any{
				"class_type": "LoraLoaderModelOnly",
				"inputs": map[string]any{
					"model":          modelRef,
					"lora_name":      st.CausVid14BLoRA,
					"strength_model": 0.45,
				},
			}
			modelRef = []any{"1a", 0}
			steps = 8
			cfg = 1.0
		}
	} else {
		t2vModel := st.WanT2VModel
		if t2vModel == "" {
			t2vModel = "wan2.1_t2v_1.3B_fp16.safetensors"
		}
		wf["1"] = map[string]any{
			"class_type": "UNETLoader",
			"inputs": map[string]any{
				"unet_name":    t2vModel,
				"weight_dtype": "default",
			},
		}
		modelRef = []any{"1", 0}
		if p.UseCausVid && st.HasCausVid13B && st.CausVid13BLoRA != "" {
			wf["1a"] = map[string]any{
				"class_type": "LoraLoaderModelOnly",
				"inputs": map[string]any{
					"model":          modelRef,
					"lora_name":      st.CausVid13BLoRA,
					"strength_model": 0.65,
				},
			}
			modelRef = []any{"1a", 0}
			steps = 8
			cfg = 1.0
		}
	}

	wf["6"] = map[string]any{
		"class_type": "ModelSamplingSD3",
		"inputs": map[string]any{
			"model": modelRef,
			"shift": shift,
		},
	}

	var posRef any = []any{"4", 0}
	var negRef any = []any{"5", 0}
	var latentRef any

	if useI2V {
		wf["7"] = map[string]any{
			"class_type": "LoadImage",
			"inputs":     map[string]any{"image": p.StartImageName},
		}
		i2vInputs := map[string]any{
			"positive":    []any{"4", 0},
			"negative":    []any{"5", 0},
			"vae":         []any{"3", 0},
			"start_image": []any{"7", 0},
			"width":       p.Width,
			"height":      p.Height,
			"length":      p.Frames,
			"batch_size":  1,
		}
		if st.HasCLIPVision && st.CLIPVisionModel != "" {
			wf["7a"] = map[string]any{
				"class_type": "CLIPVisionLoader",
				"inputs":     map[string]any{"clip_name": st.CLIPVisionModel},
			}
			wf["7b"] = map[string]any{
				"class_type": "CLIPVisionEncode",
				"inputs": map[string]any{
					"clip_vision": []any{"7a", 0},
					"image":       []any{"7", 0},
					"crop":        "none",
				},
			}
			i2vInputs["clip_vision_output"] = []any{"7b", 0}
		}
		wf["8"] = map[string]any{
			"class_type": "WanImageToVideo",
			"inputs":     i2vInputs,
		}
		posRef = []any{"8", 0}
		negRef = []any{"8", 1}
		latentRef = []any{"8", 2}
	} else {
		wf["8"] = map[string]any{
			"class_type": "EmptyHunyuanLatentVideo",
			"inputs": map[string]any{
				"width":      p.Width,
				"height":     p.Height,
				"length":     p.Frames,
				"batch_size": 1,
			},
		}
		latentRef = []any{"8", 0}
	}

	wf["9"] = map[string]any{
		"class_type": "KSampler",
		"inputs": map[string]any{
			"model":        []any{"6", 0},
			"seed":         p.Seed,
			"steps":        steps,
			"cfg":          cfg,
			"sampler_name": "uni_pc",
			"scheduler":    "simple",
			"positive":     posRef,
			"negative":     negRef,
			"latent_image": latentRef,
			"denoise":      1.0,
		},
	}

	wf["10"] = map[string]any{
		"class_type": "VAEDecode",
		"inputs": map[string]any{
			"samples": []any{"9", 0},
			"vae":     []any{"3", 0},
		},
	}

	combineInputs := map[string]any{
		"images":          []any{"10", 0},
		"frame_rate":      float64(p.FPS),
		"loop_count":      0,
		"filename_prefix": p.Prefix,
		"format":          "video/h264-mp4",
		"pingpong":        false,
		"save_output":     true,
	}

	if p.GenerateAudio && st.HasMMAudio {
		audioPrompt := strings.TrimSpace(p.AudioPrompt)
		if audioPrompt == "" {
			audioPrompt = p.Prompt
		}
		durSec := float64(p.Frames) / float64(p.FPS)
		wf["11a"] = map[string]any{
			"class_type": "MMAudioModelLoader",
			"inputs": map[string]any{
				"mmaudio_model":  st.MMAudioModel,
				"base_precision": "fp16",
			},
		}
		wf["11b"] = map[string]any{
			"class_type": "MMAudioFeatureUtilsLoader",
			"inputs": map[string]any{
				"vae_model":        st.MMAudioVAE,
				"synchformer_model": st.MMAudioSynch,
				"clip_model":       st.MMAudioCLIP,
				"mode":             "44k",
				"precision":        "fp16",
			},
		}
		wf["11c"] = map[string]any{
			"class_type": "MMAudioSampler",
			"inputs": map[string]any{
				"mmaudio_model":   []any{"11a", 0},
				"feature_utils":   []any{"11b", 0},
				"images":          []any{"10", 0},
				"duration":        durSec,
				"steps":           20,
				"cfg":             4.5,
				"seed":            p.Seed + 17,
				"prompt":          audioPrompt,
				"negative_prompt": "distortion, clipping, harsh noise, voice gibberish",
				"mask_away_clip":  false,
				"force_offload":   true,
			},
		}
		combineInputs["audio"] = []any{"11c", 0}
	}

	if st.HasVHSCombine {
		wf["12"] = map[string]any{
			"class_type": "VHS_VideoCombine",
			"inputs":     combineInputs,
		}
	} else {
		cvInputs := map[string]any{
			"images": []any{"10", 0},
			"fps":    float64(p.FPS),
		}
		if a, ok := combineInputs["audio"]; ok {
			cvInputs["audio"] = a
		}
		wf["12a"] = map[string]any{
			"class_type": "CreateVideo",
			"inputs":     cvInputs,
		}
		wf["12"] = map[string]any{
			"class_type": "SaveVideo",
			"inputs": map[string]any{
				"video":           []any{"12a", 0},
				"filename_prefix": p.Prefix,
				"format":          "mp4",
				"codec":           "h264",
			},
		}
	}

	return wf
}
