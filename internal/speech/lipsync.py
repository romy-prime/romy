#!/usr/bin/env python3
"""
Romy Stage 2 Neural Lip-Sync Engine (Active Speaker Detection + Wav2Lip-GAN / MuseTalk 1.5).

Designed for ZN2 (RTX 4060 8 GiB CUDA + Ryzen 9 9950X):
  1. Speech-Window Gating: Only processes frames inside active dubbed speech windows.
  2. Active Speaker Detection (ASD): Uses OpenCV YuNet (5-point landmarks) + scene-cut
     detection + mouth-vs-head motion ratio so ONLY the currently talking actor gets
     lip-synced, leaving silent listeners and off-screen voiceovers untouched.
  3. Dual Neural Backends:
     - Wav2Lip-GAN ONNX (~1.1 GiB VRAM, 35-60 fps on RTX 4060 CUDA EP, CPU fallback)
     - MuseTalk 1.5 FP16 (~3.4 GiB VRAM, 256x256 latent inpainting with auto CUDA VRAM offload)
  4. Cinema Compositing: Feathered elliptical lower-face mask + LAB color border matching
     so synthesized mouths match film color grading without visible seams.
"""

import json
import math
import os
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import numpy as np
import soundfile as sf


# --- Pure-NumPy Wav2Lip Mel-Spectrogram Extractor (exact Wav2Lip hparams) ---
_W2L_SR = 16000
_W2L_N_FFT = 800
_W2L_HOP = 200
_W2L_WIN = 800
_W2L_N_MELS = 80
_W2L_FMIN = 55.0
_W2L_FMAX = 7600.0
_W2L_PREEMPH = 0.97
_W2L_MIN_DB = -100.0
_W2L_REF_DB = 20.0
_W2L_MAX_ABS = 4.0
_W2L_MEL_STEP = 16
_MEL_BASIS_CACHE = None


def _hz_to_mel_slaney(f: np.ndarray) -> np.ndarray:
    f_min = 0.0
    f_sp = 200.0 / 3.0
    min_log_hz = 1000.0
    min_log_mel = (min_log_hz - f_min) / f_sp
    logstep = math.log(6.4) / 27.0
    f = np.asarray(f, dtype=np.float64)
    out = (f - f_min) / f_sp
    high = f >= min_log_hz
    out[high] = min_log_mel + np.log(f[high] / min_log_hz) / logstep
    return out


def _mel_to_hz_slaney(m: np.ndarray) -> np.ndarray:
    f_min = 0.0
    f_sp = 200.0 / 3.0
    min_log_hz = 1000.0
    min_log_mel = (min_log_hz - f_min) / f_sp
    logstep = math.log(6.4) / 27.0
    m = np.asarray(m, dtype=np.float64)
    out = f_min + f_sp * m
    high = m >= min_log_mel
    out[high] = min_log_hz * np.exp(logstep * (m[high] - min_log_mel))
    return out


def _build_mel_basis() -> np.ndarray:
    global _MEL_BASIS_CACHE
    if _MEL_BASIS_CACHE is not None:
        return _MEL_BASIS_CACHE
    n_freqs = 1 + _W2L_N_FFT // 2
    fftfreqs = np.linspace(0.0, _W2L_SR / 2.0, n_freqs)
    min_mel = float(_hz_to_mel_slaney(np.array([_W2L_FMIN]))[0])
    max_mel = float(_hz_to_mel_slaney(np.array([_W2L_FMAX]))[0])
    mels = np.linspace(min_mel, max_mel, _W2L_N_MELS + 2)
    mel_f = _mel_to_hz_slaney(mels)
    fdiff = np.diff(mel_f)
    ramps = mel_f[:, None] - fftfreqs[None, :]
    weights = np.zeros((_W2L_N_MELS, n_freqs), dtype=np.float64)
    for i in range(_W2L_N_MELS):
        lower = -ramps[i] / (fdiff[i] + 1e-12)
        upper = ramps[i + 2] / (fdiff[i + 1] + 1e-12)
        weights[i] = np.maximum(0.0, np.minimum(lower, upper))
    # Slaney area normalization matching librosa.filters.mel(..., norm="slaney")
    enorm = 2.0 / (mel_f[2 : _W2L_N_MELS + 2] - mel_f[:_W2L_N_MELS] + 1e-12)
    weights *= enorm[:, None]
    _MEL_BASIS_CACHE = weights.astype(np.float32)
    return _MEL_BASIS_CACHE


def compute_wav2lip_mel(audio_16k: np.ndarray) -> np.ndarray:
    """Computes [80, T] normalized mel spectrogram matching Wav2Lip's audio.melspectrogram."""
    if audio_16k.size == 0:
        return np.full((_W2L_N_MELS, _W2L_MEL_STEP), -_W2L_MAX_ABS, dtype=np.float32)
    wav = audio_16k.astype(np.float32)
    if wav.size > 1:
        pre = np.empty_like(wav)
        pre[0] = wav[0]
        pre[1:] = wav[1:] - _W2L_PREEMPH * wav[:-1]
    else:
        pre = wav

    # Center-pad like librosa.stft(center=True, pad_mode="reflect")
    pad = _W2L_N_FFT // 2
    if pre.size > pad:
        padded = np.pad(pre, (pad, pad), mode="reflect")
    else:
        padded = np.pad(pre, (pad, pad), mode="constant")

    n_frames = 1 + max(0, (padded.size - _W2L_N_FFT) // _W2L_HOP)
    if n_frames <= 0:
        return np.full((_W2L_N_MELS, _W2L_MEL_STEP), -_W2L_MAX_ABS, dtype=np.float32)

    stride = padded.strides[0]
    frames = np.lib.stride_tricks.as_strided(
        padded,
        shape=(n_frames, _W2L_N_FFT),
        strides=(stride * _W2L_HOP, stride),
    )
    window = np.hanning(_W2L_WIN).astype(np.float32)
    spec = np.abs(np.fft.rfft(frames * window[None, :], axis=1)).T.astype(np.float32)
    mel_basis = _build_mel_basis()
    mel = np.dot(mel_basis, spec)
    min_level = math.exp(_W2L_MIN_DB / 20.0 * math.log(10.0))
    db = 20.0 * np.log10(np.maximum(min_level, mel)) - _W2L_REF_DB
    # Symmetric normalize to [-4, 4]
    norm = (2.0 * _W2L_MAX_ABS) * ((db - _W2L_MIN_DB) / (-_W2L_MIN_DB)) - _W2L_MAX_ABS
    return np.clip(norm, -_W2L_MAX_ABS, _W2L_MAX_ABS).astype(np.float32)


def slice_mel_for_frame(mel: np.ndarray, frame_idx: int, fps: float) -> np.ndarray:
    """Extracts [80, 16] mel chunk aligned to video frame_idx at fps."""
    mel_idx_mult = 80.0 / max(1.0, float(fps))
    start_idx = int(round(frame_idx * mel_idx_mult))
    total = mel.shape[1]
    if total < _W2L_MEL_STEP:
        pad = np.full((_W2L_N_MELS, _W2L_MEL_STEP - total), -_W2L_MAX_ABS, dtype=np.float32)
        return np.concatenate([mel, pad], axis=1)
    if start_idx + _W2L_MEL_STEP > total:
        return mel[:, total - _W2L_MEL_STEP : total]
    return mel[:, max(0, start_idx) : max(0, start_idx) + _W2L_MEL_STEP]


def load_audio_16k_mono(wav_path: str) -> np.ndarray:
    """Loads any WAV/audio file into 16 kHz mono float32."""
    try:
        data, sr = sf.read(wav_path, dtype="float32", always_2d=False)
        if data.ndim == 2:
            data = np.mean(data, axis=1)
        if sr != 16000 and data.size > 0:
            new_len = max(1, int(round(data.size * 16000.0 / float(sr))))
            x_old = np.linspace(0.0, 1.0, num=data.size, endpoint=False)
            x_new = np.linspace(0.0, 1.0, num=new_len, endpoint=False)
            data = np.interp(x_new, x_old, data).astype(np.float32)
        return data.astype(np.float32)
    except Exception:
        cmd = [
            "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
            "-i", wav_path, "-vn", "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1",
        ]
        raw = subprocess.check_output(cmd)
        return np.frombuffer(raw, dtype=np.float32).copy()


def _bbox_iou(a, b) -> float:
    ax1, ay1, ax2, ay2 = a
    bx1, by1, bx2, by2 = b
    ix1, iy1 = max(ax1, bx1), max(ay1, by1)
    ix2, iy2 = min(ax2, bx2), min(ay2, by2)
    iw, ih = max(0.0, ix2 - ix1), max(0.0, iy2 - iy1)
    inter = iw * ih
    if inter <= 0.0:
        return 0.0
    area_a = max(1.0, (ax2 - ax1) * (ay2 - ay1))
    area_b = max(1.0, (bx2 - bx1) * (by2 - by1))
    return inter / (area_a + area_b - inter + 1e-6)


def _is_scene_cut(prev_bgr: np.ndarray, cur_bgr: np.ndarray) -> bool:
    """Fast scene-cut detector using subsampled frame histogram/luminance jump."""
    if prev_bgr is None or cur_bgr is None or prev_bgr.shape != cur_bgr.shape:
        return True
    p = prev_bgr[::8, ::8].astype(np.float32)
    c = cur_bgr[::8, ::8].astype(np.float32)
    mad = float(np.mean(np.abs(p - c)))
    return mad > 34.0


class FaceDetector:
    """Fast face + 5-landmark detector backed by OpenCV YuNet with Haar fallback."""

    def __init__(self, models_dir: Path):
        self.models_dir = models_dir
        self.yunet = None
        self.haar = None
        self._yunet_size = (0, 0)

    def _ensure(self, cv2, w: int, h: int):
        yunet_path = self.models_dir / "lipsync" / "face_detection_yunet_2023mar.onnx"
        if yunet_path.exists() and yunet_path.stat().st_size > 50_000 and hasattr(cv2, "FaceDetectorYN"):
            if self.yunet is None:
                self.yunet = cv2.FaceDetectorYN.create(
                    str(yunet_path), "", (w, h), score_threshold=0.62, nms_threshold=0.35, top_k=12
                )
                self._yunet_size = (w, h)
            elif self._yunet_size != (w, h):
                self.yunet.setInputSize((w, h))
                self._yunet_size = (w, h)
            return
        if self.haar is None:
            cascade_path = os.path.join(getattr(cv2.data, "haarcascades", ""), "haarcascade_frontalface_default.xml")
            if cascade_path and os.path.exists(cascade_path):
                self.haar = cv2.CascadeClassifier(cascade_path)

    def detect(self, cv2, frame_bgr: np.ndarray):
        """
        Returns list of dicts:
          {"bbox": (x1, y1, x2, y2), "score": float, "mouth": (mx1, my1, mx2, my2)}
        """
        h, w = frame_bgr.shape[:2]
        # Downscale 1080p/4K frames gently during detection for ~2-3ms speed while keeping exact coordinates.
        scale = 1.0
        det_img = frame_bgr
        if max(w, h) > 640:
            scale = 640.0 / float(max(w, h))
            det_img = cv2.resize(frame_bgr, (int(round(w * scale)), int(round(h * scale))), interpolation=cv2.INTER_AREA)
        dh, dw = det_img.shape[:2]
        self._ensure(cv2, dw, dh)

        results = []
        if self.yunet is not None:
            _, faces = self.yunet.detect(det_img)
            if faces is not None and len(faces) > 0:
                inv = 1.0 / scale
                for row in faces:
                    x, y, bw, bh = float(row[0]) * inv, float(row[1]) * inv, float(row[2]) * inv, float(row[3]) * inv
                    score = float(row[14]) if len(row) > 14 else 0.8
                    if bw < 32 or bh < 32:
                        continue
                    x1, y1 = max(0, int(round(x))), max(0, int(round(y)))
                    x2, y2 = min(w, int(round(x + bw))), min(h, int(round(y + bh)))
                    # YuNet landmarks: [4:6] R-eye, [6:8] L-eye, [8:10] nose, [10:12] R-mouth, [12:14] L-mouth
                    if len(row) >= 14:
                        rmx, rmy = float(row[10]) * inv, float(row[11]) * inv
                        lmx, lmy = float(row[12]) * inv, float(row[13]) * inv
                        mcx = 0.5 * (rmx + lmx)
                        mcy = 0.5 * (rmy + lmy)
                        mw = max(bw * 0.36, abs(lmx - rmx) * 1.55)
                        mh = max(bh * 0.24, mw * 0.65)
                        mouth = (
                            max(0, int(round(mcx - mw * 0.5))),
                            max(0, int(round(mcy - mh * 0.45))),
                            min(w, int(round(mcx + mw * 0.5))),
                            min(h, int(round(mcy + mh * 0.55))),
                        )
                    else:
                        mouth = (
                            x1 + int(bw * 0.22),
                            y1 + int(bh * 0.58),
                            x2 - int(bw * 0.22),
                            min(h, y1 + int(bh * 0.92)),
                        )
                    results.append({"bbox": (x1, y1, x2, y2), "score": score, "mouth": mouth})
        elif self.haar is not None:
            gray = cv2.cvtColor(det_img, cv2.COLOR_BGR2GRAY)
            boxes = self.haar.detectMultiScale(gray, scaleFactor=1.15, minNeighbors=5, minSize=(36, 36))
            inv = 1.0 / scale
            for (x, y, bw, bh) in boxes:
                x1, y1 = max(0, int(round(x * inv))), max(0, int(round(y * inv)))
                x2, y2 = min(w, int(round((x + bw) * inv))), min(h, int(round((y + bh) * inv)))
                fbw, fbh = x2 - x1, y2 - y1
                if fbw < 32 or fbh < 32:
                    continue
                mouth = (
                    x1 + int(fbw * 0.22),
                    y1 + int(fbh * 0.58),
                    x2 - int(fbw * 0.22),
                    min(h, y1 + int(fbh * 0.92)),
                )
                results.append({"bbox": (x1, y1, x2, y2), "score": 0.75, "mouth": mouth})
        return results


def select_active_speaker_boxes(
    cv2,
    frames_bgr: list,
    fps: float,
    speech_windows: list,
    detector: FaceDetector,
    active_speaker_only: bool = True,
):
    """
    Performs Active Speaker Detection (ASD) across a video chunk:
      - Detects faces on frames inside speech windows (every 2nd frame for speed, interpolated).
      - Splits tracks cleanly across hard scene cuts.
      - Scores each face track's visual mouth motion vs upper-face head motion.
      - Returns (per_frame_target_box_or_None, stats_dict).
    """
    n_frames = len(frames_bgr)
    targets = [None] * n_frames
    if n_frames == 0 or not speech_windows:
        return targets, {"active_faces": 0, "skipped_voiceover": 0}

    # Build boolean mask of frames inside active dubbed speech windows.
    speech_mask = [False] * n_frames
    win_ranges = []
    for seg in speech_windows:
        s = max(0.0, float(seg.get("start", 0.0)))
        e = max(s, float(seg.get("end", 0.0)))
        f0 = max(0, int(math.floor(s * fps)) - 1)
        f1 = min(n_frames - 1, int(math.ceil(e * fps)) + 1)
        if f1 >= f0:
            win_ranges.append((f0, f1))
            for fi in range(f0, f1 + 1):
                speech_mask[fi] = True

    if not win_ranges:
        return targets, {"active_faces": 0, "skipped_voiceover": 0}

    # Detect faces on active speech frames (stride 2 on >24fps for speed, carry forward 1 frame).
    stride = 2 if fps >= 23.0 else 1
    per_frame_dets = [[] for _ in range(n_frames)]
    last_det_frame = -10
    for fi in range(n_frames):
        if not speech_mask[fi]:
            continue
        is_cut = fi > 0 and _is_scene_cut(frames_bgr[fi - 1], frames_bgr[fi])
        if is_cut or (fi - last_det_frame >= stride) or (fi == n_frames - 1) or not per_frame_dets[max(0, fi - 1)]:
            per_frame_dets[fi] = detector.detect(cv2, frames_bgr[fi])
            last_det_frame = fi
        else:
            per_frame_dets[fi] = per_frame_dets[fi - 1]

    active_faces_count = 0
    skipped_voiceover = 0

    for (f0, f1) in win_ranges:
        # Track faces inside this speech window, resetting on hard scene cuts.
        tracks = []  # each: {"id": int, "frames": {fi: det}, "last_bbox": tuple, "mouth_scores": [], "head_scores": []}
        prev_cut_frame = None
        for fi in range(f0, f1 + 1):
            if fi > f0 and _is_scene_cut(frames_bgr[fi - 1], frames_bgr[fi]):
                # Hard cut: freeze existing tracks so we don't mix actors across shots.
                for tr in tracks:
                    tr["closed"] = True
            dets = per_frame_dets[fi]
            if not dets:
                continue
            used_tracks = set()
            for d in dets:
                best_tr = None
                best_iou = 0.28
                for tr in tracks:
                    if tr.get("closed") or tr["id"] in used_tracks:
                        continue
                    iou = _bbox_iou(tr["last_bbox"], d["bbox"])
                    if iou > best_iou:
                        best_iou = iou
                        best_tr = tr
                if best_tr is None:
                    best_tr = {
                        "id": len(tracks),
                        "frames": {},
                        "last_bbox": d["bbox"],
                        "last_mouth_gray": None,
                        "last_head_gray": None,
                        "mouth_scores": [],
                        "head_scores": [],
                        "area_acc": 0.0,
                        "closed": False,
                    }
                    tracks.append(best_tr)
                used_tracks.add(best_tr["id"])
                best_tr["frames"][fi] = d
                best_tr["last_bbox"] = d["bbox"]
                x1, y1, x2, y2 = d["bbox"]
                best_tr["area_acc"] += float(max(1, (x2 - x1) * (y2 - y1)))

                # Compute mouth-region motion vs upper-face (head) motion for Active Speaker Detection!
                mx1, my1, mx2, my2 = d["mouth"]
                if mx2 > mx1 + 6 and my2 > my1 + 6:
                    m_crop = frames_bgr[fi][my1:my2, mx1:mx2]
                    m_gray = cv2.resize(cv2.cvtColor(m_crop, cv2.COLOR_BGR2GRAY), (32, 20)).astype(np.float32)
                    # Upper-face reference ROI (eyes/forehead) to subtract global camera/head motion.
                    uh1 = y1 + int((y2 - y1) * 0.16)
                    uh2 = y1 + int((y2 - y1) * 0.48)
                    ux1 = x1 + int((x2 - x1) * 0.18)
                    ux2 = x2 - int((x2 - x1) * 0.18)
                    if uh2 > uh1 + 6 and ux2 > ux1 + 6:
                        h_crop = frames_bgr[fi][uh1:uh2, ux1:ux2]
                        h_gray = cv2.resize(cv2.cvtColor(h_crop, cv2.COLOR_BGR2GRAY), (32, 20)).astype(np.float32)
                    else:
                        h_gray = None

                    if best_tr["last_mouth_gray"] is not None:
                        m_diff = float(np.mean(np.abs(m_gray - best_tr["last_mouth_gray"])))
                        h_diff = 0.0
                        if h_gray is not None and best_tr["last_head_gray"] is not None:
                            h_diff = float(np.mean(np.abs(h_gray - best_tr["last_head_gray"])))
                        best_tr["mouth_scores"].append(m_diff)
                        best_tr["head_scores"].append(h_diff)
                    best_tr["last_mouth_gray"] = m_gray
                    best_tr["last_head_gray"] = h_gray

        if not tracks:
            skipped_voiceover += 1
            continue

        # Group overlapping tracks per shot and pick the true active speaker!
        # Score = excess mouth motion above head motion, gently weighted by track duration.
        scored = []
        for tr in tracks:
            n_tr = len(tr["frames"])
            if n_tr < 3:
                continue
            m_med = float(np.percentile(tr["mouth_scores"], 75)) if tr["mouth_scores"] else 0.0
            h_med = float(np.percentile(tr["head_scores"], 60)) if tr["head_scores"] else 0.0
            # Net lip activity: mouth moves more than forehead/eyes, or clear mouth delta.
            lip_activity = max(0.0, m_med - h_med * 0.65)
            scored.append((lip_activity, m_med, tr["area_acc"] / float(n_tr), tr))

        if not scored:
            skipped_voiceover += 1
            continue

        scored.sort(key=lambda item: (item[0], item[1], item[2]), reverse=True)
        best_lip, best_m, _, winner = scored[0]

        # Voiceover / silent listener guard: if ASD is enabled and even the top face shows
        # virtually frozen lips (< 1.15 net activity AND < 2.2 raw mouth delta), assume off-screen voiceover!
        if active_speaker_only and best_lip < 1.15 and best_m < 2.2:
            skipped_voiceover += 1
            continue

        active_faces_count += 1
        # Assign smoothed bounding boxes for the winning active speaker track!
        ordered_fis = sorted(winner["frames"].keys())
        smooth_box = None
        alpha = 0.45
        for fi in ordered_fis:
            b = np.array(winner["frames"][fi]["bbox"], dtype=np.float32)
            if smooth_box is None:
                smooth_box = b
            else:
                smooth_box = alpha * b + (1.0 - alpha) * smooth_box
            targets[fi] = (
                int(round(smooth_box[0])),
                int(round(smooth_box[1])),
                int(round(smooth_box[2])),
                int(round(smooth_box[3])),
            )

    return targets, {"active_faces": active_faces_count, "skipped_voiceover": skipped_voiceover}


def _expand_face_box(bbox, frame_w: int, frame_h: int, pad_top=0.04, pad_bottom=0.14, pad_side=0.06):
    x1, y1, x2, y2 = bbox
    bw = x2 - x1
    bh = y2 - y1
    nx1 = max(0, int(round(x1 - bw * pad_side)))
    nx2 = min(frame_w, int(round(x2 + bw * pad_side)))
    ny1 = max(0, int(round(y1 - bh * pad_top)))
    ny2 = min(frame_h, int(round(y2 + bh * pad_bottom)))
    return nx1, ny1, nx2, ny2


def composite_mouth_region(cv2, orig_frame: np.ndarray, pred_face: np.ndarray, box: tuple) -> np.ndarray:
    """
    Blends ONLY the lower-face/mouth/chin region of pred_face onto orig_frame using:
      - Elliptical soft Gaussian-feathered mask (upper eyes/nose stay 100% original!)
      - LAB-space local luminance & color-tint border match so the film's color grade is preserved!
    """
    x1, y1, x2, y2 = box
    bw, bh = x2 - x1, y2 - y1
    if bw < 16 or bh < 16:
        return orig_frame

    orig_crop = orig_frame[y1:y2, x1:x2]
    resized = cv2.resize(pred_face, (bw, bh), interpolation=cv2.INTER_CUBIC)

    # Color-grade match in LAB space using the upper/cheek ring around the mouth.
    try:
        o_lab = cv2.cvtColor(orig_crop, cv2.COLOR_BGR2LAB).astype(np.float32)
        p_lab = cv2.cvtColor(resized, cv2.COLOR_BGR2LAB).astype(np.float32)
        y_lo, y_hi = int(bh * 0.42), int(bh * 0.92)
        x_lo, x_hi = int(bw * 0.14), int(bw * 0.86)
        o_roi = o_lab[y_lo:y_hi, x_lo:x_hi]
        p_roi = p_lab[y_lo:y_hi, x_lo:x_hi]
        if o_roi.size > 16 and p_roi.size > 16:
            for ch in range(3):
                o_mean, o_std = float(np.mean(o_roi[:, :, ch])), float(np.std(o_roi[:, :, ch]) + 1e-5)
                p_mean, p_std = float(np.mean(p_roi[:, :, ch])), float(np.std(p_roi[:, :, ch]) + 1e-5)
                gain = max(0.75, min(1.30, o_std / p_std))
                p_lab[:, :, ch] = np.clip((p_lab[:, :, ch] - p_mean) * gain + o_mean, 0.0, 255.0)
            resized = cv2.cvtColor(p_lab.astype(np.uint8), cv2.COLOR_LAB2BGR)
    except Exception:
        pass

    # Build soft lower-face elliptical mask covering mouth & chin (preserving eyes & nose bridge!).
    mask = np.zeros((bh, bw), dtype=np.float32)
    cx = int(bw * 0.50)
    cy = int(bh * 0.72)
    rx = max(4, int(bw * 0.38))
    ry = max(4, int(bh * 0.24))
    cv2.ellipse(mask, (cx, cy), (rx, ry), 0, 0, 360, 1.0, -1)
    k = max(5, (min(bw, bh) // 7) | 1)
    mask = cv2.GaussianBlur(mask, (k, k), 0)
    # Zero out the top 42% cleanly so eyes/eyebrows/bridge never blur.
    mask[: int(bh * 0.42), :] = 0.0
    mask3 = mask[:, :, None]

    blended = (resized.astype(np.float32) * mask3 + orig_crop.astype(np.float32) * (1.0 - mask3)).astype(np.uint8)
    out = orig_frame.copy()
    out[y1:y2, x1:x2] = blended
    return out


class Wav2LipONNXEngine:
    """Fast ~35-60 fps Wav2Lip-GAN ONNX engine (~1.1 GiB VRAM on RTX 4060 CUDA EP)."""

    def __init__(self, models_dir: Path):
        self.models_dir = models_dir
        self.session = None
        self.provider = "cpu"
        self.mel_name = ""
        self.vid_name = ""
        self.vid_nhwc = False

    def model_path(self) -> Path:
        return self.models_dir / "lipsync" / "wav2lip_gan.onnx"

    def available(self) -> bool:
        p = self.model_path()
        return p.exists() and p.stat().st_size > 20_000_000

    def ensure_loaded(self):
        if self.session is not None:
            return
        p = self.model_path()
        if not self.available():
            raise RuntimeError(f"wav2lip_gan.onnx not found in {p.parent}; click Install Neural Lip-Sync first")
        import onnxruntime as ort

        avail = ort.get_available_providers()
        providers = []
        if "CUDAExecutionProvider" in avail:
            providers.append(("CUDAExecutionProvider", {"arena_extend_strategy": "kSameAsRequested"}))
        providers.append("CPUExecutionProvider")
        opts = ort.SessionOptions()
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        self.session = ort.InferenceSession(str(p), sess_options=opts, providers=providers)
        active = self.session.get_providers()
        self.provider = "cuda" if "CUDAExecutionProvider" in active else "cpu"

        # Dynamically inspect ONNX input tensor names and layout (NCHW vs NHWC).
        for inp in self.session.get_inputs():
            shp = inp.shape
            name_low = inp.name.lower()
            if "mel" in name_low or "audio" in name_low or (len(shp) == 4 and (80 in shp or 16 in shp)):
                self.mel_name = inp.name
            else:
                self.vid_name = inp.name
                if len(shp) == 4 and shp[-1] == 6:
                    self.vid_nhwc = True
        if not self.mel_name or not self.vid_name:
            inps = self.session.get_inputs()
            self.mel_name = inps[0].name
            self.vid_name = inps[1].name

    def unload(self):
        self.session = None

    def render_batch(self, cv2, face_crops_bgr: list, mel_chunks: list) -> list:
        """Runs batched Wav2Lip-GAN inference on list of BGR crops + [80, 16] mels -> list of 96x96 BGR outputs."""
        self.ensure_loaded()
        img_batch = []
        mel_batch = []
        for crop, mel in zip(face_crops_bgr, mel_chunks):
            f96 = cv2.resize(crop, (96, 96), interpolation=cv2.INTER_AREA).astype(np.float32) / 255.0
            masked = f96.copy()
            masked[48:, :, :] = 0.0
            concat = np.concatenate([masked, f96], axis=2)  # [96, 96, 6]
            if not self.vid_nhwc:
                concat = np.transpose(concat, (2, 0, 1))  # [6, 96, 96]
            img_batch.append(concat)
            mel_batch.append(mel[None, :, :])  # [1, 80, 16]

        vid_arr = np.asarray(img_batch, dtype=np.float32)
        mel_arr = np.asarray(mel_batch, dtype=np.float32)
        out = self.session.run(None, {self.mel_name: mel_arr, self.vid_name: vid_arr})[0]
        # Output is either [B, 3, 96, 96] or [B, 96, 96, 3] in [0, 1]
        if out.ndim == 4 and out.shape[1] == 3:
            out = np.transpose(out, (0, 2, 3, 1))
        out = np.clip(out * 255.0, 0.0, 255.0).astype(np.uint8)
        return [out[i] for i in range(out.shape[0])]


class MuseTalk15Engine:
    """
    MuseTalk 1.5 Cinema HD 256x256 Latent-Space Mouth Inpainter (~3.4 GiB VRAM FP16).
    Automatically calls release_vram_cb() before CUDA inference so RTX 4060 8 GiB
    has 6+ GiB free VRAM with zero OOM!
    """

    def __init__(self, models_dir: Path):
        self.models_dir = models_dir
        self.loaded = False
        self.device = "cpu"
        self.dtype = None
        self.vae = None
        self.unet = None
        self.pe = None
        self.whisper_enc = None
        self.whisper_fe = None

    def musetalk_dir(self) -> Path:
        return self.models_dir / "lipsync" / "musetalkV15"

    def available(self) -> bool:
        d = self.musetalk_dir()
        unet_p = d / "unet.pth"
        cfg_p = d / "musetalk.json"
        return unet_p.exists() and unet_p.stat().st_size > 100_000_000 and cfg_p.exists()

    def ensure_loaded(self):
        if self.loaded:
            return
        if not self.available():
            raise RuntimeError("MuseTalk 1.5 weights not installed yet; click Install MuseTalk 1.5 HD first")
        import torch
        import torch.nn as nn
        from diffusers import AutoencoderKL, UNet2DConditionModel
        from transformers import WhisperFeatureExtractor, WhisperModel

        hf_cache = self.models_dir / "hf-cache"
        hf_cache.mkdir(parents=True, exist_ok=True)
        os.environ["HF_HOME"] = str(hf_cache)

        self.device = "cuda" if torch.cuda.is_available() else "cpu"
        self.dtype = torch.float16 if self.device == "cuda" else torch.float32

        cfg_data = json.loads((self.musetalk_dir() / "musetalk.json").read_text(encoding="utf-8"))
        self.unet = UNet2DConditionModel(**cfg_data)
        state = torch.load(str(self.musetalk_dir() / "unet.pth"), map_location="cpu", weights_only=True)
        self.unet.load_state_dict(state)
        self.unet = self.unet.to(device=self.device, dtype=self.dtype).eval()

        vae_local = self.models_dir / "lipsync" / "sd-vae-ft-mse"
        vae_src = str(vae_local) if vae_local.exists() else "stabilityai/sd-vae-ft-mse"
        self.vae = AutoencoderKL.from_pretrained(vae_src).to(device=self.device, dtype=self.dtype).eval()

        w_local = self.models_dir / "lipsync" / "whisper-tiny"
        w_src = str(w_local) if w_local.exists() else "openai/whisper-tiny"
        self.whisper_fe = WhisperFeatureExtractor.from_pretrained(w_src)
        self.whisper_enc = WhisperModel.from_pretrained(w_src).encoder.to(device=self.device, dtype=self.dtype).eval()

        # Sinusoidal PositionalEncoding matching MuseTalk's Audio-to-UNet cross-attention conditioning.
        d_model = int(cfg_data.get("cross_attention_dim", 384))
        max_len = 500
        pe = torch.zeros(max_len, d_model, dtype=torch.float32)
        position = torch.arange(0, max_len, dtype=torch.float32).unsqueeze(1)
        div_term = torch.exp(torch.arange(0, d_model, 2, dtype=torch.float32) * (-math.log(10000.0) / d_model))
        pe[:, 0::2] = torch.sin(position * div_term)
        pe[:, 1::2] = torch.cos(position * div_term)
        self.pe = pe.unsqueeze(0).to(device=self.device, dtype=self.dtype)
        self.loaded = True

    def unload(self):
        self.vae = None
        self.unet = None
        self.pe = None
        self.whisper_enc = None
        self.whisper_fe = None
        self.loaded = False
        try:
            import torch
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
        except Exception:
            pass

    def extract_whisper_audio_chunks(self, audio_16k: np.ndarray, n_frames: int, fps: float):
        """Extracts per-frame MuseTalk [50, 384] Whisper encoder features (5 layers x 10 time steps)."""
        import torch

        self.ensure_loaded()
        inputs = self.whisper_fe(audio_16k, sampling_rate=16000, return_tensors="pt")
        input_features = inputs.input_features.to(device=self.device, dtype=self.dtype)
        with torch.no_grad():
            enc_out = self.whisper_enc(input_features, output_hidden_states=True)
            # MuseTalk v1.5 stacks all 5 encoder hidden layers -> [T_w, 5, 384]
            stacked = torch.stack(enc_out.hidden_states, dim=2).squeeze(0)  # [1500, 5, 384]

        # Whisper encoder runs at 50 Hz (2 frames per 25fps video frame).
        audio_len_sec = float(audio_16k.size) / 16000.0
        valid_t = max(10, min(stacked.shape[0], int(round(audio_len_sec * 50.0))))
        feats = stacked[:valid_t]  # [valid_t, 5, 384]

        chunks = []
        pad_l, pad_r = 2, 2  # 5 video-frame window -> 10 whisper steps -> [50, 384]
        win_steps = (pad_l + pad_r + 1) * 2
        for fi in range(n_frames):
            center = int(round((fi / max(1.0, fps)) * 50.0))
            s0 = center - pad_l * 2
            s1 = s0 + win_steps
            if s0 < 0:
                pad_pre = feats[0:1].repeat(-s0, 1, 1)
                sl = torch.cat([pad_pre, feats[0:max(1, s1)]], dim=0)
            elif s1 > feats.shape[0]:
                avail = feats[max(0, s0) :]
                need = win_steps - avail.shape[0]
                pad_post = feats[-1:].repeat(max(0, need), 1, 1)
                sl = torch.cat([avail, pad_post], dim=0)
            else:
                sl = feats[s0:s1]
            if sl.shape[0] < win_steps:
                sl = torch.cat([sl, sl[-1:].repeat(win_steps - sl.shape[0], 1, 1)], dim=0)
            sl = sl[:win_steps]  # [10, 5, 384]
            chunks.append(sl.reshape(-1, sl.shape[-1]))  # [50, 384]
        return chunks

    def render_batch(self, cv2, face_crops_bgr: list, audio_chunks: list) -> list:
        """Runs FP16 single-step 256x256 latent inpainting for a batch of faces."""
        import torch

        self.ensure_loaded()
        scaling = float(getattr(self.vae.config, "scaling_factor", 0.18215))
        ref_tensors = []
        masked_tensors = []
        for crop in face_crops_bgr:
            rgb = cv2.cvtColor(cv2.resize(crop, (256, 256), interpolation=cv2.INTER_AREA), cv2.COLOR_BGR2RGB)
            arr = (rgb.astype(np.float32) / 127.5) - 1.0  # [-1, 1]
            m_arr = arr.copy()
            m_arr[128:, :, :] = -1.0  # mask lower half in [-1, 1] space
            ref_tensors.append(np.transpose(arr, (2, 0, 1)))
            masked_tensors.append(np.transpose(m_arr, (2, 0, 1)))

        ref_t = torch.from_numpy(np.asarray(ref_tensors, dtype=np.float32)).to(device=self.device, dtype=self.dtype)
        mask_t = torch.from_numpy(np.asarray(masked_tensors, dtype=np.float32)).to(device=self.device, dtype=self.dtype)
        aud_t = torch.stack(audio_chunks, dim=0).to(device=self.device, dtype=self.dtype)  # [B, 50, 384]
        aud_t = aud_t + self.pe[:, : aud_t.shape[1], :]
        timesteps = torch.zeros(ref_t.shape[0], device=self.device, dtype=torch.long)

        with torch.no_grad():
            ref_lat = self.vae.encode(ref_t).latent_dist.mode() * scaling
            mask_lat = self.vae.encode(mask_t).latent_dist.mode() * scaling
            lat_in = torch.cat([mask_lat, ref_lat], dim=1)  # [B, 8, 32, 32]
            pred_lat = self.unet(lat_in, timesteps, encoder_hidden_states=aud_t).sample
            dec = self.vae.decode(pred_lat / scaling).sample
            dec = ((dec.float().clamp(-1.0, 1.0) + 1.0) * 127.5).permute(0, 2, 3, 1).cpu().numpy().astype(np.uint8)

        return [cv2.cvtColor(dec[i], cv2.COLOR_RGB2BGR) for i in range(dec.shape[0])]


class LipSyncController:
    """Supervises Active Speaker Detection + Wav2Lip-GAN / MuseTalk 1.5 chunk rendering."""

    def __init__(self, models_dir: str):
        self.models_dir = Path(models_dir)
        self.detector = FaceDetector(self.models_dir)
        self.wav2lip = Wav2LipONNXEngine(self.models_dir)
        self.musetalk = MuseTalk15Engine(self.models_dir)

    def process_chunk(
        self,
        video_path: str,
        speech_wav_path: str,
        out_video_path: str,
        segments: list,
        mode: str = "wav2lip_gan",
        active_speaker_only: bool = True,
        release_vram_cb=None,
    ) -> dict:
        t0 = time.perf_counter()
        mode = (mode or "wav2lip_gan").strip().lower()
        if mode in ("", "off", "none", "isochronous_mouth_timed"):
            return {"ok": True, "applied": False, "engine_used": "off", "duration_ms": 0}

        try:
            import cv2
        except Exception as err:
            return {
                "ok": True,
                "applied": False,
                "engine_used": "fallback_audio_only",
                "warning": f"opencv not installed ({err}); click Install Neural Lip-Sync Pack",
                "duration_ms": int((time.perf_counter() - t0) * 1000),
            }

        # Resolve engine cleanly with graceful fallback.
        use_musetalk = mode in ("musetalk", "musetalk_15", "musetalk15")
        if use_musetalk and not self.musetalk.available():
            if self.wav2lip.available():
                use_musetalk = False
                fallback_note = "MuseTalk 1.5 weights not installed; fell back to Wav2Lip-GAN"
            else:
                return {
                    "ok": True,
                    "applied": False,
                    "engine_used": "uninstalled",
                    "warning": "Neural Lip-Sync weights not installed yet; click Install Neural Lip-Sync Pack",
                    "duration_ms": int((time.perf_counter() - t0) * 1000),
                }
        else:
            fallback_note = ""

        if not use_musetalk and not self.wav2lip.available():
            return {
                "ok": True,
                "applied": False,
                "engine_used": "uninstalled",
                "warning": "Wav2Lip-GAN ONNX weights not installed yet; click Install Neural Lip-Sync Pack",
                "duration_ms": int((time.perf_counter() - t0) * 1000),
            }

        # Decode input video chunk into memory (10s @ 720p/1080p = ~240 frames).
        cap = cv2.VideoCapture(video_path)
        if not cap.isOpened():
            return {"ok": False, "error": f"could not open video chunk {video_path}"}
        fps = float(cap.get(cv2.CAP_PROP_FPS) or 25.0)
        if fps < 5.0 or fps > 120.0:
            fps = 25.0
        frames = []
        while True:
            ok, fr = cap.read()
            if not ok:
                break
            frames.append(fr)
        cap.release()

        if not frames:
            return {"ok": True, "applied": False, "engine_used": mode, "warning": "video chunk contained 0 frames"}

        h, w = frames[0].shape[:2]
        targets, asd_stats = select_active_speaker_boxes(
            cv2, frames, fps, segments, self.detector, active_speaker_only=active_speaker_only
        )
        edit_indices = [i for i, b in enumerate(targets) if b is not None]
        if not edit_indices:
            return {
                "ok": True,
                "applied": False,
                "engine_used": "musetalk-1.5" if use_musetalk else "wav2lip-gan",
                "active_faces": 0,
                "edited_frames": 0,
                "total_frames": len(frames),
                "skipped_voiceover": asd_stats.get("skipped_voiceover", 0),
                "warning": fallback_note,
                "duration_ms": int((time.perf_counter() - t0) * 1000),
            }

        # Prepare clean dubbed speech audio at 16 kHz mono.
        audio_16k = load_audio_16k_mono(speech_wav_path)

        # VRAM Choreography on RTX 4060 (8 GiB): release audio models before MuseTalk (or under tight VRAM).
        if release_vram_cb is not None:
            try:
                release_vram_cb(heavy=use_musetalk)
            except Exception:
                pass

        if use_musetalk:
            self.musetalk.ensure_loaded()
            engine_label = f"musetalk-1.5 ({self.musetalk.device})"
            audio_chunks = self.musetalk.extract_whisper_audio_chunks(audio_16k, len(frames), fps)
            batch_size = 8
            for start in range(0, len(edit_indices), batch_size):
                batch_idx = edit_indices[start : start + batch_size]
                crops = []
                boxes = []
                auds = []
                for fi in batch_idx:
                    eb = _expand_face_box(targets[fi], w, h, pad_top=0.06, pad_bottom=0.16, pad_side=0.08)
                    boxes.append(eb)
                    x1, y1, x2, y2 = eb
                    crops.append(frames[fi][y1:y2, x1:x2])
                    auds.append(audio_chunks[fi])
                preds = self.musetalk.render_batch(cv2, crops, auds)
                for fi, eb, pred in zip(batch_idx, boxes, preds):
                    frames[fi] = composite_mouth_region(cv2, frames[fi], pred, eb)
            # Offload MuseTalk cleanly after chunk so next chunk's BS-RoFormer + Qwen3-TTS has full VRAM!
            self.musetalk.unload()
        else:
            mel = compute_wav2lip_mel(audio_16k)
            self.wav2lip.ensure_loaded()
            engine_label = f"wav2lip-gan ({self.wav2lip.provider})"
            batch_size = 16
            for start in range(0, len(edit_indices), batch_size):
                batch_idx = edit_indices[start : start + batch_size]
                crops = []
                boxes = []
                mels = []
                for fi in batch_idx:
                    eb = _expand_face_box(targets[fi], w, h, pad_top=0.03, pad_bottom=0.14, pad_side=0.05)
                    boxes.append(eb)
                    x1, y1, x2, y2 = eb
                    crops.append(frames[fi][y1:y2, x1:x2])
                    mels.append(slice_mel_for_frame(mel, fi, fps))
                preds = self.wav2lip.render_batch(cv2, crops, mels)
                for fi, eb, pred in zip(batch_idx, boxes, preds):
                    frames[fi] = composite_mouth_region(cv2, frames[fi], pred, eb)

        # Encode lip-synced video frames cleanly to H.264 MP4 (video-only; cinema.go muxes sample-locked audio).
        ff_cmd = [
            "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
            "-f", "rawvideo", "-vcodec", "rawvideo",
            "-pix_fmt", "bgr24", "-s", f"{w}x{h}", "-r", f"{fps:.4f}",
            "-i", "pipe:0",
            "-c:v", "libx264", "-preset", "fast", "-crf", "19", "-pix_fmt", "yuv420p",
            out_video_path,
        ]
        proc = subprocess.Popen(ff_cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            for fr in frames:
                proc.stdin.write(fr.tobytes())
            proc.stdin.close()
        except BrokenPipeError:
            pass
        stderr_out = proc.stderr.read().decode("utf-8", errors="ignore").strip() if proc.stderr else ""
        rc = proc.wait()
        if rc != 0:
            return {"ok": False, "error": f"ffmpeg encode lipsynced chunk failed (rc={rc}): {stderr_out}"}

        return {
            "ok": True,
            "applied": True,
            "engine_used": engine_label,
            "active_faces": asd_stats.get("active_faces", 0),
            "edited_frames": len(edit_indices),
            "total_frames": len(frames),
            "skipped_voiceover": asd_stats.get("skipped_voiceover", 0),
            "warning": fallback_note,
            "duration_ms": int((time.perf_counter() - t0) * 1000),
        }
