package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"romy/internal/config"
	"romy/internal/memory"
	"romy/internal/providers"
)

func newCoderTestService(t *testing.T, serverURL string) *Service {
	t.Helper()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("config.NewStore: %v", err)
	}
	if err := store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "ollama-cuda", Name: "Ollama CUDA", Provider: "ollama", BaseURL: serverURL, Enabled: true, ExecutionTarget: "cuda"},
			{ID: "ollama-cpu", Name: "Ollama CPU", Provider: "ollama", BaseURL: serverURL, Enabled: true, ExecutionTarget: "cpu"},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{BackendID: "ollama-cuda", Management: "managed", Executable: "/usr/bin/ollama"},
			{BackendID: "ollama-cpu", Management: "managed", Executable: "/usr/bin/ollama"},
		}
		return nil
	}); err != nil {
		t.Fatalf("store.Update: %v", err)
	}
	svc, err := NewServiceWithProviders(cfgPath, filepath.Join(root, "jobs.json"), providers.OllamaAdapter{})
	if err != nil {
		t.Fatalf("NewServiceWithProviders: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	return svc
}

func TestCoderChatKBFocusRecallAndSaveKnowledgeTool(t *testing.T) {
	var seenSystem string
	var callNum int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "devstral:latest", "model": "devstral:latest", "size": 14000000000},
				},
			})
		case "/api/chat":
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				if m.Role == "system" && seenSystem == "" {
					seenSystem = m.Content
				}
			}
			n := atomic.AddInt32(&callNum, 1)
			reply := "Done! Saved the CAN bus timing note into `esp32-canbus`."
			if n == 1 {
				reply = "Sure thing — saving that into a dedicated KB topic now.\n```romy_tool\n{\"tool\":\"save_knowledge\",\"collection\":\"esp32-canbus\",\"title\":\"TWAI Bitrate Notes\",\"content\":\"Use 500kbps TWAI timing on ESP32-S3 with 40MHz XTAL.\",\"tags\":[\"esp32\",\"can\"]}\n```"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{"role": "assistant", "content": reply},
				"done":    true,
			})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":"0.6.0"}`))
		}
	}))
	defer srv.Close()

	s := newCoderTestService(t, srv.URL)
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		t.Fatal("expected initialized memory engine & romy-know")
	}
	enabled := true
	_, err := eng.Know().UpsertCollection(memory.KnowledgeCollectionInput{
		Name:        "romy-self-knowledge",
		DisplayName: "Romy Self-Knowledge",
		Enabled:     &enabled,
	})
	if err != nil {
		t.Fatalf("UpsertCollection: %v", err)
	}
	_, _, err = eng.Know().Ingest(memory.KnowledgeIngestInput{
		Collection: "romy-self-knowledge",
		Title:      "ZN2 CCD1 Tuning",
		Content:    "ZN2 pins romy.service to AllowedCPUs=8-15 on CCD1 physical cores for 14.9 tok/s.",
		SourceType: "benchmark",
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	noCleanup := false
	resp, err := s.CoderChat(context.Background(), CoderChatRequest{
		Prompt:              "Check ZN2 CCD1 AllowedCPUs tuning and save our TWAI CAN note",
		KnowledgeCollection: "romy-self-knowledge",
		AutoCleanup:         &noCleanup,
	})
	if err != nil {
		t.Fatalf("CoderChat failed: %v", err)
	}
	if len(resp.RecalledContext) == 0 {
		t.Fatalf("expected recalled KB context hits from romy-self-knowledge, got 0")
	}
	if !strings.Contains(seenSystem, "AllowedCPUs=8-15") {
		t.Fatalf("expected recalled KB content injected into system prompt, got:\n%s", seenSystem)
	}

	// Verify save_knowledge tool created the new esp32-canbus topic and ingested the doc
	docs, err := eng.Know().ListDocuments("esp32-canbus", 10)
	if err != nil {
		t.Fatalf("ListDocuments(esp32-canbus): %v", err)
	}
	if len(docs) != 1 || docs[0].Title != "TWAI Bitrate Notes" {
		t.Fatalf("expected saved KB document in esp32-canbus, got %+v", docs)
	}
}

func TestCoderChatMultiPipeArchitectModeStages(t *testing.T) {
	var seenSpecInCoder bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "mathstral:latest", "model": "mathstral:latest", "size": 4100000000},
					{"name": "devstral:latest", "model": "devstral:latest", "size": 14000000000},
				},
			})
		case "/api/chat":
			var body struct {
				Model    string `json:"model"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			joined := ""
			for _, m := range body.Messages {
				joined += m.Content + "\n"
			}
			reply := "Implemented cleanly."
			if strings.Contains(joined, "Extract a crisp technical specification") {
				reply = "1. REQUIREMENTS:\n- R1: Handle empty dependency graph cleanly.\n- R2: Detect cycles and raise ValueError."
			} else if strings.Contains(joined, "strict senior code auditor") {
				reply = "PASS"
			} else if strings.Contains(joined, "MANDATORY IMPLEMENTATION BLUEPRINT") && strings.Contains(joined, "MULTI-PIPE ARCHITECT ENGINEERING CHECKLIST") {
				seenSpecInCoder = true
				reply = "Here is the complete dependency planner:\n```python\ndef plan(graph):\n    return []\n```"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{"role": "assistant", "content": reply},
				"done":    true,
			})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":"0.6.0"}`))
		}
	}))
	defer srv.Close()

	s := newCoderTestService(t, srv.URL)
	noCleanup := false
	resp, err := s.CoderChat(context.Background(), CoderChatRequest{
		Prompt:        "Build a Python dependency planner with cycle detection",
		ArchitectMode: true,
		AutoCleanup:   &noCleanup,
	})
	if err != nil {
		t.Fatalf("Architect CoderChat failed: %v", err)
	}
	if !resp.ArchitectUsed {
		t.Fatalf("expected ArchitectUsed=true")
	}
	if len(resp.ArchitectStages) < 3 {
		t.Fatalf("expected at least 3 architect stages (polish, spec, synthesize), got %+v", resp.ArchitectStages)
	}
	if !seenSpecInCoder {
		t.Fatalf("expected Stage 2 spec checklist to be injected into Stage 3 heavy coder prompt")
	}
	foundAudit := false
	for _, st := range resp.ArchitectStages {
		if st.Stage == "audit" && st.OK {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("expected Stage 4 CUDA audit stage to pass, got %+v", resp.ArchitectStages)
	}
}

func TestComputePipeBonusHardwareAdaptive(t *testing.T) {
	// On an everyday 8 GB GPU: <=3B helpers prefer Vulkan iGPU, heavy 24B-32B stay on CPU.
	if computePipeBonus("VULKAN", "small", 8) <= computePipeBonus("CUDA", "small", 8) {
		t.Fatalf("expected <=3B small helpers to prefer Vulkan iGPU on 8 GB systems")
	}
	if computePipeBonus("CPU", "heavy-32b", 8) <= computePipeBonus("CUDA", "heavy-32b", 8) {
		t.Fatalf("expected heavy-32b to prefer CPU over 8 GB CUDA to prevent VRAM thrashing")
	}
	if computePipeBonus("CUDA", "fast-7b", 8) <= computePipeBonus("VULKAN", "fast-7b", 8) {
		t.Fatalf("expected fast-7b to prefer 8 GB CUDA over 2-CU Vulkan iGPU")
	}
	// On a 24 GB+ GPU: heavy 24B-32B automatically promote to CUDA.
	if computePipeBonus("CUDA", "heavy-32b", 24) <= computePipeBonus("CPU", "heavy-32b", 24) {
		t.Fatalf("expected heavy-32b to promote to CUDA when >=20 GiB VRAM is detected")
	}
}

func TestParseAuditDefectsBlocksRubberStampPass(t *testing.T) {
	// Empty response (e.g. thinking-only model output) must NEVER report passed!
	if passed, verified, _ := parseAuditDefects(""); passed || verified {
		t.Fatalf("expected empty audit response to be unverified/not passed, got passed=%v verified=%v", passed, verified)
	}

	// Even if a model writes VERDICT: PASS at the bottom (and uses Markdown bold),
	// any [MISSING] or [BUG] line must fail!
	report := "* **R1:** [OK] — add_use_flag implemented\n* **R2:** [MISSING] — package.mask is not handled in main()\n* **R3:** [BUG] — glob('env/*/') matches directories instead of *.conf files\n**VERDICT: PASS**"
	passed, verified, defects := parseAuditDefects(report)
	if passed || !verified || len(defects) != 2 {
		t.Fatalf("expected rubber-stamp PASS blocked with 2 defects, got passed=%v verified=%v defects=%v", passed, verified, defects)
	}

	clean := "R1: [OK] — add_use_flag implemented\nR2: [OK] — package.mask implemented\nVERDICT: PASS"
	passed2, verified2, defects2 := parseAuditDefects(clean)
	if !passed2 || !verified2 || len(defects2) != 0 {
		t.Fatalf("expected clean audit to pass, got passed=%v verified=%v defects=%v", passed2, verified2, defects2)
	}
}
