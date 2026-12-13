package app

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/jobs"
	"romy/internal/speech"
)

func (s *Service) speechManager() *speech.Manager {
	if s == nil {
		return nil
	}
	s.speechMu.Lock()
	defer s.speechMu.Unlock()
	if s.speechMgr != nil {
		return s.speechMgr
	}
	cfg := s.Config.Snapshot()
	layout := currentStorageLayout(cfg)
	runtimesRoot := strings.TrimSpace(layout.Runtimes)
	modelsRoot := strings.TrimSpace(layout.ModelsRoot)
	if runtimesRoot == "" && strings.TrimSpace(s.stateDir) != "" {
		runtimesRoot = filepath.Join(s.stateDir, "runtimes")
	}
	if modelsRoot == "" && strings.TrimSpace(s.stateDir) != "" {
		modelsRoot = filepath.Join(s.stateDir, "models")
	}
	s.speechMgr = speech.NewManager(runtimesRoot, modelsRoot)
	s.speechMgr.SetOutboundNetwork(s.OutboundHTTPClient, s.OutboundProxyEnv, s.OutboundProxyURL)
	return s.speechMgr
}

func (s *Service) closeSpeechManager() {
	if s == nil {
		return
	}
	s.speechMu.Lock()
	mgr := s.speechMgr
	s.speechMgr = nil
	s.speechMu.Unlock()
	if mgr != nil {
		_ = mgr.Close()
	}
}

// SpeechStatus reports whether Romy's managed Live Audio Translator & Voice
// Dubber (faster-whisper + Kokoro-82M) is installed and ready.
func (s *Service) SpeechStatus() (speech.Status, *jobs.Job) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.Status{Note: "Romy Core service is not initialized"}, nil
	}
	st := mgr.Status()
	var activeJob *jobs.Job
	if s.Jobs != nil {
		for _, j := range s.Jobs.List("", 15) {
			if j.Type == "speech.install" || j.Type == "speech.install_pro" || j.Type == "speech.install_lipsync" || j.Type == "speech.install_overlap" {
				cp := j
				activeJob = &cp
				break
			}
		}
	}
	return st, activeJob
}

// InstallSpeechRuntime kicks off a background job to install Romy's managed
// faster-whisper + Kokoro-82M Python venv and ~120 MB ONNX voice weights.
func (s *Service) InstallSpeechRuntime() (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("job manager is not initialized")
	}
	mgr := s.speechManager()
	if mgr == nil {
		return jobs.Job{}, errors.New("speech manager is unavailable")
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "speech.install" && (j.Status == "queued" || j.Status == "running") {
			return j, nil
		}
	}

	job, err := s.Jobs.Create(jobs.Job{
		Type:    "speech.install",
		Name:    "Install Live Speech Translator & Dubber (faster-whisper + Kokoro-82M)",
		Status:  "queued",
		Message: "Preparing managed speech virtual environment…",
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		installErr := mgr.Install(ctx, func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = msg
			})
		})
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if installErr != nil {
				if errors.Is(installErr, context.Canceled) {
					j.Status = "cancelled"
					j.Message = "Speech engine install cancelled"
				} else {
					j.Status = "failed"
					j.Error = installErr.Error()
					j.Message = "Speech engine install failed"
				}
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = "Live Speech Engine (faster-whisper + Kokoro-82M) ready!"
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

// InstallCinemaProPack kicks off a background job to install PyTorch CUDA,
// BS-RoFormer (12.98 SDR vocal/dialogue separator), and Qwen3-TTS-12Hz-0.6B-Base
// (zero-shot cross-lingual actor voice cloner) into Romy's managed speech runtime.
func (s *Service) InstallCinemaProPack() (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("job manager is not initialized")
	}
	mgr := s.speechManager()
	if mgr == nil {
		return jobs.Job{}, errors.New("speech manager is unavailable")
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "speech.install_pro" && (j.Status == "queued" || j.Status == "running") {
			return j, nil
		}
	}

	job, err := s.Jobs.Create(jobs.Job{
		Type:    "speech.install_pro",
		Name:    "Install Pro Cinema Pack (BS-RoFormer + Qwen3-TTS Actor Voice Cloner)",
		Status:  "queued",
		Message: "Preparing CUDA PyTorch, BS-RoFormer separator & Qwen3-TTS cloner…",
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		installErr := mgr.InstallCinemaPro(ctx, func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = msg
			})
		})
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if installErr != nil {
				if errors.Is(installErr, context.Canceled) {
					j.Status = "cancelled"
					j.Message = "Pro Cinema Pack install cancelled"
				} else {
					j.Status = "failed"
					j.Error = installErr.Error()
					j.Message = "Pro Cinema Pack install failed"
				}
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = "Pro Cinema Pack (BS-RoFormer + Qwen3-TTS Actor Voice Cloner) ready!"
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

// InstallLipSyncPack kicks off a background job to install Stage 2 Neural Lip-Sync
// (OpenCV YuNet Active Speaker Detector + Wav2Lip-GAN ONNX, and optionally MuseTalk 1.5 Cinema HD).
func (s *Service) InstallLipSyncPack(engine string) (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("job manager is not initialized")
	}
	mgr := s.speechManager()
	if mgr == nil {
		return jobs.Job{}, errors.New("speech manager is unavailable")
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "speech.install_lipsync" && (j.Status == "queued" || j.Status == "running") {
			return j, nil
		}
	}
	eng := strings.ToLower(strings.TrimSpace(engine))
	if eng == "" {
		eng = "wav2lip_gan"
	}
	name := "Install Stage 2 Neural Lip-Sync (YuNet ASD + Wav2Lip-GAN)"
	if eng == "musetalk" || eng == "musetalk_15" || eng == "all" {
		name = "Install Stage 2 Neural Lip-Sync (Wav2Lip-GAN + MuseTalk 1.5 Cinema HD)"
	}

	job, err := s.Jobs.Create(jobs.Job{
		Type:    "speech.install_lipsync",
		Name:    name,
		Status:  "queued",
		Message: "Preparing OpenCV YuNet face detector & Neural Lip-Sync weights…",
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		installErr := mgr.InstallLipSync(ctx, eng, func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = msg
			})
		})
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if installErr != nil {
				if errors.Is(installErr, context.Canceled) {
					j.Status = "cancelled"
					j.Message = "Neural Lip-Sync install cancelled"
				} else {
					j.Status = "failed"
					j.Error = installErr.Error()
					j.Message = "Neural Lip-Sync install failed"
				}
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = name + " ready!"
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

// InstallOverlapSeparator installs SpeechBrain + SepFormer-WHAMR-16k (~110 MB)
// for 2-speaker Narrator-over-Character vocal separation & buried-speech restoration.
func (s *Service) InstallOverlapSeparator() (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("job manager is not initialized")
	}
	mgr := s.speechManager()
	if mgr == nil {
		return jobs.Job{}, errors.New("speech manager is unavailable")
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "speech.install_overlap" && (j.Status == "queued" || j.Status == "running") {
			return j, nil
		}
	}
	name := "Install 2-Speaker Overlap Separator (SpeechBrain SepFormer-WHAMR-16k)"
	job, err := s.Jobs.Create(jobs.Job{
		Type:    "speech.install_overlap",
		Name:    name,
		Status:  "queued",
		Message: "Preparing SpeechBrain + SepFormer-WHAMR-16k (~110 MB)…",
	})
	if err != nil {
		return jobs.Job{}, err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})
		installErr := mgr.InstallOverlapSeparator(ctx, func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = msg
			})
		})
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if installErr != nil {
				j.Status = "failed"
				j.Error = installErr.Error()
				j.Message = "Overlap separator install failed"
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = name + " ready!"
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()
	return job, nil
}

// DubAudio translates an audio/video chunk or file into English with speaker
// voice-change detection and dynamic Kokoro-82M multi-voice synthesis.
func (s *Service) DubAudio(ctx context.Context, req speech.DubRequest) (speech.DubResponse, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.DubResponse{}, errors.New("speech manager is unavailable")
	}
	if req.PolishDialogue && (req.OllamaURL == "" || req.PolishModel == "") {
		if ep, model, ok := s.findFastDialogueTranslator(ctx); ok {
			req.OllamaURL = ep
			req.PolishModel = model
		}
	}
	return mgr.Dub(ctx, req)
}

func (s *Service) findFastDialogueTranslator(ctx context.Context) (endpoint, model string, ok bool) {
	// Prefer a strong multilingual 7B-14B model (e.g. qwen2.5:14b, gemma4, llama3.1:8b)
	// over tiny 1B-3B models so dialogue polish never leaks prompt instructions or drops translation.
	if _, ep, mdl, found := s.findMultilingualModel(ctx); found && ep != "" && mdl != "" {
		return ep, mdl, true
	}
	cfg := s.Config.Snapshot()
	if assign, exists := cfg.Assignments["coach.advise"]; exists && assign.BackendID != "" && assign.Model != "" {
		if b, found := s.GetBackend(assign.BackendID); found && b.Enabled && b.Provider == "ollama" && !s.IsManagedRuntimeStopped(b.ID) {
			return strings.TrimRight(b.BaseURL, "/"), assign.Model, true
		}
	}
	return "", "", false
}

// SynthesizeSpeech renders English text using Kokoro-82M (built-in, custom, or live blend recipe).
func (s *Service) SynthesizeSpeech(ctx context.Context, req speech.SynthesizeRequest) (speech.SynthesizeResponse, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.SynthesizeResponse{}, errors.New("speech manager is unavailable")
	}
	return mgr.Synthesize(ctx, req)
}

func (s *Service) ListCustomVoices() []speech.CustomVoice {
	mgr := s.speechManager()
	if mgr == nil {
		return []speech.CustomVoice{}
	}
	return mgr.ListCustomVoices()
}

func (s *Service) SaveCustomVoice(in speech.CustomVoice) (speech.CustomVoice, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CustomVoice{}, errors.New("speech manager is unavailable")
	}
	return mgr.SaveCustomVoice(in)
}

func (s *Service) RenameAndSaveCustomVoice(idOrSlug, newName, gender, ageGroup, role string) (speech.CustomVoice, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CustomVoice{}, errors.New("speech manager is unavailable")
	}
	return mgr.RenameAndSaveCustomVoice(idOrSlug, newName, gender, ageGroup, role)
}

func (s *Service) DeleteCustomVoice(slug string) error {
	mgr := s.speechManager()
	if mgr == nil {
		return errors.New("speech manager is unavailable")
	}
	return mgr.DeleteCustomVoice(slug)
}

func (s *Service) AnalyzeSeedVoice(ctx context.Context, audioBytes []byte, filename string) (map[string]any, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return nil, errors.New("speech manager is unavailable")
	}
	return mgr.AnalyzeSeedVoice(ctx, audioBytes, filename)
}

// ResetSpeechSpeakers clears tracked speaker voice fingerprints for a new stream/film.
func (s *Service) ResetSpeechSpeakers(ctx context.Context) error {
	mgr := s.speechManager()
	if mgr == nil {
		return nil
	}
	return mgr.ResetSpeakers(ctx)
}

// CinemaCapabilities reports host tool readiness (ffmpeg, ffprobe, yt-dlp, mpv) for Buffered Cinema Dubber.
func (s *Service) CinemaCapabilities() speech.CinemaCapabilities {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaCapabilities{}
	}
	return mgr.CinemaCapabilities()
}

func (s *Service) populateCinemaTranslator(ctx context.Context, cfg *speech.CinemaConfig) {
	if cfg == nil {
		return
	}
	polishOn := cfg.PolishDialogue == nil || *cfg.PolishDialogue
	if polishOn && (cfg.OllamaURL == "" || cfg.PolishModel == "") {
		if ep, model, ok := s.findFastDialogueTranslator(ctx); ok {
			cfg.OllamaURL = ep
			cfg.PolishModel = model
		}
	}
}

func (s *Service) StartCinema(ctx context.Context, cfg speech.CinemaConfig) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	s.populateCinemaTranslator(ctx, &cfg)
	return mgr.StartCinema(cfg)
}

func (s *Service) StartCinemaUpload(ctx context.Context, r io.Reader, filename string, cfg speech.CinemaConfig) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	s.populateCinemaTranslator(ctx, &cfg)
	return mgr.StartCinemaUpload(r, filename, cfg)
}

func (s *Service) IngestCinemaChunk(id string, data []byte, ext string) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	return mgr.IngestCinemaChunk(id, data, ext)
}

func (s *Service) FinishCinemaIngest(id string) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	return mgr.FinishCinemaIngest(id)
}

func (s *Service) RenderCinemaPass2(id string, overrides speech.CastRenderOverrides) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	return mgr.RenderCinemaPass2(id, overrides)
}

func (s *Service) GetCinemaStatus(id string, playingIndex int) (speech.CinemaSnapshot, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return speech.CinemaSnapshot{}, errors.New("speech manager is unavailable")
	}
	return mgr.GetCinemaStatus(id, playingIndex)
}

func (s *Service) ListCinemaSessions() []speech.CinemaSnapshot {
	mgr := s.speechManager()
	if mgr == nil {
		return []speech.CinemaSnapshot{}
	}
	return mgr.ListCinemaSessions()
}

func (s *Service) CinemaPosterPath(id string) (string, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return "", errors.New("speech manager is unavailable")
	}
	return mgr.CinemaPosterPath(id)
}

func (s *Service) CinemaSourcePath(id string) (string, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return "", errors.New("speech manager is unavailable")
	}
	return mgr.CinemaSourcePath(id)
}

func (s *Service) CinemaSegmentPath(id string, idx int) (string, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return "", errors.New("speech manager is unavailable")
	}
	return mgr.CinemaSegmentPath(id, idx)
}

func (s *Service) BuildCinemaCombinedMP4(ctx context.Context, id string) (string, string, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return "", "", errors.New("speech manager is unavailable")
	}
	return mgr.BuildCinemaCombinedMP4(ctx, id)
}

func (s *Service) BuildCinemaM3U(id, baseURL string) (string, error) {
	mgr := s.speechManager()
	if mgr == nil {
		return "", errors.New("speech manager is unavailable")
	}
	return mgr.BuildCinemaM3U(id, baseURL)
}

func (s *Service) StopCinema(id string, removeFiles bool) error {
	mgr := s.speechManager()
	if mgr == nil {
		return nil
	}
	return mgr.StopCinema(id, removeFiles)
}
