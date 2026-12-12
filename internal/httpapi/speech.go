package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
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
		// Natural English dialogue polish defaults ON unless explicitly disabled.
		req.PolishDialogue = !strings.EqualFold(strings.TrimSpace(r.FormValue("polish_dialogue")), "false")
		if v := strings.TrimSpace(r.FormValue("voice_gain")); v != "" {
			if f, pErr := strconv.ParseFloat(v, 64); pErr == nil {
				req.VoiceGain = f
			}
		}
		if v := strings.TrimSpace(r.FormValue("bg_gain")); v != "" {
			if f, pErr := strconv.ParseFloat(v, 64); pErr == nil {
				req.BGGain = f
			}
		}
		if v := strings.TrimSpace(r.FormValue("duck_gain")); v != "" {
			if f, pErr := strconv.ParseFloat(v, 64); pErr == nil {
				req.DuckGain = f
			}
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
			PolishDialogue *bool   `json:"polish_dialogue"`
			VoiceGain      float64 `json:"voice_gain"`
			BGGain         float64 `json:"bg_gain"`
			DuckGain       float64 `json:"duck_gain"`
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
		req.PolishDialogue = true
		if body.PolishDialogue != nil {
			req.PolishDialogue = *body.PolishDialogue
		}
		req.VoiceGain = body.VoiceGain
		req.BGGain = body.BGGain
		req.DuckGain = body.DuckGain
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
	var body speech.SynthesizeRequest
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	resp, err := s.app.SynthesizeSpeech(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) listSpeechVoices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"voices":        speech.DefaultVoices,
		"custom_voices": s.app.ListCustomVoices(),
	})
}

func (s *Server) saveSpeechVoice(w http.ResponseWriter, r *http.Request) {
	var in speech.CustomVoice
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.app.SaveCustomVoice(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":            true,
		"voice":         saved,
		"custom_voices": s.app.ListCustomVoices(),
	})
}

func (s *Server) deleteSpeechVoice(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteCustomVoice(r.PathValue("slug")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"custom_voices": s.app.ListCustomVoices(),
	})
}

func (s *Server) analyzeSeedVoice(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 24<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse seed audio upload: "+err.Error())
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
		writeError(w, http.StatusBadRequest, "seed audio file is required")
		return
	}
	data, rErr := io.ReadAll(io.LimitReader(f, 24<<20))
	_ = f.Close()
	if rErr != nil {
		writeError(w, http.StatusBadRequest, rErr.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, err := s.app.AnalyzeSeedVoice(ctx, data, fh.Filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func pipewireBridgeURL() string {
	if v := strings.TrimSpace(os.Getenv("ROMY_AUDIO_BRIDGE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:8096"
}

func (s *Server) pipewireBridgeStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, pipewireBridgeURL()+"/status", nil)
	resp, err := (&http.Client{Timeout: 2500 * time.Millisecond}).Do(req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"bridge_ready": false,
			"running":      false,
			"apps":         []any{},
			"events":       []any{},
			"note":         "Desktop PipeWire Audio Bridge is not running yet (enable user service romy-audio-bridge.service or run `romy-live-dub --serve 127.0.0.1:8096`).",
		})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	var parsed map[string]any
	if json.Unmarshal(raw, &parsed) != nil {
		writeError(w, http.StatusBadGateway, "invalid response from PipeWire audio bridge")
		return
	}
	writeJSON(w, http.StatusOK, parsed)
}

func (s *Server) pipewireBridgeStart(w http.ResponseWriter, r *http.Request) {
	bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, pipewireBridgeURL()+"/start", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "PipeWire Audio Bridge unreachable on 127.0.0.1:8096 — start `systemctl --user start romy-audio-bridge`")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

func (s *Server) pipewireBridgeStop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, pipewireBridgeURL()+"/stop", nil)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "PipeWire Audio Bridge unreachable on 127.0.0.1:8096")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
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
