package videogen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFramesForDurationAndCanonicalPrompt(t *testing.T) {
	for _, dur := range []float64{0.5, 1.5, 3.0, 5.0, 9.0} {
		f := FramesForDuration(dur, 16)
		if (f-1)%4 != 0 || f < 17 || f > 81 {
			t.Fatalf("FramesForDuration(%.1f, 16) = %d; expected 4*k+1 in [17..81]", dur, f)
		}
	}
	chars := []Sheet{{
		ID:               "char-1",
		Kind:             "character",
		Name:             "Elena",
		AppearancePrompt: "woman in her 30s, dark curly bob, burgundy trench coat, silver watch",
	}}
	scene := &Sheet{
		ID:               "scene-1",
		Kind:             "scene",
		Name:             "Rainy Tokyo Alley",
		AppearancePrompt: "wet neon asphalt, warm izakaya lanterns, light mist at night",
	}
	got := BuildCanonicalShotPrompt(ShotSpec{
		Prompt:       "Elena pauses under an awning and checks her watch",
		CameraMotion: "slow dolly in",
	}, chars, scene, "noir")
	for _, want := range []string{"Character Elena:", "burgundy trench coat", "Setting (Rainy Tokyo Alley):", "slow dolly in", "film noir"} {
		if !strings.Contains(got, want) {
			t.Fatalf("BuildCanonicalShotPrompt missing %q in %q", want, got)
		}
	}
}

func TestMP4HeaderValidation(t *testing.T) {
	valid := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00}
	if !isMP4Header(valid) {
		t.Fatal("expected a valid ISO-BMFF ftyp header to pass")
	}
	if isMP4Header([]byte("FAKE_MEDIA_PAYLOAD_BYTES")) {
		t.Fatal("arbitrary bytes must not be accepted as an MP4 artifact")
	}
	if isMP4Header([]byte{0, 0, 0, 4, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}) {
		t.Fatal("invalid MP4 box size must be rejected")
	}
}

func TestWorkflowBuilders(t *testing.T) {
	st := Status{
		ComfyReachable:   true,
		HasFluxSchnell:   true,
		HasFluxKontext:   true,
		HasWanT2V13B:     true,
		HasWanI2V14B:     true,
		HasCausVid13B:    true,
		HasCausVid14B:    true,
		HasCLIPVision:    true,
		HasMMAudio:       true,
		HasVHSCombine:    true,
		FluxSchnellModel: "flux1-schnell-Q4_K_S.gguf",
		FluxKontextModel: "flux1-kontext-dev-Q4_K_S.gguf",
		WanT2VModel:      "wan2.1_t2v_1.3B_fp16.safetensors",
		WanI2VModel:      "wan2.1-i2v-14b-480p-Q4_K_S.gguf",
		CausVid13BLoRA:   "Wan21_CausVid_bidirect2_T2V_1_3B_lora_rank32.safetensors",
		CausVid14BLoRA:   "Wan21_CausVid_14B_T2V_lora_rank32.safetensors",
		CLIPVisionModel:  "clip_vision_h.safetensors",
		MMAudioModel:     "mmaudio_large_44k_v2_fp16.safetensors",
		MMAudioVAE:       "mmaudio_vae_44k_fp16.safetensors",
		MMAudioSynch:     "mmaudio_synchformer_fp16.safetensors",
		MMAudioCLIP:      "apple_DFN5B-CLIP-ViT-H-14-384_fp16.safetensors",
	}

	wfSheet := BuildFluxSchnellSheetWorkflow(st, "portrait", 768, 768, 42, "sheet_1")
	if wfSheet["1"].(map[string]any)["class_type"] != "UnetLoaderGGUF" {
		t.Fatalf("expected UnetLoaderGGUF in Flux Schnell workflow")
	}

	wfKontext := BuildFluxKontextKeyframeWorkflow(st, "elena.png", "walking in rain", 832, 480, 99, "kf_1")
	if wfKontext["5"].(map[string]any)["class_type"] != "FluxKontextImageScale" || wfKontext["8"].(map[string]any)["class_type"] != "ReferenceLatent" {
		t.Fatalf("expected FluxKontextImageScale + ReferenceLatent nodes in Kontext workflow")
	}

	wfI2V := BuildWan21VideoWorkflow(st, WanVideoParams{
		StartImageName: "kf_1.png",
		Prompt:         "walking in rain",
		AudioPrompt:    "rain drops on asphalt, distant traffic",
		Width:          832,
		Height:         480,
		Frames:         49,
		FPS:            16,
		Seed:           101,
		UseCausVid:     true,
		GenerateAudio:  true,
		Prefix:         "shot_00",
	})
	if wfI2V["8"].(map[string]any)["class_type"] != "WanImageToVideo" {
		t.Fatalf("expected WanImageToVideo node for I2V")
	}
	if _, ok := wfI2V["1a"]; !ok {
		t.Fatalf("expected CausVid LoRA node 1a")
	}
	if _, ok := wfI2V["11c"]; !ok {
		t.Fatalf("expected MMAudioSampler node 11c")
	}

	wfT2V := BuildWan21VideoWorkflow(st, WanVideoParams{
		Prompt:     "neon alley drone shot",
		Width:      832,
		Height:     480,
		Frames:     33,
		FPS:        16,
		Seed:       202,
		UseCausVid: true,
		Prefix:     "shot_01",
	})
	if wfT2V["8"].(map[string]any)["class_type"] != "EmptyHunyuanLatentVideo" {
		t.Fatalf("expected EmptyHunyuanLatentVideo node for T2V")
	}
}

func TestManagerProbeSheetsAndMockJob(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/system_stats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"system": map[string]any{"comfyui_version": "0.46.0"},
			})
		case r.URL.Path == "/object_info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"UnetLoaderGGUF":            map[string]any{"input": map[string]any{"required": map[string]any{"unet_name": []any{[]any{"flux1-schnell-Q4_K_S.gguf", "flux1-kontext-dev-Q4_K_S.gguf", "wan2.1-i2v-14b-480p-Q4_K_S.gguf"}}}}},
				"UNETLoader":                map[string]any{"input": map[string]any{"required": map[string]any{"unet_name": []any{[]any{"wan2.1_t2v_1.3B_fp16.safetensors"}}}}},
				"LoraLoaderModelOnly":       map[string]any{"input": map[string]any{"required": map[string]any{"lora_name": []any{[]any{"Wan21_CausVid_14B_T2V_lora_rank32.safetensors", "Wan21_CausVid_bidirect2_T2V_1_3B_lora_rank32.safetensors"}}}}},
				"VAELoader":                 map[string]any{"input": map[string]any{"required": map[string]any{"vae_name": []any{[]any{"ae.safetensors", "wan_2.1_vae.safetensors"}}}}},
				"CLIPLoader":                map[string]any{"input": map[string]any{"required": map[string]any{"clip_name": []any{[]any{"umt5_xxl_fp8_e4m3fn_scaled.safetensors"}}}}},
				"DualCLIPLoader":            map[string]any{"input": map[string]any{"required": map[string]any{"clip_name1": []any{[]any{"clip_l.safetensors", "t5xxl_fp8_e4m3fn.safetensors"}}}}},
				"CLIPVisionLoader":          map[string]any{"input": map[string]any{"required": map[string]any{"clip_name": []any{[]any{"clip_vision_h.safetensors"}}}}},
				"MMAudioModelLoader":        map[string]any{"input": map[string]any{"required": map[string]any{"mmaudio_model": []any{[]any{"mmaudio_large_44k_v2_fp16.safetensors"}}}}},
				"MMAudioFeatureUtilsLoader": map[string]any{"input": map[string]any{"required": map[string]any{"vae_model": []any{[]any{"mmaudio_vae_44k_fp16.safetensors", "mmaudio_synchformer_fp16.safetensors", "apple_DFN5B-CLIP-ViT-H-14-384_fp16.safetensors"}}}}},
				"VHS_VideoCombine":          map[string]any{"input": map[string]any{"required": map[string]any{}}},
			})
		case r.URL.Path == "/upload/image":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "uploaded_ref.png"})
		case r.URL.Path == "/prompt":
			_ = json.NewEncoder(w).Encode(map[string]any{"prompt_id": "pid-123"})
		case strings.HasPrefix(r.URL.Path, "/history/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pid-123": map[string]any{
					"status": map[string]any{"status_str": "success", "completed": true},
					"outputs": map[string]any{
						"9":  map[string]any{"images": []any{map[string]any{"filename": "out.png", "type": "output"}}},
						"12": map[string]any{"gifs": []any{map[string]any{"filename": "out.mp4", "type": "output"}}},
					},
				},
			})
		case r.URL.Path == "/view":
			// Minimal ISO-BMFF ftyp header; the manager must not accept arbitrary bytes as MP4.
			_, _ = w.Write([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir(), func() string { return srv.URL })
	st := mgr.ProbeStatus(context.Background())
	if !st.Ready || !st.HasFluxKontext || !st.HasWanI2V14B || !st.HasMMAudio {
		t.Fatalf("unexpected probe status: %+v", st)
	}

	sh, err := mgr.UpsertSheet(UpsertSheetRequest{
		Kind:             "character",
		Name:             "Joel",
		AppearancePrompt: "bearded man in grey jacket, warm brown eyes",
	})
	if err != nil || !strings.HasPrefix(sh.ID, "char-") {
		t.Fatalf("UpsertSheet failed: %v %+v", err, sh)
	}

	sh2, _, err := mgr.GenerateSheetImage(context.Background(), sh.ID)
	if err != nil || !sh2.HasImage {
		t.Fatalf("GenerateSheetImage failed: %v %+v", err, sh2)
	}

	job, err := mgr.StartJob(StartJobRequest{
		Title: "Test Single Shot",
		Shots: []ShotSpec{{
			Title:          "Opening",
			Prompt:         "Joel looks across the misty valley",
			CharacterIDs:   []string{sh.ID},
			ContinuityMode: "kontext_lock",
			DurationSec:    2.0,
		}},
	}, nil)
	if err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := mgr.GetJob(job.ID)
		if cur.Status == "completed" {
			if !cur.HasFinalVideo || len(cur.Shots) != 1 || !cur.Shots[0].HasVideo || !cur.Shots[0].HasKeyframe {
				t.Fatalf("expected final video + shot video + keyframe, got %+v", cur)
			}
			return
		}
		if cur.Status == "failed" {
			t.Fatalf("job failed unexpectedly: %s", cur.Error)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for mock video generation job")
}
