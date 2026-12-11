package native

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"romy/internal/connectors"
)

// Tiny valid 1x1 PNG bytes for mock ComfyUI /view responses.
var testPNGBytes = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
	0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
	0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
	0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
	0x44, 0xae, 0x42, 0x60, 0x82,
}

func TestComfyUIAdapterHealthInventoryAndGenerate(t *testing.T) {
	var historyPolls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system_stats":
			_, _ = w.Write([]byte(`{"system":{"comfyui_version":"0.3.27","pytorch_version":"2.6.0"},"devices":[{"name":"NVIDIA RTX","type":"cuda"}]}`))
		case "/object_info/CheckpointLoaderSimple":
			_, _ = w.Write([]byte(`{"CheckpointLoaderSimple":{"input":{"required":{"ckpt_name":[["sd_xl_base_1.0.safetensors","flux_dev.safetensors"],{"tooltip":"checkpoint"}]}}}}`))
		case "/prompt":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body["prompt"] == nil {
				http.Error(w, "missing prompt graph", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"prompt_id":"job-42","number":1,"node_errors":{}}`))
		case "/history/job-42":
			if historyPolls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write([]byte(`{"job-42":{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"romy_00001_.png","subfolder":"","type":"output"}]}}}}`))
		case "/view":
			if r.URL.Query().Get("filename") != "romy_00001_.png" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNGBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	adapter := ComfyUI{HTTPClient: server.Client(), PollInterval: 5 * time.Millisecond}
	reg, err := connectors.NewExecutionRegistryWithEndpoints(connectors.BuiltinEndpointRegistry(), adapter)
	if err != nil {
		t.Fatalf("NewExecutionRegistryWithEndpoints: %v", err)
	}
	inst := connectors.Instance{ID: "comfy-local", TypeID: "comfyui", BaseURL: server.URL}

	// 1. Health check
	health, err := reg.CheckHealth(context.Background(), inst)
	if err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}
	if health.Connectivity != connectors.ConnectivityReachable || health.Readiness != connectors.ReadinessReady || health.Version != "0.3.27" {
		t.Fatalf("unexpected ComfyUI health: %+v", health)
	}

	// 2. Checkpoint inventory
	models, err := reg.ListModelResources(context.Background(), inst)
	if err != nil {
		t.Fatalf("ListModelResources: %v", err)
	}
	if len(models) != 2 || models[0].ID != "flux_dev.safetensors" || models[1].ID != "sd_xl_base_1.0.safetensors" {
		t.Fatalf("unexpected checkpoints: %+v", models)
	}

	// 3. Synchronous media.generate
	seed := int64(12345)
	reqJSON, _ := json.Marshal(connectors.ImageGenerateRequest{
		Model:  "sd_xl_base_1.0.safetensors",
		Prompt: "a cozy cyberpunk workshop",
		Width:  512,
		Height: 512,
		Steps:  12,
		Seed:   &seed,
	})
	rawOut, err := reg.Execute(context.Background(), inst, connectors.MediaGenerateOperationID, reqJSON)
	if err != nil {
		t.Fatalf("Execute media.generate: %v", err)
	}
	var out connectors.ImageGenerateResponse
	if err := json.Unmarshal(rawOut, &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !out.Done || out.PromptID != "job-42" || out.Seed != 12345 || len(out.Images) != 1 {
		t.Fatalf("unexpected generate response: %+v", out)
	}
	decoded, err := base64.StdEncoding.DecodeString(out.Images[0].DataBase64)
	if err != nil || len(decoded) != len(testPNGBytes) {
		t.Fatalf("unexpected image payload len=%d err=%v", len(decoded), err)
	}

	// 4. Streaming media.generate
	var events []connectors.StreamEvent
	if err := reg.ExecuteStream(context.Background(), inst, connectors.MediaGenerateOperationID, reqJSON, func(ev connectors.StreamEvent) error {
		events = append(events, ev)
		return nil
	}); err != nil {
		t.Fatalf("ExecuteStream media.generate: %v", err)
	}
	if len(events) < 2 || events[len(events)-1].Event != "done" || len(events[len(events)-1].Images) != 1 {
		t.Fatalf("unexpected stream events: %+v", events)
	}
}
