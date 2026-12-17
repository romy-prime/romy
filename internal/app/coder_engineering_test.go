package app

import (
	"strings"
	"testing"
)

func TestExtractUnifiedDiff(t *testing.T) {
	patch := `diff --git a/planner.go b/planner.go
index 1234567..abcdef0 100644
--- a/planner.go
+++ b/planner.go
@@ -1 +1 @@
-old
+new
`
	for _, raw := range []string{
		patch,
		"\x60\x60\x60diff" + string(rune(10)) + patch + string(rune(10)) + "\x60\x60\x60",
		"<think>reasoning</think>" + patch,
	} {
		got := extractUnifiedDiff(raw)
		if !strings.Contains(got, "--- a/planner.go") || !strings.Contains(got, "+++ b/planner.go") {
			t.Fatalf("failed to extract unified diff from %q; got %q", raw, got)
		}
	}
	if got := extractUnifiedDiff("Here is the explanation, but no patch."); got != "" {
		t.Fatalf("expected empty patch, got %q", got)
	}
}

func TestBuildCoderEngineeringPromptContainsTaskAndFeedback(t *testing.T) {
	prompt := buildCoderEngineeringPrompt("package planner", "undefined: Plan", 2)
	for _, want := range []string{"topological installation order", "Only planner.go", "undefined: Plan", "attempt 2 of 3"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
}

func TestSummarizePatch(t *testing.T) {
	patch := "diff --git a/planner.go b/planner.go\n--- a/planner.go\n+++ b/planner.go\n@@ -1 +1 @@\n-old\n+new\n"
	got := summarizePatch(patch)
	if got != "planner.go: +1/-1 lines" {
		t.Fatalf("unexpected patch summary: %q", got)
	}
}
