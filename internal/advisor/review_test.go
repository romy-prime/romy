package advisor

import (
	"testing"

	"romy/internal/hardware"
)

func TestEstimateOllamaModelWeightAndPreDownloadGate(t *testing.T) {
	// ZN2-like profile: 64 GiB RAM + 8 GiB CUDA GPU + iGPU (~33 GiB max usable pipe).
	hw := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "AMD Ryzen 9 9950X", LogicalCPUs: 32},
		Memory: hardware.Memory{TotalBytes: 64 * giB, AvailableBytes: 54 * giB},
		GPUs: []hardware.Device{
			{ID: "0000:01:00.0", Vendor: "NVIDIA", Role: "gpu", RuntimeName: "NVIDIA GeForce RTX 4060", VRAMTotalBytes: 8 * giB, VRAMFreeBytes: 7500 * miB},
			{ID: "0000:10:00.0", Vendor: "AMD", Role: "igpu", RuntimeName: "AMD Radeon Graphics"},
		},
	}
	profile := BuildHardwareProfile(hw)

	// mistral-large is 123B (~69 GiB) — must be gated RED BEFORE downloading!
	mlBytes, mlParam := EstimateOllamaModelWeight("mistral-large", "Mistral Large 123b flagship model")
	if mlBytes < 60*giB || mlParam != "123B" {
		t.Fatalf("expected mistral-large >= 60 GiB (123B), got %d bytes (%s)", mlBytes, mlParam)
	}
	mlItem := SynthesizeOllamaCatalogItem("mistral-large", mlBytes)
	mlFit := EvaluateCatalogItem(mlItem, profile, map[string]bool{}, map[string]bool{"ollama": true})
	if mlFit.Selectable || mlFit.TierColor != "red" {
		t.Fatalf("expected mistral-large to be RED / non-selectable before download, got selectable=%v color=%s reason=%s", mlFit.Selectable, mlFit.TierColor, mlFit.Reason)
	}

	// dolphin3 (~8B / ~4.9 GiB) — must be GREEN/selectable!
	d3Bytes, _ := EstimateOllamaModelWeight("dolphin3", "Dolphin 3.0 Llama 3.1 8b")
	d3Item := SynthesizeOllamaCatalogItem("dolphin3", d3Bytes)
	d3Fit := EvaluateCatalogItem(d3Item, profile, map[string]bool{}, map[string]bool{"ollama": true})
	if !d3Fit.Selectable || d3Fit.TierColor == "red" {
		t.Fatalf("expected dolphin3 to be runnable, got selectable=%v color=%s reason=%s", d3Fit.Selectable, d3Fit.TierColor, d3Fit.Reason)
	}

	// MoE 8x22b tag detection.
	moeBytes, moeParam := EstimateOllamaModelWeight("mixtral:8x22b", "")
	if moeBytes < 70*giB || moeParam != "8X22B" {
		t.Fatalf("expected mixtral:8x22b >= 70 GiB, got %d (%s)", moeBytes, moeParam)
	}
}

func TestBuildModelStoreReviewDetectsOverlapsAndWorkflowFit(t *testing.T) {
	hw := hardware.Report{
		OS:     "linux",
		CPU:    hardware.CPU{Architecture: "amd64", Model: "AMD Ryzen 9 9950X", LogicalCPUs: 32},
		Memory: hardware.Memory{TotalBytes: 64 * giB, AvailableBytes: 54 * giB},
		GPUs: []hardware.Device{
			{ID: "0000:01:00.0", Vendor: "NVIDIA", Role: "gpu", RuntimeName: "NVIDIA GeForce RTX 4060", VRAMTotalBytes: 8 * giB, VRAMFreeBytes: 7500 * miB},
		},
	}
	profile := BuildHardwareProfile(hw)
	installed := map[string]bool{
		"qwen2.5:3b":                              true,
		"qwen2.5:1.5b":                            true,
		"qwen2.5-coder:7b":                        true,
		"v1-5-pruned-emaonly-fp16.safetensors":    true,
		"sd_xl_base_1.0.safetensors":              true,
		"comfyui":                                 true,
		"llama3.3:70b":                            true, // oversized incompatible!
	}
	catalog := EvaluateCatalog(profile, installed, map[string]bool{"ollama": true, "comfyui": true})
	assignments := map[string]string{
		"coach.advise": "qwen2.5:3b",
	}

	review := BuildModelStoreReview(profile, catalog, assignments)
	if review.InstalledCount < 6 {
		t.Fatalf("expected >= 6 installed items reviewed, got %d", review.InstalledCount)
	}
	if review.PotentialSavingsBytes == 0 || len(review.Overlaps) < 3 {
		t.Fatalf("expected incompatible + coach overlap + SD1.5/SDXL overlap, got %d overlaps savings=%d", len(review.Overlaps), review.PotentialSavingsBytes)
	}

	// Verify active Coach assignment (qwen2.5:3b) is protected and kept, while qwen2.5:1.5b is trim_candidate.
	foundCoachKeep := false
	foundCoachTrim := false
	foundIncomp := false
	for _, it := range review.Items {
		switch it.InstallRef {
		case "qwen2.5:3b":
			if it.Verdict == "keep" && !it.CanUninstall {
				foundCoachKeep = true
			}
		case "qwen2.5:1.5b":
			if it.Verdict == "trim_candidate" && it.CanUninstall {
				foundCoachTrim = true
			}
		case "llama3.3:70b":
			if it.Verdict == "incompatible" {
				foundIncomp = true
			}
		}
	}
	if !foundCoachKeep || !foundCoachTrim || !foundIncomp {
		t.Fatalf("unexpected verdicts: coachKeep=%v coachTrim=%v incomp=%v items=%+v", foundCoachKeep, foundCoachTrim, foundIncomp, review.Items)
	}
}
