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
	"syscall"
	"time"
)

const (
	sampleRate = 48000
	channels   = 2
	bytesPerFr = channels * 2 // s16le stereo = 4 bytes/frame
	sinkName   = "romy_live_dub"
)

type dubAPIResponse struct {
	OK               bool   `json:"ok"`
	Silent           bool   `json:"silent"`
	Scrubbed         bool   `json:"scrubbed"`
	ScrubWarning     string `json:"scrub_warning"`
	DetectedLanguage string `json:"detected_language"`
	EnglishText      string `json:"english_text"`
	SpeakerID        string `json:"speaker_id"`
	SpeakerVoice     string `json:"speaker_voice"`
	SpeakerChanged   bool   `json:"speaker_changed"`
	DurationMS       int64  `json:"duration_ms"`
	AudioWAVBase64   string `json:"audio_wav_base64"`
	Error            string `json:"error"`
}

func main() {
	coreURL := flag.String("core", "http://127.0.0.1:8092", "Romy Core base URL")
	whisperModel := flag.String("model", "small", "Whisper model (small, medium, large-v3-turbo)")
	task := flag.String("task", "translate", "translate (-> English) or transcribe")
	voice := flag.String("voice", "auto", "Kokoro voice or 'auto' for speaker-change shifting")
	speed := flag.Float64("speed", 1.12, "English dub playback speed")
	chunkSec := flag.Float64("chunk-sec", 4.0, "Rolling capture chunk duration in seconds (3.0 - 6.0)")
	scrub := flag.Bool("scrub", true, "Scrub original voices (keep music & SFX) and overlay English replacement voices")
	appFilter := flag.String("app", "", "Optional app filter (e.g. firefox, mpv, vlc); empty intercepts default desktop output")
	flag.Parse()

	if *chunkSec < 2.0 {
		*chunkSec = 2.0
	}
	if *chunkSec > 8.0 {
		*chunkSec = 8.0
	}

	for _, bin := range []string{"pactl", "parec", "paplay"} {
		if _, err := exec.LookPath(bin); err != nil {
			fmt.Fprintf(os.Stderr, "romy-live-dub: required PipeWire/PulseAudio tool %q not found in PATH\n", bin)
			os.Exit(1)
		}
	}

	origSink, err := runCmdTrim("pactl", "get-default-sink")
	if err != nil || origSink == "" {
		fmt.Fprintf(os.Stderr, "romy-live-dub: could not detect default PipeWire sink: %v\n", err)
		os.Exit(1)
	}
	if origSink == sinkName {
		fmt.Fprintf(os.Stderr, "romy-live-dub: default sink is already %q — switch back to your physical speakers first\n", sinkName)
		os.Exit(1)
	}

	fmt.Printf("🎙 Romy PipeWire Live Voice-Scrub & Dub Interceptor\n")
	fmt.Printf("   Physical speakers : %s\n", origSink)
	fmt.Printf("   Romy Core         : %s (model=%s, scrub=%v, voice=%s, chunk=%.1fs)\n", *coreURL, *whisperModel, *scrub, *voice, *chunkSec)

	// 1. Create virtual PipeWire null sink so intercepted apps stay silent on real speakers.
	modID, err := runCmdTrim(
		"pactl", "load-module", "module-null-sink",
		"sink_name="+sinkName,
		"sink_properties=device.description=Romy-Live-Dub",
		"rate=48000", "channels=2",
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "romy-live-dub: failed to create virtual PipeWire sink: %v\n", err)
		os.Exit(1)
	}

	// Guaranteed clean restore of PipeWire audio routing on exit / Ctrl+C!
	cleanup := func() {
		fmt.Printf("\n↻ Restoring PipeWire default output to %s…\n", origSink)
		if *appFilter == "" {
			_ = exec.Command("pactl", "set-default-sink", origSink).Run()
		}
		moveMatchingSinkInputs("", sinkName, origSink)
		if modID != "" {
			_ = exec.Command("pactl", "unload-module", modID).Run()
		}
		fmt.Println("✓ PipeWire restored cleanly.")
	}
	defer cleanup()

	// 2. Route target audio into romy_live_dub so original foreign voices are silenced on speakers.
	if *appFilter == "" {
		if err := exec.Command("pactl", "set-default-sink", sinkName).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "romy-live-dub: set-default-sink failed: %v\n", err)
			return
		}
		moved := moveMatchingSinkInputs("", origSink, sinkName)
		fmt.Printf("   Intercepted       : default desktop output (%d active stream(s) rerouted to %s)\n", moved, sinkName)
	} else {
		moved := moveMatchingSinkInputs(*appFilter, "", sinkName)
		fmt.Printf("   Intercepted app   : %q (%d active stream(s) rerouted to %s)\n", *appFilter, moved, sinkName)
		if moved == 0 {
			fmt.Printf("   Tip: start playing audio in %s or pick 'Romy-Live-Dub' in your sound mixer!\n", *appFilter)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Reset speaker tracker for this new live stream.
	_, _ = http.Post(strings.TrimRight(*coreURL, "/")+"/api/v1/speech/speakers/reset", "application/json", nil)

	// 3. Start parec (capture from virtual null sink monitor) and paplay (output to real speakers).
	recCmd := exec.CommandContext(ctx, "parec",
		"-d", sinkName+".monitor",
		"--format=s16le",
		"--rate=48000",
		"--channels=2",
		"--latency-msec=60",
	)
	recOut, err := recCmd.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "parec pipe: %v\n", err)
		return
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
		fmt.Fprintf(os.Stderr, "paplay pipe: %v\n", err)
		return
	}
	if err := recCmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start parec: %v\n", err)
		return
	}
	if err := playCmd.Start(); err != nil {
		_ = recCmd.Process.Kill()
		fmt.Fprintf(os.Stderr, "start paplay: %v\n", err)
		return
	}
	defer func() {
		_ = playIn.Close()
		_ = recCmd.Wait()
		_ = playCmd.Wait()
	}()

	fmt.Printf("▶ Live Voice-Scrub & English Dub active! Press Ctrl+C to stop and restore normal audio.\n\n")

	chunkBytes := int(float64(sampleRate)*(*chunkSec)) * bytesPerFr
	pcmQueue := make(chan []byte, 4)

	// Playback writer goroutine keeps paplay fed smoothly.
	playDone := make(chan struct{})
	go func() {
		defer close(playDone)
		var prevTail []byte
		for pcm := range pcmQueue {
			if len(prevTail) > 0 && len(pcm) >= len(prevTail) {
				crossfadeS16Stereo(prevTail, pcm[:len(prevTail)])
			}
			fadeBytes := minInt(len(pcm), (sampleRate/40)*bytesPerFr) // 25ms smooth seam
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

	client := &http.Client{Timeout: 60 * time.Second}
	buf := make([]byte, chunkBytes)

	for ctx.Err() == nil {
		_, err := io.ReadFull(recOut, buf)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				fmt.Fprintf(os.Stderr, "capture read error: %v\n", err)
			}
			break
		}
		rawCopy := append([]byte(nil), buf...)
		wavBytes := wrapPCMAsWAV(rawCopy, sampleRate, channels)

		resp, dErr := postDubChunk(ctx, client, strings.TrimRight(*coreURL, "/")+"/api/v1/speech/dub", wavBytes, *whisperModel, *task, *voice, *speed, *scrub)
		if dErr != nil {
			if ctx.Err() != nil {
				break
			}
			fmt.Fprintf(os.Stderr, "⚠ dub chunk error: %v\n", dErr)
			// Fail-safe: pass raw audio through so playback never hangs silently.
			pcmQueue <- rawCopy
			continue
		}

		if resp.ScrubWarning != "" {
			fmt.Fprintf(os.Stderr, "⚠ %s\n", resp.ScrubWarning)
		}
		if !resp.Silent && resp.EnglishText != "" {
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
}

func postDubChunk(ctx context.Context, client *http.Client, endpoint string, wavBytes []byte, model, task, voice string, speed float64, scrub bool) (dubAPIResponse, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("audio", "live-chunk.wav")
	if err != nil {
		return dubAPIResponse{}, err
	}
	if _, err := fw.Write(wavBytes); err != nil {
		return dubAPIResponse{}, err
	}
	_ = mw.WriteField("whisper_model", model)
	_ = mw.WriteField("task", task)
	_ = mw.WriteField("voice", voice)
	_ = mw.WriteField("speed", fmt.Sprintf("%.2f", speed))
	_ = mw.WriteField("synthesize", "true")
	if scrub {
		_ = mw.WriteField("scrub_vocals", "true")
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
		// Never reroute our own output stream (prevents feedback loop!).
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
	binary.LittleEndian.PutUint16(hdr[20:22], 1) // PCM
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
	// Locate the "data" chunk cleanly in case soundfile wrote extra subchunks.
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
