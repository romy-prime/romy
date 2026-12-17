package app

import (
	"context"
	"strings"
	"testing"\n\t"romy/internal/memory"
)

func TestRunAgentRejectsInvalidGoalBeforeServiceAccess(t *testing.T) {
	var service *Service
	if _, err := service.RunAgent(context.Background(), AgentRunRequest{}); err == nil {
		t.Fatal("expected empty goal to be rejected")
	}
	if _, err := service.RunAgent(context.Background(), AgentRunRequest{Goal: strings.Repeat("x", 4001)}); err == nil {
		t.Fatal("expected oversized goal to be rejected")
	}
}

func TestFormatAgentEvidencePreservesKnowledgeCitations(t *testing.T) {
	got := formatAgentEvidence(nil, []memory.KnowledgeSearchHit{{
		Title: "Kernel documentation",
		Excerpt: "Namespaces isolate process views.",
		Citation: "https://docs.kernel.org/",
		SourceRef: "https://docs.kernel.org/",
	}})
	for _, want := range []string{"Kernel documentation", "Namespaces isolate process views.", "https://docs.kernel.org/"} {
		if !strings.Contains(got, want) {
			t.Fatalf("evidence omitted %q: %s", want, got)
		}
	}
}

func TestFormatAgentEvidenceReportsEmptyContext(t *testing.T) {
	got := formatAgentEvidence(nil, nil)
	if !strings.Contains(got, "No prior evidence was found") {
		t.Fatalf("unexpected empty evidence message: %q", got)
	}
}
