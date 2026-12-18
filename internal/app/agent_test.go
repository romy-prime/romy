package app

import (
	"context"
	"strings"

	"romy/internal/memory"
	"testing"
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

func TestFirstNonEmptyReturnsFirstTrimmedValue(t *testing.T) {
	if got := firstNonEmpty("", "  ", " source "); got != "source" {
		t.Fatalf("firstNonEmpty() = %q, want %q", got, "source")
	}
}

func TestFirstNonEmptyReturnsEmptyWhenNoValueExists(t *testing.T) {
	if got := firstNonEmpty("", "  "); got != "" {
		t.Fatalf("firstNonEmpty() = %q, want empty string", got)
	}
}

func TestValidateResearchCitationsRequiresKnownEvidence(t *testing.T) {
	evidence := []memory.KnowledgeSearchHit{
		{Title: "Kernel documentation", SourceRef: "https://docs.kernel.org/"},
		{Title: "llama.cpp documentation", Citation: "https://github.com/ggml-org/llama.cpp"},
	}
	valid := "RADV support is documented [1], while the project notes Vulkan support [2]."
	if err := validateResearchCitations(valid, evidence); err != nil {
		t.Fatalf("valid evidence citations rejected: %v", err)
	}
	for _, output := range []string{
		"An uncited conclusion.",
		"Fabricated source [3].",
		"Malformed multi-source citation [1,4].",
	} {
		if err := validateResearchCitations(output, evidence); err == nil {
			t.Errorf("validateResearchCitations(%q) accepted unsupported citations", output)
		}
	}
}

func TestValidateResearchCitationsRequiresSourceReferences(t *testing.T) {
	evidence := []memory.KnowledgeSearchHit{{Title: "Unreferenced passage", Excerpt: "text"}}
	if err := validateResearchCitations("Finding [1].", evidence); err == nil {
		t.Fatal("expected evidence without a source reference to be rejected")
	}
}

func TestResearchCrawlsVerifiedRequiresEverySuccessfulAudit(t *testing.T) {
	valid := []ResearchCrawlReport{
		{JobID: "a", Status: "succeeded", AuditAvailable: true, Fetched: 2, Ingested: 2},
		{JobID: "b", Status: "succeeded", AuditAvailable: true, Fetched: 1, Unchanged: 1},
	}
	if !researchCrawlsVerified(valid, 2) {
		t.Fatal("complete successful crawl audits were rejected")
	}
	if researchCrawlsVerified(valid[:1], 2) {
		t.Fatal("missing crawl result was accepted")
	}
	failed := append([]ResearchCrawlReport(nil), valid...)
	failed[1].Status = "failed"
	if researchCrawlsVerified(failed, 2) {
		t.Fatal("failed source crawl was accepted")
	}
	missingAudit := append([]ResearchCrawlReport(nil), valid...)
	missingAudit[0].AuditAvailable = false
	if researchCrawlsVerified(missingAudit, 2) {
		t.Fatal("crawl without its progress audit was accepted")
	}
}

func TestResearchCrawlsUsableKeepsAuditedPartialResults(t *testing.T) {
	crawls := []ResearchCrawlReport{
		{JobID: "ok", Status: "succeeded", AuditAvailable: true, Fetched: 2, Ingested: 2},
		{JobID: "failed", Status: "failed", AuditAvailable: true, Fetched: 1, Ingested: 1},
		{JobID: "cancelled", Status: "cancelled"},
	}
	usable, terminal := researchCrawlsUsable(crawls, 3)
	if !terminal || usable != 1 {
		t.Fatalf("researchCrawlsUsable() = (%d, %v), want (1, true)", usable, true)
	}
}

func TestResearchCrawlsUsableRejectsNoSuccessAndUnfinishedJobs(t *testing.T) {
	failed := []ResearchCrawlReport{
		{JobID: "a", Status: "failed", AuditAvailable: true},
		{JobID: "b", Status: "cancelled"},
	}
	usable, terminal := researchCrawlsUsable(failed, 2)
	if !terminal || usable != 0 {
		t.Fatalf("failed-only summary = (%d, %v), want (0, true)", usable, true)
	}
	unfinished := []ResearchCrawlReport{
		{JobID: "a", Status: "succeeded", AuditAvailable: true},
		{JobID: "b", Status: "running", AuditAvailable: true},
	}
	usable, terminal = researchCrawlsUsable(unfinished, 2)
	if terminal || usable != 1 {
		t.Fatalf("unfinished summary = (%d, %v), want (1, false)", usable, false)
	}
}
