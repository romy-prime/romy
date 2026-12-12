package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"romy/internal/restore"
)

func (s *Server) restoreStatus(w http.ResponseWriter, r *http.Request) {
	st, installJob := s.app.RestoreStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"restore":     st,
		"install_job": installJob,
	})
}

func (s *Server) installRestoreRuntime(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.InstallRestoreRuntime()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) listRestoreJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"jobs": s.app.ListRestoreJobs(),
	})
}

func (s *Server) startRestoreJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InputPath      string   `json:"input_path"`
		OutputPath     string   `json:"output_path"`
		Mode           string   `json:"mode"`
		Height         int      `json:"height"`
		Aspect         string   `json:"aspect"`
		VHSCrop        int      `json:"vhs_crop"`
		Grain          *int     `json:"grain"`
		Blend          float64  `json:"blend"`
		NoAutoBlend    bool     `json:"no_auto_blend"`
		NoDeinterlace  bool     `json:"no_deinterlace"`
		NoColorRestore bool     `json:"no_color_restore"`
		KeepColor      bool     `json:"keep_color"`
		NoAudioClean   bool     `json:"no_audio_clean"`
		RemoveHum      bool     `json:"remove_hum"`
		Codec          string   `json:"codec"`
		CRF            int      `json:"crf"`
		UseCPU         bool     `json:"use_cpu"`
		BatchSize      int      `json:"batch_size"`
		StartSec       float64  `json:"start_sec"`
		PreviewSec     float64  `json:"preview_sec"`
		Compare        *bool    `json:"compare"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req := restore.StartRequest{
		InputPath:      strings.TrimSpace(body.InputPath),
		OutputPath:     strings.TrimSpace(body.OutputPath),
		Mode:           body.Mode,
		Height:         body.Height,
		Aspect:         body.Aspect,
		VHSCrop:        body.VHSCrop,
		Blend:          body.Blend,
		NoAutoBlend:    body.NoAutoBlend,
		NoDeinterlace:  body.NoDeinterlace,
		NoColorRestore: body.NoColorRestore,
		KeepColor:      body.KeepColor,
		NoAudioClean:   body.NoAudioClean,
		RemoveHum:      body.RemoveHum,
		Codec:          body.Codec,
		CRF:            body.CRF,
		UseCPU:         body.UseCPU,
		BatchSize:      body.BatchSize,
		StartSec:       body.StartSec,
		PreviewSec:     body.PreviewSec,
		Compare:        body.Compare,
	}
	if body.Grain != nil {
		req.Grain = *body.Grain
		req.GrainSet = true
	}

	job, err := s.app.StartRestoreJob(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) uploadAndStartRestore(w http.ResponseWriter, r *http.Request) {
	const maxVideoBytes = 4 << 30 // 4 GiB
	r.Body = http.MaxBytesReader(w, r.Body, maxVideoBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected multipart/form-data upload: "+err.Error())
		return
	}

	uploadsRoot := s.app.RestoreUploadsDir()
	if uploadsRoot == "" {
		uploadsRoot = filepath.Join(os.TempDir(), "romy-restore-uploads")
	}
	stageDir := filepath.Join(uploadsRoot, fmt.Sprintf("up-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "prepare upload staging dir: "+err.Error())
		return
	}

	var stagedPath string
	var origName string
	fields := map[string]string{}

	for {
		part, pErr := mr.NextPart()
		if pErr == io.EOF {
			break
		}
		if pErr != nil {
			_ = os.RemoveAll(stageDir)
			writeError(w, http.StatusBadRequest, "read multipart stream: "+pErr.Error())
			return
		}
		name := part.FormName()
		if name == "file" || name == "video" {
			origName = filepath.Base(strings.TrimSpace(part.FileName()))
			if origName == "" || origName == "." || origName == "/" {
				origName = "upload.mp4"
			}
			stagedPath = filepath.Join(stageDir, origName)
			dst, cErr := os.Create(stagedPath)
			if cErr != nil {
				_ = part.Close()
				_ = os.RemoveAll(stageDir)
				writeError(w, http.StatusInternalServerError, "create upload file: "+cErr.Error())
				return
			}
			_, cpErr := io.Copy(dst, part)
			closeErr := dst.Close()
			_ = part.Close()
			if cpErr != nil || closeErr != nil {
				_ = os.RemoveAll(stageDir)
				writeError(w, http.StatusBadRequest, "save uploaded video failed")
				return
			}
			continue
		}
		val, _ := io.ReadAll(io.LimitReader(part, 8192))
		_ = part.Close()
		fields[name] = strings.TrimSpace(string(val))
	}

	if stagedPath == "" {
		_ = os.RemoveAll(stageDir)
		writeError(w, http.StatusBadRequest, "video file field is required")
		return
	}

	parseBool := func(k string) bool {
		v := strings.ToLower(fields[k])
		return v == "true" || v == "1" || v == "yes"
	}
	parseInt := func(k string) (int, bool) {
		if fields[k] == "" {
			return 0, false
		}
		n, err := strconv.Atoi(fields[k])
		return n, err == nil
	}
	parseFloat := func(k string) float64 {
		f, _ := strconv.ParseFloat(fields[k], 64)
		return f
	}

	req := restore.StartRequest{
		InputPath:      stagedPath,
		OriginalName:   origName,
		IsUpload:       true,
		OutputPath:     fields["output_path"],
		Mode:           fields["mode"],
		Aspect:         fields["aspect"],
		Codec:          fields["codec"],
		Blend:          parseFloat("blend"),
		StartSec:       parseFloat("start_sec"),
		PreviewSec:     parseFloat("preview_sec"),
		NoAutoBlend:    parseBool("no_auto_blend"),
		NoDeinterlace:  parseBool("no_deinterlace"),
		NoColorRestore: parseBool("no_color_restore"),
		KeepColor:      parseBool("keep_color"),
		NoAudioClean:   parseBool("no_audio_clean"),
		RemoveHum:      parseBool("remove_hum"),
		UseCPU:         parseBool("use_cpu"),
	}
	if n, ok := parseInt("height"); ok {
		req.Height = n
	}
	if n, ok := parseInt("vhs_crop"); ok {
		req.VHSCrop = n
	}
	if n, ok := parseInt("grain"); ok {
		req.Grain = n
		req.GrainSet = true
	}
	if n, ok := parseInt("crf"); ok {
		req.CRF = n
	}
	if n, ok := parseInt("batch_size"); ok {
		req.BatchSize = n
	}
	if fields["compare"] != "" {
		cmp := !strings.EqualFold(fields["compare"], "false") && fields["compare"] != "0"
		req.Compare = &cmp
	}

	job, err := s.app.StartRestoreJob(req)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) getRestoreJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, ok := s.app.GetRestoreJob(id)
	if !ok {
		writeError(w, http.StatusNotFound, "restore job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) cancelRestoreJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	job, err := s.app.CancelRestoreJob(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) deleteRestoreJob(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.app.DeleteRestoreJob(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) serveRestoreOutputVideo(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	idx, err := strconv.Atoi(strings.TrimSpace(r.PathValue("index")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file index")
		return
	}
	p, err := s.app.ResolveRestoreOutputFile(id, idx, false)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(p)))
	}
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeFile(w, r, p)
}

func (s *Server) serveRestoreOutputCompare(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	idx, err := strconv.Atoi(strings.TrimSpace(r.PathValue("index")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file index")
		return
	}
	p, err := s.app.ResolveRestoreOutputFile(id, idx, true)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, p)
}
