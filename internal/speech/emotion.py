#!/usr/bin/env python3
"""
Romy Direct Emotional & Prosodic Acting Engine.

Infers vocal affect, intensity, cadence, and delivery directly from the original
foreign speaker's waveform (normalized to that speaker's own neutral baseline),
fuses it with LLM semantic intent during translation, and renders genuinely
expressive English voice acting via:
  1. Speaker-relative 10-cue acoustic prosody & voice-quality analysis
  2. Emotion-guided idiomatic English phrasing & punctuation
  3. Expressive Kokoro style-vector nudging (preserving character identity)
  4. Dynamic per-utterance speed, pitch, vocal-tract DSP sculpting, loudness
     contrast preservation, and macro stress-envelope transfer.

Zero extra VRAM, < 6 ms per utterance, works across all languages out of the box.
"""

import math
import re
import numpy as np


EMOTION_META = {
    "angry": {
        "emoji": "😠",
        "label": "Angry",
        "cue": "furious, heated, intense anger — sharp punchy phrasing, strong exclamation",
    },
    "hateful": {
        "emoji": "😒",
        "label": "Hateful / Bitter",
        "cue": "cold, bitter, contemptuous, hateful hostility — biting, cutting, scathing phrasing",
    },
    "excited": {
        "emoji": "🤩",
        "label": "Excited",
        "cue": "thrilled, energetic, enthusiastic — lively upbeat phrasing with energy",
    },
    "happy": {
        "emoji": "😄",
        "label": "Happy",
        "cue": "warm, joyful, smiling, upbeat — cheerful natural phrasing",
    },
    "sad": {
        "emoji": "😢",
        "label": "Sad",
        "cue": "sorrowful, heavy, deflated, heartbroken — softer, trailing, tender phrasing",
    },
    "fearful": {
        "emoji": "😨",
        "label": "Fearful / Tense",
        "cue": "anxious, panicked, trembling, urgent — breathless urgent phrasing",
    },
    "sarcastic": {
        "emoji": "😏",
        "label": "Sarcastic",
        "cue": "mocking, skeptical, ironic, dryly sarcastic — pointed deadpan phrasing",
    },
    "whisper": {
        "emoji": "🤫",
        "label": "Whisper / Hushed",
        "cue": "hushed, secretive, intimate whisper — quiet, close, understated phrasing",
    },
    "serious": {
        "emoji": "🎯",
        "label": "Serious / Stern",
        "cue": "stern, authoritative, grave, focused — firm clear phrasing",
    },
    "neutral": {
        "emoji": "💬",
        "label": "Neutral",
        "cue": "natural conversational tone",
    },
}

VALID_EMOTIONS = set(EMOTION_META.keys())
_TAG_RE = re.compile(r"^\s*\[(?:EMOTION|TONE)\s*:\s*([a-zA-Z_/\-\s]+)\]\s*", re.IGNORECASE)


def _normalize_emotion_name(raw: str) -> str:
    s = (raw or "").strip().lower().replace("-", "_").replace("/", " ")
    if not s:
        return ""
    if s in VALID_EMOTIONS:
        return s
    aliases = {
        "mad": "angry",
        "furious": "angry",
        "rage": "angry",
        "enraged": "angry",
        "frustrated": "angry",
        "annoyed": "angry",
        "hostile": "hateful",
        "bitter": "hateful",
        "contempt": "hateful",
        "contemptuous": "hateful",
        "disgust": "hateful",
        "disgusted": "hateful",
        "venomous": "hateful",
        "scornful": "hateful",
        "spiteful": "hateful",
        "thrilled": "excited",
        "enthusiastic": "excited",
        "elated": "excited",
        "ecstatic": "excited",
        "joy": "happy",
        "joyful": "happy",
        "cheerful": "happy",
        "amused": "happy",
        "warm": "happy",
        "sorrow": "sad",
        "sorrowful": "sad",
        "grief": "sad",
        "crying": "sad",
        "melancholy": "sad",
        "depressed": "sad",
        "heartbroken": "sad",
        "afraid": "fearful",
        "scared": "fearful",
        "anxious": "fearful",
        "panicked": "fearful",
        "terrified": "fearful",
        "nervous": "fearful",
        "urgent": "fearful",
        "ironic": "sarcastic",
        "mocking": "sarcastic",
        "skeptical": "sarcastic",
        "incredulous": "sarcastic",
        "hushed": "whisper",
        "whispering": "whisper",
        "quiet": "whisper",
        "intimate": "whisper",
        "stern": "serious",
        "grave": "serious",
        "solemn": "serious",
        "authoritative": "serious",
        "calm": "neutral",
        "conversational": "neutral",
    }
    for tok in s.split():
        if tok in VALID_EMOTIONS:
            return tok
        if tok in aliases:
            return aliases[tok]
    return ""


def extract_prosody_features(samples: np.ndarray, sr: int = 16000) -> dict:
    """
    Extracts rich acoustic prosody & voice-quality features from a single
    utterance (float32 mono) in ~3-5 ms on CPU.
    """
    if samples is None or samples.size < int(sr * 0.25):
        return {
            "valid": False,
            "rms": 0.0,
            "rms_db": -60.0,
            "crest": 3.0,
            "onset_sharpness": 0.2,
            "syllable_rate": 3.5,
            "f0_median": 165.0,
            "f0_spread_st": 2.0,
            "f0_slope_st": 0.0,
            "f0_jitter": 0.01,
            "centroid_hz": 1600.0,
            "harshness": 0.35,
            "breathiness": 0.25,
            "hnr": 0.55,
            "macro_envelope": [1.0] * 16,
        }

    x = samples.astype(np.float32)
    rms = float(np.sqrt(np.mean(x * x)) + 1e-8)
    rms_db = float(20.0 * math.log10(max(1e-6, rms)))
    peak = float(np.max(np.abs(x)) + 1e-8)
    crest = float(peak / rms)

    # Frame RMS envelope at 20 ms hop for syllable rate, onset sharpness, and macro stress curve
    hop_env = max(1, int(sr * 0.020))
    n_env = max(1, x.size // hop_env)
    trimmed = x[: n_env * hop_env].reshape(n_env, hop_env)
    env = np.sqrt(np.mean(trimmed * trimmed, axis=1) + 1e-10)

    # Active speech threshold for speaking-rate calculation
    env_peak = float(np.percentile(env, 92) + 1e-8)
    active_mask = env > max(0.005, env_peak * 0.16)
    active_sec = max(0.25, float(np.sum(active_mask)) * 0.020)

    # Onset sharpness: normalized positive RMS jump across active frames (percussive attack = angry/hateful)
    if env.size >= 3:
        pos_diff = np.maximum(0.0, np.diff(env))
        onset_sharpness = float(np.mean(pos_diff) / (float(np.mean(env)) + 1e-6))
    else:
        onset_sharpness = 0.2

    # Syllable rate via smoothed envelope local maxima (roughly 1 peak per syllable nucleus)
    if env.size >= 5:
        k = np.array([0.15, 0.22, 0.26, 0.22, 0.15], dtype=np.float32)
        sm = np.convolve(env, k, mode="same")
        thresh = max(0.006, env_peak * 0.24)
        peaks = 0
        last_p = -4
        for i in range(1, sm.size - 1):
            if sm[i] >= thresh and sm[i] >= sm[i - 1] and sm[i] > sm[i + 1] and (i - last_p) >= 4:
                peaks += 1
                last_p = i
        syllable_rate = float(max(1.2, min(8.5, peaks / active_sec)))
    else:
        syllable_rate = 3.5

    # 16-bin macro stress envelope normalized to mean 1.0 (for prosodic emphasis transfer)
    if env.size >= 4:
        idx_old = np.linspace(0.0, 1.0, num=env.size)
        idx_new = np.linspace(0.0, 1.0, num=16)
        m_env = np.interp(idx_new, idx_old, env)
        m_mean = float(np.mean(m_env)) + 1e-8
        m_norm = np.clip(m_env / m_mean, 0.45, 1.75)
        macro_envelope = [round(float(v), 3) for v in m_norm]
    else:
        macro_envelope = [1.0] * 16

    # Short-time spectral & F0 analysis (32 ms window, 16 ms hop)
    win = int(sr * 0.032)
    hop = int(sr * 0.016)
    x_norm = x / peak
    n_frames = max(1, (x_norm.size - win) // hop)
    step = max(1, n_frames // 160) if n_frames > 160 else 1

    hann = np.hanning(win).astype(np.float32)
    freqs = np.fft.rfftfreq(win, d=1.0 / sr)
    low_m = (freqs >= 220.0) & (freqs < 1300.0)
    harsh_m = (freqs >= 2100.0) & (freqs < 5600.0)
    air_m = freqs >= 3800.0
    min_lag = int(sr / 380.0)
    max_lag = int(sr / 70.0)

    f0_vals = []
    f0_times = []
    hnr_vals = []
    centroids = []
    harsh_vals = []
    air_vals = []

    for fi in range(0, n_frames, step):
        seg = x_norm[fi * hop : fi * hop + win]
        if seg.size < win:
            break
        en = float(np.mean(seg * seg))
        if en < 0.0025:
            continue
        spec = np.abs(np.fft.rfft(seg * hann)) + 1e-7
        spec_sum = float(np.sum(spec))
        if spec_sum > 1e-6:
            centroids.append(float(np.sum(freqs * spec) / spec_sum))
        e_low = float(np.mean(spec[low_m])) if np.any(low_m) else 1e-6
        e_harsh = float(np.mean(spec[harsh_m])) if np.any(harsh_m) else 0.0
        e_air = float(np.mean(spec[air_m])) if np.any(air_m) else 0.0
        harsh_vals.append(e_harsh / (e_low + 1e-6))
        air_vals.append(e_air / (e_low + 1e-6))

        seg_zm = seg - np.mean(seg)
        ac = np.correlate(seg_zm, seg_zm, mode="full")[win - 1 :]
        if ac[0] > 1e-6 and max_lag < len(ac):
            sub = ac[min_lag:max_lag]
            pk = int(np.argmax(sub))
            ratio = float(sub[pk] / ac[0])
            hnr_vals.append(max(0.0, min(1.0, ratio)))
            if ratio > 0.32:
                f0 = float(sr) / float(min_lag + pk)
                if 70.0 <= f0 <= 380.0:
                    f0_vals.append(f0)
                    f0_times.append(fi * hop / float(sr))

    f0_median = float(np.median(f0_vals)) if f0_vals else 165.0
    f0_spread_st = 2.0
    f0_slope_st = 0.0
    f0_jitter = 0.012
    if len(f0_vals) >= 5:
        arr_f0 = np.array(f0_vals, dtype=np.float64)
        q25, q75 = np.percentile(arr_f0, [25, 75])
        if q25 > 40.0 and q75 >= q25:
            f0_spread_st = float(12.0 * math.log2(q75 / q25))
        # Relative semitone contour slope (rising vs falling terminal intonation)
        st_curve = 12.0 * np.log2(np.maximum(40.0, arr_f0) / max(40.0, f0_median))
        t_arr = np.array(f0_times, dtype=np.float64)
        t_span = float(t_arr[-1] - t_arr[0])
        if t_span >= 0.25:
            t_zm = t_arr - np.mean(t_arr)
            denom = float(np.sum(t_zm * t_zm)) + 1e-8
            f0_slope_st = float(np.sum(t_zm * (st_curve - np.mean(st_curve))) / denom)
        # Micro-jitter (frame-to-frame pitch perturbation, rejecting octave jumps)
        diffs = np.abs(np.diff(arr_f0)) / np.maximum(40.0, arr_f0[:-1])
        small_diffs = diffs[diffs < 0.22]
        if small_diffs.size > 0:
            f0_jitter = float(np.mean(small_diffs))

    hnr = float(np.median(hnr_vals)) if hnr_vals else 0.52
    centroid_hz = float(np.median(centroids)) if centroids else 1600.0
    harshness = float(np.median(harsh_vals)) if harsh_vals else 0.35
    air_ratio = float(np.median(air_vals)) if air_vals else 0.20
    # Breathiness rises when periodicity (HNR) drops AND high-frequency aspiration stays present
    breathiness = float(max(0.0, min(1.0, (1.0 - hnr) * 0.65 + min(0.8, air_ratio) * 0.45)))

    return {
        "valid": True,
        "rms": round(rms, 5),
        "rms_db": round(rms_db, 2),
        "crest": round(crest, 2),
        "onset_sharpness": round(onset_sharpness, 3),
        "syllable_rate": round(syllable_rate, 2),
        "f0_median": round(f0_median, 1),
        "f0_spread_st": round(f0_spread_st, 2),
        "f0_slope_st": round(f0_slope_st, 2),
        "f0_jitter": round(f0_jitter, 4),
        "centroid_hz": round(centroid_hz, 1),
        "harshness": round(harshness, 3),
        "breathiness": round(breathiness, 3),
        "hnr": round(hnr, 3),
        "macro_envelope": macro_envelope,
    }


def _lexical_affect_hints(text: str) -> dict:
    """
    Lightweight punctuation & cross-lingual emphasis cues to disambiguate
    valence when acoustic arousal is high (e.g. excited vs angry).
    """
    t = (text or "").strip()
    if not t:
        return {"excl": 0.0, "quest": 0.0, "ellipsis": 0.0, "caps": 0.0}
    excl = min(1.0, t.count("!") * 0.55)
    quest = min(1.0, t.count("?") * 0.55)
    ellipsis = 1.0 if ("..." in t or "…" in t) else 0.0
    letters = [c for c in t if c.isalpha()]
    caps = 0.0
    if len(letters) >= 6:
        up = sum(1 for c in letters if c.isupper())
        if up / float(len(letters)) > 0.55:
            caps = 0.8
    return {"excl": excl, "quest": quest, "ellipsis": ellipsis, "caps": caps}


def infer_speech_emotion(
    samples: np.ndarray,
    sr: int = 16000,
    speaker_baseline: dict = None,
    foreign_text: str = "",
    role: str = "character",
) -> dict:
    """
    Infers direct emotional delivery & acting intensity from the original
    speaker's voice relative to their own neutral baseline.
    """
    feat = extract_prosody_features(samples, sr)
    if not feat["valid"]:
        meta = EMOTION_META["neutral"]
        return {
            "emotion": "neutral",
            "emoji": meta["emoji"],
            "label": meta["label"],
            "intensity": 0.25,
            "arousal": 0.35,
            "valence": 0.0,
            "tension": 0.2,
            "energy_db_rel": 0.0,
            "f0_semi_rel": 0.0,
            "syllable_rate": 3.5,
            "delivery_cue": meta["cue"],
            "macro_envelope": feat["macro_envelope"],
            "features": feat,
        }

    base = speaker_baseline or {}
    base_f0 = float(base.get("f0") or feat["f0_median"] or 165.0)
    base_rms_db = float(base.get("rms_db") if base.get("rms_db") is not None else -22.0)
    base_br = float(base.get("brightness") or 1650.0)
    base_rate = float(base.get("syllable_rate") or 3.6)

    energy_db_rel = float(max(-16.0, min(14.0, feat["rms_db"] - base_rms_db)))
    f0_semi_rel = float(max(-8.0, min(8.0, 12.0 * math.log2(max(50.0, feat["f0_median"]) / max(50.0, base_f0)))))
    br_rel = (feat["centroid_hz"] - base_br) / 600.0
    rate_rel = (feat["syllable_rate"] - base_rate) / 2.2
    lex = _lexical_affect_hints(foreign_text)

    # Continuous affect dimensions
    arousal = max(
        0.0,
        min(
            1.0,
            0.42
            + energy_db_rel * 0.055
            + max(-0.25, min(0.35, rate_rel * 0.22))
            + max(0.0, (feat["onset_sharpness"] - 0.22) * 0.65)
            + max(0.0, (feat["f0_spread_st"] - 2.2) * 0.06)
            + lex["excl"] * 0.14
            + lex["caps"] * 0.14,
        ),
    )

    tension = max(
        0.0,
        min(
            1.0,
            0.18
            + max(0.0, (feat["harshness"] - 0.34) * 1.15)
            + max(0.0, (feat["onset_sharpness"] - 0.24) * 0.95)
            + max(0.0, (0.55 - feat["hnr"]) * 0.75)
            + max(0.0, (feat["f0_jitter"] - 0.018) * 9.0),
        ),
    )

    # Harmonic brightness + smooth F0 lift favors positive valence; pressed harshness + tense low/falling pitch favors negative
    valence = max(
        -1.0,
        min(
            1.0,
            (feat["hnr"] - 0.50) * 1.35
            + max(-0.4, min(0.5, f0_semi_rel * 0.14))
            + max(-0.35, min(0.35, feat["f0_slope_st"] * 0.08))
            + max(-0.25, min(0.25, br_rel * 0.18))
            - tension * 0.88
            - max(0.0, (feat["harshness"] - 0.42) * 0.9),
        ),
    )

    scores = {k: 0.0 for k in VALID_EMOTIONS}
    scores["neutral"] = 0.46

    # 1. Whisper / Hushed (very quiet + breathy — takes clear priority over harshness artifacts from breath noise!)
    if energy_db_rel <= -6.0 and feat["breathiness"] >= 0.38:
        scores["whisper"] = 0.82 + min(0.65, (-energy_db_rel - 6.0) * 0.08) + (feat["breathiness"] - 0.38) * 0.85

    # 2. Angry (loud/energetic + sharp percussive attacks + vocal tension/harshness + raised pitch/pace)
    scores["angry"] = (
        max(0.0, arousal - 0.42) * 1.15
        + max(0.0, tension - 0.32) * 1.10
        + max(0.0, energy_db_rel - 1.5) * 0.12
        + max(0.0, feat["onset_sharpness"] - 0.25) * 0.90
        + max(0.0, f0_semi_rel - 0.5) * 0.12
        + lex["excl"] * 0.22
        + lex["caps"] * 0.18
        - max(0.0, -energy_db_rel - 4.0) * 0.14
    )

    # 3. Hateful / Bitter / Contemptuous (voiced harshness/tension, biting consonants,
    #    controlled/lower or falling pitch, deliberate or clipped cadence — cold venom rather than shouting or whispering!)
    is_quiet_breath = (energy_db_rel <= -5.5 and feat["breathiness"] >= 0.50)
    scores["hateful"] = (
        0.0 if is_quiet_breath else (
            max(0.0, tension - 0.38) * 0.95
            + max(0.0, min(0.8, feat["harshness"] - 0.40)) * 0.85
            + max(0.0, -valence - 0.12) * 0.65
            + (0.24 if f0_semi_rel <= 0.5 else 0.0)
            + (0.22 if feat["f0_slope_st"] <= -0.3 else 0.0)
            + (0.16 if 1.8 <= feat["syllable_rate"] <= 4.3 else 0.0)
            - max(0.0, energy_db_rel - 2.2) * 0.10
            - max(0.0, f0_semi_rel - 1.2) * 0.18
            - max(0.0, feat["breathiness"] - 0.62) * 1.10
        )
    )

    # 4. Excited (high arousal + positive/bright harmonic energy + pitch lift + fast lively cadence)
    scores["excited"] = (
        max(0.0, arousal - 0.50) * 0.95
        + max(0.0, valence + 0.08) * 0.85
        + max(0.0, f0_semi_rel - 0.8) * 0.16
        + max(0.0, feat["f0_spread_st"] - 2.6) * 0.11
        + max(0.0, rate_rel) * 0.25
        + lex["excl"] * 0.16
        - max(0.0, tension - 0.58) * 0.65
    )

    # 5. Happy / Warm (positive valence + clean harmonic HNR + pleasant melodic lift, moderate arousal)
    scores["happy"] = (
        max(0.0, valence - 0.08) * 1.15
        + max(0.0, feat["hnr"] - 0.52) * 0.95
        + max(0.0, f0_semi_rel + 0.2) * 0.09
        + (0.14 if 0.32 <= arousal <= 0.72 else 0.0)
        - max(0.0, tension - 0.42) * 0.75
    )

    # 6. Sad (low energy + slower cadence + downward/lower pitch + subdued brightness)
    scores["sad"] = (
        max(0.0, -energy_db_rel - 1.5) * 0.085
        + max(0.0, 0.46 - arousal) * 0.95
        + max(0.0, -rate_rel) * 0.35
        + max(0.0, -f0_semi_rel - 0.5) * 0.12
        + max(0.0, -feat["f0_slope_st"] - 0.2) * 0.10
        + lex["ellipsis"] * 0.16
        - max(0.0, energy_db_rel - 1.5) * 0.12
    )

    # 7. Fearful / Panicked (elevated pitch jitter/tremor + breathy tension + higher pitch + faster rate)
    scores["fearful"] = (
        max(0.0, feat["f0_jitter"] - 0.022) * 18.0
        + max(0.0, feat["breathiness"] - 0.36) * 0.65
        + max(0.0, f0_semi_rel - 0.9) * 0.12
        + max(0.0, rate_rel) * 0.22
        + max(0.0, arousal - 0.48) * 0.50
    )

    # 8. Sarcastic / Incredulity (wide exaggerated pitch contour + slower stretched cadence + question/irony)
    scores["sarcastic"] = (
        max(0.0, feat["f0_spread_st"] - 4.0) * 0.16
        + max(0.0, -rate_rel) * 0.22
        + lex["quest"] * 0.24
        + max(0.0, tension - 0.28) * 0.35
    )

    # 9. Serious / Stern (narrators or steady controlled authoritative delivery)
    scores["serious"] = (
        (0.28 if role == "narrator" else 0.0)
        + max(0.0, 2.4 - feat["f0_spread_st"]) * 0.14
        + max(0.0, feat["hnr"] - 0.45) * 0.40
        + (0.14 if -1.5 <= energy_db_rel <= 3.0 else 0.0)
    )

    best_emotion = max(scores.items(), key=lambda kv: kv[1])[0]
    best_score = scores[best_emotion]
    # Keep normal conversational studio speech cleanly neutral unless a distinct emotional shift stands out!
    if best_emotion != "neutral" and best_score < 0.66:
        best_emotion = "neutral"
        best_score = scores["neutral"]

    intensity = float(max(0.25, min(1.0, best_score * 0.92))) if best_emotion != "neutral" else 0.25
    meta = EMOTION_META[best_emotion]
    return {
        "emotion": best_emotion,
        "emoji": meta["emoji"],
        "label": meta["label"],
        "intensity": round(intensity, 2),
        "arousal": round(arousal, 2),
        "valence": round(valence, 2),
        "tension": round(tension, 2),
        "energy_db_rel": round(energy_db_rel, 2),
        "f0_semi_rel": round(f0_semi_rel, 2),
        "syllable_rate": feat["syllable_rate"],
        "delivery_cue": meta["cue"],
        "macro_envelope": feat["macro_envelope"],
        "features": feat,
    }


def fuse_llm_emotion_tag(emotion_info: dict, llm_output: str):
    """
    Parses an optional leading `[EMOTION:<label>]` tag emitted by the LLM translator,
    fusing semantic intent (e.g. confirming bitter/hateful or sarcastic meaning behind
    the words!) with the acoustic prosody read, and returns (cleaned_text, updated_emotion_info).
    """
    txt = (llm_output or "").strip()
    if not txt:
        return "", emotion_info
    m = _TAG_RE.match(txt)
    if not m:
        return txt, emotion_info

    cleaned = txt[m.end() :].strip().strip('"').strip()
    llm_em = _normalize_emotion_name(m.group(1))
    if not llm_em or not cleaned:
        return cleaned or txt, emotion_info

    updated = dict(emotion_info or {})
    ac_em = str(updated.get("emotion") or "neutral")
    ac_int = float(updated.get("intensity") or 0.35)

    # Acoustic prosody always anchors intensity; LLM sharpens semantic distinction
    # (especially hateful vs angry, sarcastic vs neutral, happy vs excited!).
    if llm_em == ac_em:
        new_em = llm_em
        new_int = min(1.0, max(ac_int, ac_int + 0.14))
    elif ac_em == "neutral" and llm_em != "neutral":
        new_em = llm_em
        new_int = max(0.55, min(0.85, ac_int + 0.28))
    elif (ac_em, llm_em) in (("angry", "hateful"), ("hateful", "angry"), ("happy", "excited"), ("excited", "happy"), ("neutral", "sarcastic"), ("angry", "sarcastic"), ("serious", "hateful"), ("serious", "angry")):
        # Semantic word meaning resolves acoustic ambiguity cleanly!
        new_em = llm_em
        new_int = max(0.62, min(1.0, ac_int + 0.08))
    elif ac_int < 0.72 and llm_em != "neutral":
        new_em = llm_em
        new_int = max(0.58, ac_int)
    else:
        # Very strong unmistakable acoustic signal (e.g. loud shouting or hushed whisper) keeps acoustic lead
        new_em = ac_em
        new_int = ac_int

    meta = EMOTION_META.get(new_em, EMOTION_META["neutral"])
    updated["emotion"] = new_em
    updated["emoji"] = meta["emoji"]
    updated["label"] = meta["label"]
    updated["intensity"] = round(float(new_int), 2)
    updated["delivery_cue"] = meta["cue"]
    updated["llm_emotion"] = llm_em
    return cleaned, updated


def compute_acting_params(
    emotion_info: dict,
    gender: str = "female",
    base_speed: float = 1.04,
    base_pitch: float = 0.0,
) -> dict:
    """
    Translates inferred emotion + intensity into concrete voice-acting synthesis
    and DSP parameters while keeping the character's locked voice identity intact.
    """
    em = str((emotion_info or {}).get("emotion") or "neutral").lower()
    intensity = float((emotion_info or {}).get("intensity") or 0.35)
    energy_db_rel = float((emotion_info or {}).get("energy_db_rel") or 0.0)
    is_male = (gender or "").lower() == "male"

    # Scale expressive adjustments smoothly by intensity (0.35..1.0)
    sc = max(0.0, min(1.0, (intensity - 0.18) / 0.82))

    # Expressive Kokoro style nudges (subtle 12-22% blend so character stays recognizable!)
    nudge_voice = ""
    nudge_w = 0.0
    speed_mult = 1.0
    pitch_delta = 0.0
    gain_mult = 1.0
    presence_db = 0.0
    warmth_db = 0.0
    air_db = 0.0
    grit = 0.0
    tremolo = 0.0
    breath_mix = 0.0

    if em == "angry":
        speed_mult = 1.0 + 0.09 * sc
        pitch_delta = 0.75 * sc
        gain_mult = 1.12 + 0.20 * sc
        presence_db = 2.8 * sc
        warmth_db = -1.0 * sc
        grit = 0.24 * sc
        nudge_voice = "am_fenrir" if is_male else "af_bella"
        nudge_w = 0.19 * sc
    elif em == "hateful":
        # Cold, biting, scathing delivery — deliberately slower & lower with sharp consonant edge
        speed_mult = 1.0 - 0.08 * sc
        pitch_delta = -1.15 * sc
        gain_mult = 1.04 + 0.12 * sc
        presence_db = 3.2 * sc
        warmth_db = -1.4 * sc
        air_db = 1.2 * sc
        grit = 0.20 * sc
        nudge_voice = "am_onyx" if is_male else "af_nicole"
        nudge_w = 0.20 * sc
    elif em == "excited":
        speed_mult = 1.0 + 0.14 * sc
        pitch_delta = 1.55 * sc
        gain_mult = 1.08 + 0.16 * sc
        presence_db = 1.6 * sc
        air_db = 2.4 * sc
        nudge_voice = "am_echo" if is_male else "af_sky"
        nudge_w = 0.20 * sc
    elif em == "happy":
        speed_mult = 1.0 + 0.06 * sc
        pitch_delta = 0.95 * sc
        gain_mult = 1.03 + 0.08 * sc
        warmth_db = 1.1 * sc
        air_db = 1.8 * sc
        nudge_voice = "am_adam" if is_male else "af_heart"
        nudge_w = 0.15 * sc
    elif em == "sad":
        speed_mult = 1.0 - 0.12 * sc
        pitch_delta = -1.15 * sc
        gain_mult = max(0.70, 0.92 - 0.18 * sc)
        warmth_db = 1.2 * sc
        air_db = -3.0 * sc
        presence_db = -1.4 * sc
        breath_mix = 0.025 * sc
        nudge_voice = "bm_george" if is_male else "af_nicole"
        nudge_w = 0.17 * sc
    elif em == "fearful":
        speed_mult = 1.0 + 0.11 * sc
        pitch_delta = 1.20 * sc
        gain_mult = 0.96 + 0.08 * sc
        presence_db = 1.5 * sc
        tremolo = 0.085 * sc
        breath_mix = 0.032 * sc
        nudge_voice = "am_echo" if is_male else "af_nova"
        nudge_w = 0.16 * sc
    elif em == "sarcastic":
        speed_mult = 1.0 - 0.06 * sc
        pitch_delta = -0.35 * sc
        gain_mult = 1.02
        presence_db = 1.8 * sc
        nudge_voice = "bm_lewis" if is_male else "bf_emma"
        nudge_w = 0.16 * sc
    elif em == "whisper":
        speed_mult = 1.0 - 0.08 * sc
        pitch_delta = -0.30 * sc
        gain_mult = max(0.55, 0.72 - 0.15 * sc)
        warmth_db = 2.0 * sc
        presence_db = -1.8 * sc
        air_db = 1.5 * sc
        breath_mix = 0.062 * sc
        nudge_voice = "bm_george" if is_male else "af_nicole"
        nudge_w = 0.18 * sc
    elif em == "serious":
        speed_mult = 1.0 - 0.04 * sc
        pitch_delta = -0.45 * sc
        gain_mult = 1.02
        warmth_db = 1.6 * sc
        presence_db = 1.1 * sc
        nudge_voice = "bm_george" if is_male else "bf_emma"
        nudge_w = 0.12 * sc

    # Blend subtle real relative loudness contrast from the original actor's recording!
    orig_loud_bias = max(0.84, min(1.18, 10.0 ** (max(-5.0, min(5.0, energy_db_rel)) / 42.0)))
    final_gain = round(max(0.54, min(1.36, gain_mult * orig_loud_bias)), 3)

    final_speed = round(max(0.82, min(1.28, float(base_speed or 1.04) * speed_mult)), 3)
    final_pitch = round(max(-4.2, min(4.2, float(base_pitch or 0.0) + pitch_delta)), 2)

    return {
        "emotion": em,
        "intensity": round(intensity, 2),
        "speed": final_speed,
        "pitch_semitones": final_pitch,
        "style_nudge_voice": nudge_voice,
        "style_nudge_weight": round(nudge_w, 3),
        "gain_mult": final_gain,
        "presence_db": round(presence_db, 2),
        "warmth_db": round(warmth_db, 2),
        "air_db": round(air_db, 2),
        "grit": round(grit, 3),
        "tremolo": round(tremolo, 3),
        "breath_mix": round(breath_mix, 4),
    }


def apply_emotional_acting_dsp(
    samples: np.ndarray,
    sr: int,
    acting: dict,
    macro_envelope=None,
) -> np.ndarray:
    """
    Applies broadcast-clean emotional vocal-tract sculpting & dynamic prosody
    envelope transfer onto synthesized English speech so the voice actor
    genuinely conveys anger, bitter venom, joy, sadness, fear, or whisper.
    """
    if samples is None or samples.size < 256 or not acting:
        return samples

    y = samples.astype(np.float32).copy()
    n = y.size

    # 1. Zero-phase FFT vocal-tract spectral sculpting (warmth / presence bite / air shelf)
    warmth_db = float(acting.get("warmth_db", 0.0) or 0.0)
    presence_db = float(acting.get("presence_db", 0.0) or 0.0)
    air_db = float(acting.get("air_db", 0.0) or 0.0)
    if abs(warmth_db) > 0.15 or abs(presence_db) > 0.15 or abs(air_db) > 0.15:
        spec = np.fft.rfft(y)
        freqs = np.fft.rfftfreq(n, d=1.0 / float(sr))
        gain = np.ones_like(freqs, dtype=np.float32)

        if abs(warmth_db) > 0.15:
            w_mask = np.clip((freqs - 110.0) / 90.0, 0.0, 1.0) * np.clip((520.0 - freqs) / 220.0, 0.0, 1.0)
            gain *= (1.0 + ((10.0 ** (warmth_db / 20.0)) - 1.0) * w_mask).astype(np.float32)
        if abs(presence_db) > 0.15:
            p_mask = np.clip((freqs - 1700.0) / 800.0, 0.0, 1.0) * np.clip((5600.0 - freqs) / 1400.0, 0.0, 1.0)
            gain *= (1.0 + ((10.0 ** (presence_db / 20.0)) - 1.0) * p_mask).astype(np.float32)
        if abs(air_db) > 0.15:
            a_mask = np.clip((freqs - 3000.0) / 1600.0, 0.0, 1.0)
            gain *= (1.0 + ((10.0 ** (air_db / 20.0)) - 1.0) * a_mask).astype(np.float32)

        y = np.fft.irfft(spec * gain, n=n).astype(np.float32)

    # 2. Subtle pressed-phonation vocal grit for angry / hateful intensity
    grit = float(acting.get("grit", 0.0) or 0.0)
    if grit > 0.02:
        peak = float(np.max(np.abs(y)) + 1e-8)
        drive = 1.0 + grit * 2.4
        sat = np.tanh((y / peak) * drive) / math.tanh(drive)
        y = (y * (1.0 - grit * 0.55) + (sat * peak) * (grit * 0.55)).astype(np.float32)

    # 3. Subtle 5.6 Hz nervous quiver for fearful / trembling lines
    tremolo = float(acting.get("tremolo", 0.0) or 0.0)
    if tremolo > 0.01:
        t = np.arange(n, dtype=np.float32) / float(sr)
        lfo = 1.0 - tremolo * (0.5 + 0.5 * np.sin(2.0 * math.pi * 5.6 * t))
        y = (y * lfo).astype(np.float32)

    # 4. Speech-envelope-gated airy breath layer for whisper / sad / fearful intimacy
    breath_mix = float(acting.get("breath_mix", 0.0) or 0.0)
    if breath_mix > 0.005 and n > 512:
        rng = np.random.default_rng(int(n % 65535) + 42)
        noise = rng.standard_normal(n).astype(np.float32)
        nspec = np.fft.rfft(noise)
        nfreqs = np.fft.rfftfreq(n, d=1.0 / float(sr))
        bp = np.clip((nfreqs - 1800.0) / 700.0, 0.0, 1.0) * np.clip((7200.0 - nfreqs) / 1400.0, 0.0, 1.0)
        breath = np.fft.irfft(nspec * bp.astype(np.float32), n=n).astype(np.float32)
        b_rms = float(np.sqrt(np.mean(breath * breath)) + 1e-8)
        y_rms = float(np.sqrt(np.mean(y * y)) + 1e-8)
        # Gate breath strictly by the voice's own smoothed amplitude envelope so silences stay clean!
        win_e = max(16, int(sr * 0.025))
        kernel = np.ones(win_e, dtype=np.float32) / float(win_e)
        amp_env = np.convolve(np.abs(y), kernel, mode="same")
        amp_env = amp_env / (float(np.max(amp_env)) + 1e-8)
        breath_shaped = breath * (y_rms / b_rms) * amp_env * breath_mix * 2.2
        y = (y + breath_shaped).astype(np.float32)

    # 5. Macro stress-envelope prosody transfer (original actor's emphasis peaks -> English actor!)
    if macro_envelope and len(macro_envelope) >= 4 and acting.get("emotion", "neutral") != "neutral":
        m = np.asarray(macro_envelope, dtype=np.float32)
        # Gentle bounded emphasis curve (0.80x..1.26x) so emphasis swells naturally without pumping
        m_scaled = np.clip(1.0 + (m - 1.0) * 0.42, 0.80, 1.26)
        x_old = np.linspace(0.0, 1.0, num=m_scaled.size)
        x_new = np.linspace(0.0, 1.0, num=n)
        curve = np.interp(x_new, x_old, m_scaled).astype(np.float32)
        y = (y * curve).astype(np.float32)

    return y
