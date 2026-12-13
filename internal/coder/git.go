package coder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// GitFileStatus represents one changed/untracked entry from `git status --porcelain`.
type GitFileStatus struct {
	Path   string `json:"path"`
	Status string `json:"status"` // M, A, D, ??, etc.
	Staged bool   `json:"staged"`
}

// GitCommit summarizes one commit from `git log`.
type GitCommit struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

// GitStatus summarizes repository state for the locked workspace.
type GitStatus struct {
	IsRepo    bool            `json:"is_repo"`
	Branch    string          `json:"branch"`
	RemoteURL string          `json:"remote_url,omitempty"`
	Ahead     int             `json:"ahead"`
	Behind    int             `json:"behind"`
	Clean     bool            `json:"clean"`
	Files     []GitFileStatus `json:"files"`
	Branches  []string        `json:"branches,omitempty"`
	GHAuthed  bool            `json:"gh_authed"`
}

// CommandResult captures stdout/stderr and exit code for local workspace commands.
type CommandResult struct {
	Command  []string `json:"command"`
	Output   string   `json:"output"`
	ExitCode int      `json:"exit_code"`
	OK       bool     `json:"ok"`
}

func (m *Manager) pingBridge() bool {
	if m.bridgeURL == "" {
		return false
	}
	cli := &http.Client{Timeout: 450 * time.Millisecond}
	resp, err := cli.Get(m.bridgeURL + "/health")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (m *Manager) shouldProxyWrite() bool {
	if m.bridgeURL == "" {
		return false
	}
	if m.pingBridge() {
		return true
	}
	return false
}

func (m *Manager) bridgeWriteFile(workspaceRoot, relPath, content string) error {
	payload, _ := json.Marshal(map[string]string{
		"workspace_root": workspaceRoot,
		"path":           relPath,
		"content":        content,
	})
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Post(m.bridgeURL+"/exec/write", "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("user-bridge write failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var er map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&er)
		return fmt.Errorf("user-bridge write error: %v", er["error"])
	}
	return nil
}

func (m *Manager) bridgeRunCommand(workspaceRoot string, argv []string, timeoutSec int) (CommandResult, error) {
	payload, _ := json.Marshal(map[string]any{
		"workspace_root": workspaceRoot,
		"argv":           argv,
		"timeout_sec":    timeoutSec,
	})
	cli := &http.Client{Timeout: time.Duration(timeoutSec+5) * time.Second}
	resp, err := cli.Post(m.bridgeURL+"/exec/cmd", "application/json", bytes.NewReader(payload))
	if err != nil {
		return CommandResult{}, fmt.Errorf("user-bridge command failed: %w", err)
	}
	defer resp.Body.Close()
	var res CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return CommandResult{}, err
	}
	return res, nil
}

// RunArgvDirect executes argv strictly inside WorkspaceRoot (or via user-bridge as h3x).
func (m *Manager) RunArgvDirect(argv []string, timeout time.Duration) (CommandResult, error) {
	root := m.WorkspaceRoot()
	if root == "" {
		return CommandResult{}, errors.New("no workspace directory selected")
	}
	if len(argv) == 0 {
		return CommandResult{}, errors.New("empty command")
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if m.shouldProxyWrite() {
		return m.bridgeRunCommand(root, argv, int(timeout.Seconds()))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			return CommandResult{Command: argv, Output: out.String() + "\n" + err.Error(), ExitCode: 1, OK: false}, err
		}
	}
	txt := out.String()
	if len(txt) > 64*1024 {
		txt = txt[:64*1024] + "\n...[truncated]"
	}
	return CommandResult{
		Command:  argv,
		Output:   txt,
		ExitCode: exitCode,
		OK:       exitCode == 0,
	}, nil
}

// IsSafeAutoCommand classifies whether a command is safe to auto-run inside the workspace
// under the `workspace_approve_risky` policy.
func IsSafeAutoCommand(argv []string) (safe bool, riskLevel string, reason string) {
	if len(argv) == 0 {
		return false, "high", "empty command"
	}
	bin := argv[0]
	joined := strings.ToLower(strings.Join(argv, " "))

	// Never auto-run destructive or remote-mutating git operations
	if bin == "git" && len(argv) >= 2 {
		sub := strings.ToLower(argv[1])
		switch sub {
		case "status", "diff", "log", "branch", "rev-parse", "show", "remote", "fetch", "ls-files":
			return true, "low", "read-only git inspection"
		case "add", "commit":
			return true, "low", "local workspace git commit"
		case "push":
			if strings.Contains(joined, "--force") || strings.Contains(joined, " -f") {
				return false, "high", "force push rewrites remote GitHub history"
			}
			return false, "medium", "pushes commits to remote GitHub repository"
		case "pull", "merge", "rebase", "checkout", "switch", "reset", "clean", "stash":
			lvl := "medium"
			if sub == "reset" || sub == "clean" {
				lvl = "high"
			}
			return false, lvl, fmt.Sprintf("git %s mutates working tree or branch history", sub)
		default:
			return false, "medium", fmt.Sprintf("git %s requires approval", sub)
		}
	}

	if bin == "gh" {
		if len(argv) >= 3 && (argv[2] == "status" || argv[2] == "list" || argv[2] == "view") {
			return true, "low", "read-only GitHub CLI query"
		}
		return false, "medium", "GitHub CLI write action requires approval"
	}

	// Safe read-only / test runners inside the workspace
	switch bin {
	case "ls", "cat", "head", "tail", "wc", "find", "grep", "rg", "pwd", "which":
		return true, "low", "read-only inspection"
	case "go":
		if len(argv) >= 2 && (argv[1] == "test" || argv[1] == "vet" || argv[1] == "build" || argv[1] == "version" || argv[1] == "list") {
			return true, "low", "local Go build/test"
		}
	case "pytest":
		return true, "low", "local Python test run"
	case "python3":
		if strings.Contains(joined, "-m unittest") || strings.Contains(joined, "-m py_compile") || strings.Contains(joined, "-m pytest") {
			return true, "low", "local Python compile/test"
		}
	case "npm":
		if len(argv) >= 2 && (argv[1] == "test" || (argv[1] == "run" && len(argv) >= 3 && (argv[2] == "test" || argv[2] == "build" || argv[2] == "lint"))) {
			return true, "low", "local npm test/build"
		}
	}

	// Shell wrappers / destructive binaries ALWAYS require approval
	for _, danger := range []string{"rm ", "rm\t", "sudo", "dd ", "mkfs", "chmod", "chown", "curl ", "wget ", "git push", "git reset", "git clean"} {
		if strings.Contains(joined, danger) {
			return false, "high", "potentially destructive or external command"
		}
	}
	return false, "medium", "shell command requires approval under workspace_approve_risky policy"
}

// QueueApproval creates a pending approval card for a risky operation.
func (m *Manager) QueueApproval(action, summary string, argv []string, riskLevel string) PendingApproval {
	if riskLevel == "" {
		riskLevel = "medium"
	}
	a := &PendingApproval{
		ID:        newID("apr"),
		Action:    action,
		Summary:   summary,
		Command:   append([]string(nil), argv...),
		WorkDir:   m.WorkspaceRoot(),
		RiskLevel: riskLevel,
		Status:    "pending",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.mu.Lock()
	m.approvals[a.ID] = a
	m.approvalOrder = append(m.approvalOrder, a.ID)
	if len(m.approvalOrder) > 50 {
		old := m.approvalOrder[0]
		m.approvalOrder = m.approvalOrder[1:]
		delete(m.approvals, old)
	}
	cp := *a
	m.mu.Unlock()
	return cp
}

// ApproveAndRun approves a pending risky command and executes it inside the locked workspace.
func (m *Manager) ApproveAndRun(approvalID string) (PendingApproval, error) {
	m.mu.Lock()
	a, ok := m.approvals[approvalID]
	if !ok {
		m.mu.Unlock()
		return PendingApproval{}, fmt.Errorf("approval %q not found", approvalID)
	}
	if a.Status != "pending" {
		cp := *a
		m.mu.Unlock()
		return cp, nil
	}
	a.Status = "approved"
	argv := append([]string(nil), a.Command...)
	m.mu.Unlock()

	res, err := m.RunArgvDirect(argv, 180*time.Second)

	m.mu.Lock()
	a.Output = res.Output
	a.ExitCode = res.ExitCode
	a.ResolvedAt = time.Now().UTC().Format(time.RFC3339)
	if err != nil || !res.OK {
		a.Status = "failed"
		if err != nil && a.Output == "" {
			a.Output = err.Error()
		}
	} else {
		a.Status = "executed"
	}
	cp := *a
	m.mu.Unlock()
	return cp, nil
}

// RejectApproval marks a pending risky command rejected without executing it.
func (m *Manager) RejectApproval(approvalID string) (PendingApproval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[approvalID]
	if !ok {
		return PendingApproval{}, fmt.Errorf("approval %q not found", approvalID)
	}
	if a.Status == "pending" {
		a.Status = "rejected"
		a.ResolvedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return *a, nil
}

// RunShellCommand executes a workspace command immediately if safe, or queues a PendingApproval if risky.
func (m *Manager) RunShellCommand(commandLine string) (executed *CommandResult, pending *PendingApproval, err error) {
	line := strings.TrimSpace(commandLine)
	if line == "" {
		return nil, nil, errors.New("command is required")
	}
	// If simple argv without shell metacharacters, classify directly; otherwise wrap in bash -lc and require approval
	hasMeta := strings.ContainsAny(line, "|;&><`$()")
	if !hasMeta {
		argv := strings.Fields(line)
		safe, risk, reason := IsSafeAutoCommand(argv)
		if safe {
			res, rErr := m.RunArgvDirect(argv, 90*time.Second)
			return &res, nil, rErr
		}
		apr := m.QueueApproval("shell", fmt.Sprintf("Run `%s` (%s)", line, reason), argv, risk)
		return nil, &apr, nil
	}
	_, risk, reason := IsSafeAutoCommand([]string{"bash", "-lc", line})
	apr := m.QueueApproval("shell", fmt.Sprintf("Run shell `%s` (%s)", line, reason), []string{"bash", "-lc", line}, risk)
	return nil, &apr, nil
}

// GitStatus inspects branch, remote, ahead/behind, modified files, and GitHub CLI auth.
func (m *Manager) GitStatus() (GitStatus, error) {
	res, err := m.RunArgvDirect([]string{"git", "rev-parse", "--is-inside-work-tree"}, 8*time.Second)
	if err != nil || !res.OK || strings.TrimSpace(res.Output) != "true" {
		return GitStatus{IsRepo: false, Clean: true, Files: []GitFileStatus{}}, nil
	}
	st := GitStatus{IsRepo: true, Files: []GitFileStatus{}}

	if bRes, _ := m.RunArgvDirect([]string{"git", "rev-parse", "--abbrev-ref", "HEAD"}, 5*time.Second); bRes.OK {
		st.Branch = strings.TrimSpace(bRes.Output)
	}
	if rRes, _ := m.RunArgvDirect([]string{"git", "remote", "get-url", "origin"}, 5*time.Second); rRes.OK {
		st.RemoteURL = strings.TrimSpace(rRes.Output)
	}
	if abRes, _ := m.RunArgvDirect([]string{"git", "rev-list", "--left-right", "--count", "HEAD...@{upstream}"}, 5*time.Second); abRes.OK {
		parts := strings.Fields(strings.TrimSpace(abRes.Output))
		if len(parts) == 2 {
			st.Ahead, _ = strconv.Atoi(parts[0])
			st.Behind, _ = strconv.Atoi(parts[1])
		}
	}
	if pRes, _ := m.RunArgvDirect([]string{"git", "status", "--porcelain"}, 8*time.Second); pRes.OK {
		for _, line := range strings.Split(pRes.Output, "\n") {
			if len(line) < 4 {
				continue
			}
			xy := line[:2]
			path := strings.TrimSpace(line[3:])
			if path == "" {
				continue
			}
			staged := xy[0] != ' ' && xy[0] != '?'
			st.Files = append(st.Files, GitFileStatus{
				Path:   path,
				Status: strings.TrimSpace(xy),
				Staged: staged,
			})
		}
	}
	st.Clean = len(st.Files) == 0

	if brRes, _ := m.RunArgvDirect([]string{"git", "branch", "--format=%(refname:short)"}, 5*time.Second); brRes.OK {
		for _, b := range strings.Split(brRes.Output, "\n") {
			b = strings.TrimSpace(b)
			if b != "" {
				st.Branches = append(st.Branches, b)
			}
		}
	}
	if ghRes, _ := m.RunArgvDirect([]string{"gh", "auth", "status"}, 4*time.Second); ghRes.OK {
		st.GHAuthed = true
	}
	return st, nil
}

// GitDiff returns unified diff for an optional path (or whole repo).
func (m *Manager) GitDiff(relPath string, staged bool) (string, error) {
	argv := []string{"git", "diff"}
	if staged {
		argv = append(argv, "--cached")
	}
	if strings.TrimSpace(relPath) != "" {
		_, rel, err := m.SafePath(relPath)
		if err != nil {
			return "", err
		}
		argv = append(argv, "--", rel)
	}
	res, err := m.RunArgvDirect(argv, 15*time.Second)
	if err != nil {
		return "", err
	}
	return res.Output, nil
}

// GitLog returns recent commits inside the locked workspace.
func (m *Manager) GitLog(limit int) ([]GitCommit, error) {
	if limit <= 0 || limit > 50 {
		limit = 15
	}
	res, err := m.RunArgvDirect([]string{"git", "log", fmt.Sprintf("-n%d", limit), "--pretty=format:%H\t%h\t%an\t%ar\t%s"}, 10*time.Second)
	if err != nil || !res.OK {
		return []GitCommit{}, nil
	}
	out := make([]GitCommit, 0, limit)
	for _, line := range strings.Split(strings.TrimSpace(res.Output), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 5 {
			continue
		}
		out = append(out, GitCommit{
			Hash:    parts[0],
			Short:   parts[1],
			Author:  parts[2],
			Date:    parts[3],
			Subject: parts[4],
		})
	}
	return out, nil
}

// GitCommitAll stages selected paths (or all tracked/untracked changes) and creates a local commit.
func (m *Manager) GitCommitAll(message string, paths []string) (CommandResult, error) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return CommandResult{}, errors.New("commit message is required")
	}
	addArgv := []string{"git", "add"}
	if len(paths) == 0 {
		addArgv = append(addArgv, "-A")
	} else {
		for _, p := range paths {
			_, rel, err := m.SafePath(p)
			if err != nil {
				return CommandResult{}, err
			}
			addArgv = append(addArgv, rel)
		}
	}
	if addRes, err := m.RunArgvDirect(addArgv, 20*time.Second); err != nil || !addRes.OK {
		return addRes, fmt.Errorf("git add failed: %s", addRes.Output)
	}
	return m.RunArgvDirect([]string{"git", "commit", "-m", msg}, 20*time.Second)
}

// QueueGitPush queues a remote push behind the mandatory risky-action approval gate.
func (m *Manager) QueueGitPush(remote, branch string) PendingApproval {
	if strings.TrimSpace(remote) == "" {
		remote = "origin"
	}
	argv := []string{"git", "push", remote}
	label := fmt.Sprintf("Push commits to %s", remote)
	if strings.TrimSpace(branch) != "" {
		argv = append(argv, strings.TrimSpace(branch))
		label = fmt.Sprintf("Push commits to %s/%s", remote, strings.TrimSpace(branch))
	}
	return m.QueueApproval("git_push", label, argv, "medium")
}

// QueueGitPull queues a remote pull behind the risky-action approval gate.
func (m *Manager) QueueGitPull(remote, branch string) PendingApproval {
	argv := []string{"git", "pull"}
	if strings.TrimSpace(remote) != "" {
		argv = append(argv, strings.TrimSpace(remote))
		if strings.TrimSpace(branch) != "" {
			argv = append(argv, strings.TrimSpace(branch))
		}
	}
	return m.QueueApproval("git_pull", fmt.Sprintf("Pull latest changes (%s)", strings.Join(argv, " ")), argv, "medium")
}
