package speech

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeCinemaConfig(t *testing.T) {
	cfg := normalizeCinemaConfig(CinemaConfig{
		SourceType:      "URL",
		ChunkSec:        2.0,
		BufferTargetSec: 200.0,
	})
	if cfg.SourceType != "url" {
		t.Fatalf("expected source_type url, got %q", cfg.SourceType)
	}
	if cfg.ChunkSec != 5.0 {
		t.Fatalf("expected chunk_sec clamped to 5.0, got %.2f", cfg.ChunkSec)
	}
	if cfg.BufferTargetSec != 90.0 {
		t.Fatalf("expected buffer_target_sec clamped to 90.0, got %.2f", cfg.BufferTargetSec)
	}
	if cfg.ScrubVocals == nil || !*cfg.ScrubVocals {
		t.Fatalf("expected scrub_vocals default true")
	}
	if cfg.PolishDialogue == nil || !*cfg.PolishDialogue {
		t.Fatalf("expected polish_dialogue default true")
	}
	if cfg.IsoSync == nil || !*cfg.IsoSync {
		t.Fatalf("expected iso_sync default true")
	}
	if cfg.LipSyncMode != "off" {
		t.Fatalf("expected lip_sync_mode default off, got %q", cfg.LipSyncMode)
	}
	if cfg.ActiveSpeakerOnly == nil || !*cfg.ActiveSpeakerOnly {
		t.Fatalf("expected active_speaker_only default true")
	}
	if normalizeCinemaConfig(CinemaConfig{LipSyncMode: "Wav2Lip-GAN"}).LipSyncMode != "wav2lip_gan" {
		t.Fatalf("expected wav2lip_gan normalization")
	}
	if normalizeCinemaConfig(CinemaConfig{LipSyncMode: "MuseTalk-1.5"}).LipSyncMode != "musetalk" {
		t.Fatalf("expected musetalk normalization")
	}
}

func TestCinemaHelpers(t *testing.T) {
	if !isDirectMediaURL("https://example.com/movie.mp4?token=abc") {
		t.Fatalf("expected direct mp4 URL to match")
	}
	if !isDirectMediaURL("https://cdn.example.com/live/stream.m3u8") {
		t.Fatalf("expected m3u8 URL to match")
	}
	if isDirectMediaURL("https://www.youtube.com/watch?v=dQw4w9WgXcQ") {
		t.Fatalf("expected YouTube watch URL not to be treated as direct media file")
	}
	got := sanitizeCinemaFilename("Amélie (2001) [1080p].mkv")
	if got == "" || strings.ContainsAny(got, " /()[]") {
		t.Fatalf("unexpected sanitized filename %q", got)
	}
}

func TestCinemaCaptureLifecycleAndValidation(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(filepath.Join(tmp, "runtimes"), filepath.Join(tmp, "models"))
	defer func() { _ = mgr.Close() }()

	if _, err := mgr.StartCinema(CinemaConfig{SourceType: "url", Source: "ftp://bad"}); err == nil {
		t.Fatalf("expected error for non-http URL")
	}
	if _, err := mgr.StartCinema(CinemaConfig{SourceType: "file", Source: filepath.Join(tmp, "missing.mp4")}); err == nil {
		t.Fatalf("expected error for missing file")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}

	snap, err := mgr.StartCinema(CinemaConfig{
		SourceType:      "capture",
		Title:           "Test Capture",
		BufferTargetSec: 12,
		ChunkSec:        8,
	})
	if err != nil {
		t.Fatalf("StartCinema capture failed: %v", err)
	}
	if snap.ID == "" || snap.State != "buffering" || snap.SourceType != "capture" {
		t.Fatalf("unexpected initial capture snapshot: %+v", snap)
	}

	m3u, err := mgr.BuildCinemaM3U(snap.ID, "http://127.0.0.1:8092")
	if err != nil || !strings.HasPrefix(m3u, "#EXTM3U") {
		t.Fatalf("unexpected m3u playlist: err=%v body=%q", err, m3u)
	}

	if _, err := mgr.FinishCinemaIngest(snap.ID); err != nil {
		t.Fatalf("FinishCinemaIngest failed: %v", err)
	}
	if err := mgr.StopCinema(snap.ID, true); err != nil {
		t.Fatalf("StopCinema failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.cinemaCacheRoot(), snap.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected session cache dir to be cleaned up")
	}
}

func TestProbeMediaDurationWithFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	out := filepath.Join(t.TempDir(), "tiny.mp4")
	cmd := exec.Command("ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=160x90:d=1.2",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo",
		"-t", "1.2", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", out,
	)
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create tiny mp4 failed: %v (%s)", err, string(raw))
	}
	dur := probeMediaDuration(context.Background(), out)
	if dur < 0.9 || dur > 1.6 {
		t.Fatalf("expected duration ~1.2s, got %.3f", dur)
	}
}

func TestTaggedSyntheticVoiceMakerAndTwoPassReadiness(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir, dir)

	saved, err := mgr.SaveCustomVoice(CustomVoice{
		Name:           "Clara-7F3A",
		Recipe:         []VoiceBlendPart{{Voice: "af_heart", Weight: 0.6}, {Voice: "af_sky", Weight: 0.4}},
		PitchSemitones: 0.4,
		Speed:          1.05,
		Gender:         "Female",
		AgeGroup:       "Young",
		Timbre:         "Bright",
		Origin:         "auto_cast",
		SourceTitle:    "Foreign Film",
		Tags:           []string{"lead"},
	})
	if err != nil {
		t.Fatalf("SaveCustomVoice failed: %v", err)
	}
	if !saved.SyntheticOnly || saved.Gender != "female" || saved.AgeGroup != "young" || saved.Timbre != "bright" {
		t.Fatalf("expected normalized synthetic tagged voice, got %+v", saved)
	}
	hasTag := func(want string) bool {
		for _, tg := range saved.Tags {
			if tg == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"female", "young", "bright", "synthetic", "lead"} {
		if !hasTag(want) {
			t.Fatalf("expected tag %q in %+v", want, saved.Tags)
		}
	}

	// Verify PreProcessFull never marks session ready_to_play until state == "completed"
	pre := true
	sess := &cinemaSession{
		id:               "cin-pretest",
		cfg:              CinemaConfig{SourceType: "file", PreProcessFull: &pre, BufferTargetSec: 12},
		state:            "rendering",
		castPhase:        "rendering",
		totalDurationSec: 100,
		bufferedSec:      60,
		segments:         []CinemaSegment{{Index: 0, DurationSec: 10}},
		cast:             []CastMember{{SpeakerID: "Speaker 1", VoiceID: "custom:old", VoiceName: "Old", Centroid: []float64{0.5, 0.5}}},
	}
	snap := mgr.snapshotCinema(sess)
	if snap.ReadyToPlay {
		t.Fatalf("PreProcessFull session must NOT be ready_to_play while still rendering")
	}
	if len(snap.Cast) != 1 || len(snap.Cast[0].Centroid) != 0 {
		t.Fatalf("expected snapshot cast without heavy centroid vector, got %+v", snap.Cast)
	}

	// Apply Voice Maker override for Speaker 1
	applyCastVoiceOverrides(sess.cast, map[string]string{"Speaker 1": saved.ID}, mgr.ListCustomVoices())
	if sess.cast[0].VoiceID != saved.ID || sess.cast[0].VoiceName != "Clara-7F3A" || sess.cast[0].AgeGroup != "young" {
		t.Fatalf("voice override did not update cast member cleanly: %+v", sess.cast[0])
	}

	sess.state = "completed"
	sess.castPhase = "completed"
	snapDone := mgr.snapshotCinema(sess)
	if !snapDone.ReadyToPlay || snapDone.RenderPct != 100 {
		t.Fatalf("expected completed PreProcessFull session ready_to_play=true render_pct=100, got %+v", snapDone)
	}
}
