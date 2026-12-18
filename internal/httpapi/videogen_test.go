package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"romy/internal/app"
	"romy/internal/config"
)

// TestMain removes ComfyUI's process flags before the Go test flag parser runs.
// The subprocess keeps the actual bind address in COMFYUI_TEST_HOST/PORT.
func TestMain(m *testing.M) {
	if os.Getenv("COMFYUI_TEST_CHILD") == "1" {
		filtered := []string{os.Args[0]}
		for i := 1; i < len(os.Args); i++ {
			if (os.Args[i] == "--listen" || os.Args[i] == "--port") && i+1 < len(os.Args) {
				i++
				continue
			}
			filtered = append(filtered, os.Args[i])
		}
		os.Args = filtered
	}
	os.Exit(m.Run())
}

func TestChatVideoPromptStartsVerifiedLocalRender(t *testing.T) {
	var mmaudioWorkflowSeen atomic.Bool
	comfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/system_stats":
			_ = json.NewEncoder(w).Encode(map[string]any{"system": map[string]any{"comfyui_version": "test"}})
		case r.URL.Path == "/object_info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"UNETLoader": map[string]any{"input": map[string]any{"required": map[string]any{
					"unet_name": []any{[]any{"wan2.1_t2v_1.3B_fp16.safetensors"}},
				}}},
				"MMAudioModelLoader": map[string]any{"input": map[string]any{"required": map[string]any{
					"mmaudio_model": []any{[]any{"mmaudio_large_44k_v2.safetensors"}},
				}}},
				"MMAudioFeatureUtilsLoader": map[string]any{"input": map[string]any{"required": map[string]any{
					"vae_model": []any{[]any{"mmaudio_vae.safetensors", "synchformer.safetensors", "clip.safetensors"}},
				}}},
			})
		case r.URL.Path == "/prompt":
			var payload struct {
				Prompt map[string]map[string]any `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			for _, node := range payload.Prompt {
				if node["class_type"] == "MMAudioSampler" {
					mmaudioWorkflowSeen.Store(true)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"prompt_id": "viking-prompt"})
		case r.URL.Path == "/history/viking-prompt":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"viking-prompt": map[string]any{
					"status": map[string]any{"status_str": "success", "completed": true},
					"outputs": map[string]any{
						"12": map[string]any{"gifs": []any{map[string]any{"filename": "viking.mp4", "type": "output"}}},
					},
				},
			})
		case r.URL.Path == "/view":
			_, _ = w.Write([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'})
		default:
			http.NotFound(w, r)
		}
	}))
	defer comfy.Close()

	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())
	if err := svc.Config.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "test-comfy", Name: "Test ComfyUI", Provider: "comfyui",
			BaseURL: comfy.URL, Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatalf("configure mock ComfyUI: %v", err)
	}

	handler := New(svc, nil)
	body := map[string]any{
		"pipeline_id": "chat.general",
		"prompt": "generate me a video please of a blonde-haired Viking man on a beach with an axe raised, screaming a war cry as he charges into a crowd of angry English warriors",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines/execute/stream", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "video.generate") {
		t.Fatalf("chat video request was not routed to Video Studio: %d %s", rec.Code, rec.Body.String())
	}

	var jobID string
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) != nil {
			continue
		}
		videoJob, _ := event["video_job"].(map[string]any)
		if videoJob != nil {
			jobID, _ = videoJob["id"].(string)
		}
	}
	if jobID == "" {
		t.Fatalf("stream did not include a durable video job reference: %s", rec.Body.String())
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		jobReq := httptest.NewRequest(http.MethodGet, "/api/v1/videogen/jobs/"+jobID, nil)
		jobRec := httptest.NewRecorder()
		handler.ServeHTTP(jobRec, jobReq)
		var response struct {
			Job struct {
				Status        string `json:"status"`
				HasFinalVideo bool   `json:"has_final_video"`
				GenerateAudio bool   `json:"generate_audio"`
			} `json:"job"`
		}
		if err := json.Unmarshal(jobRec.Body.Bytes(), &response); err == nil &&
			response.Job.Status == "completed" && response.Job.HasFinalVideo {
				if !response.Job.GenerateAudio || !mmaudioWorkflowSeen.Load() {
					t.Fatalf("chat video job did not enable the detected MMAudio path: job=%s workflow_audio=%v", jobRec.Body.String(), mmaudioWorkflowSeen.Load())
				}
				finalReq := httptest.NewRequest(http.MethodGet, "/api/v1/videogen/jobs/"+jobID+"/final.mp4", nil)
				finalRec := httptest.NewRecorder()
				handler.ServeHTTP(finalRec, finalReq)
				if finalRec.Code != http.StatusOK || finalRec.Body.Len() < 12 ||
					!strings.HasPrefix(string(finalRec.Body.Bytes()[4:8]), "ftyp") {
					t.Fatalf("completed job did not serve an MP4 artifact: %d %x", finalRec.Code, finalRec.Body.Bytes())
				}
				return
		}
		if response.Job.Status == "failed" {
			t.Fatalf("video job failed: %s", jobRec.Body.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("video job did not finish with a verified MP4; job=%s", jobID)
}

func TestChatVideoPromptBuildsFluxFirstFrameForI2VOnly(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 160, G: 130, B: 80, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := append([]byte(nil), pngBuf.Bytes()...)
	mp4Bytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'}
	var promptCount atomic.Int32

	comfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/system_stats":
			_ = json.NewEncoder(w).Encode(map[string]any{"system": map[string]any{"comfyui_version": "test"}})
		case r.URL.Path == "/object_info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"UnetLoaderGGUF": map[string]any{"input": map[string]any{"required": map[string]any{
					"unet_name": []any{[]any{"flux1-schnell-Q4_K_S.gguf", "wan2.1-i2v-14b-480p-Q4_K_S.gguf"}},
				}}},
			})
		case r.URL.Path == "/prompt":
			id := fmt.Sprintf("prompt-%d", promptCount.Add(1))
			_ = json.NewEncoder(w).Encode(map[string]any{"prompt_id": id})
		case strings.HasPrefix(r.URL.Path, "/history/"):
			id := strings.TrimPrefix(r.URL.Path, "/history/")
			outputs := map[string]any{}
			if id == "prompt-1" {
				outputs["9"] = map[string]any{"images": []any{map[string]any{"filename": "viking-frame.png", "type": "output"}}}
			} else {
				outputs["12"] = map[string]any{"gifs": []any{map[string]any{"filename": "viking.mp4", "type": "output"}}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				id: map[string]any{
					"status": map[string]any{"status_str": "success", "completed": true},
					"outputs": outputs,
				},
			})
		case r.URL.Path == "/upload/image":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "uploaded-viking-frame.png"})
		case r.URL.Path == "/view":
			if strings.HasSuffix(r.URL.Query().Get("filename"), ".png") {
				_, _ = w.Write(pngBytes)
			} else {
				_, _ = w.Write(mp4Bytes)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer comfy.Close()

	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())
	if err := svc.Config.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "test-comfy", Name: "Test ComfyUI", Provider: "comfyui",
			BaseURL: comfy.URL, Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatalf("configure mock ComfyUI: %v", err)
	}

	handler := New(svc, nil)
	body := map[string]any{
		"pipeline_id": "chat.general",
		"prompt": "make me a short video of a golden-haired Viking placing a giant hammer beside an ancient ship's wheel and gripping it",
	}
	resp := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute/stream", body)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "Wan 2.1 image-to-video") {
		t.Fatalf("I2V-only request did not create a Flux starting frame and route to Wan I2V: %d %s", resp.Code, resp.Body.String())
	}
	var jobID string
	for _, line := range strings.Split(resp.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) != nil {
			continue
		}
		videoJob, _ := event["video_job"].(map[string]any)
		if videoJob != nil {
			jobID, _ = videoJob["id"].(string)
		}
	}
	if jobID == "" {
		t.Fatalf("missing video job reference: %s", resp.Body.String())
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		jobReq := httptest.NewRequest(http.MethodGet, "/api/v1/videogen/jobs/"+jobID, nil)
		jobRec := httptest.NewRecorder()
		handler.ServeHTTP(jobRec, jobReq)
		var jobPayload struct {
			Job struct {
				Status        string `json:"status"`
				HasFinalVideo bool   `json:"has_final_video"`
			} `json:"job"`
		}
		if json.Unmarshal(jobRec.Body.Bytes(), &jobPayload) == nil &&
			jobPayload.Job.Status == "completed" && jobPayload.Job.HasFinalVideo {
				if promptCount.Load() < 2 {
					t.Fatalf("completed video should include Flux image and Wan video workflows; got %d ComfyUI prompt(s)", promptCount.Load())
				}
				return
		}
		if jobPayload.Job.Status == "failed" {
			t.Fatalf("Flux-to-I2V render failed: %s", jobRec.Body.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Flux-to-I2V job did not produce a verified MP4: %s", jobID)
}

func TestChatVideoPromptReportsNotStartedWhenWanT2VMissing(t *testing.T) {
	comfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system_stats":
			_ = json.NewEncoder(w).Encode(map[string]any{"system": map[string]any{"comfyui_version": "test"}})
		case "/object_info":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer comfy.Close()

	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())
	if err := svc.Config.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "test-comfy", Name: "Test ComfyUI", Provider: "comfyui",
			BaseURL: comfy.URL, Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatalf("configure mock ComfyUI: %v", err)
	}

	handler := New(svc, nil)
	body := map[string]any{
		"pipeline_id": "chat.general",
		"prompt": "make me a short video of a Viking ship at sea",
	}
	resp := requestJSON(t, handler, http.MethodPost, "/api/v1/pipelines/execute/stream", body)
	if resp.Code != http.StatusConflict {
		t.Fatalf("missing Wan T2V status = %d, want 409: %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(strings.ToLower(resp.Body.String()), "video render not started") ||
		!strings.Contains(resp.Body.String(), "Flux Schnell + Wan I2V") {
		t.Fatalf("video-unavailable response did not explain the red/not-started state: %s", resp.Body.String())
	}
	if jobs := svc.ListVideoGenJobs(); len(jobs) != 0 {
		t.Fatalf("video job was queued despite missing model: %+v", jobs)
	}
}

func TestExplicitVideoPromptDetection(t *testing.T) {
	for _, prompt := range []string{
		"make me a short video of a Viking",
		"Please create a cinematic clip of a ship at sea",
		"generate a film showing a dragon flying",
	} {
		if !isExplicitVideoGenerationPrompt(prompt) {
			t.Errorf("expected explicit video request to match: %q", prompt)
		}
	}
	for _, prompt := range []string{
		"Tell me how video codecs work",
		"Research film history",
		"Write a story about a ship",
	} {
		if isExplicitVideoGenerationPrompt(prompt) {
			t.Errorf("did not expect non-generation text to match: %q", prompt)
		}
	}
}

func TestVideoGenSheetsStoryboardAndKnowledgeSync(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)

	// 1. Create a canonical Character Sheet -> auto-indexes into romy-know!
	sheetPayload := `{"kind":"character","name":"Viki","collection":"video-bibles","appearance_prompt":"young woman with auburn hair in ponytail, olive utility jacket, brass goggles","style_preset":"cinematic"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/sheets", strings.NewReader(sheetPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/videogen/sheets failed: %d %s", rec.Code, rec.Body.String())
	}
	var shResp struct {
		OK    bool `json:"ok"`
		Sheet struct {
			ID             string `json:"id"`
			KnowledgeDocID string `json:"knowledge_doc_id"`
		} `json:"sheet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &shResp); err != nil {
		t.Fatalf("decode sheet resp: %v", err)
	}
	if !shResp.OK || !strings.HasPrefix(shResp.Sheet.ID, "char-") || shResp.Sheet.KnowledgeDocID == "" {
		t.Fatalf("expected char-* sheet synced to romy-know, got %+v", shResp)
	}

	// 2. Upload a real tiny PNG reference portrait -> serves at /image AND appears in Visual Gallery!
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 190, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var mBody bytes.Buffer
	mw := multipart.NewWriter(&mBody)
	fw, _ := mw.CreateFormFile("file", "viki_ref.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/sheets/"+shResp.Sheet.ID+"/upload-image", &mBody)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK || !strings.Contains(upRec.Body.String(), `"has_image":true`) {
		t.Fatalf("upload sheet image failed: %d %s", upRec.Code, upRec.Body.String())
	}

	imgReq := httptest.NewRequest(http.MethodGet, "/api/v1/videogen/sheets/"+shResp.Sheet.ID+"/image", nil)
	imgRec := httptest.NewRecorder()
	handler.ServeHTTP(imgRec, imgReq)
	if imgRec.Code != http.StatusOK || imgRec.Body.Len() < 40 {
		t.Fatalf("GET sheet image failed: %d len=%d", imgRec.Code, imgRec.Body.Len())
	}

	// Verify searchable in romy-know
	sReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/search?collection=video-bibles&q=brass+goggles", nil)
	sRec := httptest.NewRecorder()
	handler.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK || !strings.Contains(sRec.Body.String(), "Viki") {
		t.Fatalf("expected character sheet searchable in romy-know: %d %s", sRec.Code, sRec.Body.String())
	}

	// 3. Plan a 3-shot consistent storyboard with Viki locked
	planBody, _ := json.Marshal(map[string]any{
		"idea":          "Viki repairs a glowing hoverbike in a rainy rooftop workshop",
		"shot_count":    3,
		"style_preset":  "cinematic",
		"character_ids": []string{shResp.Sheet.ID},
	})
	pReq := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/storyboard/plan", bytes.NewReader(planBody))
	pReq.Header.Set("Content-Type", "application/json")
	pRec := httptest.NewRecorder()
	handler.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/videogen/storyboard/plan failed: %d %s", pRec.Code, pRec.Body.String())
	}
	var pResp struct {
		OK    bool  `json:"ok"`
		Shots []any `json:"shots"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &pResp)
	if !pResp.OK || len(pResp.Shots) != 3 {
		t.Fatalf("expected 3 planned shots, got %s", pRec.Body.String())
	}
}


// TestComfyManagedRuntimeSubprocessHelper is launched by the runtime supervisor
// in TestEnsureVideoGenRuntimeStartsManagedComfyUIOnDemand.
func TestComfyManagedRuntimeSubprocessHelper(t *testing.T) {
	if os.Getenv("COMFYUI_TEST_CHILD") != "1" {
		return
	}
	host, port := os.Getenv("COMFYUI_TEST_HOST"), os.Getenv("COMFYUI_TEST_PORT")
	if host == "" || port == "" {
		t.Fatal("test ComfyUI subprocess did not receive its bind address")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/system_stats", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"system":{"comfyui_version":"test"}}`))
	})
	mux.HandleFunc("/object_info", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"UNETLoader":{"input":{"required":{"unet_name":[["wan2.1-t2v-13b.safetensors"]]}}}}`))
	})
	_ = http.ListenAndServe(net.JoinHostPort(host, port), mux)
}

func TestEnsureVideoGenRuntimeStartsManagedComfyUIOnDemand(t *testing.T) {
	dir := t.TempDir()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + listener.Addr().String()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := svc.Close(ctx); err != nil {
			t.Errorf("close service: %v", err)
		}
	}()

	if err := svc.Config.Update(func(c *config.Config) error {
		c.Backends = append(c.Backends, config.Backend{
			ID: "test-comfy-managed", Name: "Test ComfyUI", Provider: "comfyui",
			BaseURL: endpoint, Enabled: true, ExecutionTarget: "gpu",
		})
		return nil
	}); err != nil {
		t.Fatalf("configure ComfyUI backend: %v", err)
	}

	if err := svc.RegisterRuntime(config.ProviderRuntime{
		BackendID: "test-comfy-managed",
		Management: "managed",
		Executable: os.Args[0],
		Args: []string{"-test.run=TestComfyManagedRuntimeSubprocessHelper"},
		Environment: map[string]string{
			"COMFYUI_TEST_CHILD": "1",
			"COMFYUI_TEST_HOST": host,
			"COMFYUI_TEST_PORT": port,
		},
		LogPath: filepath.Join(dir, "comfyui.log"),
		AutoStart: false,
	}); err != nil {
		t.Fatalf("register managed ComfyUI runtime: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := svc.EnsureVideoGenRuntime(ctx)
	if err != nil {
		t.Fatalf("on-demand ComfyUI startup: %v", err)
	}
	if !status.ComfyReachable || !status.Ready {
		t.Fatalf("ComfyUI was not detected as ready after on-demand startup: %#v", status)
	}

	foundRunning := false
	for _, runtime := range svc.RuntimeSnapshot().Providers {
		if runtime.BackendID == "test-comfy-managed" {
			foundRunning = runtime.State == "running"
			if runtime.AutoStart {
				t.Fatal("on-demand startup unexpectedly changed the boot AutoStart preference")
			}
		}
	}
	if !foundRunning {
		t.Fatal("Romy did not retain process supervision for the started ComfyUI runtime")
	}
}
