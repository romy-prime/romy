package speech

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"romy/internal/webacquire"
)

// CinemaConfig configures a time-shifted buffered video+audio dubbing session.
type CinemaConfig struct {
	SourceType      string  `json:"source_type"`                 // "url", "file", "capture"
	Source          string  `json:"source,omitempty"`            // URL or local filesystem path
	Title           string  `json:"title,omitempty"`             // display label
	WhisperModel    string  `json:"whisper_model,omitempty"`     // small, medium, large-v3-turbo
	Task            string  `json:"task,omitempty"`              // translate (-> English) or transcribe
	SourceLanguage  string  `json:"source_language,omitempty"`   // "" = auto-detect
	Voice           string  `json:"voice,omitempty"`             // "auto" or named/custom Kokoro voice
	Speed           float64 `json:"speed,omitempty"`             // default 1.05
	ScrubVocals     *bool   `json:"scrub_vocals,omitempty"`      // default true
	SeparatorMode   string  `json:"separator_mode,omitempty"`    // "cinema_roformer" (default), "cinema_dereverb", "fast"
	VoiceCloneMode  string  `json:"voice_clone_mode,omitempty"`  // "acoustic_twin" (default), "neural_clone", "standard"
	CinemaDSP       *bool   `json:"cinema_dsp,omitempty"`        // default true (multiband speech-pocket ducking + room-match EQ)
	PolishDialogue    *bool   `json:"polish_dialogue,omitempty"`     // default true
	IsoSync           *bool   `json:"iso_sync,omitempty"`            // default true (mouth-timed adaptation + atempo)
	LipSyncMode       string  `json:"lip_sync_mode,omitempty"`       // "off" (default), "wav2lip_gan", "musetalk"
	ActiveSpeakerOnly *bool   `json:"active_speaker_only,omitempty"` // default true (only lip-sync talking face, skip listeners/voiceovers)
	VoiceGain         float64 `json:"voice_gain,omitempty"`          // default 0.78
	BGGain          float64 `json:"bg_gain,omitempty"`           // default 1.25
	DuckGain        float64 `json:"duck_gain,omitempty"`         // default 0.82
	ChunkSec          float64           `json:"chunk_sec,omitempty"`           // default 10.0 (5..20s)
	BufferTargetSec   float64           `json:"buffer_target_sec,omitempty"`   // default 20.0 (8..90s)
	PreProcessFull    *bool             `json:"pre_process_full,omitempty"`    // Two-pass whole-title voice resolution + full render before playback
	CastReviewFirst   bool              `json:"cast_review_first,omitempty"`   // Pause after Pass 1 in state="cast_ready" so user can review/swap voices before Pass 2
	MaxSpeakers       int               `json:"max_speakers,omitempty"`        // Max distinct cast members to discover in Pass 1 (default 8)
	SaveCastVoices      *bool             `json:"save_cast_voices,omitempty"`      // Permanently save generated synthetic voices to Voice Maker (default true)
	ReuseExistingVoices *bool             `json:"reuse_existing_voices,omitempty"` // Reuse matching Voice Maker synthetic voices (~15 Hz) before creating duplicates (default true)
	NarratorDetection   *bool             `json:"narrator_detection,omitempty"`    // Visual YuNet + acoustic studio-dryness Narrator vs On-Screen Character detection (default true)
	SeparateOverlaps    *bool             `json:"separate_overlaps,omitempty"`     // Separate Narrator-over-Character overlaps & restore buried original-language speech (default true)
	OverlapMixMode      string            `json:"overlap_mix_mode,omitempty"`      // "sequence" (default), "dual_duck", "subtitles_only"
	LipReadAssist       bool              `json:"lip_read_assist,omitempty"`       // Optional AVSR visual lip-reading assist for muted close-ups
	EmotionActing       *bool             `json:"emotion_acting,omitempty"`        // Direct acoustic+LLM emotional delivery inference & expressive acting (default true)
	VoiceOverrides      map[string]string `json:"voice_overrides,omitempty"`       // Optional speaker_id -> custom:<slug> overrides
	OllamaURL         string            `json:"-"`                             // populated by app.Service
	PolishModel       string            `json:"-"`                             // populated by app.Service
}

// CinemaSegment represents one synchronized dubbed MP4 segment ready for playback.
type CinemaSegment struct {
	Index            int          `json:"index"`
	StartSec         float64      `json:"start_sec"`
	EndSec           float64      `json:"end_sec"`
	DurationSec      float64      `json:"duration_sec"`
	URL              string       `json:"url"`
	DetectedLanguage string       `json:"detected_language,omitempty"`
	PolishedBy       string       `json:"polished_by,omitempty"`
	SeparatorUsed    string       `json:"separator_used,omitempty"`
	VoiceEngine      string       `json:"voice_engine,omitempty"`
	LipSyncEngine    string       `json:"lip_sync_engine,omitempty"`
	LipSyncFrames    int          `json:"lip_sync_frames,omitempty"`
	LipSyncMs        int          `json:"lip_sync_ms,omitempty"`
	DubMs            int          `json:"dub_ms"`
	Lines            []DubSegment `json:"lines,omitempty"`
	filePath         string
}

// CinemaSnapshot is the JSON-safe live status view of a Buffered Cinema session.
type CinemaSnapshot struct {
	ID               string          `json:"id"`
	SourceType       string          `json:"source_type"`
	Source           string          `json:"source,omitempty"`
	Title            string          `json:"title"`
	State            string          `json:"state"` // buffering, ready, completed, stopped, error
	ReadyToPlay      bool            `json:"ready_to_play"`
	BufferTargetSec  float64         `json:"buffer_target_sec"`
	BufferedSec      float64         `json:"buffered_sec"`
	BufferPct        float64         `json:"buffer_pct"`
	ChunkSec         float64         `json:"chunk_sec"`
	TotalDurationSec float64         `json:"total_duration_sec,omitempty"`
	IngestedChunks   int             `json:"ingested_chunks"`
	DubbedChunks     int             `json:"dubbed_chunks"`
	SourceEOF        bool            `json:"source_eof"`
	DetectedLanguage string          `json:"detected_language,omitempty"`
	PolishedBy       string          `json:"polished_by,omitempty"`
	SeparatorUsed    string          `json:"separator_used,omitempty"`
	VoiceEngine      string          `json:"voice_engine,omitempty"`
	LastError        string          `json:"last_error,omitempty"`
	Note             string          `json:"note,omitempty"`
	HasYTDLP         bool            `json:"has_ytdlp"`
	HasFFmpeg        bool            `json:"has_ffmpeg"`
	HasMPV           bool            `json:"has_mpv"`
	LipSyncMode      string          `json:"lip_sync_mode"`
	LipSyncEngine      string          `json:"lip_sync_engine,omitempty"`
	LipSyncFrames      int             `json:"lip_sync_frames,omitempty"`
	PreProcessFull     bool            `json:"pre_process_full,omitempty"`
	CastReviewFirst    bool            `json:"cast_review_first,omitempty"`
	CastPhase          string          `json:"cast_phase,omitempty"` // downloading, analyzing_cast, cast_ready, rendering, completed
	UtterancesAnalyzed int             `json:"utterances_analyzed,omitempty"`
	RenderPct          float64         `json:"render_pct,omitempty"`
	Cast               []CastMember    `json:"cast,omitempty"`
	PosterURL          string          `json:"poster_url,omitempty"`
	SourceURL          string          `json:"source_url,omitempty"`
	DownloadURL        string          `json:"download_url"`
	PlaylistURL        string          `json:"playlist_url"`
	Segments           []CinemaSegment `json:"segments"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

// CastRenderOverrides lets the user adjust any speaker's voice, gender, or role
// during Pass 1 Cast Review before Pass 2 begins rendering from 00:00.
type CastRenderOverrides struct {
	VoiceOverrides  map[string]string `json:"voice_overrides,omitempty"`
	GenderOverrides map[string]string `json:"gender_overrides,omitempty"`
	RoleOverrides   map[string]string `json:"role_overrides,omitempty"`
}

type cinemaSession struct {
	mu                 sync.Mutex
	id                 string
	cfg                CinemaConfig
	dir                string
	state              string
	castPhase          string
	cast               []CastMember
	utterancesAnalyzed int
	totalDurationSec   float64
	bufferedSec        float64
	ingestedChunks     int
	dubbedChunks       int
	playingIndex       int
	sourceEOF          bool
	detectedLang       string
	lockedLang         string
	langVotes          map[string]int
	polishedBy         string
	separatorUsed      string
	voiceEngine        string
	lipSyncEngine      string
	lipSyncFrames      int
	lastError          string
	note               string
	posterPath         string
	localSourcePath    string
	segments           []CinemaSegment
	createdAt          time.Time
	updatedAt          time.Time

	ctx             context.Context
	cancel          context.CancelFunc
	ingestCh        chan string
	ingestEnd       bool
	renderTriggerCh chan CastRenderOverrides
	doneCh          chan struct{}
}

// CinemaCapabilities reports installed host tools and Pro Cinema AI engines.
type CinemaCapabilities struct {
	HasFFmpeg      bool   `json:"has_ffmpeg"`
	HasFFprobe     bool   `json:"has_ffprobe"`
	HasYTDLP       bool   `json:"has_ytdlp"`
	HasMPV         bool   `json:"has_mpv"`
	HasRubberband  bool   `json:"has_rubberband"`
	HasTorchCUDA   bool   `json:"has_torch_cuda"`
	HasRoFormer    bool   `json:"has_roformer"`
	HasVoiceCloner bool   `json:"has_voice_cloner"`
	HasOpenCV      bool   `json:"has_opencv"`
	HasWav2Lip          bool   `json:"has_wav2lip"`
	HasMuseTalk         bool   `json:"has_musetalk"`
	HasOverlapSeparator bool   `json:"has_overlap_separator"`
	HasLipReader        bool   `json:"has_lip_reader"`
	CacheRoot           string `json:"cache_root"`
}

func (m *Manager) cinemaCacheRoot() string {
	if strings.TrimSpace(m.modelsDir) != "" {
		return filepath.Join(m.modelsDir, "cinema-cache")
	}
	return filepath.Join(os.TempDir(), "romy-cinema")
}

// CinemaCapabilities probes host media tools + Pro Cinema AI separation/cloning readiness.
func (m *Manager) CinemaCapabilities() CinemaCapabilities {
	_, ff := exec.LookPath("ffmpeg")
	_, fp := exec.LookPath("ffprobe")
	_, yt := exec.LookPath("yt-dlp")
	_, mv := exec.LookPath("mpv")
	st := m.Status()
	return CinemaCapabilities{
		HasFFmpeg:      ff == nil,
		HasFFprobe:     fp == nil,
		HasYTDLP:       yt == nil,
		HasMPV:         mv == nil,
		HasRubberband:  st.HasRubberband,
		HasTorchCUDA:   st.HasTorchCUDA,
		HasRoFormer:    st.HasRoFormer,
		HasVoiceCloner: st.HasVoiceCloner,
		HasOpenCV:      st.HasOpenCV,
		HasWav2Lip:          st.HasWav2Lip,
		HasMuseTalk:         st.HasMuseTalk,
		HasOverlapSeparator: st.HasOverlapSeparator,
		HasLipReader:        st.HasLipReader,
		CacheRoot:           m.cinemaCacheRoot(),
	}
}

func boolDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func normalizeCinemaConfig(cfg CinemaConfig) CinemaConfig {
	cfg.SourceType = strings.ToLower(strings.TrimSpace(cfg.SourceType))
	cfg.Source = strings.TrimSpace(cfg.Source)
	cfg.Title = strings.TrimSpace(cfg.Title)
	cfg.WhisperModel = nonEmptyStr(cfg.WhisperModel, "small")
	cfg.Task = nonEmptyStr(cfg.Task, "translate")
	cfg.Voice = nonEmptyStr(cfg.Voice, "auto")
	cfg.SeparatorMode = nonEmptyStr(strings.ToLower(cfg.SeparatorMode), "cinema_roformer")
	cfg.VoiceCloneMode = nonEmptyStr(strings.ToLower(cfg.VoiceCloneMode), "neural_twin")
	switch strings.ToLower(strings.TrimSpace(cfg.LipSyncMode)) {
	case "wav2lip", "wav2lip_gan", "wav2lip-gan":
		cfg.LipSyncMode = "wav2lip_gan"
	case "musetalk", "musetalk_15", "musetalk15", "musetalk-1.5":
		cfg.LipSyncMode = "musetalk"
	default:
		cfg.LipSyncMode = "off"
	}
	if cfg.Speed <= 0 {
		cfg.Speed = 1.05
	}
	if cfg.VoiceGain <= 0 {
		cfg.VoiceGain = 0.78
	}
	if cfg.BGGain <= 0 {
		cfg.BGGain = 1.25
	}
	if cfg.DuckGain <= 0 {
		cfg.DuckGain = 0.82
	}
	if cfg.ChunkSec <= 0 {
		cfg.ChunkSec = 10.0
	}
	if cfg.ChunkSec < 5.0 {
		cfg.ChunkSec = 5.0
	}
	if cfg.ChunkSec > 20.0 {
		cfg.ChunkSec = 20.0
	}
	if cfg.BufferTargetSec <= 0 {
		cfg.BufferTargetSec = 20.0
	}
	if cfg.BufferTargetSec < 8.0 {
		cfg.BufferTargetSec = 8.0
	}
	if cfg.BufferTargetSec > 90.0 {
		cfg.BufferTargetSec = 90.0
	}
	t := true
	if cfg.ScrubVocals == nil {
		cfg.ScrubVocals = &t
	}
	if cfg.PolishDialogue == nil {
		cfg.PolishDialogue = &t
	}
	if cfg.IsoSync == nil {
		cfg.IsoSync = &t
	}
	if cfg.CinemaDSP == nil {
		cfg.CinemaDSP = &t
	}
	if cfg.ActiveSpeakerOnly == nil {
		cfg.ActiveSpeakerOnly = &t
	}
	if cfg.EmotionActing == nil {
		cfg.EmotionActing = &t
	}
	return cfg
}

func newCinemaID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "cin-" + hex.EncodeToString(b[:])
}

// StartCinema starts a new time-shifted buffered video+audio dubbing session
// from a local file path, a YouTube/web/HLS stream URL, or a live browser capture.
func (m *Manager) StartCinema(cfg CinemaConfig) (CinemaSnapshot, error) {
	cfg = normalizeCinemaConfig(cfg)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return CinemaSnapshot{}, errors.New("ffmpeg is required for Buffered Cinema Dubber")
	}
	switch cfg.SourceType {
	case "file":
		if cfg.Source == "" {
			return CinemaSnapshot{}, errors.New("local video file path is required")
		}
		st, err := os.Stat(cfg.Source)
		if err != nil || st.IsDir() {
			return CinemaSnapshot{}, fmt.Errorf("video file not accessible: %s", cfg.Source)
		}
		if cfg.Title == "" {
			cfg.Title = filepath.Base(cfg.Source)
		}
	case "url":
		low := strings.ToLower(cfg.Source)
		if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
			return CinemaSnapshot{}, errors.New("stream URL must start with http:// or https://")
		}
		if cfg.Title == "" {
			cfg.Title = cfg.Source
			if len(cfg.Title) > 64 {
				cfg.Title = cfg.Title[:61] + "…"
			}
		}
	case "capture":
		if cfg.Title == "" {
			cfg.Title = "Live Screen / Tab Cinema Capture"
		}
	default:
		return CinemaSnapshot{}, fmt.Errorf("unsupported cinema source_type %q (expected file, url, or capture)", cfg.SourceType)
	}

	id := newCinemaID()
	sessDir := filepath.Join(m.cinemaCacheRoot(), id)
	if err := os.MkdirAll(sessDir, 0o750); err != nil {
		return CinemaSnapshot{}, fmt.Errorf("create cinema cache dir: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	preFull := boolDefault(cfg.PreProcessFull, false) && cfg.SourceType != "capture"
	initState := "buffering"
	initNote := fmt.Sprintf("Filling %.0fs time-shifted buffer (%.0fs chunks) with vocal scrubbing + mouth-timed English dubbing…", cfg.BufferTargetSec, cfg.ChunkSec)
	initPhase := ""
	if preFull {
		initState = "analyzing_cast"
		initPhase = "analyzing_cast"
		initNote = "Pass 1/2: Preparing whole-title audio for character voice discovery & synthetic Voice Maker profiling…"
	}
	sess := &cinemaSession{
		id:              id,
		cfg:             cfg,
		dir:             sessDir,
		state:           initState,
		castPhase:       initPhase,
		note:            initNote,
		createdAt:       now,
		updatedAt:       now,
		ctx:             ctx,
		cancel:          cancel,
		ingestCh:        make(chan string, 64),
		renderTriggerCh: make(chan CastRenderOverrides, 1),
		doneCh:          make(chan struct{}),
	}

	m.cinemaMu.Lock()
	if m.cinemaSessions == nil {
		m.cinemaSessions = make(map[string]*cinemaSession)
	}
	// Keep at most 2 older sessions on disk to avoid unbounded cache growth.
	m.pruneOldCinemaSessionsLocked(2)
	m.cinemaSessions[id] = sess
	m.cinemaMu.Unlock()

	switch cfg.SourceType {
	case "file":
		go m.runCinemaFileOrURL(sess)
	case "url":
		go m.runCinemaFileOrURL(sess)
	case "capture":
		go m.runCinemaCaptureWorker(sess)
	}

	return m.snapshotCinema(sess), nil
}

// StartCinemaUpload saves an uploaded video stream to a new Cinema session cache
// and starts the buffered dubbing pipeline immediately.
func (m *Manager) StartCinemaUpload(r io.Reader, filename string, cfg CinemaConfig) (CinemaSnapshot, error) {
	cfg = normalizeCinemaConfig(cfg)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return CinemaSnapshot{}, errors.New("ffmpeg is required for Buffered Cinema Dubber")
	}
	id := newCinemaID()
	sessDir := filepath.Join(m.cinemaCacheRoot(), id)
	if err := os.MkdirAll(sessDir, 0o750); err != nil {
		return CinemaSnapshot{}, fmt.Errorf("create cinema cache dir: %w", err)
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" || len(ext) > 8 {
		ext = ".mp4"
	}
	dstPath := filepath.Join(sessDir, "source"+ext)
	f, err := os.Create(dstPath)
	if err != nil {
		_ = os.RemoveAll(sessDir)
		return CinemaSnapshot{}, fmt.Errorf("create uploaded cinema file: %w", err)
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		_ = os.RemoveAll(sessDir)
		return CinemaSnapshot{}, fmt.Errorf("save uploaded cinema file: %w", err)
	}
	_ = f.Close()

	cfg.SourceType = "file"
	cfg.Source = dstPath
	if cfg.Title == "" {
		cfg.Title = nonEmptyStr(filepath.Base(filename), "Uploaded Video")
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	preFull := boolDefault(cfg.PreProcessFull, false)
	initState := "buffering"
	initNote := fmt.Sprintf("Uploaded %s — filling %.0fs time-shifted buffer…", cfg.Title, cfg.BufferTargetSec)
	initPhase := ""
	if preFull {
		initState = "analyzing_cast"
		initPhase = "analyzing_cast"
		initNote = fmt.Sprintf("Uploaded %s — Pass 1/2: scanning whole title to discover & profile every character voice…", cfg.Title)
	}
	sess := &cinemaSession{
		id:              id,
		cfg:             cfg,
		dir:             sessDir,
		state:           initState,
		castPhase:       initPhase,
		note:            initNote,
		createdAt:       now,
		updatedAt:       now,
		ctx:             ctx,
		cancel:          cancel,
		ingestCh:        make(chan string, 64),
		renderTriggerCh: make(chan CastRenderOverrides, 1),
		doneCh:          make(chan struct{}),
	}

	m.cinemaMu.Lock()
	if m.cinemaSessions == nil {
		m.cinemaSessions = make(map[string]*cinemaSession)
	}
	m.pruneOldCinemaSessionsLocked(2)
	m.cinemaSessions[id] = sess
	m.cinemaMu.Unlock()

	go m.runCinemaFileOrURL(sess)
	return m.snapshotCinema(sess), nil
}

// IngestCinemaChunk accepts one live-captured video+audio chunk (WebM/MP4/MKV)
// from Romy-Face's browser screen/tab capture and queues it into the Cinema buffer.
func (m *Manager) IngestCinemaChunk(id string, data []byte, ext string) (CinemaSnapshot, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return CinemaSnapshot{}, fmt.Errorf("cinema session %q not found", id)
	}
	if len(data) == 0 {
		return CinemaSnapshot{}, errors.New("empty video chunk")
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || !strings.HasPrefix(ext, ".") || len(ext) > 8 {
		ext = ".webm"
	}

	sess.mu.Lock()
	if sess.ingestEnd || sess.state == "stopped" {
		sess.mu.Unlock()
		return CinemaSnapshot{}, errors.New("cinema capture session is already closed")
	}
	idx := sess.ingestedChunks
	sess.ingestedChunks++
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()

	rawPath := filepath.Join(sess.dir, fmt.Sprintf("capture_%05d%s", idx, ext))
	if err := os.WriteFile(rawPath, data, 0o640); err != nil {
		return CinemaSnapshot{}, fmt.Errorf("write captured chunk: %w", err)
	}

	select {
	case sess.ingestCh <- rawPath:
	case <-sess.ctx.Done():
		_ = os.Remove(rawPath)
		return CinemaSnapshot{}, errors.New("cinema session stopped")
	}
	return m.snapshotCinema(sess), nil
}

// FinishCinemaIngest signals that browser capture has ended so queued chunks finish cleanly.
func (m *Manager) FinishCinemaIngest(id string) (CinemaSnapshot, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return CinemaSnapshot{}, fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	if !sess.ingestEnd {
		sess.ingestEnd = true
		sess.sourceEOF = true
		close(sess.ingestCh)
	}
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
	return m.snapshotCinema(sess), nil
}

// GetCinemaStatus returns live buffer progress and ready MP4 segments.
// Optional playingIndex lets the pipeline know where the viewer is so long movies
// stay ~80s ahead without exhausting disk space.
func (m *Manager) GetCinemaStatus(id string, playingIndex int) (CinemaSnapshot, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return CinemaSnapshot{}, fmt.Errorf("cinema session %q not found", id)
	}
	if playingIndex >= 0 {
		sess.mu.Lock()
		if playingIndex > sess.playingIndex {
			sess.playingIndex = playingIndex
		}
		sess.mu.Unlock()
	}
	return m.snapshotCinema(sess), nil
}

// ListCinemaSessions returns all active/recent Cinema sessions.
func (m *Manager) ListCinemaSessions() []CinemaSnapshot {
	m.cinemaMu.Lock()
	list := make([]*cinemaSession, 0, len(m.cinemaSessions))
	for _, s := range m.cinemaSessions {
		list = append(list, s)
	}
	m.cinemaMu.Unlock()
	out := make([]CinemaSnapshot, 0, len(list))
	for _, s := range list {
		out = append(out, m.snapshotCinema(s))
	}
	return out
}

// CinemaPosterPath returns the on-disk poster/thumbnail image path if available.
func (m *Manager) CinemaPosterPath(id string) (string, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return "", fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	p := sess.posterPath
	sess.mu.Unlock()
	if p == "" {
		return "", errors.New("poster not available yet")
	}
	return p, nil
}

// CinemaSourcePath returns the local original source video path during/after
// Pass 1 so the user can watch/scrub the original video to verify cast genders
// and roles before starting Pass 2 rendering.
func (m *Manager) CinemaSourcePath(id string) (string, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return "", fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	p := sess.localSourcePath
	if p == "" && sess.cfg.SourceType == "file" {
		p = sess.cfg.Source
	}
	sess.mu.Unlock()
	if p == "" {
		return "", errors.New("original source video not available locally yet")
	}
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("original source video file missing")
	}
	return p, nil
}

// CinemaSegmentPath returns the on-disk MP4 path for a specific dubbed segment.
func (m *Manager) CinemaSegmentPath(id string, idx int) (string, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return "", fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	for _, seg := range sess.segments {
		if seg.Index == idx && seg.filePath != "" {
			return seg.filePath, nil
		}
	}
	return "", fmt.Errorf("segment %d not ready yet", idx)
}

// BuildCinemaCombinedMP4 concatenates all completed dubbed segments into one seamless MP4 file.
func (m *Manager) BuildCinemaCombinedMP4(ctx context.Context, id string) (string, string, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return "", "", fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	segs := append([]CinemaSegment(nil), sess.segments...)
	dir := sess.dir
	title := sess.cfg.Title
	sess.mu.Unlock()

	if len(segs) == 0 {
		return "", "", errors.New("no dubbed segments ready to export yet")
	}
	listPath := filepath.Join(dir, "export_concat.txt")
	var b strings.Builder
	for _, seg := range segs {
		escaped := strings.ReplaceAll(seg.filePath, "'", "'\\''")
		b.WriteString("file '")
		b.WriteString(escaped)
		b.WriteString("'\n")
	}
	if err := os.WriteFile(listPath, []byte(b.String()), 0o640); err != nil {
		return "", "", err
	}
	outPath := filepath.Join(dir, "romy_dubbed_export.mp4")
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-c", "copy", "-movflags", "+faststart", outPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Fallback re-encode if segment parameters changed mid-stream (e.g. live capture resize).
		cmd2 := exec.CommandContext(ctx, "ffmpeg",
			"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-f", "concat", "-safe", "0", "-i", listPath,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", outPath,
		)
		if out2, err2 := cmd2.CombinedOutput(); err2 != nil {
			return "", "", fmt.Errorf("export mp4 failed: %s / %s", strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}
	safeName := sanitizeCinemaFilename(title) + "_dubbed.mp4"
	return outPath, safeName, nil
}

// BuildCinemaM3U builds an M3U playlist of ready segments for external players like mpv.
func (m *Manager) BuildCinemaM3U(id, baseURL string) (string, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return "", fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	segs := append([]CinemaSegment(nil), sess.segments...)
	sess.mu.Unlock()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, seg := range segs {
		b.WriteString(fmt.Sprintf("#EXTINF:%.2f,Segment %d\n", seg.DurationSec, seg.Index+1))
		if baseURL != "" {
			b.WriteString(baseURL + seg.URL + "\n")
		} else {
			b.WriteString(seg.URL + "\n")
		}
	}
	return b.String(), nil
}

// StopCinema stops a Cinema session and optionally removes its cached segments.
func (m *Manager) StopCinema(id string, removeFiles bool) error {
	m.cinemaMu.Lock()
	sess := m.cinemaSessions[id]
	if sess != nil && removeFiles {
		delete(m.cinemaSessions, id)
	}
	m.cinemaMu.Unlock()
	if sess == nil {
		return nil
	}
	sess.cancel()
	sess.mu.Lock()
	if sess.state != "completed" && sess.state != "error" {
		sess.state = "stopped"
		sess.note = "Cinema session stopped."
	}
	if !sess.ingestEnd {
		sess.ingestEnd = true
		close(sess.ingestCh)
	}
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()

	select {
	case <-sess.doneCh:
	case <-time.After(3 * time.Second):
	}
	if removeFiles {
		_ = os.RemoveAll(sess.dir)
	}
	return nil
}

// closeAllCinemaSessions stops all active sessions and cleans up cache dirs on shutdown.
func (m *Manager) closeAllCinemaSessions() {
	m.cinemaMu.Lock()
	ids := make([]string, 0, len(m.cinemaSessions))
	for id := range m.cinemaSessions {
		ids = append(ids, id)
	}
	m.cinemaMu.Unlock()
	for _, id := range ids {
		_ = m.StopCinema(id, true)
	}
}

func (m *Manager) pruneOldCinemaSessionsLocked(keep int) {
	if len(m.cinemaSessions) <= keep {
		return
	}
	for id, s := range m.cinemaSessions {
		if len(m.cinemaSessions) <= keep {
			break
		}
		s.mu.Lock()
		st := s.state
		s.mu.Unlock()
		if st == "stopped" || st == "error" || st == "completed" {
			s.cancel()
			_ = os.RemoveAll(s.dir)
			delete(m.cinemaSessions, id)
		}
	}
}

func (m *Manager) getCinemaSession(id string) *cinemaSession {
	m.cinemaMu.Lock()
	defer m.cinemaMu.Unlock()
	if m.cinemaSessions == nil {
		return nil
	}
	return m.cinemaSessions[id]
}

// RenderCinemaPass2 unlocks Pass 2 full rendering on a session currently paused
// in state="cast_ready", optionally applying user voice, gender, and role overrides.
func (m *Manager) RenderCinemaPass2(id string, overrides CastRenderOverrides) (CinemaSnapshot, error) {
	sess := m.getCinemaSession(id)
	if sess == nil {
		return CinemaSnapshot{}, fmt.Errorf("cinema session %q not found", id)
	}
	sess.mu.Lock()
	if sess.state != "cast_ready" {
		st := sess.state
		sess.mu.Unlock()
		return CinemaSnapshot{}, fmt.Errorf("cinema session %q is in state %q (expected cast_ready)", id, st)
	}
	sess.state = "rendering"
	sess.castPhase = "rendering"
	sess.note = "Pass 2/2: Starting complete film render from 00:00 with finalized cast voices…"
	sess.updatedAt = time.Now().UTC()
	ch := sess.renderTriggerCh
	sess.mu.Unlock()

	select {
	case ch <- overrides:
	default:
	}
	return m.snapshotCinema(sess), nil
}

func (m *Manager) snapshotCinema(sess *cinemaSession) CinemaSnapshot {
	caps := m.CinemaCapabilities()
	sess.mu.Lock()
	defer sess.mu.Unlock()
	segs := make([]CinemaSegment, len(sess.segments))
	copy(segs, sess.segments)
	preFull := boolDefault(sess.cfg.PreProcessFull, false) && sess.cfg.SourceType != "capture"
	pct := 0.0
	renderPct := 0.0
	if preFull {
		switch sess.state {
		case "analyzing_cast":
			renderPct = 10.0
		case "cast_ready":
			renderPct = 20.0
		case "rendering":
			if sess.totalDurationSec > 0 {
				renderPct = 20.0 + (sess.bufferedSec/sess.totalDurationSec)*78.0
				if renderPct > 98.0 {
					renderPct = 98.0
				}
			} else {
				renderPct = 35.0
			}
		case "completed":
			renderPct = 100.0
		}
		pct = renderPct
	} else if sess.cfg.BufferTargetSec > 0 {
		pct = (sess.bufferedSec / sess.cfg.BufferTargetSec) * 100.0
		if pct > 100.0 {
			pct = 100.0
		}
	}
	ready := sess.bufferedSec >= sess.cfg.BufferTargetSec || (sess.sourceEOF && len(segs) > 0)
	if preFull {
		// In Two-Pass Full Pre-Processing mode, NEVER mark ready to view until 100% completely rendered!
		ready = sess.state == "completed" && len(segs) > 0
	}
	castCopy := make([]CastMember, 0, len(sess.cast))
	for _, cm := range sess.cast {
		cm.Centroid = nil // omit heavy embedding vectors from UI poll payloads
		castCopy = append(castCopy, cm)
	}
	posterURL := ""
	if sess.posterPath != "" {
		posterURL = fmt.Sprintf("/api/v1/speech/cinema/%s/poster", sess.id)
	}
	sourceURL := ""
	if sess.localSourcePath != "" || (sess.cfg.SourceType == "file" && sess.cfg.Source != "") {
		sourceURL = fmt.Sprintf("/api/v1/speech/cinema/%s/source", sess.id)
	}
	return CinemaSnapshot{
		ID:                 sess.id,
		SourceType:         sess.cfg.SourceType,
		Source:             sess.cfg.Source,
		Title:              sess.cfg.Title,
		State:              sess.state,
		ReadyToPlay:        ready,
		BufferTargetSec:    sess.cfg.BufferTargetSec,
		BufferedSec:        round2(sess.bufferedSec),
		BufferPct:          round2(pct),
		ChunkSec:           sess.cfg.ChunkSec,
		TotalDurationSec:   round2(sess.totalDurationSec),
		IngestedChunks:     sess.ingestedChunks,
		DubbedChunks:       sess.dubbedChunks,
		SourceEOF:          sess.sourceEOF,
		DetectedLanguage:   sess.detectedLang,
		PolishedBy:         sess.polishedBy,
		SeparatorUsed:      sess.separatorUsed,
		VoiceEngine:        sess.voiceEngine,
		LastError:          sess.lastError,
		Note:               sess.note,
		HasYTDLP:           caps.HasYTDLP,
		HasFFmpeg:          caps.HasFFmpeg,
		HasMPV:             caps.HasMPV,
		LipSyncMode: func() string {
			if sess.cfg.LipSyncMode != "" && sess.cfg.LipSyncMode != "off" {
				return sess.cfg.LipSyncMode
			}
			return "isochronous_mouth_timed"
		}(),
		LipSyncEngine:      sess.lipSyncEngine,
		LipSyncFrames:      sess.lipSyncFrames,
		PreProcessFull:     preFull,
		CastReviewFirst:    sess.cfg.CastReviewFirst,
		CastPhase:          sess.castPhase,
		UtterancesAnalyzed: sess.utterancesAnalyzed,
		RenderPct:          round2(renderPct),
		Cast:               castCopy,
		PosterURL:          posterURL,
		SourceURL:          sourceURL,
		DownloadURL:        fmt.Sprintf("/api/v1/speech/cinema/%s/download.mp4", sess.id),
		PlaylistURL:        fmt.Sprintf("/api/v1/speech/cinema/%s/playlist.m3u", sess.id),
		Segments:           segs,
		CreatedAt:          sess.createdAt,
		UpdatedAt:          sess.updatedAt,
	}
}

func (m *Manager) runCinemaCaptureWorker(sess *cinemaSession) {
	defer close(sess.doneCh)
	resetCtx, resetCancel := context.WithTimeout(sess.ctx, 3*time.Second)
	_ = m.ResetSpeakers(resetCtx)
	resetCancel()
	idx := 0
	for rawPath := range sess.ingestCh {
		if sess.ctx.Err() != nil {
			_ = os.Remove(rawPath)
			break
		}
		if err := m.dubAndMuxCinemaChunk(sess, rawPath, idx); err != nil {
			sess.mu.Lock()
			sess.lastError = err.Error()
			sess.updatedAt = time.Now().UTC()
			sess.mu.Unlock()
		} else {
			idx++
		}
	}
	sess.mu.Lock()
	if sess.state != "stopped" && sess.state != "error" {
		if len(sess.segments) > 0 {
			sess.state = "completed"
			sess.note = fmt.Sprintf("Capture finished — %d synchronized dubbed segments (%.1fs) ready.", len(sess.segments), sess.bufferedSec)
		} else {
			sess.state = "stopped"
			sess.note = "Capture stopped with no completed segments."
		}
	}
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
}

func (m *Manager) runCinemaFileOrURL(sess *cinemaSession) {
	defer close(sess.doneCh)
	ctx := sess.ctx
	preFull := boolDefault(sess.cfg.PreProcessFull, false)

	// In Two-Pass Full Pre-Processing mode:
	//   Pass 1: Acquire full media locally (if URL), extract full audio track, scan ALL dialogue across
	//           the whole title to build & permanently save unique tagged synthetic Voice Maker profiles,
	//           and optionally pause in "cast_ready" for user Cast Review / voice swaps.
	//   Pass 2: Lock all resolved voices from frame 1 (00:00), render the ENTIRE dubbed video cleanly
	//           at full speed without viewer backpressure, and mark playable only when 100% complete!
	if preFull {
		localPath, ok := m.runCinemaPass1CastDiscovery(sess)
		if !ok || ctx.Err() != nil {
			return
		}
		// Pass 2 always reads cleanly from the complete local media file starting back at 00:00!
		sess.mu.Lock()
		sess.cfg.SourceType = "file"
		sess.cfg.Source = localPath
		sess.state = "rendering"
		sess.castPhase = "rendering"
		sess.note = fmt.Sprintf("Pass 2/2: Rendering complete film from 00:00 with %d locked synthetic Voice Maker character(s)…", len(sess.cast))
		sess.updatedAt = time.Now().UTC()
		sess.mu.Unlock()
	} else {
		resetCtx, resetCancel := context.WithTimeout(ctx, 3*time.Second)
		_ = m.ResetSpeakers(resetCtx)
		resetCancel()
	}

	if sess.cfg.SourceType == "file" {
		if dur := probeMediaDuration(ctx, sess.cfg.Source); dur > 0 {
			sess.mu.Lock()
			sess.totalDurationSec = dur
			sess.mu.Unlock()
		}
		go m.extractLocalPoster(sess, sess.cfg.Source)
	}

	rawList := filepath.Join(sess.dir, "raw_segments.txt")
	rawPattern := filepath.Join(sess.dir, "raw_%05d.mkv")
	segTimeStr := fmt.Sprintf("%.2f", sess.cfg.ChunkSec)

	var ytdlpCmd *exec.Cmd
	var ffCmd *exec.Cmd
	stderrCap := &cappedWriter{max: 4096}

	useYTDLP := sess.cfg.SourceType == "url" && !isDirectMediaURL(sess.cfg.Source)
	if useYTDLP {
		if _, err := exec.LookPath("yt-dlp"); err != nil {
			m.failCinemaSession(sess, "yt-dlp is not installed; install yt-dlp or paste a direct .mp4/.mkv/.m3u8 URL")
			return
		}
		sess.mu.Lock()
		sess.note = "Resolving clean 1080p HD stream & audio tracks…"
		sess.updatedAt = time.Now().UTC()
		sess.mu.Unlock()

		resolved, resolveErr := m.resolveYTDLPStreams(ctx, sess.cfg.Source)
		if ctx.Err() != nil {
			return
		}
		if resolved.Thumbnail != "" {
			go m.fetchRemotePoster(sess, resolved.Thumbnail, resolved.UserAgent)
		}
		if resolved.Title != "" || resolved.Duration > 0 {
			sess.mu.Lock()
			if resolved.Title != "" && (sess.cfg.Title == "" || strings.HasPrefix(strings.ToLower(sess.cfg.Title), "http://") || strings.HasPrefix(strings.ToLower(sess.cfg.Title), "https://")) {
				sess.cfg.Title = resolved.Title
			}
			if resolved.Duration > 0 {
				sess.totalDurationSec = resolved.Duration
			}
			sess.note = fmt.Sprintf("Streaming %s — scrubbing foreign voices & syncing English dub…", sess.cfg.Title)
			sess.updatedAt = time.Now().UTC()
			sess.mu.Unlock()
		}

		if len(resolved.Streams) >= 2 {
			// Optimal YouTube / HLS / DASH path: pass resolved HD video + audio URLs with matching
			// browser User-Agent & HTTP headers directly to ffmpeg (zero 403s, zero browser chrome!).
			ffArgs := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
			for _, st := range resolved.Streams[:2] {
				ffArgs = append(ffArgs, buildFFmpegInputHeaderArgs(st.Headers, resolved.UserAgent)...)
				ffArgs = append(ffArgs, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5", "-i", st.URL)
			}
			ffArgs = append(ffArgs,
				"-map", "0:v:0", "-map", "1:a:0",
				"-c", "copy",
				"-f", "segment",
				"-segment_time", segTimeStr,
				"-reset_timestamps", "1",
				"-segment_list", rawList,
				"-segment_list_type", "flat",
				rawPattern,
			)
			ffCmd = exec.CommandContext(ctx, "ffmpeg", ffArgs...)
			webacquire.ApplyProxyEnv(ffCmd, m.outboundProxyEnv())
			ffCmd.Stderr = stderrCap
			if err := ffCmd.Start(); err != nil {
				m.failCinemaSession(sess, "start ffmpeg dual-stream segmenter: "+err.Error())
				return
			}
		} else if len(resolved.Streams) == 1 {
			st := resolved.Streams[0]
			ffArgs := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
			ffArgs = append(ffArgs, buildFFmpegInputHeaderArgs(st.Headers, resolved.UserAgent)...)
			ffArgs = append(ffArgs,
				"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5",
				"-i", st.URL,
				"-map", "0:v:0", "-map", "0:a:0?",
				"-c", "copy",
				"-f", "segment",
				"-segment_time", segTimeStr,
				"-reset_timestamps", "1",
				"-segment_list", rawList,
				"-segment_list_type", "flat",
				rawPattern,
			)
			ffCmd = exec.CommandContext(ctx, "ffmpeg", ffArgs...)
			webacquire.ApplyProxyEnv(ffCmd, m.outboundProxyEnv())
			ffCmd.Stderr = stderrCap
			if err := ffCmd.Start(); err != nil {
				m.failCinemaSession(sess, "start ffmpeg stream segmenter: "+err.Error())
				return
			}
		} else {
			// Fallback pipe path for sites needing cookies/headers: strictly pick single-stream
			// formats ("b") because yt-dlp cannot merge separate bv+ba streams when writing to stdout ("-o -").
			if resolveErr != nil {
				_, _ = stderrCap.Write([]byte("yt-dlp resolve fallback: " + resolveErr.Error() + "\n"))
			}
			ytArgs := []string{"--no-playlist", "--no-part"}
			if pURL := m.outboundProxyURLString(); pURL != "" {
				ytArgs = append(ytArgs, "--proxy", pURL)
			}
			ytArgs = append(ytArgs, "-f", "b[height<=1080]/b", "-o", "-", sess.cfg.Source)
			ytdlpCmd = exec.CommandContext(ctx, "yt-dlp", ytArgs...)
			webacquire.ApplyProxyEnv(ytdlpCmd, m.outboundProxyEnv())
			ytOut, err := ytdlpCmd.StdoutPipe()
			if err != nil {
				m.failCinemaSession(sess, "yt-dlp stdout pipe: "+err.Error())
				return
			}
			ytdlpCmd.Stderr = stderrCap

			ffCmd = exec.CommandContext(ctx, "ffmpeg",
				"-nostdin", "-hide_banner", "-loglevel", "error",
				"-i", "pipe:0",
				"-map", "0:v:0", "-map", "0:a:0?",
				"-c", "copy",
				"-f", "segment",
				"-segment_time", segTimeStr,
				"-reset_timestamps", "1",
				"-segment_list", rawList,
				"-segment_list_type", "flat",
				rawPattern,
			)
			ffCmd.Stdin = ytOut
			ffCmd.Stderr = stderrCap

			if err := ytdlpCmd.Start(); err != nil {
				m.failCinemaSession(sess, "start yt-dlp: "+err.Error())
				return
			}
			if err := ffCmd.Start(); err != nil {
				_ = ytdlpCmd.Process.Kill()
				_ = ytdlpCmd.Wait()
				m.failCinemaSession(sess, "start ffmpeg segmenter: "+err.Error())
				return
			}
		}
	} else {
		ffArgs := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
		if sess.cfg.SourceType == "url" {
			ffArgs = append(ffArgs, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5")
		}
		ffArgs = append(ffArgs,
			"-i", sess.cfg.Source,
			"-map", "0:v:0", "-map", "0:a:0?",
			"-c", "copy",
			"-f", "segment",
			"-segment_time", segTimeStr,
			"-reset_timestamps", "1",
			"-segment_list", rawList,
			"-segment_list_type", "flat",
			rawPattern,
		)
		ffCmd = exec.CommandContext(ctx, "ffmpeg", ffArgs...)
		webacquire.ApplyProxyEnv(ffCmd, m.outboundProxyEnv())
		ffCmd.Stderr = stderrCap
		if err := ffCmd.Start(); err != nil {
			m.failCinemaSession(sess, "start ffmpeg segmenter: "+err.Error())
			return
		}
	}

	// Track segmenter completion in background.
	segDone := make(chan error, 1)
	go func() {
		ffErr := ffCmd.Wait()
		if ytdlpCmd != nil {
			ytErr := ytdlpCmd.Wait()
			if ffErr == nil && ytErr != nil {
				ffErr = ytErr
			}
		}
		segDone <- ffErr
	}()

	paused := false
	resumeSegmenter := func() {
		if paused && ffCmd.Process != nil {
			_ = syscall.Kill(ffCmd.Process.Pid, syscall.SIGCONT)
			paused = false
		}
	}
	defer func() {
		resumeSegmenter()
		if ffCmd != nil && ffCmd.Process != nil {
			_ = ffCmd.Process.Kill()
		}
		if ytdlpCmd != nil && ytdlpCmd.Process != nil {
			_ = ytdlpCmd.Process.Kill()
		}
	}()

	processed := make(map[string]bool)
	nextIdx := 0
	var segErr error
	eof := false

	for {
		if ctx.Err() != nil {
			return
		}

		// Read any newly finalized raw chunks from ffmpeg's flat segment list.
		newFiles := readNewSegmentEntries(rawList, sess.dir, processed)
		if len(newFiles) > 0 {
			sess.mu.Lock()
			sess.ingestedChunks += len(newFiles)
			sess.updatedAt = time.Now().UTC()
			sess.mu.Unlock()
		}

		// Gentle backpressure on local files so a 2-hour movie doesn't fill disk ahead of the viewer.
		if sess.cfg.SourceType == "file" && !eof && ffCmd.Process != nil {
			sess.mu.Lock()
			ahead := sess.dubbedChunks - sess.playingIndex
			minBufferSegs := int(sess.cfg.BufferTargetSec/sess.cfg.ChunkSec) + 4
			if minBufferSegs < 6 {
				minBufferSegs = 6
			}
			sess.mu.Unlock()
			if !paused && (len(newFiles) >= 3 || ahead >= minBufferSegs+4) {
				if syscall.Kill(ffCmd.Process.Pid, syscall.SIGSTOP) == nil {
					paused = true
				}
			} else if paused && len(newFiles) == 0 && ahead < minBufferSegs {
				resumeSegmenter()
			}
		}

		for _, rawPath := range newFiles {
			if ctx.Err() != nil {
				return
			}
			// Wait gently if we're already far ahead of viewer on a long local file (stream mode only;
			// Two-Pass Full Pre-Processing always renders start-to-finish at full speed!).
			for !preFull && sess.cfg.SourceType == "file" && !eof {
				sess.mu.Lock()
				ahead := sess.dubbedChunks - sess.playingIndex
				minAhead := int(sess.cfg.BufferTargetSec/sess.cfg.ChunkSec) + 5
				if minAhead < 7 {
					minAhead = 7
				}
				longFile := sess.totalDurationSec > 180
				sess.mu.Unlock()
				if !longFile || ahead < minAhead {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
			}
			if err := m.dubAndMuxCinemaChunk(sess, rawPath, nextIdx); err != nil {
				sess.mu.Lock()
				sess.lastError = err.Error()
				sess.updatedAt = time.Now().UTC()
				sess.mu.Unlock()
			} else {
				nextIdx++
			}
		}

		if eof {
			// Re-check once more in case ffmpeg flushed final entry right before exit.
			tailFiles := readNewSegmentEntries(rawList, sess.dir, processed)
			for _, rawPath := range tailFiles {
				if ctx.Err() != nil {
					return
				}
				if err := m.dubAndMuxCinemaChunk(sess, rawPath, nextIdx); err == nil {
					nextIdx++
				}
			}
			break
		}

		select {
		case segErr = <-segDone:
			eof = true
			sess.mu.Lock()
			sess.sourceEOF = true
			sess.updatedAt = time.Now().UTC()
			sess.mu.Unlock()
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.state == "stopped" {
		return
	}
	if len(sess.segments) == 0 {
		msg := "no playable video segments produced"
		if errTxt := strings.TrimSpace(stderrCap.String()); errTxt != "" {
			msg = errTxt
		} else if segErr != nil {
			msg = segErr.Error()
		}
		sess.state = "error"
		sess.lastError = msg
		sess.note = "Failed to ingest source: " + msg
	} else {
		sess.state = "completed"
		if preFull {
			sess.castPhase = "completed"
			sess.note = fmt.Sprintf("Pre-processing complete — all %d segments (%.1fs) rendered with %d locked synthetic cast voice(s). Ready to watch!", len(sess.segments), sess.bufferedSec, len(sess.cast))
		} else {
			sess.note = fmt.Sprintf("Complete — %d synchronized dubbed segments (%.1fs) ready for playback or MP4 download.", len(sess.segments), sess.bufferedSec)
		}
	}
	sess.updatedAt = time.Now().UTC()
}

// runCinemaPass1CastDiscovery downloads a URL source if needed, extracts the full audio
// track, clusters EVERY speaker across the whole title, saves unique tagged synthetic
// Voice Maker voices, optionally pauses for Cast Review, and locks the final cast into
// worker.py before Pass 2 begins at 00:00.
func (m *Manager) runCinemaPass1CastDiscovery(sess *cinemaSession) (string, bool) {
	ctx := sess.ctx
	localSource := sess.cfg.Source

	if sess.cfg.SourceType == "url" {
		sess.mu.Lock()
		sess.state = "analyzing_cast"
		sess.castPhase = "downloading"
		sess.note = "Pass 1/2: Downloading complete source video so full-title voice analysis can hear every character…"
		sess.updatedAt = time.Now().UTC()
		sess.mu.Unlock()

		dlPath := filepath.Join(sess.dir, "full_source.mp4")
		if !isDirectMediaURL(sess.cfg.Source) {
			if _, err := exec.LookPath("yt-dlp"); err != nil {
				m.failCinemaSession(sess, "yt-dlp is required to pre-process web/YouTube URLs")
				return "", false
			}
			// Grab metadata/poster opportunistically
			if resolved, rErr := m.resolveYTDLPStreams(ctx, sess.cfg.Source); rErr == nil {
				if resolved.Thumbnail != "" {
					go m.fetchRemotePoster(sess, resolved.Thumbnail, resolved.UserAgent)
				}
				if resolved.Title != "" {
					sess.mu.Lock()
					if sess.cfg.Title == "" || strings.HasPrefix(strings.ToLower(sess.cfg.Title), "http://") || strings.HasPrefix(strings.ToLower(sess.cfg.Title), "https://") {
						sess.cfg.Title = resolved.Title
					}
					sess.mu.Unlock()
				}
			}
			ytArgs := []string{"--no-playlist", "--no-part"}
			if pURL := m.outboundProxyURLString(); pURL != "" {
				ytArgs = append(ytArgs, "--proxy", pURL)
			}
			ytArgs = append(ytArgs,
				"-f", "bv*[height<=1080][ext=mp4]+ba[ext=m4a]/b[height<=1080][ext=mp4]/b[height<=1080]/b",
				"--merge-output-format", "mp4",
				"-o", dlPath,
				sess.cfg.Source,
			)
			cmd := exec.CommandContext(ctx, "yt-dlp", ytArgs...)
			webacquire.ApplyProxyEnv(cmd, m.outboundProxyEnv())
			if out, err := cmd.CombinedOutput(); err != nil {
				m.failCinemaSession(sess, "download source video failed: "+strings.TrimSpace(string(out)))
				return "", false
			}
		} else {
			cmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-nostdin", "-hide_banner", "-loglevel", "error",
				"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5",
				"-i", sess.cfg.Source, "-c", "copy", dlPath,
			)
			webacquire.ApplyProxyEnv(cmd, m.outboundProxyEnv())
			if out, err := cmd.CombinedOutput(); err != nil {
				m.failCinemaSession(sess, "download direct video URL failed: "+strings.TrimSpace(string(out)))
				return "", false
			}
		}
		localSource = dlPath
	}

	if dur := probeMediaDuration(ctx, localSource); dur > 0 {
		sess.mu.Lock()
		sess.totalDurationSec = dur
		sess.localSourcePath = localSource
		sess.mu.Unlock()
	} else {
		sess.mu.Lock()
		sess.localSourcePath = localSource
		sess.mu.Unlock()
	}
	go m.extractLocalPoster(sess, localSource)

	sess.mu.Lock()
	sess.state = "analyzing_cast"
	sess.castPhase = "analyzing_cast"
	sess.note = "Pass 1/2: Extracting full audio track & analyzing all character voices across the entire title…"
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()

	fullWav := filepath.Join(sess.dir, "full_audio_24k.wav")
	ff := exec.CommandContext(ctx, "ffmpeg", "-y", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", localSource, "-vn", "-ac", "1", "-ar", "24000", "-f", "wav", fullWav,
	)
	if out, err := ff.CombinedOutput(); err != nil {
		m.failCinemaSession(sess, "extract full audio for cast analysis failed: "+strings.TrimSpace(string(out)))
		return "", false
	}
	defer os.Remove(fullWav)

	castRes, err := m.AnalyzeFullCast(ctx, AnalyzeFullCastRequest{
		AudioPath:           fullWav,
		VideoPath:           localSource,
		WhisperModel:        sess.cfg.WhisperModel,
		SourceLanguage:      sess.cfg.SourceLanguage,
		Title:               sess.cfg.Title,
		MaxSpeakers:         sess.cfg.MaxSpeakers,
		SaveToVoiceMaker:    boolDefault(sess.cfg.SaveCastVoices, true),
		ReuseExistingVoices: boolDefault(sess.cfg.ReuseExistingVoices, true),
		NarratorDetection:   boolDefault(sess.cfg.NarratorDetection, true),
		VoiceCloneMode:      sess.cfg.VoiceCloneMode,
		SeparatorMode:       sess.cfg.SeparatorMode,
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", false
		}
		m.failCinemaSession(sess, "Pass 1 whole-title cast analysis failed: "+err.Error())
		return "", false
	}

	cast := castRes.Cast
	// Apply any initial voice overrides passed at start time
	applyCastVoiceOverrides(cast, sess.cfg.VoiceOverrides, m.ListCustomVoices())

	sess.mu.Lock()
	sess.cast = cast
	sess.utterancesAnalyzed = castRes.UtterancesAnalyzed
	if castRes.DetectedLanguage != "" {
		sess.detectedLang = castRes.DetectedLanguage
		if strings.TrimSpace(sess.cfg.SourceLanguage) == "" {
			sess.lockedLang = strings.ToLower(strings.TrimSpace(castRes.DetectedLanguage))
		}
	}
	sess.updatedAt = time.Now().UTC()
	reviewFirst := sess.cfg.CastReviewFirst
	if reviewFirst {
		sess.state = "cast_ready"
		sess.castPhase = "cast_ready"
		sess.note = fmt.Sprintf("Pass 1 complete — discovered %d character(s) from %d lines (%.0fs speech) and saved unique tagged synthetic voices to Voice Maker. Review or swap any voice, then click Start Pass 2 Render.", len(cast), castRes.UtterancesAnalyzed, castRes.TotalSpeechSec)
	} else {
		sess.note = fmt.Sprintf("Pass 1 complete — resolved %d synthetic cast voice(s) from %d lines; starting Pass 2 full render from 00:00…", len(cast), castRes.UtterancesAnalyzed)
	}
	sess.mu.Unlock()

	if reviewFirst {
		select {
		case overrides := <-sess.renderTriggerCh:
			sess.mu.Lock()
			m.applyCastOverrides(sess.cast, overrides)
			sess.mu.Unlock()
		case <-ctx.Done():
			return "", false
		}
	}

	// Lock the finalized cast into worker.py right before Pass 2 starts at 00:00!
	sess.mu.Lock()
	finalCast := append([]CastMember(nil), sess.cast...)
	sess.mu.Unlock()
	if err := m.LoadLockedCast(ctx, finalCast); err != nil {
		if ctx.Err() != nil {
			return "", false
		}
		m.failCinemaSession(sess, "lock cast voices for Pass 2 failed: "+err.Error())
		return "", false
	}
	return localSource, true
}

func (m *Manager) applyCastOverrides(cast []CastMember, ov CastRenderOverrides) {
	if len(cast) == 0 {
		return
	}
	customVoices := m.ListCustomVoices()
	if len(ov.VoiceOverrides) > 0 {
		applyCastVoiceOverrides(cast, ov.VoiceOverrides, customVoices)
	}
	byID := map[string]CustomVoice{}
	for _, cv := range customVoices {
		byID[cv.ID] = cv
	}
	maleFallback := []string{"am_michael", "bm_george", "am_adam", "am_echo", "bm_lewis", "am_fenrir", "am_onyx", "am_eric"}
	femaleFallback := []string{"af_heart", "bf_emma", "af_bella", "af_nova", "af_sarah", "bf_isabella", "af_nicole", "af_sky"}

	for i := range cast {
		spID := cast[i].SpeakerID
		if rOv, ok := ov.RoleOverrides[spID]; ok {
			r := strings.ToLower(strings.TrimSpace(rOv))
			if r == "narrator" || r == "character" {
				cast[i].Role = r
			}
		}
		if gOv, ok := ov.GenderOverrides[spID]; ok {
			g := strings.ToLower(strings.TrimSpace(gOv))
			if g != "male" && g != "female" && g != "neutral" {
				continue
			}
			prevG := strings.ToLower(strings.TrimSpace(cast[i].Gender))
			cast[i].Gender = g
			if prevG != g && (g == "male" || g == "female") {
				// Adjust pitch nudge if Neural Twin reference was harvested in the wrong vocal register (e.g. high shouting male -> force male register)
				if g == "male" && cast[i].PitchHz >= 168.0 {
					cast[i].PitchSemitones = -2.8
				} else if g == "female" && cast[i].PitchHz > 0 && cast[i].PitchHz <= 148.0 {
					cast[i].PitchSemitones = 2.8
				}
				// Update saved Voice Maker profile metadata & Kokoro fallback recipe to match user-corrected gender
				if cv, found := byID[cast[i].VoiceID]; found {
					cv.Gender = g
					if g == "male" {
						cv.Recipe = []VoiceBlendPart{
							{Voice: maleFallback[i%len(maleFallback)], Weight: 0.65},
							{Voice: maleFallback[(i+1)%len(maleFallback)], Weight: 0.35},
						}
					} else {
						cv.Recipe = []VoiceBlendPart{
							{Voice: femaleFallback[i%len(femaleFallback)], Weight: 0.65},
							{Voice: femaleFallback[(i+1)%len(femaleFallback)], Weight: 0.35},
						}
					}
					var cleanTags []string
					for _, t := range cv.Tags {
						tl := strings.ToLower(t)
						if tl == "male" || tl == "female" || tl == "neutral" {
							continue
						}
						cleanTags = append(cleanTags, t)
					}
					cv.Tags = append([]string{g}, cleanTags...)
					if cv.Slug != "" {
						if raw, err := json.MarshalIndent(cv, "", "  "); err == nil {
							_ = os.WriteFile(filepath.Join(m.modelsDir, "custom-voices", cv.Slug+".json"), raw, 0o640)
						}
					}
				} else if _, hasExplicitVoice := ov.VoiceOverrides[spID]; !hasExplicitVoice && cast[i].TwinRefPath == "" {
					// Only swap built-in Kokoro preset if this speaker does NOT have a real Qwen3-TTS Neural Twin!
					if g == "male" && (strings.HasPrefix(cast[i].VoiceID, "af_") || strings.HasPrefix(cast[i].VoiceID, "bf_")) {
						cast[i].VoiceID = maleFallback[i%len(maleFallback)]
						cast[i].VoiceName = cast[i].VoiceID
					} else if g == "female" && (strings.HasPrefix(cast[i].VoiceID, "am_") || strings.HasPrefix(cast[i].VoiceID, "bm_")) {
						cast[i].VoiceID = femaleFallback[i%len(femaleFallback)]
						cast[i].VoiceName = cast[i].VoiceID
					}
				}
			}
		}
	}
}

func applyCastVoiceOverrides(cast []CastMember, overrides map[string]string, customVoices []CustomVoice) {
	if len(overrides) == 0 || len(cast) == 0 {
		return
	}
	byID := map[string]CustomVoice{}
	for _, cv := range customVoices {
		byID[cv.ID] = cv
	}
	for i := range cast {
		ov, ok := overrides[cast[i].SpeakerID]
		if !ok || strings.TrimSpace(ov) == "" {
			continue
		}
		ov = strings.TrimSpace(ov)
		cast[i].VoiceID = ov
		if cv, found := byID[ov]; found {
			cast[i].VoiceName = cv.Name
			cast[i].VoiceSlug = cv.Slug
			cast[i].TwinRefPath = cv.TwinRefPath
			if cv.TwinRefPath != "" || cv.Engine == "qwen3_twin" {
				cast[i].VoiceEngine = "qwen3-tts-twin"
			} else {
				cast[i].VoiceEngine = "kokoro"
			}
			if cv.Gender != "" {
				cast[i].Gender = cv.Gender
			}
			if cv.AgeGroup != "" {
				cast[i].AgeGroup = cv.AgeGroup
			}
			if cv.Timbre != "" {
				cast[i].Timbre = cv.Timbre
			}
		} else {
			cast[i].VoiceName = ov
			cast[i].TwinRefPath = ""
			cast[i].VoiceEngine = "kokoro"
		}
	}
}

func (m *Manager) dubAndMuxCinemaChunk(sess *cinemaSession, rawPath string, idx int) error {
	ctx := sess.ctx
	defer func() { _ = os.Remove(rawPath) }()

	chunkDur := probeMediaDuration(ctx, rawPath)
	if chunkDur <= 0.1 {
		chunkDur = sess.cfg.ChunkSec
	}

	origWav := filepath.Join(sess.dir, fmt.Sprintf("orig_%05d.wav", idx))
	dubWav := filepath.Join(sess.dir, fmt.Sprintf("dub_%05d.wav", idx))
	speechWav := filepath.Join(sess.dir, fmt.Sprintf("speech_%05d.wav", idx))
	lipSyncMP4 := filepath.Join(sess.dir, fmt.Sprintf("lipsync_%05d.mp4", idx))
	outMP4 := filepath.Join(sess.dir, fmt.Sprintf("seg_%05d.mp4", idx))
	defer func() {
		_ = os.Remove(origWav)
		_ = os.Remove(dubWav)
		_ = os.Remove(speechWav)
		_ = os.Remove(lipSyncMP4)
	}()

	// 1. Extract clean 48 kHz stereo PCM audio from this video chunk.
	extCmd := exec.CommandContext(ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", rawPath,
		"-vn", "-ac", "2", "-ar", "48000", "-c:a", "pcm_s16le", origWav,
	)
	hasAudio := extCmd.Run() == nil

	wantLipSync := sess.cfg.LipSyncMode == "wav2lip_gan" || sess.cfg.LipSyncMode == "musetalk"
	var dubResp DubResponse
	dubAudioReady := false
	speechBusReady := false
	if hasAudio {
		if wavBytes, err := os.ReadFile(origWav); err == nil && len(wavBytes) > 1024 {
			cinemaDSPVal := boolDefault(sess.cfg.CinemaDSP, true)
			sess.mu.Lock()
			effectiveLang := strings.TrimSpace(sess.cfg.SourceLanguage)
			if effectiveLang == "" && sess.lockedLang != "" {
				effectiveLang = sess.lockedLang
			}
			sess.mu.Unlock()
			dReq := DubRequest{
				AudioBytes:      wavBytes,
				Filename:        fmt.Sprintf("cinema_%05d.wav", idx),
				WhisperModel:    sess.cfg.WhisperModel,
				Task:            sess.cfg.Task,
				SourceLanguage:  effectiveLang,
				Voice:           sess.cfg.Voice,
				Speed:           sess.cfg.Speed,
				Synthesize:      true,
				ScrubVocals:     boolDefault(sess.cfg.ScrubVocals, true),
				SeparatorMode:   sess.cfg.SeparatorMode,
				VoiceCloneMode:  sess.cfg.VoiceCloneMode,
				CinemaDSP:       &cinemaDSPVal,
				VoiceGain:       sess.cfg.VoiceGain,
				BGGain:          sess.cfg.BGGain,
				DuckGain:        sess.cfg.DuckGain,
				PolishDialogue:  boolDefault(sess.cfg.PolishDialogue, true),
				IsoSync:         boolDefault(sess.cfg.IsoSync, true),
				PreserveLength:    true,
				ReturnSpeechBus:   wantLipSync,
				VideoPath:         rawPath,
				NarratorDetection: boolDefault(sess.cfg.NarratorDetection, true),
				SeparateOverlaps:  boolDefault(sess.cfg.SeparateOverlaps, true),
				OverlapMixMode:    nonEmptyStr(sess.cfg.OverlapMixMode, "sequence"),
				LipReadAssist:     sess.cfg.LipReadAssist,
				EmotionActing:     sess.cfg.EmotionActing,
				OllamaURL:         sess.cfg.OllamaURL,
				PolishModel:       sess.cfg.PolishModel,
			}
			resp, dErr := m.Dub(ctx, dReq)
			if dErr != nil {
				return fmt.Errorf("dub chunk %d: %w", idx, dErr)
			}
			dubResp = resp
			if strings.TrimSpace(resp.AudioWAVBase64) != "" {
				if decoded, bErr := base64.StdEncoding.DecodeString(resp.AudioWAVBase64); bErr == nil && len(decoded) > 256 {
					if wErr := os.WriteFile(dubWav, decoded, 0o640); wErr == nil {
						dubAudioReady = true
					}
				}
			}
			if wantLipSync && strings.TrimSpace(resp.SpeechWAVBase64) != "" {
				if decoded, bErr := base64.StdEncoding.DecodeString(resp.SpeechWAVBase64); bErr == nil && len(decoded) > 256 {
					if wErr := os.WriteFile(speechWav, decoded, 0o640); wErr == nil {
						speechBusReady = true
					}
				}
			}
		}
	}

	audioSource := dubWav
	if !dubAudioReady {
		if hasAudio {
			audioSource = origWav
		} else {
			audioSource = ""
		}
	}

	// Stage 2: Optional Neural Lip-Sync (Active Speaker Detection + Wav2Lip-GAN / MuseTalk 1.5)
	// Driven strictly by the clean isolated dubbed English dialogue bus so music/SFX never flap lips.
	videoSource := rawPath
	var lsResp LipSyncChunkResponse
	if wantLipSync && dubAudioReady && len(dubResp.Segments) > 0 {
		driveAudio := dubWav
		if speechBusReady {
			driveAudio = speechWav
		}
		if res, lsErr := m.LipSyncChunk(ctx, LipSyncChunkRequest{
			VideoPath:         rawPath,
			SpeechWAVPath:     driveAudio,
			OutVideoPath:      lipSyncMP4,
			Mode:              sess.cfg.LipSyncMode,
			ActiveSpeakerOnly: boolDefault(sess.cfg.ActiveSpeakerOnly, true),
			Segments:          dubResp.Segments,
		}); lsErr == nil {
			lsResp = res
			if res.Applied {
				if st, sErr := os.Stat(lipSyncMP4); sErr == nil && st.Size() > 1024 {
					videoSource = lipSyncMP4
				}
			}
		}
	}

	// 2. Mux video (original lossless or Stage 2 lip-synced) + sample-locked dubbed English audio
	// into an MSE-compatible fragmented MP4 segment (+frag_keyframe+empty_moov+default_base_moof)
	// so Romy-Face can append every chunk into ONE continuous MediaSource timeline with ZERO skips
	// and ZERO fullscreen exits (while staying 100% compatible with mpv and full MP4 export!).
	const mseMovFlags = "+frag_keyframe+empty_moov+default_base_moof"
	isH264 := probeVideoCodec(ctx, videoSource) == "h264"
	var muxErr error
	if audioSource != "" {
		var triedCopyErr error
		if isH264 {
			fast := exec.CommandContext(ctx, "ffmpeg",
				"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
				"-i", videoSource, "-i", audioSource,
				"-map", "0:v:0", "-map", "1:a:0",
				"-c:v", "copy", "-c:a", "aac", "-b:a", "192k",
				"-shortest", "-movflags", mseMovFlags, outMP4,
			)
			triedCopyErr = fast.Run()
		}
		if !isH264 || triedCopyErr != nil {
			fallback := exec.CommandContext(ctx, "ffmpeg",
				"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
				"-i", videoSource, "-i", audioSource,
				"-map", "0:v:0", "-map", "1:a:0",
				"-c:v", "libx264", "-preset", "ultrafast", "-crf", "21", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "192k",
				"-shortest", "-movflags", mseMovFlags, outMP4,
			)
			if out, err2 := fallback.CombinedOutput(); err2 != nil {
				muxErr = fmt.Errorf("mux segment %d failed: %s", idx, strings.TrimSpace(string(out)))
			}
		}
	} else {
		noAudio := exec.CommandContext(ctx, "ffmpeg",
			"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-i", videoSource,
			"-map", "0:v:0", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "21", "-pix_fmt", "yuv420p",
			"-movflags", mseMovFlags, outMP4,
		)
		if out, err := noAudio.CombinedOutput(); err != nil {
			muxErr = fmt.Errorf("mux video-only segment %d failed: %s", idx, strings.TrimSpace(string(out)))
		}
	}
	if muxErr != nil {
		return muxErr
	}

	finalDur := probeMediaDuration(ctx, outMP4)
	if finalDur <= 0.1 {
		finalDur = chunkDur
	}

	sess.mu.Lock()
	startSec := sess.bufferedSec
	endSec := startSec + finalDur
	seg := CinemaSegment{
		Index:            idx,
		StartSec:         round2(startSec),
		EndSec:           round2(endSec),
		DurationSec:      round2(finalDur),
		URL:              fmt.Sprintf("/api/v1/speech/cinema/%s/segments/%d.mp4", sess.id, idx),
		DetectedLanguage: dubResp.DetectedLanguage,
		PolishedBy:       dubResp.PolishedBy,
		SeparatorUsed:    dubResp.SeparatorUsed,
		VoiceEngine:      dubResp.VoiceEngine,
		LipSyncEngine:    lsResp.EngineUsed,
		LipSyncFrames:    lsResp.EditedFrames,
		LipSyncMs:        int(lsResp.DurationMS),
		DubMs:            int(dubResp.DurationMS),
		Lines:            dubResp.Segments,
		filePath:         outMP4,
	}
	sess.segments = append(sess.segments, seg)
	sess.bufferedSec = endSec
	sess.dubbedChunks++
	if dubResp.DetectedLanguage != "" {
		sess.detectedLang = dubResp.DetectedLanguage
		// Pin the film's dominant spoken language once confirmed by real dialogue
		// so quiet intro/music segments never drift into phantom languages (e.g. "nn").
		if strings.TrimSpace(sess.cfg.SourceLanguage) == "" && sess.lockedLang == "" && len(dubResp.Segments) > 0 && len(strings.TrimSpace(dubResp.EnglishText)) >= 12 {
			lang := strings.ToLower(strings.TrimSpace(dubResp.DetectedLanguage))
			if lang != "" && dubResp.LanguageProbability >= 0.72 {
				if sess.langVotes == nil {
					sess.langVotes = make(map[string]int)
				}
				sess.langVotes[lang]++
				if sess.langVotes[lang] >= 2 || (dubResp.LanguageProbability >= 0.88 && len(strings.TrimSpace(dubResp.EnglishText)) >= 24) {
					sess.lockedLang = lang
				}
			}
		}
	}
	if dubResp.PolishedBy != "" {
		sess.polishedBy = dubResp.PolishedBy
	}
	if dubResp.SeparatorUsed != "" {
		sess.separatorUsed = dubResp.SeparatorUsed
	}
	if dubResp.VoiceEngine != "" {
		sess.voiceEngine = dubResp.VoiceEngine
	}
	if lsResp.Applied && lsResp.EngineUsed != "" {
		sess.lipSyncEngine = lsResp.EngineUsed
		sess.lipSyncFrames += lsResp.EditedFrames
	}
	if sess.state == "rendering" {
		pct := 0.0
		if sess.totalDurationSec > 0 {
			pct = (sess.bufferedSec / sess.totalDurationSec) * 100.0
			if pct > 99.0 {
				pct = 99.0
			}
		}
		sess.note = fmt.Sprintf("Pass 2/2: Pre-processing full film — %.0f%% (segment %d, %.1fs / %.0fs) with locked synthetic cast…", pct, idx+1, sess.bufferedSec, sess.totalDurationSec)
	} else if sess.state == "buffering" && sess.bufferedSec >= sess.cfg.BufferTargetSec {
		sess.state = "ready"
		sess.note = fmt.Sprintf("Buffer ready (%.1fs buffered) — playing synchronized English dub!", sess.bufferedSec)
	} else if sess.state == "buffering" {
		sess.note = fmt.Sprintf("Buffering %.1fs / %.0fs (segment %d dubbed in %dms)…", sess.bufferedSec, sess.cfg.BufferTargetSec, idx+1, dubResp.DurationMS)
	} else if sess.state == "ready" {
		sess.note = fmt.Sprintf("Streaming synchronized dub — %d segments (%.1fs) buffered.", len(sess.segments), sess.bufferedSec)
	}
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
	return nil
}

func (m *Manager) failCinemaSession(sess *cinemaSession, msg string) {
	sess.mu.Lock()
	sess.state = "error"
	sess.lastError = msg
	sess.note = msg
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
}

func readNewSegmentEntries(listPath, dir string, seen map[string]bool) []string {
	f, err := os.Open(listPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name := strings.TrimSpace(sc.Text())
		if name == "" || seen[name] {
			continue
		}
		full := name
		if !filepath.IsAbs(full) {
			full = filepath.Join(dir, name)
		}
		if st, sErr := os.Stat(full); sErr == nil && st.Size() > 0 {
			seen[name] = true
			out = append(out, full)
		}
	}
	return out
}

func probeVideoCodec(ctx context.Context, path string) string {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return ""
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(pCtx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	).Output()
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(out)))
}

func probeMediaDuration(ctx context.Context, path string) float64 {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return 0
	}
	pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(pCtx, "ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	).Output()
	if err != nil {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func isDirectMediaURL(u string) bool {
	low := strings.ToLower(strings.TrimSpace(u))
	if idx := strings.IndexByte(low, '?'); idx >= 0 {
		low = low[:idx]
	}
	for _, ext := range []string{".mp4", ".mkv", ".webm", ".mov", ".m4v", ".ts", ".m3u8", ".avi"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

func sanitizeCinemaFilename(s string) string {
	s = strings.TrimSpace(s)
	if ext := filepath.Ext(s); ext != "" && len(ext) <= 6 {
		s = strings.TrimSuffix(s, ext)
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return "romy_cinema"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100.0
}

type resolvedStreamTrack struct {
	URL     string
	Headers map[string]string
}

type ytdlpResolvedMedia struct {
	Title     string
	Duration  float64
	Thumbnail string
	UserAgent string
	Streams   []resolvedStreamTrack
}

func (m *Manager) resolveYTDLPStreams(ctx context.Context, pageURL string) (ytdlpResolvedMedia, error) {
	rCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	// Prefer native HLS (m3u8_native) H.264 1080p + high audio first: YouTube serves HLS
	// manifests cleanly to ffmpeg with browser User-Agent (no DASH 403/throttling!), with
	// automatic fallback to HTTPS DASH or progressive formats for other sites.
	ytArgs := []string{"--no-playlist", "--no-warnings"}
	if pURL := m.outboundProxyURLString(); pURL != "" {
		ytArgs = append(ytArgs, "--proxy", pURL)
	}
	ytArgs = append(ytArgs,
		"-J",
		"-f", "bv*[vcodec^=avc1][height<=1080][protocol=m3u8_native]+ba[protocol=m3u8_native]/bv*[height<=1080][protocol=m3u8_native]+ba[protocol=m3u8_native]/bv*[vcodec^=avc1][height<=1080]+ba/b[height<=1080]",
		pageURL,
	)
	cmd := exec.CommandContext(rCtx, "yt-dlp", ytArgs...)
	webacquire.ApplyProxyEnv(cmd, m.outboundProxyEnv())
	out, runErr := cmd.Output()
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && len(exitErr.Stderr) > 0 {
			return ytdlpResolvedMedia{}, fmt.Errorf("yt-dlp metadata resolve: %s", tailLines(string(exitErr.Stderr), 3))
		}
		return ytdlpResolvedMedia{}, fmt.Errorf("yt-dlp metadata resolve: %w", runErr)
	}
	var payload struct {
		Title            string            `json:"title"`
		Duration         float64           `json:"duration"`
		Thumbnail        string            `json:"thumbnail"`
		URL              string            `json:"url"`
		HTTPHeaders      map[string]string `json:"http_headers"`
		RequestedFormats []struct {
			URL         string            `json:"url"`
			HTTPHeaders map[string]string `json:"http_headers"`
		} `json:"requested_formats"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return ytdlpResolvedMedia{}, fmt.Errorf("parse yt-dlp metadata JSON: %w", err)
	}
	res := ytdlpResolvedMedia{
		Title:     strings.TrimSpace(payload.Title),
		Duration:  payload.Duration,
		Thumbnail: strings.TrimSpace(payload.Thumbnail),
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36",
	}
	if ua := strings.TrimSpace(payload.HTTPHeaders["User-Agent"]); ua != "" {
		res.UserAgent = ua
	}
	for _, rf := range payload.RequestedFormats {
		u := strings.TrimSpace(rf.URL)
		low := strings.ToLower(u)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			if ua := strings.TrimSpace(rf.HTTPHeaders["User-Agent"]); ua != "" {
				res.UserAgent = ua
			}
			res.Streams = append(res.Streams, resolvedStreamTrack{
				URL:     u,
				Headers: rf.HTTPHeaders,
			})
		}
	}
	if len(res.Streams) == 0 {
		u := strings.TrimSpace(payload.URL)
		low := strings.ToLower(u)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			res.Streams = append(res.Streams, resolvedStreamTrack{
				URL:     u,
				Headers: payload.HTTPHeaders,
			})
		}
	}
	if len(res.Streams) == 0 {
		return res, errors.New("yt-dlp did not return direct HTTP stream URLs")
	}
	return res, nil
}

func buildFFmpegInputHeaderArgs(headers map[string]string, fallbackUA string) []string {
	ua := strings.TrimSpace(fallbackUA)
	var extra []string
	for k, v := range headers {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		if strings.EqualFold(k, "User-Agent") {
			ua = v
			continue
		}
		// Avoid newlines/header injection and pass standard headers cleanly.
		if strings.ContainsAny(k+v, "\r\n") {
			continue
		}
		extra = append(extra, k+": "+v)
	}
	var args []string
	if ua != "" {
		args = append(args, "-user_agent", ua)
	}
	if len(extra) > 0 {
		args = append(args, "-headers", strings.Join(extra, "\r\n")+"\r\n")
	}
	return args
}

func (m *Manager) fetchRemotePoster(sess *cinemaSession, rawURL, userAgent string) {
	if sess == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	pCtx, cancel := context.WithTimeout(sess.ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := m.outboundHTTPClient(12 * time.Second).Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || len(data) < 256 {
		return
	}
	ext := ".jpg"
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "webp") || strings.Contains(strings.ToLower(rawURL), ".webp") {
		ext = ".webp"
	} else if strings.Contains(ct, "png") {
		ext = ".png"
	}
	dst := filepath.Join(sess.dir, "poster"+ext)
	if os.WriteFile(dst, data, 0o640) != nil {
		return
	}
	sess.mu.Lock()
	sess.posterPath = dst
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
}

func (m *Manager) extractLocalPoster(sess *cinemaSession, mediaPath string) {
	if sess == nil || strings.TrimSpace(mediaPath) == "" {
		return
	}
	pCtx, cancel := context.WithTimeout(sess.ctx, 10*time.Second)
	defer cancel()
	dst := filepath.Join(sess.dir, "poster.jpg")
	cmd := exec.CommandContext(pCtx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-ss", "2", "-i", mediaPath,
		"-frames:v", "1", "-q:v", "4", dst,
	)
	if cmd.Run() != nil {
		// Short clips (<2s): retry at 0s.
		cmd0 := exec.CommandContext(pCtx, "ffmpeg",
			"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-i", mediaPath,
			"-frames:v", "1", "-q:v", "4", dst,
		)
		if cmd0.Run() != nil {
			return
		}
	}
	if st, err := os.Stat(dst); err != nil || st.Size() < 256 {
		return
	}
	sess.mu.Lock()
	sess.posterPath = dst
	sess.updatedAt = time.Now().UTC()
	sess.mu.Unlock()
}

type cappedWriter struct {
	mu  sync.Mutex
	b   strings.Builder
	max int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.b.Len() < w.max {
		rem := w.max - w.b.Len()
		if len(p) > rem {
			w.b.Write(p[:rem])
		} else {
			w.b.Write(p)
		}
	}
	return len(p), nil
}

func (w *cappedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}
