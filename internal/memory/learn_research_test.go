package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"romy/internal/config"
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

func TestResearchArtifactFlowsIntoDurableReviewQueue(t *testing.T) {
	root := t.TempDir()
	policy := config.DefaultMemoryTierSettings()
	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "knowledge"),
		DeepDir:      filepath.Join(root, "deep"),
		Policy:       policy,
	})
	if err != nil {
		t.Fatalf("OpenEngine: %v", err)
	}
	defer eng.Close()

	artifact := "Evidence reviewed:\n[1] SQLite FTS5\nSource: https://sqlite.org/fts5.html\nTokenizer behavior and query syntax.\nResearch synthesis: SQLite FTS5 supports configurable tokenizers."
	report, err := eng.ConsolidateNow(context.Background(), "agent-research-integration", []TransientTurn{{
		SessionID: "agent-research-integration",
		Role:      "research",
		Content:   artifact,
		Timestamp: time.Now().UTC(),
	}})
	if err != nil {
		t.Fatalf("ConsolidateNow: %v", err)
	}
	if len(report.Errors) != 0 {
		t.Fatalf("unexpected consolidation errors: %v", report.Errors)
	}
	if report.PendingReview != 1 {
		t.Fatalf("pending review count = %d, want 1", report.PendingReview)
	}

	jobs, err := eng.ListCurationQueue(QueueNeedsReview, 10)
	if err != nil {
		t.Fatalf("ListCurationQueue: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("review queue length = %d, want 1", len(jobs))
	}
	if !strings.Contains(jobs[0].ProposedJSON, "https://sqlite.org/fts5.html") {
		t.Fatal("durable review candidate lost its original source reference")
	}
	if !strings.Contains(jobs[0].ProposedJSON, "SQLite FTS5") {
		t.Fatal("durable review candidate lost its research topic")
	}
}
