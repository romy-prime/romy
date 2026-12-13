package speech

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"romy/internal/webacquire"
)

//go:embed worker.py
var embeddedWorkerPy []byte

//go:embed lipsync.py
var embeddedLipSyncPy []byte

//go:embed narrator.py
var embeddedNarratorPy []byte

//go:embed emotion.py
var embeddedEmotionPy []byte

const (
	KokoroModelURL  = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/kokoro-v1.0.int8.onnx"
	KokoroVoicesURL = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/voices-v1.0.bin"
	YuNetModelURL   = "https://huggingface.co/opencv/face_detection_yunet/resolve/main/face_detection_yunet_2023mar.onnx"
	Wav2LipGANURL   = "https://huggingface.co/crj/dl-ws/resolve/main/wav2lip_gan.onnx"
	workerIdleTTL   = 10 * time.Minute
)

// DefaultVoices enumerates the built-in natural English voices shipped in Kokoro-82M v1.0.
var DefaultVoices = []string{
	"af_heart", "bf_emma", "af_bella", "af_nova", "af_sarah", "bf_isabella", "af_nicole", "af_sky",
	"am_michael", "bm_george", "am_adam", "am_echo", "bm_lewis", "am_fenrir", "am_onyx", "am_eric",
}

// Status reports live readiness of Romy's managed Live Audio Translator & Dubber.
type Status struct {
	Installed        bool     `json:"installed"`
	WorkerRunning    bool     `json:"worker_running"`
	HasFFmpeg        bool     `json:"has_ffmpeg"`
	HasEspeak        bool     `json:"has_espeak"`
	HasRubberband    bool     `json:"has_rubberband"`
	HasKokoroFiles   bool     `json:"has_kokoro_files"`
	HasVocalScrubber bool     `json:"has_vocal_scrubber"`
	HasTorchCUDA     bool     `json:"has_torch_cuda"`
	HasRoFormer      bool     `json:"has_roformer"`
	HasVoiceCloner   bool     `json:"has_voice_cloner"`
	HasOpenCV        bool     `json:"has_opencv"`
	HasWav2Lip          bool     `json:"has_wav2lip"`
	HasMuseTalk         bool     `json:"has_musetalk"`
	HasOverlapSeparator bool     `json:"has_overlap_separator"`
	HasLipReader        bool     `json:"has_lip_reader"`
	PythonBinary        string   `json:"python_binary,omitempty"`
	VenvDir          string   `json:"venv_dir,omitempty"`
	ModelsDir        string   `json:"models_dir,omitempty"`
	Voices           []string `json:"voices"`
	WhisperModels    []string `json:"whisper_models"`
	Note             string   `json:"note"`
}

// DubRequest configures one live audio chunk or file translation & dubbing pass.
type DubRequest struct {
	AudioBytes     []byte  `json:"-"`
	Filename       string  `json:"filename,omitempty"`
	WhisperModel   string  `json:"whisper_model,omitempty"`   // small, medium, large-v3-turbo
	Task           string  `json:"task,omitempty"`            // translate (-> English) or transcribe
	SourceLanguage string  `json:"source_language,omitempty"` // "" = auto-detect
	Voice          string  `json:"voice,omitempty"`           // "auto" (shift by speaker) or explicit/custom Kokoro voice
	Speed          float64 `json:"speed,omitempty"`           // default 1.08
	Synthesize     bool    `json:"synthesize"`
	ScrubVocals    bool    `json:"scrub_vocals,omitempty"`    // strip original voices (keep music/SFX) & overlay English voices
	SeparatorMode  string  `json:"separator_mode,omitempty"`  // "fast", "cinema_roformer", "cinema_dereverb"
	VoiceCloneMode string  `json:"voice_clone_mode,omitempty"` // "standard", "acoustic_twin", "neural_clone"
	CinemaDSP      *bool   `json:"cinema_dsp,omitempty"`      // multiband speech-pocket ducking + room-match EQ (default true)
	VoiceGain      float64 `json:"voice_gain,omitempty"`      // default 0.78
	BGGain         float64 `json:"bg_gain,omitempty"`         // default 1.25 (boosts music/SFX/phone rings clearly)
	DuckGain       float64 `json:"duck_gain,omitempty"`       // default 0.82 (gentle background ducking under dialogue)
	PolishDialogue bool    `json:"polish_dialogue,omitempty"` // translate via fast local CUDA LLM into natural spoken movie English
	IsoSync        bool    `json:"iso_sync,omitempty"`        // isochronous mouth-duration matching (LLM target words + atempo/rubberband fit)
	PreserveLength  bool    `json:"preserve_length,omitempty"`   // lock output WAV sample length to input chunk (zero A/V drift in Cinema mode)
	ReturnSpeechBus   bool    `json:"return_speech_bus,omitempty"` // also return isolated 16k mono English speech track for Stage 2 Neural Lip-Sync
	VideoPath         string  `json:"video_path,omitempty"`        // optional chunk video path for visual narrator & lip-envelope overlap matching
	NarratorDetection bool    `json:"narrator_detection,omitempty"`
	SeparateOverlaps  bool    `json:"separate_overlaps,omitempty"`
	OverlapMixMode    string  `json:"overlap_mix_mode,omitempty"` // "sequence", "dual_duck", "subtitles_only"
	LipReadAssist     bool    `json:"lip_read_assist,omitempty"`
	EmotionActing     *bool   `json:"emotion_acting,omitempty"`   // direct acoustic+LLM emotional delivery inference & expressive acting (default true)
	OllamaURL         string  `json:"ollama_url,omitempty"`
	PolishModel       string  `json:"polish_model,omitempty"`
}

// LipSyncChunkRequest drives Stage 2 Neural Lip-Sync on one video chunk using clean dubbed dialogue audio.
type LipSyncChunkRequest struct {
	VideoPath         string       `json:"video_path"`
	SpeechWAVPath     string       `json:"speech_wav_path"`
	OutVideoPath      string       `json:"out_video_path"`
	Mode              string       `json:"mode"`                // "wav2lip_gan" or "musetalk"
	ActiveSpeakerOnly bool         `json:"active_speaker_only"` // only edit the currently speaking face
	Segments          []DubSegment `json:"segments"`
}

// LipSyncChunkResponse reports Stage 2 Neural Lip-Sync processing outcome for one video chunk.
type LipSyncChunkResponse struct {
	OK               bool   `json:"ok"`
	Applied          bool   `json:"applied"`
	EngineUsed       string `json:"engine_used,omitempty"`
	ActiveFaces      int    `json:"active_faces,omitempty"`
	EditedFrames     int    `json:"edited_frames,omitempty"`
	TotalFrames      int    `json:"total_frames,omitempty"`
	SkippedVoiceover int    `json:"skipped_voiceover,omitempty"`
	DurationMS       int64  `json:"duration_ms,omitempty"`
	Warning          string `json:"warning,omitempty"`
	Error            string `json:"error,omitempty"`
}

// VoiceBlendPart is one weighted Kokoro seed voice inside a custom blended voice.
type VoiceBlendPart struct {
	Voice  string  `json:"voice"`
	Weight float64 `json:"weight"`
}

// CustomVoice represents a 100% synthetic Kokoro multi-voice blend & DSP profile
// stored permanently in Romy's Voice Creator Studio for reuse across titles.
type CustomVoice struct {
	ID             string           `json:"id"`
	Slug           string           `json:"slug"`
	Name           string           `json:"name"`
	Recipe         []VoiceBlendPart `json:"recipe"`
	PitchSemitones float64          `json:"pitch_semitones"`
	Speed          float64          `json:"speed"`
	Gender         string           `json:"gender,omitempty"`         // female, male, neutral
	AgeGroup       string           `json:"age_group,omitempty"`      // young, average, old
	Timbre         string           `json:"timbre,omitempty"`         // deep, warm, balanced, bright, crisp
	Tags           []string         `json:"tags,omitempty"`           // searchable tags (gender, age, timbre, title)
	Origin         string           `json:"origin,omitempty"`         // auto_cast, saved_profile, manual
	SavedProfile   bool             `json:"saved_profile,omitempty"`  // true once user explicitly names & saves to Voice Profiles stack
	Engine         string           `json:"engine,omitempty"`         // "qwen3_twin" (neural voice twin) or "kokoro"
	TwinRefPath    string           `json:"twin_ref_path,omitempty"`  // 24 kHz studio-clean whole-title vocal twin WAV for Qwen3-TTS
	TwinRefSec     float64          `json:"twin_ref_sec,omitempty"`
	SourceTitle    string           `json:"source_title,omitempty"`   // title where voice was first generated
	SyntheticOnly  bool             `json:"synthetic_only,omitempty"` // always true: synthetic Kokoro blend, never a real person's voice
	PitchHz        float64          `json:"pitch_hz,omitempty"`
	BrightnessHz   float64          `json:"brightness_hz,omitempty"`
	Notes          string           `json:"notes,omitempty"`
	CreatedAt      string           `json:"created_at,omitempty"`
}

// CastMember describes one distinct character discovered during Pass 1 whole-title
// voice analysis, mapped to a unique tagged synthetic Voice Maker profile.
type CastMember struct {
	SpeakerID      string    `json:"speaker_id"`
	Role           string    `json:"role,omitempty"`           // "character" or "narrator"
	RoleReason     string    `json:"role_reason,omitempty"`    // e.g. "off-screen voice-over (4% face visible)"
	OnScreenRatio  float64   `json:"on_screen_ratio,omitempty"`
	StudioDryness  float64   `json:"studio_dryness,omitempty"`
	VoiceID        string    `json:"voice_id"`
	VoiceSlug      string    `json:"voice_slug,omitempty"`
	VoiceName      string    `json:"voice_name"`
	VoiceEngine    string    `json:"voice_engine,omitempty"`  // "qwen3-tts-twin" or "kokoro"
	TwinRefPath    string    `json:"twin_ref_path,omitempty"` // 24 kHz studio-clean whole-title vocal twin WAV
	Gender         string    `json:"gender"`
	AgeGroup       string    `json:"age_group"`
	Timbre         string    `json:"timbre"`
	Tags           []string  `json:"tags,omitempty"`
	PitchHz        float64   `json:"pitch_hz,omitempty"`
	BrightnessHz   float64   `json:"brightness_hz,omitempty"`
	F0Spread       float64   `json:"f0_spread,omitempty"`
	BaselineRMSDB  float64   `json:"baseline_rms_db,omitempty"`
	PitchSemitones float64   `json:"pitch_semitones,omitempty"`
	Speed          float64   `json:"speed,omitempty"`
	UtteranceCount int       `json:"utterance_count"`
	SpeechSec      float64   `json:"speech_sec"`
	FirstSeenSec   float64   `json:"first_seen_sec"`
	SampleQuote    string    `json:"sample_quote,omitempty"`
	SyntheticOnly  bool      `json:"synthetic_only"`
	ReusedExisting bool      `json:"reused_existing,omitempty"`
	MatchNote      string    `json:"match_note,omitempty"`
	Centroid       []float64 `json:"centroid,omitempty"`
}

// AnalyzeFullCastRequest runs Pass 1 whole-title voice discovery & synthetic cast generation.
type AnalyzeFullCastRequest struct {
	AudioPath           string
	VideoPath           string
	WhisperModel        string
	SourceLanguage      string
	Title               string
	MaxSpeakers         int
	SaveToVoiceMaker    bool
	ReuseExistingVoices bool
	NarratorDetection   bool
	VoiceCloneMode      string
	SeparatorMode       string
}

// AnalyzeFullCastResponse returns the resolved whole-title cast and updated Voice Maker library.
type AnalyzeFullCastResponse struct {
	OK                 bool          `json:"ok"`
	Error              string        `json:"error,omitempty"`
	DetectedLanguage   string        `json:"detected_language,omitempty"`
	TotalAudioSec      float64       `json:"total_audio_sec"`
	TotalSpeechSec     float64       `json:"total_speech_sec"`
	UtterancesAnalyzed int           `json:"utterances_analyzed"`
	Cast               []CastMember  `json:"cast"`
	CustomVoices       []CustomVoice `json:"custom_voices,omitempty"`
	DurationMS         int64         `json:"duration_ms"`
}

// SynthesizeRequest renders English speech from either a named voice or a live blend recipe.
type SynthesizeRequest struct {
	Text           string           `json:"text"`
	Voice          string           `json:"voice,omitempty"`
	Speed          float64          `json:"speed,omitempty"`
	PitchSemitones float64          `json:"pitch_semitones,omitempty"`
	Recipe         []VoiceBlendPart `json:"recipe,omitempty"`
}

// DubSegment describes one speaker-tagged translated utterance inside a chunk/file.
type DubSegment struct {
	Start               float64 `json:"start"`
	End                 float64 `json:"end"`
	Text                string  `json:"text"`
	SourceText          string  `json:"source_text,omitempty"`
	SpeakerID           string  `json:"speaker_id"`
	Role                string  `json:"role,omitempty"` // "character", "narrator", "restored_character"
	Voice               string  `json:"voice"`
	VoiceEngine         string  `json:"voice_engine,omitempty"`
	RestoredFromOverlap bool    `json:"restored_from_overlap,omitempty"`
	OverlapSeparator    string  `json:"overlap_separator,omitempty"`
	SpeakerChanged      bool    `json:"speaker_changed"`
	PitchHz             float64 `json:"pitch_hz,omitempty"`
	Emotion             string  `json:"emotion,omitempty"`           // angry, hateful, excited, happy, sad, fearful, sarcastic, whisper, serious, neutral
	EmotionEmoji        string  `json:"emotion_emoji,omitempty"`
	EmotionLabel        string  `json:"emotion_label,omitempty"`
	EmotionIntensity    float64 `json:"emotion_intensity,omitempty"` // 0.0..1.0
	TTSError            string  `json:"tts_error,omitempty"`
}

// DubResponse returns translated English text, speaker tracking metadata, and synthesized WAV audio.
type DubResponse struct {
	OK                  bool         `json:"ok"`
	Silent              bool         `json:"silent,omitempty"`
	Scrubbed            bool         `json:"scrubbed,omitempty"`
	ScrubWarning        string       `json:"scrub_warning,omitempty"`
	SeparatorUsed       string       `json:"separator_used,omitempty"`
	VoiceEngine         string       `json:"voice_engine,omitempty"`
	QwenTTSError        string       `json:"qwen_tts_error,omitempty"`
	DetectedLanguage    string       `json:"detected_language,omitempty"`
	LanguageProbability float64      `json:"language_probability,omitempty"`
	EnglishText         string       `json:"english_text,omitempty"`
	SRT                 string       `json:"srt,omitempty"`
	SpeakerID           string       `json:"speaker_id,omitempty"`
	SpeakerVoice        string       `json:"speaker_voice,omitempty"`
	SpeakerChanged      bool         `json:"speaker_changed,omitempty"`
	ActiveSpeakers      int          `json:"active_speakers,omitempty"`
	WhisperModel        string       `json:"whisper_model,omitempty"`
	WhisperDevice       string       `json:"whisper_device,omitempty"`
	PolishedBy          string       `json:"polished_by,omitempty"`
	AudioSeconds        float64      `json:"audio_seconds,omitempty"`
	DurationMS          int64        `json:"duration_ms,omitempty"`
	AudioWAVBase64      string       `json:"audio_wav_base64,omitempty"`
	SpeechWAVBase64     string       `json:"speech_wav_base64,omitempty"`
	Segments            []DubSegment `json:"segments,omitempty"`
	Error               string       `json:"error,omitempty"`
}

// SynthesizeResponse returns synthesized English WAV speech for a text string.
type SynthesizeResponse struct {
	OK             bool   `json:"ok"`
	SampleRate     int    `json:"sample_rate,omitempty"`
	VoiceEngine    string `json:"voice_engine,omitempty"`
	QwenTTSError   string `json:"qwen_tts_error,omitempty"`
	DurationMS     int64  `json:"duration_ms,omitempty"`
	AudioWAVBase64 string `json:"audio_wav_base64,omitempty"`
	Error          string `json:"error,omitempty"`
}

// Manager supervises Romy's managed speech venv, Kokoro/Whisper model weights,
// and persistent warm worker process.
type Manager struct {
	mu           sync.Mutex
	runtimesRoot string
	modelsDir    string

	workerRunning atomic.Bool
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	scanner       *bufio.Scanner
	stderrTail    *ringTailWriter
	idleTimer     *time.Timer

	cinemaMu       sync.Mutex
	cinemaSessions map[string]*cinemaSession

	netMu            sync.RWMutex
	outboundHTTPFn   func(time.Duration) *http.Client
	outboundEnvFn    func() map[string]string
	outboundProxyURL func() string
}

// SetOutboundNetwork configures Romy Core's split-tunnel WireGuard pool HTTP
// client and child-process proxy environment for all speech/cinema downloads.
func (m *Manager) SetOutboundNetwork(
	clientFn func(time.Duration) *http.Client,
	proxyEnvFn func() map[string]string,
	proxyURLFn func() string,
) {
	if m == nil {
		return
	}
	m.netMu.Lock()
	m.outboundHTTPFn = clientFn
	m.outboundEnvFn = proxyEnvFn
	m.outboundProxyURL = proxyURLFn
	m.netMu.Unlock()
}

func (m *Manager) outboundHTTPClient(timeout time.Duration) *http.Client {
	if m != nil {
		m.netMu.RLock()
		fn := m.outboundHTTPFn
		m.netMu.RUnlock()
		if fn != nil {
			return fn(timeout)
		}
	}
	return webacquire.NewWGPoolRouter(nil).HTTPClient(timeout)
}

func (m *Manager) outboundProxyEnv() map[string]string {
	if m != nil {
		m.netMu.RLock()
		fn := m.outboundEnvFn
		m.netMu.RUnlock()
		if fn != nil {
			return fn()
		}
	}
	return nil
}

func (m *Manager) outboundProxyURLString() string {
	if m != nil {
		m.netMu.RLock()
		fn := m.outboundProxyURL
		m.netMu.RUnlock()
		if fn != nil {
			return fn()
		}
	}
	return ""
}

func NewManager(runtimesRoot, modelsRoot string) *Manager {
	return &Manager{
		runtimesRoot: strings.TrimSpace(runtimesRoot),
		modelsDir:    filepath.Join(strings.TrimSpace(modelsRoot), "speech"),
	}
}

func (m *Manager) venvDir() string {
	return filepath.Join(m.runtimesRoot, "speech-venv")
}

func (m *Manager) venvPython() string {
	return filepath.Join(m.venvDir(), "bin", "python3")
}

func (m *Manager) workerScriptPath() string {
	return filepath.Join(m.runtimesRoot, "speech", "worker.py")
}

func (m *Manager) lipSyncScriptPath() string {
	return filepath.Join(m.runtimesRoot, "speech", "lipsync.py")
}

func (m *Manager) narratorScriptPath() string {
	return filepath.Join(m.runtimesRoot, "speech", "narrator.py")
}

func (m *Manager) emotionScriptPath() string {
	return filepath.Join(m.runtimesRoot, "speech", "emotion.py")
}

func (m *Manager) installMarkerPath() string {
	return filepath.Join(m.venvDir(), ".romy-speech-installed")
}

func (m *Manager) hasKokoroModelFiles() bool {
	voices := filepath.Join(m.modelsDir, "voices-v1.0.bin")
	if st, err := os.Stat(voices); err != nil || st.Size() < 1_000_000 {
		return false
	}
	for _, name := range []string{"kokoro-v1.0.int8.onnx", "kokoro-v1.0.onnx"} {
		if st, err := os.Stat(filepath.Join(m.modelsDir, name)); err == nil && st.Size() > 10_000_000 {
			return true
		}
	}
	return false
}

// Status inspects installation state without starting the worker.
func (m *Manager) Status() Status {
	running := m.workerRunning.Load()

	_, ffmpegErr := exec.LookPath("ffmpeg")
	_, rubberErr := exec.LookPath("rubberband")
	_, espeakErr := exec.LookPath("espeak-ng")
	if espeakErr != nil {
		_, espeakErr = exec.LookPath("espeak")
	}
	pyHost := findBestHostPython()
	_, markerErr := os.Stat(m.installMarkerPath())
	_, venvPyErr := os.Stat(m.venvPython())
	hasKokoro := m.hasKokoroModelFiles()
	installed := markerErr == nil && venvPyErr == nil && hasKokoro
	hasScrubber := false
	hasTorchCUDA := false
	hasVoiceCloner := false
	hasRoFormer := false
	hasOpenCV := false
	hasWav2Lip := false
	hasMuseTalk := false
	hasOverlapSep := false
	hasLipReader := false
	if installed {
		if matches, _ := filepath.Glob(filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "audio_separator")); len(matches) > 0 {
			hasScrubber = true
		}
		if matches, _ := filepath.Glob(filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "torch")); len(matches) > 0 {
			hasTorchCUDA = true
		}
		if matches, _ := filepath.Glob(filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "qwen_tts")); len(matches) > 0 {
			hasVoiceCloner = true
		}
		if matches, _ := filepath.Glob(filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "cv2")); len(matches) > 0 {
			hasOpenCV = true
		}
		if st, err := os.Stat(filepath.Join(m.modelsDir, "uvr", "model_bs_roformer_ep_317_sdr_12.9755.ckpt")); err == nil && st.Size() > 50_000_000 {
			hasRoFormer = true
		}
		if hasOpenCV {
			if st, err := os.Stat(filepath.Join(m.modelsDir, "lipsync", "wav2lip_gan.onnx")); err == nil && st.Size() > 20_000_000 {
				hasWav2Lip = true
			}
			if st, err := os.Stat(filepath.Join(m.modelsDir, "lipsync", "musetalkV15", "unet.pth")); err == nil && st.Size() > 100_000_000 {
				hasMuseTalk = true
			}
		}
		if sbMatches, _ := filepath.Glob(filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "speechbrain")); len(sbMatches) > 0 {
			if ckpts, _ := filepath.Glob(filepath.Join(m.modelsDir, "overlap-sep", "sepformer-whamr16k", "*.ckpt")); len(ckpts) > 0 {
				hasOverlapSep = true
			}
		}
		if avMatches, _ := filepath.Glob(filepath.Join(m.modelsDir, "avsr", "*")); len(avMatches) > 0 {
			hasLipReader = true
		}
	}

	note := "Ready for real-time foreign-language audio translation with automatic speaker-change voice shifting (faster-whisper + Kokoro-82M)."
	if !installed {
		note = "Not installed yet (~120 MB Kokoro-82M + faster-whisper Python venv). Click Install Live Speech Engine to set up automatically."
	} else if !running {
		note = "Installed and ready (worker warms up automatically on first audio chunk and unloads after 10m idle to keep VRAM free)."
	}

	return Status{
		Installed:        installed,
		WorkerRunning:    running,
		HasFFmpeg:        ffmpegErr == nil,
		HasEspeak:        espeakErr == nil,
		HasRubberband:    rubberErr == nil,
		HasKokoroFiles:   hasKokoro,
		HasVocalScrubber: hasScrubber,
		HasTorchCUDA:     hasTorchCUDA,
		HasRoFormer:      hasRoFormer,
		HasVoiceCloner:   hasVoiceCloner,
		HasOpenCV:        hasOpenCV,
		HasWav2Lip:          hasWav2Lip,
		HasMuseTalk:         hasMuseTalk,
		HasOverlapSeparator: hasOverlapSep,
		HasLipReader:        hasLipReader,
		PythonBinary:     pyHost,
		VenvDir:          m.venvDir(),
		ModelsDir:        m.modelsDir,
		Voices:           append([]string(nil), DefaultVoices...),
		WhisperModels:    []string{"small", "medium", "large-v3-turbo"},
		Note:             note,
	}
}

func findBestHostPython() string {
	// Prefer Python 3.12 / 3.13 for guaranteed prebuilt manylinux wheels (ctranslate2, onnxruntime).
	for _, cand := range []string{"python3.12", "python3.13", "python3.11", "python3"} {
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
	}
	return ""
}

// Install sets up Romy's managed speech Python virtual environment, installs
// faster-whisper + kokoro-onnx + soundfile + numpy, and downloads the Kokoro-82M
// ONNX weights (~120 MB total) cleanly with progress callbacks.
func (m *Manager) Install(ctx context.Context, onProgress func(pct float64, msg string)) error {
	report := func(pct float64, msg string) {
		if onProgress != nil {
			onProgress(pct, msg)
		}
	}
	if m.runtimesRoot == "" || m.modelsDir == "" {
		return errors.New("speech manager storage paths are not configured")
	}
	pyBin := findBestHostPython()
	if pyBin == "" {
		return errors.New("python3 is required to install Romy's managed speech engine")
	}

	report(5, "Preparing managed speech workspace ("+filepath.Base(pyBin)+")…")
	if err := os.MkdirAll(filepath.Dir(m.workerScriptPath()), 0o750); err != nil {
		return fmt.Errorf("create speech script dir: %w", err)
	}
	if err := os.MkdirAll(m.modelsDir, 0o750); err != nil {
		return fmt.Errorf("create speech models dir: %w", err)
	}
	if err := os.WriteFile(m.workerScriptPath(), embeddedWorkerPy, 0o750); err != nil {
		return fmt.Errorf("write speech worker script: %w", err)
	}
	if err := os.WriteFile(m.lipSyncScriptPath(), embeddedLipSyncPy, 0o750); err != nil {
		return fmt.Errorf("write lipsync helper script: %w", err)
	}
	if err := os.WriteFile(m.narratorScriptPath(), embeddedNarratorPy, 0o750); err != nil {
		return fmt.Errorf("write narrator helper script: %w", err)
	}
	if err := os.WriteFile(m.emotionScriptPath(), embeddedEmotionPy, 0o750); err != nil {
		return fmt.Errorf("write emotion acting helper script: %w", err)
	}

	if _, err := os.Stat(m.venvPython()); err != nil {
		report(12, "Creating managed Python virtual environment…")
		cmd := exec.CommandContext(ctx, pyBin, "-m", "venv", m.venvDir())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("create speech venv: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}

	pipBin := filepath.Join(m.venvDir(), "bin", "pip")
	pkgs := []string{"faster-whisper", "kokoro-onnx", "soundfile", "numpy"}
	if hasNVIDIAGPU() {
		pkgs = append(pkgs, "nvidia-cublas-cu12", "nvidia-cudnn-cu12", "onnxruntime-gpu")
	}
	report(22, "Installing faster-whisper, kokoro-onnx, soundfile, numpy"+func() string {
		if hasNVIDIAGPU() {
			return " + CUDA 12 runtime libs…"
		}
		return "…"
	}())
	pipArgs := append([]string{"install", "--upgrade", "--prefer-binary"}, pkgs...)
	pipCmd := exec.CommandContext(ctx, pipBin, pipArgs...)
	webacquire.ApplyProxyEnv(pipCmd, m.outboundProxyEnv())
	if out, err := pipCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pip install speech packages: %w (%s)", err, tailLines(string(out), 8))
	}

	// Best-effort install of ONNX vocal scrubber (audio-separator) for scrubbing
	// original foreign dialogue while keeping movie music & SFX intact.
	report(48, "Installing ONNX vocal scrubber (audio-separator for music/SFX preservation)…")
	scrubCmd := exec.CommandContext(ctx, pipBin, "install", "--upgrade", "--prefer-binary", "audio-separator")
	webacquire.ApplyProxyEnv(scrubCmd, m.outboundProxyEnv())
	_, _ = scrubCmd.CombinedOutput()

	// Download Kokoro-82M INT8 ONNX (~92 MB) + voices pack (~28 MB).
	modelDest := filepath.Join(m.modelsDir, "kokoro-v1.0.int8.onnx")
	if st, err := os.Stat(modelDest); err != nil || st.Size() < 50_000_000 {
		report(62, "Downloading Kokoro-82M INT8 ONNX voice model (~92 MB)…")
		if err := m.downloadFileAtomic(ctx, KokoroModelURL, modelDest); err != nil {
			return fmt.Errorf("download kokoro model: %w", err)
		}
	}
	voicesDest := filepath.Join(m.modelsDir, "voices-v1.0.bin")
	if st, err := os.Stat(voicesDest); err != nil || st.Size() < 10_000_000 {
		report(84, "Downloading Kokoro-82M multi-speaker voice pack (~28 MB)…")
		if err := m.downloadFileAtomic(ctx, KokoroVoicesURL, voicesDest); err != nil {
			return fmt.Errorf("download kokoro voices: %w", err)
		}
	}

	report(95, "Verifying speech engine imports…")
	checkCmd := exec.CommandContext(ctx, m.venvPython(), "-c", "import faster_whisper, kokoro_onnx, soundfile, numpy; print('OK')")
	if out, err := checkCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("verify speech imports: %w (%s)", err, tailLines(string(out), 6))
	}

	if err := os.WriteFile(m.installMarkerPath(), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o640); err != nil {
		return fmt.Errorf("write install marker: %w", err)
	}
	report(100, "Live Speech Engine (faster-whisper + Kokoro-82M) installed and ready!")
	return nil
}

// InstallCinemaPro upgrades Romy's managed speech venv with CUDA PyTorch,
// Qwen3-TTS-12Hz-0.6B-Base (zero-shot cross-lingual actor voice cloning),
// and pre-caches BS-RoFormer (12.98 SDR vocal/dialogue separation).
func (m *Manager) InstallCinemaPro(ctx context.Context, onProgress func(pct float64, msg string)) error {
	report := func(pct float64, msg string) {
		if onProgress != nil {
			onProgress(pct, msg)
		}
	}
	if _, err := os.Stat(m.venvPython()); err != nil {
		// Ensure base speech runtime exists first.
		if err := m.Install(ctx, func(pct float64, msg string) {
			report(pct*0.25, msg)
		}); err != nil {
			return err
		}
	}
	pipBin := filepath.Join(m.venvDir(), "bin", "pip")

	report(28, "Installing ABI-matched CUDA PyTorch, torchaudio, Qwen3-TTS & BS-RoFormer extras…")
	// Install torch, torchaudio, qwen-tts, audio-separator, and BS-RoFormer/UVR runtime deps
	// together in ONE pip resolution with eager upgrades against default PyPI (Linux PyPI torch
	// ships native CUDA 12 wheels with exact matching nvidia-nccl-cu12 / cublas / cudnn).
	sepPkg := "audio-separator"
	if hasNVIDIAGPU() {
		sepPkg = "audio-separator[gpu]"
	}
	installArgs := []string{
		"install", "--upgrade", "--prefer-binary",
		"torch", "torchaudio", "qwen-tts", "transformers==4.57.3", sepPkg,
		"audioread", "librosa", "einops", "rotary-embedding-torch", "beartype",
		"ml-collections", "pydub", "resampy", "pyyaml", "scipy",
	}
	if hasNVIDIAGPU() {
		installArgs = append(installArgs, "nvidia-nccl-cu12")
	}
	installCmd := exec.CommandContext(ctx, pipBin, installArgs...)
	webacquire.ApplyProxyEnv(installCmd, m.outboundProxyEnv())
	if out, err := installCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install Pro Cinema Python stack: %w (%s)", err, tailLines(string(out), 8))
	}

	report(60, "Verifying CUDA PyTorch, BS-RoFormer & Qwen3-TTS imports…")
	verifyCmd := exec.CommandContext(ctx, m.venvPython(), "-c", "import torch, torchaudio, qwen_tts, audioread, einops; from audio_separator.separator import Separator; print('PRO_IMPORTS_OK', torch.__version__, 'cuda=', torch.cuda.is_available())")
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		verifyCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
	}
	if out, err := verifyCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("verify Pro Cinema imports: %w (%s)", err, tailLines(string(out), 8))
	}

	report(74, "Downloading BS-RoFormer Cinema HQ vocal separator (model_bs_roformer_ep_317_sdr_12.9755.ckpt)…")
	uvrDir := filepath.Join(m.modelsDir, "uvr")
	_ = os.MkdirAll(uvrDir, 0o750)
	roScript := fmt.Sprintf(`from audio_separator.separator import Separator
sep = Separator(log_level=40, model_file_dir=%q, output_dir=%q)
sep.load_model(model_filename="model_bs_roformer_ep_317_sdr_12.9755.ckpt")
print("ROFORMER_OK")`, uvrDir, filepath.Join(m.modelsDir, "uvr-tmp"))
	roCmd := exec.CommandContext(ctx, m.venvPython(), "-c", roScript)
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		roCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
	}
	webacquire.ApplyProxyEnv(roCmd, m.outboundProxyEnv())
	if out, err := roCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pre-cache BS-RoFormer model: %w (%s)", err, tailLines(string(out), 6))
	}

	report(88, "Downloading Qwen3-TTS-12Hz-0.6B-Base cross-lingual actor voice cloner (~1.3 GB)…")
	hfCache := filepath.Join(m.modelsDir, "hf-cache")
	_ = os.MkdirAll(hfCache, 0o750)
	qwenScript := fmt.Sprintf(`import os
os.environ["HF_HOME"] = %q
from huggingface_hub import snapshot_download
snapshot_download("Qwen/Qwen3-TTS-12Hz-0.6B-Base")
print("QWEN_TTS_OK")`, hfCache)
	qwenCmd := exec.CommandContext(ctx, m.venvPython(), "-c", qwenScript)
	webacquire.ApplyProxyEnv(qwenCmd, m.outboundProxyEnv())
	if out, err := qwenCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pre-cache Qwen3-TTS model: %w (%s)", err, tailLines(string(out), 6))
	}

	// Recycle warm worker so newly installed PyTorch/Qwen3-TTS packages load cleanly on next dub.
	m.mu.Lock()
	m.stopLocked()
	m.mu.Unlock()

	report(100, "Pro Cinema Audio Pack (BS-RoFormer + Qwen3-TTS Actor Voice Cloner) installed and ready!")
	return nil
}

// InstallLipSync sets up Stage 2 Neural Lip-Sync inside Romy's managed speech venv:
//   - "wav2lip_gan": opencv-python-headless + YuNet 5-point face detector + Wav2Lip-GAN ONNX (~145 MB)
//   - "musetalk": also installs diffusers/accelerate/transformers + MuseTalk 1.5 weights + sd-vae-ft-mse + whisper-tiny
func (m *Manager) InstallLipSync(ctx context.Context, engine string, onProgress func(pct float64, msg string)) error {
	report := func(pct float64, msg string) {
		if onProgress != nil {
			onProgress(pct, msg)
		}
	}
	engine = strings.ToLower(strings.TrimSpace(engine))
	wantMuseTalk := engine == "musetalk" || engine == "musetalk_15" || engine == "all"

	if _, err := os.Stat(m.venvPython()); err != nil {
		if err := m.Install(ctx, func(pct float64, msg string) {
			report(pct*0.20, msg)
		}); err != nil {
			return err
		}
	}
	pipBin := filepath.Join(m.venvDir(), "bin", "pip")
	lsDir := filepath.Join(m.modelsDir, "lipsync")
	if err := os.MkdirAll(lsDir, 0o750); err != nil {
		return fmt.Errorf("create lipsync models dir: %w", err)
	}

	pkgs := []string{"opencv-python-headless"}
	if hasNVIDIAGPU() {
		pkgs = append(pkgs, "onnxruntime-gpu")
	}
	if wantMuseTalk {
		pkgs = append(pkgs, "torch", "diffusers", "transformers==4.57.3", "accelerate", "huggingface-hub")
		if hasNVIDIAGPU() {
			pkgs = append(pkgs, "nvidia-nccl-cu12")
		}
	}
	report(24, "Installing OpenCV & Neural Lip-Sync runtime dependencies…")
	pipArgs := append([]string{"install", "--upgrade", "--prefer-binary"}, pkgs...)
	pipCmd := exec.CommandContext(ctx, pipBin, pipArgs...)
	webacquire.ApplyProxyEnv(pipCmd, m.outboundProxyEnv())
	if out, err := pipCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install lipsync Python packages: %w (%s)", err, tailLines(string(out), 8))
	}

	yunetDest := filepath.Join(lsDir, "face_detection_yunet_2023mar.onnx")
	if st, err := os.Stat(yunetDest); err != nil || st.Size() < 50_000 {
		report(42, "Downloading OpenCV YuNet 5-point Active Speaker face detector (~230 KB)…")
		if err := m.downloadFileAtomic(ctx, YuNetModelURL, yunetDest); err != nil {
			return fmt.Errorf("download YuNet face detector: %w", err)
		}
	}

	wav2lipDest := filepath.Join(lsDir, "wav2lip_gan.onnx")
	if st, err := os.Stat(wav2lipDest); err != nil || st.Size() < 20_000_000 {
		report(55, "Downloading Wav2Lip-GAN ONNX (~145 MB, 35–60 fps on RTX 4060)…")
		if err := m.downloadFileAtomic(ctx, Wav2LipGANURL, wav2lipDest); err != nil {
			return fmt.Errorf("download Wav2Lip-GAN ONNX: %w", err)
		}
	}

	if wantMuseTalk {
		report(72, "Downloading MuseTalk 1.5 Cinema HD weights (~3.4 GB) + SD-VAE-FT-MSE + Whisper-Tiny…")
		hfCache := filepath.Join(m.modelsDir, "hf-cache")
		_ = os.MkdirAll(hfCache, 0o750)
		mtScript := fmt.Sprintf(`import os
os.environ["HF_HOME"] = %q
from huggingface_hub import hf_hub_download, snapshot_download
ls_dir = %q
hf_hub_download("TMElyralab/MuseTalk", filename="musetalkV15/musetalk.json", local_dir=ls_dir)
hf_hub_download("TMElyralab/MuseTalk", filename="musetalkV15/unet.pth", local_dir=ls_dir)
snapshot_download("stabilityai/sd-vae-ft-mse", local_dir=os.path.join(ls_dir, "sd-vae-ft-mse"), allow_patterns=["*.json", "*.safetensors", "*.bin"])
snapshot_download("openai/whisper-tiny", local_dir=os.path.join(ls_dir, "whisper-tiny"), allow_patterns=["*.json", "*.safetensors", "*.bin"])
print("MUSETALK_OK")`, hfCache, lsDir)
		mtCmd := exec.CommandContext(ctx, m.venvPython(), "-c", mtScript)
		if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
			mtCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
		}
		webacquire.ApplyProxyEnv(mtCmd, m.outboundProxyEnv())
		if out, err := mtCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("download MuseTalk 1.5 weights: %w (%s)", err, tailLines(string(out), 8))
		}
	}

	report(94, "Verifying Neural Lip-Sync imports & weights…")
	checkExpr := "import cv2, onnxruntime; print('LIPSYNC_OK', cv2.__version__)"
	if wantMuseTalk {
		checkExpr = "import cv2, torch, diffusers, transformers; print('MUSETALK_IMPORTS_OK', cv2.__version__, 'cuda=', torch.cuda.is_available())"
	}
	checkCmd := exec.CommandContext(ctx, m.venvPython(), "-c", checkExpr)
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		checkCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
	}
	if out, err := checkCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("verify lipsync imports: %w (%s)", err, tailLines(string(out), 6))
	}

	m.mu.Lock()
	m.stopLocked()
	m.mu.Unlock()

	if wantMuseTalk {
		report(100, "Stage 2 Neural Lip-Sync Pack (Wav2Lip-GAN + MuseTalk 1.5 Cinema HD) ready!")
	} else {
		report(100, "Stage 2 Neural Lip-Sync Pack (Active Speaker Detection + Wav2Lip-GAN) ready!")
	}
	return nil
}

// InstallOverlapSeparator installs SpeechBrain + SepFormer-WHAMR-16k (~110 MB)
// into Romy's managed speech-venv for 2-speaker Narrator-over-Character vocal separation.
func (m *Manager) InstallOverlapSeparator(ctx context.Context, onProgress func(pct float64, msg string)) error {
	report := func(pct float64, msg string) {
		if onProgress != nil {
			onProgress(pct, msg)
		}
	}
	if _, err := os.Stat(m.venvPython()); err != nil {
		return errors.New("install the base Live Speech Engine first before adding the Overlap Speech Separator")
	}

	report(12, "Installing SpeechBrain (2-speaker neural overlap separator) into speech-venv…")
	pipBin := filepath.Join(m.venvDir(), "bin", "pip")
	pipArgs := []string{"install", "--upgrade", "--no-cache-dir", "speechbrain", "huggingface-hub"}
	pipCmd := exec.CommandContext(ctx, pipBin, pipArgs...)
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		pipCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
	}
	webacquire.ApplyProxyEnv(pipCmd, m.outboundProxyEnv())
	if out, err := pipCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install speechbrain: %w (%s)", err, tailLines(string(out), 8))
	}

	sepDir := filepath.Join(m.modelsDir, "overlap-sep", "sepformer-whamr16k")
	if err := os.MkdirAll(sepDir, 0o750); err != nil {
		return err
	}

	report(55, "Downloading SepFormer-WHAMR-16k (~110 MB) for Narrator-over-Character separation…")
	hfCache := filepath.Join(m.modelsDir, "hf-cache")
	_ = os.MkdirAll(hfCache, 0o750)
	dlScript := fmt.Sprintf(`import os
os.environ["HF_HOME"] = %q
from huggingface_hub import snapshot_download
snapshot_download("speechbrain/sepformer-whamr16k", local_dir=%q)
print("SEPFORMER_OK")`, hfCache, sepDir)
	dlCmd := exec.CommandContext(ctx, m.venvPython(), "-c", dlScript)
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		dlCmd.Env = setEnvVar(append([]string(nil), os.Environ()...), "LD_LIBRARY_PATH", ldPath)
	}
	webacquire.ApplyProxyEnv(dlCmd, m.outboundProxyEnv())
	if out, err := dlCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("download sepformer-whamr16k: %w (%s)", err, tailLines(string(out), 8))
	}

	report(92, "Verifying SepFormer overlap separator…")
	chk := exec.CommandContext(ctx, m.venvPython(), "-c", "import speechbrain; print('SB_OK', speechbrain.__version__)")
	if out, err := chk.CombinedOutput(); err != nil {
		return fmt.Errorf("verify speechbrain: %w (%s)", err, tailLines(string(out), 6))
	}

	m.mu.Lock()
	m.stopLocked()
	m.mu.Unlock()
	report(100, "2-Speaker Overlap Separator (SepFormer-WHAMR-16k) ready!")
	return nil
}

// LipSyncChunk runs Stage 2 Neural Lip-Sync (Active Speaker Detection + Wav2Lip-GAN / MuseTalk 1.5)
// on a single video chunk driven by clean dubbed English dialogue audio.
func (m *Manager) LipSyncChunk(ctx context.Context, req LipSyncChunkRequest) (LipSyncChunkResponse, error) {
	if strings.TrimSpace(req.VideoPath) == "" || strings.TrimSpace(req.SpeechWAVPath) == "" || strings.TrimSpace(req.OutVideoPath) == "" {
		return LipSyncChunkResponse{}, errors.New("video_path, speech_wav_path, and out_video_path are required")
	}
	payload := map[string]any{
		"action":              "lipsync_chunk",
		"video_path":          req.VideoPath,
		"speech_wav_path":     req.SpeechWAVPath,
		"out_video_path":      req.OutVideoPath,
		"mode":                nonEmptyStr(req.Mode, "wav2lip_gan"),
		"active_speaker_only": req.ActiveSpeakerOnly,
		"segments":            req.Segments,
	}
	raw, err := m.callWorker(ctx, payload)
	if err != nil {
		return LipSyncChunkResponse{}, err
	}
	var resp LipSyncChunkResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return LipSyncChunkResponse{}, fmt.Errorf("decode lipsync response: %w", err)
	}
	if !resp.OK {
		return resp, errors.New(nonEmptyStr(resp.Error, "neural lip-sync chunk failed"))
	}
	return resp, nil
}

// Dub translates an audio chunk or file into English with speaker-change detection
// and dynamic multi-voice Kokoro-82M English synthesis.
func (m *Manager) Dub(ctx context.Context, req DubRequest) (DubResponse, error) {
	if len(req.AudioBytes) == 0 {
		return DubResponse{}, errors.New("audio data is required")
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(req.Filename)))
	if ext == "" {
		ext = ".wav"
	}
	cinemaDSP := true
	if req.CinemaDSP != nil {
		cinemaDSP = *req.CinemaDSP
	}
	emotionActing := true
	if req.EmotionActing != nil {
		emotionActing = *req.EmotionActing
	}
	payload := map[string]any{
		"action":           "dub",
		"audio_base64":     base64.StdEncoding.EncodeToString(req.AudioBytes),
		"ext":              ext,
		"whisper_model":    nonEmptyStr(req.WhisperModel, "small"),
		"task":             nonEmptyStr(req.Task, "translate"),
		"source_language":  strings.TrimSpace(req.SourceLanguage),
		"voice":            nonEmptyStr(req.Voice, "auto"),
		"speed":            req.Speed,
		"synthesize":       req.Synthesize,
		"scrub_vocals":     req.ScrubVocals,
		"separator_mode":   nonEmptyStr(req.SeparatorMode, "fast"),
		"voice_clone_mode": nonEmptyStr(req.VoiceCloneMode, "acoustic_twin"),
		"cinema_dsp":       cinemaDSP,
		"voice_gain":       req.VoiceGain,
		"bg_gain":          req.BGGain,
		"duck_gain":        req.DuckGain,
		"polish_dialogue":   req.PolishDialogue,
		"iso_sync":          req.IsoSync,
		"preserve_length":    req.PreserveLength,
		"return_speech_bus":  req.ReturnSpeechBus,
		"video_path":         strings.TrimSpace(req.VideoPath),
		"narrator_detection": req.NarratorDetection,
		"separate_overlaps":  req.SeparateOverlaps,
		"overlap_mix_mode":   nonEmptyStr(req.OverlapMixMode, "sequence"),
		"lip_read_assist":    req.LipReadAssist,
		"emotion_acting":     emotionActing,
		"ollama_url":         strings.TrimSpace(req.OllamaURL),
		"polish_model":     strings.TrimSpace(req.PolishModel),
	}
	raw, err := m.callWorker(ctx, payload)
	if err != nil {
		return DubResponse{}, err
	}
	var resp DubResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return DubResponse{}, fmt.Errorf("decode speech worker response: %w", err)
	}
	if !resp.OK {
		return resp, errors.New(nonEmptyStr(resp.Error, "speech worker error"))
	}
	return resp, nil
}

// Synthesize converts English text into natural Kokoro-82M WAV speech using a
// built-in voice, saved custom voice ("custom:<slug>"), or live blend recipe.
func (m *Manager) Synthesize(ctx context.Context, req SynthesizeRequest) (SynthesizeResponse, error) {
	if strings.TrimSpace(req.Text) == "" {
		return SynthesizeResponse{}, errors.New("text is required")
	}
	payload := map[string]any{
		"action":          "synthesize",
		"text":            req.Text,
		"voice":           nonEmptyStr(req.Voice, "af_heart"),
		"speed":           req.Speed,
		"pitch_semitones": req.PitchSemitones,
	}
	if len(req.Recipe) > 0 {
		payload["recipe"] = req.Recipe
	}
	raw, err := m.callWorker(ctx, payload)
	if err != nil {
		return SynthesizeResponse{}, err
	}
	var resp SynthesizeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return SynthesizeResponse{}, fmt.Errorf("decode synthesize response: %w", err)
	}
	if !resp.OK {
		return resp, errors.New(nonEmptyStr(resp.Error, "speech synthesize failed"))
	}
	return resp, nil
}

// ListCustomVoices reads saved custom blended voices directly from disk (no worker startup needed).
func (m *Manager) ListCustomVoices() []CustomVoice {
	dir := filepath.Join(m.modelsDir, "custom-voices")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []CustomVoice{}
	}
	out := make([]CustomVoice, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rErr != nil {
			continue
		}
		var cv CustomVoice
		if json.Unmarshal(raw, &cv) == nil && cv.ID != "" {
			out = append(out, cv)
		}
	}
	// Put user-saved Voice Profiles first, then auto-cast voices.
	savedList := make([]CustomVoice, 0, len(out))
	autoList := make([]CustomVoice, 0, len(out))
	for _, v := range out {
		if v.SavedProfile || v.Origin == "saved_profile" || v.Origin == "manual" {
			savedList = append(savedList, v)
		} else {
			autoList = append(autoList, v)
		}
	}
	return append(savedList, autoList...)
}

// RenameAndSaveCustomVoice renames a discovered cast voice (e.g. "Voice-1" -> "Broncano")
// and promotes it to the permanent Saved Voice Profiles stack while preserving its
// Qwen3-TTS Neural Voice Twin WAV reference and updating any live Cinema cast board.
func (m *Manager) RenameAndSaveCustomVoice(idOrSlug, newName, gender, ageGroup, role string) (CustomVoice, error) {
	clean := strings.TrimPrefix(strings.TrimSpace(idOrSlug), "custom:")
	if clean == "" || strings.ContainsAny(clean, `/\..`) {
		return CustomVoice{}, errors.New("invalid voice id/slug")
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return CustomVoice{}, errors.New("a voice profile name is required")
	}
	p := filepath.Join(m.modelsDir, "custom-voices", clean+".json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return CustomVoice{}, fmt.Errorf("voice profile %q not found", clean)
	}
	var cv CustomVoice
	if err := json.Unmarshal(raw, &cv); err != nil {
		return CustomVoice{}, fmt.Errorf("decode voice profile: %w", err)
	}
	cv.Name = newName
	cv.Origin = "saved_profile"
	cv.SavedProfile = true
	if g := strings.ToLower(strings.TrimSpace(gender)); g == "male" || g == "female" || g == "neutral" {
		cv.Gender = g
	}
	if a := strings.ToLower(strings.TrimSpace(ageGroup)); a == "young" || a == "average" || a == "old" {
		cv.AgeGroup = a
	}
	// Refresh searchable tags cleanly
	tagSet := map[string]bool{}
	tags := make([]string, 0, len(cv.Tags)+4)
	addTag := func(t string) {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !tagSet[t] {
			tagSet[t] = true
			tags = append(tags, t)
		}
	}
	addTag(cv.Gender)
	addTag(cv.AgeGroup)
	addTag(cv.Timbre)
	if cv.TwinRefPath != "" || cv.Engine == "qwen3_twin" {
		addTag("neural-twin")
	}
	if strings.EqualFold(strings.TrimSpace(role), "narrator") {
		addTag("narrator")
	}
	addTag("saved-profile")
	for _, t := range cv.Tags {
		tl := strings.ToLower(strings.TrimSpace(t))
		if tl == "male" || tl == "female" || tl == "neutral" || tl == "auto-cast" {
			continue
		}
		addTag(tl)
	}
	cv.Tags = tags
	outRaw, err := json.MarshalIndent(cv, "", "  ")
	if err != nil {
		return CustomVoice{}, err
	}
	if err := os.WriteFile(p, outRaw, 0o640); err != nil {
		return CustomVoice{}, err
	}

	// Update any active cinema session's cast display name immediately
	m.cinemaMu.Lock()
	for _, sess := range m.cinemaSessions {
		sess.mu.Lock()
		for i := range sess.cast {
			if sess.cast[i].VoiceID == cv.ID || sess.cast[i].VoiceSlug == cv.Slug {
				sess.cast[i].VoiceName = cv.Name
				if cv.Gender != "" {
					sess.cast[i].Gender = cv.Gender
				}
				if cv.AgeGroup != "" {
					sess.cast[i].AgeGroup = cv.AgeGroup
				}
			}
		}
		sess.mu.Unlock()
	}
	m.cinemaMu.Unlock()

	return cv, nil
}

// SaveCustomVoice persists a blended & pitch-tuned custom voice profile.
func (m *Manager) SaveCustomVoice(in CustomVoice) (CustomVoice, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return CustomVoice{}, errors.New("voice name is required")
	}
	if len(in.Recipe) == 0 {
		return CustomVoice{}, errors.New("at least one seed voice is required in recipe")
	}
	var slugB strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			slugB.WriteRune(r)
		} else if r == ' ' {
			slugB.WriteByte('-')
		}
	}
	slug := strings.Trim(slugB.String(), "-")
	if slug == "" {
		slug = "custom-voice"
	}
	in.Slug = slug
	in.ID = "custom:" + slug
	if in.Speed <= 0 {
		in.Speed = 1.05
	}
	in.SyntheticOnly = true
	if strings.TrimSpace(in.Gender) == "" {
		in.Gender = "neutral"
	} else {
		in.Gender = strings.ToLower(strings.TrimSpace(in.Gender))
	}
	if strings.TrimSpace(in.AgeGroup) == "" {
		in.AgeGroup = "average"
	} else {
		in.AgeGroup = strings.ToLower(strings.TrimSpace(in.AgeGroup))
	}
	if strings.TrimSpace(in.Timbre) == "" {
		in.Timbre = "balanced"
	} else {
		in.Timbre = strings.ToLower(strings.TrimSpace(in.Timbre))
	}
	if strings.TrimSpace(in.Origin) == "" {
		in.Origin = "manual"
	}
	if strings.TrimSpace(in.CreatedAt) == "" {
		in.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	// Ensure core classification tags are always searchable
	tagSet := map[string]bool{}
	cleanTags := make([]string, 0, len(in.Tags)+4)
	addTag := func(t string) {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !tagSet[t] {
			tagSet[t] = true
			cleanTags = append(cleanTags, t)
		}
	}
	addTag(in.Gender)
	addTag(in.AgeGroup)
	addTag(in.Timbre)
	addTag("synthetic")
	for _, t := range in.Tags {
		addTag(t)
	}
	in.Tags = cleanTags
	dir := filepath.Join(m.modelsDir, "custom-voices")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return CustomVoice{}, err
	}
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return CustomVoice{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, slug+".json"), raw, 0o640); err != nil {
		return CustomVoice{}, err
	}
	return in, nil
}

// DeleteCustomVoice removes a saved custom voice profile.
func (m *Manager) DeleteCustomVoice(slug string) error {
	clean := strings.TrimPrefix(strings.TrimSpace(slug), "custom:")
	if clean == "" || strings.ContainsAny(clean, `/\..`) {
		return errors.New("invalid voice slug")
	}
	p := filepath.Join(m.modelsDir, "custom-voices", clean+".json")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(filepath.Join(m.modelsDir, "custom-voices", clean+"_twin.wav"))
	return nil
}

// AnalyzeSeedVoice extracts fundamental pitch/register from an uploaded seed
// clip and returns a suggested fast Kokoro blend recipe.
func (m *Manager) AnalyzeSeedVoice(ctx context.Context, audioBytes []byte, filename string) (map[string]any, error) {
	if len(audioBytes) == 0 {
		return nil, errors.New("seed audio clip is required")
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	if ext == "" {
		ext = ".wav"
	}
	raw, err := m.callWorker(ctx, map[string]any{
		"action":       "analyze_seed",
		"audio_base64": base64.StdEncoding.EncodeToString(audioBytes),
		"ext":          ext,
	})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ResetSpeakers clears tracked speaker voice fingerprints (e.g. starting a new film).
func (m *Manager) ResetSpeakers(ctx context.Context) error {
	if !m.workerRunning.Load() {
		return nil
	}
	_, err := m.callWorker(ctx, map[string]any{"action": "reset_speakers"})
	return err
}

// AnalyzeFullCast runs Pass 1 whole-title cast discovery across an extracted
// 16 kHz mono WAV audio track, permanently saving each discovered character's
// unique tagged synthetic Kokoro voice into Voice Maker.
func (m *Manager) AnalyzeFullCast(ctx context.Context, req AnalyzeFullCastRequest) (AnalyzeFullCastResponse, error) {
	if strings.TrimSpace(req.AudioPath) == "" {
		return AnalyzeFullCastResponse{}, errors.New("audio_path is required for full cast analysis")
	}
	maxSp := req.MaxSpeakers
	if maxSp <= 0 {
		maxSp = 8
	}
	raw, err := m.callWorker(ctx, map[string]any{
		"action":                "analyze_full_cast",
		"audio_path":            req.AudioPath,
		"video_path":            strings.TrimSpace(req.VideoPath),
		"whisper_model":         nonEmptyStr(req.WhisperModel, "small"),
		"source_language":       strings.TrimSpace(req.SourceLanguage),
		"title":                 strings.TrimSpace(req.Title),
		"max_speakers":          maxSp,
		"save_to_voice_maker":   req.SaveToVoiceMaker,
		"reuse_existing_voices": req.ReuseExistingVoices,
		"narrator_detection":    req.NarratorDetection,
		"voice_clone_mode":      nonEmptyStr(req.VoiceCloneMode, "neural_twin"),
		"separator_mode":        nonEmptyStr(req.SeparatorMode, "cinema_roformer"),
	})
	if err != nil {
		return AnalyzeFullCastResponse{}, err
	}
	var out AnalyzeFullCastResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return AnalyzeFullCastResponse{}, err
	}
	if !out.OK {
		return out, errors.New(nonEmptyStr(out.Error, "whole-title cast analysis failed"))
	}
	return out, nil
}

// LoadLockedCast pre-seeds the warm speech worker with finalized whole-title
// character centroids & locked synthetic Voice Maker voices before Pass 2 begins at 00:00.
func (m *Manager) LoadLockedCast(ctx context.Context, cast []CastMember) error {
	_, err := m.callWorker(ctx, map[string]any{
		"action": "load_locked_cast",
		"cast":   cast,
	})
	return err
}

// Close stops any warm speech worker subprocess and cleans up active Cinema sessions.
func (m *Manager) Close() error {
	m.closeAllCinemaSessions()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
	return nil
}

func (m *Manager) callWorker(ctx context.Context, payload map[string]any) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.ensureWorkerLocked(ctx); err != nil {
		return nil, err
	}
	if m.idleTimer != nil {
		m.idleTimer.Stop()
	}

	line, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	line = append(line, '\n')

	// Capture handles locally before launching async write & read goroutines so
	// large (>64 KiB) base64 WAV payloads can never deadlock stdin/stdout pipes
	// and ctx.Done() can always tear down the worker immediately.
	stdin := m.stdin
	scanner := m.scanner
	stderrTail := m.stderrTail

	writeErrCh := make(chan error, 1)
	go func() {
		_, wErr := stdin.Write(line)
		writeErrCh <- wErr
	}()

	type readRes struct {
		data []byte
		err  error
	}
	readCh := make(chan readRes, 1)
	go func() {
		if !scanner.Scan() {
			sErr := scanner.Err()
			if sErr == nil {
				sErr = errors.New("speech worker exited unexpectedly")
			}
			readCh <- readRes{err: sErr}
			return
		}
		cp := append([]byte(nil), scanner.Bytes()...)
		readCh <- readRes{data: cp}
	}()

	writeDone := false
	for {
		select {
		case <-ctx.Done():
			m.stopLocked()
			return nil, ctx.Err()
		case wErr := <-writeErrCh:
			writeDone = true
			if wErr != nil {
				m.stopLocked()
				return nil, fmt.Errorf("write to speech worker: %w", wErr)
			}
			writeErrCh = nil // don't re-select on nil channel
		case r := <-readCh:
			if !writeDone {
				// Worker responded/exited before write finished; check for write completion briefly.
				select {
				case <-writeErrCh:
				case <-time.After(100 * time.Millisecond):
				}
			}
			if r.err != nil {
				detail := ""
				if stderrTail != nil {
					detail = tailLines(stderrTail.String(), 4)
				}
				m.stopLocked()
				if detail != "" {
					return nil, fmt.Errorf("%w (%s)", r.err, detail)
				}
				return nil, r.err
			}
			trimmed := bytes.TrimSpace(r.data)
			if len(trimmed) == 0 || trimmed[0] != '{' {
				// Guard against protocol desync: recycle worker so next request starts clean.
				m.stopLocked()
				preview := string(trimmed)
				if len(preview) > 120 {
					preview = preview[:120] + "…"
				}
				return nil, fmt.Errorf("speech worker emitted non-JSON protocol line (%q); worker recycled", preview)
			}
			m.idleTimer = time.AfterFunc(workerIdleTTL, func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.stopLocked()
			})
			return trimmed, nil
		}
	}
}

func (m *Manager) ensureWorkerLocked(ctx context.Context) error {
	if m.cmd != nil && m.cmd.Process != nil {
		return nil
	}
	if _, err := os.Stat(m.venvPython()); err != nil {
		return errors.New("Romy Live Speech Engine is not installed yet — click Install Live Speech Engine first")
	}
	if err := os.MkdirAll(filepath.Dir(m.workerScriptPath()), 0o750); err != nil {
		return err
	}
	// Always refresh embedded worker.py + lipsync.py so updates take effect immediately on restart.
	if err := os.WriteFile(m.workerScriptPath(), embeddedWorkerPy, 0o750); err != nil {
		return fmt.Errorf("write speech worker script: %w", err)
	}
	if err := os.WriteFile(m.lipSyncScriptPath(), embeddedLipSyncPy, 0o750); err != nil {
		return fmt.Errorf("write lipsync helper script: %w", err)
	}
	if err := os.WriteFile(m.narratorScriptPath(), embeddedNarratorPy, 0o750); err != nil {
		return fmt.Errorf("write narrator helper script: %w", err)
	}
	if err := os.WriteFile(m.emotionScriptPath(), embeddedEmotionPy, 0o750); err != nil {
		return fmt.Errorf("write emotion acting helper script: %w", err)
	}

	cmd := exec.Command(m.venvPython(), "-u", m.workerScriptPath(), m.modelsDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	env := append([]string(nil), os.Environ()...)
	env = append(env, "PYTHONUNBUFFERED=1")
	hfCache := filepath.Join(m.modelsDir, "hf-cache")
	_ = os.MkdirAll(hfCache, 0o750)
	env = setEnvVar(env, "HF_HOME", hfCache)
	env = setEnvVar(env, "HUGGINGFACE_HUB_CACHE", filepath.Join(hfCache, "hub"))
	if ldPath := m.buildCUDALibraryPath(); ldPath != "" {
		env = setEnvVar(env, "LD_LIBRARY_PATH", ldPath)
	}
	cmd.Env = webacquire.MergeEnv(env, m.outboundProxyEnv())
	stderrTail := newRingTailWriter(4096)
	cmd.Stderr = stderrTail
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start speech worker: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024) // up to 64 MiB WAV JSON line

	readyCh := make(chan error, 1)
	go func() {
		if !scanner.Scan() {
			sErr := scanner.Err()
			if sErr == nil {
				sErr = errors.New("speech worker terminated during startup")
			}
			readyCh <- sErr
			return
		}
		var hello struct {
			OK    bool   `json:"ok"`
			Ready bool   `json:"ready"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &hello); err != nil || !hello.OK {
			readyCh <- fmt.Errorf("speech worker startup failed: %s", strings.TrimSpace(string(scanner.Bytes())))
			return
		}
		readyCh <- nil
	}()

	killStartup := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}

	select {
	case <-ctx.Done():
		killStartup()
		return ctx.Err()
	case err := <-readyCh:
		if err != nil {
			killStartup()
			if detail := tailLines(stderrTail.String(), 4); detail != "" {
				return fmt.Errorf("%w (%s)", err, detail)
			}
			return err
		}
	case <-time.After(15 * time.Second):
		killStartup()
		return errors.New("timed out waiting for speech worker startup")
	}

	m.cmd = cmd
	m.stdin = stdin
	m.scanner = scanner
	m.stderrTail = stderrTail
	m.workerRunning.Store(true)
	return nil
}

func (m *Manager) stopLocked() {
	m.workerRunning.Store(false)
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	if m.stdin != nil {
		_ = m.stdin.Close()
		m.stdin = nil
	}
	if m.cmd != nil {
		if m.cmd.Process != nil {
			_ = syscall.Kill(-m.cmd.Process.Pid, syscall.SIGKILL)
			_ = m.cmd.Process.Kill()
		}
		_ = m.cmd.Wait()
		m.cmd = nil
	}
	m.scanner = nil
	m.stderrTail = nil
}

func (m *Manager) downloadFileAtomic(ctx context.Context, rawURL, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RomySpeechInstaller/1.0")
	client := m.outboundHTTPClient(10 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, rawURL)
	}
	tmp := dest + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, dest)
}

func hasNVIDIAGPU() bool {
	if _, err := os.Stat("/dev/nvidia0"); err == nil {
		return true
	}
	if _, err := exec.LookPath("nvidia-smi"); err == nil {
		return true
	}
	return false
}

func (m *Manager) buildCUDALibraryPath() string {
	var dirs []string
	seen := map[string]bool{}
	addDir := func(d string) {
		if d == "" || seen[d] {
			return
		}
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	// Discover ONLY cublas & cudnn inside speech-venv (needed by faster-whisper/ctranslate2
	// and onnxruntime-gpu). Never export sibling venvs' nvidia/nccl or other libs into
	// LD_LIBRARY_PATH, which would override PyTorch's own RUNPATH and cause ABI mismatches
	// like "undefined symbol: ncclCommResume".
	addedLocal := 0
	for _, sub := range []string{"cublas", "cudnn"} {
		pattern := filepath.Join(m.venvDir(), "lib", "python*", "site-packages", "nvidia", sub, "lib")
		if matches, err := filepath.Glob(pattern); err == nil {
			for _, p := range matches {
				before := len(dirs)
				addDir(p)
				if len(dirs) > before {
					addedLocal++
				}
			}
		}
	}
	if addedLocal == 0 {
		for _, sub := range []string{"cublas", "cudnn"} {
			pattern := filepath.Join(m.runtimesRoot, "comfyui-venv", "lib", "python*", "site-packages", "nvidia", sub, "lib")
			if matches, err := filepath.Glob(pattern); err == nil {
				for _, p := range matches {
					addDir(p)
				}
			}
		}
	}
	for _, sysDir := range []string{"/opt/cuda/lib64", "/usr/local/cuda/lib64", "/usr/lib/ollama/cuda_v12", "/usr/lib64/ollama/cuda_v12"} {
		addDir(sysDir)
	}
	if existing := strings.TrimSpace(os.Getenv("LD_LIBRARY_PATH")); existing != "" {
		for _, part := range strings.Split(existing, ":") {
			addDir(strings.TrimSpace(part))
		}
	}
	return strings.Join(dirs, ":")
}

func setEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func nonEmptyStr(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	return s
}

func tailLines(s string, max int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= max {
		return strings.TrimSpace(s)
	}
	return strings.Join(lines[len(lines)-max:], "\n")
}

// ringTailWriter keeps the most recent max bytes written to it safely across goroutines.
type ringTailWriter struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newRingTailWriter(max int) *ringTailWriter {
	if max <= 0 {
		max = 4096
	}
	return &ringTailWriter{max: max}
}

func (w *ringTailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(p) >= w.max {
		w.buf = append(w.buf[:0], p[len(p)-w.max:]...)
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.max {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-w.max:]...)
	}
	return len(p), nil
}

func (w *ringTailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}
