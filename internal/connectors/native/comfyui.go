package native

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"romy/internal/connectors"
)

const (
	maxComfyImageBytes  = 24 << 20
	defaultComfyPollInt = 250 * time.Millisecond
)

// ComfyUI implements connector health, checkpoint inventory, and headless
// media.generate execution (plus SSE progress streaming) against a local
// Romy-managed ComfyUI HTTP API.
type ComfyUI struct {
	HTTPClient   *http.Client
	PollInterval time.Duration
}

func (ComfyUI) TypeID() string { return "comfyui" }

func (a ComfyUI) client() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func (a ComfyUI) pollInterval() time.Duration {
	if a.PollInterval > 0 {
		return a.PollInterval
	}
	return defaultComfyPollInt
}

// CheckHealth probes ComfyUI's GET /system_stats endpoint.
func (a ComfyUI) CheckHealth(ctx context.Context, instance connectors.Instance, operation connectors.Operation) (connectors.HealthCheckResult, error) {
	if len(operation.Bindings) != 1 {
		return connectors.HealthCheckResult{}, errors.New("ComfyUI health check requires one resolved endpoint binding")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return connectors.HealthCheckResult{}, errors.New("ComfyUI health check has an unsupported endpoint binding")
	}
	evidence := strings.TrimSpace(binding.Method + " " + binding.Path)
	unreachable := func(detail string) connectors.HealthCheckResult {
		return connectors.HealthCheckResult{
			Connectivity: connectors.ConnectivityUnreachable,
			Readiness:    connectors.ReadinessUnavailable,
			Evidence:     evidence,
			Detail:       detail,
			Capabilities: []connectors.CapabilityObservation{
				{OperationID: connectors.HealthOperationID, State: connectors.ObservedUnavailable, Evidence: evidence, Detail: detail},
			},
		}
	}

	statusCode, body, err := requestRaw(ctx, a.client(), instance.BaseURL, binding)
	if err != nil {
		if ctx.Err() != nil {
			return connectors.HealthCheckResult{}, ctx.Err()
		}
		return unreachable(err.Error()), nil
	}
	if statusCode < 200 || statusCode >= 300 {
		return unreachable(formatHTTPStatusDetail(statusCode, body)), nil
	}

	var stats struct {
		System struct {
			ComfyUIVersion string `json:"comfyui_version"`
			PyTorchVersion string `json:"pytorch_version"`
		} `json:"system"`
		Devices []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		return unreachable("invalid /system_stats JSON: " + err.Error()), nil
	}

	version := strings.TrimSpace(stats.System.ComfyUIVersion)
	details := make([]string, 0, 3)
	if version != "" {
		details = append(details, "ComfyUI "+version)
	}
	if pt := strings.TrimSpace(stats.System.PyTorchVersion); pt != "" {
		details = append(details, "PyTorch "+pt)
	}
	if len(stats.Devices) > 0 && strings.TrimSpace(stats.Devices[0].Name) != "" {
		details = append(details, strings.TrimSpace(stats.Devices[0].Name))
	}
	detail := "ComfyUI system_stats responded"
	if len(details) > 0 {
		detail = strings.Join(details, " · ")
	}
	return connectors.HealthCheckResult{
		Connectivity: connectors.ConnectivityReachable,
		Readiness:    connectors.ReadinessReady,
		Version:      version,
		Evidence:     evidence,
		Detail:       detail,
		Capabilities: []connectors.CapabilityObservation{
			{OperationID: connectors.HealthOperationID, State: connectors.ObservedVerified, Evidence: evidence, Detail: detail},
		},
	}, nil
}

// ListModelResources queries GET /object_info/CheckpointLoaderSimple to list
// installed diffusion checkpoints advertised by ComfyUI.
func (a ComfyUI) ListModelResources(ctx context.Context, instance connectors.Instance, operation connectors.Operation) ([]connectors.ModelResource, error) {
	if len(operation.Bindings) != 1 {
		return nil, errors.New("ComfyUI model inventory requires one resolved endpoint binding")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodGet {
		return nil, errors.New("ComfyUI model inventory has an unsupported endpoint binding")
	}

	var info struct {
		CheckpointLoaderSimple struct {
			Input struct {
				Required struct {
					CkptName []json.RawMessage `json:"ckpt_name"`
				} `json:"required"`
			} `json:"input"`
		} `json:"CheckpointLoaderSimple"`
	}
	if err := requestJSON(ctx, a.client(), instance.BaseURL, binding, nil, &info); err != nil {
		return nil, fmt.Errorf("ComfyUI checkpoint inventory: %w", err)
	}
	if len(info.CheckpointLoaderSimple.Input.Required.CkptName) == 0 {
		return []connectors.ModelResource{}, nil
	}
	var checkpoints []string
	if err := json.Unmarshal(info.CheckpointLoaderSimple.Input.Required.CkptName[0], &checkpoints); err != nil {
		return nil, fmt.Errorf("decode ComfyUI checkpoint list: %w", err)
	}
	resources := make([]connectors.ModelResource, 0, len(checkpoints))
	for _, ckpt := range checkpoints {
		ckpt = strings.TrimSpace(ckpt)
		if ckpt == "" {
			continue
		}
		resources = append(resources, connectors.ModelResource{ID: ckpt, Name: ckpt})
	}
	return resources, nil
}

// Execute runs media.generate synchronously against ComfyUI.
func (a ComfyUI) Execute(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage) (json.RawMessage, error) {
	if operation.ID != connectors.MediaGenerateOperationID {
		return nil, fmt.Errorf("ComfyUI adapter does not implement operation %q", operation.ID)
	}
	res, err := a.runImageGeneration(ctx, instance, operation, input, nil)
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// ExecuteStream streams ComfyUI queue/generation progress and the final images
// over Romy's normalized StreamEvent channel.
func (a ComfyUI) ExecuteStream(ctx context.Context, instance connectors.Instance, operation connectors.Operation, input json.RawMessage, emit connectors.StreamCallback) error {
	if operation.ID != connectors.MediaGenerateOperationID {
		return fmt.Errorf("ComfyUI adapter does not implement streaming operation %q", operation.ID)
	}
	res, err := a.runImageGeneration(ctx, instance, operation, input, emit)
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("Generated %d image(s) (seed %d).", len(res.Images), res.Seed)
	return emit(connectors.StreamEvent{
		Event:        "done",
		Text:         summary,
		Images:       res.Images,
		PromptID:     res.PromptID,
		Seed:         res.Seed,
		Done:         true,
		FinishReason: "stop",
	})
}

func (a ComfyUI) runImageGeneration(
	ctx context.Context,
	instance connectors.Instance,
	operation connectors.Operation,
	input json.RawMessage,
	emit connectors.StreamCallback,
) (connectors.ImageGenerateResponse, error) {
	if len(operation.Bindings) != 1 {
		return connectors.ImageGenerateResponse{}, errors.New("ComfyUI media.generate requires one resolved endpoint binding")
	}
	binding := operation.Bindings[0]
	if binding.Protocol != "http-json" || binding.Method != http.MethodPost {
		return connectors.ImageGenerateResponse{}, errors.New("ComfyUI media.generate has an unsupported endpoint binding")
	}

	var req connectors.ImageGenerateRequest
	if err := json.Unmarshal(input, &req); err != nil {
		return connectors.ImageGenerateResponse{}, fmt.Errorf("decode media.generate request: %w", err)
	}
	if err := req.Validate(); err != nil {
		return connectors.ImageGenerateResponse{}, err
	}

	seed := randomComfySeed()
	if req.Seed != nil {
		seed = *req.Seed
	}
	defaultDim := 512
	if strings.Contains(strings.ToLower(req.Model), "xl") {
		defaultDim = 1024
	}
	width := req.Width
	if width == 0 {
		width = defaultDim
	}
	height := req.Height
	if height == 0 {
		height = defaultDim
	}

	var promptGraph any
	hasWorkflow := len(req.Workflow) > 0 && strings.TrimSpace(string(req.Workflow)) != "" && strings.TrimSpace(string(req.Workflow)) != "null"
	if hasWorkflow {
		promptGraph = json.RawMessage(req.Workflow)
	} else {
		promptGraph = buildComfyTxt2ImgWorkflow(req, width, height, seed)
	}

	queueReq := map[string]any{
		"prompt":    promptGraph,
		"client_id": "romy-core",
	}
	var queueResp struct {
		PromptID   string         `json:"prompt_id"`
		Error      any            `json:"error"`
		NodeErrors map[string]any `json:"node_errors"`
	}
	if err := requestJSON(ctx, a.client(), instance.BaseURL, binding, queueReq, &queueResp); err != nil {
		return connectors.ImageGenerateResponse{}, fmt.Errorf("ComfyUI queue prompt: %w", err)
	}
	if len(queueResp.NodeErrors) > 0 {
		rawErrs, _ := json.Marshal(queueResp.NodeErrors)
		return connectors.ImageGenerateResponse{}, fmt.Errorf("ComfyUI rejected workflow node_errors: %s", string(rawErrs))
	}
	promptID := strings.TrimSpace(queueResp.PromptID)
	if promptID == "" {
		return connectors.ImageGenerateResponse{}, errors.New("ComfyUI /prompt did not return a prompt_id")
	}

	if emit != nil {
		if err := emit(connectors.StreamEvent{
			Event:    "delta",
			Delta:    fmt.Sprintf("Queued ComfyUI render (%s, seed %d)...\n", promptID, seed),
			PromptID: promptID,
			Seed:     seed,
		}); err != nil {
			a.interruptBestEffort(instance.BaseURL)
			return connectors.ImageGenerateResponse{}, err
		}
	}

	imageRefs, err := a.waitForHistoryOutputs(ctx, instance.BaseURL, promptID)
	if err != nil {
		if ctx.Err() != nil {
			a.interruptBestEffort(instance.BaseURL)
		}
		return connectors.ImageGenerateResponse{}, err
	}

	images := make([]connectors.GeneratedImage, 0, len(imageRefs))
	for _, ref := range imageRefs {
		rawBytes, mimeType, fetchErr := a.fetchViewImage(ctx, instance.BaseURL, ref.Filename, ref.Subfolder, ref.Type)
		if fetchErr != nil {
			return connectors.ImageGenerateResponse{}, fetchErr
		}
		images = append(images, connectors.GeneratedImage{
			Filename:   ref.Filename,
			Subfolder:  ref.Subfolder,
			Type:       ref.Type,
			MIMEType:   mimeType,
			DataBase64: base64.StdEncoding.EncodeToString(rawBytes),
			Width:      width,
			Height:     height,
		})
	}
	if len(images) == 0 {
		return connectors.ImageGenerateResponse{}, fmt.Errorf("ComfyUI prompt %q finished without any output images", promptID)
	}

	return connectors.ImageGenerateResponse{
		PromptID: promptID,
		Model:    strings.TrimSpace(req.Model),
		Seed:     seed,
		Images:   images,
		Done:     true,
	}, nil
}

type comfyOutputImageRef struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

func (a ComfyUI) waitForHistoryOutputs(ctx context.Context, baseURL, promptID string) ([]comfyOutputImageRef, error) {
	ticker := time.NewTicker(a.pollInterval())
	defer ticker.Stop()

	historyEndpoint := "/history/" + url.PathEscape(promptID)
	for {
		var history map[string]struct {
			Status struct {
				StatusStr string `json:"status_str"`
				Completed bool   `json:"completed"`
			} `json:"status"`
			Outputs map[string]struct {
				Images []comfyOutputImageRef `json:"images"`
			} `json:"outputs"`
		}
		if err := getJSON(ctx, a.client(), baseURL, historyEndpoint, &history); err != nil {
			return nil, fmt.Errorf("ComfyUI poll history: %w", err)
		}
		if entry, ok := history[promptID]; ok {
			if strings.EqualFold(entry.Status.StatusStr, "error") {
				return nil, fmt.Errorf("ComfyUI workflow execution failed for prompt %q", promptID)
			}
			refs := make([]comfyOutputImageRef, 0)
			for _, nodeOut := range entry.Outputs {
				for _, img := range nodeOut.Images {
					if strings.TrimSpace(img.Filename) != "" {
						refs = append(refs, img)
					}
				}
			}
			if len(refs) > 0 || entry.Status.Completed || strings.EqualFold(entry.Status.StatusStr, "success") {
				return refs, nil
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (a ComfyUI) fetchViewImage(ctx context.Context, baseURL, filename, subfolder, imgType string) ([]byte, string, error) {
	baseTarget, err := endpointURL(baseURL, "/view")
	if err != nil {
		return nil, "", err
	}
	parsed, err := url.Parse(baseTarget)
	if err != nil {
		return nil, "", err
	}
	q := parsed.Query()
	q.Set("filename", filename)
	if subfolder != "" {
		q.Set("subfolder", subfolder)
	}
	if imgType == "" {
		imgType = "output"
	}
	q.Set("type", imgType)
	parsed.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("create ComfyUI /view request: %w", err)
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch ComfyUI image %q: %w", filename, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		return nil, "", fmt.Errorf("ComfyUI /view returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxComfyImageBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read ComfyUI image %q: %w", filename, err)
	}
	if len(data) > maxComfyImageBytes {
		return nil, "", fmt.Errorf("ComfyUI image %q exceeds %d MiB limit", filename, maxComfyImageBytes>>20)
	}
	mimeType := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = http.DetectContentType(data)
	}
	return data, mimeType, nil
}

func (a ComfyUI) interruptBestEffort(baseURL string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	target, err := endpointURL(baseURL, "/interrupt")
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader([]byte(`{}`)))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client().Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
}

func buildComfyTxt2ImgWorkflow(req connectors.ImageGenerateRequest, width, height int, seed int64) map[string]any {
	steps := req.Steps
	if steps == 0 {
		steps = 20
	}
	cfgScale := 7.0
	if req.CFGScale != nil {
		cfgScale = *req.CFGScale
	}
	sampler := strings.TrimSpace(req.Sampler)
	if sampler == "" {
		sampler = "euler"
	}
	scheduler := strings.TrimSpace(req.Scheduler)
	if scheduler == "" {
		scheduler = "normal"
	}
	batchSize := req.BatchSize
	if batchSize == 0 {
		batchSize = 1
	}

	return map[string]any{
		"3": map[string]any{
			"class_type": "KSampler",
			"inputs": map[string]any{
				"seed":         seed,
				"steps":        steps,
				"cfg":          cfgScale,
				"sampler_name": sampler,
				"scheduler":    scheduler,
				"denoise":      1.0,
				"model":        []any{"4", 0},
				"positive":     []any{"6", 0},
				"negative":     []any{"7", 0},
				"latent_image": []any{"5", 0},
			},
		},
		"4": map[string]any{
			"class_type": "CheckpointLoaderSimple",
			"inputs": map[string]any{
				"ckpt_name": strings.TrimSpace(req.Model),
			},
		},
		"5": map[string]any{
			"class_type": "EmptyLatentImage",
			"inputs": map[string]any{
				"width":      width,
				"height":     height,
				"batch_size": batchSize,
			},
		},
		"6": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": req.Prompt,
				"clip": []any{"4", 1},
			},
		},
		"7": map[string]any{
			"class_type": "CLIPTextEncode",
			"inputs": map[string]any{
				"text": req.NegativePrompt,
				"clip": []any{"4", 1},
			},
		},
		"8": map[string]any{
			"class_type": "VAEDecode",
			"inputs": map[string]any{
				"samples": []any{"3", 0},
				"vae":     []any{"4", 2},
			},
		},
		"9": map[string]any{
			"class_type": "SaveImage",
			"inputs": map[string]any{
				"filename_prefix": "romy",
				"images":          []any{"8", 0},
			},
		},
	}
}

func randomComfySeed() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano() & 0x7fffffff
	}
	v := binary.LittleEndian.Uint64(b[:]) & 0x7fffffffffffffff
	if v == 0 {
		return 1
	}
	return int64(v % 4294967295)
}
