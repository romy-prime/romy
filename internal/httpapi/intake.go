package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"romy/internal/app"
)

func (s *Server) intakeCapabilities(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"capabilities": s.app.IntakeCapabilities(ctx),
	})
}

func (s *Server) intakeUpload(w http.ResponseWriter, r *http.Request) {
	const maxUploadBytes = 256 << 20 // 256 MiB per multipart batch (accommodates project archives)
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse upload form: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	collection := strings.TrimSpace(r.FormValue("collection"))
	storagePolicy := strings.TrimSpace(r.FormValue("storage_policy"))
	visionPass := !strings.EqualFold(strings.TrimSpace(r.FormValue("vision_pass")), "false")

	fhs := r.MultipartForm.File["files"]
	if len(fhs) == 0 {
		fhs = r.MultipartForm.File["file"]
	}
	if len(fhs) == 0 {
		writeError(w, http.StatusBadRequest, "no files provided in upload")
		return
	}
	if len(fhs) > 20 {
		writeError(w, http.StatusBadRequest, "maximum 20 files per upload batch")
		return
	}

	uploads := make([]app.IntakeUploadFile, 0, len(fhs))
	for _, fh := range fhs {
		if fh.Size > 128<<20 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("file %q exceeds 128 MiB single-file limit", fh.Filename))
			return
		}
		f, err := fh.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("open uploaded file %q: %v", fh.Filename, err))
			return
		}
		data, rErr := io.ReadAll(io.LimitReader(f, (128<<20)+1))
		_ = f.Close()
		if rErr != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("read uploaded file %q: %v", fh.Filename, rErr))
			return
		}
		uploads = append(uploads, app.IntakeUploadFile{
			Filename: fh.Filename,
			Data:     data,
		})
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	reports, err := s.app.KnowledgeIntakeUpload(ctx, collection, storagePolicy, visionPass, uploads)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":      true,
		"reports": reports,
	})
}

func (s *Server) listKnowledgeAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	assets, err := s.app.ListKnowledgeAssets(q.Get("collection"), q.Get("category"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"assets": assets,
	})
}

func (s *Server) serveKnowledgeAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	variant := strings.TrimSpace(r.URL.Query().Get("variant"))
	meta, filePath, contentType, err := s.app.OpenKnowledgeAsset(id, variant)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	if variant != "preview" && meta.Filename != "" {
		safeName := strings.ReplaceAll(meta.Filename, `"`, "")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, safeName))
	}
	http.ServeFile(w, r, filePath)
}

func (s *Server) listVisionIntakeJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"jobs": s.app.ListVisionIntakeJobs(25),
	})
}

func (s *Server) translateKnowledgeDocument(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	job, lang, err := s.app.TranslateKnowledgeDocument(ctx, r.PathValue("id"))
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":                true,
		"detected_language": lang,
		"job":               job,
	})
}
