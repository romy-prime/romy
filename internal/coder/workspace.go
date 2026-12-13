package coder

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// TreeEntry represents one file or directory inside the locked workspace.
type TreeEntry struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"` // workspace-relative slash path
	IsDir    bool        `json:"is_dir"`
	Size     int64       `json:"size,omitempty"`
	Language string      `json:"language,omitempty"`
	Children []TreeEntry `json:"children,omitempty"`
}

// SearchHit represents one code/document search match inside the workspace.
type SearchHit struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Snippet string `json:"snippet"`
}

// CanvasDoc holds the live shared document/code buffer synced across
// Romy-Face's Monaco Canvas, the local LLM agent, and the VSCodium extension.
type CanvasDoc struct {
	Path            string `json:"path"`
	Title           string `json:"title"`
	Language        string `json:"language"`
	Content         string `json:"content"`
	OriginalContent string `json:"original_content,omitempty"`
	CursorLine      int    `json:"cursor_line,omitempty"`
	Selection       string `json:"selection,omitempty"`
	Revision        int64  `json:"revision"`
	UpdatedBy       string `json:"updated_by"` // "user" | "llm" | "vscode" | "disk"
	Dirty           bool   `json:"dirty"`
	UpdatedAt       string `json:"updated_at"`
}

// ChatMessage stores one turn in the Programmer's IDE chat thread.
type ChatMessage struct {
	ID         string            `json:"id"`
	Role       string            `json:"role"` // "user" | "assistant" | "tool"
	Content    string            `json:"content"`
	Model      string            `json:"model,omitempty"`
	ToolEvents []ToolEvent       `json:"tool_events,omitempty"`
	Approvals  []PendingApproval `json:"approvals,omitempty"`
	CreatedAt  string            `json:"created_at"`
}

// ToolEvent records one local tool invocation executed by the coding agent.
type ToolEvent struct {
	Tool    string `json:"tool"`
	Args    string `json:"args,omitempty"`
	Summary string `json:"summary"`
	OK      bool   `json:"ok"`
}

// PendingApproval represents a risky operation (e.g. git push, shell command,
// destructive git op) paused awaiting explicit user confirmation.
type PendingApproval struct {
	ID         string   `json:"id"`
	Action     string   `json:"action"`     // "git_push" | "git_pull" | "git_checkout" | "shell" | "gh_cli"
	Summary    string   `json:"summary"`    // human-readable description
	Command    []string `json:"command"`    // exact argv that will execute
	WorkDir    string   `json:"work_dir"`
	RiskLevel  string   `json:"risk_level"` // "medium" | "high"
	Status     string   `json:"status"`     // "pending" | "approved" | "rejected" | "executed" | "failed"
	Output     string   `json:"output,omitempty"`
	ExitCode   int      `json:"exit_code,omitempty"`
	CreatedAt  string   `json:"created_at"`
	ResolvedAt string   `json:"resolved_at,omitempty"`
}

// WorkspaceStatus summarizes the active workspace, git state, canvas revision, and bridge mode.
type WorkspaceStatus struct {
	OK               bool              `json:"ok"`
	WorkspaceRoot    string            `json:"workspace_root"`
	RecentWorkspaces []string          `json:"recent_workspaces"`
	Writable         bool              `json:"writable"`
	AgentMode        string            `json:"agent_mode"` // "direct" | "user-bridge"
	BridgeURL        string            `json:"bridge_url,omitempty"`
	BridgeOnline     bool              `json:"bridge_online"`
	SafetyMode       string            `json:"safety_mode"` // "workspace_approve_risky"
	Canvas           CanvasDoc         `json:"canvas"`
	PendingApprovals []PendingApproval `json:"pending_approvals"`
	Git              *GitStatus        `json:"git,omitempty"`
}

type persistedState struct {
	WorkspaceRoot    string   `json:"workspace_root"`
	RecentWorkspaces []string `json:"recent_workspaces"`
}

// Manager enforces workspace-locked local operations, shared Canvas state,
// approval gating, and optional user-bridge forwarding for ProtectHome setups.
type Manager struct {
	mu               sync.RWMutex
	statePath        string
	workspaceRoot    string
	recentWorkspaces []string
	canvas           CanvasDoc
	messages         []ChatMessage
	approvals        map[string]*PendingApproval
	approvalOrder    []string
	bridgeURL        string
}

var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	"dist":         true,
	"build":        true,
	".rdub_cache":  true,
	".idea":        true,
	".next":        true,
	"target":       true,
}

// NewManager creates a workspace-locked coder manager backed by stateDir.
func NewManager(stateDir string) *Manager {
	m := &Manager{
		approvals: make(map[string]*PendingApproval),
		bridgeURL: strings.TrimRight(strings.TrimSpace(os.Getenv("ROMY_CODE_AGENT_URL")), "/"),
		canvas: CanvasDoc{
			Title:     "Untitled Scratchpad.md",
			Language:  "markdown",
			Content:   "# Romy Shared Canvas\n\nSelect a source directory and open any file — or write notes/specs right here to collaborate live with your local LLM stack and VSCodium.\n",
			Revision:  1,
			UpdatedBy: "system",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}
	if m.bridgeURL == "" {
		m.bridgeURL = "http://127.0.0.1:8097"
	}
	if strings.TrimSpace(stateDir) != "" {
		m.statePath = filepath.Join(stateDir, "coder-workspace.json")
		m.loadPersisted()
	}
	return m
}

func (m *Manager) loadPersisted() {
	if m.statePath == "" {
		return
	}
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var st persistedState
	if json.Unmarshal(raw, &st) == nil {
		if st.WorkspaceRoot != "" {
			if info, err := os.Stat(st.WorkspaceRoot); err == nil && info.IsDir() {
				m.workspaceRoot = filepath.Clean(st.WorkspaceRoot)
			}
		}
		m.recentWorkspaces = dedupePaths(st.RecentWorkspaces)
	}
}

func (m *Manager) savePersistedLocked() {
	if m.statePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.statePath), 0o755)
	raw, err := json.MarshalIndent(persistedState{
		WorkspaceRoot:    m.workspaceRoot,
		RecentWorkspaces: m.recentWorkspaces,
	}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(m.statePath, raw, 0o644)
}

func dedupePaths(in []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(in))
	for _, p := range in {
		c := filepath.Clean(strings.TrimSpace(p))
		if c == "" || c == "." || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// SetWorkspaceRoot locks all local file, search, shell, and git operations to dir.
func (m *Manager) SetWorkspaceRoot(dir string) (string, error) {
	cleaned := strings.TrimSpace(dir)
	if cleaned == "" {
		return "", errors.New("workspace directory path is required")
	}
	if strings.HasPrefix(cleaned, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			cleaned = filepath.Join(home, cleaned[2:])
		}
	}
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", fmt.Errorf("resolve workspace path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		abs = resolved
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("workspace directory not accessible: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace path is not a directory: %s", abs)
	}

	m.mu.Lock()
	m.workspaceRoot = abs
	m.recentWorkspaces = dedupePaths(append([]string{abs}, m.recentWorkspaces...))
	m.savePersistedLocked()
	m.mu.Unlock()
	return abs, nil
}

// WorkspaceRoot returns the currently locked workspace directory.
func (m *Manager) WorkspaceRoot() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.workspaceRoot
}

// SafePath resolves relOrAbs strictly inside WorkspaceRoot, rejecting any traversal
// or symlink escape outside the locked directory.
func (m *Manager) SafePath(relOrAbs string) (absPath string, relSlash string, err error) {
	root := m.WorkspaceRoot()
	if root == "" {
		return "", "", errors.New("no workspace directory selected; choose a source folder first")
	}
	target := strings.TrimSpace(relOrAbs)
	if target == "" {
		return root, "", nil
	}
	var candidate string
	if filepath.IsAbs(target) {
		candidate = filepath.Clean(target)
	} else {
		candidate = filepath.Clean(filepath.Join(root, target))
	}
	// Resolve existing ancestor symlinks so a symlink inside the repo cannot escape root.
	checkPath := candidate
	if eval, eErr := filepath.EvalSymlinks(candidate); eErr == nil {
		checkPath = eval
	} else {
		parent := filepath.Dir(candidate)
		if evalP, pErr := filepath.EvalSymlinks(parent); pErr == nil {
			checkPath = filepath.Join(evalP, filepath.Base(candidate))
		}
	}
	rel, err := filepath.Rel(root, checkPath)
	if err != nil {
		return "", "", fmt.Errorf("invalid path %q: %w", relOrAbs, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("access denied: path %q escapes locked workspace %q", relOrAbs, root)
	}
	if rel == "." {
		return checkPath, "", nil
	}
	return checkPath, filepath.ToSlash(rel), nil
}

// DetectLanguage infers a Monaco/VS Code language ID from a filename.
func DetectLanguage(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "dockerfile":
		return "dockerfile"
	case "makefile":
		return "makefile"
	}
	switch ext {
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".ts", ".mts":
		return "typescript"
	case ".tsx":
		return "typescript"
	case ".jsx":
		return "javascript"
	case ".json":
		return "json"
	case ".md", ".markdown":
		return "markdown"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".sh", ".bash", ".zsh":
		return "shell"
	case ".yml", ".yaml":
		return "yaml"
	case ".toml":
		return "ini"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".hpp":
		return "cpp"
	case ".sql":
		return "sql"
	case ".xml", ".svg":
		return "xml"
	default:
		return "plaintext"
	}
}

// ListTree builds a bounded workspace file tree starting at relDir.
func (m *Manager) ListTree(relDir string, maxDepth int) ([]TreeEntry, error) {
	absDir, _, err := m.SafePath(relDir)
	if err != nil {
		return nil, err
	}
	if maxDepth <= 0 {
		maxDepth = 3
	}
	if maxDepth > 6 {
		maxDepth = 6
	}
	root := m.WorkspaceRoot()
	var walk func(dir string, depth int) ([]TreeEntry, error)
	walk = func(dir string, depth int) ([]TreeEntry, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		out := make([]TreeEntry, 0, len(entries))
		for _, de := range entries {
			name := de.Name()
			if de.IsDir() && skipDirs[name] {
				continue
			}
			full := filepath.Join(dir, name)
			rel, rErr := filepath.Rel(root, full)
			if rErr != nil {
				continue
			}
			item := TreeEntry{
				Name:  name,
				Path:  filepath.ToSlash(rel),
				IsDir: de.IsDir(),
			}
			if de.IsDir() {
				if depth < maxDepth {
					children, _ := walk(full, depth+1)
					item.Children = children
				}
			} else {
				if info, iErr := de.Info(); iErr == nil {
					item.Size = info.Size()
				}
				item.Language = DetectLanguage(name)
			}
			out = append(out, item)
			if len(out) >= 250 {
				break
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].IsDir != out[j].IsDir {
				return out[i].IsDir
			}
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		})
		return out, nil
	}
	return walk(absDir, 1)
}

// ReadFile reads a text file strictly inside the workspace (capped at 1.5 MB).
func (m *Manager) ReadFile(relPath string) (content string, relSlash string, lang string, err error) {
	abs, rel, err := m.SafePath(relPath)
	if err != nil {
		return "", "", "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", "", err
	}
	if info.IsDir() {
		return "", "", "", fmt.Errorf("%q is a directory", rel)
	}
	if info.Size() > 1536*1024 {
		return "", "", "", fmt.Errorf("file %q is too large (%d bytes) for canvas editor", rel, info.Size())
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return "", "", "", err
	}
	return string(raw), rel, DetectLanguage(abs), nil
}

// WriteFile writes content atomically inside the locked workspace (or via user-bridge if read-only).
func (m *Manager) WriteFile(relPath string, content string) (string, error) {
	abs, rel, err := m.SafePath(relPath)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "", errors.New("file path is required")
	}
	if m.shouldProxyWrite() {
		if err := m.bridgeWriteFile(m.WorkspaceRoot(), rel, content); err != nil {
			return "", err
		}
		return rel, nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".romy-edit-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return rel, nil
}

// Search scans workspace text files for case-insensitive matches of query.
func (m *Manager) Search(query string, maxResults int) ([]SearchHit, error) {
	root := m.WorkspaceRoot()
	if root == "" {
		return nil, errors.New("no workspace directory selected")
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return []SearchHit{}, nil
	}
	if maxResults <= 0 || maxResults > 200 {
		maxResults = 60
	}
	hits := make([]SearchHit, 0, 24)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if len(hits) >= maxResults {
			return filepath.SkipAll
		}
		info, iErr := d.Info()
		if iErr != nil || info.Size() > 512*1024 {
			return nil
		}
		f, fErr := os.Open(p)
		if fErr != nil {
			return nil
		}
		defer f.Close()
		rel, _ := filepath.Rel(root, p)
		relSlash := filepath.ToSlash(rel)
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			txt := sc.Text()
			if strings.Contains(strings.ToLower(txt), q) {
				snip := strings.TrimSpace(txt)
				if len(snip) > 180 {
					snip = snip[:180] + "…"
				}
				hits = append(hits, SearchHit{Path: relSlash, Line: lineNo, Snippet: snip})
				if len(hits) >= maxResults {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	return hits, nil
}

// GetCanvas returns the current shared Canvas document.
func (m *Manager) GetCanvas() CanvasDoc {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.canvas
}

// OpenFileInCanvas loads a workspace file into the shared Canvas.
func (m *Manager) OpenFileInCanvas(relPath string, updatedBy string) (CanvasDoc, error) {
	content, rel, lang, err := m.ReadFile(relPath)
	if err != nil {
		return CanvasDoc{}, err
	}
	if updatedBy == "" {
		updatedBy = "user"
	}
	m.mu.Lock()
	m.canvas = CanvasDoc{
		Path:            rel,
		Title:           filepath.Base(rel),
		Language:        lang,
		Content:         content,
		OriginalContent: content,
		Revision:        m.canvas.Revision + 1,
		UpdatedBy:       updatedBy,
		Dirty:           false,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	doc := m.canvas
	m.mu.Unlock()
	return doc, nil
}

// UpdateCanvas updates the shared Canvas buffer (from Romy-Face, LLM, or VSCodium)
// and optionally saves it straight to disk inside the workspace.
func (m *Manager) UpdateCanvas(path, title, language, content, selection string, cursorLine int, updatedBy string, saveToDisk bool) (CanvasDoc, error) {
	if updatedBy == "" {
		updatedBy = "user"
	}
	m.mu.Lock()
	prev := m.canvas
	if strings.TrimSpace(path) != "" {
		prev.Path = filepath.ToSlash(strings.TrimSpace(path))
		if strings.TrimSpace(title) == "" {
			prev.Title = filepath.Base(prev.Path)
		}
	}
	if strings.TrimSpace(title) != "" {
		prev.Title = strings.TrimSpace(title)
	}
	if strings.TrimSpace(language) != "" {
		prev.Language = strings.TrimSpace(language)
	} else if prev.Path != "" {
		prev.Language = DetectLanguage(prev.Path)
	}
	prev.Content = content
	if cursorLine > 0 {
		prev.CursorLine = cursorLine
	}
	prev.Selection = selection
	prev.Revision++
	prev.UpdatedBy = updatedBy
	prev.Dirty = (prev.Content != prev.OriginalContent)
	prev.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.canvas = prev
	m.mu.Unlock()

	if saveToDisk && prev.Path != "" {
		savedRel, err := m.WriteFile(prev.Path, content)
		if err != nil {
			return prev, err
		}
		m.mu.Lock()
		m.canvas.Path = savedRel
		m.canvas.OriginalContent = content
		m.canvas.Dirty = false
		m.canvas.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		prev = m.canvas
		m.mu.Unlock()
	}
	return prev, nil
}

// ListMessages returns the Programmer's IDE chat transcript.
func (m *Manager) ListMessages() []ChatMessage {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ChatMessage, len(m.messages))
	copy(out, m.messages)
	return out
}

// AppendMessage records a chat message in the IDE transcript.
func (m *Manager) AppendMessage(msg ChatMessage) ChatMessage {
	if msg.ID == "" {
		msg.ID = newID("msg")
	}
	if msg.CreatedAt == "" {
		msg.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	m.mu.Lock()
	m.messages = append(m.messages, msg)
	if len(m.messages) > 120 {
		m.messages = m.messages[len(m.messages)-120:]
	}
	m.mu.Unlock()
	return msg
}

// ClearMessages resets the IDE chat history.
func (m *Manager) ClearMessages() {
	m.mu.Lock()
	m.messages = nil
	m.mu.Unlock()
}

// IsWorkspaceWritable probes whether the current process can write inside WorkspaceRoot directly.
func (m *Manager) IsWorkspaceWritable() bool {
	root := m.WorkspaceRoot()
	if root == "" {
		return false
	}
	f, err := os.CreateTemp(root, ".romy-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// Status returns the complete current state for Romy-Face and VSCodium clients.
func (m *Manager) Status() WorkspaceStatus {
	m.mu.RLock()
	root := m.workspaceRoot
	recents := append([]string(nil), m.recentWorkspaces...)
	canvas := m.canvas
	approvals := make([]PendingApproval, 0, len(m.approvalOrder))
	for _, id := range m.approvalOrder {
		if a, ok := m.approvals[id]; ok {
			approvals = append(approvals, *a)
		}
	}
	bridgeURL := m.bridgeURL
	m.mu.RUnlock()

	bridgeOK := m.pingBridge()
	writable := m.IsWorkspaceWritable()
	mode := "direct"
	if bridgeOK {
		mode = "user-bridge"
		writable = true
	}

	var gitSt *GitStatus
	if root != "" {
		if st, err := m.GitStatus(); err == nil {
			gitSt = &st
		}
	}
	return WorkspaceStatus{
		OK:               true,
		WorkspaceRoot:    root,
		RecentWorkspaces: recents,
		Writable:         writable,
		AgentMode:        mode,
		BridgeURL:        bridgeURL,
		BridgeOnline:     bridgeOK,
		SafetyMode:       "workspace_approve_risky",
		Canvas:           canvas,
		PendingApprovals: approvals,
		Git:              gitSt,
	}
}
