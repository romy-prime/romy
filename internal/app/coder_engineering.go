package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"romy/internal/coderbench"
	"romy/internal/connectors"
)

type CoderEngineeringResult struct {
	BackendID string `json:"backend_id"`
	Model string `json:"model"`
	ComputeTag string `json:"compute_tag,omitempty"`
	Passed bool `json:"passed"`
	Score int `json:"score"`
	Attempts int `json:"attempts"`
	LatencyMS int64 `json:"latency_ms"`
	TestOutput string `json:"test_output,omitempty"`
	PatchSummary string `json:"patch_summary,omitempty"`
	Error string `json:"error,omitempty"`
	TestedAt string `json:"tested_at"`
}

func (s *Service) engineeringResultsPath() string {
	if strings.TrimSpace(s.stateDir) == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "coder-engineering-results.json")
}

func (s *Service) LoadCoderEngineeringResults() []CoderEngineeringResult {
	path := s.engineeringResultsPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var results []CoderEngineeringResult
	if json.Unmarshal(raw, &results) != nil {
		return nil
	}
	return results
}

func (s *Service) saveCoderEngineeringResults(results []CoderEngineeringResult) {
	path := s.engineeringResultsPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// RunCoderEngineeringBenchmark gives each selected model a fresh, disposable Go
// repository containing a deliberately broken dependency planner and immutable tests.
// The model must inspect the source, return a patch, apply it, run the tests, and
// repair its own failures. Only planner.go is writable; fixture tests are protected.
func (s *Service) RunCoderEngineeringBenchmark(ctx context.Context, mode string) ([]CoderEngineeringResult, error) {
	pools := s.CoderPools(ctx)
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "quick"
	}
	var targets []PipelineCandidate
	seen := make(map[string]bool)
	for _, candidate := range pools.Candidates {
		if !candidate.Suitable || strings.TrimSpace(candidate.Model) == "" {
			continue
		}
		key := candidate.BackendID + "::" + candidate.Model
		if seen[key] {
			continue
		}
		seen[key] = true
		targets = append(targets, candidate)
		if mode != "all" && len(targets) >= 3 {
			break
		}
		if mode == "all" && len(targets) >= 12 {
			break
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no suitable coding models are available in the current connection pools")
	}

	results := make([]CoderEngineeringResult, 0, len(targets))
	for _, candidate := range targets {
		if ctx.Err() != nil {
			break
		}
		result := s.runOneCoderEngineeringBenchmark(ctx, candidate)
		results = append(results, result)
	}
	s.saveCoderEngineeringResults(results)
	return results, nil
}

func (s *Service) runOneCoderEngineeringBenchmark(ctx context.Context, candidate PipelineCandidate) CoderEngineeringResult {
	start := time.Now()
	result := CoderEngineeringResult{
		BackendID: candidate.BackendID,
		Model: candidate.Model,
		ComputeTag: candidate.ComputeTag,
		TestedAt: time.Now().UTC().Format(time.RFC3339),
	}
	workspace, err := coderbench.Create()
	if err != nil {
		result.Error = "create disposable repository: " + err.Error()
		return result
	}
	defer workspace.Close()

	baseline := workspace.RunTests(ctx)
	if baseline.OK {
		result.Error = "benchmark fixture invalid: baseline tests unexpectedly passed"
		return result
	}

	maxTokens := 4096
	temperature := 0.0
	lastFeedback := baseline.Output
	for attempt := 1; attempt <= 3; attempt++ {
		if ctx.Err() != nil {
			result.Error = ctx.Err().Error()
			break
		}
		source, readErr := workspace.Source()
		if readErr != nil {
			result.Error = "read fixture source: " + readErr.Error()
			break
		}
		prompt := buildCoderEngineeringPrompt(source, lastFeedback, attempt)
		callCtx, cancel := context.WithTimeout(ctx, 240*time.Second)
		response, callErr := s.GenerateChat(callCtx, candidate.BackendID, connectors.ChatRequest{
			Model: candidate.Model,
			MaxTokens: &maxTokens,
			Temperature: &temperature,
			Messages: []connectors.ChatMessage{{Role: "user", Content: prompt}},
		})
		cancel()
		result.Attempts = attempt
		if callErr != nil {
			result.Error = "model request failed: " + callErr.Error()
			break
		}
		patch := extractUnifiedDiff(response.Message.Content)
		if patch == "" {
			lastFeedback = "Your previous response did not contain a unified diff. Return a complete git-style unified diff only, with planner.go as the only changed file."
			result.Error = "model did not return a unified diff"
			continue
		}
		if applyErr := workspace.ApplyPatch(ctx, patch); applyErr != nil {
			lastFeedback = "The patch was rejected and was not applied: " + applyErr.Error() + ". Return a corrected unified diff for planner.go only."
			result.Error = applyErr.Error()
			continue
		}
		testResult := workspace.RunTests(ctx)
		result.TestOutput = testResult.Output
		result.PatchSummary = summarizePatch(patch)
		if testResult.OK {
			result.Passed = true
			result.Score = 100 - (attempt-1)*10
			result.Error = ""
			break
		}
		result.Error = "tests failed after patch"
		lastFeedback = "Your patch was applied, but the protected tests still fail. Test output follows:\n" + testResult.Output + "\nInspect the current implementation and return a corrective unified diff for planner.go only."
	}
	result.LatencyMS = time.Since(start).Milliseconds()
	if !result.Passed {
		result.Score = 0
	}
	return result
}

func buildCoderEngineeringPrompt(source, feedback string, attempt int) string {
	return fmt.Sprintf("You are fixing a real Go repository task for Romy. This is attempt %d of 3.\n\n"+
		"Task: implement Plan(graph map[string][]string) ([]string, error) in planner.go. "+
		"The graph maps each package to its direct dependencies. Return a deterministic topological installation order, with dependencies before dependents. "+
		"When multiple packages are ready, choose the lexicographically smallest. Duplicate dependency edges count once. "+
		"Return an error for unknown dependencies and cycles. Do not mutate the input.\n\n"+
		"Only planner.go may be changed. The tests are protected. Return a complete git-style unified diff (git diff format) and no prose.\n\n"+
		"Current planner.go:\n%s\n\nBaseline or previous test feedback:\n%s", attempt, source, feedback)
}

var engineeringFenceRE = regexp.MustCompile("(?s)\\x60\\x60\\x60(?:diff|patch)?[ \\t]*\\n(.*?)\\n\\x60\\x60\\x60")

func extractUnifiedDiff(raw string) string {
	clean := strings.TrimSpace(thinkTagRe.ReplaceAllString(raw, ""))
	if match := engineeringFenceRE.FindStringSubmatch(clean); len(match) > 1 {
		clean = strings.TrimSpace(match[1])
	}
	idx := strings.Index(clean, "diff --git ")
	if idx >= 0 {
		clean = clean[idx:]
	}
	if !strings.Contains(clean, "--- a/planner.go") || !strings.Contains(clean, "+++ b/planner.go") {
		return ""
	}
	return clean
}

func summarizePatch(patch string) string {
	lines := strings.Split(patch, string(rune(10)))
	added, removed := 0, 0
	for _, line := range lines {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			added++
		} else if strings.HasPrefix(line, "-") {
			removed++
		}
	}
	return fmt.Sprintf("planner.go: +%d/-%d lines", added, removed)
}
