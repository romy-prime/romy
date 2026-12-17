package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/coder"
	"romy/internal/connectors"
	"romy/internal/jobs"
	"romy/internal/memory"
)

func TestAgentProgressDoesNotOverwriteCancellation(t *testing.T) {
	manager, err := jobs.NewManager(filepath.Join(t.TempDir(), "jobs.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	job, err := manager.Create(jobs.Job{Type: "agent.run", Name: "test agent job"})
	if err != nil {
		t.Fatalf("Create job: %v", err)
	}
	if err := manager.Update(job.ID, func(current *jobs.Job) {
		current.Status = "running"
	}); err != nil {
		t.Fatalf("mark running: %v", err)
	}

	service := &Service{Jobs: manager}
	service.updateAgentJobProgress(job.ID, 35, "ACT: running workspace tools")
	got, ok := manager.Get(job.ID)
	if !ok || got.Progress != 35 || got.Message != "ACT: running workspace tools" {
		t.Fatalf("progress update not persisted: %+v", got)
	}

	if err := manager.Update(job.ID, func(current *jobs.Job) {
		current.Status = "cancelling"
		current.Message = "Cancellation requested"
	}); err != nil {
		t.Fatalf("mark cancelling: %v", err)
	}
	service.updateAgentJobProgress(job.ID, 70, "VERIFY: this update must be ignored")
	got, ok = manager.Get(job.ID)
	if !ok || got.Status != "cancelling" || got.Progress != 35 || got.Message != "Cancellation requested" {
		t.Fatalf("progress update overwrote cancellation state: %+v", got)
	}
}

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

func TestCoderWorkEvidenceRequiresExecutedTools(t *testing.T) {
	status, _ := coderWorkEvidence(CoderChatResponse{})
	if status != AgentWorkResponseOnly {
		t.Fatalf("empty tool report status = %q, want response_only", status)
	}

	inspected := CoderChatResponse{
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "read_file", Args: "README.md", Summary: "Read 200 bytes", OK: true},
		}},
	}
	status, _ = coderWorkEvidence(inspected)
	if status != AgentWorkPartial {
		t.Fatalf("inspection-only status = %q, want partial", status)
	}

	changedWithoutTest := CoderChatResponse{
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "write_file", Args: "agent.go", Summary: "Wrote 100 bytes", OK: true},
		}},
	}
	status, _ = coderWorkEvidence(changedWithoutTest)
	if status != AgentWorkPartial {
		t.Fatalf("unverified edit status = %q, want partial", status)
	}

	changedAndTested := CoderChatResponse{
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "write_file", Args: "agent.go", Summary: "Wrote 100 bytes", OK: true},
			{Tool: "run_command", Args: "go test ./...", Summary: "Exit 0", OK: true},
		}},
	}
	status, _ = coderWorkEvidence(changedAndTested)
	if status != AgentWorkVerified {
		t.Fatalf("tested edit status = %q, want verified", status)
	}

	failedTest := CoderChatResponse{
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "write_file", Args: "agent.go", Summary: "Wrote 100 bytes", OK: true},
			{Tool: "run_command", Args: "go test ./...", Summary: "Exit 1", OK: false},
		}},
	}
	status, _ = coderWorkEvidence(failedTest)
	if status != AgentWorkPartial {
		t.Fatalf("failed test status = %q, want partial", status)
	}

	staleTest := CoderChatResponse{
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "write_file", Args: "agent.go", Summary: "Wrote first version", OK: true},
			{Tool: "run_command", Args: "go test ./...", Summary: "Exit 0", OK: true},
			{Tool: "write_file", Args: "agent.go", Summary: "Wrote second version", OK: true},
		}},
	}
	status, _ = coderWorkEvidence(staleTest)
	if status != AgentWorkPartial {
		t.Fatalf("stale test result status = %q, want partial", status)
	}
}

func TestAgentCodeTaskFollowUpUsesRecentUserCodingGoal(t *testing.T) {
	history := []connectors.ChatMessage{
		{Role: "user", Content: "Please fix the Romy agent in internal/app/agent.go and run the Go tests."},
		{Role: "assistant", Content: "I inspected the agent."},
	}
	if !looksLikeAgentCodeTask("fix it", history) {
		t.Fatal("short follow-up should inherit the recent explicit coding goal")
	}
	if looksLikeAgentCodeTask("what is a CPU?", history) {
		t.Fatal("unrelated question must not inherit a previous coding goal")
	}
	if looksLikeAgentCodeTask("fix it", []connectors.ChatMessage{
		{Role: "assistant", Content: "Please edit the source code."},
	}) {
		t.Fatal("assistant text alone must not establish coding intent")
	}
}

func TestCoderWorkEvidenceDoesNotCountPendingApprovalAsExecution(t *testing.T) {
	response := CoderChatResponse{
		PendingApprovals: []coder.PendingApproval{{ID: "approval-1", Status: "pending"}},
		Message: coder.ChatMessage{ToolEvents: []coder.ToolEvent{
			{Tool: "read_file", Args: "README.md", Summary: "Read 200 bytes", OK: true},
		}},
	}
	status, detail := coderWorkEvidence(response)
	if status != AgentWorkPartial {
		t.Fatalf("pending approval status = %q, want partial", status)
	}
	if !strings.Contains(detail, "waiting for explicit approval") {
		t.Fatalf("pending approval detail does not disclose approval requirement: %q", detail)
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
