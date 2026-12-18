package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"romy/internal/app"
	"romy/internal/videogen"
)

func (s *Server) videogenStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"videogen": s.app.VideoGenStatus(ctx),
	})
}

func (s *Server) listVideoSheets(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"sheets": s.app.ListVideoSheets(kind),
	})
}

func (s *Server) upsertVideoSheet(w http.ResponseWriter, r *http.Request) {
	var body videogen.UpsertSheetRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	sh, err := s.app.UpsertVideoSheet(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":    true,
		"sheet": sh,
	})
}

func (s *Server) deleteVideoSheet(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteVideoSheet(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) generateVideoSheetImage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	sh, err := s.app.GenerateVideoSheetImage(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"sheet": sh,
	})
}

func (s *Server) uploadVideoSheetImage(w http.ResponseWriter, r *http.Request) {
	const maxBytes = 32 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse image upload: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	f, _, err := r.FormFile("file")
	if err != nil {
		f, _, err = r.FormFile("image")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "image file field is required")
		return
	}
	data, rErr := io.ReadAll(io.LimitReader(f, maxBytes))
	_ = f.Close()
	if rErr != nil {
		writeError(w, http.StatusBadRequest, rErr.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sh, err := s.app.UploadVideoSheetImage(ctx, r.PathValue("id"), data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"sheet": sh,
	})
}

func (s *Server) serveVideoSheetImage(w http.ResponseWriter, r *http.Request) {
	path, err := s.app.VideoSheetImagePath(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

func (s *Server) planVideoStoryboard(w http.ResponseWriter, r *http.Request) {
	var body app.StoryboardPlanRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	title, shots, planner, err := s.app.PlanVideoStoryboard(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"title":   title,
		"shots":   shots,
		"planner": planner,
	})
}

func (s *Server) listVideoGenJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"jobs": s.app.ListVideoGenJobs(),
	})
}

func (s *Server) startVideoGenJob(w http.ResponseWriter, r *http.Request) {
	var body videogen.StartJobRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	_, runtimeErr := s.app.EnsureVideoGenRuntime(ctx)
	cancel()
	if runtimeErr != nil {
		writeError(w, http.StatusConflict, "video render not started: "+runtimeErr.Error())
		return
	}
	job, err := s.app.StartVideoGenJob(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) getVideoGenJob(w http.ResponseWriter, r *http.Request) {
	job, ok := s.app.GetVideoGenJob(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "video generation job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) cancelVideoGenJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.CancelVideoGenJob(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) serveVideoGenFinal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, err := s.app.VideoGenShotFilePath(id, 0, "final")
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_film.mp4"`, id))
	}
	http.ServeFile(w, r, path)
}

func (s *Server) serveVideoGenShotVideo(w http.ResponseWriter, r *http.Request) {
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid shot index")
		return
	}
	path, err := s.app.VideoGenShotFilePath(r.PathValue("id"), idx, "video")
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeFile(w, r, path)
}

func (s *Server) serveVideoGenShotKeyframe(w http.ResponseWriter, r *http.Request) {
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid shot index")
		return
	}
	path, err := s.app.VideoGenShotFilePath(r.PathValue("id"), idx, "keyframe")
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	http.ServeFile(w, r, path)
}
