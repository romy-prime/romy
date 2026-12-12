package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func (s *Server) installCinemaProPack(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.InstallCinemaProPack()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) installOverlapPack(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.InstallOverlapSeparator()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) installLipSyncPack(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Engine string `json:"engine"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body)
	}
	job, err := s.app.InstallLipSyncPack(body.Engine)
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
		req.SeparatorMode = strings.TrimSpace(r.FormValue("separator_mode"))
		req.VoiceCloneMode = strings.TrimSpace(r.FormValue("voice_clone_mode"))
		if rawDSP := strings.TrimSpace(r.FormValue("cinema_dsp")); rawDSP != "" {
			dspVal := !strings.EqualFold(rawDSP, "false") && rawDSP != "0"
			req.CinemaDSP = &dspVal
		}
		if strings.EqualFold(strings.TrimSpace(r.FormValue("iso_sync")), "true") || strings.TrimSpace(r.FormValue("iso_sync")) == "1" {
			req.IsoSync = true
		}
		if strings.EqualFold(strings.TrimSpace(r.FormValue("preserve_length")), "true") || strings.TrimSpace(r.FormValue("preserve_length")) == "1" {
			req.PreserveLength = true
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
			SeparatorMode  string  `json:"separator_mode"`
			VoiceCloneMode string  `json:"voice_clone_mode"`
			CinemaDSP      *bool   `json:"cinema_dsp"`
			IsoSync        bool    `json:"iso_sync"`
			PreserveLength bool    `json:"preserve_length"`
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
		req.SeparatorMode = body.SeparatorMode
		req.VoiceCloneMode = body.VoiceCloneMode
		req.CinemaDSP = body.CinemaDSP
		req.IsoSync = body.IsoSync
		req.PreserveLength = body.PreserveLength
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

func (s *Server) saveSpeechVoiceProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VoiceID  string `json:"voice_id"`
		Slug     string `json:"slug"`
		Name     string `json:"name"`
		Gender   string `json:"gender"`
		AgeGroup string `json:"age_group"`
		Role     string `json:"role"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target := strings.TrimSpace(body.VoiceID)
	if target == "" {
		target = strings.TrimSpace(body.Slug)
	}
	saved, err := s.app.RenameAndSaveCustomVoice(target, body.Name, body.Gender, body.AgeGroup, body.Role)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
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

// --- Buffered Cinema Dubber HTTP handlers ---

func (s *Server) cinemaCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"capabilities": s.app.CinemaCapabilities(),
		"sessions":     s.app.ListCinemaSessions(),
	})
}

func (s *Server) listCinemaSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"sessions": s.app.ListCinemaSessions(),
	})
}

func (s *Server) startCinemaSession(w http.ResponseWriter, r *http.Request) {
	var cfg speech.CinemaConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid cinema config JSON: "+err.Error())
		return
	}
	snap, err := s.app.StartCinema(r.Context(), cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) startCinemaUpload(w http.ResponseWriter, r *http.Request) {
	const maxVideoBytes = 4 << 30 // up to 4 GiB local movie upload (spills >16 MiB to disk)
	r.Body = http.MaxBytesReader(w, r.Body, maxVideoBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse video upload: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	f, fh, err := r.FormFile("file")
	if err != nil {
		f, fh, err = r.FormFile("video")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "video file field is required")
		return
	}
	defer f.Close()

	var cfg speech.CinemaConfig
	cfg.SourceType = "file"
	cfg.Title = strings.TrimSpace(r.FormValue("title"))
	cfg.WhisperModel = strings.TrimSpace(r.FormValue("whisper_model"))
	cfg.Task = strings.TrimSpace(r.FormValue("task"))
	cfg.SourceLanguage = strings.TrimSpace(r.FormValue("source_language"))
	cfg.Voice = strings.TrimSpace(r.FormValue("voice"))
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("speed")), 64); err == nil && v > 0 {
		cfg.Speed = v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("voice_gain")), 64); err == nil && v > 0 {
		cfg.VoiceGain = v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("bg_gain")), 64); err == nil && v > 0 {
		cfg.BGGain = v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("duck_gain")), 64); err == nil && v > 0 {
		cfg.DuckGain = v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("chunk_sec")), 64); err == nil && v > 0 {
		cfg.ChunkSec = v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(r.FormValue("buffer_target_sec")), 64); err == nil && v > 0 {
		cfg.BufferTargetSec = v
	}
	scrub := !strings.EqualFold(strings.TrimSpace(r.FormValue("scrub_vocals")), "false")
	polish := !strings.EqualFold(strings.TrimSpace(r.FormValue("polish_dialogue")), "false")
	iso := !strings.EqualFold(strings.TrimSpace(r.FormValue("iso_sync")), "false")
	cinemaDSP := !strings.EqualFold(strings.TrimSpace(r.FormValue("cinema_dsp")), "false")
	cfg.ScrubVocals = &scrub
	cfg.PolishDialogue = &polish
	cfg.IsoSync = &iso
	cfg.CinemaDSP = &cinemaDSP
	cfg.SeparatorMode = strings.TrimSpace(r.FormValue("separator_mode"))
	cfg.VoiceCloneMode = strings.TrimSpace(r.FormValue("voice_clone_mode"))
	cfg.LipSyncMode = strings.TrimSpace(r.FormValue("lip_sync_mode"))
	asd := !strings.EqualFold(strings.TrimSpace(r.FormValue("active_speaker_only")), "false")
	cfg.ActiveSpeakerOnly = &asd
	if rawPre := strings.TrimSpace(r.FormValue("pre_process_full")); rawPre != "" {
		pre := strings.EqualFold(rawPre, "true") || rawPre == "1"
		cfg.PreProcessFull = &pre
	}
	cfg.CastReviewFirst = strings.EqualFold(strings.TrimSpace(r.FormValue("cast_review_first")), "true") || strings.TrimSpace(r.FormValue("cast_review_first")) == "1"
	if rawSave := strings.TrimSpace(r.FormValue("save_cast_voices")); rawSave != "" {
		sv := !strings.EqualFold(rawSave, "false") && rawSave != "0"
		cfg.SaveCastVoices = &sv
	}
	if rawReuse := strings.TrimSpace(r.FormValue("reuse_existing_voices")); rawReuse != "" {
		rv := !strings.EqualFold(rawReuse, "false") && rawReuse != "0"
		cfg.ReuseExistingVoices = &rv
	}
	if rawNar := strings.TrimSpace(r.FormValue("narrator_detection")); rawNar != "" {
		nv := !strings.EqualFold(rawNar, "false") && rawNar != "0"
		cfg.NarratorDetection = &nv
	}
	if rawSep := strings.TrimSpace(r.FormValue("separate_overlaps")); rawSep != "" {
		sv := !strings.EqualFold(rawSep, "false") && rawSep != "0"
		cfg.SeparateOverlaps = &sv
	}
	if rawMix := strings.TrimSpace(r.FormValue("overlap_mix_mode")); rawMix != "" {
		cfg.OverlapMixMode = rawMix
	}
	cfg.LipReadAssist = strings.EqualFold(strings.TrimSpace(r.FormValue("lip_read_assist")), "true") || strings.TrimSpace(r.FormValue("lip_read_assist")) == "1"
	if rawMax := strings.TrimSpace(r.FormValue("max_speakers")); rawMax != "" {
		if n, err := strconv.Atoi(rawMax); err == nil && n > 0 {
			cfg.MaxSpeakers = n
		}
	}

	snap, sErr := s.app.StartCinemaUpload(r.Context(), f, fh.Filename, cfg)
	if sErr != nil {
		writeError(w, http.StatusBadRequest, sErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) getCinemaSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	playingIdx := -1
	if raw := strings.TrimSpace(r.URL.Query().Get("playing_index")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			playingIdx = n
		}
	}
	snap, err := s.app.GetCinemaStatus(id, playingIdx)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) renderCinemaPass2(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body speech.CastRenderOverrides
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
	}
	snap, err := s.app.RenderCinemaPass2(id, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) ingestCinemaChunk(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	const maxChunkBytes = 96 << 20 // 96 MiB per captured 10-15s video chunk
	r.Body = http.MaxBytesReader(w, r.Body, maxChunkBytes)

	var data []byte
	ext := ".webm"
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "parse chunk multipart: "+err.Error())
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		f, fh, err := r.FormFile("chunk")
		if err != nil {
			f, fh, err = r.FormFile("file")
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "chunk file field is required")
			return
		}
		defer f.Close()
		b, rErr := io.ReadAll(io.LimitReader(f, maxChunkBytes))
		if rErr != nil {
			writeError(w, http.StatusBadRequest, "read chunk: "+rErr.Error())
			return
		}
		data = b
		if fh != nil && fh.Filename != "" {
			if e := filepath.Ext(fh.Filename); e != "" {
				ext = e
			}
		}
	} else {
		b, rErr := io.ReadAll(io.LimitReader(r.Body, maxChunkBytes))
		if rErr != nil {
			writeError(w, http.StatusBadRequest, "read chunk body: "+rErr.Error())
			return
		}
		data = b
		if strings.Contains(ct, "mp4") {
			ext = ".mp4"
		} else if strings.Contains(ct, "matroska") {
			ext = ".mkv"
		}
	}

	snap, err := s.app.IngestCinemaChunk(id, data, ext)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) finishCinemaIngest(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	snap, err := s.app.FinishCinemaIngest(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": snap})
}

func (s *Server) stopCinemaSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	cleanup := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("cleanup")), "true") || strings.TrimSpace(r.URL.Query().Get("cleanup")) == "1"
	if err := s.app.StopCinema(id, cleanup); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": id, "cleaned": cleanup})
}

func (s *Server) serveCinemaPoster(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	path, err := s.app.CinemaPosterPath(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, path)
}

func (s *Server) serveCinemaSource(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	path, err := s.app.CinemaSourcePath(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, path)
}

func (s *Server) serveCinemaSegment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	filePart := strings.TrimSpace(r.PathValue("file"))
	idxStr := strings.TrimSuffix(filePart, ".mp4")
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 {
		writeError(w, http.StatusBadRequest, "invalid segment index")
		return
	}
	path, err := s.app.CinemaSegmentPath(id, idx)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, path)
}

func (s *Server) downloadCinemaMP4(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	outPath, filename, err := s.app.BuildCinemaCombinedMP4(ctx, id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	http.ServeFile(w, r, outPath)
}

func (s *Server) serveCinemaPlaylist(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	baseURL := ""
	if r.Host != "" {
		baseURL = scheme + "://" + r.Host
	}
	m3u, err := s.app.BuildCinemaM3U(id, baseURL)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(m3u))
}
