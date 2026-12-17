package memory

import (
	"strings"
	"testing"
	"time"
)

func TestDeterministicExtractProposalKeepsResearchTentative(t *testing.T) {
	artifact := "Research topic: SQLite FTS5\nSource: https://sqlite.org/fts5.html\nEvidence and synthesis: tokenizer behavior and query syntax."
	proposal := deterministicExtractProposal([]TransientTurn{{
		SessionID: "agent-research-test",
		Role:      "research",
		Content:   artifact,
		Timestamp: time.Now().UTC(),
	}})

	if len(proposal.Candidates) != 1 {
		t.Fatalf("expected one research candidate, got %d", len(proposal.Candidates))
	}
	candidate := proposal.Candidates[0]
	if candidate.Action != "tentative" {
		t.Fatalf("research candidate action = %q, want tentative", candidate.Action)
	}
	if candidate.Kind != KindKnowledge {
		t.Fatalf("research candidate kind = %q, want %q", candidate.Kind, KindKnowledge)
	}
	if candidate.PromoteKnowledge {
		t.Fatal("research candidate must not auto-promote into Know")
	}
	if candidate.Confidence >= 0.72 {
		t.Fatalf("research candidate confidence = %.2f, want below review threshold", candidate.Confidence)
	}
	if !strings.Contains(candidate.Content, "https://sqlite.org/fts5.html") {
		t.Fatal("research source reference was not retained in the learning candidate")
	}
}
