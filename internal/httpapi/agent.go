package httpapi

import (
	"context"
	"net/http"
	"time"

	"romy/internal/app"
)

func (s *Server) runAgent(w http.ResponseWriter, r *http.Request) {
	var req app.AgentRunRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Hour)
	defer cancel()
	result, err := s.app.RunAgent(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusOK
	if result.Status == "waiting_for_crawls" || result.Status == "incomplete" || result.Status == "blocked" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{"ok": true, "agent": result})
}
