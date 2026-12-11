package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"
)

func (s *Server) advisorSetup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"setup": s.app.AdvisorSetup(ctx),
	})
}

func (s *Server) advisorCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"catalog": s.app.AdvisorCatalog(ctx, category),
	})
}

func (s *Server) advisorMatrix(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"matrix": s.app.AdvisorMatrix(ctx),
	})
}

func (s *Server) advisorRecommend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Task string `json:"task"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Task) == "" {
		writeError(w, http.StatusBadRequest, "task is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"advice": s.app.AdvisorRecommend(ctx, body.Task),
	})
}
