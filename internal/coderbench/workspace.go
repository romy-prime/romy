package coderbench

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Workspace struct {
	root string
}

type TestResult struct {
	OK       bool   `json:"ok"`
	Output   string `json:"output"`
	Duration time.Duration `json:"duration"`
}

var patchPathRE = regexp.MustCompile(`(?m)^(?:---|+++) [ab]/([^s]+)`)

const plannerSource = `package planner

// Plan returns packages in dependency-first installation order.
// BUG: this implementation returns alphabetically sorted packages and ignores dependencies.
func Plan(graph map[string][]string) ([]string, error) {
	out := make([]string, 0, len(graph))
	for name := range graph {
		out = append(out, name)
	}
	return out, nil
}
`

const plannerTests = `package planner

import (
	"reflect"
	"testing"
)

func TestPlanDependencyOrder(t *testing.T) {
	got, err := Plan(map[string][]string{
		"romy": {"core", "ui"},
		"ui": {"core"},
		"core": {},
	})
	want := []string{"core", "ui", "romy"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Plan() = %v, %v; want %v, nil", got, err, want)
	}
}

func TestPlanDeterministicTieBreak(t *testing.T) {
	got, err := Plan(map[string][]string{"z": {}, "a": {}, "m": {}})
	want := []string{"a", "m", "z"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Plan() = %v, %v; want %v, nil", got, err, want)
	}
}

func TestPlanDuplicateEdges(t *testing.T) {
	got, err := Plan(map[string][]string{"app": {"lib", "lib"}, "lib": {}})
	want := []string{"lib", "app"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Plan() = %v, %v; want %v, nil", got, err, want)
	}
}

func TestPlanUnknownDependency(t *testing.T) {
	if _, err := Plan(map[string][]string{"app": {"missing"}}); err == nil {
		t.Fatal("expected unknown dependency error")
	}
}

func TestPlanCycle(t *testing.T) {
	if _, err := Plan(map[string][]string{"a": {"b"}, "b": {"a"}}); err == nil {
		t.Fatal("expected dependency cycle error")
	}
}

func TestPlanDoesNotMutateInput(t *testing.T) {
	graph := map[string][]string{"app": {"lib"}, "lib": {}}
	before := map[string][]string{"app": {"lib"}, "lib": {}}
	_, _ = Plan(graph)
	if !reflect.DeepEqual(graph, before) {
		t.Fatalf("Plan mutated input: %#v", graph)
	}
}
`

func Create() (*Workspace, error) {
	root, err := os.MkdirTemp("", "romy-coder-bench-*")
	if err != nil {
		return nil, err
	}
	w := &Workspace{root: root}
	cleanup := func(err error) (*Workspace, error) {
		_ = os.RemoveAll(root)
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module romybench

go 1.23
"), 0o600); err != nil {
		return cleanup(err)
	}
	if err := os.WriteFile(filepath.Join(root, "planner.go"), []byte(plannerSource), 0o600); err != nil {
		return cleanup(err)
	}
	if err := os.WriteFile(filepath.Join(root, "planner_test.go"), []byte(plannerTests), 0o600); err != nil {
		return cleanup(err)
	}
	for _, argv := range [][]string{
		{"git", "init", "-q"},
		{"git", "config", "user.email", "romy-benchmark@localhost"},
		{"git", "config", "user.name", "Romy Benchmark"},
		{"git", "add", "go.mod", "planner.go", "planner_test.go"},
		{"git", "commit", "-qm", "benchmark fixture"},
	} {
		if _, err := w.run(context.Background(), 10*time.Second, argv, nil); err != nil {
			return cleanup(fmt.Errorf("initialize benchmark repository: %w", err))
		}
	}
	return w, nil
}

func (w *Workspace) Root() string { return w.root }

func (w *Workspace) Close() error {
	if w == nil || w.root == "" {
		return nil
	}
	return os.RemoveAll(w.root)
}

func (w *Workspace) Source() (string, error) {
	raw, err := os.ReadFile(filepath.Join(w.root, "planner.go"))
	return string(raw), err
}

func (w *Workspace) ApplyPatch(ctx context.Context, patch string) error {
	paths := patchPathRE.FindAllStringSubmatch(patch, -1)
	if len(paths) < 2 || len(paths)%2 != 0 {
		return fmt.Errorf("patch must contain a unified diff for an existing file")
	}
	for _, match := range paths {
		p := filepath.ToSlash(filepath.Clean(match[1]))
		if p != "planner.go" {
			return fmt.Errorf("patch rejected: only planner.go may be changed (got %q)", p)
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := w.run(checkCtx, 10*time.Second, []string{"git", "apply", "--check", "-"}, strings.NewReader(patch)); err != nil {
		return fmt.Errorf("patch validation failed: %w", err)
	}
	applyCtx, applyCancel := context.WithTimeout(ctx, 10*time.Second)
	defer applyCancel()
	if _, err := w.run(applyCtx, 10*time.Second, []string{"git", "apply", "-"}, strings.NewReader(patch)); err != nil {
		return fmt.Errorf("patch application failed: %w", err)
	}
	return nil
}

func (w *Workspace) RunTests(ctx context.Context) TestResult {
	start := time.Now()
	res, err := w.run(ctx, 90*time.Second, []string{"go", "test", "-count=1", "./..."}, nil)
	out := res
	if err != nil {
		out = strings.TrimSpace(out + "
" + err.Error())
	}
	return TestResult{OK: err == nil, Output: truncate(out, 12000), Duration: time.Since(start)}
}

func (w *Workspace) run(ctx context.Context, timeout time.Duration, argv []string, stdin *strings.Reader) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = w.root
	cmd.Env = append(os.Environ(),
		"GOTOOLCHAIN=local",
		"GOWORK=off",
		"GOPROXY=off",
		"GOSUMDB=off",
		"GOENV=off",
	)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	return output.String(), err
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "
...[truncated]"
}
