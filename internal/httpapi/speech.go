package httpapi

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"romy/internal/speech"
)

func (s *Server) speechStatus(w http.ResponseWriter, r *http.Request) {
	st, job := s.app.SpeechStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"speech":      st,
		"install_job": job,
	})
}

func (s *Server) installSpeechRuntime(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.InstallSpeechRuntime()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) dubSpeechAudio(w http.ResponseWriter, r *http.Request) {
	const maxAudioBytes = 64 << 20 // 64 MiB clip/chunk
	r.Body = http.MaxBytesReader(w, r.Body, maxAudioBytes)

	var req speech.DubRequest
	req.Synthesize = true
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))

	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "failed to parse audio upload: "+err.Error())
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		f, fh, err := r.FormFile("audio")
		if err != nil {
			f, fh, err = r.FormFile("file")
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "audio file field is required")
			return
		}
		data, rErr := io.ReadAll(io.LimitReader(f, maxAudioBytes))
		_ = f.Close()
		if rErr != nil {
			writeError(w, http.StatusBadRequest, "read audio upload: "+rErr.Error())
			return
		}
		req.AudioBytes = data
		req.Filename = fh.Filename
		req.WhisperModel = strings.TrimSpace(r.FormValue("whisper_model"))
		req.Task = strings.TrimSpace(r.FormValue("task"))
		req.SourceLanguage = strings.TrimSpace(r.FormValue("source_language"))
		req.Voice = strings.TrimSpace(r.FormValue("voice"))
		if spStr := strings.TrimSpace(r.FormValue("speed")); spStr != "" {
			if sp, pErr := strconv.ParseFloat(spStr, 64); pErr == nil {
				req.Speed = sp
			}
		}
		if strings.EqualFold(strings.TrimSpace(r.FormValue("synthesize")), "false") {
			req.Synthesize = false
		}
		if strings.EqualFold(strings.TrimSpace(r.FormValue("scrub_vocals")), "true") || strings.TrimSpace(r.FormValue("scrub_vocals")) == "1" {
			req.ScrubVocals = true
		}
	} else {
		var body struct {
			AudioBase64    string  `json:"audio_base64"`
			Filename       string  `json:"filename"`
			WhisperModel   string  `json:"whisper_model"`
			Task           string  `json:"task"`
			SourceLanguage string  `json:"source_language"`
			Voice          string  `json:"voice"`
			Speed          float64 `json:"speed"`
			Synthesize     *bool   `json:"synthesize"`
			ScrubVocals    bool    `json:"scrub_vocals"`
		}
		if err := decodeBody(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body.AudioBase64))
		if err != nil || len(raw) == 0 {
			writeError(w, http.StatusBadRequest, "valid audio_base64 is required")
			return
		}
		req.AudioBytes = raw
		req.Filename = body.Filename
		req.WhisperModel = body.WhisperModel
		req.Task = body.Task
		req.SourceLanguage = body.SourceLanguage
		req.Voice = body.Voice
		req.Speed = body.Speed
		req.ScrubVocals = body.ScrubVocals
		if body.Synthesize != nil {
			req.Synthesize = *body.Synthesize
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	resp, err := s.app.DubAudio(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) synthesizeSpeech(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text  string  `json:"text"`
		Voice string  `json:"voice"`
		Speed float64 `json:"speed"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	resp, err := s.app.SynthesizeSpeech(ctx, body.Text, body.Voice, body.Speed)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) resetSpeechSpeakers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.app.ResetSpeechSpeakers(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Speaker voice profiles reset"})
}
