#!/usr/bin/env python3
"""
Romy Live Speech Translator & Speaker-Aware Voice Dubbing Worker.

Reads one JSON request per line on stdin and emits one JSON response per line
on stdout, keeping faster-whisper (CUDA/CPU) and Kokoro-82M ONNX warm in memory
for low-latency (~300-600ms) real-time foreign-language audio translation with
automatic speaker voice-change detection and dynamic English voice shifting.
"""

import base64
import io
import json
import math
import os
import subprocess
import sys
import tempfile
import time
import traceback
from pathlib import Path

import numpy as np
import soundfile as sf

# Distinct, natural Kokoro-82M English voices split cleanly by pitch register so
# detected speakers receive realistic, distinct voices automatically.
FEMALE_VOICES = [
    "af_heart",
    "bf_emma",
    "af_bella",
    "af_nova",
    "af_sarah",
    "bf_isabella",
    "af_nicole",
    "af_sky",
]
MALE_VOICES = [
    "am_michael",
    "bm_george",
    "am_adam",
    "am_echo",
    "bm_lewis",
    "am_fenrir",
    "am_onyx",
    "am_eric",
]
ALL_VOICES = FEMALE_VOICES + MALE_VOICES


def extract_voice_fingerprint(samples: np.ndarray, sr: int = 16000):
    """
    Lightweight pure-numpy acoustic speaker fingerprint:
      - Pitch estimate (F0 via autocorrelation on voiced frames) -> male/female register
      - 20-band log-mel-like spectral envelope (timbre / vocal tract shape)
    Zero extra VRAM, runs in ~4ms on CPU.
    """
    if samples.size < int(sr * 0.35):
        return None, 165.0

    x = samples.astype(np.float32)
    rms = float(np.sqrt(np.mean(x * x)) + 1e-8)
    if rms < 0.004:
        return None, 165.0
    x = x / (np.max(np.abs(x)) + 1e-8)

    # Frame into 32ms windows (512 samples) with 16ms hop (256 samples).
    win = 512
    hop = 256
    n_frames = max(1, (len(x) - win) // hop)
    if n_frames > 250:
        step = max(1, n_frames // 250)
    else:
        step = 1

    hann = np.hanning(win).astype(np.float32)
    freqs = np.fft.rfftfreq(win, d=1.0 / sr)
    # 20 logarithmically spaced frequency bands from 80 Hz to 7200 Hz.
    edges = np.geomspace(80.0, 7200.0, 21)
    band_masks = [(freqs >= edges[i]) & (freqs < edges[i + 1]) for i in range(20)]

    band_acc = np.zeros(20, dtype=np.float64)
    f0_estimates = []
    voiced_frames = 0

    min_lag = int(sr / 340.0)  # 340 Hz
    max_lag = int(sr / 75.0)   # 75 Hz

    for idx in range(0, n_frames, step):
        seg = x[idx * hop : idx * hop + win]
        if seg.size < win:
            break
        energy = float(np.mean(seg * seg))
        if energy < 0.002:
            continue
        voiced_frames += 1

        spec = np.abs(np.fft.rfft(seg * hann)) + 1e-7
        log_spec = np.log(spec)
        for b_i, mask in enumerate(band_masks):
            if np.any(mask):
                band_acc[b_i] += float(np.mean(log_spec[mask]))

        # Autocorrelation pitch estimate on voiced frame.
        seg_zm = seg - np.mean(seg)
        ac = np.correlate(seg_zm, seg_zm, mode="full")[win - 1 :]
        if ac[0] > 1e-6 and max_lag < len(ac):
            sub = ac[min_lag:max_lag]
            peak_i = int(np.argmax(sub))
            if sub[peak_i] > 0.35 * ac[0]:
                f0 = float(sr) / float(min_lag + peak_i)
                if 75.0 <= f0 <= 340.0:
                    f0_estimates.append(f0)

    if voiced_frames == 0:
        return None, 165.0

    vec = band_acc / float(voiced_frames)
    # Mean-normalize timbre vector so channel gain doesn't shift speaker ID.
    vec = vec - np.mean(vec)
    norm = float(np.linalg.norm(vec)) + 1e-8
    vec = vec / norm

    median_f0 = float(np.median(f0_estimates)) if f0_estimates else 165.0
    # Append normalized pitch feature for joint timbre + register matching.
    pitch_feat = (median_f0 - 165.0) / 80.0
    full_vec = np.concatenate([vec, np.array([pitch_feat * 0.55], dtype=np.float64)])
    full_vec = full_vec / (float(np.linalg.norm(full_vec)) + 1e-8)
    return full_vec, median_f0


class SpeakerTracker:
    """
    Online unsupervised speaker tracker that detects voice changes across
    utterances and assigns each distinct speaker a consistent Kokoro voice.
    """

    def __init__(self, similarity_threshold: float = 0.80, max_speakers: int = 8):
        self.threshold = similarity_threshold
        self.max_speakers = max_speakers
        self.reset()

    def reset(self):
        self.speakers = []  # list of dicts: {id, centroid, count, f0, voice}
        self.last_speaker_id = None
        self.female_idx = 0
        self.male_idx = 0

    def assign(self, samples: np.ndarray, sr: int = 16000, forced_voice: str = ""):
        vec, f0 = extract_voice_fingerprint(samples, sr)
        if forced_voice and forced_voice != "auto":
            return "Speaker 1", forced_voice, False, round(f0, 1)

        if vec is None:
            if self.speakers:
                sp = self.speakers[-1]
                return sp["id"], sp["voice"], False, round(f0, 1)
            return "Speaker 1", FEMALE_VOICES[0], False, round(f0, 1)

        best_idx = -1
        best_sim = -1.0
        for i, sp in enumerate(self.speakers):
            sim = float(np.dot(vec, sp["centroid"]))
            # Penalize matching across a big pitch gap (male vs female voice).
            if abs(f0 - sp["f0"]) > 55.0:
                sim -= 0.14
            if sim > best_sim:
                best_sim = sim
                best_idx = i

        if best_idx >= 0 and best_sim >= self.threshold:
            sp = self.speakers[best_idx]
            # Exponential moving average update of speaker centroid.
            alpha = 0.22
            updated = (1.0 - alpha) * sp["centroid"] + alpha * vec
            sp["centroid"] = updated / (float(np.linalg.norm(updated)) + 1e-8)
            sp["f0"] = (1.0 - alpha) * sp["f0"] + alpha * f0
            sp["count"] += 1
            changed = (self.last_speaker_id is not None) and (self.last_speaker_id != sp["id"])
            self.last_speaker_id = sp["id"]
            return sp["id"], sp["voice"], changed, round(f0, 1)

        # New speaker detected!
        if len(self.speakers) >= self.max_speakers and best_idx >= 0:
            sp = self.speakers[best_idx]
            changed = (self.last_speaker_id is not None) and (self.last_speaker_id != sp["id"])
            self.last_speaker_id = sp["id"]
            return sp["id"], sp["voice"], changed, round(f0, 1)

        sp_num = len(self.speakers) + 1
        sp_id = f"Speaker {sp_num}"
        if f0 >= 168.0:
            voice = FEMALE_VOICES[self.female_idx % len(FEMALE_VOICES)]
            self.female_idx += 1
        else:
            voice = MALE_VOICES[self.male_idx % len(MALE_VOICES)]
            self.male_idx += 1

        self.speakers.append({
            "id": sp_id,
            "centroid": vec,
            "count": 1,
            "f0": f0,
            "voice": voice,
        })
        changed = self.last_speaker_id is not None
        self.last_speaker_id = sp_id
        return sp_id, voice, changed, round(f0, 1)


def decode_audio_to_16k_mono(raw_bytes: bytes, ext_hint: str = ".wav") -> np.ndarray:
    """Decode WAV/WebM/MP3/OGG/MP4/MKV bytes to float32 mono 16kHz numpy array."""
    # Fast path for direct WAV/FLAC/OGG via soundfile.
    try:
        data, sr = sf.read(io.BytesIO(raw_bytes), dtype="float32", always_2d=False)
        if data.ndim == 2:
            data = np.mean(data, axis=1)
        if sr == 16000:
            return data.astype(np.float32)
    except Exception:
        pass

    # Universal ffmpeg fallback for WebM/Opus/MP4/MKV/MP3/resampling.
    suffix = ext_hint if ext_hint.startswith(".") else ".bin"
    with tempfile.NamedTemporaryFile(suffix=suffix, delete=False) as tf:
        tf.write(raw_bytes)
        in_path = tf.name
    try:
        proc = subprocess.run(
            [
                "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
                "-i", in_path,
                "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=60,
        )
        if proc.returncode != 0 or not proc.stdout:
            raise RuntimeError(f"ffmpeg decode failed: {proc.stderr.decode(errors='ignore').strip()}")
        return np.frombuffer(proc.stdout, dtype=np.float32).copy()
    finally:
        try:
            os.unlink(in_path)
        except OSError:
            pass


class SpeechWorker:
    def __init__(self, models_dir: str):
        self.models_dir = Path(models_dir)
        self.whisper_model = None
        self.whisper_name = ""
        self.whisper_device = "cpu"
        self.kokoro = None
        self.tracker = SpeakerTracker()

    def ensure_whisper(self, model_name: str = "small", force_cpu: bool = False):
        model_name = (model_name or "small").strip()
        if self.whisper_model is not None and self.whisper_name == model_name and (not force_cpu or self.whisper_device == "cpu"):
            return
        from faster_whisper import WhisperModel

        dl_root = str(self.models_dir / "whisper")
        os.makedirs(dl_root, exist_ok=True)
        # Prefer CUDA INT8 (fits ~1.2-2.0 GiB on RTX 4060, ultra fast), fall back cleanly to CPU INT8.
        if not force_cpu:
            try:
                self.whisper_model = WhisperModel(
                    model_name,
                    device="cuda",
                    compute_type="int8_float16",
                    download_root=dl_root,
                )
                self.whisper_device = "cuda"
                self.whisper_name = model_name
                return
            except Exception:
                pass
        self.whisper_model = WhisperModel(
            model_name,
            device="cpu",
            compute_type="int8",
            download_root=dl_root,
        )
        self.whisper_device = "cpu"
        self.whisper_name = model_name

    def ensure_kokoro(self):
        if self.kokoro is not None:
            return
        from kokoro_onnx import Kokoro

        onnx_candidates = [
            self.models_dir / "kokoro-v1.0.int8.onnx",
            self.models_dir / "kokoro-v1.0.onnx",
        ]
        onnx_path = next((p for p in onnx_candidates if p.exists() and p.stat().st_size > 1_000_000), None)
        voices_path = self.models_dir / "voices-v1.0.bin"
        if onnx_path is None or not voices_path.exists():
            raise RuntimeError(
                f"Kokoro ONNX files missing in {self.models_dir}; run Speech Engine Install first"
            )
        self.kokoro = Kokoro(str(onnx_path), str(voices_path))

    def synthesize_wav(self, text: str, voice: str = "af_heart", speed: float = 1.05):
        text = (text or "").strip()
        if not text:
            return b"", 24000
        self.ensure_kokoro()
        if voice not in ALL_VOICES:
            voice = "af_heart"
        speed = max(0.75, min(1.45, float(speed or 1.05)))
        samples, sr = self.kokoro.create(text, voice=voice, speed=speed, lang="en-us")
        buf = io.BytesIO()
        sf.write(buf, samples, sr, format="WAV", subtype="PCM_16")
        return buf.getvalue(), sr

    def handle_dub(self, req: dict) -> dict:
        t0 = time.perf_counter()
        raw = base64.b64decode(req.get("audio_base64", ""))
        if not raw:
            return {"ok": False, "error": "audio_base64 is empty"}
        ext = req.get("ext", ".wav") or ".wav"
        model_name = req.get("whisper_model", "small") or "small"
        task = req.get("task", "translate") or "translate"  # "translate" (-> English) or "transcribe"
        source_lang = (req.get("source_language", "") or "").strip() or None
        voice_mode = (req.get("voice", "auto") or "auto").strip()
        speed = float(req.get("speed", 1.08) or 1.08)
        do_tts = bool(req.get("synthesize", True))

        samples = decode_audio_to_16k_mono(raw, ext)
        audio_sec = float(len(samples)) / 16000.0
        if audio_sec < 0.25 or float(np.sqrt(np.mean(samples * samples)) + 1e-8) < 0.003:
            return {
                "ok": True,
                "silent": True,
                "audio_seconds": round(audio_sec, 2),
                "duration_ms": int((time.perf_counter() - t0) * 1000),
                "segments": [],
            }

        self.ensure_whisper(model_name)
        try:
            seg_iter, info = self.whisper_model.transcribe(
                samples,
                task=task,
                language=source_lang,
                beam_size=2,
                vad_filter=True,
                vad_parameters={"min_silence_duration_ms": 350},
            )
            raw_segs = list(seg_iter)
        except Exception as cuda_err:
            err_low = str(cuda_err).lower()
            if self.whisper_device == "cuda" and ("cublas" in err_low or "cudnn" in err_low or "cuda" in err_low or "libcuda" in err_low):
                # Runtime CUDA library missing (e.g. libcublas.so.12) — seamlessly fall back to fast multi-core CPU INT8!
                self.ensure_whisper(model_name, force_cpu=True)
                seg_iter, info = self.whisper_model.transcribe(
                    samples,
                    task=task,
                    language=source_lang,
                    beam_size=2,
                    vad_filter=True,
                    vad_parameters={"min_silence_duration_ms": 350},
                )
                raw_segs = list(seg_iter)
            else:
                raise
        detected_lang = getattr(info, "language", "") or ""
        lang_prob = round(float(getattr(info, "language_probability", 0.0) or 0.0), 3)

        out_segments = []
        combined_texts = []
        combined_audio = []
        tts_sr = 24000
        last_sp = ""
        last_voice = ""
        any_changed = False

        for seg in raw_segs:
            txt = (seg.text or "").strip()
            if not txt:
                continue
            s_idx = max(0, int(seg.start * 16000))
            e_idx = min(len(samples), int(seg.end * 16000))
            seg_wave = samples[s_idx:e_idx] if e_idx > s_idx + 1600 else samples
            sp_id, sp_voice, changed, f0 = self.tracker.assign(seg_wave, 16000, voice_mode)
            if changed:
                any_changed = True
            last_sp = sp_id
            last_voice = sp_voice
            combined_texts.append(txt)
            seg_entry = {
                "start": round(float(seg.start), 2),
                "end": round(float(seg.end), 2),
                "text": txt,
                "speaker_id": sp_id,
                "voice": sp_voice,
                "speaker_changed": changed,
                "pitch_hz": f0,
            }
            if do_tts:
                try:
                    self.ensure_kokoro()
                    tts_samples, tts_sr = self.kokoro.create(txt, voice=sp_voice, speed=speed, lang="en-us")
                    if len(combined_audio) > 0:
                        combined_audio.append(np.zeros(int(tts_sr * 0.14), dtype=np.float32))
                    combined_audio.append(tts_samples.astype(np.float32))
                except Exception as tts_err:
                    seg_entry["tts_error"] = str(tts_err)
            out_segments.append(seg_entry)

        wav_b64 = ""
        if do_tts and combined_audio:
            merged = np.concatenate(combined_audio)
            buf = io.BytesIO()
            sf.write(buf, merged, tts_sr, format="WAV", subtype="PCM_16")
            wav_b64 = base64.b64encode(buf.getvalue()).decode("ascii")

        return {
            "ok": True,
            "silent": len(out_segments) == 0,
            "detected_language": detected_lang,
            "language_probability": lang_prob,
            "english_text": " ".join(combined_texts).strip(),
            "speaker_id": last_sp,
            "speaker_voice": last_voice,
            "speaker_changed": any_changed,
            "active_speakers": len(self.tracker.speakers),
            "whisper_model": self.whisper_name,
            "whisper_device": self.whisper_device,
            "audio_seconds": round(audio_sec, 2),
            "duration_ms": int((time.perf_counter() - t0) * 1000),
            "audio_wav_base64": wav_b64,
            "segments": out_segments,
        }

    def handle(self, req: dict) -> dict:
        action = (req.get("action") or "").strip().lower()
        if action == "ping":
            return {"ok": True, "voices": ALL_VOICES, "active_speakers": len(self.tracker.speakers)}
        if action == "reset_speakers":
            self.tracker.reset()
            return {"ok": True, "active_speakers": 0}
        if action == "synthesize":
            t0 = time.perf_counter()
            wav, sr = self.synthesize_wav(
                req.get("text", ""),
                req.get("voice", "af_heart"),
                float(req.get("speed", 1.05) or 1.05),
            )
            return {
                "ok": True,
                "sample_rate": sr,
                "duration_ms": int((time.perf_counter() - t0) * 1000),
                "audio_wav_base64": base64.b64encode(wav).decode("ascii") if wav else "",
            }
        if action == "dub":
            return self.handle_dub(req)
        return {"ok": False, "error": f"unknown speech worker action {action!r}"}


def main():
    models_dir = sys.argv[1] if len(sys.argv) > 1 else "/tmp/romy-speech-models"
    worker = SpeechWorker(models_dir)
    # Signal readiness immediately.
    sys.stdout.write(json.dumps({"ok": True, "ready": True, "voices": ALL_VOICES}) + "\n")
    sys.stdout.flush()

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
            resp = worker.handle(req)
        except Exception as exc:
            resp = {"ok": False, "error": str(exc), "trace": traceback.format_exc(limit=3)}
        sys.stdout.write(json.dumps(resp) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
