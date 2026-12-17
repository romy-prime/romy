package coderbench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const workingSource = `package planner

import (
	"fmt"
	"sort"
)

func Plan(graph map[string][]string) ([]string, error) {
	indegree := make(map[string]int, len(graph))
	dependents := make(map[string][]string, len(graph))
	for name := range graph {
		indegree[name] = 0
	}
	for name, deps := range graph {
		seen := make(map[string]bool)
		for _, dep := range deps {
			if _, ok := graph[dep]; !ok {
				return nil, fmt.Errorf("unknown dependency %q of %q", dep, name)
			}
			if seen[dep] {
				continue
			}
			seen[dep] = true
			indegree[name]++
			dependents[dep] = append(dependents[dep], name)
		}
	}
	ready := make([]string, 0, len(graph))
	for name, degree := range indegree {
		if degree == 0 {
			ready = append(ready, name)
		}
	}
	sort.Strings(ready)
	order := make([]string, 0, len(graph))
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		order = append(order, name)
		for _, child := range dependents[name] {
			indegree[child]--
			if indegree[child] == 0 {
				ready = append(ready, child)
				sort.Strings(ready)
			}
		}
	}
	if len(order) != len(graph) {
		return nil, fmt.Errorf("dependency cycle detected")
	}
	return order, nil
}
`

func TestDisposableRepositoryStartsFailingAndCanBeFixed(t *testing.T) {
	w, err := Create()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	baseline := w.RunTests(ctx)
	if baseline.OK {
		t.Fatal("fixture must fail before the model's repair")
	}
	if !strings.Contains(baseline.Output, "FAIL") {
		t.Fatalf("expected failing baseline test output, got: %s", baseline.Output)
	}

	if err := os.WriteFile(filepath.Join(w.Root(), "planner.go"), []byte(workingSource), 0o600); err != nil {
		t.Fatal(err)
	}
	patch, err := w.run(ctx, 10*time.Second, []string{"git", "diff", "--", "planner.go"}, nil)
	if err != nil || strings.TrimSpace(patch) == "" {
		t.Fatalf("generate fixture repair patch: %s (%v)", patch, err)
	}
	if _, err := w.run(ctx, 10*time.Second, []string{"git", "checkout", "--", "planner.go"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.ApplyPatch(ctx, patch); err != nil {
		t.Fatalf("apply working patch: %v", err)
	}
	fixed := w.RunTests(ctx)
	if !fixed.OK {
		t.Fatalf("expected fixed fixture to pass, got: %s", fixed.Output)
	}
}

func TestPatchCannotModifyTestsOrEscapeWorkspace(t *testing.T) {
	w, err := Create()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	unsafe := `diff --git a/planner_test.go b/planner_test.go
--- a/planner_test.go
+++ b/planner_test.go
@@ -1 +1 @@
-a
+b
`
	if err := w.ApplyPatch(context.Background(), unsafe); err == nil {
		t.Fatal("expected test-file modification to be rejected")
	}
	traversal := `diff --git a/../outside.go b/../outside.go
--- a/../outside.go
+++ b/../outside.go
@@ -1 +1 @@
-a
+b
`
	if err := w.ApplyPatch(context.Background(), traversal); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
}
