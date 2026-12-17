package app

import (
	"testing"

	"romy/internal/advisor"
	"romy/internal/hardware"
)

func TestEvaluatePythonQualityBenchmark(t *testing.T) {
	// 1. Clean fenced solution (with <think> block like deepseek-r1) should score 100/100 (5/5).
	good := `<think>Let's sort intervals by start and merge touching or overlapping ones.</think>
` + "```python" + `
def merge_intervals(intervals: list[list[int]]) -> list[list[int]]:
    if not intervals:
        return []
    intervals.sort(key=lambda x: x[0])
    merged = [intervals[0]]
    for start, end in intervals[1:]:
        if start <= merged[-1][1]:
            merged[-1][1] = max(merged[-1][1], end)
        else:
            merged.append([start, end])
    return merged
` + "```"

	score, passed, total, _, errMsg := evaluatePythonQualityBenchmark(good)
	if passed != 5 || total != 5 || score != 100 || errMsg != "" {
		t.Fatalf("expected clean solution 100/100 (5/5), got score=%d passed=%d/%d err=%q", score, passed, total, errMsg)
	}

	// 2. Buggy solution (doesn't sort, fails unsorted & touching cases) must score < 80 and fail passed >= 4.
	buggy := "```python\ndef merge_intervals(intervals):\n    return intervals\n```"
	bScore, bPassed, bTotal, _, _ := evaluatePythonQualityBenchmark(buggy)
	if bTotal != 5 || bPassed >= 4 || bScore >= 80 {
		t.Fatalf("expected buggy solution to fail usability (<4/5, <80), got score=%d passed=%d/%d", bScore, bPassed, bTotal)
	}

	// 3. Missing function definition must score 0.
	nonCode := "Sure! To merge intervals you just sort them and combine overlaps."
	nScore, nPassed, _, _, nErr := evaluatePythonQualityBenchmark(nonCode)
	if nScore != 0 || nPassed != 0 || nErr == "" {
		t.Fatalf("expected non-code to score 0 with error, got score=%d passed=%d err=%q", nScore, nPassed, nErr)
	}
}

func TestQualityFirstModelAndPipeRanking(t *testing.T) {
	tier32, q32 := classifyModelTier("qwen2.5-coder:32b")
	tier7, q7 := classifyModelTier("qwen2.5-coder:7b")
	tierSmall, qSmall := classifyModelTier("qwen2.5-coder:1.5b")
	_, qCodeLlama := classifyModelTier("codellama:latest")

	if tier32 != "heavy-32b" || tier7 != "fast-7b" || tierSmall != "small" {
		t.Fatalf("unexpected tiers: 32b=%s 7b=%s 1.5b=%s", tier32, tier7, tierSmall)
	}

	// 32B on CPU must outrank 7B on CUDA, 1.5B on CUDA, and codellama on CUDA (quality > speed).
	score32CPU := q32 + computePipeBonus("CPU", tier32, 8)
	score7CUDA := q7 + computePipeBonus("CUDA", tier7, 8)
	scoreSmallCUDA := qSmall + computePipeBonus("CUDA", tierSmall, 8)
	scoreLlamaCUDA := qCodeLlama + computePipeBonus("CUDA", "fast-7b", 8)

	if !(score32CPU > score7CUDA && score7CUDA > scoreSmallCUDA && score7CUDA > scoreLlamaCUDA) {
		t.Fatalf("expected quality-first order 32b(CPU)=%d > 7b(CUDA)=%d > 1.5b(CUDA)=%d & codellama(CUDA)=%d",
			score32CPU, score7CUDA, scoreSmallCUDA, scoreLlamaCUDA)
	}
}

func TestTotalCUDAVRAMBytesSumsMultipleNVIDIADevices(t *testing.T) {
	const gib = uint64(1024 * 1024 * 1024)
	devices := []hardware.Device{
		{Vendor: "NVIDIA", RuntimeName: "GeForce RTX 3090", VRAMTotalBytes: 24 * gib},
		{Vendor: "NVIDIA", RuntimeName: "GeForce RTX 3090", VRAMTotalBytes: 24 * gib},
		{Vendor: "AMD", RuntimeName: "Integrated GPU", VRAMTotalBytes: 16 * gib},
	}
	if got, want := totalCUDAVRAMBytes(devices), uint64(48*gib); got != want {
		t.Fatalf("totalCUDAVRAMBytes() = %d, want %d", got, want)
	}
}

func TestTotalDedicatedVRAMBytesSumsOnlyDedicatedDevices(t *testing.T) {
	const gib = uint64(1024 * 1024 * 1024)
	pipes := []advisor.DetectedComputePipe{
		{ComputeClass: "cuda", MemoryBasis: "dedicated_vram", VRAMTotalBytes: 24 * gib},
		{ComputeClass: "cuda", MemoryBasis: "dedicated_vram", VRAMTotalBytes: 24 * gib},
		{ComputeClass: "vulkan", MemoryBasis: "shared_system_ram", VRAMTotalBytes: 0},
		{ComputeClass: "cpu", MemoryBasis: "system_ram", VRAMTotalBytes: 64 * gib},
	}
	if got, want := totalDedicatedVRAMBytes(pipes), uint64(48*gib); got != want {
		t.Fatalf("totalDedicatedVRAMBytes() = %d, want %d", got, want)
	}
}

func TestDual3090CanPromote70BModelToCUDAWhenCombinedVRAMFits(t *testing.T) {
	tier, quality := classifyModelTier("llama3.3:70b")
	if tier != "heavy-70b" {
		t.Fatalf("70B tier = %q, want heavy-70b", tier)
	}
	scoreCUDA := quality + computePipeBonus("CUDA", tier, 48)
	scoreCPU := quality + computePipeBonus("CPU", tier, 48)
	if scoreCUDA <= scoreCPU {
		t.Fatalf("with 48 GiB combined CUDA VRAM, CUDA score %d should exceed CPU score %d", scoreCUDA, scoreCPU)
	}
}

func TestSanitizePromptRewriteOutput(t *testing.T) {
	raw := "can u fix teh auth bug in internal/httpapi/coder.go"
	withThink := `<think>clean typos and preserve path</think>Rewritten prompt: "Please fix the authentication bug in internal/httpapi/coder.go."`
	got := sanitizePromptRewriteOutput(raw, withThink)
	want := "Please fix the authentication bug in internal/httpapi/coder.go."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if emptyFallback := sanitizePromptRewriteOutput(raw, "   "); emptyFallback != raw {
		t.Fatalf("expected fallback to original on empty output, got %q", emptyFallback)
	}
}
