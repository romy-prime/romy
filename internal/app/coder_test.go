package app

import (
	"testing"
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

func TestEvaluateDependencyPlannerBenchmark(t *testing.T) {
	// A correct deterministic Kahn topological sort must pass all nine behavioral checks.
	good := "\`\`\`python\n" +
		"def plan_dependencies(graph):\n" +
		"    nodes = set(graph)\n" +
		"    indegree = {node: 0 for node in nodes}\n" +
		"    dependents = {node: [] for node in nodes}\n" +
		"    for node, deps in graph.items():\n" +
		"        for dep in set(deps):\n" +
		"            if dep not in nodes:\n" +
		"                raise ValueError(f'unknown dependency: {dep}')\n" +
		"            indegree[node] += 1\n" +
		"            dependents[dep].append(node)\n" +
		"    ready = sorted(node for node, degree in indegree.items() if degree == 0)\n" +
		"    result = []\n" +
		"    while ready:\n" +
		"        node = ready.pop(0)\n" +
		"        result.append(node)\n" +
		"        for child in sorted(dependents[node]):\n" +
		"            indegree[child] -= 1\n" +
		"            if indegree[child] == 0:\n" +
		"                ready.append(child)\n" +
		"                ready.sort()\n" +
		"    if len(result) != len(nodes):\n" +
		"        raise ValueError('dependency cycle')\n" +
		"    return result\n\`\`\`"
	score, passed, total, _, errMsg := evaluateDependencyPlannerBenchmark(good)
	if passed != 9 || total != 9 || score != 100 || errMsg != "" {
		t.Fatalf("expected dependency planner 100/100 (9/9), got score=%d passed=%d/%d err=%q", score, passed, total, errMsg)
	}

	// A syntactically valid but semantically wrong implementation must fail the behavioral tests.
	buggy := "\`\`\`python\ndef plan_dependencies(graph):\n    return sorted(graph)\n\`\`\`"
	bScore, bPassed, bTotal, _, _ := evaluateDependencyPlannerBenchmark(buggy)
	if bTotal != 9 || bPassed >= 7 || bScore >= 82 {
		t.Fatalf("expected incorrect planner to fail qualification, got score=%d passed=%d/%d", bScore, bPassed, bTotal)
	}

	nonCode := "A dependency planner should use topological sorting and detect cycles."
	nScore, nPassed, _, _, nErr := evaluateDependencyPlannerBenchmark(nonCode)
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
