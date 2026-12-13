package coder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePathJailAndCanvasSync(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	outside := filepath.Join(tmp, "secret.txt")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(filepath.Join(tmp, "state"))
	m.bridgeURL = "" // direct in-process test
	root, err := m.SetWorkspaceRoot(ws)
	if err != nil {
		t.Fatalf("SetWorkspaceRoot failed: %v", err)
	}
	if root == "" {
		t.Fatal("expected resolved root")
	}

	// Path traversal escape must be strictly blocked
	if _, _, err := m.SafePath("../secret.txt"); err == nil {
		t.Fatal("expected path traversal ../secret.txt to be denied")
	}
	if _, _, err := m.SafePath(outside); err == nil {
		t.Fatal("expected absolute path outside workspace to be denied")
	}

	// Write & read inside workspace
	rel, err := m.WriteFile("src/hello.go", "package main\nfunc main() {}\n")
	if err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if rel != "src/hello.go" {
		t.Fatalf("expected rel src/hello.go, got %q", rel)
	}

	// Open in shared Canvas & update collaboratively from LLM -> save to disk
	doc, err := m.OpenFileInCanvas("src/hello.go", "user")
	if err != nil {
		t.Fatalf("OpenFileInCanvas failed: %v", err)
	}
	if doc.Language != "go" || doc.Dirty {
		t.Fatalf("unexpected canvas state: %+v", doc)
	}

	updated, err := m.UpdateCanvas("src/hello.go", "", "", "package main\n// updated by LLM\nfunc main() {}\n", "", 2, "llm", true)
	if err != nil {
		t.Fatalf("UpdateCanvas save failed: %v", err)
	}
	if updated.UpdatedBy != "llm" || updated.Dirty {
		t.Fatalf("expected clean saved canvas by llm, got %+v", updated)
	}

	hits, err := m.Search("updated by LLM", 10)
	if err != nil || len(hits) != 1 || hits[0].Path != "src/hello.go" {
		t.Fatalf("expected 1 search hit, got %+v err=%v", hits, err)
	}
}

func TestApprovalGateAndGitWorkflow(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "gitrepo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	m := NewManager(filepath.Join(tmp, "state"))
	m.bridgeURL = ""
	if _, err := m.SetWorkspaceRoot(ws); err != nil {
		t.Fatal(err)
	}

	// Verify git push & risky shell commands pause behind Approval Gate
	safe, _, _ := IsSafeAutoCommand([]string{"git", "status"})
	if !safe {
		t.Fatal("git status must be auto-safe")
	}
	safePush, riskPush, _ := IsSafeAutoCommand([]string{"git", "push", "origin", "main"})
	if safePush || riskPush != "medium" {
		t.Fatalf("git push must require approval (medium), got safe=%v risk=%s", safePush, riskPush)
	}
	safeForce, riskForce, _ := IsSafeAutoCommand([]string{"git", "push", "--force", "origin", "main"})
	if safeForce || riskForce != "high" {
		t.Fatalf("git push --force must require high-risk approval, got safe=%v risk=%s", safeForce, riskForce)
	}

	// Risky shell command queues approval instead of running
	execRes, pending, err := m.RunShellCommand("rm -rf ./tmp_test_dir")
	if err != nil {
		t.Fatal(err)
	}
	if execRes != nil || pending == nil || pending.Status != "pending" {
		t.Fatalf("expected pending approval for rm -rf, got exec=%+v pending=%+v", execRes, pending)
	}
	rej, err := m.RejectApproval(pending.ID)
	if err != nil || rej.Status != "rejected" {
		t.Fatalf("expected rejected status, got %+v err=%v", rej, err)
	}

	// Real local git init + commit inside locked workspace
	if _, err := exec.LookPath("git"); err == nil {
		for _, argv := range [][]string{
			{"git", "init"},
			{"git", "config", "user.email", "test@romy.local"},
			{"git", "config", "user.name", "Romy Test"},
		} {
			if res, err := m.RunArgvDirect(argv, 0); err != nil || !res.OK {
				t.Fatalf("setup %v failed: %v %s", argv, err, res.Output)
			}
		}
		if _, err := m.WriteFile("README.md", "# Test Repo\n"); err != nil {
			t.Fatal(err)
		}
		st, err := m.GitStatus()
		if err != nil || !st.IsRepo || st.Clean || len(st.Files) == 0 {
			t.Fatalf("expected dirty git repo, got %+v err=%v", st, err)
		}
		res, err := m.GitCommitAll("initial commit", nil)
		if err != nil || !res.OK {
			t.Fatalf("GitCommitAll failed: %v %s", err, res.Output)
		}
		commits, err := m.GitLog(5)
		if err != nil || len(commits) != 1 || !strings.Contains(commits[0].Subject, "initial commit") {
			t.Fatalf("expected 1 commit in log, got %+v err=%v", commits, err)
		}
	}
}
