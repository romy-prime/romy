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
	job, err := s.app.StartAgentJob(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true,
		"job": job,
		"status_url": "/api/v1/jobs/" + job.ID,
	})
}
