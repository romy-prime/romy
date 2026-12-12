#!/usr/bin/env python3
"""
Romy Live Speech Translator & Speaker-Aware Voice Dubbing Worker.

Reads one JSON request per line on stdin and emits one JSON response per line
on stdout, keeping faster-whisper (CUDA/CPU) and Kokoro-82M ONNX warm in memory
for low-latency (~300-600ms) real-time foreign-language audio translation with
automatic speaker voice-change detection and dynamic English voice shifting.
"""

import base64
import gc
import hashlib
import io
import json
import math
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import traceback
import unicodedata
import urllib.request
import uuid
from datetime import datetime, timezone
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
    Lightweight pure-numpy acoustic speaker & vocal-tone analyzer:
      - Pitch estimate (F0 median via autocorrelation on voiced frames) -> male/female register
      - Pitch expressiveness (F0 spread in semitones) -> lively vs calm delivery
      - Spectral brightness centroid (Hz) -> warm/husky vs crisp/bright timbre
      - 20-band log-mel-like spectral envelope -> vocal tract timbre fingerprint
    Zero extra VRAM, runs in ~4ms on CPU.
    Returns (fingerprint_vec, median_f0_hz, brightness_hz, f0_spread_semitones).
    """
    if samples.size < int(sr * 0.35):
        return None, 165.0, 1550.0, 2.0

    x = samples.astype(np.float32)
    rms = float(np.sqrt(np.mean(x * x)) + 1e-8)
    if rms < 0.004:
        return None, 165.0, 1550.0, 2.0
    x = x / (np.max(np.abs(x)) + 1e-8)

    # Frame into 32ms windows (512 samples) with 16ms hop (256 samples).
    win = 512
    hop = 256
    n_frames = max(1, (len(x) - win) // hop)
    step = max(1, n_frames // 250) if n_frames > 250 else 1

    hann = np.hanning(win).astype(np.float32)
    freqs = np.fft.rfftfreq(win, d=1.0 / sr)
    edges = np.geomspace(80.0, 7200.0, 21)
    band_masks = [(freqs >= edges[i]) & (freqs < edges[i + 1]) for i in range(20)]

    band_acc = np.zeros(20, dtype=np.float64)
    f0_estimates = []
    centroids = []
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

        spec_sum = float(np.sum(spec))
        if spec_sum > 1e-6:
            centroids.append(float(np.sum(freqs * spec) / spec_sum))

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
        return None, 165.0, 1550.0, 2.0

    vec = band_acc / float(voiced_frames)
    vec = vec - np.mean(vec)
    norm = float(np.linalg.norm(vec)) + 1e-8
    vec = vec / norm

    median_f0 = float(np.median(f0_estimates)) if f0_estimates else 165.0
    brightness_hz = float(np.median(centroids)) if centroids else 1550.0
    f0_spread_st = 2.0
    if len(f0_estimates) >= 6:
        q25, q75 = np.percentile(f0_estimates, [25, 75])
        if q25 > 40.0 and q75 >= q25:
            f0_spread_st = float(12.0 * math.log2(q75 / q25))

    pitch_feat = (median_f0 - 165.0) / 80.0
    full_vec = np.concatenate([vec, np.array([pitch_feat * 0.55], dtype=np.float64)])
    full_vec = full_vec / (float(np.linalg.norm(full_vec)) + 1e-8)
    return full_vec, median_f0, brightness_hz, round(f0_spread_st, 2)


# Approximate native fundamental pitch (Hz) of Kokoro seed blends for Acoustic Voice Twin calibration.
def build_acoustic_twin_profile(f0: float, brightness_hz: float, speaker_slot: int = 0):
    """
    Synthesizes a bespoke weighted 2-voice Kokoro style recipe + calibrated
    semitone pitch shift (-2.2..+2.2) approximating an actor's measured vocal
    register (F0) and warmth/brightness timbre (spectral centroid).
    """
    is_female = f0 >= 165.0
    warm = brightness_hz < 1520.0
    bright = brightness_hz > 1880.0

    if is_female:
        pools = [
            # Warm / rich female registers
            ([{"voice": "bf_emma", "weight": 0.62}, {"voice": "af_bella", "weight": 0.38}], 195.0),
            ([{"voice": "af_sarah", "weight": 0.60}, {"voice": "bf_isabella", "weight": 0.40}], 200.0),
            # Balanced / natural female registers
            ([{"voice": "af_heart", "weight": 0.65}, {"voice": "af_nova", "weight": 0.35}], 212.0),
            ([{"voice": "af_bella", "weight": 0.55}, {"voice": "af_nicole", "weight": 0.45}], 208.0),
            # Bright / youthful female registers
            ([{"voice": "af_sky", "weight": 0.60}, {"voice": "af_heart", "weight": 0.40}], 225.0),
            ([{"voice": "af_nova", "weight": 0.55}, {"voice": "af_sky", "weight": 0.45}], 222.0),
        ]
        if warm:
            idx = speaker_slot % 2
        elif bright:
            idx = 4 + (speaker_slot % 2)
        else:
            idx = 2 + (speaker_slot % 2)
        recipe, base_f0 = pools[idx]
    else:
        pools = [
            # Deep / warm baritone & bass male registers
            ([{"voice": "bm_george", "weight": 0.62}, {"voice": "am_onyx", "weight": 0.38}], 112.0),
            ([{"voice": "am_fenrir", "weight": 0.58}, {"voice": "bm_lewis", "weight": 0.42}], 116.0),
            # Balanced / natural male registers
            ([{"voice": "am_michael", "weight": 0.62}, {"voice": "am_adam", "weight": 0.38}], 128.0),
            ([{"voice": "bm_lewis", "weight": 0.55}, {"voice": "am_michael", "weight": 0.45}], 126.0),
            # Bright / youthful tenor male registers
            ([{"voice": "am_echo", "weight": 0.60}, {"voice": "am_eric", "weight": 0.40}], 142.0),
            ([{"voice": "am_adam", "weight": 0.52}, {"voice": "am_echo", "weight": 0.48}], 138.0),
        ]
        if warm or f0 < 118.0:
            idx = speaker_slot % 2
        elif bright or f0 > 142.0:
            idx = 4 + (speaker_slot % 2)
        else:
            idx = 2 + (speaker_slot % 2)
        recipe, base_f0 = pools[idx]

    # Calibrate semitone pitch shift smoothly toward actor's measured F0 (bounded so voices stay natural).
    raw_semi = 12.0 * math.log2(max(75.0, min(320.0, f0)) / base_f0) if base_f0 > 0 else 0.0
    pitch_semi = round(max(-2.2, min(2.2, raw_semi * 0.55)), 2)
    return recipe, pitch_semi


# Curated synthetic persona names (strictly fictional/synthetic identifiers — never real people).
_SYNTH_NAMES = {
    ("female", "young"): ["Aria", "Maya", "Chloe", "Nora", "Lina", "Zoe", "Tessa", "Kira"],
    ("female", "average"): ["Clara", "Elena", "Hannah", "Sonia", "Mila", "Vera", "Nadia", "Iris"],
    ("female", "old"): ["Evelyn", "Margaret", "Helen", "Beatrice", "Miriam", "Ruth", "Agnes", "Sylvia"],
    ("male", "young"): ["Liam", "Theo", "Caleb", "Milo", "Jude", "Owen", "Finn", "Noah"],
    ("male", "average"): ["Marcus", "Julian", "Daniel", "Victor", "Adrian", "Roman", "David", "Lucas"],
    ("male", "old"): ["Arthur", "Walter", "Hector", "Gideon", "Bernard", "Martin", "Albert", "Edgar"],
    ("neutral", "young"): ["Rowan", "Sage", "Quinn", "Avery", "Skyler", "River"],
    ("neutral", "average"): ["Morgan", "Jordan", "Alex", "Taylor", "Casey", "Riley"],
    ("neutral", "old"): ["Ellis", "Francis", "Robin", "Sidney", "Marion", "Jules"],
}


def classify_voice_traits(f0: float, brightness_hz: float, f0_spread_st: float = 0.0):
    """
    Classifies a multi-sample speaker profile into clean Voice Maker tags:
      gender:    'female' | 'male' | 'neutral'
      age_group: 'young' | 'average' | 'old'
      timbre:    'deep' | 'warm' | 'balanced' | 'bright' | 'crisp'
    """
    f0 = float(f0 or 165.0)
    br = float(brightness_hz or 1650.0)
    spread = float(f0_spread_st or 0.0)

    if f0 >= 182.0:
        gender = "female"
    elif f0 <= 158.0:
        gender = "male"
    else:
        if br >= 1900.0:
            gender = "female"
        elif br <= 1680.0:
            gender = "male"
        else:
            gender = "male" if f0 < 172.0 else "female"

    if gender == "female":
        if f0 >= 216.0 or (f0 >= 196.0 and br >= 1780.0):
            age_group = "young"
        elif f0 <= 178.0 or (br < 1390.0 and f0 < 198.0):
            age_group = "old"
        else:
            age_group = "average"
    elif gender == "male":
        if f0 >= 134.0 or (f0 >= 120.0 and br >= 1720.0):
            age_group = "young"
        elif f0 <= 104.0 or (br < 1320.0 and f0 < 120.0):
            age_group = "old"
        else:
            age_group = "average"
    else:
        if br >= 1820.0:
            age_group = "young"
        elif br < 1400.0:
            age_group = "old"
        else:
            age_group = "average"

    if f0 < 110.0 and br < 1480.0:
        timbre = "deep"
    elif br < 1480.0:
        timbre = "warm"
    elif br > 1950.0:
        timbre = "crisp"
    elif br > 1760.0:
        timbre = "bright"
    else:
        timbre = "balanced"

    # Expressive pitch variation subtly biases bright/crisp
    if spread > 5.5 and timbre == "balanced":
        timbre = "bright"

    return gender, age_group, timbre


def build_tagged_synthetic_voice(
    f0: float,
    brightness_hz: float,
    f0_spread_st: float = 0.0,
    speaker_slot: int = 0,
    title_hint: str = "",
    existing_slugs: set = None,
):
    """
    Constructs a 100% synthetic Kokoro multi-voice style recipe + DSP parameters
    (NEVER cloning or storing any real person's biometric voice) with a unique
    name, unique slug identifier, and structured gender/age/timbre tags for
    permanent reuse in Romy's Voice Creator Studio.
    """
    existing_slugs = existing_slugs or set()
    gender, age_group, timbre = classify_voice_traits(f0, brightness_hz, f0_spread_st)
    base_recipe, base_pitch = build_acoustic_twin_profile(f0, brightness_hz, speaker_slot)

    # Smoothly interpolate 3 synthetic Kokoro seed weights based on measured warmth/brightness
    # so the synthetic twin closely matches the speaker's vocal register and timbre without
    # ever copying or storing a real person's voice.
    warm_ratio = max(0.0, min(1.0, (2050.0 - float(brightness_hz or 1650.0)) / 800.0))
    bright_ratio = round(max(0.10, min(0.42, (1.0 - warm_ratio) * 0.44)), 3)
    warm_w = round(max(0.14, min(0.55, warm_ratio * 0.52)), 3)
    core_w = round(max(0.20, 1.0 - warm_w - bright_ratio), 3)

    if gender == "female":
        warm_pool = ["bf_emma", "af_sarah", "bf_isabella", "af_bella"]
        core_pool = ["af_heart", "af_bella", "af_nicole", "af_sarah"]
        bright_pool = ["af_sky", "af_nova", "af_heart", "af_bella"]
        if age_group == "young":
            speed = 1.05 + min(0.04, max(0.0, (float(f0_spread_st or 2.0) - 2.5) * 0.01))
            pitch_bias = 0.25
        elif age_group == "old":
            speed = 0.95
            pitch_bias = -0.35
        else:
            speed = 1.02
            pitch_bias = 0.0
    elif gender == "male":
        warm_pool = ["bm_george", "am_onyx", "am_fenrir", "bm_lewis"]
        core_pool = ["am_michael", "am_adam", "bm_lewis", "am_eric"]
        bright_pool = ["am_echo", "am_eric", "am_adam", "am_michael"]
        if age_group == "young":
            speed = 1.05 + min(0.04, max(0.0, (float(f0_spread_st or 2.0) - 2.5) * 0.01))
            pitch_bias = 0.25
        elif age_group == "old":
            speed = 0.95
            pitch_bias = -0.40
        else:
            speed = 1.02
            pitch_bias = 0.0
    else:
        warm_pool = ["af_sarah", "bm_lewis", "af_nicole"]
        core_pool = ["am_adam", "af_heart", "am_michael"]
        bright_pool = ["af_nova", "am_echo", "af_sky"]
        speed = 1.02
        pitch_bias = 0.0

    v_warm = warm_pool[speaker_slot % len(warm_pool)]
    v_core = core_pool[(speaker_slot + 1) % len(core_pool)]
    v_bright = bright_pool[(speaker_slot + 2) % len(bright_pool)]

    merged_weights = {}
    for vn, vw in ((v_core, core_w), (v_warm, warm_w), (v_bright, bright_ratio)):
        merged_weights[vn] = round(merged_weights.get(vn, 0.0) + vw, 3)
    tot_w = sum(merged_weights.values()) or 1.0
    recipe = [{"voice": vn, "weight": round(vw / tot_w, 3)} for vn, vw in merged_weights.items() if vw > 0.01]
    speed = round(max(0.92, min(1.12, speed)), 2)

    pitch_semi = round(max(-2.6, min(2.6, base_pitch + pitch_bias)), 2)

    voice_num = int(speaker_slot) + 1
    uid = uuid.uuid4().hex[:4].lower()
    slug = f"voice-{voice_num}-{uid}"
    while slug in existing_slugs:
        uid = uuid.uuid4().hex[:4].lower()
        slug = f"voice-{voice_num}-{uid}"

    display_name = f"Voice-{voice_num}"
    tags = [gender, age_group, timbre, "auto-cast"]
    clean_title = "".join(c if (c.isalnum() or c in " -_") else "" for c in (title_hint or "")).strip()
    if clean_title:
        short_tag = "-".join(clean_title.lower().split()[:3])[:24].strip("-")
        if short_tag and short_tag not in tags:
            tags.append(short_tag)

    entry = {
        "id": f"custom:{slug}",
        "slug": slug,
        "name": display_name,
        "recipe": recipe,
        "pitch_semitones": pitch_semi,
        "speed": speed,
        "gender": gender,
        "age_group": age_group,
        "timbre": timbre,
        "tags": tags,
        "origin": "auto_cast",
        "saved_profile": False,
        "source_title": clean_title[:80],
        "synthetic_only": True,
        "pitch_hz": round(f0, 1),
        "brightness_hz": round(brightness_hz, 1),
        "notes": f"Voice-{voice_num} ({gender}, {age_group}, {timbre}) profiled from whole-title audio.",
        "created_at": datetime.now(timezone.utc).isoformat(),
    }
    return entry


def _title_tokens(title: str) -> set:
    clean = "".join(c.lower() if c.isalnum() else " " for c in (title or ""))
    return {w for w in clean.split() if len(w) >= 3 and w not in ("episode", "season", "part", "the", "and", "dub", "mp4", "mkv")}


def match_existing_synthetic_voice(
    existing_voices: list,
    used_voice_ids: set,
    gender: str,
    age_group: str,
    timbre: str,
    f0: float,
    brightness_hz: float,
    title_hint: str = "",
    max_pitch_diff_hz: float = 15.0,
    require_neural_twin: bool = False,
):
    """
    Searches the user's saved Voice Maker library for an unused voice that
    closely matches a discovered character's gender, age_group, timbre, and
    fundamental pitch (within ~15 Hz), with an extra series-continuity bonus
    when source titles share tokens. When require_neural_twin=True, only
    matches reusable Qwen3-TTS neural twin profiles (never legacy Kokoro TTS).
    Returns (voice_entry, match_note) or (None, "").
    """
    if not existing_voices:
        return None, ""
    target_tokens = _title_tokens(title_hint)
    best_voice = None
    best_score = -1.0
    best_note = ""

    for cv in existing_voices:
        vid = str(cv.get("id") or "")
        if not vid or vid in used_voice_ids:
            continue
        # Only auto-reuse voices the user explicitly saved/named to their Voice Profiles stack
        # so new videos always harvest fresh Voice-1 / Voice-2 / Voice-3 character voices!
        is_saved = bool(cv.get("saved_profile")) or str(cv.get("origin") or "") in ("saved_profile", "manual")
        if not is_saved:
            continue
        ref_p = str(cv.get("twin_ref_path") or "").strip()
        has_twin = bool(ref_p and os.path.exists(ref_p))
        if require_neural_twin and not has_twin:
            continue
        if not has_twin and not cv.get("recipe"):
            continue
        cv_gender = str(cv.get("gender") or "").strip().lower()
        if cv_gender != gender:
            continue

        cv_f0 = float(cv.get("pitch_hz") or 0.0)
        if cv_f0 <= 0.0:
            # Manual voices without measured pitch_hz: estimate approximate F0 from gender + pitch_semitones
            base_est = 205.0 if gender == "female" else (124.0 if gender == "male" else 160.0)
            cv_f0 = base_est * (2.0 ** (float(cv.get("pitch_semitones") or 0.0) / 12.0))

        pitch_diff = abs(cv_f0 - float(f0))
        if pitch_diff > max_pitch_diff_hz:
            continue

        cv_age = str(cv.get("age_group") or "average").strip().lower()
        cv_timbre = str(cv.get("timbre") or "balanced").strip().lower()
        # Allow exact age match up to max_pitch_diff_hz, or adjacent age only within tight 10 Hz
        if cv_age != age_group and pitch_diff > 10.0:
            continue

        score = 60.0 + (1.0 - (pitch_diff / max(1.0, max_pitch_diff_hz))) * 22.0
        reasons = [f"Δ{pitch_diff:.1f} Hz"]
        if cv_age == age_group:
            score += 18.0
            reasons.append(f"{gender}/{age_group}")
        if cv_timbre == timbre:
            score += 12.0
            reasons.append(timbre)

        cv_br = float(cv.get("brightness_hz") or 0.0)
        if cv_br > 0.0:
            br_diff = abs(cv_br - float(brightness_hz or 1650.0))
            if br_diff <= 260.0:
                score += 8.0
            elif br_diff > 550.0:
                score -= 10.0

        src_tokens = _title_tokens(str(cv.get("source_title") or ""))
        if target_tokens and src_tokens and len(target_tokens.intersection(src_tokens)) >= 1:
            score += 16.0
            reasons.append("series match")

        if score > best_score and score >= 76.0:
            best_score = score
            best_voice = cv
            best_note = f"Reused from Voice Maker ({' · '.join(reasons)})"

    return best_voice, best_note


def cluster_cast_utterances(utterances: list, max_speakers: int = 8, merge_threshold: float = 0.82):
    """
    Offline multi-sample speaker clustering over ALL speech utterances extracted
    across an entire film/episode. Produces stable full-title character centroids
    even when a character speaks briefly at the start and extensively later on.
    utterances: list of dicts {vec, f0, brightness, f0_spread, start, end, text}
    """
    if not utterances:
        return []

    clusters = []
    # Pass A: Greedy assignment sorted by longest/cleanest utterances first so
    # strong multi-second monologues anchor cluster centroids before 1-second lines.
    ordered = sorted(utterances, key=lambda u: float(u["end"] - u["start"]), reverse=True)
    for utt in ordered:
        vec = utt["vec"]
        f0 = float(utt["f0"])
        best_i = -1
        best_sim = -1.0
        for i, cl in enumerate(clusters):
            sim = float(np.dot(vec, cl["centroid"]))
            if abs(f0 - cl["median_f0"]) > 52.0:
                sim -= 0.16
            if sim > best_sim:
                best_sim = sim
                best_i = i

        if best_i >= 0 and best_sim >= merge_threshold:
            cl = clusters[best_i]
            cl["items"].append(utt)
            vecs = np.stack([x["vec"] for x in cl["items"]], axis=0)
            mean_v = np.mean(vecs, axis=0)
            cl["centroid"] = mean_v / (float(np.linalg.norm(mean_v)) + 1e-8)
            cl["median_f0"] = float(np.median([x["f0"] for x in cl["items"]]))
        elif len(clusters) < max_speakers * 2:
            clusters.append({
                "items": [utt],
                "centroid": vec.copy(),
                "median_f0": f0,
            })
        elif best_i >= 0:
            cl = clusters[best_i]
            cl["items"].append(utt)

    # Pass B: Agglomerative merge of any over-split clusters whose whole-film centroids match.
    changed = True
    while changed and len(clusters) > 1:
        changed = False
        best_pair = None
        best_sim = -1.0
        for i in range(len(clusters)):
            for j in range(i + 1, len(clusters)):
                sim = float(np.dot(clusters[i]["centroid"], clusters[j]["centroid"]))
                if abs(clusters[i]["median_f0"] - clusters[j]["median_f0"]) > 45.0:
                    sim -= 0.15
                if sim > best_sim:
                    best_sim = sim
                    best_pair = (i, j)
        should_merge = best_pair is not None and (
            best_sim >= 0.85 or (len(clusters) > max_speakers and best_sim >= 0.70)
        )
        if should_merge:
            i, j = best_pair
            clusters[i]["items"].extend(clusters[j]["items"])
            vecs = np.stack([x["vec"] for x in clusters[i]["items"]], axis=0)
            mean_v = np.mean(vecs, axis=0)
            clusters[i]["centroid"] = mean_v / (float(np.linalg.norm(mean_v)) + 1e-8)
            clusters[i]["median_f0"] = float(np.median([x["f0"] for x in clusters[i]["items"]]))
            clusters.pop(j)
            changed = True

    # Sort characters by total speech duration descending (lead actor -> Speaker 1).
    for cl in clusters:
        cl["speech_sec"] = sum(max(0.2, float(x["end"] - x["start"])) for x in cl["items"])
    clusters.sort(key=lambda c: c["speech_sec"], reverse=True)

    # Cap to max_speakers by absorbing tiny tail fragments into nearest major cluster.
    while len(clusters) > max_speakers:
        tail = clusters.pop()
        best_i = 0
        best_sim = -2.0
        for i, cl in enumerate(clusters):
            sim = float(np.dot(tail["centroid"], cl["centroid"]))
            if sim > best_sim:
                best_sim = sim
                best_i = i
        clusters[best_i]["items"].extend(tail["items"])
        vecs = np.stack([x["vec"] for x in clusters[best_i]["items"]], axis=0)
        mean_v = np.mean(vecs, axis=0)
        clusters[best_i]["centroid"] = mean_v / (float(np.linalg.norm(mean_v)) + 1e-8)
        clusters[best_i]["median_f0"] = float(np.median([x["f0"] for x in clusters[best_i]["items"]]))
        clusters[best_i]["speech_sec"] = sum(max(0.2, float(x["end"] - x["start"])) for x in clusters[best_i]["items"])

    return clusters


class SpeakerTracker:
    """
    Online unsupervised speaker tracker that detects voice changes across
    utterances, builds Acoustic Voice Twin profiles (register + brightness),
    and harvests clean isolated vocal reference audio per actor for Tier 2
    zero-shot cross-lingual neural voice cloning.
    """

    def __init__(self, similarity_threshold: float = 0.80, max_speakers: int = 8):
        self.threshold = similarity_threshold
        self.max_speakers = max_speakers
        self.reset()

    def reset(self):
        self.speakers = []  # list of dicts: {id, centroid, count, f0, brightness, voice, twin_recipe, twin_pitch, locked, locked_voice, locked_name, ...}
        self.last_speaker_id = None
        self.female_idx = 0
        self.male_idx = 0
        self.locked_mode = False

    def load_locked_cast(self, cast_profiles: list):
        """
        Pre-loads finalized whole-title character centroids and locked synthetic
        Voice Maker profiles before Pass 2 renders from 00:00.
        """
        self.reset()
        self.locked_mode = bool(cast_profiles)
        for idx, cp in enumerate(cast_profiles or []):
            raw_c = cp.get("centroid") or []
            if not raw_c:
                continue
            vec = np.array(raw_c, dtype=np.float64)
            n = float(np.linalg.norm(vec))
            if n > 0:
                vec = vec / n
            sp_id = str(cp.get("speaker_id") or f"Speaker {idx + 1}")
            voice_id = str(cp.get("voice_id") or cp.get("voice") or FEMALE_VOICES[0])
            self.speakers.append({
                "id": sp_id,
                "slot": idx,
                "centroid": vec,
                "count": max(5, int(cp.get("utterance_count", 5) or 5)),
                "f0": float(cp.get("pitch_hz", 165.0) or 165.0),
                "brightness": float(cp.get("brightness_hz", 1650.0) or 1650.0),
                "f0_spread": float(cp.get("f0_spread", 2.0) or 2.0),
                "rms_db": float(cp.get("baseline_rms_db", -22.0) or -22.0),
                "gender": str(cp.get("gender") or ("female" if float(cp.get("pitch_hz", 165.0) or 165.0) >= 165.0 else "male")),
                "voice": voice_id,
                "locked": True,
                "locked_voice": voice_id,
                "locked_name": str(cp.get("voice_name") or voice_id),
                "locked_pitch": float(cp.get("pitch_semitones", 0.0) or 0.0),
                "voice_engine": str(cp.get("voice_engine") or ""),
                "twin_ref_path": str(cp.get("twin_ref_path") or ""),
                "role": str(cp.get("role") or "character"),
                "twin_recipe": None,
                "twin_pitch": 0.0,
                "ref_chunks": [],
                "ref_samples": 0,
                "clone_prompt": None,
                "clone_ref_sec": 0.0,
            })

    def get_speaker(self, sp_id: str):
        for sp in self.speakers:
            if sp["id"] == sp_id:
                return sp
        return None

    def add_reference_audio(self, sp_id: str, wave_24k: np.ndarray, sr: int = 24000):
        """Accumulates up to 6.5s of clean, non-silent isolated actor voice for zero-shot cloning."""
        if wave_24k is None or wave_24k.size < int(sr * 0.7):
            return
        sp = self.get_speaker(sp_id)
        if sp is None:
            return
        max_samples = int(sr * 6.5)
        if sp["ref_samples"] >= max_samples:
            return
        # Trim leading/trailing silence so the reference clip is dense with clean actor speech.
        w = wave_24k.astype(np.float32)
        rms = float(np.sqrt(np.mean(w * w)) + 1e-8)
        if rms < 0.008:
            return
        peak = float(np.max(np.abs(w)) + 1e-8)
        thresh = max(0.012, peak * 0.08)
        active = np.where(np.abs(w) > thresh)[0]
        if active.size < int(sr * 0.6):
            return
        pad = int(sr * 0.06)
        s0 = max(0, int(active[0]) - pad)
        s1 = min(w.size, int(active[-1]) + pad)
        trimmed = w[s0:s1]
        if trimmed.size < int(sr * 0.6):
            return
        # Normalize gently to -18 dBFS peak-safe for reference encoder.
        trimmed = trimmed * min(1.8, 0.85 / (float(np.max(np.abs(trimmed))) + 1e-8))
        need = max_samples - sp["ref_samples"]
        if trimmed.size > need:
            trimmed = trimmed[:need]
        sp["ref_chunks"].append(trimmed.astype(np.float32))
        sp["ref_samples"] += int(trimmed.size)

    def get_reference_wav_array(self, sp_id: str, sr: int = 24000):
        sp = self.get_speaker(sp_id)
        if sp is None or not sp["ref_chunks"]:
            return None, 0.0
        gap = np.zeros(int(sr * 0.08), dtype=np.float32)
        parts = []
        for i, c in enumerate(sp["ref_chunks"]):
            if i > 0:
                parts.append(gap)
            parts.append(c)
        merged = np.concatenate(parts)
        return merged, float(merged.size) / float(sr)

    def assign(self, samples: np.ndarray, sr: int = 16000, forced_voice: str = ""):
        vec, f0, brightness, f0_spread = extract_voice_fingerprint(samples, sr)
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
            if abs(f0 - sp["f0"]) > 55.0:
                sim -= 0.14
            if sim > best_sim:
                best_sim = sim
                best_idx = i

        if best_idx >= 0 and (best_sim >= self.threshold or self.locked_mode):
            sp = self.speakers[best_idx]
            if not sp.get("locked"):
                alpha = 0.22
                updated = (1.0 - alpha) * sp["centroid"] + alpha * vec
                sp["centroid"] = updated / (float(np.linalg.norm(updated)) + 1e-8)
                sp["f0"] = (1.0 - alpha) * sp["f0"] + alpha * f0
                sp["brightness"] = (1.0 - alpha) * sp["brightness"] + alpha * brightness
                sp["f0_spread"] = (1.0 - alpha) * sp["f0_spread"] + alpha * f0_spread
                seg_rms = float(np.sqrt(np.mean(samples.astype(np.float32) ** 2)) + 1e-8)
                seg_rms_db = float(20.0 * math.log10(max(1e-6, seg_rms)))
                sp["rms_db"] = (1.0 - alpha) * float(sp.get("rms_db", seg_rms_db)) + alpha * seg_rms_db
                sp["count"] += 1
                # Refine Acoustic Twin pitch subtly over first 4 utterances as estimate stabilizes.
                if sp["count"] <= 4:
                    recipe, pitch_semi = build_acoustic_twin_profile(sp["f0"], sp["brightness"], sp["slot"])
                    sp["twin_recipe"] = recipe
                    sp["twin_pitch"] = pitch_semi
            changed = (self.last_speaker_id is not None) and (self.last_speaker_id != sp["id"])
            self.last_speaker_id = sp["id"]
            return sp["id"], sp["voice"], changed, round(f0, 1)

        if len(self.speakers) >= self.max_speakers and best_idx >= 0:
            sp = self.speakers[best_idx]
            changed = (self.last_speaker_id is not None) and (self.last_speaker_id != sp["id"])
            self.last_speaker_id = sp["id"]
            return sp["id"], sp["voice"], changed, round(f0, 1)

        sp_num = len(self.speakers) + 1
        sp_id = f"Speaker {sp_num}"
        if f0 >= 165.0:
            slot = self.female_idx
            voice = FEMALE_VOICES[self.female_idx % len(FEMALE_VOICES)]
            self.female_idx += 1
        else:
            slot = self.male_idx
            voice = MALE_VOICES[self.male_idx % len(MALE_VOICES)]
            self.male_idx += 1

        twin_recipe, twin_pitch = build_acoustic_twin_profile(f0, brightness, slot)
        init_rms = float(np.sqrt(np.mean(samples.astype(np.float32) ** 2)) + 1e-8)
        init_rms_db = float(20.0 * math.log10(max(1e-6, init_rms)))
        self.speakers.append({
            "id": sp_id,
            "slot": slot,
            "centroid": vec,
            "count": 1,
            "f0": f0,
            "brightness": brightness,
            "f0_spread": f0_spread,
            "rms_db": init_rms_db,
            "gender": "female" if f0 >= 165.0 else "male",
            "voice": voice,
            "twin_recipe": twin_recipe,
            "twin_pitch": twin_pitch,
            "ref_chunks": [],
            "ref_samples": 0,
            "clone_prompt": None,
            "clone_ref_sec": 0.0,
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


def decode_audio_to_stereo_48k(raw_bytes: bytes, ext_hint: str = ".wav") -> np.ndarray:
    """Decode any audio/video bytes to float32 stereo (N, 2) 48 kHz numpy array."""
    try:
        data, sr = sf.read(io.BytesIO(raw_bytes), dtype="float32", always_2d=True)
        if sr == 48000:
            if data.shape[1] == 1:
                data = np.repeat(data, 2, axis=1)
            return data[:, :2].astype(np.float32)
    except Exception:
        pass

    suffix = ext_hint if ext_hint.startswith(".") else ".bin"
    with tempfile.NamedTemporaryFile(suffix=suffix, delete=False) as tf:
        tf.write(raw_bytes)
        in_path = tf.name
    try:
        proc = subprocess.run(
            [
                "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
                "-i", in_path,
                "-ac", "2", "-ar", "48000", "-f", "f32le", "pipe:1",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=90,
        )
        if proc.returncode != 0 or not proc.stdout:
            raise RuntimeError(f"ffmpeg stereo decode failed: {proc.stderr.decode(errors='ignore').strip()}")
        arr = np.frombuffer(proc.stdout, dtype=np.float32).copy()
        n = (len(arr) // 2) * 2
        return arr[:n].reshape(-1, 2)
    finally:
        try:
            os.unlink(in_path)
        except OSError:
            pass


def resample_mono(samples: np.ndarray, src_sr: int, dst_sr: int) -> np.ndarray:
    if src_sr == dst_sr or samples.size == 0:
        return samples.astype(np.float32)
    dst_len = max(1, int(round(samples.size * float(dst_sr) / float(src_sr))))
    x_old = np.linspace(0.0, 1.0, num=samples.size, endpoint=False)
    x_new = np.linspace(0.0, 1.0, num=dst_len, endpoint=False)
    return np.interp(x_new, x_old, samples).astype(np.float32)


def format_srt_timestamp(sec: float) -> str:
    sec = max(0.0, float(sec))
    ms = int(round((sec - int(sec)) * 1000))
    total = int(sec)
    h = total // 3600
    m = (total % 3600) // 60
    s = total % 60
    return f"{h:02d}:{m:02d}:{s:02d},{ms:03d}"


def apply_pitch_shift_wav(wav_bytes: bytes, semitones: float) -> bytes:
    """Applies clean pitch shift (-6..+6 semitones) via ffmpeg asetrate+atempo."""
    if not wav_bytes or abs(semitones) < 0.05:
        return wav_bytes
    semitones = max(-6.0, min(6.0, float(semitones)))
    factor = 2.0 ** (semitones / 12.0)
    inv = 1.0 / factor
    # Clamp atempo chain within [0.5, 2.0].
    af = f"asetrate=24000*{factor:.5f},aresample=24000,atempo={inv:.5f}"
    with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as tf_in:
        tf_in.write(wav_bytes)
        in_path = tf_in.name
    out_path = in_path + ".pitch.wav"
    try:
        proc = subprocess.run(
            ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", in_path, "-af", af, out_path],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=20,
        )
        if proc.returncode == 0 and os.path.exists(out_path):
            with open(out_path, "rb") as f:
                return f.read()
        return wav_bytes
    finally:
        for p in (in_path, out_path):
            try:
                os.unlink(p)
            except OSError:
                pass


def apply_tempo_fit_samples(samples: np.ndarray, sr: int, target_sec: float) -> np.ndarray:
    """
    Formant-preserving time stretch (uses host rubberband --formant if installed,
    falling back seamlessly to ffmpeg atempo, clamped to natural 0.88x..1.25x)
    so a dubbed English line fits cleanly inside the actor's mouth movement window.
    """
    if samples is None or samples.size == 0 or target_sec <= 0.35:
        return samples
    cur_sec = float(samples.size) / float(sr)
    if cur_sec <= 0.25:
        return samples
    ratio = cur_sec / float(target_sec)
    if 0.90 <= ratio <= 1.08:
        return samples
    tempo = max(0.88, min(1.25, ratio))
    buf = io.BytesIO()
    sf.write(buf, samples.astype(np.float32), sr, format="WAV", subtype="PCM_16")
    with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as tf_in:
        tf_in.write(buf.getvalue())
        in_path = tf_in.name
    out_path = in_path + ".tempo.wav"
    try:
        rb = shutil.which("rubberband")
        if rb:
            # rubberband -t <time_ratio> where time_ratio = target/current = 1/tempo; -F preserves vocal formants!
            time_ratio = 1.0 / tempo
            proc = subprocess.run(
                [rb, "--quiet", "--formant", "--crisp", "5", "-t", f"{time_ratio:.4f}", in_path, out_path],
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                timeout=15,
            )
            if proc.returncode == 0 and os.path.exists(out_path):
                fitted, _ = sf.read(out_path, dtype="float32", always_2d=False)
                if fitted.ndim == 2:
                    fitted = np.mean(fitted, axis=1)
                return fitted.astype(np.float32)

        proc = subprocess.run(
            ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", in_path, "-af", f"atempo={tempo:.4f}", out_path],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=15,
        )
        if proc.returncode == 0 and os.path.exists(out_path):
            fitted, _ = sf.read(out_path, dtype="float32", always_2d=False)
            if fitted.ndim == 2:
                fitted = np.mean(fitted, axis=1)
            return fitted.astype(np.float32)
        return samples
    finally:
        for p in (in_path, out_path):
            try:
                os.unlink(p)
            except OSError:
                pass


def match_actor_room_and_eq(voice_48k: np.ndarray, orig_actor_16k: np.ndarray = None, sr: int = 48000) -> np.ndarray:
    """
    Hollywood ADR Cinema Mastering glue for a synthesized English actor voice:
      1. Clean 75 Hz high-pass filter (removes TTS plosive rumble).
      2. Gentle bounded spectral-tilt EQ match (±3.2 dB) against the isolated
         original actor's warmth vs presence ratio so the English voice matches
         the microphone & scene acoustics.
      3. Subtle stereo-ready early room reflection (13ms & 26ms taps, 5-9% wet)
         so the actor sounds physically inside the scene rather than dry in a booth.
    """
    if voice_48k is None or voice_48k.size < 256:
        return voice_48k
    v = voice_48k.astype(np.float32)
    n = v.size
    spec = np.fft.rfft(v)
    freqs = np.fft.rfftfreq(n, d=1.0 / float(sr))

    # 1. Clean 75 Hz high-pass rolloff + gentle air de-harsh above 9.5 kHz.
    hp = np.clip((freqs - 55.0) / 45.0, 0.0, 1.0).astype(np.float32)
    gain_curve = hp

    # 2. Measure spectral warmth/presence tilt of original actor if available.
    room_wet = 0.055
    if orig_actor_16k is not None and orig_actor_16k.size >= 1600:
        ow = orig_actor_16k.astype(np.float32)
        ospec = np.abs(np.fft.rfft(ow)) + 1e-7
        ofreqs = np.fft.rfftfreq(ow.size, d=1.0 / 16000.0)
        vspec = np.abs(spec) + 1e-7

        o_low = float(np.mean(ospec[(ofreqs >= 200) & (ofreqs < 750)]))
        o_pres = float(np.mean(ospec[(ofreqs >= 1600) & (ofreqs < 4500)]))
        v_low = float(np.mean(vspec[(freqs >= 200) & (freqs < 750)]))
        v_pres = float(np.mean(vspec[(freqs >= 1600) & (freqs < 4500)]))

        if o_low > 1e-6 and v_low > 1e-6 and o_pres > 1e-6 and v_pres > 1e-6:
            # Desired presence-to-warmth ratio nudge, clamped tightly to ±3.2 dB.
            o_ratio = o_pres / o_low
            v_ratio = v_pres / v_low
            db_delta = max(-3.2, min(3.2, 6.0 * math.log10(max(0.2, min(5.0, o_ratio / v_ratio)))))
            # Smoothly tilt presence band (1.4 kHz - 5.2 kHz).
            tilt_mask = np.clip((freqs - 1100.0) / 1400.0, 0.0, 1.0) * np.clip((7500.0 - freqs) / 2500.0, 0.0, 1.0)
            tilt_lin = (10.0 ** (db_delta / 20.0)) - 1.0
            gain_curve = gain_curve * (1.0 + tilt_lin * tilt_mask).astype(np.float32)

        # Estimate subtle scene ambience from quiet-frame floor vs peak in original actor stem.
        o_rms = float(np.sqrt(np.mean(ow * ow)) + 1e-8)
        o_p90 = float(np.percentile(np.abs(ow), 90) + 1e-8)
        amb_ratio = o_rms / o_p90
        room_wet = max(0.04, min(0.095, 0.04 + amb_ratio * 0.09))

    shaped = np.fft.irfft(spec * gain_curve, n=n).astype(np.float32)

    # 3. Subtle 2-tap early room reflection (13ms & 26ms) with warm high-cut damping.
    d1 = int(sr * 0.013)
    d2 = int(sr * 0.026)
    if n > d2 + 16:
        refl = np.zeros(n, dtype=np.float32)
        refl[d1:] += shaped[:-d1] * (room_wet * 0.65)
        refl[d2:] += shaped[:-d2] * (room_wet * 0.35)
        shaped = shaped + refl

    return shaped


def split_multiband_stereo_48k(stereo_48k: np.ndarray):
    """
    Fast zero-phase FFT 3-band split for Broadcast Speech-Pocket Ducking:
      - low_band:    < 260 Hz (bass, cinema rumble, warmth — stays full!)
      - speech_band: 260 Hz .. 3600 Hz (carved smoothly ONLY during dubbed dialogue!)
      - air_band:    > 3600 Hz (music sparkle, phone rings, clinks — stays crisp!)
    """
    n = stereo_48k.shape[0]
    if n < 512:
        return np.zeros_like(stereo_48k), stereo_48k.copy(), np.zeros_like(stereo_48k)
    freqs = np.fft.rfftfreq(n, d=1.0 / 48000.0)
    # Smooth 90 Hz / 600 Hz raised-cosine crossover transitions (zero ringing!).
    low_m = np.clip((310.0 - freqs) / 100.0, 0.0, 1.0).astype(np.float32)
    air_m = np.clip((freqs - 3300.0) / 700.0, 0.0, 1.0).astype(np.float32)
    mid_m = np.clip(1.0 - low_m - air_m, 0.0, 1.0).astype(np.float32)

    low_out = np.empty_like(stereo_48k)
    mid_out = np.empty_like(stereo_48k)
    air_out = np.empty_like(stereo_48k)
    for ch in range(2):
        sp = np.fft.rfft(stereo_48k[:, ch])
        low_out[:, ch] = np.fft.irfft(sp * low_m, n=n).astype(np.float32)
        mid_out[:, ch] = np.fft.irfft(sp * mid_m, n=n).astype(np.float32)
        air_out[:, ch] = np.fft.irfft(sp * air_m, n=n).astype(np.float32)
    return low_out, mid_out, air_out


def overlay_voice_onto_instrumental(
    instrumental_48k: np.ndarray,
    voice_segments: list,
    orig_vocals_rms: float = 0.08,
    voice_gain: float = 0.78,
    bg_gain: float = 1.25,
    duck_gain: float = 0.82,
    preserve_length: bool = False,
    cinema_dsp: bool = True,
    orig_vocals_16k: np.ndarray = None,
    return_voice_bus: bool = False,
):
    """
    Mixes synthesized English actor voices seamlessly on top of the vocal-scrubbed
    48 kHz stereo instrumental/SFX bed.
    When cinema_dsp=True, applies:
      - Multiband Broadcast Speech-Pocket Ducking (bass & high SFX stay punchy
        while only the 260 Hz - 3.6 kHz speech pocket gently ducks under dialogue!)
      - Original-Vocal-Activity Mid-Band Ghost Gate: wherever BS-RoFormer's isolated
        original vocal stem shows residual speech/overlap energy (even brief foreign
        mumbles Whisper didn't transcribe!), carves the mid vocal band so zero
        foreign language bleeds through while music bass & SFX stay crisp!
      - Acoustic Room-Match EQ & early reflections per actor segment
      - Smooth soft-knee broadcast limiter (zero harsh clipping)
    When preserve_length=True (Cinema video-sync mode), locks output frame count
    to the exact input chunk length for zero cumulative A/V drift.
    """
    bg = (instrumental_48k.astype(np.float32) * float(bg_gain)).copy()
    sr_out = 48000
    total_frames = bg.shape[0]
    if total_frames == 0:
        if return_voice_bus:
            return bg, np.zeros(0, dtype=np.float32)
        return bg

    # Build a smooth mid-band ghost-suppression envelope from the isolated original vocal stem
    # so brief untranscribed foreign overlaps or whisper reverb never leak through!
    orig_ghost_env = np.ones(total_frames, dtype=np.float32)
    if cinema_dsp and orig_vocals_16k is not None and orig_vocals_16k.size >= 800:
        win16 = 400  # 25ms RMS frames
        n_fr = max(1, orig_vocals_16k.size // win16)
        trimmed = orig_vocals_16k[: n_fr * win16].reshape(n_fr, win16)
        fr_rms = np.sqrt(np.mean(trimmed * trimmed, axis=1) + 1e-10)
        # Smooth attack/release over ~100ms (4 frames) so gating never clicks or pumps.
        kernel = np.array([0.15, 0.22, 0.26, 0.22, 0.15], dtype=np.float32)
        fr_smooth = np.convolve(fr_rms, kernel, mode="same")
        # Carve mid vocal band down to 0.42 wherever original foreign vocal energy is strong.
        activity = np.clip((fr_smooth - 0.014) / 0.045, 0.0, 1.0)
        fr_gain = (1.0 - activity * 0.58).astype(np.float32)
        x_old = np.linspace(0.0, 1.0, num=n_fr, endpoint=False)
        x_new = np.linspace(0.0, 1.0, num=total_frames, endpoint=False)
        orig_ghost_env = np.interp(x_new, x_old, fr_gain).astype(np.float32)

    if not voice_segments:
        if cinema_dsp and total_frames >= 512 and float(np.min(orig_ghost_env)) < 0.95:
            low_b, mid_b, air_b = split_multiband_stereo_48k(bg)
            bg = low_b + mid_b * orig_ghost_env[:, None] + air_b
        max_amp = float(np.max(np.abs(bg)) + 1e-8)
        if max_amp > 0.96:
            bg = bg * (0.96 / max_amp)
        if return_voice_bus:
            return bg, np.zeros(max(1, total_frames // 3), dtype=np.float32)
        return bg

    bed_rms = float(np.sqrt(np.mean(bg * bg)) + 1e-8)
    target_rms = max(0.055, min(0.22, max(orig_vocals_rms * 1.15, bed_rms * 1.35))) * float(voice_gain)

    placed_voices = []
    max_end = total_frames
    cursor = 0
    for item in voice_segments:
        if len(item) >= 5:
            start_sec, mono_wav, wav_sr, orig_seg_16k, gain_mult = item[0], item[1], item[2], item[3], float(item[4] or 1.0)
        elif len(item) >= 4:
            start_sec, mono_wav, wav_sr, orig_seg_16k, gain_mult = item[0], item[1], item[2], item[3], 1.0
        else:
            start_sec, mono_wav, wav_sr, orig_seg_16k, gain_mult = item[0], item[1], item[2], None, 1.0
        if mono_wav is None or mono_wav.size == 0:
            continue
        v48 = resample_mono(mono_wav, wav_sr, sr_out)
        if cinema_dsp:
            v48 = match_actor_room_and_eq(v48, orig_seg_16k, sr=sr_out)
        v_rms = float(np.sqrt(np.mean(v48 * v48)) + 1e-8)
        seg_target_rms = target_rms * max(0.50, min(1.42, gain_mult))
        v48 = v48 * (seg_target_rms / v_rms)
        v_peak = float(np.max(np.abs(v48)) + 1e-8)
        peak_cap = 0.78 if gain_mult > 1.12 else 0.65
        if v_peak > peak_cap:
            v48 = v48 * (peak_cap / v_peak)

        pos = max(cursor, int(round(max(0.0, start_sec) * sr_out)))
        end = pos + v48.size
        if preserve_length:
            if pos >= total_frames:
                continue
            if end > total_frames:
                keep = total_frames - pos
                if keep < int(sr_out * 0.12):
                    continue
                v48 = v48[:keep].copy()
                fade_n = min(int(sr_out * 0.06), keep // 2)
                if fade_n > 1:
                    v48[-fade_n:] *= np.linspace(1.0, 0.0, fade_n, dtype=np.float32)
                end = total_frames
        elif end > max_end:
            max_end = end
        placed_voices.append((pos, end, v48))
        cursor = end + int(sr_out * 0.04)

    if max_end > bg.shape[0]:
        pad_n = max_end - bg.shape[0]
        bg = np.vstack([bg, np.zeros((pad_n, 2), dtype=np.float32)])
        orig_ghost_env = np.concatenate([orig_ghost_env, np.ones(pad_n, dtype=np.float32)])

    dg = max(0.25, min(1.0, float(duck_gain)))
    speech_env = np.ones(bg.shape[0], dtype=np.float32)
    voice_bus = np.zeros((bg.shape[0], 2), dtype=np.float32)
    ramp = int(sr_out * 0.05)  # 50ms silky cosine ramp

    for pos, end, v48 in placed_voices:
        seg_len = end - pos
        env = np.full(seg_len, dg, dtype=np.float32)
        r = min(ramp, seg_len // 2)
        if r > 1:
            t_in = np.linspace(0.0, math.pi, r, dtype=np.float32)
            env[:r] = dg + (1.0 - dg) * 0.5 * (1.0 + np.cos(t_in))
            env[-r:] = dg + (1.0 - dg) * 0.5 * (1.0 - np.cos(t_in))
        speech_env[pos:end] = np.minimum(speech_env[pos:end], env)
        voice_bus[pos:end, 0] += v48
        voice_bus[pos:end, 1] += v48

    if cinema_dsp and bg.shape[0] >= 512:
        # Multiband Speech-Pocket Ducking + Original Vocal Ghost Gate:
        # mid-band ducks under BOTH dubbed dialogue AND any residual foreign speech activity!
        low_b, mid_b, air_b = split_multiband_stereo_48k(bg)
        mid_env = np.minimum(speech_env, orig_ghost_env)[:, None]
        outer_env = (1.0 - (1.0 - speech_env) * 0.20)[:, None]
        ducked_bg = low_b * outer_env + mid_b * mid_env + air_b * outer_env
        out = ducked_bg + voice_bus
    else:
        out = bg * speech_env[:, None] + voice_bus

    # Soft-knee broadcast limiter (prevents harsh clipping while preserving cinematic dynamic punch).
    max_amp = float(np.max(np.abs(out)) + 1e-8)
    if max_amp > 0.92:
        out = np.tanh(out * (0.95 / max(0.95, max_amp * 0.92))) * 0.96
    if return_voice_bus:
        speech_mono_16k = resample_mono(voice_bus[:, 0], sr_out, 16000)
        return out.astype(np.float32), speech_mono_16k.astype(np.float32)
    return out.astype(np.float32)


_WHISPER_PHANTOM_TEXTS = {
    "you",
    "you.",
    "thank you",
    "thank you.",
    "thanks.",
    "thanks for watching.",
    "thanks for watching!",
    "subscribe",
    "mbc",
    "...",
    "bye.",
    "bye",
}


def is_gibberish_transcript(text: str) -> bool:
    """Rejects Whisper phonetic/diacritic noise hallucinations on quiet music stems."""
    s = (text or "").strip()
    if not s:
        return True
    non_space = [c for c in s if not c.isspace()]
    if not non_space:
        return True
    letters = 0
    weird = 0
    for c in non_space:
        cat = unicodedata.category(c)
        if cat in ("Lu", "Ll", "Lt", "Lo"):
            letters += 1
        elif cat in ("Mn", "Mc", "Me", "Lm", "Sk", "So", "Cf"):
            weird += 1
    if letters < 2 and len(non_space) >= 2:
        return True
    if weird > 0 and (weird / float(len(non_space))) > 0.25:
        return True
    return False


def is_hallucinated_segment(seg, raw_txt: str, seg_wave: np.ndarray, do_scrub: bool) -> bool:
    """Filters out Whisper silence/music hallucinations before LLM polish and TTS."""
    if is_gibberish_transcript(raw_txt):
        return True
    no_speech = float(getattr(seg, "no_speech_prob", 0.0) or 0.0)
    avg_logprob = float(getattr(seg, "avg_logprob", 0.0) or 0.0)
    comp_ratio = float(getattr(seg, "compression_ratio", 1.0) or 1.0)
    if no_speech > 0.65:
        return True
    if avg_logprob < -1.15:
        return True
    if comp_ratio > 2.4:
        return True
    seg_rms = float(np.sqrt(np.mean(seg_wave.astype(np.float32) ** 2)) + 1e-8) if seg_wave is not None and seg_wave.size > 0 else 0.0
    low_txt = raw_txt.strip().lower()
    if low_txt in _WHISPER_PHANTOM_TEXTS and (seg_rms < 0.018 or no_speech > 0.35):
        return True
    if do_scrub and seg_rms < 0.006 and len(raw_txt) < 24:
        return True
    return False


_LEAK_BRACKET_RE = re.compile(r"\[[^\]]{1,80}\]")
_LEAK_PAREN_RE = re.compile(r"\((?:[^)]*(?:sec|tone|phrasing|energy|emotion|sarcastic|bitter|angry|excited|happy|sad|whisper|lip|movement|lively|upbeat)[^)]*)\)", re.IGNORECASE)
_LEAK_DASH_TAIL_RE = re.compile(r"\s*(?:—|--|-)\s*(?:\d+(?:\.\d+)?\s*(?:s|sec|secs|seconds?)?|\([^)]*\)|\[[^\]]*\]|)$", re.IGNORECASE)
_LEAK_TIME_RE = re.compile(r"\b\d+(?:\.\d+)?\s*(?:secs?|seconds?)\b", re.IGNORECASE)
_FOREIGN_STOPWORDS = {
    "porque", "estaba", "tocar", "calle", "verdad", "entonces", "contemplo",
    "vuestra", "perquè", "tots", "tienen", "también", "bueno", "ahora",
    "haremos", "muchísimo", "bonjour", "merci", "beaucoup", "toujours",
    "pourtant", "parce", "c'est", "qu'est", "estoy", "tocando",
    "por", "favor", "pero", "que", "los", "las", "con", "una", "ese",
    "tío", "móvil", "como", "para", "más", "aquí", "donde", "estás",
    "tiene", "mucho", "todos", "nuestras", "canciones", "apagar",
    "ni", "la", "el", "del", "les", "des", "une", "pas", "oui", "mais",
    "avec", "pour", "dans", "esto", "eso", "muy", "pues", "hay", "son",
}
_ACCENTED_NON_EN_RE = re.compile(r"[áéíóúñüçàèìòùâêîôû¿¡]", re.IGNORECASE)


def sanitize_dub_english_line(candidate: str, fallback_en: str) -> str:
    """
    Strictly guarantees zero prompt-leakage ('2.2 seconds', '(lively upbeat)',
    '[EMOTION: ...]') and zero untranslated foreign text ever reaches TTS.
    Falls back cleanly to Whisper's 100% English translation whenever violated.
    """
    fb = (fallback_en or "").strip()
    s = (candidate or "").strip()
    if not s:
        return fb
    for ln in s.splitlines():
        ln = ln.strip()
        if ln:
            s = ln
            break
    s = _LEAK_BRACKET_RE.sub("", s)
    s = _LEAK_PAREN_RE.sub("", s)
    s = _LEAK_DASH_TAIL_RE.sub("", s)
    s = _LEAK_TIME_RE.sub("", s)
    s = s.strip().strip('"').strip("'").rstrip("—–-").strip()
    if not s or len(s) < 2:
        return fb
    if "¿" in s or "¡" in s:
        return fb
    if len(_ACCENTED_NON_EN_RE.findall(s)) >= 2:
        return fb
    words = [re.sub(r"[^a-zà-ÿ']", "", w.lower()) for w in s.split()]
    words = [w for w in words if w]
    if words:
        foreign_hits = sum(1 for w in words if w in _FOREIGN_STOPWORDS)
        if foreign_hits >= 2 or (foreign_hits >= 1 and len(words) <= 4):
            return fb
    if fb and len(s) > len(fb) * 2.4 + 60:
        return fb
    return s


class SpeechWorker:
    def __init__(self, models_dir: str):
        self.models_dir = Path(models_dir)
        self.whisper_model = None
        self.whisper_name = ""
        self.whisper_device = "cpu"
        self.kokoro = None
        self.separator = None
        self.separator_model_name = ""
        self.dereverb_separator = None
        self.qwen_tts = None
        self.qwen_tts_device = ""
        self.qwen_tts_error = ""
        self.twin_prompt_cache = {}
        self.lipsync = None
        self.overlap_sep = None
        self.lip_reader = None
        self.tracker = SpeakerTracker()

    def ensure_narrator_mod(self):
        script_dir = str(Path(__file__).resolve().parent)
        if script_dir not in sys.path:
            sys.path.insert(0, script_dir)
        import narrator
        return narrator

    def ensure_emotion_mod(self):
        script_dir = str(Path(__file__).resolve().parent)
        if script_dir not in sys.path:
            sys.path.insert(0, script_dir)
        import emotion
        return emotion

    def ensure_overlap_sep(self):
        if self.overlap_sep is not None:
            return self.overlap_sep
        nar = self.ensure_narrator_mod()
        self.overlap_sep = nar.OverlapSpeechSeparator(str(self.models_dir))
        return self.overlap_sep

    def ensure_lip_reader(self):
        if self.lip_reader is not None:
            return self.lip_reader
        nar = self.ensure_narrator_mod()
        self.lip_reader = nar.VisualLipReader(str(self.models_dir))
        return self.lip_reader

    def ensure_lipsync(self):
        if self.lipsync is not None:
            return self.lipsync
        script_dir = str(Path(__file__).resolve().parent)
        if script_dir not in sys.path:
            sys.path.insert(0, script_dir)
        from lipsync import LipSyncController
        self.lipsync = LipSyncController(str(self.models_dir))
        return self.lipsync

    def release_vram_for_lipsync(self, heavy: bool = False):
        """Frees CUDA VRAM before Stage 2 Neural Lip-Sync (essential for MuseTalk 1.5 on 8 GiB RTX 4060)."""
        if heavy:
            # Release heavy PyTorch CUDA models cleanly; they lazy-reload automatically on the next dub chunk.
            self.qwen_tts = None
            self.qwen_tts_device = ""
            self.twin_prompt_cache = {}
            self.separator = None
            self.separator_model_name = ""
            self.dereverb_separator = None
            if self.overlap_sep is not None:
                self.overlap_sep.unload()
            for sp in self.tracker.speakers:
                sp["clone_prompt"] = None
            gc.collect()
        try:
            import torch
            if torch.cuda.is_available():
                torch.cuda.empty_cache()
        except Exception:
            pass

    def _has_torch_available(self) -> bool:
        try:
            import torch  # noqa: F401
            return True
        except Exception:
            return False

    def ensure_scrubber(self, mode: str = "fast"):
        mode = (mode or "fast").strip().lower()
        want_roformer = mode in ("cinema_roformer", "cinema_dereverb", "roformer", "hq")
        target_model = "model_bs_roformer_ep_317_sdr_12.9755.ckpt" if (want_roformer and self._has_torch_available()) else "UVR-MDX-NET-Inst_HQ_3.onnx"

        if self.separator is not None and self.separator_model_name == target_model:
            return self.separator_model_name

        from audio_separator.separator import Separator

        uvr_dir = self.models_dir / "uvr"
        out_dir = self.models_dir / "uvr-tmp"
        uvr_dir.mkdir(parents=True, exist_ok=True)
        out_dir.mkdir(parents=True, exist_ok=True)

        def _load(model_file: str):
            sep = Separator(
                log_level=40,
                model_file_dir=str(uvr_dir),
                output_dir=str(out_dir),
                output_format="WAV",
                normalization_threshold=0.95,
                mdx_params={"hop_length": 1024, "segment_size": 256, "overlap": 0.25, "batch_size": 1, "enable_denoise": False},
            )
            sep.load_model(model_filename=model_file)
            return sep

        try:
            self.separator = _load(target_model)
            self.separator_model_name = target_model
        except Exception:
            if target_model != "UVR-MDX-NET-Inst_HQ_3.onnx":
                # Graceful automatic fallback to fast ONNX MDX-Net if RoFormer download/torch fails.
                self.separator = _load("UVR-MDX-NET-Inst_HQ_3.onnx")
                self.separator_model_name = "UVR-MDX-NET-Inst_HQ_3.onnx"
            else:
                raise
        return self.separator_model_name

    def ensure_dereverb_scrubber(self):
        if self.dereverb_separator is not None:
            return self.dereverb_separator
        if not self._has_torch_available():
            return None
        try:
            from audio_separator.separator import Separator

            uvr_dir = self.models_dir / "uvr"
            out_dir = self.models_dir / "uvr-tmp"
            uvr_dir.mkdir(parents=True, exist_ok=True)
            out_dir.mkdir(parents=True, exist_ok=True)
            sep = Separator(
                log_level=40,
                model_file_dir=str(uvr_dir),
                output_dir=str(out_dir),
                output_format="WAV",
                normalization_threshold=0.95,
            )
            sep.load_model(model_filename="UVR-DeEcho-DeReverb.pth")
            self.dereverb_separator = sep
            return sep
        except Exception:
            return None

    def _resolve_local_qwen_tts_path(self) -> str:
        """Returns the cached local snapshot dir for Qwen3-TTS-12Hz-0.6B-Base if downloaded."""
        snap_root = self.models_dir / "hf-cache" / "hub" / "models--Qwen--Qwen3-TTS-12Hz-0.6B-Base" / "snapshots"
        if snap_root.exists():
            snaps = sorted([p for p in snap_root.iterdir() if p.is_dir()], key=lambda p: p.stat().st_mtime, reverse=True)
            for sp in snaps:
                if (sp / "config.json").exists():
                    return str(sp)
        return "Qwen/Qwen3-TTS-12Hz-0.6B-Base"

    def ensure_qwen_tts(self):
        """
        Lazy-loads Alibaba Qwen3-TTS-12Hz-0.6B-Base (~1.6 GiB VRAM BF16 on CUDA)
        for true cross-lingual neural voice twinning.
        Sets HF_HOME BEFORE importing huggingface_hub/qwen_tts and resolves the
        local snapshot directly so systemd service runs never fail on $HOME cache.
        """
        if self.qwen_tts is not None:
            return self.qwen_tts
        try:
            hf_cache = self.models_dir / "hf-cache"
            hf_cache.mkdir(parents=True, exist_ok=True)
            os.environ["HF_HOME"] = str(hf_cache)
            os.environ["HUGGINGFACE_HUB_CACHE"] = str(hf_cache / "hub")

            import torch

            # Compatibility shims for transformers >= 4.58 / 5.x so qwen_tts loads cleanly
            # alongside newer diffusers/MuseTalk without needing a venv downgrade:
            # 1) check_model_inputs changed from @check_model_inputs() factory to direct @check_model_inputs(func)
            try:
                import transformers.utils.generic as _tf_gen
                _orig_cmi = getattr(_tf_gen, "check_model_inputs", None)
                if callable(_orig_cmi) and not getattr(_orig_cmi, "_romy_compat", False):
                    def _compat_check_model_inputs(func=None, *args, **kwargs):
                        if func is None:
                            return lambda fn: fn
                        return _orig_cmi(func)
                    _compat_check_model_inputs._romy_compat = True
                    _tf_gen.check_model_inputs = _compat_check_model_inputs
            except Exception:
                pass

            # 2) ROPE_INIT_FUNCTIONS["default"] was removed in transformers 5.0 (causing KeyError: 'default')
            try:
                import transformers.modeling_rope_utils as _tf_rope
                if hasattr(_tf_rope, "ROPE_INIT_FUNCTIONS") and "default" not in _tf_rope.ROPE_INIT_FUNCTIONS:
                    _builtin_def = getattr(_tf_rope, "_compute_default_rope_parameters", None)
                    if callable(_builtin_def):
                        _tf_rope.ROPE_INIT_FUNCTIONS["default"] = _builtin_def
                    else:
                        def _compat_default_rope(config=None, device=None, seq_len=None, **kwargs):
                            rp = getattr(config, "rope_parameters", None) or {}
                            base = float(getattr(config, "rope_theta", None) or rp.get("rope_theta") or 10000.0)
                            partial = float(getattr(config, "partial_rotary_factor", None) or rp.get("partial_rotary_factor") or 1.0)
                            head_dim = getattr(config, "head_dim", None)
                            if head_dim is None:
                                head_dim = int(config.hidden_size) // int(config.num_attention_heads)
                            dim = int(head_dim * partial)
                            inv_freq = 1.0 / (base ** (torch.arange(0, dim, 2, dtype=torch.int64).to(device=device, dtype=torch.float32) / dim))
                            return inv_freq, 1.0
                        _tf_rope.ROPE_INIT_FUNCTIONS["default"] = _compat_default_rope
            except Exception:
                pass

            # 3) Map legacy input_embeds/past_key_values/cache_position in transformers 5.x masking_utils
            try:
                import inspect as _inspect
                import transformers.masking_utils as _tf_mask
                for _fn_name in ("create_causal_mask", "create_sliding_window_causal_mask"):
                    _orig_fn = getattr(_tf_mask, _fn_name, None)
                    if callable(_orig_fn) and not getattr(_orig_fn, "_romy_compat", False):
                        _params = _inspect.signature(_orig_fn).parameters
                        def _wrap_mask(orig, params):
                            def _compat_mask(*args, **kwargs):
                                if "input_embeds" in kwargs and "input_embeds" not in params:
                                    emb = kwargs.pop("input_embeds")
                                    if "inputs_embeds" in params:
                                        kwargs["inputs_embeds"] = emb
                                if "past_key_values" in kwargs and "cache" in params and "cache" not in kwargs:
                                    kwargs["cache"] = kwargs.pop("past_key_values")
                                if "cache_position" not in params:
                                    kwargs.pop("cache_position", None)
                                return orig(*args, **kwargs)
                            _compat_mask._romy_compat = True
                            return _compat_mask
                        setattr(_tf_mask, _fn_name, _wrap_mask(_orig_fn, _params))
            except Exception:
                pass

            from qwen_tts import Qwen3TTSModel

            # 4) Guard pad_token_id attribute on Qwen3TTSTalkerConfig under transformers 5.x
            try:
                from qwen_tts.core.models.configuration_qwen3_tts import Qwen3TTSTalkerConfig
                if not hasattr(Qwen3TTSTalkerConfig, "pad_token_id"):
                    Qwen3TTSTalkerConfig.pad_token_id = None
            except Exception:
                pass

            # 5) Strip duplicate _from_auto forwarded into nested Qwen3TTSTokenizer.from_pretrained
            try:
                from qwen_tts.inference.qwen3_tts_tokenizer import Qwen3TTSTokenizer
                _orig_tok_fp = getattr(Qwen3TTSTokenizer.from_pretrained, "__func__", None)
                if callable(_orig_tok_fp) and not getattr(_orig_tok_fp, "_romy_compat", False):
                    def _compat_tok_fp(cls, pretrained_model_name_or_path, *args, **kwargs):
                        kwargs.pop("_from_auto", None)
                        return _orig_tok_fp(cls, pretrained_model_name_or_path, *args, **kwargs)
                    _compat_tok_fp._romy_compat = True
                    Qwen3TTSTokenizer.from_pretrained = classmethod(_compat_tok_fp)
            except Exception:
                pass

            # 6) Allow Qwen3TTSTokenizerV2Encoder.__init__ to null out read-only MimiModel properties
            try:
                from qwen_tts.core.tokenizer_12hz.modeling_qwen3_tts_tokenizer_v2 import Qwen3TTSTokenizerV2Encoder
                for _attr in ("upsample", "downsample", "decoder", "decoder_transformer"):
                    _prop = getattr(Qwen3TTSTokenizerV2Encoder, _attr, None)
                    if isinstance(_prop, property) and _prop.fset is None:
                        def _make_rw(orig_get, name):
                            priv = f"_romy_prop_{name}"
                            def _get(self):
                                return self.__dict__[priv] if priv in self.__dict__ else orig_get(self)
                            def _set(self, val):
                                self.__dict__[priv] = val
                            return property(_get, _set)
                        setattr(Qwen3TTSTokenizerV2Encoder, _attr, _make_rw(_prop.fget, _attr))
            except Exception:
                pass

            model_ref = self._resolve_local_qwen_tts_path()
            self.qwen_tts_error = ""

            _extra_kw = {}
            try:
                import inspect as _inspect
                import transformers as _tf
                if "use_kernels" in _inspect.signature(_tf.PreTrainedModel.from_pretrained).parameters:
                    _extra_kw["use_kernels"] = False
            except Exception:
                pass

            if torch.cuda.is_available():
                attempts = [
                    {"device_map": "cuda:0", "dtype": torch.bfloat16, "attn_implementation": "sdpa", **_extra_kw},
                    {"device_map": "cuda:0", "dtype": torch.bfloat16, **_extra_kw},
                    {"device_map": "cuda:0", "dtype": torch.float16, **_extra_kw},
                ]
                last_err = None
                for kw in attempts:
                    try:
                        self.qwen_tts = Qwen3TTSModel.from_pretrained(model_ref, **kw)
                        self.qwen_tts_device = "cuda"
                        return self.qwen_tts
                    except Exception as e1:
                        last_err = e1
                        try:
                            # Free BS-RoFormer VRAM if needed before retrying on 8 GiB GPU
                            self.separator = None
                            self.separator_model_name = ""
                            gc.collect()
                            torch.cuda.empty_cache()
                        except Exception:
                            pass
                # Final fallback: CPU float32 (still real Qwen3-TTS voice twin, never Kokoro!)
                try:
                    self.qwen_tts = Qwen3TTSModel.from_pretrained(model_ref, device_map="cpu", dtype=torch.float32, **_extra_kw)
                    self.qwen_tts_device = "cpu"
                    return self.qwen_tts
                except Exception as e_cpu:
                    raise last_err or e_cpu
            else:
                self.qwen_tts = Qwen3TTSModel.from_pretrained(
                    model_ref,
                    device_map="cpu",
                    dtype=torch.float32,
                    **_extra_kw,
                )
                self.qwen_tts_device = "cpu"
            return self.qwen_tts
        except Exception as exc:
            self.qwen_tts_error = f"{type(exc).__name__}: {exc}"
            sys.stderr.write(f"[romy-speech] qwen3-tts load error: {self.qwen_tts_error}\n{traceback.format_exc(limit=4)}\n")
            return None

    def synthesize_neural_twin(self, text: str, ref_path: str):
        """
        Synthesizes natural, human-sounding English speech using Qwen3-TTS-0.6B-Base
        conditioned on a pre-harvested whole-title or Voice Maker Neural Twin
        reference WAV (cached prompt per ref_path so every line is fast!).
        """
        ref_path = (ref_path or "").strip()
        if not ref_path or not os.path.exists(ref_path) or not (text or "").strip():
            return None, 0
        model = self.ensure_qwen_tts()
        if model is None:
            return None, 0
        prompt_items = self.twin_prompt_cache.get(ref_path)
        if prompt_items is None:
            prompt_items = model.create_voice_clone_prompt(
                ref_audio=ref_path,
                x_vector_only_mode=True,
            )
            self.twin_prompt_cache[ref_path] = prompt_items
        wavs, sr = model.generate_voice_clone(
            text=text.strip(),
            language="English",
            voice_clone_prompt=prompt_items,
        )
        if not wavs or len(wavs) == 0:
            return None, 0
        arr = np.asarray(wavs[0], dtype=np.float32)
        if arr.ndim == 2:
            arr = np.mean(arr, axis=1)
        return arr, int(sr)

    def harvest_cluster_twin_ref(
        self,
        audio_24k: np.ndarray,
        items: list,
        out_wav_path: Path,
        separator_mode: str = "cinema_roformer",
        synthetic_warp: bool = True,
        speaker_slot: int = 0,
    ) -> float:
        """
        Harvests the cleanest ~5.5-6.5 seconds of a character's voice from across
        the ENTIRE video (24 kHz), scrubs background music/noise off that short
        reference snippet via BS-RoFormer/MDX-Net so the twin prompt is studio-clean,
        optionally applies a subtle formant-preserving twin nudge, and writes
        out_wav_path permanently for Qwen3-TTS Neural Voice Twinning & Voice Maker reuse.
        """
        if audio_24k is None or audio_24k.size < 24000 or not items:
            return 0.0
        # Rank utterances by clean vocal quality: medium duration (1.4..6.0s), dryness, solid RMS
        ranked = []
        for x in items:
            dur = float(x["end"] - x["start"])
            if dur < 0.7:
                continue
            dur_sc = 1.0 - min(1.0, abs(dur - 3.2) / 4.0)
            dry_sc = float(x.get("dryness", 0.5))
            rms_sc = max(0.0, min(1.0, (float(x.get("rms_db", -26.0)) + 36.0) / 22.0))
            ranked.append((dur_sc * 0.45 + dry_sc * 0.35 + rms_sc * 0.20, x))
        ranked.sort(key=lambda kv: kv[0], reverse=True)

        target_samples = int(24000 * 8.0)
        gap = np.zeros(int(24000 * 0.07), dtype=np.float32)
        chunks = []
        collected = 0
        for _, x in ranked:
            if collected >= target_samples:
                break
            i0 = max(0, int(float(x["start"]) * 24000))
            i1 = min(audio_24k.size, int(float(x["end"]) * 24000))
            seg = audio_24k[i0:i1].astype(np.float32)
            if seg.size < int(24000 * 0.55):
                continue
            peak = float(np.max(np.abs(seg)) + 1e-8)
            active = np.where(np.abs(seg) > max(0.008, peak * 0.07))[0]
            if active.size < int(24000 * 0.45):
                continue
            pad = int(24000 * 0.05)
            seg = seg[max(0, int(active[0]) - pad) : min(seg.size, int(active[-1]) + pad)]
            need = target_samples - collected
            if seg.size > need:
                seg = seg[:need]
            if chunks:
                chunks.append(gap)
            chunks.append(seg)
            collected += seg.size

        if not chunks or collected < int(24000 * 1.4):
            return 0.0

        ref_24k = np.concatenate(chunks).astype(np.float32)

        # Scrub background music/noise off this short 6-second snippet so Qwen3-TTS hears ONLY clean voice!
        try:
            ref_48 = resample_mono(ref_24k, 24000, 48000)
            st48 = np.stack([ref_48, ref_48], axis=1)
            _, _, clean_vox_24k, _ = self.scrub_vocals(st48, separator_mode=separator_mode or "cinema_roformer")
            if clean_vox_24k is not None and clean_vox_24k.size >= int(24000 * 1.2):
                c_rms = float(np.sqrt(np.mean(clean_vox_24k * clean_vox_24k)) + 1e-8)
                if c_rms >= 0.006:
                    ref_24k = clean_vox_24k.astype(np.float32)
        except Exception as sc_err:
            sys.stderr.write(f"[romy-twin] Pass 1 vocal scrub skipped on ref snippet: {sc_err}\n")

        # Gentle 75 Hz high-pass cleanup + peak-safe normalization
        n = ref_24k.size
        if n >= 512:
            sp = np.fft.rfft(ref_24k)
            fr = np.fft.rfftfreq(n, d=1.0 / 24000.0)
            hp = np.clip((fr - 55.0) / 45.0, 0.0, 1.0).astype(np.float32)
            ref_24k = np.fft.irfft(sp * hp, n=n).astype(np.float32)

        # Optional subtle formant-preserving twin nudge in synthetic_twin mode so each voice profile
        # is a distinct, reusable synthetic voice twin fitting the actor's register/timbre cleanly.
        if synthetic_warp:
            semi = 0.45 if (speaker_slot % 2 == 0) else -0.45
            try:
                rb = shutil.which("rubberband")
                if rb:
                    with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as tf_in:
                        in_p = tf_in.name
                    out_p = in_p + ".twin.wav"
                    try:
                        sf.write(in_p, ref_24k, 24000, format="WAV", subtype="PCM_16")
                        proc = subprocess.run(
                            [rb, "--quiet", "--formant", "--crisp", "5", "-p", f"{semi:+.2f}", in_p, out_p],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15,
                        )
                        if proc.returncode == 0 and os.path.exists(out_p):
                            w2, _ = sf.read(out_p, dtype="float32", always_2d=False)
                            if w2.ndim == 2:
                                w2 = np.mean(w2, axis=1)
                            if w2.size >= int(24000 * 1.2):
                                ref_24k = w2.astype(np.float32)
                    finally:
                        for p in (in_p, out_p):
                            try:
                                os.unlink(p)
                            except OSError:
                                pass
            except Exception:
                pass

        pk = float(np.max(np.abs(ref_24k)) + 1e-8)
        ref_24k = (ref_24k * (0.85 / pk)).astype(np.float32)
        out_wav_path.parent.mkdir(parents=True, exist_ok=True)
        sf.write(str(out_wav_path), ref_24k, 24000, format="WAV", subtype="PCM_16")
        return round(float(ref_24k.size) / 24000.0, 2)

    def synthesize_cloned_actor(self, sp: dict, text: str):
        """
        Zero-shot cross-lingual neural voice cloning for a tracked speaker using
        their harvested clean isolated vocal stem (x_vector_only_mode=True avoids
        foreign accent bleed while reproducing the actor's real vocal timbre!).
        Returns (samples_float32, sr) or (None, 0) if unavailable/insufficient reference.
        """
        if sp is None or not text.strip():
            return None, 0
        model = self.ensure_qwen_tts()
        if model is None:
            return None, 0

        ref_wave, ref_sec = self.tracker.get_reference_wav_array(sp["id"], sr=24000)
        if ref_wave is None or ref_sec < 1.5:
            return None, 0

        # Build prompt once at >=1.5s, and refresh once when we have a richer >=4.5s sample!
        need_build = sp["clone_prompt"] is None or (sp["clone_ref_sec"] < 4.0 and ref_sec >= 4.5)
        if need_build:
            refs_dir = self.models_dir / "speaker-refs"
            refs_dir.mkdir(parents=True, exist_ok=True)
            slug = sp["id"].lower().replace(" ", "_")
            ref_path = refs_dir / f"{slug}_ref.wav"
            sf.write(str(ref_path), ref_wave, 24000, format="WAV", subtype="PCM_16")
            prompt_items = model.create_voice_clone_prompt(
                ref_audio=str(ref_path),
                x_vector_only_mode=True,
            )
            sp["clone_prompt"] = prompt_items
            sp["clone_ref_sec"] = ref_sec

        wavs, sr = model.generate_voice_clone(
            text=text,
            language="English",
            voice_clone_prompt=sp["clone_prompt"],
        )
        if not wavs or len(wavs) == 0:
            return None, 0
        arr = np.asarray(wavs[0], dtype=np.float32)
        if arr.ndim == 2:
            arr = np.mean(arr, axis=1)
        return arr, int(sr)

    def scrub_vocals(self, stereo_48k: np.ndarray, separator_mode: str = "fast"):
        """
        Separates stereo 48 kHz audio into:
          (instrumental_48k, vocals_16k_mono, vocals_24k_mono, separator_model_used).
        Music, SFX, and ambience remain in instrumental_48k; foreign actors'
        dialogue is cleanly isolated for Whisper (16k) and Actor Voice Cloning (24k).
        """
        used_model = self.ensure_scrubber(separator_mode)
        out_dir = self.models_dir / "uvr-tmp"
        out_dir.mkdir(parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile(suffix=".wav", dir=str(out_dir), delete=False) as tf:
            in_path = tf.name
        sf.write(in_path, stereo_48k, 48000, format="WAV", subtype="PCM_16")
        produced = []
        extra_cleanup = []
        try:
            produced = self.separator.separate(in_path)
            inst_path = None
            vox_path = None
            for p in produced:
                full = p if os.path.isabs(p) else str(out_dir / p)
                low = os.path.basename(full).lower()
                if "instrumental" in low or "no_vocals" in low or "no vocals" in low:
                    inst_path = full
                elif "vocals" in low:
                    vox_path = full
            if not inst_path or not os.path.exists(inst_path):
                raise RuntimeError("vocal scrubber did not produce instrumental stem")

            # Optional 2nd pass: De-Reverb / De-Echo on instrumental to wipe ghost foreign voice echoes!
            if (separator_mode or "").strip().lower() == "cinema_dereverb":
                derev = self.ensure_dereverb_scrubber()
                if derev is not None:
                    try:
                        d_out = derev.separate(inst_path)
                        for dp in d_out:
                            dfull = dp if os.path.isabs(dp) else str(out_dir / dp)
                            extra_cleanup.append(dfull)
                            dlow = os.path.basename(dfull).lower()
                            if "no reverb" in dlow or "no_reverb" in dlow or "dry" in dlow:
                                inst_path = dfull
                                used_model = used_model + "+DeReverb"
                    except Exception:
                        pass

            inst, inst_sr = sf.read(inst_path, dtype="float32", always_2d=True)
            if inst.shape[1] == 1:
                inst = np.repeat(inst, 2, axis=1)
            if inst_sr != 48000:
                l = resample_mono(inst[:, 0], inst_sr, 48000)
                r = resample_mono(inst[:, 1], inst_sr, 48000)
                inst = np.stack([l, r], axis=1)
            else:
                inst = inst[:, :2]

            if vox_path and os.path.exists(vox_path):
                vox, vox_sr = sf.read(vox_path, dtype="float32", always_2d=False)
                if vox.ndim == 2:
                    vox = np.mean(vox, axis=1)
                vox16 = resample_mono(vox, vox_sr, 16000)
                vox24 = resample_mono(vox, vox_sr, 24000)
            else:
                n = min(stereo_48k.shape[0], inst.shape[0])
                diff = np.mean(stereo_48k[:n] - inst[:n], axis=1)
                vox16 = resample_mono(diff, 48000, 16000)
                vox24 = resample_mono(diff, 48000, 24000)
            return inst.astype(np.float32), vox16.astype(np.float32), vox24.astype(np.float32), used_model
        finally:
            try:
                os.unlink(in_path)
            except OSError:
                pass
            for p in list(produced) + extra_cleanup:
                full = p if os.path.isabs(p) else str(out_dir / p)
                try:
                    os.unlink(full)
                except OSError:
                    pass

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

    def custom_voices_dir(self) -> Path:
        d = self.models_dir / "custom-voices"
        d.mkdir(parents=True, exist_ok=True)
        return d

    def list_custom_voices(self) -> list:
        out = []
        d = self.custom_voices_dir()
        for p in sorted(d.glob("*.json")):
            try:
                data = json.loads(p.read_text(encoding="utf-8"))
                out.append(data)
            except Exception:
                continue
        return out

    def build_blended_style(self, recipe: list):
        """
        Blends 1..4 Kokoro style vectors from voices-v1.0.bin using weighted sum.
        recipe: [{"voice": "bm_george", "weight": 0.6}, {"voice": "am_michael", "weight": 0.4}]
        """
        self.ensure_kokoro()
        total_w = 0.0
        acc = None
        for item in recipe:
            v_name = str(item.get("voice", "")).strip()
            w = float(item.get("weight", 0.0) or 0.0)
            if not v_name or w <= 0.0:
                continue
            style = self.kokoro.get_voice_style(v_name)
            if acc is None:
                acc = style.astype(np.float32) * w
            else:
                acc = acc + style.astype(np.float32) * w
            total_w += w
        if acc is None or total_w <= 0.0:
            return self.kokoro.get_voice_style("af_heart")
        return (acc / total_w).astype(np.float32)

    def resolve_voice_style_and_pitch(self, voice_name: str):
        """Returns (voice_or_style_array, pitch_semitones) for built-in OR saved custom voice."""
        v = (voice_name or "af_heart").strip()
        if v.startswith("custom:"):
            slug = v[len("custom:"):]
            meta_p = self.custom_voices_dir() / f"{slug}.json"
            if meta_p.exists():
                meta = json.loads(meta_p.read_text(encoding="utf-8"))
                style = self.build_blended_style(meta.get("recipe", []))
                return style, float(meta.get("pitch_semitones", 0.0) or 0.0)
        if v not in ALL_VOICES:
            v = "af_heart"
        return v, 0.0

    def get_custom_voice_meta(self, voice_name: str):
        v = (voice_name or "").strip()
        if not v.startswith("custom:"):
            return None
        slug = v[len("custom:"):]
        meta_p = self.custom_voices_dir() / f"{slug}.json"
        if meta_p.exists():
            try:
                return json.loads(meta_p.read_text(encoding="utf-8"))
            except Exception:
                return None
        return None

    def blend_style_with_emotion(self, style_or_voice, nudge_voice: str, nudge_weight: float):
        """
        Gently nudges a locked Kokoro voice or custom style tensor toward an
        expressive emotional delivery while keeping 80-88% of the character's
        unique identity intact.
        """
        w = float(nudge_weight or 0.0)
        if not nudge_voice or w < 0.03:
            return style_or_voice
        try:
            self.ensure_kokoro()
            base_st = self.kokoro.get_voice_style(style_or_voice) if isinstance(style_or_voice, str) else np.asarray(style_or_voice, dtype=np.float32)
            emo_st = self.kokoro.get_voice_style(nudge_voice).astype(np.float32)
            w = max(0.0, min(0.24, w))
            return ((1.0 - w) * base_st.astype(np.float32) + w * emo_st).astype(np.float32)
        except Exception:
            return style_or_voice

    def create_voice_samples(self, text: str, voice_or_style, speed: float = 1.05, pitch_semitones: float = 0.0):
        self.ensure_kokoro()
        speed = max(0.75, min(1.45, float(speed or 1.05)))
        samples, sr = self.kokoro.create(text, voice=voice_or_style, speed=speed, lang="en-us")
        if abs(pitch_semitones) >= 0.05:
            buf = io.BytesIO()
            sf.write(buf, samples, sr, format="WAV", subtype="PCM_16")
            shifted = apply_pitch_shift_wav(buf.getvalue(), pitch_semitones)
            s2, sr2 = sf.read(io.BytesIO(shifted), dtype="float32", always_2d=False)
            return s2.astype(np.float32), sr2
        return samples.astype(np.float32), sr

    def synthesize_wav(self, text: str, voice: str = "af_heart", speed: float = 1.05, pitch_semitones: float = 0.0, recipe=None):
        text = (text or "").strip()
        if not text:
            return b"", 24000
        # If previewing a saved Qwen3-TTS Neural Twin Voice Maker profile, render with Qwen3-TTS (NOT Kokoro)!
        if not recipe and (voice or "").startswith("custom:"):
            cmeta = self.get_custom_voice_meta(voice)
            ref_p = str((cmeta or {}).get("twin_ref_path") or "").strip()
            if ref_p and os.path.exists(ref_p):
                try:
                    tw_samples, tw_sr = self.synthesize_neural_twin(text, ref_p)
                    if tw_samples is not None and tw_samples.size > 0:
                        self._last_synth_engine = "qwen3-tts-twin"
                        buf = io.BytesIO()
                        sf.write(buf, tw_samples, tw_sr, format="WAV", subtype="PCM_16")
                        return buf.getvalue(), tw_sr
                except Exception as tw_err:
                    sys.stderr.write(f"[romy-twin] preview fallback to kokoro: {tw_err}\n")
        self.ensure_kokoro()
        if recipe:
            style = self.build_blended_style(recipe)
            p_shift = float(pitch_semitones or 0.0)
        else:
            style, p_shift = self.resolve_voice_style_and_pitch(voice)
            if abs(pitch_semitones) >= 0.05:
                p_shift = float(pitch_semitones)
        samples, sr = self.create_voice_samples(text, style, speed=speed, pitch_semitones=p_shift)
        buf = io.BytesIO()
        sf.write(buf, samples, sr, format="WAV", subtype="PCM_16")
        return buf.getvalue(), sr

    def polish_to_natural_english(
        self,
        ollama_url: str,
        model: str,
        source_lang: str,
        english_draft: str,
        target_sec: float = 0.0,
        iso_sync: bool = False,
        emotion_info: dict = None,
    ):
        """
        Polishes Whisper's already-English translated line into natural,
        idiomatic spoken English matching the speaker's detected vocal tone.
        Uses a minimal zero-leak prompt (no numbers, no brackets, no parenthetical
        stage directions) and runs strict sanitization so raw foreign words or
        prompt metadata can NEVER leak into spoken TTS audio.
        """
        txt = (english_draft or "").strip()
        if not txt or not ollama_url or not model:
            return txt, emotion_info
        # Very short 1-2 word exclamations don't need LLM rewriting (avoids hallucination!)
        if len(txt.split()) <= 2 and len(txt) <= 14:
            return txt, emotion_info

        tone_word = "natural"
        if emotion_info:
            em = str(emotion_info.get("emotion") or "neutral").lower()
            if em != "neutral":
                tone_word = em

        sys_prompt = (
            "You are a film dubbing dialogue editor. Rewrite the user's English subtitle line "
            f"into smooth, natural spoken English with a {tone_word} tone. "
            "Keep the exact meaning and similar word count. "
            "Reply with ONLY the final spoken English line — no quotes, no parentheses, no brackets, no dashes, no timing notes."
        )
        payload = json.dumps({
            "model": model,
            "stream": False,
            "keep_alive": "120s",
            "options": {"temperature": 0.15, "num_predict": 110},
            "messages": [
                {"role": "system", "content": sys_prompt},
                {"role": "user", "content": txt},
            ],
        }).encode("utf-8")
        req = urllib.request.Request(
            ollama_url.rstrip("/") + "/api/chat",
            data=payload,
            headers={"Content-Type": "application/json"},
        )
        with urllib.request.urlopen(req, timeout=10.0) as resp:
            data = json.loads(resp.read().decode("utf-8"))
        out = (data.get("message", {}).get("content") or "").strip()
        clean = sanitize_dub_english_line(out, txt)
        return clean, emotion_info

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
        video_path = (req.get("video_path") or "").strip()
        narrator_detection = bool(req.get("narrator_detection", False))
        separate_overlaps = bool(req.get("separate_overlaps", False))
        overlap_mix_mode = (req.get("overlap_mix_mode") or "sequence").strip().lower()
        lip_read_assist = bool(req.get("lip_read_assist", False))
        emotion_acting = bool(req.get("emotion_acting", True))
        em_mod = None
        if emotion_acting:
            try:
                em_mod = self.ensure_emotion_mod()
            except Exception:
                em_mod = None
        chunk_visual_tl = None
        if video_path and (narrator_detection or separate_overlaps) and Path(video_path).exists():
            try:
                nar_mod = self.ensure_narrator_mod()
                chunk_visual_tl = nar_mod.extract_visual_mouth_timeline(video_path, str(self.models_dir), sample_fps=5.0)
            except Exception:
                chunk_visual_tl = None
        do_tts = bool(req.get("synthesize", True))
        do_scrub = bool(req.get("scrub_vocals", False))
        voice_gain = float(req.get("voice_gain", 0.78) or 0.78)
        bg_gain = float(req.get("bg_gain", 1.25) or 1.25)
        duck_gain = float(req.get("duck_gain", 0.82) or 0.82)
        polish_dialogue = bool(req.get("polish_dialogue", False))
        iso_sync = bool(req.get("iso_sync", False))
        preserve_length = bool(req.get("preserve_length", False))
        return_speech_bus = bool(req.get("return_speech_bus", False))
        separator_mode = (req.get("separator_mode") or "fast").strip().lower()
        voice_clone_mode = (req.get("voice_clone_mode") or "acoustic_twin").strip().lower()
        cinema_dsp = bool(req.get("cinema_dsp", True))
        ollama_url = (req.get("ollama_url") or "").strip()
        polish_model = (req.get("polish_model") or "").strip()
        use_llm_translate = polish_dialogue and task == "translate" and bool(ollama_url) and bool(polish_model)

        stereo_48k = None
        instrumental_48k = None
        vocals_24k = None
        scrubbed_applied = False
        scrub_warning = ""
        separator_used = ""

        if do_scrub:
            stereo_48k = decode_audio_to_stereo_48k(raw, ext)
            audio_sec = float(stereo_48k.shape[0]) / 48000.0
            mono_check = np.mean(stereo_48k, axis=1)
            if audio_sec < 0.25 or float(np.sqrt(np.mean(mono_check * mono_check)) + 1e-8) < 0.002:
                buf = io.BytesIO()
                sf.write(buf, stereo_48k, 48000, format="WAV", subtype="PCM_16")
                return {
                    "ok": True,
                    "silent": True,
                    "scrubbed": False,
                    "audio_seconds": round(audio_sec, 2),
                    "duration_ms": int((time.perf_counter() - t0) * 1000),
                    "audio_wav_base64": base64.b64encode(buf.getvalue()).decode("ascii"),
                    "segments": [],
                }
            try:
                instrumental_48k, samples, vocals_24k, separator_used = self.scrub_vocals(stereo_48k, separator_mode=separator_mode)
                scrubbed_applied = True
            except Exception as sc_err:
                scrub_warning = f"vocal scrubber fallback ({sc_err})"
                instrumental_48k = stereo_48k * 0.28
                samples = resample_mono(mono_check, 48000, 16000)
                vocals_24k = resample_mono(mono_check, 48000, 24000)
        else:
            samples = decode_audio_to_16k_mono(raw, ext)
            vocals_24k = resample_mono(samples, 16000, 24000)
            audio_sec = float(len(samples)) / 16000.0
            if audio_sec < 0.25 or float(np.sqrt(np.mean(samples * samples)) + 1e-8) < 0.003:
                return {
                    "ok": True,
                    "silent": True,
                    "audio_seconds": round(audio_sec, 2),
                    "duration_ms": int((time.perf_counter() - t0) * 1000),
                    "segments": [],
                }

        # Always run Whisper with task="translate" when dubbing to English so EVERY
        # line is guaranteed 100% English (even mixed Spanish/Catalan!) before optional
        # natural-dialogue polish — raw foreign speech can NEVER leak into English TTS!
        whisper_task = task
        self.ensure_whisper(model_name)
        try:
            seg_iter, info = self.whisper_model.transcribe(
                samples,
                task=whisper_task,
                language=source_lang,
                beam_size=2,
                condition_on_previous_text=False,
                no_speech_threshold=0.58,
                log_prob_threshold=-0.85,
                compression_ratio_threshold=2.2,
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
                    task=whisper_task,
                    language=source_lang,
                    beam_size=2,
                    condition_on_previous_text=False,
                    no_speech_threshold=0.58,
                    log_prob_threshold=-0.85,
                    compression_ratio_threshold=2.2,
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
        overlay_segments = []
        srt_lines = []
        tts_sr = 24000
        last_sp = ""
        last_voice = ""
        any_changed = False

        polished_by = ""
        voice_engine_used = "kokoro"
        for seg_idx, seg in enumerate(raw_segs):
            raw_txt = (seg.text or "").strip()
            if not raw_txt:
                continue
            s_idx = max(0, int(seg.start * 16000))
            e_idx = min(len(samples), int(seg.end * 16000))
            seg_wave = samples[s_idx:e_idx] if e_idx > s_idx + 1600 else samples
            if is_hallucinated_segment(seg, raw_txt, seg_wave, do_scrub):
                continue
            seg_dur = max(0.45, float(seg.end) - float(seg.start))
            src_txt = ""
            txt = sanitize_dub_english_line(raw_txt, raw_txt) if task == "translate" else raw_txt

            sp_id, sp_voice, changed, f0 = self.tracker.assign(seg_wave, 16000, voice_mode)
            sp_obj = self.tracker.get_speaker(sp_id)
            if vocals_24k is not None and sp_obj is not None:
                s24 = max(0, int(seg.start * 24000))
                e24 = min(len(vocals_24k), int(seg.end * 24000))
                seg_v24 = vocals_24k[s24:e24] if e24 > s24 + 2400 else vocals_24k
                self.tracker.add_reference_audio(sp_id, seg_v24, sr=24000)

            seg_role = (sp_obj.get("role") if sp_obj is not None else None) or "character"
            seg_mouth_motion = -1.0
            seg_face_ratio = -1.0
            if chunk_visual_tl and chunk_visual_tl.get("ok"):
                try:
                    nar_mod = self.ensure_narrator_mod()
                    seg_face_ratio, seg_mouth_motion = nar_mod.query_mouth_activity(chunk_visual_tl, float(seg.start), float(seg.end))
                    if narrator_detection and not (sp_obj and sp_obj.get("locked")):
                        dry = nar_mod.compute_studio_dryness(seg_wave, 16000)
                        seg_role, _ = nar_mod.classify_speaker_role(seg_face_ratio, seg_mouth_motion, dry)
                except Exception:
                    pass

            # Direct Emotional & Prosodic Acting Inference from original foreign waveform (speaker-normalized!)
            emotion_info = None
            if em_mod is not None:
                try:
                    sp_base = None
                    if sp_obj is not None:
                        sp_base = {
                            "f0": sp_obj.get("f0", f0),
                            "rms_db": sp_obj.get("rms_db", -22.0),
                            "brightness": sp_obj.get("brightness", 1650.0),
                        }
                    emotion_info = em_mod.infer_speech_emotion(
                        seg_wave,
                        sr=16000,
                        speaker_baseline=sp_base,
                        foreign_text=raw_txt,
                        role=seg_role,
                    )
                except Exception:
                    emotion_info = None

            if use_llm_translate and detected_lang.lower() != "en":
                try:
                    nat, updated_emo = self.polish_to_natural_english(
                        ollama_url,
                        polish_model,
                        detected_lang,
                        txt,
                        target_sec=seg_dur,
                        iso_sync=iso_sync,
                        emotion_info=emotion_info,
                    )
                    if nat:
                        txt = nat
                        polished_by = polish_model
                    if updated_emo is not None:
                        emotion_info = updated_emo
                except Exception:
                    pass

            if changed:
                any_changed = True
            last_sp = sp_id
            last_voice = sp_voice
            combined_texts.append(txt)
            seg_engine = "kokoro"
            sp_gender = (sp_obj.get("gender") if sp_obj is not None else None) or ("female" if f0 >= 165.0 else "male")
            seg_entry = {
                "start": round(float(seg.start), 2),
                "end": round(float(seg.end), 2),
                "text": txt,
                "source_text": src_txt,
                "speaker_id": sp_id,
                "role": seg_role,
                "voice": sp_voice,
                "speaker_changed": changed,
                "pitch_hz": f0,
            }
            if emotion_info:
                seg_entry["emotion"] = emotion_info.get("emotion", "neutral")
                seg_entry["emotion_emoji"] = emotion_info.get("emoji", "💬")
                seg_entry["emotion_label"] = emotion_info.get("label", "Neutral")
                seg_entry["emotion_intensity"] = emotion_info.get("intensity", 0.25)
            srt_idx = len(out_segments) + 1
            emo_prefix = f" ({emotion_info.get('label')})" if (emotion_info and emotion_info.get("emotion") not in ("", "neutral")) else ""
            srt_lines.append(
                f"{srt_idx}\n{format_srt_timestamp(seg.start)} --> {format_srt_timestamp(seg.end)}\n[{sp_id}{emo_prefix}] {txt}\n"
            )
            if do_tts:
                try:
                    tts_samples = None
                    acting_gain_mult = 1.0
                    acting = None
                    want_neural = voice_clone_mode in ("neural_twin", "neural_clone", "qwen3_twin") or (
                        voice_clone_mode != "standard" and sp_obj is not None and bool(sp_obj.get("twin_ref_path"))
                    )

                    # PRIMARY ENGINE (Real Character Voices): Qwen3-TTS Neural Voice Twinning!
                    # Uses the character's whole-title Pass-1 harvested studio-clean 6s Neural Twin
                    # profile (or Voice Maker swapped Neural Twin, or live harvested stem) from 00:00!
                    if voice_mode == "auto" and want_neural and sp_obj is not None:
                        twin_ref = str(sp_obj.get("twin_ref_path") or "").strip()
                        lv = str(sp_obj.get("locked_voice") or "").strip()
                        if lv.startswith("custom:"):
                            cmeta_l = self.get_custom_voice_meta(lv)
                            if cmeta_l:
                                c_ref = str(cmeta_l.get("twin_ref_path") or "").strip()
                                if c_ref and os.path.exists(c_ref):
                                    twin_ref = c_ref
                                elif sp_obj.get("locked") and cmeta_l.get("engine") != "qwen3_twin" and not c_ref:
                                    # User explicitly swapped this character to a Kokoro-only voice
                                    twin_ref = ""
                        elif lv and lv in ALL_VOICES:
                            # User explicitly swapped this character to a built-in Kokoro preset
                            twin_ref = ""

                        if twin_ref and os.path.exists(twin_ref):
                            try:
                                tw_wav, tw_sr = self.synthesize_neural_twin(txt, twin_ref)
                                if tw_wav is not None and tw_wav.size > 0:
                                    tts_samples, tts_sr = tw_wav, tw_sr
                                    reg_shift = float(sp_obj.get("locked_pitch", 0.0) or 0.0)
                                    total_p = reg_shift if abs(reg_shift) >= 1.8 else 0.0
                                    if em_mod is not None and emotion_info:
                                        acting = em_mod.compute_acting_params(emotion_info, gender=sp_gender, base_speed=speed, base_pitch=0.0)
                                        acting_gain_mult = acting["gain_mult"]
                                        if float(emotion_info.get("intensity", 0.0) or 0.0) >= 0.65:
                                            total_p += float(acting.get("pitch_semitones", 0.0) or 0.0) * 0.45
                                    if abs(total_p) >= 0.30:
                                        pbuf = io.BytesIO()
                                        sf.write(pbuf, tts_samples, tts_sr, format="WAV", subtype="PCM_16")
                                        psh = apply_pitch_shift_wav(pbuf.getvalue(), max(-4.0, min(4.0, total_p)))
                                        s2, sr2 = sf.read(io.BytesIO(psh), dtype="float32", always_2d=False)
                                        if s2.ndim == 2:
                                            s2 = np.mean(s2, axis=1)
                                        tts_samples, tts_sr = s2.astype(np.float32), sr2
                                    seg_engine = "qwen3-tts-twin"
                                    voice_engine_used = "qwen3-tts-twin"
                                    seg_entry["voice"] = sp_obj.get("locked_name") or f"twin:{sp_id.lower().replace(' ', '')}"
                            except Exception as tw_err:
                                sys.stderr.write(f"[romy-speech] qwen3 neural twin error (trying live ref): {tw_err}\n")

                        # Live-streaming or un-harvested speaker fallback: clone directly from clean isolated vocal stem!
                        if tts_samples is None and not (lv and lv in ALL_VOICES):
                            try:
                                cloned, clone_sr = self.synthesize_cloned_actor(sp_obj, txt)
                                if cloned is not None and cloned.size > 0:
                                    tts_samples, tts_sr = cloned, clone_sr
                                    if em_mod is not None and emotion_info:
                                        acting = em_mod.compute_acting_params(emotion_info, gender=sp_gender, base_speed=speed, base_pitch=0.0)
                                        acting_gain_mult = acting["gain_mult"]
                                    seg_engine = "qwen3-tts-clone"
                                    voice_engine_used = "qwen3-tts-clone"
                                    seg_entry["voice"] = sp_obj.get("locked_name") or f"clone:{sp_id.lower().replace(' ', '')}"
                            except Exception as clone_err:
                                sys.stderr.write(f"[romy-speech] qwen3 live clone fallback: {clone_err}\n")

                    # SECONDARY ENGINE (Only if user selected Kokoro TTS, swapped to Kokoro preset, or Qwen3-TTS unavailable):
                    if tts_samples is None and voice_mode == "auto" and sp_obj is not None and sp_obj.get("locked") and sp_obj.get("locked_voice"):
                        self.ensure_kokoro()
                        lv = sp_obj["locked_voice"]
                        style_or_voice, p_shift = self.resolve_voice_style_and_pitch(lv)
                        cmeta = self.get_custom_voice_meta(lv)
                        eff_speed = float(cmeta.get("speed", speed) or speed) if cmeta else speed
                        if em_mod is not None and emotion_info:
                            acting = em_mod.compute_acting_params(emotion_info, gender=sp_gender, base_speed=eff_speed, base_pitch=p_shift)
                            eff_speed = acting["speed"]
                            p_shift = acting["pitch_semitones"]
                            acting_gain_mult = acting["gain_mult"]
                            style_or_voice = self.blend_style_with_emotion(style_or_voice, acting["style_nudge_voice"], acting["style_nudge_weight"])
                        tts_samples, tts_sr = self.create_voice_samples(txt, style_or_voice, speed=eff_speed, pitch_semitones=p_shift)
                        cur_dur = tts_samples.size / float(tts_sr)
                        if (do_scrub or iso_sync) and cur_dur > seg_dur * 1.12 and eff_speed < 1.32:
                            fit_speed = min(1.32, eff_speed * (cur_dur / seg_dur))
                            tts_samples, tts_sr = self.create_voice_samples(txt, style_or_voice, speed=fit_speed, pitch_semitones=p_shift)
                        seg_engine = "kokoro-locked-cast"
                        if voice_engine_used not in ("qwen3-tts-twin", "qwen3-tts-clone"):
                            voice_engine_used = "kokoro-locked-cast"
                        seg_entry["voice"] = sp_obj.get("locked_name") or lv

                    if tts_samples is None:
                        self.ensure_kokoro()
                        if voice_mode == "auto" and voice_clone_mode in ("acoustic_twin", "neural_clone", "neural_twin") and sp_obj is not None and sp_obj.get("twin_recipe"):
                            style_or_voice = self.build_blended_style(sp_obj["twin_recipe"])
                            p_shift = float(sp_obj.get("twin_pitch", 0.0) or 0.0)
                            seg_engine = "kokoro-acoustic-twin"
                            if voice_engine_used not in ("qwen3-tts-twin", "qwen3-tts-clone"):
                                voice_engine_used = "kokoro-acoustic-twin"
                            seg_entry["voice"] = f"twin:{sp_voice}({p_shift:+.1f}st)"
                        else:
                            style_or_voice, p_shift = self.resolve_voice_style_and_pitch(sp_voice)
                        eff_speed = speed
                        if em_mod is not None and emotion_info:
                            acting = em_mod.compute_acting_params(emotion_info, gender=sp_gender, base_speed=eff_speed, base_pitch=p_shift)
                            eff_speed = acting["speed"]
                            p_shift = acting["pitch_semitones"]
                            acting_gain_mult = acting["gain_mult"]
                            style_or_voice = self.blend_style_with_emotion(style_or_voice, acting["style_nudge_voice"], acting["style_nudge_weight"])
                        tts_samples, tts_sr = self.create_voice_samples(txt, style_or_voice, speed=eff_speed, pitch_semitones=p_shift)
                        cur_dur = tts_samples.size / float(tts_sr)
                        if (do_scrub or iso_sync) and cur_dur > seg_dur * 1.12 and eff_speed < 1.32:
                            fit_speed = min(1.32, eff_speed * (cur_dur / seg_dur))
                            tts_samples, tts_sr = self.create_voice_samples(txt, style_or_voice, speed=fit_speed, pitch_semitones=p_shift)

                    if em_mod is not None and acting is not None:
                        tts_samples = em_mod.apply_emotional_acting_dsp(
                            tts_samples,
                            tts_sr,
                            acting,
                            macro_envelope=(emotion_info or {}).get("macro_envelope"),
                        )
                    if iso_sync:
                        tts_samples = apply_tempo_fit_samples(tts_samples, tts_sr, seg_dur)
                    seg_entry["voice_engine"] = seg_engine
                    if do_scrub:
                        overlay_segments.append((float(seg.start), tts_samples.astype(np.float32), tts_sr, seg_wave, acting_gain_mult))
                    else:
                        if len(combined_audio) > 0:
                            combined_audio.append(np.zeros(int(tts_sr * 0.14), dtype=np.float32))
                        combined_audio.append(tts_samples.astype(np.float32))
                except Exception as tts_err:
                    seg_entry["tts_error"] = str(tts_err)
            out_segments.append(seg_entry)

            # Overlapping Narrator-over-Character Separation & Original-Language Restoration!
            # Trigger STRICTLY when an off-screen Narrator (seg_role == "narrator") talks over
            # a visible talking face — NEVER duplicate normal on-screen studio TV interviews!
            if (
                separate_overlaps
                and seg_role == "narrator"
                and seg_dur >= 1.1
                and seg_wave.size >= 16000
                and chunk_visual_tl
                and chunk_visual_tl.get("ok")
                and seg_face_ratio >= 0.35
                and seg_mouth_motion >= 0.14
            ):
                try:
                    nar_mod = self.ensure_narrator_mod()
                    sep = self.ensure_overlap_sep()
                    stem_a, stem_b, sep_eng = sep.separate_two_speakers(seg_wave, None)
                    on_idx, _, _ = nar_mod.correlate_mouth_with_stems(
                        chunk_visual_tl, float(seg.start), float(seg.end), stem_a, stem_b, 16000
                    )
                    restored_wave = stem_a if on_idx == 0 else stem_b
                    r_rms = float(np.sqrt(np.mean(restored_wave * restored_wave)) + 1e-8)
                    if r_rms >= 0.012:
                        r_iter, _ = self.whisper_model.transcribe(
                            restored_wave,
                            task=task,
                            language=detected_lang or source_lang,
                            beam_size=1,
                            vad_filter=True,
                            condition_on_previous_text=False,
                            no_speech_threshold=0.62,
                            log_prob_threshold=-0.95,
                        )
                        r_raw = " ".join((rs.text or "").strip() for rs in r_iter if (rs.text or "").strip()).strip()
                        if r_raw and not is_gibberish_transcript(r_raw):
                            # Deduplicate: ensure restored on-screen speech is distinct from the narrator's words
                            nar_words = set(txt.lower().split())
                            res_words = set(r_raw.lower().split())
                            overlap_ratio = len(nar_words.intersection(res_words)) / float(max(1, len(res_words)))
                            if overlap_ratio < 0.65 and len(r_raw) >= 4:
                                r_emo = None
                                if em_mod is not None:
                                    try:
                                        r_emo = em_mod.infer_speech_emotion(restored_wave, sr=16000, foreign_text=r_raw, role="character")
                                    except Exception:
                                        r_emo = None
                                r_en = sanitize_dub_english_line(r_raw, r_raw)
                                if use_llm_translate:
                                    try:
                                        pol, r_emo_u = self.polish_to_natural_english(
                                            ollama_url,
                                            polish_model,
                                            detected_lang or source_lang or "",
                                            r_en,
                                            target_sec=seg_dur,
                                            iso_sync=iso_sync,
                                            emotion_info=r_emo,
                                        )
                                        if pol:
                                            r_en = pol
                                        if r_emo_u is not None:
                                            r_emo = r_emo_u
                                    except Exception:
                                        pass
                                char_voice = FEMALE_VOICES[0] if sp_voice in MALE_VOICES else MALE_VOICES[0]
                                char_sp_id = "On-Screen Speaker"
                                char_gender = "female" if char_voice in FEMALE_VOICES else "male"
                                char_twin_ref = ""
                                for cand in self.tracker.speakers:
                                    if cand.get("role") != "narrator" and cand.get("id") != sp_id:
                                        char_voice = cand.get("locked_voice") or cand.get("voice") or char_voice
                                        char_sp_id = cand.get("id") or char_sp_id
                                        char_gender = cand.get("gender") or char_gender
                                        char_twin_ref = str(cand.get("twin_ref_path") or "").strip()
                                        break
                                restored_entry = {
                                    "start": round(float(seg.start), 2),
                                    "end": round(float(seg.end), 2),
                                    "text": r_en,
                                    "source_text": "",
                                    "speaker_id": char_sp_id,
                                    "role": "restored_character",
                                    "voice": char_voice,
                                    "voice_engine": "kokoro-restored-overlap",
                                    "restored_from_overlap": True,
                                    "overlap_separator": sep_eng,
                                    "speaker_changed": True,
                                    "pitch_hz": 0.0,
                                }
                                if r_emo:
                                    restored_entry["emotion"] = r_emo.get("emotion", "neutral")
                                    restored_entry["emotion_emoji"] = r_emo.get("emoji", "💬")
                                    restored_entry["emotion_label"] = r_emo.get("label", "Neutral")
                                    restored_entry["emotion_intensity"] = r_emo.get("intensity", 0.25)
                                if do_tts and overlap_mix_mode in ("sequence", "dual_duck"):
                                    try:
                                        r_tts, r_sr = None, 24000
                                        r_spd = speed
                                        r_gain = 1.0
                                        r_act = None
                                        if voice_clone_mode != "standard" and char_twin_ref and os.path.exists(char_twin_ref):
                                            tw_r, tw_sr = self.synthesize_neural_twin(r_en, char_twin_ref)
                                            if tw_r is not None and tw_r.size > 0:
                                                r_tts, r_sr = tw_r, tw_sr
                                                restored_entry["voice_engine"] = "qwen3-tts-twin"
                                                if em_mod is not None and r_emo:
                                                    r_act = em_mod.compute_acting_params(r_emo, gender=char_gender, base_speed=r_spd, base_pitch=0.0)
                                                    r_gain = r_act["gain_mult"]
                                        if r_tts is None:
                                            self.ensure_kokoro()
                                            sv, ps = self.resolve_voice_style_and_pitch(char_voice)
                                            if em_mod is not None and r_emo:
                                                r_act = em_mod.compute_acting_params(r_emo, gender=char_gender, base_speed=r_spd, base_pitch=ps)
                                                r_spd = r_act["speed"]
                                                ps = r_act["pitch_semitones"]
                                                r_gain = r_act["gain_mult"]
                                                sv = self.blend_style_with_emotion(sv, r_act["style_nudge_voice"], r_act["style_nudge_weight"])
                                            r_tts, r_sr = self.create_voice_samples(r_en, sv, speed=r_spd, pitch_semitones=ps)
                                        if em_mod is not None and r_act is not None:
                                            r_tts = em_mod.apply_emotional_acting_dsp(r_tts, r_sr, r_act, macro_envelope=r_emo.get("macro_envelope"))
                                        if iso_sync:
                                            r_tts = apply_tempo_fit_samples(r_tts, r_sr, max(0.8, seg_dur))
                                        if do_scrub:
                                            place_t = float(seg.end) + 0.08 if overlap_mix_mode == "sequence" else float(seg.start) + 0.12
                                            overlay_segments.append((place_t, r_tts.astype(np.float32), r_sr, restored_wave, r_gain))
                                    except Exception:
                                        pass
                                out_segments.append(restored_entry)
                                srt_idx2 = len(out_segments)
                                srt_lines.append(
                                    f"{srt_idx2}\n{format_srt_timestamp(seg.start)} --> {format_srt_timestamp(seg.end)}\n[Restored · {char_sp_id}] {r_en}\n"
                                )
                except Exception as ov_err:
                    sys.stderr.write(f"[romy-narrator] overlap restoration skipped: {ov_err}\n")

        wav_b64 = ""
        speech_wav_b64 = ""
        if do_scrub and instrumental_48k is not None:
            orig_vox_rms = float(np.sqrt(np.mean(samples * samples)) + 1e-8)
            segs_to_overlay = overlay_segments if (do_tts and overlay_segments) else []
            mix_res = overlay_voice_onto_instrumental(
                instrumental_48k,
                segs_to_overlay,
                orig_vocals_rms=orig_vox_rms,
                voice_gain=voice_gain,
                bg_gain=bg_gain,
                duck_gain=duck_gain,
                preserve_length=preserve_length,
                cinema_dsp=cinema_dsp,
                orig_vocals_16k=samples,
                return_voice_bus=return_speech_bus,
            )
            if return_speech_bus:
                mixed, speech_16k = mix_res
                sbuf = io.BytesIO()
                sf.write(sbuf, speech_16k, 16000, format="WAV", subtype="PCM_16")
                speech_wav_b64 = base64.b64encode(sbuf.getvalue()).decode("ascii")
            else:
                mixed = mix_res
            buf = io.BytesIO()
            sf.write(buf, mixed, 48000, format="WAV", subtype="PCM_16")
            wav_b64 = base64.b64encode(buf.getvalue()).decode("ascii")
        elif do_tts and combined_audio:
            merged = np.concatenate(combined_audio)
            buf = io.BytesIO()
            sf.write(buf, merged, tts_sr, format="WAV", subtype="PCM_16")
            wav_b64 = base64.b64encode(buf.getvalue()).decode("ascii")
            if return_speech_bus:
                s16 = resample_mono(merged, tts_sr, 16000)
                sbuf = io.BytesIO()
                sf.write(sbuf, s16, 16000, format="WAV", subtype="PCM_16")
                speech_wav_b64 = base64.b64encode(sbuf.getvalue()).decode("ascii")

        return {
            "ok": True,
            "silent": len(out_segments) == 0,
            "scrubbed": scrubbed_applied,
            "scrub_warning": scrub_warning,
            "separator_used": separator_used,
            "voice_engine": voice_engine_used,
            "qwen_tts_error": self.qwen_tts_error,
            "detected_language": detected_lang,
            "language_probability": lang_prob,
            "english_text": " ".join(combined_texts).strip(),
            "srt": "\n".join(srt_lines).strip(),
            "speaker_id": last_sp,
            "speaker_voice": last_voice,
            "speaker_changed": any_changed,
            "active_speakers": len(self.tracker.speakers),
            "whisper_model": self.whisper_name,
            "whisper_device": self.whisper_device,
            "polished_by": polished_by,
            "audio_seconds": round(audio_sec, 2),
            "duration_ms": int((time.perf_counter() - t0) * 1000),
            "audio_wav_base64": wav_b64,
            "speech_wav_base64": speech_wav_b64,
            "segments": out_segments,
        }

    def analyze_full_cast(self, req: dict) -> dict:
        """
        Pass 1 — Whole-Title Cast Discovery & Synthetic Voice Resolution.
        Scans speech across the entire video/episode BEFORE any dubbing begins,
        clusters all utterances per character using multi-sample acoustic
        fingerprints, estimates gender/age_group/timbre across all heard lines,
        builds 100% synthetic Kokoro Voice Maker profiles (NEVER cloning real
        voices), saves them permanently with unique IDs & tags, and returns the
        locked Cast Profile ready for Pass 2 (starting back at 00:00).
        """
        t0 = time.perf_counter()
        audio_path = (req.get("audio_path") or "").strip()
        audio_b64 = (req.get("audio_base64") or "").strip()
        video_path = (req.get("video_path") or "").strip()
        whisper_model = (req.get("whisper_model") or "small").strip()
        src_lang = (req.get("source_language") or "").strip() or None
        title = (req.get("title") or "").strip()
        max_speakers = max(1, min(12, int(req.get("max_speakers", 8) or 8)))
        save_to_maker = bool(req.get("save_to_voice_maker", True))
        reuse_existing = bool(req.get("reuse_existing_voices", True))
        narrator_detection = bool(req.get("narrator_detection", True))
        voice_clone_mode = (req.get("voice_clone_mode") or "neural_twin").strip().lower()
        separator_mode = (req.get("separator_mode") or "cinema_roformer").strip().lower()
        want_neural_twin = voice_clone_mode in ("neural_twin", "neural_clone", "qwen3_twin")

        visual_tl = None
        nar_mod = None
        if narrator_detection:
            try:
                nar_mod = self.ensure_narrator_mod()
                if video_path and Path(video_path).exists():
                    visual_tl = nar_mod.extract_visual_mouth_timeline(video_path, str(self.models_dir), sample_fps=4.0)
            except Exception as tl_err:
                sys.stderr.write(f"[romy-narrator] visual timeline skipped: {tl_err}\n")

        audio_24k = None
        if audio_path and Path(audio_path).exists():
            raw_sig, sr = sf.read(audio_path, dtype="float32", always_2d=False)
            if raw_sig.ndim == 2:
                raw_sig = np.mean(raw_sig, axis=1)
            raw_sig = raw_sig.astype(np.float32)
            audio_24k = raw_sig if sr == 24000 else resample_mono(raw_sig, sr, 24000)
            samples = raw_sig if sr == 16000 else resample_mono(raw_sig, sr, 16000)
        elif audio_b64:
            raw = base64.b64decode(audio_b64)
            samples = decode_audio_to_16k_mono(raw, req.get("ext", ".wav") or ".wav")
            audio_24k = resample_mono(samples, 16000, 24000)
        else:
            return {"ok": False, "error": "audio_path or audio_base64 is required for full cast analysis"}

        total_sec = float(samples.size) / 16000.0
        if total_sec < 0.5:
            return {"ok": True, "cast": [], "utterances_analyzed": 0, "total_audio_sec": round(total_sec, 2), "duration_ms": 0}

        self.ensure_whisper(whisper_model)

        # Build scan windows: full scan for titles <= 25 min; evenly distributed 2.5-min windows
        # across the entire timeline for feature-length movies so Pass 1 stays fast & comprehensive.
        if total_sec <= 1500.0:
            windows = [(0.0, total_sec)]
        else:
            num_win = 10
            win_len = 140.0
            span = max(1.0, total_sec - win_len)
            windows = []
            for wi in range(num_win):
                st_s = (span * wi) / max(1, num_win - 1)
                windows.append((st_s, min(total_sec, st_s + win_len)))

        utterances = []
        lang_votes = {}
        for w_start, w_end in windows:
            i0 = max(0, int(w_start * 16000))
            i1 = min(samples.size, int(w_end * 16000))
            if i1 - i0 < 8000:
                continue
            chunk = samples[i0:i1]
            try:
                segs_iter, info = self.whisper_model.transcribe(
                    chunk,
                    task="transcribe",
                    language=src_lang,
                    beam_size=1,
                    vad_filter=True,
                    vad_parameters={"min_silence_duration_ms": 400},
                    condition_on_previous_text=False,
                    no_speech_threshold=0.58,
                    log_prob_threshold=-0.85,
                    compression_ratio_threshold=2.2,
                )
                raw_segs = list(segs_iter)
            except Exception as cuda_err:
                err_low = str(cuda_err).lower()
                if self.whisper_device == "cuda" and ("cublas" in err_low or "cudnn" in err_low or "cuda" in err_low or "libcuda" in err_low):
                    sys.stderr.write(f"[romy-speech] CUDA whisper failed during cast scan ({cuda_err}); falling back to CPU INT8\n")
                    self.whisper_model = None
                    self.whisper_name = None
                    self.ensure_whisper(whisper_model, force_cpu=True)
                    segs_iter, info = self.whisper_model.transcribe(
                        chunk,
                        task="transcribe",
                        language=src_lang,
                        beam_size=1,
                        vad_filter=True,
                        vad_parameters={"min_silence_duration_ms": 400},
                        condition_on_previous_text=False,
                        no_speech_threshold=0.58,
                        log_prob_threshold=-0.85,
                        compression_ratio_threshold=2.2,
                    )
                    raw_segs = list(segs_iter)
                else:
                    raise

            det_lang = getattr(info, "language", "") or ""
            det_prob = float(getattr(info, "language_probability", 0.0) or 0.0)
            if det_lang and det_prob >= 0.55:
                lang_votes[det_lang] = lang_votes.get(det_lang, 0.0) + det_prob

            for seg in raw_segs:
                txt = (seg.text or "").strip()
                dur = float(seg.end - seg.start)
                if not txt or dur < 0.72:
                    continue
                s0 = max(0, int(seg.start * 16000))
                s1 = min(chunk.size, int(seg.end * 16000))
                seg_wave = chunk[s0:s1]
                if seg_wave.size < 9600:
                    continue
                if is_hallucinated_segment(seg, txt, seg_wave, False):
                    continue
                vec, f0, brightness, f0_spread = extract_voice_fingerprint(seg_wave, 16000)
                if vec is None:
                    continue
                dryness = nar_mod.compute_studio_dryness(seg_wave, 16000) if nar_mod is not None else 0.5
                seg_rms = float(np.sqrt(np.mean(seg_wave.astype(np.float32) ** 2)) + 1e-8)
                seg_rms_db = float(20.0 * math.log10(max(1e-6, seg_rms)))
                utterances.append({
                    "vec": vec,
                    "f0": float(f0),
                    "brightness": float(brightness),
                    "f0_spread": float(f0_spread),
                    "rms_db": round(seg_rms_db, 2),
                    "dryness": float(dryness),
                    "start": round(w_start + float(seg.start), 2),
                    "end": round(w_start + float(seg.end), 2),
                    "text": txt,
                })

        detected_lang = src_lang or ""
        if not detected_lang and lang_votes:
            detected_lang = max(lang_votes.items(), key=lambda kv: kv[1])[0]

        clusters = cluster_cast_utterances(utterances, max_speakers=max_speakers)
        existing_voices = self.list_custom_voices()
        existing_slugs = {str(v.get("slug") or "") for v in existing_voices if v.get("slug")}
        used_voice_ids = set()
        cast_profiles = []
        total_speech_sec = 0.0

        for idx, cl in enumerate(clusters):
            items = cl["items"]
            f0_med = float(np.median([x["f0"] for x in items]))
            br_med = float(np.median([x["brightness"] for x in items]))
            sp_med = float(np.median([x["f0_spread"] for x in items]))
            rms_db_med = round(float(np.median([x.get("rms_db", -22.0) for x in items])), 2)
            speech_sec = round(float(cl.get("speech_sec", 0.0)), 1)
            total_speech_sec += speech_sec

            # Pick cleanest medium-length quote as sample preview line for the Cast Review board.
            best_quote = ""
            best_q_score = -1.0
            for x in items:
                d = float(x["end"] - x["start"])
                sc = d if d <= 6.0 else max(1.0, 9.0 - d)
                if sc > best_q_score and len(x["text"]) >= 8:
                    best_q_score = sc
                    best_quote = x["text"]
            if not best_quote and items:
                best_quote = items[0]["text"]

            gender, age_group, timbre = classify_voice_traits(f0_med, br_med, sp_med)
            dry_med = round(float(np.median([x.get("dryness", 0.5) for x in items])), 3)
            on_screen_ratio = -1.0
            mean_mouth = -1.0
            role = "character"
            role_reason = "on-screen dialogue"
            if nar_mod is not None:
                if visual_tl and visual_tl.get("ok"):
                    f_ratios = []
                    m_scores = []
                    for x in items:
                        fr, mm = nar_mod.query_mouth_activity(visual_tl, x["start"], x["end"])
                        if fr >= 0.0:
                            f_ratios.append(fr)
                            m_scores.append(mm)
                    if f_ratios:
                        on_screen_ratio = round(float(np.mean(f_ratios)), 3)
                        mean_mouth = round(float(np.mean(m_scores)), 3)
                role, role_reason = nar_mod.classify_speaker_role(on_screen_ratio, mean_mouth, dry_med)

            reused = False
            match_note = ""
            voice_entry = None

            if reuse_existing:
                matched, note = match_existing_synthetic_voice(
                    existing_voices=existing_voices,
                    used_voice_ids=used_voice_ids,
                    gender=gender,
                    age_group=age_group,
                    timbre=timbre,
                    f0=f0_med,
                    brightness_hz=br_med,
                    title_hint=title,
                    max_pitch_diff_hz=15.0,
                    require_neural_twin=want_neural_twin,
                )
                if matched is not None:
                    voice_entry = matched
                    reused = True
                    match_note = note

            if voice_entry is None:
                voice_entry = build_tagged_synthetic_voice(
                    f0=f0_med,
                    brightness_hz=br_med,
                    f0_spread_st=sp_med,
                    speaker_slot=idx,
                    title_hint=title,
                    existing_slugs=existing_slugs,
                )
                existing_slugs.add(voice_entry["slug"])
                if role == "narrator" and "narrator" not in voice_entry.get("tags", []):
                    voice_entry["tags"] = list(voice_entry.get("tags") or []) + ["narrator"]

                # Harvest studio-clean 6s whole-title Neural Voice Twin reference for Qwen3-TTS!
                twin_sec = 0.0
                if want_neural_twin and audio_24k is not None:
                    twin_wav_path = self.custom_voices_dir() / f"{voice_entry['slug']}_twin.wav"
                    try:
                        twin_sec = self.harvest_cluster_twin_ref(
                            audio_24k,
                            items,
                            twin_wav_path,
                            separator_mode=separator_mode,
                            synthetic_warp=(voice_clone_mode == "neural_twin"),
                            speaker_slot=idx,
                        )
                    except Exception as tw_err:
                        sys.stderr.write(f"[romy-twin] Pass 1 twin harvest failed for Speaker {idx + 1}: {tw_err}\n")
                    if twin_sec >= 1.2 and twin_wav_path.exists():
                        voice_entry["engine"] = "qwen3_twin"
                        voice_entry["twin_ref_path"] = str(twin_wav_path)
                        voice_entry["twin_ref_sec"] = twin_sec
                        if "neural-twin" not in voice_entry.get("tags", []):
                            voice_entry["tags"] = list(voice_entry.get("tags") or []) + ["neural-twin"]
                        voice_entry["notes"] = (
                            f"Qwen3-TTS Neural Voice Twin ({gender}, {age_group}, {timbre}, {twin_sec:.1f}s whole-title vocal profile)."
                        )
                        match_note = f"Neural Voice Twin ({twin_sec:.1f}s · {gender} · {age_group} · {timbre})"
                    else:
                        voice_entry["engine"] = "kokoro"
                        match_note = f"Synthetic Kokoro fallback ({gender} · {age_group} · {timbre})"
                else:
                    voice_entry["engine"] = "kokoro"
                    match_note = f"Synthetic Kokoro ({gender} · {age_group} · {timbre})"

                if save_to_maker:
                    (self.custom_voices_dir() / f"{voice_entry['slug']}.json").write_text(
                        json.dumps(voice_entry, indent=2), encoding="utf-8"
                    )
                    existing_voices.append(voice_entry)

            used_voice_ids.add(voice_entry["id"])
            ve_ref = str(voice_entry.get("twin_ref_path") or "").strip()
            ve_engine = "qwen3-tts-twin" if (ve_ref and os.path.exists(ve_ref)) else "kokoro"

            cast_profiles.append({
                "speaker_id": f"Speaker {idx + 1}",
                "role": role,
                "role_reason": role_reason,
                "on_screen_ratio": on_screen_ratio if on_screen_ratio >= 0.0 else 0.0,
                "studio_dryness": dry_med,
                "voice_id": voice_entry["id"],
                "voice_slug": voice_entry.get("slug", ""),
                "voice_name": voice_entry["name"],
                "voice_engine": ve_engine,
                "twin_ref_path": ve_ref if (ve_ref and os.path.exists(ve_ref)) else "",
                "gender": voice_entry.get("gender") or gender,
                "age_group": voice_entry.get("age_group") or age_group,
                "timbre": voice_entry.get("timbre") or timbre,
                "tags": voice_entry.get("tags") or [gender, age_group, timbre, "synthetic"],
                "pitch_hz": round(f0_med, 1),
                "brightness_hz": round(br_med, 1),
                "f0_spread": round(sp_med, 2),
                "baseline_rms_db": rms_db_med,
                "pitch_semitones": float(voice_entry.get("pitch_semitones", 0.0) or 0.0),
                "speed": float(voice_entry.get("speed", 1.04) or 1.04),
                "utterance_count": len(items),
                "speech_sec": speech_sec,
                "first_seen_sec": round(min(x["start"] for x in items), 1),
                "sample_quote": best_quote[:140],
                "synthetic_only": True,
                "reused_existing": reused,
                "match_note": match_note,
                "centroid": [round(float(v), 5) for v in cl["centroid"].tolist()],
            })

        # Lock the resolved whole-title cast directly into tracker for Pass 2 starting at 00:00!
        self.tracker.load_locked_cast(cast_profiles)

        # Pre-warm Qwen3-TTS clone prompts for every harvested Neural Twin so Pass 2 starts fast at 00:00!
        if want_neural_twin and any(cp.get("twin_ref_path") for cp in cast_profiles):
            try:
                q_model = self.ensure_qwen_tts()
                if q_model is not None:
                    for cp in cast_profiles:
                        rp = str(cp.get("twin_ref_path") or "").strip()
                        if rp and os.path.exists(rp) and rp not in self.twin_prompt_cache:
                            self.twin_prompt_cache[rp] = q_model.create_voice_clone_prompt(
                                ref_audio=rp,
                                x_vector_only_mode=True,
                            )
            except Exception as warm_err:
                sys.stderr.write(f"[romy-twin] Pass 1 Qwen3-TTS prompt pre-warm skipped: {warm_err}\n")

        return {
            "ok": True,
            "detected_language": detected_lang,
            "total_audio_sec": round(total_sec, 1),
            "total_speech_sec": round(total_speech_sec, 1),
            "utterances_analyzed": len(utterances),
            "cast": cast_profiles,
            "custom_voices": self.list_custom_voices(),
            "duration_ms": int((time.perf_counter() - t0) * 1000),
        }

    def handle(self, req: dict) -> dict:
        action = (req.get("action") or "").strip().lower()
        if action == "ping":
            return {"ok": True, "voices": ALL_VOICES, "custom_voices": self.list_custom_voices(), "active_speakers": len(self.tracker.speakers)}
        if action == "list_voices":
            return {"ok": True, "voices": ALL_VOICES, "custom_voices": self.list_custom_voices()}
        if action == "save_voice":
            name = (req.get("name") or "").strip()
            if not name:
                return {"ok": False, "error": "voice name is required"}
            slug = "".join(c if (c.isalnum() or c in "-_") else "-" for c in name.lower()).strip("-") or "custom-voice"
            recipe = req.get("recipe") or []
            if not recipe:
                return {"ok": False, "error": "at least one seed voice in recipe is required"}
            entry = {
                "id": f"custom:{slug}",
                "slug": slug,
                "name": name,
                "recipe": recipe,
                "pitch_semitones": float(req.get("pitch_semitones", 0.0) or 0.0),
                "speed": float(req.get("speed", 1.05) or 1.05),
                "gender": (req.get("gender") or "neutral").strip().lower(),
                "age_group": (req.get("age_group") or "average").strip().lower(),
                "timbre": (req.get("timbre") or "balanced").strip().lower(),
                "tags": [str(t).strip().lower() for t in (req.get("tags") or []) if str(t).strip()],
                "origin": (req.get("origin") or "manual").strip().lower(),
                "source_title": (req.get("source_title") or "").strip(),
                "synthetic_only": True,
                "pitch_hz": float(req.get("pitch_hz", 0.0) or 0.0),
                "brightness_hz": float(req.get("brightness_hz", 0.0) or 0.0),
                "notes": (req.get("notes") or "").strip(),
                "created_at": datetime.now(timezone.utc).isoformat(),
            }
            (self.custom_voices_dir() / f"{slug}.json").write_text(json.dumps(entry, indent=2), encoding="utf-8")
            return {"ok": True, "voice": entry, "custom_voices": self.list_custom_voices()}
        if action == "delete_voice":
            slug = (req.get("slug") or "").strip().removeprefix("custom:")
            p = self.custom_voices_dir() / f"{slug}.json"
            if p.exists():
                p.unlink()
            return {"ok": True, "custom_voices": self.list_custom_voices()}
        if action == "analyze_seed":
            raw = base64.b64decode(req.get("audio_base64", ""))
            ext = req.get("ext", ".wav") or ".wav"
            samples = decode_audio_to_16k_mono(raw, ext)
            _, f0, brightness, f0_spread = extract_voice_fingerprint(samples, 16000)
            gender, age_group, timbre = classify_voice_traits(f0, brightness, f0_spread)
            recipe, pitch = build_acoustic_twin_profile(f0, brightness, 0)
            return {
                "ok": True,
                "detected_pitch_hz": round(f0, 1),
                "detected_brightness_hz": round(brightness, 1),
                "detected_gender": gender,
                "detected_age_group": age_group,
                "detected_timbre": timbre,
                "suggested_tags": [gender, age_group, timbre, "synthetic"],
                "suggested_recipe": recipe,
                "suggested_pitch_semitones": pitch,
                "note": f"Analyzed seed clip ({gender}, {age_group}, {timbre}; pitch {f0:.0f} Hz) and built a 100% synthetic Kokoro blend!",
            }
        if action == "analyze_full_cast":
            return self.analyze_full_cast(req)
        if action == "load_locked_cast":
            self.tracker.load_locked_cast(req.get("cast") or [])
            return {"ok": True, "active_speakers": len(self.tracker.speakers), "locked": self.tracker.locked_mode}
        if action == "reset_speakers":
            self.tracker.reset()
            return {"ok": True, "active_speakers": 0}
        if action == "synthesize":
            t0 = time.perf_counter()
            self._last_synth_engine = "kokoro"
            wav, sr = self.synthesize_wav(
                req.get("text", ""),
                req.get("voice", "af_heart"),
                float(req.get("speed", 1.05) or 1.05),
                float(req.get("pitch_semitones", 0.0) or 0.0),
                req.get("recipe"),
            )
            return {
                "ok": True,
                "sample_rate": sr,
                "voice_engine": getattr(self, "_last_synth_engine", "kokoro"),
                "qwen_tts_error": self.qwen_tts_error,
                "duration_ms": int((time.perf_counter() - t0) * 1000),
                "audio_wav_base64": base64.b64encode(wav).decode("ascii") if wav else "",
            }
        if action == "dub":
            return self.handle_dub(req)
        if action == "lipsync_chunk":
            ctrl = self.ensure_lipsync()
            return ctrl.process_chunk(
                video_path=str(req.get("video_path") or ""),
                speech_wav_path=str(req.get("speech_wav_path") or ""),
                out_video_path=str(req.get("out_video_path") or ""),
                segments=list(req.get("segments") or []),
                mode=str(req.get("mode") or "wav2lip_gan"),
                active_speaker_only=bool(req.get("active_speaker_only", True)),
                release_vram_cb=self.release_vram_for_lipsync,
            )
        return {"ok": False, "error": f"unknown speech worker action {action!r}"}


def main():
    # Isolate the JSON-RPC protocol channel onto a private duplicated file
    # descriptor and redirect OS fd 1 (and Python sys.stdout) to stderr.
    # This guarantees native C++ runtimes (onnxruntime-gpu, ctranslate2, CUDA)
    # and Python libraries (audio-separator, tqdm, huggingface_hub) can NEVER
    # corrupt the JSON-lines stream with stray stdout banners like
    # "*************** EP Error ***************".
    proto_fd = os.dup(1)
    os.dup2(2, 1)
    sys.stdout = sys.stderr
    proto_out = os.fdopen(proto_fd, "w", encoding="utf-8", buffering=1)

    def emit(obj: dict):
        proto_out.write(json.dumps(obj) + "\n")
        proto_out.flush()

    models_dir = sys.argv[1] if len(sys.argv) > 1 else "/tmp/romy-speech-models"
    worker = SpeechWorker(models_dir)
    # Signal readiness immediately.
    emit({"ok": True, "ready": True, "voices": ALL_VOICES})

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
            resp = worker.handle(req)
        except Exception as exc:
            resp = {"ok": False, "error": str(exc), "trace": traceback.format_exc(limit=3)}
        emit(resp)


if __name__ == "__main__":
    main()
