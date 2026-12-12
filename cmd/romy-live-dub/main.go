package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	sampleRate = 48000
	channels   = 2
	bytesPerFr = channels * 2 // s16le stereo = 4 bytes/frame
	sinkName   = "romy_live_dub"
)

type dubConfig struct {
	CoreURL      string  `json:"core_url"`
	WhisperModel string  `json:"whisper_model"`
	Task         string  `json:"task"`
	Voice        string  `json:"voice"`
	Speed        float64 `json:"speed"`
	ChunkSec     float64 `json:"chunk_sec"`
	Scrub          bool    `json:"scrub_vocals"`
	SeparatorMode  string  `json:"separator_mode,omitempty"`
	VoiceCloneMode string  `json:"voice_clone_mode,omitempty"`
	Polish         bool    `json:"polish_dialogue"`
	VoiceGain    float64 `json:"voice_gain"`
	BGGain       float64 `json:"bg_gain"`
	DuckGain     float64 `json:"duck_gain"`
	AppFilter    string  `json:"app"`
}

type dubAPIResponse struct {
	OK               bool   `json:"ok"`
	Silent           bool   `json:"silent"`
	Scrubbed         bool   `json:"scrubbed"`
	ScrubWarning     string `json:"scrub_warning"`
	DetectedLanguage string `json:"detected_language"`
	EnglishText      string `json:"english_text"`
	SRT              string `json:"srt"`
	SpeakerID        string `json:"speaker_id"`
	SpeakerVoice     string `json:"speaker_voice"`
	SpeakerChanged   bool   `json:"speaker_changed"`
	DurationMS       int64  `json:"duration_ms"`
	AudioWAVBase64   string `json:"audio_wav_base64"`
	Error            string `json:"error"`
}

type pipewireAppStream struct {
	ID    string `json:"id"`
	App   string `json:"app"`
	Media string `json:"media"`
	Sink  string `json:"sink"`
}

type liveDubEvent struct {
	Seq              int64     `json:"seq"`
	Timestamp        time.Time `json:"timestamp"`
	DetectedLanguage string    `json:"detected_language"`
	Scrubbed         bool      `json:"scrubbed"`
	EnglishText      string    `json:"english_text"`
	SpeakerID        string    `json:"speaker_id"`
	SpeakerVoice     string    `json:"speaker_voice"`
	SpeakerChanged   bool      `json:"speaker_changed"`
	DurationMS       int64     `json:"duration_ms"`
	Warning          string    `json:"warning,omitempty"`
}

type dubController struct {
	mu           sync.Mutex
	running      bool
	cancel       context.CancelFunc
	done         chan struct{}
	activeCfg    dubConfig
	origSink     string
	lastErr      string
	eventSeq     int64
	events       []liveDubEvent
}

func (c *dubController) status() map[string]any {
	c.mu.Lock()
	running := c.running
	cfg := c.activeCfg
	origSink := c.origSink
	lastErr := c.lastErr
	evs := append([]liveDubEvent(nil), c.events...)
	c.mu.Unlock()

	curDefault, _ := runCmdTrim("pactl", "get-default-sink")
	apps := listPipeWireApps()
	return map[string]any{
		"ok":           true,
		"bridge_ready": true,
		"running":      running,
		"default_sink": curDefault,
		"orig_sink":    origSink,
		"config":       cfg,
		"last_error":   lastErr,
		"apps":         apps,
		"events":       evs,
	}
}

func (c *dubController) appendEvent(ev liveDubEvent) {
	c.mu.Lock()
	c.eventSeq++
	ev.Seq = c.eventSeq
	ev.Timestamp = time.Now().UTC()
	c.events = append(c.events, ev)
	if len(c.events) > 50 {
		c.events = c.events[len(c.events)-50:]
	}
	c.mu.Unlock()
}

func (c *dubController) start(cfg dubConfig, logStdout bool) error {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return errors.New("PipeWire live dubbing session is already running")
	}
	cfg = normalizeDubConfig(cfg)
	origSink, err := runCmdTrim("pactl", "get-default-sink")
	if err != nil || origSink == "" {
		c.mu.Unlock()
		return fmt.Errorf("could not detect default PipeWire sink: %v", err)
	}
	if origSink == sinkName {
		c.mu.Unlock()
		return fmt.Errorf("default PipeWire sink is already %q — switch back to your physical speakers first", sinkName)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.running = true
	c.cancel = cancel
	c.done = done
	c.activeCfg = cfg
	c.origSink = origSink
	c.lastErr = ""
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			c.running = false
			c.cancel = nil
			close(done)
			c.mu.Unlock()
		}()
		if runErr := runPipeWireSession(ctx, cfg, origSink, logStdout, func(ev liveDubEvent) {
			c.appendEvent(ev)
		}); runErr != nil && !errors.Is(runErr, context.Canceled) {
			c.mu.Lock()
			c.lastErr = runErr.Error()
			c.mu.Unlock()
		}
	}()
	return nil
}

func (c *dubController) stop() {
	c.mu.Lock()
	cancel := c.cancel
	done := c.done
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

func normalizeDubConfig(cfg dubConfig) dubConfig {
	if strings.TrimSpace(cfg.CoreURL) == "" {
		cfg.CoreURL = "http://127.0.0.1:8092"
	}
	if strings.TrimSpace(cfg.WhisperModel) == "" {
		cfg.WhisperModel = "small"
	}
	if strings.TrimSpace(cfg.Task) == "" {
		cfg.Task = "translate"
	}
	if strings.TrimSpace(cfg.Voice) == "" {
		cfg.Voice = "auto"
	}
	if cfg.Speed <= 0 {
		cfg.Speed = 1.12
	}
	if cfg.ChunkSec < 2.0 {
		cfg.ChunkSec = 4.0
	}
	if cfg.ChunkSec > 8.0 {
		cfg.ChunkSec = 8.0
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
	return cfg
}

func main() {
	serveAddr := flag.String("serve", "", "Run as a localhost PipeWire audio bridge daemon for Romy Core (e.g. 127.0.0.1:8096)")
	coreURL := flag.String("core", "http://127.0.0.1:8092", "Romy Core base URL")
	whisperModel := flag.String("model", "small", "Whisper model (small, medium, large-v3-turbo)")
	task := flag.String("task", "translate", "translate (-> English) or transcribe")
	voice := flag.String("voice", "auto", "Kokoro voice, custom:<slug>, or 'auto' for speaker-change shifting")
	speed := flag.Float64("speed", 1.12, "English dub playback speed")
	chunkSec := flag.Float64("chunk-sec", 4.0, "Rolling capture chunk duration in seconds (2.5 - 6.0)")
	scrub := flag.Bool("scrub", true, "Scrub original voices (keep music & SFX) and overlay English replacement voices")
	polish := flag.Bool("polish", true, "Polish translation into natural spoken movie English via fast local CUDA LLM")
	voiceGain := flag.Float64("voice-gain", 0.78, "English replacement voice volume multiplier (0.2 - 2.0)")
	bgGain := flag.Float64("bg-gain", 1.25, "Scrubbed background music & SFX volume multiplier (0.2 - 2.5)")
	duckGain := flag.Float64("duck-gain", 0.82, "Background ducking factor during speech (0.3 - 1.0)")
	appFilter := flag.String("app", "", "Optional app filter (e.g. firefox, mpv, vlc); empty intercepts default desktop output")
	flag.Parse()

	for _, bin := range []string{"pactl", "parec", "paplay"} {
		if _, err := exec.LookPath(bin); err != nil {
			fmt.Fprintf(os.Stderr, "romy-live-dub: required PipeWire/PulseAudio tool %q not found in PATH\n", bin)
			os.Exit(1)
		}
	}

	if addr := strings.TrimSpace(*serveAddr); addr != "" {
		runDaemonServer(addr, *coreURL)
		return
	}

	// Direct interactive CLI mode.
	ctrl := &dubController{}
	cfg := dubConfig{
		CoreURL:      *coreURL,
		WhisperModel: *whisperModel,
		Task:         *task,
		Voice:        *voice,
		Speed:        *speed,
		ChunkSec:     *chunkSec,
		Scrub:        *scrub,
		Polish:       *polish,
		VoiceGain:    *voiceGain,
		BGGain:       *bgGain,
		DuckGain:     *duckGain,
		AppFilter:    *appFilter,
	}
	if err := ctrl.start(cfg, true); err != nil {
		fmt.Fprintf(os.Stderr, "romy-live-dub: %v\n", err)
		os.Exit(1)
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-sigCtx.Done()
	ctrl.stop()
}

func runDaemonServer(addr, defaultCoreURL string) {
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") && !strings.HasPrefix(addr, "[::1]:") {
		fmt.Fprintf(os.Stderr, "romy-live-dub: refusing non-loopback bind address %q\n", addr)
		os.Exit(2)
	}
	ctrl := &dubController{}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, ctrl.status())
	})
	mux.HandleFunc("POST /start", func(w http.ResponseWriter, r *http.Request) {
		var req dubConfig
		req.Scrub = true
		req.Polish = true
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req)
		}
		if strings.TrimSpace(req.CoreURL) == "" {
			req.CoreURL = defaultCoreURL
		}
		if err := ctrl.start(req, false); err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, ctrl.status())
	})
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		ctrl.stop()
		writeJSON(w, http.StatusOK, ctrl.status())
	})
	mux.HandleFunc("POST /events/clear", func(w http.ResponseWriter, r *http.Request) {
		ctrl.mu.Lock()
		ctrl.events = nil
		ctrl.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-sigCtx.Done()
		ctrl.stop()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	fmt.Printf("Romy PipeWire Audio Bridge listening on http://%s (default Core: %s)\n", addr, defaultCoreURL)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "romy-live-dub daemon error: %v\n", err)
		os.Exit(1)
	}
}

func runPipeWireSession(ctx context.Context, cfg dubConfig, origSink string, logStdout bool, onEvent func(liveDubEvent)) error {
	if logStdout {
		fmt.Printf("🎙 Romy PipeWire Live Voice-Scrub & Dub Interceptor\n")
		fmt.Printf("   Physical speakers : %s\n", origSink)
		fmt.Printf("   Romy Core         : %s (model=%s, scrub=%v, voice=%s, chunk=%.1fs, voice=%.2fx, bg=%.2fx)\n",
			cfg.CoreURL, cfg.WhisperModel, cfg.Scrub, cfg.Voice, cfg.ChunkSec, cfg.VoiceGain, cfg.BGGain)
	}

	modID, err := runCmdTrim(
		"pactl", "load-module", "module-null-sink",
		"sink_name="+sinkName,
		"sink_properties=device.description=Romy-Live-Dub",
		"rate=48000", "channels=2",
	)
	if err != nil {
		return fmt.Errorf("create virtual PipeWire sink: %w", err)
	}

	defer func() {
		if logStdout {
			fmt.Printf("\n↻ Restoring PipeWire default output to %s…\n", origSink)
		}
		if cfg.AppFilter == "" {
			_ = exec.Command("pactl", "set-default-sink", origSink).Run()
		}
		moveMatchingSinkInputs("", sinkName, origSink)
		if modID != "" {
			_ = exec.Command("pactl", "unload-module", modID).Run()
		}
		if logStdout {
			fmt.Println("✓ PipeWire restored cleanly.")
		}
	}()

	if cfg.AppFilter == "" {
		if err := exec.Command("pactl", "set-default-sink", sinkName).Run(); err != nil {
			return fmt.Errorf("set-default-sink failed: %w", err)
		}
		moved := moveMatchingSinkInputs("", origSink, sinkName)
		if logStdout {
			fmt.Printf("   Intercepted       : default desktop output (%d active stream(s) rerouted to %s)\n", moved, sinkName)
		}
	} else {
		moved := moveMatchingSinkInputs(cfg.AppFilter, "", sinkName)
		if logStdout {
			fmt.Printf("   Intercepted app   : %q (%d active stream(s) rerouted to %s)\n", cfg.AppFilter, moved, sinkName)
		}
	}

	_, _ = http.Post(strings.TrimRight(cfg.CoreURL, "/")+"/api/v1/speech/speakers/reset", "application/json", nil)

	recCmd := exec.CommandContext(ctx, "parec",
		"-d", sinkName+".monitor",
		"--format=s16le",
		"--rate=48000",
		"--channels=2",
		"--latency-msec=60",
	)
	recOut, err := recCmd.StdoutPipe()
	if err != nil {
		return err
	}
	playCmd := exec.CommandContext(ctx, "paplay",
		"-d", origSink,
		"--raw",
		"--format=s16le",
		"--rate=48000",
		"--channels=2",
		"--stream-name=RomyLiveDubOut",
	)
	playIn, err := playCmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := recCmd.Start(); err != nil {
		return fmt.Errorf("start parec: %w", err)
	}
	if err := playCmd.Start(); err != nil {
		_ = recCmd.Process.Kill()
		return fmt.Errorf("start paplay: %w", err)
	}
	defer func() {
		_ = playIn.Close()
		_ = recCmd.Wait()
		_ = playCmd.Wait()
	}()

	if logStdout {
		fmt.Printf("▶ Live Voice-Scrub & English Dub active! Press Ctrl+C to stop and restore normal audio.\n\n")
	}

	chunkBytes := int(float64(sampleRate)*cfg.ChunkSec) * bytesPerFr
	pcmQueue := make(chan []byte, 4)
	playDone := make(chan struct{})
	go func() {
		defer close(playDone)
		var prevTail []byte
		for pcm := range pcmQueue {
			if len(prevTail) > 0 && len(pcm) >= len(prevTail) {
				crossfadeS16Stereo(prevTail, pcm[:len(prevTail)])
			}
			fadeBytes := minInt(len(pcm), (sampleRate/40)*bytesPerFr)
			if fadeBytes > 0 && len(pcm) > fadeBytes {
				_, _ = playIn.Write(pcm[:len(pcm)-fadeBytes])
				prevTail = append([]byte(nil), pcm[len(pcm)-fadeBytes:]...)
			} else {
				_, _ = playIn.Write(pcm)
				prevTail = nil
			}
		}
		if len(prevTail) > 0 {
			_, _ = playIn.Write(prevTail)
		}
	}()

	client := &http.Client{Timeout: 95 * time.Second}
	buf := make([]byte, chunkBytes)

	for ctx.Err() == nil {
		// Re-check matching app streams on each chunk in case user starts a new tab/video!
		if cfg.AppFilter != "" {
			moveMatchingSinkInputs(cfg.AppFilter, "", sinkName)
		}
		_, err := io.ReadFull(recOut, buf)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil && logStdout {
				fmt.Fprintf(os.Stderr, "capture read error: %v\n", err)
			}
			break
		}
		rawCopy := append([]byte(nil), buf...)
		wavBytes := wrapPCMAsWAV(rawCopy, sampleRate, channels)

		resp, dErr := postDubChunk(ctx, client, strings.TrimRight(cfg.CoreURL, "/")+"/api/v1/speech/dub", wavBytes, cfg)
		if dErr != nil {
			if ctx.Err() != nil {
				break
			}
			if logStdout {
				fmt.Fprintf(os.Stderr, "⚠ dub chunk error: %v\n", dErr)
			}
			if onEvent != nil {
				onEvent(liveDubEvent{Warning: dErr.Error()})
			}
			pcmQueue <- rawCopy
			continue
		}

		if !resp.Silent && resp.EnglishText != "" {
			if logStdout {
				tag := strings.ToUpper(resp.DetectedLanguage)
				if tag == "" {
					tag = "AUTO"
				}
				modeTag := "overlay"
				if resp.Scrubbed {
					modeTag = "voice-scrubbed"
				}
				shift := ""
				if resp.SpeakerChanged {
					shift = " ⇄ shifted"
				}
				fmt.Printf("[%s → EN · %s · %dms] %s (%s%s): %s\n",
					tag, modeTag, resp.DurationMS, resp.SpeakerID, resp.SpeakerVoice, shift, resp.EnglishText)
			}
			if onEvent != nil {
				onEvent(liveDubEvent{
					DetectedLanguage: resp.DetectedLanguage,
					Scrubbed:         resp.Scrubbed,
					EnglishText:      resp.EnglishText,
					SpeakerID:        resp.SpeakerID,
					SpeakerVoice:     resp.SpeakerVoice,
					SpeakerChanged:   resp.SpeakerChanged,
					DurationMS:       resp.DurationMS,
					Warning:          resp.ScrubWarning,
				})
			}
		}

		if resp.AudioWAVBase64 != "" {
			if outWAV, decErr := base64.StdEncoding.DecodeString(resp.AudioWAVBase64); decErr == nil {
				if outPCM := extractWAVPCM(outWAV); len(outPCM) > 0 {
					pcmQueue <- outPCM
					continue
				}
			}
		}
		pcmQueue <- rawCopy
	}

	close(pcmQueue)
	<-playDone
	return ctx.Err()
}

func postDubChunk(ctx context.Context, client *http.Client, endpoint string, wavBytes []byte, cfg dubConfig) (dubAPIResponse, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("audio", "live-chunk.wav")
	if err != nil {
		return dubAPIResponse{}, err
	}
	if _, err := fw.Write(wavBytes); err != nil {
		return dubAPIResponse{}, err
	}
	_ = mw.WriteField("whisper_model", cfg.WhisperModel)
	_ = mw.WriteField("task", cfg.Task)
	_ = mw.WriteField("voice", cfg.Voice)
	_ = mw.WriteField("speed", fmt.Sprintf("%.2f", cfg.Speed))
	_ = mw.WriteField("voice_gain", fmt.Sprintf("%.2f", cfg.VoiceGain))
	_ = mw.WriteField("bg_gain", fmt.Sprintf("%.2f", cfg.BGGain))
	_ = mw.WriteField("duck_gain", fmt.Sprintf("%.2f", cfg.DuckGain))
	_ = mw.WriteField("synthesize", "true")
	if cfg.Scrub {
		_ = mw.WriteField("scrub_vocals", "true")
	}
	if strings.TrimSpace(cfg.SeparatorMode) != "" {
		_ = mw.WriteField("separator_mode", strings.TrimSpace(cfg.SeparatorMode))
	}
	if strings.TrimSpace(cfg.VoiceCloneMode) != "" {
		_ = mw.WriteField("voice_clone_mode", strings.TrimSpace(cfg.VoiceCloneMode))
	}
	if cfg.Polish {
		_ = mw.WriteField("polish_dialogue", "true")
	} else {
		_ = mw.WriteField("polish_dialogue", "false")
	}
	if err := mw.Close(); err != nil {
		return dubAPIResponse{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return dubAPIResponse{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		return dubAPIResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return dubAPIResponse{}, err
	}
	var parsed dubAPIResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return dubAPIResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if resp.StatusCode >= 400 || !parsed.OK {
		return parsed, errors.New(parsed.Error)
	}
	return parsed, nil
}

func listPipeWireApps() []pipewireAppStream {
	out, err := exec.Command("pactl", "list", "sink-inputs").Output()
	if err != nil {
		return []pipewireAppStream{}
	}
	var apps []pipewireAppStream
	var cur pipewireAppStream
	flush := func() {
		if cur.ID == "" {
			return
		}
		if strings.Contains(strings.ToLower(cur.Media), "romylivedubout") {
			return
		}
		apps = append(apps, cur)
	}
	for _, ln := range strings.Split(string(out), "\n") {
		trim := strings.TrimSpace(ln)
		if strings.HasPrefix(trim, "Sink Input #") {
			flush()
			cur = pipewireAppStream{ID: strings.TrimPrefix(trim, "Sink Input #")}
		} else if strings.HasPrefix(trim, "Sink: ") {
			cur.Sink = strings.TrimPrefix(trim, "Sink: ")
		} else if strings.HasPrefix(trim, "application.name = ") {
			cur.App = strings.Trim(strings.TrimPrefix(trim, "application.name = "), `"`)
		} else if strings.HasPrefix(trim, "media.name = ") {
			cur.Media = strings.Trim(strings.TrimPrefix(trim, "media.name = "), `"`)
		}
	}
	flush()
	return apps
}

func moveMatchingSinkInputs(appFilter, fromSink, toSink string) int {
	out, err := exec.Command("pactl", "list", "sink-inputs").Output()
	if err != nil {
		return 0
	}
	filterLow := strings.ToLower(strings.TrimSpace(appFilter))
	moved := 0
	curID := ""
	curApp := ""
	curMedia := ""
	flush := func() {
		if curID == "" {
			return
		}
		if strings.Contains(strings.ToLower(curMedia), "romylivedubout") {
			return
		}
		if filterLow == "" || strings.Contains(strings.ToLower(curApp), filterLow) || strings.Contains(strings.ToLower(curMedia), filterLow) {
			if err := exec.Command("pactl", "move-sink-input", curID, toSink).Run(); err == nil {
				moved++
			}
		}
	}
	for _, ln := range strings.Split(string(out), "\n") {
		trim := strings.TrimSpace(ln)
		if strings.HasPrefix(trim, "Sink Input #") {
			flush()
			curID = strings.TrimPrefix(trim, "Sink Input #")
			curApp = ""
			curMedia = ""
		} else if strings.HasPrefix(trim, "application.name = ") {
			curApp = strings.Trim(strings.TrimPrefix(trim, "application.name = "), `"`)
		} else if strings.HasPrefix(trim, "media.name = ") {
			curMedia = strings.Trim(strings.TrimPrefix(trim, "media.name = "), `"`)
		}
	}
	flush()
	_ = fromSink
	return moved
}

func runCmdTrim(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func wrapPCMAsWAV(pcm []byte, sr, ch int) []byte {
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(36+len(pcm)))
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], uint16(ch))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sr*ch*2))
	binary.LittleEndian.PutUint16(hdr[32:34], uint16(ch*2))
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(len(pcm)))
	out := make([]byte, 44+len(pcm))
	copy(out[:44], hdr[:])
	copy(out[44:], pcm)
	return out
}

func extractWAVPCM(wav []byte) []byte {
	idx := bytes.Index(wav, []byte("data"))
	if idx < 0 || idx+8 > len(wav) {
		if len(wav) > 44 {
			return wav[44:]
		}
		return nil
	}
	return wav[idx+8:]
}

func crossfadeS16Stereo(prevTail, curHead []byte) {
	frames := len(prevTail) / bytesPerFr
	if frames <= 1 {
		return
	}
	for f := 0; f < frames; f++ {
		w := float64(f) / float64(frames-1)
		for ch := 0; ch < channels; ch++ {
			off := f*bytesPerFr + ch*2
			a := int16(binary.LittleEndian.Uint16(prevTail[off : off+2]))
			b := int16(binary.LittleEndian.Uint16(curHead[off : off+2]))
			mixed := int32(float64(a)*(1.0-w) + float64(b)*w)
			if mixed > 32767 {
				mixed = 32767
			} else if mixed < -32768 {
				mixed = -32768
			}
			binary.LittleEndian.PutUint16(curHead[off:off+2], uint16(int16(mixed)))
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
