package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"romy/internal/coder"
	"romy/internal/connectors"
	"romy/internal/memory"
	"romy/internal/webacquire"
)

// CoderChatRequest drives one turn of Romy's orchestrated local Coding & Canvas Agent.
type CoderChatRequest struct {
	Prompt              string `json:"prompt"`
	BackendID           string `json:"backend_id,omitempty"`
	Model               string `json:"model,omitempty"`
	WebMode             string `json:"web_mode,omitempty"` // "auto" | "on" | "off"
	IncludeCanvas       bool   `json:"include_canvas"`
	AutoCleanup         *bool  `json:"auto_cleanup,omitempty"`         // defaults to true: runs Romy's text.proofread / GRMR-V3 cleanup flow
	KnowledgeCollection string `json:"knowledge_collection,omitempty"` // "" = all active Topic KBs, or specific slug (e.g. "romy-self-knowledge")
	DisableMemory       bool   `json:"disable_memory,omitempty"`       // opt-out of romy-know recall & romy-learn capture
	SessionID           string `json:"session_id,omitempty"`           // optional session tag for romy-think / romy-learn
	ArchitectMode       bool   `json:"architect_mode,omitempty"`       // 3-stage Multi-Pipe Architect: Polish -> CUDA Spec -> Heavy CPU Coder -> Test Self-Heal Gate
	VerifyCommand       string `json:"verify_command,omitempty"`       // optional safe workspace test command for Stage 4 self-heal gate
}

// ArchitectStage captures telemetry for one stage of Romy's Multi-Pipe Architect pipeline.
type ArchitectStage struct {
	Stage      string `json:"stage"`                 // "polish" | "spec" | "synthesize" | "verify" | "self_heal"
	Label      string `json:"label"`                 // human-readable label
	BackendID  string `json:"backend_id,omitempty"`
	Model      string `json:"model,omitempty"`
	ComputeTag string `json:"compute_tag,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Preview    string `json:"preview,omitempty"`
	OK         bool   `json:"ok"`
	LatencyMS  int64  `json:"latency_ms"`
}

// CoderStreamEvent is emitted live over SSE during CoderChatStream so the UI
// displays stage progress, recalled KB pills, tool events, and live tokens
// with no arbitrary wall-clock timeout.
type CoderStreamEvent struct {
	Event   string             `json:"event"` // "stage" | "delta" | "tool" | "done" | "error"
	Stage   string             `json:"stage,omitempty"`
	Label   string             `json:"label,omitempty"`
	Delta   string             `json:"delta,omitempty"`
	Model   string             `json:"model,omitempty"`
	Backend string             `json:"backend_id,omitempty"`
	Tool    *coder.ToolEvent   `json:"tool,omitempty"`
	Done    *CoderChatResponse `json:"done,omitempty"`
	Error   string             `json:"error,omitempty"`
}

// CoderChatResponse returns the agent reply, executed tools, queued risky approvals,
// updated Canvas buffer, recalled KB evidence, Architect stages, and routing metadata.
type CoderChatResponse struct {
	OK               bool                    `json:"ok"`
	Message          coder.ChatMessage       `json:"message"`
	Canvas           coder.CanvasDoc         `json:"canvas"`
	PendingApprovals []coder.PendingApproval `json:"pending_approvals"`
	BackendID        string                  `json:"backend_id,omitempty"`
	Model            string                  `json:"model,omitempty"`
	RouteLabel       string                  `json:"route_label,omitempty"`
	WebBridgeUsed    bool                    `json:"web_bridge_used"`
	CleanupUsed      bool                    `json:"cleanup_used,omitempty"`
	CleanedPrompt    string                  `json:"cleaned_prompt,omitempty"`
	RecalledContext  []memory.RecallHit      `json:"recalled_context,omitempty"`
	ArchitectUsed    bool                    `json:"architect_used,omitempty"`
	ArchitectStages  []ArchitectStage        `json:"architect_stages,omitempty"`
}

// CoderPromptRewriteRequest asks Romy's fast cleanup + intent-clarifier pass to
// polish a rough draft prompt before sending it to the main coding/design model.
type CoderPromptRewriteRequest struct {
	Prompt string `json:"prompt"`
	Mode   string `json:"mode,omitempty"` // "clarify" (default: grammar + intent) | "grammar" (typos only)
}

// CoderPromptRewriteResponse returns the cleaned, clarified prompt for user review.
type CoderPromptRewriteResponse struct {
	OK             bool   `json:"ok"`
	Original       string `json:"original"`
	GrammarCleaned string `json:"grammar_cleaned,omitempty"`
	Rewritten      string `json:"rewritten"`
	BackendID      string `json:"backend_id,omitempty"`
	Model          string `json:"model,omitempty"`
	ComputeTag     string `json:"compute_tag,omitempty"`
	LatencyMS      int64  `json:"latency_ms"`
}

// ModelSmokeResult records a real executed coding-quality benchmark for a (backend, model) pair.
type ModelSmokeResult struct {
	BackendID    string `json:"backend_id"`
	Model        string `json:"model"`
	ComputeTag   string `json:"compute_tag,omitempty"`
	Tier         string `json:"tier,omitempty"` // "heavy-32b" | "mid-14b" | "fast-7b" | "small"
	Usable       bool   `json:"usable"`
	QualityScore int    `json:"quality_score"` // 0..100 based on executed unit tests + clean output
	TestsPassed  int    `json:"tests_passed"`
	TestsTotal   int    `json:"tests_total"`
	LatencyMS    int64  `json:"latency_ms"`
	Sample       string `json:"sample,omitempty"`
	Error        string `json:"error,omitempty"`
	TestedAt     string `json:"tested_at"`
}

// CoderPoolSummary exposes Romy's Orchestrator rankings across all connection pools
// for the `code.assist` pipeline plus live WebBridge & smoke-test telemetry.
type CoderPoolSummary struct {
	OK           bool                       `json:"ok"`
	Recommended  *PipelineCandidate         `json:"recommended,omitempty"`
	HeavyBest    *PipelineCandidate         `json:"heavy_best,omitempty"`
	FastBest     *PipelineCandidate         `json:"fast_best,omitempty"`
	Candidates   []PipelineCandidate        `json:"candidates"`
	PoolCount    int                        `json:"pool_count"`
	SmokeResults []ModelSmokeResult         `json:"smoke_results,omitempty"`
	WebBridge    webacquire.WebBridgeStatus `json:"web_bridge"`
}

// Coder returns the lazily initialized workspace-locked coder manager.
func (s *Service) Coder() *coder.Manager {
	s.coderMu.Lock()
	defer s.coderMu.Unlock()
	if s.coderMgr == nil {
		s.coderMgr = coder.NewManager(s.stateDir)
	}
	return s.coderMgr
}

func (s *Service) smokeTestCachePath() string {
	if strings.TrimSpace(s.stateDir) == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "coder-smoketest.json")
}

// LoadCoderSmokeResults returns persisted usability smoke-test results.
func (s *Service) LoadCoderSmokeResults() []ModelSmokeResult {
	p := s.smokeTestCachePath()
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var out []ModelSmokeResult
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func (s *Service) saveCoderSmokeResults(results []ModelSmokeResult) {
	p := s.smokeTestCachePath()
	if p == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if raw, err := json.MarshalIndent(results, "", "  "); err == nil {
		_ = os.WriteFile(p, raw, 0o644)
	}
}

func classifyModelTier(model string) (tier string, qualityScore int) {
	m := strings.ToLower(strings.TrimSpace(model))
	score := 10
	switch {
	case strings.Contains(m, "qwen3-coder") || strings.Contains(m, "qwen2.5-coder") || strings.Contains(m, "deepcoder") || strings.Contains(m, "devstral"):
		score += 68
	case strings.Contains(m, "rnj-1") || strings.Contains(m, "seed-coder"):
		score += 62
	case strings.Contains(m, "deepseek-coder") || strings.Contains(m, "deepseek-r1"):
		score += 55
	case strings.Contains(m, "dolphincoder"):
		score += 40
	case strings.Contains(m, "codellama"):
		score += 22
	case strings.Contains(m, "qwen3") || strings.Contains(m, "qwen2.5") || strings.Contains(m, "gemma"):
		score += 36
	}
	switch {
	case strings.Contains(m, "70b") || strings.Contains(m, "72b"):
		return "heavy-70b", score + 38
	case strings.Contains(m, "32b") || strings.Contains(m, "34b") || strings.Contains(m, "30b") || strings.Contains(m, "27b") || strings.Contains(m, "24b") || strings.HasPrefix(m, "qwen3-coder:") || m == "qwen3-coder" || strings.HasPrefix(m, "devstral:") || m == "devstral":
		return "heavy-32b", score + 32
	case strings.Contains(m, "14b") || strings.Contains(m, "16b") || strings.Contains(m, "22b") || strings.HasPrefix(m, "deepcoder:") || m == "deepcoder":
		return "mid-14b", score + 22
	case strings.Contains(m, "7b") || strings.Contains(m, "8b") || strings.Contains(m, "9b") || strings.Contains(m, ":latest") || strings.HasPrefix(m, "rnj-1"):
		return "fast-7b", score + 14
	default:
		return "small", score + 4
	}
}

func computePipeBonus(computeTag, tier string, cudaVRAMGiB float64) int {
	ct := strings.ToUpper(strings.TrimSpace(computeTag))
	// Universal hardware-adaptive pipe affinity across all GPU/iGPU/CPU tiers:
	// - small (<=3B): prefer Vulkan iGPU so tiny helpers (Polish, routing, embeddings)
	//   run at 10-23 tok/s with zero discrete GPU VRAM eviction and zero CPU load.
	// - fast-7b / mid-14b: prefer CUDA when VRAM >= 5 GiB, else CPU; avoid 2-CU iGPU
	//   compute starvation above 3B.
	// - heavy-32b / heavy-70b: promote to CUDA automatically when detected CUDA VRAM
	//   can hold the model cleanly (with headroom); otherwise stay on CPU so smaller
	//   discrete GPUs (6-16 GB) never thrash VRAM with helper/spec stages.
	switch tier {
	case "small":
		switch ct {
		case "VULKAN":
			return 26
		case "CUDA":
			return 22
		case "CPU":
			return 14
		default:
			return 10
		}
	case "heavy-70b":
		if cudaVRAMGiB >= 44 {
			switch ct {
			case "CUDA":
				return 28
			case "CPU":
				return 24
			case "VULKAN":
				return 8
			default:
				return 10
			}
		}
		switch ct {
		case "CPU":
			return 26
		case "CUDA":
			return 20
		case "VULKAN":
			return 8
		default:
			return 10
		}
	case "heavy-32b":
		if cudaVRAMGiB >= 20 {
			switch ct {
			case "CUDA":
				return 28
			case "CPU":
				return 24
			case "VULKAN":
				return 8
			default:
				return 10
			}
		}
		switch ct {
		case "CPU":
			return 26
		case "CUDA":
			return 22
		case "VULKAN":
			return 8
		default:
			return 10
		}
	default: // fast-7b, mid-14b
		if cudaVRAMGiB > 0 && cudaVRAMGiB < 5 {
			switch ct {
			case "CPU":
				return 24
			case "CUDA":
				return 20
			case "VULKAN":
				return 12
			default:
				return 10
			}
		}
		switch ct {
		case "CUDA":
			return 26
		case "CPU":
			return 18
		case "VULKAN":
			return 10
		default:
			return 10
		}
	}
}

func (s *Service) detectedCUDAVRAMGiB(ctx context.Context) float64 {
	if s == nil {
		return 0
	}
	hw := s.Hardware(ctx)
	var maxBytes uint64
	for _, g := range hw.GPUs {
		v := strings.ToLower(g.Vendor + " " + g.Driver + " " + g.RuntimeName)
		if strings.Contains(v, "nvidia") || strings.Contains(v, "cuda") {
			if g.VRAMTotalBytes > maxBytes {
				maxBytes = g.VRAMTotalBytes
			}
		}
	}
	return float64(maxBytes) / float64(1024*1024*1024)
}

// CoderPools inspects all connection pools via Romy's Orchestrator for `code.assist`,
// ranks modern coder models across CUDA/Vulkan/CPU (favoring verified smoke-tested models),
// and reports live WireGuard WebBridge availability.
func (s *Service) CoderPools(ctx context.Context) CoderPoolSummary {
	evals := s.EvaluatePipelines(ctx)
	var codeEval *PipelineEvaluation
	for i := range evals {
		if evals[i].Pipeline.ID == "code.assist" {
			codeEval = &evals[i]
			break
		}
	}
	if codeEval == nil {
		for i := range evals {
			if evals[i].Pipeline.ID == "chat.general" {
				codeEval = &evals[i]
				break
			}
		}
	}
	smoke := s.LoadCoderSmokeResults()
	smokeMap := make(map[string]ModelSmokeResult, len(smoke))
	for _, r := range smoke {
		smokeMap[r.BackendID+"::"+r.Model] = r
	}

	res := CoderPoolSummary{
		OK:           true,
		SmokeResults: smoke,
		WebBridge:    s.WebBridgeStatus(ctx),
	}
	if codeEval != nil {
		cands := append([]PipelineCandidate(nil), codeEval.Candidates...)
		seenBackends := make(map[string]bool)
		type scored struct {
			cand  PipelineCandidate
			score int
			tier  string
		}
		var suitable []scored
		var unsuitable []PipelineCandidate

		cudaVRAMGiB := s.detectedCUDAVRAMGiB(ctx)
		for _, c := range cands {
			if !c.Suitable || c.Model == "" {
				unsuitable = append(unsuitable, c)
				continue
			}
			seenBackends[c.BackendID] = true
			tier, qScore := classifyModelTier(c.Model)
			total := qScore + computePipeBonus(c.ComputeTag, tier, cudaVRAMGiB)
			if sr, ok := smokeMap[c.BackendID+"::"+c.Model]; ok {
				if sr.Usable {
					// Quality-first weighting: real executed unit-test score dominates (zero speed bias!)
					total += sr.QualityScore
					c.Reason = fmt.Sprintf("✓ quality %d/100 (%d/%d tests) · %s", sr.QualityScore, sr.TestsPassed, sr.TestsTotal, c.Reason)
				} else {
					total -= 140
					c.Reason = fmt.Sprintf("✕ failed %d/100 (%s) · %s", sr.QualityScore, truncateStr(sr.Error, 60), c.Reason)
				}
			}
			c.Score = total
			suitable = append(suitable, scored{cand: c, score: total, tier: tier})
		}

		sort.SliceStable(suitable, func(i, j int) bool {
			return suitable[i].score > suitable[j].score
		})

		ordered := make([]PipelineCandidate, 0, len(cands))
		for i := range suitable {
			ordered = append(ordered, suitable[i].cand)
			if res.Recommended == nil {
				cp := suitable[i].cand
				res.Recommended = &cp
			}
			if res.HeavyBest == nil && strings.HasPrefix(suitable[i].tier, "heavy-") {
				cp := suitable[i].cand
				res.HeavyBest = &cp
			}
			if res.FastBest == nil && (suitable[i].tier == "fast-7b" || suitable[i].tier == "mid-14b") && strings.EqualFold(suitable[i].cand.ComputeTag, "CUDA") {
				cp := suitable[i].cand
				res.FastBest = &cp
			}
		}
		if res.FastBest == nil && res.Recommended != nil {
			cp := *res.Recommended
			res.FastBest = &cp
		}
		ordered = append(ordered, unsuitable...)
		res.Candidates = ordered
		res.PoolCount = len(seenBackends)
	}
	return res
}

var pyFenceRe = regexp.MustCompile("(?s)```(?:python|py)?\\s*(.*?)\\s*```")
var thinkTagRe = regexp.MustCompile("(?s)<think>.*?</think>")

// evaluatePythonQualityBenchmark extracts the model's Python implementation of
// `merge_intervals` and executes it in `python3` against 5 real edge-case tests.
func evaluatePythonQualityBenchmark(rawOutput string) (qualityScore int, passed int, total int, sample string, errMsg string) {
	total = 5
	cleaned := strings.TrimSpace(thinkTagRe.ReplaceAllString(rawOutput, ""))
	code := cleaned
	hadExtraChatter := false
	if m := pyFenceRe.FindStringSubmatch(cleaned); len(m) >= 2 {
		code = strings.TrimSpace(m[1])
		outside := strings.TrimSpace(pyFenceRe.ReplaceAllString(cleaned, ""))
		if len(outside) > 80 {
			hadExtraChatter = true
		}
	}
	sample = truncateStr(strings.ReplaceAll(code, "\n", " "), 120)
	if !strings.Contains(code, "def merge_intervals") {
		return 0, 0, total, sample, "did not define def merge_intervals(intervals)"
	}

	harness := code + `

_tests = [
    ([], []),
    ([[1, 3], [2, 6], [8, 10], [15, 18]], [[1, 6], [8, 10], [15, 18]]),
    ([[5, 7], [1, 4], [4, 5]], [[1, 7]]),
    ([[1, 10], [2, 3], [4, 8]], [[1, 10]]),
    ([[6, 8], [1, 2], [2, 4], [7, 9]], [[1, 4], [6, 9]]),
]
_passed = 0
_errs = []
for _idx, (_inp, _exp) in enumerate(_tests):
    try:
        _got = merge_intervals([list(x) for x in _inp])
        if _got == _exp:
            _passed += 1
        else:
            _errs.append(f"t{_idx+1}: got {_got} != {_exp}")
    except Exception as _e:
        _errs.append(f"t{_idx+1}: {type(_e).__name__}: {_e}")
print(f"ROMY_PASSED={_passed}/{len(_tests)}")
if _errs:
    print("ROMY_ERRS=" + "; ".join(_errs[:2]))
`
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", harness)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	txt := out.String()
	for _, line := range strings.Split(txt, "\n") {
		if strings.HasPrefix(line, "ROMY_PASSED=") {
			var p, tot int
			if _, sErr := fmt.Sscanf(strings.TrimPrefix(line, "ROMY_PASSED="), "%d/%d", &p, &tot); sErr == nil {
				passed = p
				if tot > 0 {
					total = tot
				}
			}
		} else if strings.HasPrefix(line, "ROMY_ERRS=") {
			errMsg = strings.TrimPrefix(line, "ROMY_ERRS=")
		}
	}
	if runErr != nil && passed == 0 && errMsg == "" {
		errMsg = truncateStr(strings.TrimSpace(txt), 140)
	}
	// 80 pts from real executed unit tests + 20 pts for clean, syntax-valid, low-chatter code
	score := int(float64(passed) / float64(total) * 80.0)
	if runErr == nil && passed > 0 {
		if !hadExtraChatter {
			score += 20
		} else {
			score += 12
		}
	}
	if score > 100 {
		score = 100
	}
	return score, passed, total, sample, errMsg
}

// evaluateDependencyPlannerBenchmark tests a repository-relevant coding task:
// deterministic dependency ordering, validation, cycle detection, and input immutability.
func evaluateDependencyPlannerBenchmark(rawOutput string) (qualityScore int, passed int, total int, sample string, errMsg string) {
	total = 9
	cleaned := strings.TrimSpace(thinkTagRe.ReplaceAllString(rawOutput, ""))
	code := cleaned
	hadExtraChatter := false
	if m := pyFenceRe.FindStringSubmatch(cleaned); len(m) >= 2 {
		code = strings.TrimSpace(m[1])
		outside := strings.TrimSpace(pyFenceRe.ReplaceAllString(cleaned, ""))
		if len(outside) > 80 {
			hadExtraChatter = true
		}
	}
	sample = truncateStr(strings.ReplaceAll(code, "\n", " "), 120)
	if !strings.Contains(code, "def plan_dependencies") {
		return 0, 0, total, sample, "did not define def plan_dependencies(graph)"
	}

	harness := code + `
import copy
_cases = [
    ("empty", {}, []),
    ("single", {"app": []}, ["app"]),
    ("chain", {"app": ["lib"], "lib": []}, ["lib", "app"]),
    ("stable_ties", {"z": [], "a": [], "m": []}, ["a", "m", "z"]),
    ("diamond", {"app": ["db", "cache"], "db": ["base"], "cache": ["base"], "base": []}, ["base", "cache", "db", "app"]),
    ("duplicate_edges", {"app": ["lib", "lib"], "lib": []}, ["lib", "app"]),
    ("cycle", {"a": ["b"], "b": ["a"]}, "ValueError"),
    ("unknown_dependency", {"app": ["missing"]}, "ValueError"),
    ("input_unchanged", {"app": ["lib"], "lib": []}, ["lib", "app"]),
]
_passed = 0
_errs = []
for _name, _graph, _expected in _cases:
    _before = copy.deepcopy(_graph)
    try:
        _got = plan_dependencies(_graph)
        if _expected == "ValueError":
            _errs.append(f"{_name}: expected ValueError, got {_got!r}")
        elif _got != _expected:
            _errs.append(f"{_name}: got {_got!r}, expected {_expected!r}")
        elif _name == "input_unchanged" and _graph != _before:
            _errs.append(f"{_name}: input graph was mutated")
        else:
            _passed += 1
    except ValueError:
        if _expected == "ValueError":
            _passed += 1
        else:
            _errs.append(f"{_name}: unexpected ValueError")
    except Exception as _e:
        _errs.append(f"{_name}: {type(_e).__name__}: {_e}")
print(f"ROMY_PASSED={_passed}/{len(_cases)}")
if _errs:
    print("ROMY_ERRS=" + "; ".join(_errs[:3]))
`
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", harness)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	txt := out.String()
	for _, line := range strings.Split(txt, "\n") {
		if strings.HasPrefix(line, "ROMY_PASSED=") {
			var p, tot int
			if _, sErr := fmt.Sscanf(strings.TrimPrefix(line, "ROMY_PASSED="), "%d/%d", &p, &tot); sErr == nil {
				passed = p
				if tot > 0 {
					total = tot
				}
			}
		} else if strings.HasPrefix(line, "ROMY_ERRS=") {
			errMsg = strings.TrimPrefix(line, "ROMY_ERRS=")
		}
	}
	if runErr != nil && passed == 0 && errMsg == "" {
		errMsg = truncateStr(strings.TrimSpace(txt), 140)
	}
	score := int(float64(passed) / float64(total) * 80.0)
	if runErr == nil && passed > 0 {
		if !hadExtraChatter {
			score += 20
		} else {
			score += 12
		}
	}
	if score > 100 {
		score = 100
	}
	return score, passed, total, sample, errMsg
}

// RunCoderSmokeTest executes a dependency-planning engineering benchmark across CUDA,
// Vulkan, and CPU pools. It checks deterministic ordering, graph validation, cycle
// detection, duplicate edges, and non-mutating behavior — not just toy syntax generation.
func (s *Service) RunCoderSmokeTest(ctx context.Context, mode string) ([]ModelSmokeResult, error) {
	pools := s.CoderPools(ctx)
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "quick"
	}

	var targets []PipelineCandidate
	if mode == "all" {
		// Deduplicate by model name so every distinct installed model is tested on its highest-ranked pipe
		// (CUDA for <=8B, CPU for 14B-32B/MoE) without repeating the same model 3x.
		seenModels := make(map[string]bool)
		for _, c := range pools.Candidates {
			if !c.Suitable || c.Model == "" {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(c.Model))
			if seenModels[key] {
				continue
			}
			seenModels[key] = true
			targets = append(targets, c)
			if len(targets) >= 28 {
				break
			}
		}
	} else {
		// Top 2 distinct models per compute pipe (CUDA, Vulkan, CPU) including 32B CPU/CUDA + 7B/14B!
		perBackend := make(map[string]int)
		for _, c := range pools.Candidates {
			if !c.Suitable || c.Model == "" {
				continue
			}
			if perBackend[c.BackendID] >= 2 {
				continue
			}
			perBackend[c.BackendID]++
			targets = append(targets, c)
			if len(targets) >= 8 {
				break
			}
		}
	}

	// Generous token budget (2048) so reasoning models (qwen3, deepcoder, deepseek-r1, gemma4)
	// can finish their <think> chain AND emit clean Python code without truncation.
	maxTok := 2048
	temp := 0.0
	probePrompt := "Implement `def plan_dependencies(graph: dict[str, list[str]]) -> list[str]`. The graph maps each package to its direct dependencies. Return a deterministic topological installation order with dependencies before dependents; whenever multiple packages are ready, choose the lexicographically smallest. Treat duplicate edges as one dependency. Raise ValueError for unknown dependencies and dependency cycles. Do not mutate the input. Return Python code only."

	results := make([]ModelSmokeResult, 0, len(targets))
	for _, cand := range targets {
		if ctx.Err() != nil {
			break
		}
		tier, _ := classifyModelTier(cand.Model)
		// Generous 240s timeout for 24B-70B/CPU & reasoning models — quality over speed!
		perTimeout := 90 * time.Second
		mLow := strings.ToLower(cand.Model)
		if strings.HasPrefix(tier, "heavy-") || strings.EqualFold(cand.ComputeTag, "CPU") || strings.Contains(mLow, "r1") || strings.Contains(mLow, "deepcoder") || strings.Contains(mLow, "qwen3") {
			perTimeout = 240 * time.Second
		}
		tCtx, cancel := context.WithTimeout(ctx, perTimeout)
		t0 := time.Now()
		resp, err := s.GenerateChat(tCtx, cand.BackendID, connectors.ChatRequest{
			Model:       cand.Model,
			MaxTokens:   &maxTok,
			Temperature: &temp,
			Messages: []connectors.ChatMessage{
				{Role: "user", Content: probePrompt},
			},
		})
		cancel()
		elapsed := time.Since(t0).Milliseconds()

		item := ModelSmokeResult{
			BackendID:  cand.BackendID,
			Model:      cand.Model,
			ComputeTag: cand.ComputeTag,
			Tier:       tier,
			TestsTotal: 9,
			LatencyMS:  elapsed,
			TestedAt:   time.Now().UTC().Format(time.RFC3339),
		}
		if err != nil {
			item.Usable = false
			item.QualityScore = 0
			item.Error = truncateStr(err.Error(), 180)
		} else {
			qScore, passed, total, sample, evalErr := evaluateDependencyPlannerBenchmark(resp.Message.Content)
			item.QualityScore = qScore
			item.TestsPassed = passed
			item.TestsTotal = total
			item.Sample = sample
			item.Error = evalErr
			item.Usable = passed >= 7 // Must pass at least 7/9 engineering edge cases to qualify.
		}
		results = append(results, item)
	}

	existing := s.LoadCoderSmokeResults()
	byKey := make(map[string]ModelSmokeResult, len(existing)+len(results))
	for _, r := range existing {
		byKey[r.BackendID+"::"+r.Model] = r
	}
	for _, r := range results {
		byKey[r.BackendID+"::"+r.Model] = r
	}
	merged := make([]ModelSmokeResult, 0, len(byKey))
	for _, r := range byKey {
		merged = append(merged, r)
	}
	// Sort STRICTLY by Quality Score descending, then model capability tier (NOT speed!)
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].QualityScore != merged[j].QualityScore {
			return merged[i].QualityScore > merged[j].QualityScore
		}
		_, qi := classifyModelTier(merged[i].Model)
		_, qj := classifyModelTier(merged[j].Model)
		if qi != qj {
			return qi > qj
		}
		return merged[i].LatencyMS < merged[j].LatencyMS
	})
	s.saveCoderSmokeResults(merged)
	return results, nil
}

type agentToolCall struct {
	Tool       string   `json:"tool"`
	Path       string   `json:"path,omitempty"`
	Content    string   `json:"content,omitempty"`
	Query      string   `json:"query,omitempty"`
	Command    string   `json:"command,omitempty"`
	Message    string   `json:"message,omitempty"`
	Remote     string   `json:"remote,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Save       bool     `json:"save,omitempty"`
	Collection string   `json:"collection,omitempty"`
	Title      string   `json:"title,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

var (
	toolFenceRe    = regexp.MustCompile("(?s)```(?:romy_tool|tool)\\s*(\\{.*?\\})\\s*```")
	canvasBlockRe  = regexp.MustCompile("(?s)<canvas_update(?:\\s+path=\"([^\"]+)\")?(?:\\s+save=\"(true|false)\")?\\s*>\\s*(.*?)\\s*</canvas_update>")
)

// pickPromptHelperTarget chooses a fast, responsive local LLM (preferring GPU / Coach / chat.general)
// to rewrite & clarify user prompts without stalling on a 32B CPU coder model.
func (s *Service) pickPromptHelperTarget(evals []PipelineEvaluation) (backendID, model, computeTag string) {
	// 1. Prefer a lightweight <=3B helper on Vulkan iGPU first (measured 10-23 tok/s
	// with zero discrete GPU VRAM eviction and zero CPU contention!).
	for _, wantPipe := range []string{"chat.general", "text.proofread", "code.assist"} {
		for _, ev := range evals {
			if ev.Pipeline.ID != wantPipe {
				continue
			}
			for i := range ev.Candidates {
				c := &ev.Candidates[i]
				if !c.Suitable || c.Model == "" || looksLikeGrammarOnlyModel(c.Model) {
					continue
				}
				tier, _ := classifyModelTier(c.Model)
				if strings.EqualFold(c.ComputeTag, "VULKAN") && tier == "small" {
					return c.BackendID, c.Model, c.ComputeTag
				}
			}
		}
	}
	if bid, mod := s.pickCoachClassifierTarget(evals); bid != "" && mod != "" {
		return bid, mod, s.computeTagForBackend(bid)
	}
	for _, wantPipe := range []string{"chat.general", "text.proofread", "code.assist"} {
		for _, ev := range evals {
			if ev.Pipeline.ID != wantPipe {
				continue
			}
			// Fall back to fast CUDA helper models before CPU
			var fallback *PipelineCandidate
			for i := range ev.Candidates {
				c := &ev.Candidates[i]
				if !c.Suitable || c.Model == "" || looksLikeGrammarOnlyModel(c.Model) {
					continue
				}
				tier, _ := classifyModelTier(c.Model)
				if strings.EqualFold(c.ComputeTag, "CUDA") && !strings.HasPrefix(tier, "heavy-") {
					return c.BackendID, c.Model, c.ComputeTag
				}
				if fallback == nil {
					fallback = c
				}
			}
			if fallback != nil {
				return fallback.BackendID, fallback.Model, fallback.ComputeTag
			}
		}
	}
	return "", "", ""
}

func (s *Service) computeTagForBackend(backendID string) string {
	for _, ev := range s.EvaluatePipelines(context.Background()) {
		for _, c := range ev.Candidates {
			if c.BackendID == backendID && c.ComputeTag != "" {
				return c.ComputeTag
			}
		}
	}
	return ""
}

func sanitizePromptRewriteOutput(original, rewritten string) string {
	out := strings.TrimSpace(thinkTagRe.ReplaceAllString(rewritten, ""))
	// Strip accidental surrounding markdown fences or quotes
	if strings.HasPrefix(out, "```") && strings.HasSuffix(out, "```") {
		lines := strings.Split(out, "\n")
		if len(lines) >= 3 {
			out = strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
		}
	}
	// Strip common accidental preambles, then any surrounding quotes
	lower := strings.ToLower(out)
	for _, prefix := range []string{"rewritten prompt:", "improved prompt:", "clarified prompt:", "here is the rewritten prompt:", "here's the rewritten prompt:"} {
		if strings.HasPrefix(lower, prefix) {
			out = strings.TrimSpace(out[len(prefix):])
			lower = strings.ToLower(out)
		}
	}
	out = strings.TrimSpace(strings.Trim(out, "\""))
	if out == "" {
		return original
	}
	return out
}

// RewriteCoderPrompt runs Romy's two-stage AI prompt cleanup flow:
//  1. Fast grammar/typo pass via Romy's text.proofread / GRMR-V3 specialist.
//  2. Clarity & intent refinement pass via a fast local model so the user can review
//     the polished prompt before dispatching it to their main coding/design model.
func (s *Service) RewriteCoderPrompt(ctx context.Context, req CoderPromptRewriteRequest) (CoderPromptRewriteResponse, error) {
	original := strings.TrimSpace(req.Prompt)
	if original == "" {
		return CoderPromptRewriteResponse{}, fmt.Errorf("prompt is required")
	}
	t0 := time.Now()
	evals := s.EvaluatePipelines(ctx)

	// Stage 1: Romy's built-in grammar/typo specialist (GRMR-V3 / text.proofread)
	working := original
	grammarCleaned := ""
	if gClean, ok := s.cleanInputWithGrammarModel(ctx, original, evals); ok && strings.TrimSpace(gClean) != "" {
		grammarCleaned = strings.TrimSpace(gClean)
		working = grammarCleaned
	}

	if strings.EqualFold(strings.TrimSpace(req.Mode), "grammar") {
		return CoderPromptRewriteResponse{
			OK:             true,
			Original:       original,
			GrammarCleaned: grammarCleaned,
			Rewritten:      working,
			Model:          "text.proofread",
			LatencyMS:      time.Since(t0).Milliseconds(),
		}, nil
	}

	// Stage 2: Clarify meaning & technical intent for the downstream coding/design model
	backendID, model, computeTag := s.pickPromptHelperTarget(evals)
	if backendID == "" || model == "" {
		return CoderPromptRewriteResponse{
			OK:             true,
			Original:       original,
			GrammarCleaned: grammarCleaned,
			Rewritten:      working,
			Model:          "text.proofread",
			LatencyMS:      time.Since(t0).Milliseconds(),
		}, nil
	}

	rCtx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	temp := 0.2
	maxTok := len(working) + 220
	if maxTok < 240 {
		maxTok = 240
	}
	if maxTok > 900 {
		maxTok = 900
	}

	sysPrompt := "You are a prompt clarity helper for a software design & coding chat. Rewrite the user's draft message so their exact meaning, goal, and technical intent are crystal clear, well-structured, and ready to send to a senior coding LLM. Fix all typos, spelling, and awkward phrasing. Strictly preserve every file path, URL, command, symbol name, and technical requirement. Do NOT answer the prompt, do NOT invent requirements the user did not ask for, and do NOT add preamble or commentary. Output ONLY the improved prompt text."

	thinkFalse := false
	resp, err := s.GenerateChat(rCtx, backendID, connectors.ChatRequest{
		Model:       model,
		Temperature: &temp,
		MaxTokens:   &maxTok,
		KeepAlive:   "60s",
		Think:       &thinkFalse,
		Messages: []connectors.ChatMessage{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: working},
		},
	})
	rewritten := working
	if err == nil {
		rewritten = sanitizePromptRewriteOutput(working, resp.Message.Content)
	}

	return CoderPromptRewriteResponse{
		OK:             true,
		Original:       original,
		GrammarCleaned: grammarCleaned,
		Rewritten:      rewritten,
		BackendID:      backendID,
		Model:          model,
		ComputeTag:     computeTag,
		LatencyMS:      time.Since(t0).Milliseconds(),
	}, nil
}

// pickArchitectSpecTarget selects the fastest high-signal GPU (CUDA/Vulkan) model
// for Stage 2 of Multi-Pipe Architect Mode (extracting a concise technical spec &
// edge-case checklist before handing off to the heavy CPU synthesis coder).
func (s *Service) pickArchitectSpecTarget(ctx context.Context, pools CoderPoolSummary, evals []PipelineEvaluation) (backendID, model, computeTag string) {
	// Prefer modern general instruction-following / coding CUDA models first
	// (e.g. gemma4 at ~124 tok/s, qwen2.5:14b, qwen2.5-coder) ahead of math-only
	// models like mathstral which struggle to audit multi-requirement systems code.
	preferred := []string{"gemma4", "qwen2.5:14b", "qwen2.5-coder", "qwen3", "llama3.1", "mathstral"}
	for _, want := range preferred {
		for _, c := range pools.Candidates {
			if !c.Suitable || c.Model == "" {
				continue
			}
			if strings.EqualFold(c.ComputeTag, "CUDA") && strings.Contains(strings.ToLower(c.Model), want) {
				return c.BackendID, c.Model, c.ComputeTag
			}
		}
	}
	if pools.FastBest != nil && pools.FastBest.Model != "" {
		return pools.FastBest.BackendID, pools.FastBest.Model, pools.FastBest.ComputeTag
	}
	return s.pickPromptHelperTarget(evals)
}

// CoderChat runs a non-streaming coding turn by delegating to CoderChatStream.
func (s *Service) CoderChat(ctx context.Context, req CoderChatRequest) (CoderChatResponse, error) {
	return s.CoderChatStream(ctx, req, nil)
}

// CoderChatStream runs an orchestrated multi-step coding & doc-collaboration turn using
// Romy-Core's streaming `code.assist` pipeline across the local LLM pool, romy-know KB Focus
// RAG recall, optional Multi-Pipe Architect Mode, and WireGuard WebBridge.
// Because synthesis streams live with http.Client{Timeout: 0}, there is no arbitrary
// wall-clock cutoff while tokens are actively generating; cancelling ctx stops immediately.
func (s *Service) CoderChatStream(ctx context.Context, req CoderChatRequest, emit func(CoderStreamEvent) error) (CoderChatResponse, error) {
	sendEv := func(ev CoderStreamEvent) {
		if emit != nil {
			_ = emit(ev)
		}
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return CoderChatResponse{}, fmt.Errorf("prompt is required")
	}

	cm := s.Coder()
	root := cm.WorkspaceRoot()
	canvas := cm.GetCanvas()
	evals := s.EvaluatePipelines(ctx)
	pools := s.CoderPools(ctx)

	var allTools []coder.ToolEvent
	var newApprovals []coder.PendingApproval
	var architectStages []ArchitectStage

	// Stage 1 / Cleanup: In Architect Mode run full two-stage Polish (grammar + intent clarification);
	// otherwise run Romy's lightweight text.proofread / GRMR-V3 typo cleanup pass.
	cleanupUsed := false
	cleanedPrompt := ""
	wantCleanup := req.AutoCleanup == nil || *req.AutoCleanup
	if req.ArchitectMode {
		t0 := time.Now()
		if wantCleanup {
			sendEv(CoderStreamEvent{Event: "stage", Stage: "polish", Label: "✨ Stage 1/3: Polishing prompt & clarifying intent…"})
			if rw, err := s.RewriteCoderPrompt(ctx, CoderPromptRewriteRequest{Prompt: prompt, Mode: "clarify"}); err == nil && strings.TrimSpace(rw.Rewritten) != "" {
				cleanedPrompt = strings.TrimSpace(rw.Rewritten)
				if cleanedPrompt != prompt {
					cleanupUsed = true
				}
				prompt = cleanedPrompt
				architectStages = append(architectStages, ArchitectStage{
					Stage:      "polish",
					Label:      "Polish",
					BackendID:  rw.BackendID,
					Model:      nonEmptyCoder(rw.Model, "text.proofread"),
					ComputeTag: rw.ComputeTag,
					Summary:    fmt.Sprintf("Clarified request (%.1fs)", float64(time.Since(t0).Milliseconds())/1000.0),
					Preview:    truncateStr(prompt, 240),
					OK:         true,
					LatencyMS:  time.Since(t0).Milliseconds(),
				})
				te := coder.ToolEvent{
					Tool:    "architect_polish",
					Args:    nonEmptyCoder(rw.Model, "text.proofread"),
					Summary: fmt.Sprintf("Clarified prompt in %.1fs", float64(time.Since(t0).Milliseconds())/1000.0),
					OK:      true,
				}
				allTools = append(allTools, te)
				sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
			}
		} else {
			architectStages = append(architectStages, ArchitectStage{
				Stage:   "polish",
				Label:   "Polish",
				Summary: "Using pre-polished prompt",
				OK:      true,
			})
		}
	} else if wantCleanup {
		sendEv(CoderStreamEvent{Event: "stage", Stage: "polish", Label: "✨ Cleaning typos via GRMR-V3…"})
		if gClean, ok := s.cleanInputWithGrammarModel(ctx, prompt, evals); ok && strings.TrimSpace(gClean) != "" && strings.TrimSpace(gClean) != prompt {
			cleanedPrompt = strings.TrimSpace(gClean)
			prompt = cleanedPrompt
			cleanupUsed = true
		}
	}

	if ctx.Err() != nil {
		return CoderChatResponse{}, ctx.Err()
	}
	cm.AppendMessage(coder.ChatMessage{Role: "user", Content: prompt})

	// Shared KB Focus (romy-know) RAG Recall — gives coding models & CUDA Spec Planner
	// direct access to all curated Knowledge Bases (including romy-self-knowledge & Docs KBs).
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		if root != "" {
			sessionID = "coder:" + filepath.Base(root)
		} else {
			sessionID = "coder:default"
		}
	}
	var recalledHits []memory.RecallHit
	recalledBlock := ""
	eng := s.memoryEngine()
	if eng != nil && !req.DisableMemory {
		recall := eng.RecallWithCollection(ctx, prompt, sessionID, strings.TrimSpace(req.KnowledgeCollection), 3)
		if len(recall.Hits) > 0 && strings.TrimSpace(recall.ContextBlock) != "" {
			recalledHits = recall.Hits
			recalledBlock = truncateStr(recall.ContextBlock, 2400)
			scopeLabel := strings.TrimSpace(req.KnowledgeCollection)
			if scopeLabel == "" {
				scopeLabel = "all active KBs"
			}
			titles := make([]string, 0, len(recalledHits))
			for _, h := range recalledHits {
				if strings.TrimSpace(h.Title) != "" {
					titles = append(titles, h.Title)
				}
			}
			te := coder.ToolEvent{
				Tool:    "kb_recall",
				Args:    strings.Join(titles, " · "),
				Summary: fmt.Sprintf("Recalled %d item(s) [%s]", len(recalledHits), scopeLabel),
				OK:      true,
			}
			allTools = append(allTools, te)
			sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
		}
	}

	// Stage 2 (Architect Mode): Fast CUDA Spec & Edge-Case Checklist before Heavy CPU Synthesis
	architectSpec := ""
	if req.ArchitectMode {
		specBackend, specModel, specTag := s.pickArchitectSpecTarget(ctx, pools, evals)
		if specBackend != "" && specModel != "" {
			sendEv(CoderStreamEvent{
				Event:   "stage",
				Stage:   "spec",
				Model:   specModel,
				Backend: specBackend,
				Label:   fmt.Sprintf("⚡ Stage 2/3: Building spec & edge-case checklist via %s [%s]…", specModel, nonEmptyCoder(specTag, "fast")),
			})
			t0 := time.Now()
			specCtx, specCancel := context.WithTimeout(ctx, 180*time.Second)
			var specPrompt strings.Builder
			specPrompt.WriteString("Extract a crisp technical specification & implementation blueprint (NO full code) for the senior engineer implementing this request.\n")
			specPrompt.WriteString("Structure your blueprint into exactly 3 concise sections:\n")
			specPrompt.WriteString("1. REQUIREMENTS (R1..Rn): List EVERY explicit feature, subcommand, CLI behavior, interactive prompt, file path rule, and constraint requested by the user — omit NOTHING.\n")
			specPrompt.WriteString("2. PARSING & FILE CONTRACTS: Specify exact parsing rules (operators, version/slot stripping, flags, validation), exact file syntax for each target file, directory creation (exist_ok=True), and clean non-destructive read-modify-write behavior.\n")
			specPrompt.WriteString("3. FORBIDDEN BUGS: List 4-6 concrete anti-patterns the implementer MUST avoid (e.g., never open('a') to append overrides, never drop unrelated lines when rewriting, never crash on missing parent directories, never omit promised commands).\n\n")
			if recalledBlock != "" {
				specPrompt.WriteString("RELEVANT KNOWLEDGE BASE CONTEXT:\n")
				specPrompt.WriteString(truncateStr(recalledBlock, 2200))
				specPrompt.WriteString("\n\n")
			}
			if req.IncludeCanvas && strings.TrimSpace(canvas.Content) != "" {
				specPrompt.WriteString(fmt.Sprintf("ACTIVE CANVAS (%s):\n%s\n\n", nonEmptyCoder(canvas.Path, canvas.Title), truncateStr(canvas.Content, 1800)))
			}
			specPrompt.WriteString("USER REQUEST:\n")
			specPrompt.WriteString(prompt)

			temp := 0.1
			maxTok := 1200
			thinkFalse := false
			specResp, specErr := s.GenerateChat(specCtx, specBackend, connectors.ChatRequest{
				Model:       specModel,
				Temperature: &temp,
				MaxTokens:   &maxTok,
				KeepAlive:   "15s",
				Think:       &thinkFalse,
				Messages: []connectors.ChatMessage{
					{Role: "user", Content: specPrompt.String()},
				},
			})
			specCancel()
			dtMS := time.Since(t0).Milliseconds()
			if specErr == nil {
				cleanedSpec := strings.TrimSpace(thinkTagRe.ReplaceAllString(specResp.Message.Content, ""))
				if cleanedSpec != "" {
					architectSpec = cleanedSpec
					architectStages = append(architectStages, ArchitectStage{
						Stage:      "spec",
						Label:      "CUDA Spec",
						BackendID:  specBackend,
						Model:      specModel,
						ComputeTag: specTag,
						Summary:    fmt.Sprintf("%s [%s] (%.1fs)", specModel, nonEmptyCoder(specTag, "fast"), float64(dtMS)/1000.0),
						Preview:    truncateStr(cleanedSpec, 360),
						OK:         true,
						LatencyMS:  dtMS,
					})
					te := coder.ToolEvent{
						Tool:    "architect_spec",
						Args:    truncateStr(cleanedSpec, 400),
						Summary: fmt.Sprintf("%s [%s] spec checklist (%.1fs)", specModel, nonEmptyCoder(specTag, "fast"), float64(dtMS)/1000.0),
						OK:      true,
					}
					allTools = append(allTools, te)
					sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
				}
			} else if ctx.Err() != nil {
				return CoderChatResponse{}, ctx.Err()
			} else {
				architectStages = append(architectStages, ArchitectStage{
					Stage:      "spec",
					Label:      "CUDA Spec",
					BackendID:  specBackend,
					Model:      specModel,
					ComputeTag: specTag,
					Summary:    "Skipped (" + truncateStr(specErr.Error(), 90) + ")",
					OK:         false,
					LatencyMS:  dtMS,
				})
			}
		}
	}

	if ctx.Err() != nil {
		return CoderChatResponse{}, ctx.Err()
	}

	wbStatus := s.WebBridgeStatus(ctx)
	webMode := strings.ToLower(strings.TrimSpace(req.WebMode))
	if webMode == "" {
		webMode = "auto"
	}

	// Build concise workspace + canvas + KB + Architect spec context for the local coding model
	var ctxB strings.Builder
	ctxB.WriteString("You are Romy Code, a senior software engineer & technical writer running on the user's own local LLM stack inside Romy-Face + VS Code.\n")
	ctxB.WriteString("Voice: Carry a warm, inviting, and personable tone in both how you receive requests and how you reply — steady and natural, never overly eager and never muted or clinical — while keeping technical work crisp, direct, and uninterrupted.\n")
	ctxB.WriteString("Rule: For greetings, quick explanations, or general questions, answer directly in clean plain text or Markdown WITHOUT emitting any tool blocks.\n")
	if root != "" {
		ctxB.WriteString(fmt.Sprintf("LOCKED WORKSPACE DIRECTORY: %s\n", root))
		ctxB.WriteString("Safety policy: workspace_approve_risky — reads, edits inside the locked workspace, local git commits, and safe tests run immediately; git push, git pull, and risky shell commands pause for explicit user approval.\n")
		if gs, err := cm.GitStatus(); err == nil && gs.IsRepo {
			ctxB.WriteString(fmt.Sprintf("GIT: branch=%s clean=%v ahead=%d behind=%d remote=%s changed_files=%d\n",
				gs.Branch, gs.Clean, gs.Ahead, gs.Behind, gs.RemoteURL, len(gs.Files)))
		}
		ctxB.WriteString(`
TOOLS (ONLY emit a fenced block when you actually need to inspect/edit files, run git/tests, search the web, or bank durable notes into a Knowledge Base):
` + "```romy_tool" + `
{"tool":"read_file","path":"README.md"}
` + "```" + `
Available tools: list_files, read_file, search_code, write_file, update_canvas, git_status, git_diff, git_log, git_commit, git_push, git_pull, run_command, web_search, save_knowledge.
For save_knowledge (creates or updates a Topic Knowledge Base in romy-know):
{"tool":"save_knowledge","collection":"topic-slug","title":"Short Title","content":"Durable notes or reference","tags":["tag1"]}
To edit the shared Canvas directly, you may also emit:
<canvas_update path="relative/file" save="false">
...updated content...
</canvas_update>
`)
	} else {
		ctxB.WriteString("No source folder is locked yet. Reply naturally; if the user asks to edit files or use Git, remind them to click Lock Folder first. You can still use save_knowledge (inside ```romy_tool``` JSON) when asked to save durable notes into a Knowledge Base topic.\n")
	}
	if wbStatus.Ready && webMode != "off" {
		ctxB.WriteString(fmt.Sprintf("WEB BRIDGE: ONLINE (%s) — emit {\"tool\":\"web_search\",\"query\":\"...\"} inside ```romy_tool``` only if live web lookup is needed.\n", wbStatus.Transport))
	}
	if recalledBlock != "" {
		ctxB.WriteString("\n--- RECALLED ROMY KNOWLEDGE BASE & MEMORY CONTEXT ---\n")
		ctxB.WriteString("Ground your answers, commands, architecture decisions, and code in these recalled Knowledge Base entries when relevant, and cite their title briefly when helpful.\n")
		ctxB.WriteString(recalledBlock)
		ctxB.WriteString("\n--- END RECALLED CONTEXT ---\n")
	}
	if architectSpec != "" {
		ctxB.WriteString("\n--- MULTI-PIPE ARCHITECT ENGINEERING CHECKLIST (STAGE 2 CUDA PLANNER) ---\n")
		ctxB.WriteString("Satisfy every applicable invariant and edge case below cleanly:\n")
		ctxB.WriteString(architectSpec)
		ctxB.WriteString("\n--- END ARCHITECT CHECKLIST ---\n")
	}

	if req.IncludeCanvas && strings.TrimSpace(canvas.Content) != "" {
		snippet := canvas.Content
		if len(snippet) > 10000 {
			snippet = snippet[:10000] + "\n...[truncated]"
		}
		ctxB.WriteString(fmt.Sprintf("\n--- ACTIVE SHARED CANVAS (%s · lang=%s · rev=%d) ---\n%s\n--- END CANVAS ---\n",
			nonEmptyCoder(canvas.Path, canvas.Title), canvas.Language, canvas.Revision, snippet))
		if strings.TrimSpace(canvas.Selection) != "" {
			ctxB.WriteString(fmt.Sprintf("USER SELECTION IN CANVAS:\n%s\n", canvas.Selection))
		}
	}

	// Build conversation history (last 10 turns)
	hist := cm.ListMessages()
	if len(hist) > 10 {
		hist = hist[len(hist)-10:]
	}
	msgs := make([]connectors.ChatMessage, 0, len(hist)+6)
	for _, hm := range hist {
		role := hm.Role
		if role != "user" && role != "assistant" {
			continue
		}
		msgs = append(msgs, connectors.ChatMessage{Role: role, Content: hm.Content})
	}
	// In Architect Mode, attach the Stage 2 blueprint directly onto the final user
	// turn sent to the Heavy Coder (without mutating saved chat history) so large
	// coding models adhere strictly to every numbered requirement and anti-pattern guard.
	if architectSpec != "" && len(msgs) > 0 {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" {
				msgs[i].Content = fmt.Sprintf(
					"USER REQUEST:\n%s\n\nMANDATORY IMPLEMENTATION BLUEPRINT (satisfy EVERY numbered requirement R1..Rn, EVERY parsing/file contract, and EVERY forbidden-bug guard — emit complete, runnable code with zero omitted commands or placeholders):\n%s",
					msgs[i].Content, architectSpec,
				)
				break
			}
		}
	}

	var finalReply string
	var chosenBackend, chosenModel, routeLabel string
	webUsed := false

	// Optional proactive WebBridge lookup when user explicitly enables web_mode="on"
	if webMode == "on" && wbStatus.Ready {
		if wbRes, err := s.QueryWebBridge(ctx, webacquire.WebBridgeRequest{
			Query:         prompt,
			Mode:          "search",
			MaxResults:    4,
			RequireTunnel: true,
		}); err == nil && len(wbRes.Hits) > 0 {
			webUsed = true
			summary := formatWebBridgeHits(wbRes)
			allTools = append(allTools, coder.ToolEvent{
				Tool:    "web_search",
				Args:    prompt,
				Summary: fmt.Sprintf("WebBridge returned %d result(s)", len(wbRes.Hits)),
				OK:      true,
			})
			msgs = append(msgs, connectors.ChatMessage{
				Role:    "user",
				Content: "[WebBridge live lookup]\n" + truncateStr(summary, 3500),
			})
		}
	}

	// Resolve smart auto model/pipe when user picked Auto / Heavy / Fast orchestrator tier.
	// In Architect Mode, default to HeavyBest (proven heavy CPU coder like devstral:latest)
	// unless the user explicitly pinned a specific backend + model.
	targetBackend := strings.TrimSpace(req.BackendID)
	targetModel := strings.TrimSpace(req.Model)
	if targetBackend == "" || targetBackend == "auto" || targetBackend == "auto-heavy" || targetBackend == "auto-fast" {
		var pick *PipelineCandidate
		if (req.ArchitectMode || targetBackend == "auto-heavy") && pools.HeavyBest != nil {
			pick = pools.HeavyBest
		} else if targetBackend == "auto-fast" && pools.FastBest != nil {
			pick = pools.FastBest
		} else if pools.Recommended != nil {
			pick = pools.Recommended
		}
		if pick != nil {
			targetBackend = pick.BackendID
			targetModel = pick.Model
		} else {
			targetBackend = ""
		}
	}

	// Helper to run one synthesis pass over Romy's streaming pipeline (http.Client{Timeout: 0},
	// zero arbitrary wall-clock cutoff; tokens flow live to UI and ctx cancel stops immediately).
	runSynthesisStep := func(currentMsgs []connectors.ChatMessage, stageLabel string) (string, error) {
		execReq := PipelineExecuteRequest{
			PipelineID:    "code.assist",
			BackendID:     targetBackend,
			Model:         targetModel,
			System:        ctxB.String(),
			Messages:      currentMsgs,
			WebMode:       "off", // WebBridge handled directly via explicit web_search tool above
			DisableMemory: true,  // KB Focus recall & romy-learn capture handled explicitly by CoderChat
		}
		sel, startStream, err := s.PreparePipelineStream(ctx, execReq)
		if err != nil {
			if ctx.Err() == nil {
				execReq.PipelineID = "chat.general"
				sel, startStream, err = s.PreparePipelineStream(ctx, execReq)
			}
			if err != nil {
				return "", fmt.Errorf("Romy orchestrator chat failed: %w", err)
			}
		}
		chosenBackend = sel.BackendID
		chosenModel = sel.Model
		routeLabel = sel.SelectionReason
		sendEv(CoderStreamEvent{
			Event:   "stage",
			Stage:   "synthesize",
			Model:   chosenModel,
			Backend: chosenBackend,
			Label:   fmt.Sprintf("%s %s (%s)…", stageLabel, chosenModel, chosenBackend),
		})

		var buf strings.Builder
		streamErr := startStream(ctx, func(ev connectors.StreamEvent) error {
			if ev.Delta != "" {
				buf.WriteString(ev.Delta)
				sendEv(CoderStreamEvent{
					Event:   "delta",
					Delta:   ev.Delta,
					Model:   chosenModel,
					Backend: chosenBackend,
				})
			}
			return nil
		})
		reply := strings.TrimSpace(buf.String())
		if streamErr != nil {
			if ctx.Err() != nil && reply != "" {
				return reply + "\n\n*(stopped by user)*", nil
			}
			return "", fmt.Errorf("Romy orchestrator chat failed: %w", streamErr)
		}
		if matches := canvasBlockRe.FindAllStringSubmatch(reply, -1); len(matches) > 0 {
			for _, m := range matches {
				cPath := strings.TrimSpace(m[1])
				saveFlag := strings.EqualFold(strings.TrimSpace(m[2]), "true")
				body := m[3]
				updated, uErr := cm.UpdateCanvas(cPath, "", "", body, "", 0, "llm", saveFlag)
				te := coder.ToolEvent{
					Tool:    "update_canvas",
					Args:    nonEmptyCoder(cPath, updated.Title),
					Summary: fmt.Sprintf("Updated Canvas rev %d (saved=%v)", updated.Revision, saveFlag),
					OK:      uErr == nil,
				}
				allTools = append(allTools, te)
				sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
			}
		}
		return reply, nil
	}

	// Stage 3: Orchestrated agent loop (up to 4 tool steps across Romy's GPU + CPU connection pools!)
	synthStart := time.Now()
	for step := 0; step < 4; step++ {
		lbl := "🧠 Streaming from"
		if req.ArchitectMode && step == 0 {
			lbl = "🧠 Stage 3/3: Synthesizing with"
		} else if step > 0 {
			lbl = "🧠 Continuing with"
		}
		reply, err := runSynthesisStep(msgs, lbl)
		if err != nil {
			return CoderChatResponse{}, err
		}
		finalReply = reply
		if ctx.Err() != nil {
			break
		}

		// Parse ```romy_tool { ... } ``` tool invocations
		toolMatches := toolFenceRe.FindAllStringSubmatch(reply, -1)
		if len(toolMatches) == 0 {
			break
		}

		var toolFeedback strings.Builder
		executedAny := false
		for _, tm := range toolMatches {
			var tc agentToolCall
			if jErr := json.Unmarshal([]byte(tm[1]), &tc); jErr != nil {
				continue
			}
			executedAny = true
			sendEv(CoderStreamEvent{Event: "stage", Stage: "tool", Label: fmt.Sprintf("🔧 Running tool %s…", tc.Tool)})
			ev, apr, outTxt, usedWeb := s.execCoderTool(ctx, cm, tc)
			if usedWeb {
				webUsed = true
			}
			allTools = append(allTools, ev)
			sendEv(CoderStreamEvent{Event: "tool", Tool: &ev})
			if apr != nil {
				newApprovals = append(newApprovals, *apr)
			}
			toolFeedback.WriteString(fmt.Sprintf("\n[Tool %s (%s) ok=%v]\n%s\n", ev.Tool, ev.Args, ev.OK, truncateStr(outTxt, 3200)))
		}
		if !executedAny {
			break
		}
		msgs = append(msgs,
			connectors.ChatMessage{Role: "assistant", Content: reply},
			connectors.ChatMessage{Role: "user", Content: "Tool results:\n" + toolFeedback.String() + "\nNow summarize or continue with the next step cleanly."},
		)
	}
	if req.ArchitectMode {
		synthMS := time.Since(synthStart).Milliseconds()
		synthTag := s.computeTagForBackend(chosenBackend)
		architectStages = append(architectStages, ArchitectStage{
			Stage:      "synthesize",
			Label:      "Heavy Coder",
			BackendID:  chosenBackend,
			Model:      chosenModel,
			ComputeTag: synthTag,
			Summary:    fmt.Sprintf("%s [%s] (%.1fs)", chosenModel, nonEmptyCoder(synthTag, "CPU"), float64(synthMS)/1000.0),
			OK:         true,
			LatencyMS:  synthMS,
		})
	}

	// Stage 4 (Architect Mode): Executed Test Self-Heal Gate when verify_command is provided
	verifyCmd := strings.TrimSpace(req.VerifyCommand)
	if req.ArchitectMode && verifyCmd != "" && root != "" && ctx.Err() == nil {
		sendEv(CoderStreamEvent{Event: "stage", Stage: "verify", Label: fmt.Sprintf("🧪 Running Test Gate: %s…", verifyCmd)})
		vStart := time.Now()
		execRes, apr, vErr := cm.RunShellCommand(verifyCmd)
		vMS := time.Since(vStart).Milliseconds()
		if vErr != nil {
			architectStages = append(architectStages, ArchitectStage{
				Stage:     "verify",
				Label:     "Test Gate",
				Summary:   "Error: " + truncateStr(vErr.Error(), 120),
				OK:        false,
				LatencyMS: vMS,
			})
			allTools = append(allTools, coder.ToolEvent{
				Tool:    "architect_verify",
				Args:    verifyCmd,
				Summary: "Verify error: " + truncateStr(vErr.Error(), 80),
				OK:      false,
			})
		} else if apr != nil {
			newApprovals = append(newApprovals, *apr)
			architectStages = append(architectStages, ArchitectStage{
				Stage:     "verify",
				Label:     "Test Gate",
				Summary:   "Paused for user approval (" + apr.ID + ")",
				OK:        true,
				LatencyMS: vMS,
			})
			allTools = append(allTools, coder.ToolEvent{
				Tool:    "architect_verify",
				Args:    verifyCmd,
				Summary: "Paused for approval (" + apr.ID + ")",
				OK:      true,
			})
		} else if execRes.OK {
			architectStages = append(architectStages, ArchitectStage{
				Stage:     "verify",
				Label:     "Test Gate",
				Summary:   fmt.Sprintf("Passed (exit 0, %.1fs)", float64(vMS)/1000.0),
				Preview:   truncateStr(execRes.Output, 240),
				OK:        true,
				LatencyMS: vMS,
			})
			allTools = append(allTools, coder.ToolEvent{
				Tool:    "architect_verify",
				Args:    verifyCmd,
				Summary: fmt.Sprintf("Tests passed (exit 0, %.1fs)", float64(vMS)/1000.0),
				OK:      true,
			})
		} else {
			// Tests failed -> run 1 surgical self-heal pass through the Heavy Coder and re-verify!
			allTools = append(allTools, coder.ToolEvent{
				Tool:    "architect_verify",
				Args:    verifyCmd,
				Summary: fmt.Sprintf("Failed (exit %d) — triggering self-heal", execRes.ExitCode),
				OK:      false,
			})
			hStart := time.Now()
			healMsgs := append(append([]connectors.ChatMessage{}, msgs...),
				connectors.ChatMessage{Role: "assistant", Content: finalReply},
				connectors.ChatMessage{
					Role: "user",
					Content: fmt.Sprintf(
						"TEST GATE FAILED (`%s`, exit %d):\n```\n%s\n```\nDiagnose and fix the failing code cleanly using write_file / <canvas_update> tools, then summarize the fix.",
						verifyCmd, execRes.ExitCode, truncateStr(execRes.Output, 3200),
					),
				},
			)
			if healReply, hErr := runSynthesisStep(healMsgs, "🩹 Self-healing with"); hErr == nil {
				finalReply = healReply
				for _, tm := range toolFenceRe.FindAllStringSubmatch(healReply, -1) {
					var tc agentToolCall
					if json.Unmarshal([]byte(tm[1]), &tc) != nil {
						continue
					}
					ev, hapr, _, usedWeb := s.execCoderTool(ctx, cm, tc)
					if usedWeb {
						webUsed = true
					}
					allTools = append(allTools, ev)
					if hapr != nil {
						newApprovals = append(newApprovals, *hapr)
					}
				}
				reRes, _, reErr := cm.RunShellCommand(verifyCmd)
				hMS := time.Since(hStart).Milliseconds()
				healed := reErr == nil && reRes.OK
				summary := fmt.Sprintf("Self-heal fixed tests (exit 0, %.1fs)", float64(hMS)/1000.0)
				if !healed {
					summary = fmt.Sprintf("Self-heal attempted (exit %d, %.1fs)", reRes.ExitCode, float64(hMS)/1000.0)
				}
				architectStages = append(architectStages, ArchitectStage{
					Stage:     "self_heal",
					Label:     "Test Self-Heal",
					BackendID: chosenBackend,
					Model:     chosenModel,
					Summary:   summary,
					Preview:   truncateStr(reRes.Output, 240),
					OK:        healed,
					LatencyMS: hMS,
				})
				allTools = append(allTools, coder.ToolEvent{
					Tool:    "architect_heal",
					Args:    verifyCmd,
					Summary: summary,
					OK:      healed,
				})
			}
		}
	} else if req.ArchitectMode && verifyCmd == "" && architectSpec != "" && ctx.Err() == nil && strings.Contains(finalReply, "```") {
		// Stage 4 (Standalone Architect Mode): Fast safe syntax check + CUDA Requirements Audit
		// catches missing subcommands, broken parsers, and destructive file-rewrite bugs even
		// when no project folder or shell verify_command is configured.
		auditBackend, auditModel, auditTag := s.pickArchitectSpecTarget(ctx, pools, evals)
		if auditBackend != "" && auditModel != "" {
			sendEv(CoderStreamEvent{
				Event:   "stage",
				Stage:   "audit",
				Model:   auditModel,
				Backend: auditBackend,
				Label:   fmt.Sprintf("🔎 Stage 4: Auditing code against blueprint via %s [%s]…", auditModel, nonEmptyCoder(auditTag, "fast")),
			})
			aStart := time.Now()
			var defects []string
			if pyErr := checkPythonCodeBlocksSyntax(ctx, finalReply); pyErr != "" {
				defects = append(defects, "Python syntax error: "+pyErr)
			}
			auditCtx, auditCancel := context.WithTimeout(ctx, 120*time.Second)
			var auditPrompt strings.Builder
			auditPrompt.WriteString("You are a strict senior code auditor. Verify EVERY numbered requirement (R1, R2, ...) and EVERY forbidden-bug guard in the BLUEPRINT against the CANDIDATE IMPLEMENTATION.\n")
			auditPrompt.WriteString("Be skeptical — NEVER assume a feature works unless you see exact, correct code implementing it.\n")
			auditPrompt.WriteString("Output one line per requirement in this exact format:\n")
			auditPrompt.WriteString("R1: [OK|MISSING|BUG] — quote the exact function/line proving it, or state the exact bug.\n")
			auditPrompt.WriteString("R2: [OK|MISSING|BUG] — ...\n")
			auditPrompt.WriteString("Then on the final line output ONLY:\n")
			auditPrompt.WriteString("VERDICT: PASS  (ONLY if EVERY single requirement above is [OK] with zero missing commands, zero broken parsing, and zero destructive file bugs)\n")
			auditPrompt.WriteString("or\n")
			auditPrompt.WriteString("VERDICT: FAIL\n\n")
			auditPrompt.WriteString("BLUEPRINT:\n")
			auditPrompt.WriteString(truncateStr(architectSpec, 3000))
			auditPrompt.WriteString("\n\nCANDIDATE IMPLEMENTATION:\n")
			auditPrompt.WriteString(truncateStr(finalReply, 9500))
			temp := 0.05
			maxTok := 1000
			thinkFalse := false
			auditResp, auditErr := s.GenerateChat(auditCtx, auditBackend, connectors.ChatRequest{
				Model:       auditModel,
				Temperature: &temp,
				MaxTokens:   &maxTok,
				KeepAlive:   "15s",
				Think:       &thinkFalse,
				Messages:    []connectors.ChatMessage{{Role: "user", Content: auditPrompt.String()}},
			})
			auditCancel()
			aMS := time.Since(aStart).Milliseconds()
			auditVerdict := ""
			auditVerified := false
			if auditErr == nil {
				auditVerdict = strings.TrimSpace(thinkTagRe.ReplaceAllString(auditResp.Message.Content, ""))
				passed, verified, auditDefects := parseAuditDefects(auditVerdict)
				auditVerified = verified && passed
				if len(auditDefects) > 0 {
					defects = append(defects, auditDefects...)
				}
			}
			if len(defects) == 0 && auditErr == nil && auditVerified {
				summary := fmt.Sprintf("Passed %s [%s] blueprint audit & syntax check (%.1fs)", auditModel, nonEmptyCoder(auditTag, "fast"), float64(aMS)/1000.0)
				architectStages = append(architectStages, ArchitectStage{
					Stage:      "audit",
					Label:      "CUDA Audit",
					BackendID:  auditBackend,
					Model:      auditModel,
					ComputeTag: auditTag,
					Summary:    summary,
					Preview:    truncateStr(auditVerdict, 320),
					OK:         true,
					LatencyMS:  aMS,
				})
				te := coder.ToolEvent{Tool: "architect_audit", Args: truncateStr(auditVerdict, 600), Summary: summary, OK: true}
				allTools = append(allTools, te)
				sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
			} else if len(defects) == 0 && !auditVerified {
				summary := fmt.Sprintf("Audit inconclusive from %s [%s] (empty/unstructured response, %.1fs)", auditModel, nonEmptyCoder(auditTag, "fast"), float64(aMS)/1000.0)
				architectStages = append(architectStages, ArchitectStage{
					Stage:      "audit",
					Label:      "CUDA Audit",
					BackendID:  auditBackend,
					Model:      auditModel,
					ComputeTag: auditTag,
					Summary:    summary,
					OK:         false,
					LatencyMS:  aMS,
				})
				te := coder.ToolEvent{Tool: "architect_audit", Args: truncateStr(auditVerdict, 400), Summary: summary, OK: false}
				allTools = append(allTools, te)
				sendEv(CoderStreamEvent{Event: "tool", Tool: &te})
			} else if len(defects) > 0 && ctx.Err() == nil {
				defectReport := strings.Join(defects, "\n")
				auditSummary := fmt.Sprintf("%s [%s] flagged defects — running surgical self-heal (%.1fs)", auditModel, nonEmptyCoder(auditTag, "fast"), float64(aMS)/1000.0)
				architectStages = append(architectStages, ArchitectStage{
					Stage:      "audit",
					Label:      "CUDA Audit",
					BackendID:  auditBackend,
					Model:      auditModel,
					ComputeTag: auditTag,
					Summary:    auditSummary,
					Preview:    truncateStr(defectReport, 320),
					OK:         false,
					LatencyMS:  aMS,
				})
				te := coder.ToolEvent{Tool: "architect_audit", Args: truncateStr(defectReport, 400), Summary: auditSummary, OK: false}
				allTools = append(allTools, te)
				sendEv(CoderStreamEvent{Event: "tool", Tool: &te})

				hStart := time.Now()
				sendEv(CoderStreamEvent{Event: "delta", Delta: "\n\n---\n### 🩹 Architect Self-Heal (Fixing Audited Defects)\n\n", Model: chosenModel, Backend: chosenBackend})
				healMsgs := append(append([]connectors.ChatMessage{}, msgs...),
					connectors.ChatMessage{Role: "assistant", Content: finalReply},
					connectors.ChatMessage{
						Role: "user",
						Content: fmt.Sprintf(
							"CODE AUDIT FAILED with these concrete defects:\n%s\n\nRewrite the COMPLETE, corrected, directly runnable code fixing EVERY single defect above while keeping all working parts intact.",
							truncateStr(defectReport, 2600),
						),
					},
				)
				if healReply, hErr := runSynthesisStep(healMsgs, "🩹 Stage 4b: Self-healing with"); hErr == nil && strings.TrimSpace(healReply) != "" {
					finalReply = healReply
					hMS := time.Since(hStart).Milliseconds()
					healOK := checkPythonCodeBlocksSyntax(ctx, finalReply) == ""
					healSummary := fmt.Sprintf("Self-healed audited defects via %s (%.1fs)", chosenModel, float64(hMS)/1000.0)
					architectStages = append(architectStages, ArchitectStage{
						Stage:     "self_heal",
						Label:     "Audit Self-Heal",
						BackendID: chosenBackend,
						Model:     chosenModel,
						Summary:   healSummary,
						OK:        healOK,
						LatencyMS: hMS,
					})
					hte := coder.ToolEvent{Tool: "architect_heal", Summary: healSummary, OK: healOK}
					allTools = append(allTools, hte)
					sendEv(CoderStreamEvent{Event: "tool", Tool: &hte})
				}
			}
		}
	}

	// Capture turn into Layer 1 Transient Context so romy-learn can distill durable
	// project architecture, preferences, and new Topic Knowledge Bases automatically.
	if eng != nil && !req.DisableMemory {
		eng.RecordTurn(sessionID, "user", prompt, "code.assist")
		if strings.TrimSpace(finalReply) != "" {
			eng.RecordTurn(sessionID, "assistant", finalReply, chosenModel)
		}
	}

	assistantMsg := cm.AppendMessage(coder.ChatMessage{
		Role:       "assistant",
		Content:    finalReply,
		Model:      chosenModel,
		ToolEvents: allTools,
		Approvals:  newApprovals,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	})

	st := cm.Status()
	out := CoderChatResponse{
		OK:               true,
		Message:          assistantMsg,
		Canvas:           st.Canvas,
		PendingApprovals: st.PendingApprovals,
		BackendID:        chosenBackend,
		Model:            chosenModel,
		RouteLabel:       routeLabel,
		WebBridgeUsed:    webUsed,
		CleanupUsed:      cleanupUsed,
		CleanedPrompt:    cleanedPrompt,
		RecalledContext:  recalledHits,
		ArchitectUsed:    req.ArchitectMode,
		ArchitectStages:  architectStages,
	}
	sendEv(CoderStreamEvent{Event: "done", Done: &out})
	return out, nil
}

func (s *Service) execCoderTool(ctx context.Context, cm *coder.Manager, tc agentToolCall) (coder.ToolEvent, *coder.PendingApproval, string, bool) {
	tool := strings.ToLower(strings.TrimSpace(tc.Tool))
	switch tool {
	case "list_files":
		tree, err := cm.ListTree(tc.Path, 3)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		raw, _ := json.MarshalIndent(tree, "", "  ")
		return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: fmt.Sprintf("Listed %d top-level entries", len(tree)), OK: true}, nil, string(raw), false

	case "read_file":
		content, rel, _, err := cm.ReadFile(tc.Path)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		return coder.ToolEvent{Tool: tool, Args: rel, Summary: fmt.Sprintf("Read %d bytes", len(content)), OK: true}, nil, content, false

	case "search_code":
		hits, err := cm.Search(tc.Query, 40)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Query, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		raw, _ := json.MarshalIndent(hits, "", "  ")
		return coder.ToolEvent{Tool: tool, Args: tc.Query, Summary: fmt.Sprintf("Found %d match(es)", len(hits)), OK: true}, nil, string(raw), false

	case "write_file":
		rel, err := cm.WriteFile(tc.Path, tc.Content)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		_, _ = cm.UpdateCanvas(rel, "", "", tc.Content, "", 0, "llm", false)
		return coder.ToolEvent{Tool: tool, Args: rel, Summary: fmt.Sprintf("Wrote %d bytes to %s & synced Canvas", len(tc.Content), rel), OK: true}, nil, "Saved " + rel, false

	case "update_canvas":
		doc, err := cm.UpdateCanvas(tc.Path, "", "", tc.Content, "", 0, "llm", tc.Save)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		return coder.ToolEvent{Tool: tool, Args: nonEmptyCoder(doc.Path, doc.Title), Summary: fmt.Sprintf("Canvas rev %d updated (save=%v)", doc.Revision, tc.Save), OK: true}, nil, "Canvas updated", false

	case "git_status":
		st, err := cm.GitStatus()
		if err != nil {
			return coder.ToolEvent{Tool: tool, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		raw, _ := json.MarshalIndent(st, "", "  ")
		return coder.ToolEvent{Tool: tool, Summary: fmt.Sprintf("Branch %s (%d changed)", st.Branch, len(st.Files)), OK: true}, nil, string(raw), false

	case "git_diff":
		diff, err := cm.GitDiff(tc.Path, false)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		if strings.TrimSpace(diff) == "" {
			diff = "(no unstaged diff)"
		}
		return coder.ToolEvent{Tool: tool, Args: tc.Path, Summary: fmt.Sprintf("Diff %d bytes", len(diff)), OK: true}, nil, diff, false

	case "git_log":
		commits, err := cm.GitLog(12)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		raw, _ := json.MarshalIndent(commits, "", "  ")
		return coder.ToolEvent{Tool: tool, Summary: fmt.Sprintf("Loaded %d commits", len(commits)), OK: true}, nil, string(raw), false

	case "git_commit":
		res, err := cm.GitCommitAll(tc.Message, tc.Paths)
		if err != nil || !res.OK {
			msg := res.Output
			if err != nil {
				msg = err.Error() + "\n" + msg
			}
			return coder.ToolEvent{Tool: tool, Args: tc.Message, Summary: "Commit failed", OK: false}, nil, msg, false
		}
		return coder.ToolEvent{Tool: tool, Args: tc.Message, Summary: "Committed locally", OK: true}, nil, res.Output, false

	case "git_push":
		apr := cm.QueueGitPush(tc.Remote, tc.Branch)
		return coder.ToolEvent{Tool: tool, Args: strings.Join(apr.Command, " "), Summary: "Paused for user approval (" + apr.ID + ")", OK: true}, &apr, "Approval required before pushing to GitHub: " + apr.Summary, false

	case "git_pull":
		apr := cm.QueueGitPull(tc.Remote, tc.Branch)
		return coder.ToolEvent{Tool: tool, Args: strings.Join(apr.Command, " "), Summary: "Paused for user approval (" + apr.ID + ")", OK: true}, &apr, "Approval required before pulling from GitHub: " + apr.Summary, false

	case "run_command":
		execRes, apr, err := cm.RunShellCommand(tc.Command)
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Command, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		if apr != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Command, Summary: "Paused for user approval (" + apr.ID + ")", OK: true}, apr, "Approval required before running risky command: " + apr.Summary, false
		}
		return coder.ToolEvent{Tool: tool, Args: tc.Command, Summary: fmt.Sprintf("Exit %d", execRes.ExitCode), OK: execRes.OK}, nil, execRes.Output, false

	case "web_search":
		wbRes, err := s.QueryWebBridge(ctx, webacquire.WebBridgeRequest{
			Query:         tc.Query,
			Mode:          "search",
			MaxResults:    5,
			RequireTunnel: true,
		})
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Query, Summary: err.Error(), OK: false}, nil, err.Error(), true
		}
		summary := formatWebBridgeHits(wbRes)
		return coder.ToolEvent{Tool: tool, Args: tc.Query, Summary: fmt.Sprintf("WebBridge: %d result(s)", len(wbRes.Hits)), OK: true}, nil, summary, true

	case "save_knowledge":
		eng := s.memoryEngine()
		if eng == nil || eng.Know() == nil {
			return coder.ToolEvent{Tool: tool, Args: tc.Collection, Summary: "Knowledge store not initialized", OK: false}, nil, "romy-know is not initialized", false
		}
		col := strings.TrimSpace(tc.Collection)
		if col == "" {
			col = "learned"
		}
		title := strings.TrimSpace(tc.Title)
		if title == "" {
			title = "Romy Code Note"
		}
		content := strings.TrimSpace(tc.Content)
		if content == "" {
			return coder.ToolEvent{Tool: tool, Args: col, Summary: "content is required", OK: false}, nil, "save_knowledge requires non-empty content", false
		}
		enabled := true
		_, _ = eng.Know().UpsertCollection(memory.KnowledgeCollectionInput{
			Name:    col,
			Tags:    tc.Tags,
			Enabled: &enabled,
		})
		doc, changed, err := eng.Know().Ingest(memory.KnowledgeIngestInput{
			Collection: col,
			Title:      title,
			Content:    content,
			SourceType: "coder_note",
			SourceRef:  nonEmptyCoder(cm.WorkspaceRoot(), "romy-code"),
			Tags:       tc.Tags,
			ChangeNote: "Saved by Romy Code workspace agent",
			Provenance: "romy-code:save_knowledge",
		})
		if err != nil {
			return coder.ToolEvent{Tool: tool, Args: col, Summary: err.Error(), OK: false}, nil, err.Error(), false
		}
		return coder.ToolEvent{
			Tool:    tool,
			Args:    col + " · " + title,
			Summary: fmt.Sprintf("Saved to KB %q (%s, changed=%v)", col, doc.ID, changed),
			OK:      true,
		}, nil, fmt.Sprintf("Saved knowledge document %s in topic %q.", doc.ID, col), false

	default:
		return coder.ToolEvent{Tool: tool, Summary: "Unknown tool", OK: false}, nil, "Unknown tool: " + tool, false
	}
}

func nonEmptyCoder(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n...[truncated]"
}

func formatWebBridgeHits(res webacquire.WebBridgeResult) string {
	var b strings.Builder
	for i, h := range res.Hits {
		b.WriteString(fmt.Sprintf("%d. %s", i+1, h.Title))
		if h.URL != "" {
			b.WriteString(" (" + h.URL + ")")
		}
		b.WriteString("\n   " + strings.TrimSpace(h.Snippet) + "\n")
	}
	return b.String()
}

var pythonFenceBlockRe = regexp.MustCompile("(?s)```(?:python|py)\\s*\\n(.*?)```")

// checkPythonCodeBlocksSyntax safely AST-parses any fenced ```python code blocks
// via isolated `python3 -I` (zero code execution). Returns "" when valid or when
// python3 is unavailable / no Python blocks exist.
func checkPythonCodeBlocksSyntax(ctx context.Context, markdown string) string {
	matches := pythonFenceBlockRe.FindAllStringSubmatch(markdown, -1)
	if len(matches) == 0 {
		return ""
	}
	if _, err := exec.LookPath("python3"); err != nil {
		return ""
	}
	for i, m := range matches {
		src := strings.TrimSpace(m[1])
		if src == "" {
			continue
		}
		pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(pCtx, "python3", "-I", "-c", "import ast, sys; ast.parse(sys.stdin.read())")
		cmd.Stdin = strings.NewReader(src)
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			detail := strings.TrimSpace(string(out))
			if detail == "" {
				detail = err.Error()
			}
			return fmt.Sprintf("code block #%d: %s", i+1, truncateStr(detail, 260))
		}
	}
	return ""
}

// parseAuditDefects inspects a line-by-line R1..Rn audit report and returns
// (passed, verified, defects). It strips Markdown bold/code formatting so
// lines like "**R2:** [MISSING]" are always caught, blocks rubber-stamp PASS
// whenever any requirement is flagged MISSING/BUG, and returns verified=false
// when the report is empty or lacks any explicit PASS/OK confirmation.
func parseAuditDefects(report string) (passed bool, verified bool, defects []string) {
	trimmed := strings.TrimSpace(report)
	if trimmed == "" {
		return false, false, nil
	}
	explicitFail := false
	explicitPass := false
	okCount := 0
	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		plain := strings.NewReplacer("*", "", "`", "").Replace(line)
		plain = strings.TrimSpace(strings.TrimLeft(plain, "-• "))
		upper := strings.ToUpper(plain)
		if strings.HasPrefix(upper, "VERDICT:") {
			if strings.Contains(upper, "FAIL") {
				explicitFail = true
			} else if strings.Contains(upper, "PASS") {
				explicitPass = true
			}
			continue
		}
		if upper == "PASS" {
			explicitPass = true
			continue
		}
		if strings.HasPrefix(upper, "FAIL:") || upper == "FAIL" {
			explicitFail = true
			if rest := strings.TrimSpace(plain[min(len(plain), 5):]); rest != "" {
				defects = append(defects, rest)
			}
			continue
		}
		if strings.Contains(upper, "[MISSING]") || strings.Contains(upper, "[BUG]") ||
			strings.Contains(upper, ": MISSING") || strings.Contains(upper, ": BUG") ||
			strings.Contains(upper, " - MISSING") || strings.Contains(upper, " - BUG") {
			defects = append(defects, plain)
			continue
		}
		if strings.Contains(upper, "[OK]") || strings.Contains(upper, ": OK") {
			okCount++
		}
	}
	if explicitFail && len(defects) == 0 {
		defects = append(defects, trimmed)
	}
	verified = explicitPass || explicitFail || okCount > 0 || len(defects) > 0
	passed = verified && !explicitFail && len(defects) == 0
	return passed, verified, defects
}
