package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"romy/internal/app"
)

func (s *Server) advisorSetup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"setup": s.app.AdvisorSetup(ctx),
	})
}

func (s *Server) advisorSetupPreview(w http.ResponseWriter, r *http.Request) {
	var body app.WizardPreviewRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	preview, err := s.app.PreviewSetupWizard(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"preview": preview,
	})
}

func (s *Server) advisorSetupApply(w http.ResponseWriter, r *http.Request) {
	var body app.WizardApplyRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Approved {
		writeError(w, http.StatusBadRequest, "approved=true is required before Romy applies Setup Wizard changes")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	result, err := s.app.ApplySetupWizard(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"result": result,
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

func (s *Server) advisorCatalogInstall(w http.ResponseWriter, r *http.Request) {
	var body app.CatalogInstallRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Approved {
		writeError(w, http.StatusBadRequest, "approved=true is required before installing catalog items")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	job, err := s.app.InstallCatalogItem(ctx, body)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) advisorCatalogUninstall(w http.ResponseWriter, r *http.Request) {
	var body app.CatalogUninstallRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Approved {
		writeError(w, http.StatusBadRequest, "approved=true is required before uninstalling a model")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := s.app.UninstallCatalogItem(ctx, body); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Model removed from Romy's managed store.",
	})
}

func (s *Server) advisorReview(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"review": s.app.AdvisorReview(ctx),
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
