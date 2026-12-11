package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"romy/internal/app"
)

func (s *Server) getOwnership(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"ownership": s.app.OwnershipSnapshot(),
	})
}

func (s *Server) verifyOwnership(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	report := s.app.VerifyOwnership(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"verification": report,
	})
}

func (s *Server) attestRuntimeOwnership(w http.ResponseWriter, r *http.Request) {
	status, err := s.app.AttestManagedRuntime(r.PathValue("id"))
	if err != nil {
		code := http.StatusBadRequest
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not found") {
			code = http.StatusNotFound
		} else if strings.Contains(msg, "external") || strings.Contains(msg, "outside") {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"runtime": status,
	})
}

func (s *Server) listManageImports(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"imports":   s.app.ListImports(),
		"ownership": s.app.OwnershipSnapshot(),
	})
}

func (s *Server) previewManageImport(w http.ResponseWriter, r *http.Request) {
	var req app.ModelImportPreviewRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	preview, err := s.app.PreviewModelImport(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"read_only": true,
		"preview":   preview,
	})
}

func (s *Server) startManageImport(w http.ResponseWriter, r *http.Request) {
	var req app.ModelImportRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.app.StartModelImport(req)
	if err != nil {
		code := http.StatusBadRequest
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "already exists") || strings.Contains(msg, "already in progress") {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":     true,
		"import": result.Import,
		"job":    result.Job,
	})
}

func (s *Server) removeImportedSource(w http.ResponseWriter, r *http.Request) {
	var req app.RemoveImportedSourceRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	updated, err := s.app.RemoveImportedSource(ctx, r.PathValue("id"), req)
	if err != nil {
		code := http.StatusConflict
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not found") {
			code = http.StatusNotFound
		} else if strings.Contains(msg, "approved: true") || strings.Contains(msg, "confirm_source_path") {
			code = http.StatusBadRequest
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"import": updated,
	})
}

func (s *Server) declineDiscoveryCandidate(w http.ResponseWriter, r *http.Request) {
	var req app.DeclineCandidateRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	declined, err := s.app.DeclineDiscoveryCandidate(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"declined": declined,
	})
}

func (s *Server) restoreDiscoveryCandidate(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RestoreDiscoveryCandidate(r.PathValue("id")); err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Declined candidate restored",
	})
}
