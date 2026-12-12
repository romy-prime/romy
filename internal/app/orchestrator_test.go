package app

import (
	"context"
	"path/filepath"
	"testing"

	"romy/internal/config"
)

func TestClassifyUserIntentRoutesImageCodeProofreadAndChat(t *testing.T) {
	cases := []struct {
		prompt string
		want   string
	}{
		{"Generate an image of a misty pine forest at dawn", "media.image.generate"},
		{"generate me a inmage of a small fishing boat out on a lake", "media.image.generate"},
		{"Draw me a cyberpunk cat wearing goggles", "media.image.generate"},
		{"Create a photo-realistic portrait of a lighthouse keeper", "media.image.generate"},
		{"How does image generation work in diffusion models?", "chat.general"},
		{"Write a Python script to resize an image folder", "code.assist"},
		{"Debug this Go compile error in my HTTP handler", "code.assist"},
		{"Please proofread this email for grammar and clarity", "text.proofread"},
		{"What are three good weekend hikes near Asheville?", "chat.general"},
	}
	for _, tc := range cases {
		got, _ := classifyUserIntent(tc.prompt)
		if got != tc.want {
			t.Errorf("classifyUserIntent(%q) = %q, want %q", tc.prompt, got, tc.want)
		}
	}

	parsed, ok := parseCoachIntentJSON("```json\n{\"intent\":\"image\",\"cleaned_prompt\":\"generate me an image of a small fishing boat\",\"image_prompt\":\"small wooden fishing boat on a calm lake\"}\n```")
	if !ok || parsed.Intent != "image" || parsed.ImagePrompt == "" || parsed.CleanedPrompt == "" {
		t.Fatalf("expected fenced JSON intent parse to succeed, got %+v ok=%v", parsed, ok)
	}
}

func TestElasticOverflowCoachSpillsToSecondaryPipeAndSchedulesDropOff(t *testing.T) {
	tmp := t.TempDir()
	svc, err := NewService(filepath.Join(tmp, "config.json"), filepath.Join(tmp, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Close(context.Background()) }()

	evals := []PipelineEvaluation{
		{
			Pipeline:  PipelineDefinition{ID: "chat.general"},
			Available: true,
			Recommended: &PipelineCandidate{
				BackendID:  "ollama-cuda",
				Model:      "qwen2.5:3b",
				ComputeTag: "CUDA",
				Suitable:   true,
			},
			Candidates: []PipelineCandidate{
				{BackendID: "ollama-cuda", Model: "qwen2.5:3b", ComputeTag: "CUDA", Suitable: true},
				{BackendID: "ollama-vulkan", Model: "qwen2.5:3b", ComputeTag: "Vulkan", Suitable: true},
				{BackendID: "ollama-cpu", Model: "qwen2.5:3b", ComputeTag: "CPU", Suitable: true},
			},
		},
	}

	// First slot acquires primary CUDA Coach (not overflow).
	b1, m1, ov1, rel1 := svc.acquireCoachSlot(context.Background(), evals)
	if b1 != "ollama-cuda" || m1 != "qwen2.5:3b" || ov1 {
		t.Fatalf("expected primary CUDA Coach, got backend=%s model=%s overflow=%v", b1, m1, ov1)
	}

	// While primary CUDA Coach is busy, second concurrent slot spills over to idle Vulkan iGPU Coach!
	b2, m2, ov2, rel2 := svc.acquireCoachSlot(context.Background(), evals)
	if b2 != "ollama-vulkan" || m2 != "qwen2.5:3b" || !ov2 {
		t.Fatalf("expected elastic overflow to Vulkan Coach, got backend=%s model=%s overflow=%v", b2, m2, ov2)
	}

	// Releasing overflow schedules the idle drop-off timer cleanly.
	rel2()
	svc.coachMu.Lock()
	timer, hasTimer := svc.coachOverflowTimers["ollama-vulkan"]
	if hasTimer && timer != nil {
		timer.Stop()
		delete(svc.coachOverflowTimers, "ollama-vulkan")
	}
	svc.coachMu.Unlock()
	if !hasTimer {
		t.Fatal("expected automatic idle drop-off timer to be scheduled for overflow Coach")
	}

	// Once primary releases, next request returns cleanly to primary CUDA Coach.
	rel1()
	b3, _, ov3, rel3 := svc.acquireCoachSlot(context.Background(), evals)
	rel3()
	if b3 != "ollama-cuda" || ov3 {
		t.Fatalf("expected return to idle primary CUDA Coach, got backend=%s overflow=%v", b3, ov3)
	}
}

func TestBuildUnavailableReasonPrefersMatchingManagedConnector(t *testing.T) {
	pipe := PipelineDefinition{ID: "media.image.generate", RequiredOperation: "media.generate"}
	unsuitable := []PipelineCandidate{
		{BackendID: "ollama-local", Ownership: "managed", Reason: `operation "media.generate" is not declared by connector "ollama"`},
		{BackendID: "comfyui-local", Ownership: "managed", Reason: "No models currently inventoried on this connector"},
	}
	got := buildUnavailableReason(pipe, 2, unsuitable)
	if got != "No models currently inventoried on this connector" {
		t.Fatalf("expected ComfyUI reason, got %q", got)
	}
}

func TestReassignManagedComfyPortUpdatesBackendAndRuntimeArgs(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = store.Update(func(c *config.Config) error {
		c.Backends = []config.Backend{
			{ID: "comfyui-local", Name: "ComfyUI", Provider: "comfyui", BaseURL: "http://127.0.0.1:8188", Enabled: true},
		}
		c.Runtime.Providers = []config.ProviderRuntime{
			{
				BackendID:  "comfyui-local",
				Management: "managed",
				Executable: "/usr/bin/python3",
				Args:       []string{"main.py", "--listen", "127.0.0.1", "--port", "8188"},
			},
		}
		return nil
	})
	svc := &Service{Config: store}
	if err := svc.reassignManagedComfyPort("comfyui-local", 8189); err != nil {
		t.Fatalf("reassignManagedComfyPort: %v", err)
	}
	snap := store.Snapshot()
	if snap.Backends[0].BaseURL != "http://127.0.0.1:8189" {
		t.Fatalf("expected updated BaseURL 8189, got %s", snap.Backends[0].BaseURL)
	}
	foundPort := false
	for i := 0; i+1 < len(snap.Runtime.Providers[0].Args); i++ {
		if snap.Runtime.Providers[0].Args[i] == "--port" && snap.Runtime.Providers[0].Args[i+1] == "8189" {
			foundPort = true
		}
	}
	if !foundPort {
		t.Fatalf("expected --port 8189 in runtime args, got %v", snap.Runtime.Providers[0].Args)
	}
}

func TestRepairKnownTechTyposAndProofreadGuard(t *testing.T) {
	gotPinout := repairKnownTechTypos("hey romy can you give me teh opinout for teh MSP3526 3.5 inch module")
	wantPinout := "hey romy can you give me the pinout for the MSP3526 3.5 inch module"
	if gotPinout != wantPinout {
		t.Fatalf("repairKnownTechTypos pinout = %q, want %q", gotPinout, wantPinout)
	}

	gotGentoo := repairKnownTechTypos("can you tell me teh correct way to add a use flag cahnge to getnoo-kernel")
	wantGentoo := "can you tell me the correct way to add a use flag change to gentoo-kernel"
	if gotGentoo != wantGentoo {
		t.Fatalf("repairKnownTechTypos gentoo = %q, want %q", gotGentoo, wantGentoo)
	}

	// Never corrupt real English words like "opinion" or "postage" or "merge".
	untouched := "Give me your opinion on postage and git merge"
	if got := repairKnownTechTypos(untouched); got != untouched {
		t.Fatalf("repairKnownTechTypos altered valid words: got %q, want %q", got, untouched)
	}

	// Typo-filled questions must NEVER trigger explicit proofread mode.
	if looksLikeExplicitProofreadRequest("hey romy can you give me teh opinout for teh MSP3526 3.5 inch module") {
		t.Fatal("typo-filled pinout question must not match explicit proofread request")
	}
	if !looksLikeExplicitProofreadRequest("Please proofread this email for grammar") {
		t.Fatal("explicit proofread request must match")
	}

	if got := sanitizeGrammarOutput("taht text is broken", "That text is broken."); got != "That text is broken." {
		t.Fatalf("sanitizeGrammarOutput valid fix = %q", got)
	}
	// Runaway multi-paragraph AI answer must be rejected cleanly.
	if got := sanitizeGrammarOutput("fix this line", "Sure!\n\nHere is a long essay explaining grammar rules."); got != "fix this line" {
		t.Fatalf("sanitizeGrammarOutput should reject multi-paragraph chatter, got %q", got)
	}
}
