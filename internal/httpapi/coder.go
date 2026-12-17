package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"romy/internal/app"
)

func (s *Server) coderStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.app.Coder().Status())
}

func (s *Server) coderPools(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.app.CoderPools(ctx))
}

func (s *Server) coderSmokeTestGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"results": s.app.LoadCoderSmokeResults(),
	})
}

func (s *Server) coderSmokeTestRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"` // "quick" | "all"
	}
	_ = decodeBody(w, r, &body)
	timeout := 600 * time.Second
	if strings.EqualFold(strings.TrimSpace(body.Mode), "all") {
		timeout = 900 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	results, err := s.app.RunCoderSmokeTest(ctx, body.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"results": results,
		"pools":   s.app.CoderPools(ctx),
	})
}

func (s *Server) coderEngineeringBenchmarkGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"results": s.app.LoadCoderEngineeringResults(),
	})
}

func (s *Server) coderEngineeringBenchmarkRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"` // "quick" | "all"
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	timeout := 45 * time.Minute
	if strings.EqualFold(strings.TrimSpace(body.Mode), "all") {
		timeout = 120 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	results, err := s.app.RunCoderEngineeringBenchmark(ctx, body.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"results": results,
	})
}

func (s *Server) coderSetWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	root, err := s.app.Coder().SetWorkspaceRoot(body.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	st := s.app.Coder().Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"workspace_root": root,
		"status":         st,
	})
}

func (s *Server) coderListTree(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	depth, _ := strconv.Atoi(r.URL.Query().Get("depth"))
	if depth <= 0 {
		depth = 3
	}
	entries, err := s.app.Coder().ListTree(rel, depth)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"path":    rel,
		"entries": entries,
	})
}

func (s *Server) coderReadFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	openCanvas := r.URL.Query().Get("open_canvas") == "1" || strings.EqualFold(r.URL.Query().Get("open_canvas"), "true")
	if openCanvas {
		doc, err := s.app.Coder().OpenFileInCanvas(rel, "user")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"path":     doc.Path,
			"language": doc.Language,
			"content":  doc.Content,
			"canvas":   doc,
		})
		return
	}
	content, cleanRel, lang, err := s.app.Coder().ReadFile(rel)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     cleanRel,
		"language": lang,
		"content":  content,
	})
}

func (s *Server) coderWriteFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path       string `json:"path"`
		Content    string `json:"content"`
		SyncCanvas bool   `json:"sync_canvas"`
		UpdatedBy  string `json:"updated_by"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rel, err := s.app.Coder().WriteFile(body.Path, body.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp := map[string]any{"ok": true, "path": rel}
	if body.SyncCanvas {
		doc, _ := s.app.Coder().UpdateCanvas(rel, "", "", body.Content, "", 0, body.UpdatedBy, false)
		resp["canvas"] = doc
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) coderSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	hits, err := s.app.Coder().Search(q, 60)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "query": q, "hits": hits})
}

func (s *Server) coderGetCanvas(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"canvas": s.app.Coder().GetCanvas(),
	})
}

func (s *Server) coderUpdateCanvas(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path       string `json:"path"`
		Title      string `json:"title"`
		Language   string `json:"language"`
		Content    string `json:"content"`
		Selection  string `json:"selection"`
		CursorLine int    `json:"cursor_line"`
		UpdatedBy  string `json:"updated_by"`
		Save       bool   `json:"save"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	doc, err := s.app.Coder().UpdateCanvas(body.Path, body.Title, body.Language, body.Content, body.Selection, body.CursorLine, body.UpdatedBy, body.Save)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "canvas": doc})
}

func (s *Server) coderGitStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.app.Coder().GitStatus()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "git": st})
}

func (s *Server) coderGitDiff(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "1" || strings.EqualFold(r.URL.Query().Get("staged"), "true")
	diff, err := s.app.Coder().GitDiff(path, staged)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "diff": diff})
}

func (s *Server) coderGitLog(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	commits, err := s.app.Coder().GitLog(limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "commits": commits})
}

func (s *Server) coderGitCommit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Message string   `json:"message"`
		Paths   []string `json:"paths"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.app.Coder().GitCommitAll(body.Message, body.Paths)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": res.OK, "result": res})
}

func (s *Server) coderGitPush(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Remote string `json:"remote"`
		Branch string `json:"branch"`
	}
	_ = decodeBody(w, r, &body)
	apr := s.app.Coder().QueueGitPush(body.Remote, body.Branch)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"pending":  true,
		"approval": apr,
	})
}

func (s *Server) coderGitPull(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Remote string `json:"remote"`
		Branch string `json:"branch"`
	}
	_ = decodeBody(w, r, &body)
	apr := s.app.Coder().QueueGitPull(body.Remote, body.Branch)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"pending":  true,
		"approval": apr,
	})
}

func (s *Server) coderRunCommand(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string `json:"command"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	execRes, apr, err := s.app.Coder().RunShellCommand(body.Command)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if apr != nil {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":       true,
			"pending":  true,
			"approval": apr,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      execRes.OK,
		"pending": false,
		"result":  execRes,
	})
}

func (s *Server) coderApprove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	apr, err := s.app.Coder().ApproveAndRun(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": apr.Status == "executed", "approval": apr})
}

func (s *Server) coderReject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	apr, err := s.app.Coder().RejectApproval(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "approval": apr})
}

func (s *Server) coderRewritePrompt(w http.ResponseWriter, r *http.Request) {
	var body app.CoderPromptRewriteRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := s.app.RewriteCoderPrompt(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) coderChat(w http.ResponseWriter, r *http.Request) {
	var body app.CoderChatRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Driven by r.Context() (no arbitrary wall-clock cutoff while local LLM generates).
	resp, err := s.app.CoderChat(r.Context(), body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) coderChatStream(w http.ResponseWriter, r *http.Request) {
	var body app.CoderChatRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
		return
	}
	// No artificial wall-clock timeout: streams live until completion or client Stop/Abort.
	ctx := r.Context()
	if _, err := s.app.CoderChatStream(ctx, body, func(ev app.CoderStreamEvent) error {
		return writeSSE(w, flusher, ev.Event, ev)
	}); err != nil && ctx.Err() == nil {
		_ = writeSSE(w, flusher, "error", map[string]string{"error": err.Error()})
	}
}

func (s *Server) coderMessages(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"messages": s.app.Coder().ListMessages(),
	})
}

func (s *Server) coderClearMessages(w http.ResponseWriter, r *http.Request) {
	s.app.Coder().ClearMessages()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
