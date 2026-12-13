package restore

import (
	"bufio"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"romy/internal/webacquire"
)

//go:embed romy_restore.py
var embeddedRestorePy []byte

const (
	AnimeModelFilename = "RealESRGAN_x4plus_anime_6B.pth"
	AnimeModelURL      = "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.2.2.4/RealESRGAN_x4plus_anime_6B.pth"
	AnimeModelMinBytes = 15_000_000

	LiveModelFilename = "RealESRGAN_x4plus.pth"
	LiveModelURL      = "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.1.0/RealESRGAN_x4plus.pth"
	LiveModelMinBytes = 50_000_000
)

var supportedVideoExts = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true,
	".webm": true, ".mpg": true, ".mpeg": true, ".ts": true,
	".m4v": true, ".wmv": true, ".flv": true, ".vob": true,
}

// Status reports live readiness of Romy's Vintage Video Restoration Studio.
type Status struct {
	Ready         bool   `json:"ready"`
	HasFFmpeg     bool   `json:"has_ffmpeg"`
	HasNVENC      bool   `json:"has_nvenc"`
	HasPython     bool   `json:"has_python"`
	HasSpandrel   bool   `json:"has_spandrel"`
	HasCUDA       bool   `json:"has_cuda"`
	HasAnimeModel bool   `json:"has_anime_model"`
	HasLiveModel  bool   `json:"has_live_model"`
	PythonBinary  string `json:"python_binary,omitempty"`
	ModelsDir     string `json:"models_dir,omitempty"`
	OutputDir     string `json:"output_dir,omitempty"`
	Note          string `json:"note"`
}

// StartRequest configures a single-file or folder batch restoration job.
type StartRequest struct {
	InputPath      string  `json:"input_path"`
	OutputPath     string  `json:"output_path,omitempty"`
	Mode           string  `json:"mode,omitempty"`             // auto | animated | live
	Height         int     `json:"height,omitempty"`           // 720 | 1080 | 1440 | 2160
	Aspect         string  `json:"aspect,omitempty"`           // auto | 4:3 | 16:9
	VHSCrop        int     `json:"vhs_crop,omitempty"`         // 0..32 bottom pixels
	Grain          int     `json:"grain,omitempty"`            // 0..10 (default 3)
	GrainSet       bool    `json:"grain_set,omitempty"`        // distinguish explicit 0 from omitted
	Blend          float64 `json:"blend,omitempty"`            // 0.0..0.5
	NoAutoBlend    bool    `json:"no_auto_blend,omitempty"`
	NoDeinterlace  bool    `json:"no_deinterlace,omitempty"`
	NoColorRestore bool    `json:"no_color_restore,omitempty"`
	KeepColor      bool    `json:"keep_color,omitempty"`
	NoAudioClean   bool    `json:"no_audio_clean,omitempty"`
	RemoveHum      bool    `json:"remove_hum,omitempty"`
	Codec          string  `json:"codec,omitempty"` // h264 | hevc
	CRF            int     `json:"crf,omitempty"`   // 14..26 (default 18)
	UseCPU         bool    `json:"use_cpu,omitempty"`
	BatchSize      int     `json:"batch_size,omitempty"`
	StartSec       float64 `json:"start_sec,omitempty"`
	PreviewSec     float64 `json:"preview_sec,omitempty"`
	Compare        *bool   `json:"compare,omitempty"` // default true
	OriginalName   string  `json:"original_name,omitempty"`
	IsUpload       bool    `json:"is_upload,omitempty"`
}

// OutputItem records one completed restored video inside a job.
type OutputItem struct {
	Index        int     `json:"index"`
	SourceFile   string  `json:"source_file"`
	OutputPath   string  `json:"output_path"`
	ComparePath  string  `json:"compare_path,omitempty"`
	HasCompare   bool    `json:"has_compare"`
	SizeMB       float64 `json:"size_mb"`
	Frames       int     `json:"frames"`
	FPS          float64 `json:"fps"`
	ElapsedSec   float64 `json:"elapsed_sec"`
	Mode         string  `json:"mode"`
	IsBW         bool    `json:"is_bw"`
	TargetWidth  int     `json:"target_width"`
	TargetHeight int     `json:"target_height"`
}

// Job tracks a live or completed video restoration run.
type Job struct {
	ID            string       `json:"id"`
	Status        string       `json:"status"` // queued | running | completed | failed | cancelled
	InputPath     string       `json:"input_path"`
	DisplayName   string       `json:"display_name"`
	OutputDir     string       `json:"output_dir"`
	ModeRequested string       `json:"mode_requested"`
	TargetHeight  int          `json:"target_height"`
	Codec         string       `json:"codec"`
	PreviewSec    float64      `json:"preview_sec,omitempty"`
	StartSec      float64      `json:"start_sec,omitempty"`
	FilesTotal    int          `json:"files_total"`
	FilesDone     int          `json:"files_done"`
	CurrentFile   string       `json:"current_file,omitempty"`
	CurrentMode   string       `json:"current_mode,omitempty"`
	CurrentBW     bool         `json:"current_bw,omitempty"`
	CurrentCodec  string       `json:"current_codec,omitempty"`
	CurrentTarget string       `json:"current_target,omitempty"`
	FramesDone    int          `json:"frames_done"`
	FramesTotal   int          `json:"frames_total"`
	Percent       float64      `json:"percent"`
	FPS           float64      `json:"fps"`
	ETASec        float64      `json:"eta_sec"`
	Message       string       `json:"message,omitempty"`
	Error         string       `json:"error,omitempty"`
	Outputs       []OutputItem `json:"outputs"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
	FinishedAt    *time.Time   `json:"finished_at,omitempty"`
}

type jobEntry struct {
	job       Job
	cancel    context.CancelFunc
	uploadDir string
}

// Manager coordinates embedded romy_restore.py executions, runtime/model checks,
// and job lifecycle for Romy Core.
type Manager struct {
	runtimesRoot string
	modelsRoot   string
	workRoot     string

	mu            sync.RWMutex
	jobs          map[string]*jobEntry
	cachedPy      string
	cachedHasSpan bool
	cachedHasCUDA bool
	cachedAt      time.Time

	outboundHTTPFn func(time.Duration) *http.Client
	outboundEnvFn  func() map[string]string
}

// SetOutboundNetwork configures Romy Core's split-tunnel WireGuard pool HTTP
// client and child-process proxy environment for all weight & pip downloads.
func (m *Manager) SetOutboundNetwork(clientFn func(time.Duration) *http.Client, proxyEnvFn func() map[string]string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.outboundHTTPFn = clientFn
	m.outboundEnvFn = proxyEnvFn
	m.mu.Unlock()
}

func (m *Manager) outboundHTTPClient(timeout time.Duration) *http.Client {
	if m != nil {
		m.mu.RLock()
		fn := m.outboundHTTPFn
		m.mu.RUnlock()
		if fn != nil {
			return fn(timeout)
		}
	}
	return webacquire.NewWGPoolRouter(nil).HTTPClient(timeout)
}

func (m *Manager) outboundProxyEnv() map[string]string {
	if m != nil {
		m.mu.RLock()
		fn := m.outboundEnvFn
		m.mu.RUnlock()
		if fn != nil {
			return fn()
		}
	}
	return nil
}

// NewManager creates a Video Restoration manager rooted in Romy's managed storage.
func NewManager(runtimesRoot, modelsRoot, workRoot string) *Manager {
	if strings.TrimSpace(modelsRoot) == "" {
		home, _ := os.UserHomeDir()
		modelsRoot = filepath.Join(home, ".local", "share", "romy-restore")
	}
	if strings.TrimSpace(workRoot) == "" {
		workRoot = filepath.Join(os.TempDir(), "romy-restore-work")
	}
	return &Manager{
		runtimesRoot: runtimesRoot,
		modelsRoot:   modelsRoot,
		workRoot:     workRoot,
		jobs:         make(map[string]*jobEntry),
	}
}

func (m *Manager) ModelsDir() string {
	return filepath.Join(m.modelsRoot, "restore")
}

func (m *Manager) OutputsRoot() string {
	return filepath.Join(m.workRoot, "outputs")
}

func (m *Manager) UploadsRoot() string {
	return filepath.Join(m.workRoot, "uploads")
}

func (m *Manager) scriptPath() (string, error) {
	dir := filepath.Join(m.workRoot, "scripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "romy_restore.py")
	if existing, err := os.ReadFile(p); err != nil || string(existing) != string(embeddedRestorePy) {
		if err := os.WriteFile(p, embeddedRestorePy, 0o755); err != nil {
			return "", err
		}
	}
	return p, nil
}

func (m *Manager) modelSearchDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		m.ModelsDir(),
		"/home/ai_ssd/models/restore",
		"/home/ai_ssd/models/upscale",
		"/opt/comfyui/models/upscale_models",
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "romy-restore", "models"))
	}
	return dirs
}

func (m *Manager) hasModelFile(filename string, minBytes int64) bool {
	for _, d := range m.modelSearchDirs() {
		if st, err := os.Stat(filepath.Join(d, filename)); err == nil && !st.IsDir() && st.Size() >= minBytes {
			return true
		}
	}
	return false
}

func (m *Manager) probePython() (pyBin string, hasSpandrel bool, hasCUDA bool) {
	m.mu.RLock()
	if time.Since(m.cachedAt) < 45*time.Second && m.cachedPy != "" {
		py, sp, cu := m.cachedPy, m.cachedHasSpan, m.cachedHasCUDA
		m.mu.RUnlock()
		return py, sp, cu
	}
	m.mu.RUnlock()

	candidates := []string{
		"/opt/comfyui/venv/bin/python",
	}
	if m.runtimesRoot != "" {
		candidates = append(candidates,
			filepath.Join(m.runtimesRoot, "restore-venv", "bin", "python"),
			filepath.Join(m.runtimesRoot, "speech-venv", "bin", "python"),
		)
	}
	if p, err := exec.LookPath("python3"); err == nil {
		candidates = append(candidates, p)
	}

	var fallbackPy string
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err != nil || st.IsDir() {
			continue
		}
		if fallbackPy == "" {
			fallbackPy = cand
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		out, err := exec.CommandContext(ctx, cand, "-c",
			"import torch, spandrel, cv2, numpy; print('CUDA=1' if torch.cuda.is_available() else 'CUDA=0')").CombinedOutput()
		cancel()
		if err == nil {
			s := string(out)
			cu := strings.Contains(s, "CUDA=1")
			m.mu.Lock()
			m.cachedPy = cand
			m.cachedHasSpan = true
			m.cachedHasCUDA = cu
			m.cachedAt = time.Now()
			m.mu.Unlock()
			return cand, true, cu
		}
	}

	m.mu.Lock()
	m.cachedPy = fallbackPy
	m.cachedHasSpan = false
	m.cachedHasCUDA = false
	m.cachedAt = time.Now()
	m.mu.Unlock()
	return fallbackPy, false, false
}

func hasFFmpegBinary() (bool, bool) {
	p, err := exec.LookPath("ffmpeg")
	if err != nil || p == "" {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "-hide_banner", "-encoders").Output()
	if err != nil {
		return true, false
	}
	return true, strings.Contains(string(out), "h264_nvenc")
}

// Status probes local FFmpeg, NVENC, CUDA PyTorch + spandrel, and Real-ESRGAN weights.
func (m *Manager) Status() Status {
	hasFF, hasNV := hasFFmpegBinary()
	pyBin, hasSpan, hasCUDA := m.probePython()
	hasAnime := m.hasModelFile(AnimeModelFilename, AnimeModelMinBytes)
	hasLive := m.hasModelFile(LiveModelFilename, LiveModelMinBytes)
	ready := hasFF && hasSpan

	note := "Ready for CUDA FP16 + NVENC vintage video restoration."
	switch {
	case !hasFF:
		note = "ffmpeg is not installed on this host."
	case !hasSpan:
		note = "Install restoration runtime (spandrel + Real-ESRGAN weights) to enable neural upscaling."
	case !hasCUDA:
		note = "Ready (CPU fallback — CUDA GPU not detected in Python runtime)."
	case !hasAnime && !hasLive:
		note = "Runtime ready — Real-ESRGAN weights will auto-download on first restore (or click Download Weights)."
	}

	return Status{
		Ready:         ready,
		HasFFmpeg:     hasFF,
		HasNVENC:      hasNV,
		HasPython:     pyBin != "",
		HasSpandrel:   hasSpan,
		HasCUDA:       hasCUDA,
		HasAnimeModel: hasAnime,
		HasLiveModel:  hasLive,
		PythonBinary:  pyBin,
		ModelsDir:     m.ModelsDir(),
		OutputDir:     m.OutputsRoot(),
		Note:          note,
	}
}

// InstallWeights ensures spandrel is available and caches both Real-ESRGAN weights locally.
func (m *Manager) InstallWeights(ctx context.Context, onProgress func(pct float64, msg string)) error {
	report := func(pct float64, msg string) {
		if onProgress != nil {
			onProgress(pct, msg)
		}
	}

	report(5, "Checking Python restoration runtime…")
	pyBin, hasSpan, _ := m.probePython()
	if !hasSpan {
		if m.runtimesRoot == "" {
			return errors.New("no writable runtimes directory configured for restore-venv")
		}
		venvDir := filepath.Join(m.runtimesRoot, "restore-venv")
		pyBin = filepath.Join(venvDir, "bin", "python")
		if _, err := os.Stat(pyBin); err != nil {
			report(15, "Creating managed restore-venv…")
			sysPy, err := exec.LookPath("python3")
			if err != nil {
				return errors.New("python3 is not installed")
			}
			cmd := exec.CommandContext(ctx, sysPy, "-m", "venv", venvDir)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("create restore-venv: %w (%s)", err, strings.TrimSpace(string(out)))
			}
		}
		report(30, "Installing PyTorch, spandrel & OpenCV into restore-venv…")
		pipBin := filepath.Join(venvDir, "bin", "pip")
		cmd := exec.CommandContext(ctx, pipBin, "install", "--upgrade", "torch", "spandrel", "opencv-python-headless", "numpy")
		webacquire.ApplyProxyEnv(cmd, m.outboundProxyEnv())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("pip install restore deps: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		m.mu.Lock()
		m.cachedAt = time.Time{}
		m.mu.Unlock()
	}

	modelsDir := m.ModelsDir()
	if err := os.MkdirAll(modelsDir, 0o755); err != nil {
		return err
	}
	if !m.hasModelFile(AnimeModelFilename, AnimeModelMinBytes) {
		report(55, "Downloading RealESRGAN_x4plus_anime_6B (~17 MB)…")
		if err := m.downloadFile(ctx, AnimeModelURL, filepath.Join(modelsDir, AnimeModelFilename), AnimeModelMinBytes); err != nil {
			return err
		}
	}
	if !m.hasModelFile(LiveModelFilename, LiveModelMinBytes) {
		report(80, "Downloading RealESRGAN_x4plus (~64 MB)…")
		if err := m.downloadFile(ctx, LiveModelURL, filepath.Join(modelsDir, LiveModelFilename), LiveModelMinBytes); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.cachedAt = time.Time{}
	m.mu.Unlock()
	report(100, "Video restoration runtime and Real-ESRGAN weights ready.")
	return nil
}

func (m *Manager) downloadFile(ctx context.Context, rawURL, dest string, minBytes int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RomyRestore/1.0")
	resp, err := m.outboundHTTPClient(0).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("download %s failed: HTTP %d", filepath.Base(dest), resp.StatusCode)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if n < minBytes {
		_ = os.Remove(tmp)
		return fmt.Errorf("downloaded %s was unexpectedly small (%d bytes)", filepath.Base(dest), n)
	}
	return os.Rename(tmp, dest)
}

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

func countTargetVideos(inputPath string) (int, bool, error) {
	st, err := os.Stat(inputPath)
	if err != nil {
		return 0, false, err
	}
	if !st.IsDir() {
		return 1, false, nil
	}
	entries, err := os.ReadDir(inputPath)
	if err != nil {
		return 0, true, err
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if supportedVideoExts[strings.ToLower(filepath.Ext(e.Name()))] {
			count++
		}
	}
	if count == 0 {
		return 0, true, fmt.Errorf("no supported video files found in %s", inputPath)
	}
	return count, true, nil
}

// StartJob validates options and launches an asynchronous video restoration job.
func (m *Manager) StartJob(req StartRequest, onUpdate func(Job)) (Job, error) {
	inputPath := strings.TrimSpace(req.InputPath)
	if inputPath == "" {
		return Job{}, errors.New("input_path is required")
	}
	absIn, err := filepath.Abs(inputPath)
	if err != nil {
		return Job{}, err
	}
	filesTotal, isDir, err := countTargetVideos(absIn)
	if err != nil {
		return Job{}, err
	}

	pyBin, hasSpan, _ := m.probePython()
	if !hasSpan || pyBin == "" {
		return Job{}, errors.New("restoration Python runtime (torch + spandrel + cv2) is not available; click Install Runtime first")
	}
	script, err := m.scriptPath()
	if err != nil {
		return Job{}, fmt.Errorf("stage restore script: %w", err)
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "animated" && mode != "live" {
		mode = "auto"
	}
	height := req.Height
	if height <= 0 {
		height = 1080
	}
	if height < 360 {
		height = 360
	}
	if height > 2160 {
		height = 2160
	}
	aspect := strings.ToLower(strings.TrimSpace(req.Aspect))
	if aspect != "4:3" && aspect != "16:9" {
		aspect = "auto"
	}
	codec := strings.ToLower(strings.TrimSpace(req.Codec))
	if codec != "hevc" {
		codec = "h264"
	}
	crf := req.CRF
	if crf <= 0 {
		crf = 18
	}
	if crf < 10 {
		crf = 10
	}
	if crf > 32 {
		crf = 32
	}
	grain := req.Grain
	if !req.GrainSet && grain == 0 {
		grain = 3
	}
	if grain < 0 {
		grain = 0
	}
	if grain > 10 {
		grain = 10
	}
	vhsCrop := req.VHSCrop
	if vhsCrop < 0 {
		vhsCrop = 0
	}
	if vhsCrop > 64 {
		vhsCrop = 64
	}
	batchSize := req.BatchSize
	if batchSize <= 0 {
		batchSize = 4
	}
	compare := true
	if req.Compare != nil {
		compare = *req.Compare
	}

	jobID := randomID("restore")
	outTarget := strings.TrimSpace(req.OutputPath)
	outDir := ""
	if outTarget == "" {
		outDir = filepath.Join(m.OutputsRoot(), jobID)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return Job{}, err
		}
		if isDir {
			outTarget = outDir
		} else {
			base := req.OriginalName
			if base == "" {
				base = filepath.Base(absIn)
			}
			stem := strings.TrimSuffix(filepath.Base(base), filepath.Ext(base))
			if stem == "" {
				stem = "video"
			}
			suffix := "_restored.mp4"
			if req.PreviewSec > 0 {
				suffix = "_preview_restored.mp4"
			}
			outTarget = filepath.Join(outDir, stem+suffix)
		}
	} else {
		absOut, err := filepath.Abs(outTarget)
		if err != nil {
			return Job{}, err
		}
		outTarget = absOut
		if isDir || strings.HasSuffix(req.OutputPath, "/") {
			outDir = outTarget
		} else {
			outDir = filepath.Dir(outTarget)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return Job{}, err
		}
	}

	args := []string{
		script,
		absIn,
		"-o", outTarget,
		"--mode", mode,
		"--height", strconv.Itoa(height),
		"--aspect", aspect,
		"--vhs-crop", strconv.Itoa(vhsCrop),
		"--grain", strconv.Itoa(grain),
		"--codec", codec,
		"--crf", strconv.Itoa(crf),
		"--batch-size", strconv.Itoa(batchSize),
		"--models-dir", m.ModelsDir(),
		"--progress-json",
	}
	if req.Blend > 0 {
		args = append(args, "--blend", fmt.Sprintf("%.2f", req.Blend))
	}
	if req.NoAutoBlend {
		args = append(args, "--no-auto-blend")
	}
	if req.NoDeinterlace {
		args = append(args, "--no-deinterlace")
	}
	if req.NoColorRestore {
		args = append(args, "--no-color-restore")
	}
	if req.KeepColor {
		args = append(args, "--keep-color")
	}
	if req.NoAudioClean {
		args = append(args, "--no-audio-clean")
	}
	if req.RemoveHum {
		args = append(args, "--remove-hum")
	}
	if req.UseCPU {
		args = append(args, "--cpu")
	}
	if req.StartSec > 0 {
		args = append(args, "--start-sec", fmt.Sprintf("%.2f", req.StartSec))
	}
	if req.PreviewSec > 0 {
		args = append(args, "--preview-sec", fmt.Sprintf("%.2f", req.PreviewSec))
	}
	if compare {
		args = append(args, "--compare")
	}

	displayName := strings.TrimSpace(req.OriginalName)
	if displayName == "" {
		displayName = filepath.Base(absIn)
	}
	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())

	entry := &jobEntry{
		cancel: cancel,
		job: Job{
			ID:            jobID,
			Status:        "running",
			InputPath:     absIn,
			DisplayName:   displayName,
			OutputDir:     outDir,
			ModeRequested: mode,
			TargetHeight:  height,
			Codec:         codec,
			PreviewSec:    req.PreviewSec,
			StartSec:      req.StartSec,
			FilesTotal:    filesTotal,
			Message:       "Starting restoration pipeline…",
			Outputs:       []OutputItem{},
			CreatedAt:     now,
			UpdatedAt:     now,
		},
	}
	if req.IsUpload {
		entry.uploadDir = filepath.Dir(absIn)
	}

	m.mu.Lock()
	m.jobs[jobID] = entry
	snapshot := cloneJob(entry.job)
	m.mu.Unlock()

	if onUpdate != nil {
		onUpdate(snapshot)
	}

	go m.runJob(ctx, entry, pyBin, args, onUpdate)
	return snapshot, nil
}

type progressEvent struct {
	Event        string  `json:"event"`
	File         string  `json:"file"`
	Output       string  `json:"output"`
	CompareImage string  `json:"compare_image"`
	SourceWidth  int     `json:"source_width"`
	SourceHeight int     `json:"source_height"`
	TargetWidth  int     `json:"target_width"`
	TargetHeight int     `json:"target_height"`
	FPS          float64 `json:"fps"`
	Duration     float64 `json:"duration"`
	Mode         string  `json:"mode"`
	IsBW         bool    `json:"is_bw"`
	Interlaced   bool    `json:"interlaced"`
	Codec        string  `json:"codec"`
	Frames       int     `json:"frames"`
	TotalFrames  int     `json:"total_frames"`
	Percent      float64 `json:"percent"`
	ETASec       float64 `json:"eta_sec"`
	SizeMB       float64 `json:"size_mb"`
	ElapsedSec   float64 `json:"elapsed_sec"`
}

func (m *Manager) runJob(ctx context.Context, entry *jobEntry, pyBin string, args []string, onUpdate func(Job)) {
	cmd := exec.CommandContext(ctx, pyBin, args...)
	webacquire.ApplyProxyEnv(cmd, m.outboundProxyEnv())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.finishJob(entry, "failed", fmt.Sprintf("stdout pipe: %v", err), onUpdate)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		m.finishJob(entry, "failed", fmt.Sprintf("stderr pipe: %v", err), onUpdate)
		return
	}
	if err := cmd.Start(); err != nil {
		m.finishJob(entry, "failed", fmt.Sprintf("launch restore worker: %v", err), onUpdate)
		return
	}

	var stderrLines []string
	var stderrMu sync.Mutex
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			stderrMu.Lock()
			if len(stderrLines) > 30 {
				stderrLines = stderrLines[1:]
			}
			stderrLines = append(stderrLines, line)
			stderrMu.Unlock()
		}
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev progressEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		var snap Job
		m.mu.Lock()
		j := &entry.job
		j.UpdatedAt = time.Now().UTC()
		switch ev.Event {
		case "start":
			j.CurrentFile = ev.File
			j.CurrentMode = ev.Mode
			j.CurrentBW = ev.IsBW
			j.CurrentCodec = ev.Codec
			j.CurrentTarget = fmt.Sprintf("%dx%d", ev.TargetWidth, ev.TargetHeight)
			j.FramesDone = 0
			j.FramesTotal = ev.TotalFrames
			j.Message = fmt.Sprintf("Restoring %s (%s · %dx%d · %s)…", ev.File, ev.Mode, ev.TargetWidth, ev.TargetHeight, ev.Codec)
		case "progress":
			j.FramesDone = ev.Frames
			if ev.TotalFrames > 0 {
				j.FramesTotal = ev.TotalFrames
			}
			j.FPS = ev.FPS
			j.ETASec = ev.ETASec
			if j.FilesTotal > 1 {
				overall := (float64(j.FilesDone) + ev.Percent/100.0) / float64(j.FilesTotal) * 100.0
				j.Percent = overall
			} else {
				j.Percent = ev.Percent
			}
			j.Message = fmt.Sprintf("%s: %d/%d frames (%.1f fps)", ev.File, ev.Frames, j.FramesTotal, ev.FPS)
		case "done":
			idx := len(j.Outputs)
			j.Outputs = append(j.Outputs, OutputItem{
				Index:        idx,
				SourceFile:   ev.File,
				OutputPath:   ev.Output,
				ComparePath:  ev.CompareImage,
				HasCompare:   strings.TrimSpace(ev.CompareImage) != "",
				SizeMB:       ev.SizeMB,
				Frames:       ev.Frames,
				FPS:          ev.FPS,
				ElapsedSec:   ev.ElapsedSec,
				Mode:         ev.Mode,
				IsBW:         ev.IsBW,
				TargetWidth:  ev.TargetWidth,
				TargetHeight: ev.TargetHeight,
			})
			j.FilesDone = len(j.Outputs)
			j.FramesDone = ev.Frames
			j.FPS = ev.FPS
			j.ETASec = 0
			if j.FilesTotal > 0 {
				j.Percent = float64(j.FilesDone) / float64(j.FilesTotal) * 100.0
			} else {
				j.Percent = 100
			}
			j.Message = fmt.Sprintf("Finished %s (%.1f MB @ %.1f fps)", ev.File, ev.SizeMB, ev.FPS)
		}
		snap = cloneJob(*j)
		m.mu.Unlock()
		if onUpdate != nil {
			onUpdate(snap)
		}
	}

	<-stderrDone
	waitErr := cmd.Wait()

	if ctx.Err() != nil {
		m.finishJob(entry, "cancelled", "Cancelled by user.", onUpdate)
		return
	}
	if waitErr != nil {
		stderrMu.Lock()
		tail := strings.Join(stderrLines, " | ")
		stderrMu.Unlock()
		msg := waitErr.Error()
		if tail != "" {
			msg = tail
		}
		m.finishJob(entry, "failed", msg, onUpdate)
		return
	}
	m.finishJob(entry, "completed", "", onUpdate)
}

func (m *Manager) finishJob(entry *jobEntry, status, errMsg string, onUpdate func(Job)) {
	now := time.Now().UTC()
	m.mu.Lock()
	j := &entry.job
	j.Status = status
	j.UpdatedAt = now
	j.FinishedAt = &now
	j.ETASec = 0
	if status == "completed" {
		j.Percent = 100
		if len(j.Outputs) == 1 {
			o := j.Outputs[0]
			j.Message = fmt.Sprintf("Restored %s -> %dx%d (%.1f MB @ %.1f fps)", o.SourceFile, o.TargetWidth, o.TargetHeight, o.SizeMB, o.FPS)
		} else {
			j.Message = fmt.Sprintf("Restored %d video(s) cleanly.", len(j.Outputs))
		}
	} else if status == "cancelled" {
		j.Message = "Restoration cancelled."
		j.Error = errMsg
	} else {
		j.Error = errMsg
		j.Message = "Restoration failed."
	}
	snap := cloneJob(*j)
	m.mu.Unlock()

	if entry.uploadDir != "" {
		_ = os.RemoveAll(entry.uploadDir)
		entry.uploadDir = ""
	}
	if onUpdate != nil {
		onUpdate(snap)
	}
}

func cloneJob(j Job) Job {
	out := j
	if len(j.Outputs) > 0 {
		out.Outputs = make([]OutputItem, len(j.Outputs))
		copy(out.Outputs, j.Outputs)
	} else {
		out.Outputs = []OutputItem{}
	}
	return out
}

// ListJobs returns restoration jobs newest-first.
func (m *Manager) ListJobs() []Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Job, 0, len(m.jobs))
	for _, e := range m.jobs {
		out = append(out, cloneJob(e.job))
	}
	sort.Slice(out, func(i, k int) bool {
		return out[i].CreatedAt.After(out[k].CreatedAt)
	})
	return out
}

// GetJob looks up one restoration job by ID.
func (m *Manager) GetJob(id string) (Job, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.jobs[id]
	if !ok {
		return Job{}, false
	}
	return cloneJob(e.job), true
}

// CancelJob terminates a running restoration job.
func (m *Manager) CancelJob(id string) (Job, error) {
	m.mu.Lock()
	e, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Job{}, errors.New("restore job not found")
	}
	cancel := e.cancel
	snap := cloneJob(e.job)
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return snap, nil
}

// DeleteJob removes a finished/cancelled job entry from the list.
func (m *Manager) DeleteJob(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.jobs[id]
	if !ok {
		return errors.New("restore job not found")
	}
	if e.job.Status == "running" && e.cancel != nil {
		e.cancel()
	}
	delete(m.jobs, id)
	return nil
}

// ResolveOutputFile locates the restored MP4 or comparison JPEG for a job output item.
func (m *Manager) ResolveOutputFile(id string, index int, compare bool) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.jobs[id]
	if !ok {
		return "", errors.New("restore job not found")
	}
	if index < 0 || index >= len(e.job.Outputs) {
		return "", errors.New("output file index out of range")
	}
	item := e.job.Outputs[index]
	target := item.OutputPath
	if compare {
		target = item.ComparePath
	}
	if strings.TrimSpace(target) == "" {
		return "", errors.New("requested artifact is not available")
	}
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return target, nil
}

// Close cancels all active restoration subprocesses on shutdown.
func (m *Manager) Close() error {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.jobs))
	for _, e := range m.jobs {
		if e.cancel != nil {
			cancels = append(cancels, e.cancel)
		}
	}
	m.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	return nil
}
