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

func TestAgentWorkVerifiedRequiresExecutionEvidence(t *testing.T) {
	verified := []string{AgentWorkVerified, AgentWorkVerifiedWithWarnings}
	for _, status := range verified {
		if !agentWorkVerified(AgentRunResult{WorkStatus: status}) {
			t.Errorf("agentWorkVerified(%q) = false, want true", status)
		}
	}

	unverified := []string{
		AgentWorkNotPerformed,
		AgentWorkResponseOnly,
		AgentWorkInProgress,
		AgentWorkPartial,
		"",
	}
	for _, status := range unverified {
		if agentWorkVerified(AgentRunResult{WorkStatus: status}) {
			t.Errorf("agentWorkVerified(%q) = true, want false", status)
		}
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
