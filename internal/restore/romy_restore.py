#!/opt/comfyui/venv/bin/python
"""
Romy Vintage Commercial & Video Restoration Pipeline (ZN2 CUDA FP16 + FFmpeg NVENC).

Designed for low-resolution VHS, broadcast tape, VCD (MPEG-1), and Cinepak recordings
— both animated/cel-art AND live-action commercials:

  Stage 1 — Forensic Probe & Pre-Clean (FFmpeg):
    * Auto-detects interlacing (idet -> bwdif) so progressive clips aren't softened.
    * Auto-detects B&W monochrome footage (eliminates VHS rainbow/chroma noise).
    * Auto-classifies Animated vs Live-Action (or explicit --mode animated|live).
    * Corrects broken VCD/NTSC non-square SAR (e.g. 352x240 -> clean 4:3 square pixels).
    * Removes MPEG-1/Cinepak macroblocks (deblock), temporal VHS snow (hqdn3d/atadenoise),
      color banding (deband), and optional bottom VHS head-switching bars (--vhs-crop).

  Stage 2 — CUDA FP16 Neural Super-Resolution (spandrel + PyTorch CUDA):
    * Animated mode : RealESRGAN_x4plus_anime_6B (razor-sharp ink lines, clean cel fills)
    * Live mode     : RealESRGAN_x4plus (natural texture & detail, subtle source blend)
    * Streams raw frames directly between ffmpeg decode -> GPU FP16 -> ffmpeg encode
      (zero intermediate PNG disk bloat; auto-tiled for low VRAM safety).

  Stage 3 — Broadcast Post-Mastering & Audio Restoration:
    * Square-pixel HD mastering (default 1080p: 1440x1080 for 4:3, 1920x1080 for 16:9).
    * Subtle Contrast-Adaptive Sharpen (CAS) + optional fine film grain (avoids plastic look).
    * Vintage audio cleanup: 65 Hz rumble filter + FFT tape-hiss removal (afftdn) +
      optional 60 Hz hum notch + EBU R128 loudness normalization -> 48 kHz AAC 192k.
    * Fast RTX 4060 NVENC encoding (h264_nvenc / hevc_nvenc) with libx264 fallback.
"""

import argparse
import json
import math
import os
import queue
import re
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.request
from pathlib import Path

import cv2
import numpy as np
import torch
import spandrel

MODELS_DEFAULT_DIR = Path.home() / ".local" / "share" / "romy-restore" / "models"
VIDEO_EXTS = {".mp4", ".mkv", ".avi", ".mov", ".webm", ".mpg", ".mpeg", ".ts", ".m4v", ".wmv", ".flv", ".vob"}

MODEL_CATALOG = {
    "animated": {
        "filename": "RealESRGAN_x4plus_anime_6B.pth",
        "url": "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.2.2.4/RealESRGAN_x4plus_anime_6B.pth",
        "min_bytes": 15_000_000,
    },
    "live": {
        "filename": "RealESRGAN_x4plus.pth",
        "url": "https://github.com/xinntao/Real-ESRGAN/releases/download/v0.1.0/RealESRGAN_x4plus.pth",
        "min_bytes": 50_000_000,
    },
}


def download_model(kind: str, models_dir: Path) -> Path:
    spec = MODEL_CATALOG[kind]
    models_dir.mkdir(parents=True, exist_ok=True)
    # Check shared system / Romy / ComfyUI upscale model caches first to avoid duplicate downloads
    for candidate in (
        models_dir / spec["filename"],
        Path("/home/ai_ssd/models/restore") / spec["filename"],
        Path("/home/ai_ssd/models/upscale") / spec["filename"],
        Path("/opt/comfyui/models/upscale_models") / spec["filename"],
    ):
        try:
            if candidate.exists() and candidate.stat().st_size >= spec["min_bytes"]:
                return candidate
        except OSError:
            continue

    dest = models_dir / spec["filename"]
    print(f"[romy-restore] Downloading {spec['filename']} -> {dest} …", flush=True)
    tmp = dest.with_suffix(".part")
    req = urllib.request.Request(spec["url"], headers={"User-Agent": "RomyRestore/1.0"})
    with urllib.request.urlopen(req, timeout=300) as resp, open(tmp, "wb") as out:
        shutil.copyfileobj(resp, out, length=1024 * 1024)
    if tmp.stat().st_size < spec["min_bytes"]:
        tmp.unlink(missing_ok=True)
        raise RuntimeError(f"Downloaded {spec['filename']} was unexpectedly small")
    tmp.replace(dest)
    print(f"[romy-restore] Ready: {dest} ({dest.stat().st_size / (1024*1024):.1f} MB)", flush=True)
    return dest


def probe_video(path: Path) -> dict:
    cmd = [
        "ffprobe", "-v", "error",
        "-show_entries", "format=duration,bit_rate:stream=codec_type,codec_name,width,height,sample_aspect_ratio,display_aspect_ratio,avg_frame_rate,r_frame_rate,field_order,sample_rate,channels",
        "-of", "json", str(path),
    ]
    data = json.loads(subprocess.check_output(cmd).decode("utf-8"))
    v_stream = next((s for s in data.get("streams", []) if s.get("codec_type") == "video"), None)
    a_stream = next((s for s in data.get("streams", []) if s.get("codec_type") == "audio"), None)
    if not v_stream:
        raise RuntimeError(f"No video stream found in {path}")

    def parse_rate(r_str: str) -> float:
        if not r_str or r_str in ("0/0", "N/A"):
            return 0.0
        if "/" in r_str:
            a, b = r_str.split("/", 1)
            return float(a) / float(b) if float(b) != 0 else 0.0
        return float(r_str)

    fps = parse_rate(v_stream.get("avg_frame_rate", "")) or parse_rate(v_stream.get("r_frame_rate", "")) or 29.97
    if fps > 60.5 or fps < 5.0:
        fps = parse_rate(v_stream.get("r_frame_rate", "")) or 29.97
    dur = float(data.get("format", {}).get("duration") or 0.0)
    w = int(v_stream["width"])
    h = int(v_stream["height"])
    dar_str = v_stream.get("display_aspect_ratio", "")
    dar = w / float(h)
    if dar_str and ":" in dar_str:
        try:
            da, db = dar_str.split(":", 1)
            if float(db) > 0:
                dar = float(da) / float(db)
        except Exception:
            pass
    # Fix known corrupted VCD/NTSC SAR headers (e.g. 352x240 MPEG-1 with broken SAR 49:33 -> 2.18 DAR)
    if (w, h) in ((352, 240), (352, 288), (320, 240), (204, 152)) and (dar > 1.65 or dar < 1.15):
        dar = 4.0 / 3.0
    elif (w, h) in ((352, 240), (352, 288)):
        dar = 4.0 / 3.0

    return {
        "width": w,
        "height": h,
        "fps": fps,
        "duration": dur,
        "dar": dar,
        "codec": v_stream.get("codec_name", ""),
        "field_order": v_stream.get("field_order", ""),
        "has_audio": a_stream is not None,
        "audio_sr": int(a_stream.get("sample_rate") or 0) if a_stream else 0,
        "audio_ch": int(a_stream.get("channels") or 0) if a_stream else 0,
    }


def detect_interlaced(path: Path) -> bool:
    """Runs ffmpeg idet on up to 150 frames to decide if deinterlacing (bwdif) is genuinely needed."""
    cmd = [
        "ffmpeg", "-nostdin", "-hide_banner",
        "-i", str(path), "-vf", "idet", "-frames:v", "150", "-an", "-f", "null", "-",
    ]
    proc = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    tff = bff = prog = 0
    for line in proc.stderr.splitlines():
        if "Multi frame detection:" in line:
            m = re.search(r"TFF:\s*(\d+)\s+BFF:\s*(\d+)\s+Progressive:\s*(\d+)", line)
            if m:
                tff, bff, prog = int(m.group(1)), int(m.group(2)), int(m.group(3))
    interlaced = tff + bff
    return interlaced > 20 and interlaced > prog * 0.35


def analyze_content_type(path: Path, info: dict) -> dict:
    """
    Samples 7 evenly-spaced frames to auto-detect:
      - is_bw: monochrome/B&W footage (mean chroma deviation < 4.8)
      - detected_mode: "animated" vs "live" using median-denoised flatness,
        cel color saturation, and ink-outline contrast (robust against MPEG-1/Cinepak ringing)
    """
    dur = max(2.0, info["duration"])
    sample_times = [dur * f for f in (0.12, 0.24, 0.36, 0.48, 0.60, 0.72, 0.84)]
    chroma_devs = []
    flat_ratios = []
    sat_ratios = []
    for ts in sample_times:
        cmd = [
            "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
            "-ss", f"{ts:.2f}", "-i", str(path),
            "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "bgr24", "pipe:1",
        ]
        try:
            raw = subprocess.check_output(cmd)
        except Exception:
            continue
        expected = info["width"] * info["height"] * 3
        if len(raw) < expected:
            continue
        img = np.frombuffer(raw[:expected], dtype=np.uint8).reshape((info["height"], info["width"], 3))
        if float(np.mean(img)) < 12.0:
            continue
        ycrcb = cv2.cvtColor(img, cv2.COLOR_BGR2YCrCb).astype(np.float32)
        cb_dev = float(np.mean(np.abs(ycrcb[:, :, 1] - 128.0)))
        cr_dev = float(np.mean(np.abs(ycrcb[:, :, 2] - 128.0)))
        chroma_devs.append(max(cb_dev, cr_dev))

        gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY)
        # 3x3 median filter suppresses MPEG-1 ringing/mosquito noise while preserving cel ink lines
        smooth = cv2.medianBlur(gray, 3)
        gx = cv2.Sobel(smooth, cv2.CV_32F, 1, 0, ksize=3)
        gy = cv2.Sobel(smooth, cv2.CV_32F, 0, 1, ksize=3)
        mag = np.sqrt(gx * gx + gy * gy)
        flat_ratios.append(float(np.mean(mag < 16.0)))

        hsv = cv2.cvtColor(img, cv2.COLOR_BGR2HSV)
        sat_ratios.append(float(np.mean(hsv[:, :, 1] > 110)))

    is_bw = bool(chroma_devs and float(np.median(chroma_devs)) < 4.8)
    median_flat = float(np.median(flat_ratios)) if flat_ratios else 0.45
    median_sat = float(np.median(sat_ratios)) if sat_ratios else 0.0

    # Painted cel cartoons (1930s-1990s) after median denoising score >= 0.44 flat,
    # or >= 0.38 with vivid cel color saturation, or >= 0.33 on heavily compressed B&W cel clips.
    is_animated = (
        median_flat >= 0.44
        or (not is_bw and median_sat >= 0.24 and median_flat >= 0.38)
        or (is_bw and median_flat >= 0.33)
    )
    detected_mode = "animated" if is_animated else "live"
    return {
        "is_bw": is_bw,
        "detected_mode": detected_mode,
        "median_flat": round(median_flat, 3),
        "median_sat": round(median_sat, 3),
    }


class SpandrelUpscaler:
    """VRAM-safe CUDA FP16 tiled super-resolution runner powered by spandrel."""

    def __init__(self, model_path: Path, tile_size: int = 384, tile_pad: int = 16, force_cpu: bool = False):
        self.device = torch.device("cuda" if (torch.cuda.is_available() and not force_cpu) else "cpu")
        self.use_fp16 = self.device.type == "cuda"
        self.tile_size = tile_size
        self.tile_pad = tile_pad
        if self.device.type == "cuda":
            torch.backends.cudnn.benchmark = True

        loaded = spandrel.ModelLoader(device="cpu").load_from_file(str(model_path))
        self.scale = int(getattr(loaded, "scale", 4))
        self.model = loaded.model.eval().to(self.device)
        if self.use_fp16:
            self.model = self.model.half()
        self.dtype = torch.float16 if self.use_fp16 else torch.float32

    @torch.inference_mode()
    def upscale_rgb_batch(self, frames_rgb: list) -> list:
        """Upscales a batch of HxWx3 uint8 RGB frames -> list of (H*s)x(W*s)x3 uint8 RGB frames."""
        if not frames_rgb:
            return []
        h, w = frames_rgb[0].shape[:2]
        scale = self.scale

        # If frame fits comfortably inside one tile (e.g. 352x240, 480x360), run single-pass batched!
        if w <= self.tile_size and h <= self.tile_size:
            arr = np.stack(frames_rgb, axis=0).astype(np.float32) / 255.0
            t = torch.from_numpy(arr).permute(0, 3, 1, 2).to(device=self.device, dtype=self.dtype)
            out = self.model(t).float().clamp_(0.0, 1.0)
            out_np = (out.permute(0, 2, 3, 1).cpu().numpy() * 255.0 + 0.5).astype(np.uint8)
            return [out_np[i] for i in range(out_np.shape[0])]

        # Tiled path for 480p/720p+ sources so 8 GiB RTX 4060 never OOMs.
        results = []
        for frame in frames_rgb:
            t_in = torch.from_numpy(frame.astype(np.float32) / 255.0).permute(2, 0, 1).unsqueeze(0)
            t_in = t_in.to(device=self.device, dtype=self.dtype)
            out_t = torch.zeros((1, 3, h * scale, w * scale), device="cpu", dtype=torch.float32)
            tiles_x = math.ceil(w / self.tile_size)
            tiles_y = math.ceil(h / self.tile_size)
            for ty in range(tiles_y):
                for tx in range(tiles_x):
                    ox = tx * self.tile_size
                    oy = ty * self.tile_size
                    ox2 = min(ox + self.tile_size, w)
                    oy2 = min(oy + self.tile_size, h)
                    ix = max(ox - self.tile_pad, 0)
                    iy = max(oy - self.tile_pad, 0)
                    ix2 = min(ox2 + self.tile_pad, w)
                    iy2 = min(oy2 + self.tile_pad, h)
                    tile_out = self.model(t_in[:, :, iy:iy2, ix:ix2]).float().clamp_(0.0, 1.0).cpu()
                    px = (ox - ix) * scale
                    py = (oy - iy) * scale
                    px2 = (ox2 - ix) * scale
                    py2 = (oy2 - iy) * scale
                    out_t[:, :, oy * scale : oy2 * scale, ox * scale : ox2 * scale] = tile_out[:, :, py:py2, px:px2]
            out_img = (out_t.squeeze(0).permute(1, 2, 0).numpy() * 255.0 + 0.5).astype(np.uint8)
            results.append(out_img)
        return results


def has_nvenc() -> bool:
    try:
        out = subprocess.check_output(["ffmpeg", "-hide_banner", "-encoders"], stderr=subprocess.DEVNULL).decode("utf-8", errors="ignore")
        return "h264_nvenc" in out
    except Exception:
        return False


def build_pre_vf(mode: str, interlaced: bool, is_bw: bool, vhs_crop: int, codec: str) -> str:
    filters = []
    if interlaced:
        filters.append("bwdif=mode=send_frame:parity=auto:deint=all")
    if vhs_crop > 0:
        filters.append(f"crop=iw:ih-{vhs_crop}:0:0")
    low_codec = (codec or "").lower()
    if mode == "animated":
        # Aggressively smooth MPEG-1 / Cinepak block edges & mosquito noise BEFORE neural upscaling!
        block_sz = 4 if "cinepak" in low_codec else 8
        filters.append(f"deblock=filter=strong:block={block_sz}")
        filters.append("hqdn3d=2.4:1.8:4.5:3.2")
        filters.append("deband=1thr=0.025:2thr=0.025:3thr=0.025:range=16")
    else:
        # Live-action VHS / broadcast: temporal snow/grain reduction while keeping real texture!
        filters.append("deblock=filter=weak:block=8")
        filters.append("atadenoise=0a=0.03:0b=0.06:1a=0.03:1b=0.06:2a=0.03:2b=0.06")
        filters.append("hqdn3d=1.2:1.6:2.5:3.0")
    if is_bw:
        # Pure neutral monochrome (kills VHS rainbow chroma bleed on 1930s-60s B&W!)
        filters.append("hue=s=0")
    return ",".join(filters)


def build_post_vf(target_w: int, target_h: int, mode: str, is_bw: bool, grain: int, contrast_restore: bool) -> str:
    filters = [f"scale={target_w}:{target_h}:flags=lanczos"]
    if contrast_restore:
        if is_bw:
            filters.append("eq=contrast=1.06:brightness=-0.015:gamma=0.98")
        elif mode == "animated":
            filters.append("eq=contrast=1.05:saturation=1.10:gamma=0.98")
        else:
            filters.append("eq=contrast=1.04:saturation=1.06:gamma=0.99")
    if is_bw:
        filters.append("hue=s=0")
    # Subtle Contrast-Adaptive Sharpen (crisp without halos)
    cas_strength = 0.16 if mode == "animated" else 0.12
    filters.append(f"cas={cas_strength:.2f}")
    if grain > 0:
        # Organic temporal fine film grain prevents "plastic AI" look on vintage commercials & cartoons!
        filters.append(f"noise=alls={grain}:allf=t+u")
    filters.append("setsar=1")
    return ",".join(filters)


def build_audio_af(remove_hum: bool, audio_sr: int) -> str:
    filters = ["highpass=f=65"]
    if remove_hum:
        filters.append("equalizer=f=60:t=q:w=14:g=-14")
        filters.append("equalizer=f=120:t=q:w=18:g=-8")
    # Adaptive FFT denoise tailored for VHS tape hiss / 8-bit PCM quantization noise
    nf = -22 if (audio_sr > 0 and audio_sr <= 16000) else -28
    filters.append(f"afftdn=nf={nf}:tn=1")
    filters.append("acompressor=threshold=-20dB:ratio=2.2:attack=12:release=140:makeup=2")
    filters.append("loudnorm=I=-16:TP=-1.5:LRA=11")
    return ",".join(filters)


def emit_event(args, payload: dict):
    if getattr(args, "progress_json", False):
        print(json.dumps(payload, separators=(",", ":")), flush=True)


def save_before_after_comparison(
    src_path: Path,
    dst_path: Path,
    out_jpg: Path,
    frame_idx: int,
    start_sec: float,
    vhs_crop: int,
    target_w: int,
    target_h: int,
) -> bool:
    """
    Generates a 100% frame-exact side-by-side Before (left) vs Restored (right) JPEG.
    Uses identical `-ss start_sec` + `select=eq(n,frame_idx)` on both streams so MPEG-1 GOP
    boundaries never cause frame drift between BEFORE and AFTER.
    """
    def grab_exact(p: Path, use_start: bool, crop_bottom: int, nearest: bool):
        cmd = ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error"]
        if use_start and start_sec > 0:
            cmd += ["-ss", f"{start_sec:.2f}"]
        cmd += ["-i", str(p)]
        vf_parts = [f"select=eq(n\\,{frame_idx})"]
        if crop_bottom > 0:
            vf_parts.append(f"crop=iw:ih-{crop_bottom}:0:0")
        if nearest:
            vf_parts.append(f"scale={target_w}:{target_h}:flags=neighbor")
        else:
            vf_parts.append(f"scale={target_w}:{target_h}:flags=lanczos")
        cmd += ["-vf", ",".join(vf_parts), "-vsync", "0", "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "bgr24", "pipe:1"]
        raw = subprocess.check_output(cmd)
        expected = target_w * target_h * 3
        if len(raw) < expected:
            raise RuntimeError(f"Frame {frame_idx} not returned from {p.name}")
        return np.frombuffer(raw[:expected], dtype=np.uint8).reshape((target_h, target_w, 3)).copy()

    try:
        before = grab_exact(src_path, use_start=True, crop_bottom=vhs_crop, nearest=True)
        after = grab_exact(dst_path, use_start=False, crop_bottom=0, nearest=False)
        cv2.rectangle(before, (16, 16), (340, 62), (0, 0, 0), -1)
        cv2.putText(before, "BEFORE (Original)", (28, 48), cv2.FONT_HERSHEY_SIMPLEX, 0.9, (180, 180, 255), 2, cv2.LINE_AA)
        cv2.rectangle(after, (16, 16), (430, 62), (0, 0, 0), -1)
        cv2.putText(after, "AFTER (Romy Restored)", (28, 48), cv2.FONT_HERSHEY_SIMPLEX, 0.9, (120, 255, 160), 2, cv2.LINE_AA)
        combo = np.hstack([before, after])
        if combo.shape[1] > 1920:
            sc = 1920.0 / combo.shape[1]
            combo = cv2.resize(combo, (1920, int(round(combo.shape[0] * sc))), interpolation=cv2.INTER_AREA)
        cv2.imwrite(str(out_jpg), combo, [int(cv2.IMWRITE_JPEG_QUALITY), 92])
        print(f"[romy-restore] Saved comparison image: {out_jpg}", flush=True)
        return True
    except Exception as err:
        print(f"[romy-restore] Comparison image skipped: {err}", file=sys.stderr)
        return False


def restore_file(src: Path, dst: Path, args, upscaler_cache: dict):
    t0 = time.perf_counter()
    info = probe_video(src)
    interlaced = False if args.no_deinterlace else detect_interlaced(src)
    content = analyze_content_type(src, info)

    mode = args.mode
    if mode == "auto":
        mode = content["detected_mode"]
    is_bw = content["is_bw"] and not args.keep_color

    # Target square-pixel dimensions (even numbers for H.264/HEVC)
    dar = info["dar"]
    if args.aspect == "4:3":
        dar = 4.0 / 3.0
    elif args.aspect == "16:9":
        dar = 16.0 / 9.0
    target_h = int(args.height)
    target_h -= target_h % 2
    target_w = int(round(target_h * dar))
    target_w -= target_w % 2

    src_w = info["width"]
    src_h = max(16, info["height"] - args.vhs_crop)
    fps = info["fps"]

    print(
        f"\n[romy-restore] === {src.name} ===\n"
        f"  Source  : {info['width']}x{info['height']} ({info['codec']}, {fps:.2f} fps, {info['duration']:.1f}s) -> DAR {dar:.3f}\n"
        f"  Profile : mode={mode} | bw={is_bw} | interlaced={interlaced} | target={target_w}x{target_h}",
        flush=True,
    )

    # Load or reuse cached spandrel FP16 upscaler for this mode
    if mode not in upscaler_cache:
        model_path = download_model(mode, Path(args.models_dir))
        upscaler_cache[mode] = SpandrelUpscaler(
            model_path, tile_size=args.tile_size, tile_pad=16, force_cpu=args.cpu
        )
    upscaler = upscaler_cache[mode]
    up_w = src_w * upscaler.scale
    up_h = src_h * upscaler.scale

    # Adaptive batch size based on free VRAM on RTX 4060 (plays nice if Romy/Ollama is busy!)
    batch_size = args.batch_size
    if upscaler.device.type == "cuda":
        try:
            free_b, _ = torch.cuda.mem_get_info()
            free_mb = free_b / (1024 * 1024)
            if free_mb < 1200:
                batch_size = 1
            elif free_mb < 2500:
                batch_size = min(batch_size, 2)
        except Exception:
            batch_size = 1

    pre_vf = build_pre_vf(mode, interlaced, is_bw, args.vhs_crop, info["codec"])
    post_vf = build_post_vf(target_w, target_h, mode, is_bw, args.grain, not args.no_color_restore)

    dst.parent.mkdir(parents=True, exist_ok=True)

    # 1. Start FFmpeg decoder (applies forensic pre-clean and streams raw RGB24 frames)
    dec_cmd = ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error"]
    if args.start_sec > 0:
        dec_cmd += ["-ss", f"{args.start_sec:.2f}"]
    dec_cmd += ["-i", str(src)]
    if args.preview_sec > 0:
        dec_cmd += ["-t", f"{args.preview_sec:.2f}"]
    if pre_vf:
        dec_cmd += ["-vf", pre_vf]
    dec_cmd += ["-vsync", "0", "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1"]

    # 2. Start FFmpeg encoder (takes upscaled RGB24 frames + restored audio from original file)
    enc_cmd = [
        "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
        "-f", "rawvideo", "-vcodec", "rawvideo",
        "-pix_fmt", "rgb24", "-s", f"{up_w}x{up_h}", "-r", f"{fps:.6f}",
        "-i", "pipe:0",
    ]
    if info["has_audio"]:
        if args.start_sec > 0:
            enc_cmd += ["-ss", f"{args.start_sec:.2f}"]
        enc_cmd += ["-i", str(src)]
        if args.preview_sec > 0:
            enc_cmd += ["-t", f"{args.preview_sec:.2f}"]
        enc_cmd += ["-map", "0:v:0", "-map", "1:a:0"]
    else:
        enc_cmd += ["-map", "0:v:0"]

    enc_cmd += ["-vf", post_vf]

    use_nvenc = (not args.x264) and has_nvenc() and upscaler.device.type == "cuda"
    if use_nvenc:
        vcodec = "hevc_nvenc" if args.codec == "hevc" else "h264_nvenc"
        enc_cmd += [
            "-c:v", vcodec, "-preset", "p5", "-rc", "vbr",
            "-cq", str(args.crf), "-b:v", "0", "-pix_fmt", "yuv420p",
        ]
    else:
        vcodec = "libx265" if args.codec == "hevc" else "libx264"
        enc_cmd += ["-c:v", vcodec, "-preset", "slow", "-crf", str(args.crf), "-pix_fmt", "yuv420p"]

    if info["has_audio"]:
        if args.no_audio_clean:
            enc_cmd += ["-c:a", "aac", "-b:a", "192k", "-ar", "48000"]
        else:
            af = build_audio_af(args.remove_hum, info["audio_sr"])
            enc_cmd += ["-af", af, "-c:a", "aac", "-b:a", "192k", "-ar", "48000"]

    enc_cmd += ["-shortest", "-movflags", "+faststart", str(dst)]

    dec_proc = subprocess.Popen(dec_cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    enc_proc = subprocess.Popen(enc_cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)

    frame_bytes = src_w * src_h * 3
    blend = max(0.0, min(0.5, float(args.blend)))
    # Subtle default blend (0.12) on live action preserves authentic skin micro-texture
    if blend == 0.0 and mode == "live" and not args.no_auto_blend:
        blend = 0.12

    total_est = int(round((args.preview_sec if args.preview_sec > 0 else info["duration"]) * fps))
    emit_event(args, {
        "event": "start",
        "file": src.name,
        "output": str(dst),
        "source_width": info["width"],
        "source_height": info["height"],
        "target_width": target_w,
        "target_height": target_h,
        "fps": round(fps, 3),
        "duration": round(info["duration"], 2),
        "mode": mode,
        "is_bw": is_bw,
        "interlaced": interlaced,
        "codec": vcodec,
        "total_frames": total_est,
    })

    frames_done = 0
    batch = []

    # Async writer thread overlaps FFmpeg post-filtering/NVENC with CUDA FP16 inference
    write_q: "queue.Queue[object]" = queue.Queue(maxsize=4)
    write_err: list = []

    def writer_loop():
        try:
            while True:
                item = write_q.get()
                if item is None:
                    break
                orig_list, up_list = item
                for orig_f, up_f in zip(orig_list, up_list):
                    if blend > 0.005:
                        bic = cv2.resize(orig_f, (up_w, up_h), interpolation=cv2.INTER_CUBIC)
                        up_f = cv2.addWeighted(up_f, 1.0 - blend, bic, blend, 0)
                    enc_proc.stdin.write(up_f.tobytes())
        except Exception as exc:
            write_err.append(exc)
        finally:
            if enc_proc.stdin:
                try:
                    enc_proc.stdin.close()
                except Exception:
                    pass

    writer_thread = threading.Thread(target=writer_loop, daemon=True)
    writer_thread.start()

    def flush_batch(items: list):
        nonlocal frames_done
        if not items:
            return
        if write_err:
            raise write_err[0]
        upscaled = upscaler.upscale_rgb_batch(items)
        write_q.put((list(items), upscaled))
        frames_done += len(items)
        if frames_done % 50 < len(items) or (total_est > 0 and frames_done >= total_est):
            elapsed = max(0.01, time.perf_counter() - t0)
            cur_fps = frames_done / elapsed
            pct = min(99.5, 100.0 * frames_done / max(1, total_est)) if total_est > 0 else 0.0
            eta_sec = max(0.0, (total_est - frames_done) / max(0.1, cur_fps)) if total_est > frames_done else 0.0
            if not getattr(args, "progress_json", False):
                print(f"  progress: {frames_done}/{total_est or '?'} frames ({pct:.0f}%) · {cur_fps:.1f} fps · {vcodec}", flush=True)
            emit_event(args, {
                "event": "progress",
                "file": src.name,
                "frames": frames_done,
                "total_frames": total_est,
                "percent": round(pct, 1),
                "fps": round(cur_fps, 1),
                "eta_sec": round(eta_sec, 1),
            })

    try:
        while True:
            raw = dec_proc.stdout.read(frame_bytes)
            if not raw or len(raw) < frame_bytes:
                break
            fr = np.frombuffer(raw, dtype=np.uint8).reshape((src_h, src_w, 3)).copy()
            batch.append(fr)
            if len(batch) >= batch_size:
                flush_batch(batch)
                batch.clear()
        if batch:
            flush_batch(batch)
            batch.clear()
    finally:
        write_q.put(None)
        writer_thread.join(timeout=60)
        dec_err = dec_proc.stderr.read().decode("utf-8", errors="ignore").strip() if dec_proc.stderr else ""
        enc_err = enc_proc.stderr.read().decode("utf-8", errors="ignore").strip() if enc_proc.stderr else ""
        dec_rc = dec_proc.wait()
        enc_rc = enc_proc.wait()
        if write_err:
            raise RuntimeError(f"encoder pipe failed: {write_err[0]} ({enc_err})")
        if enc_rc != 0:
            raise RuntimeError(f"ffmpeg encode failed (rc={enc_rc}): {enc_err}")
        if dec_rc != 0 and frames_done == 0:
            raise RuntimeError(f"ffmpeg decode failed (rc={dec_rc}): {dec_err}")

    elapsed = time.perf_counter() - t0
    size_mb = dst.stat().st_size / (1024 * 1024) if dst.exists() else 0.0
    print(f"[romy-restore] Done: {dst} ({size_mb:.1f} MB, {frames_done} frames in {elapsed:.1f}s -> {frames_done/max(0.01,elapsed):.1f} fps)", flush=True)

    comp_path = ""
    if args.compare and frames_done > 2:
        comp_jpg = dst.with_name(dst.stem + "_compare.jpg")
        # For short previews use midpoint; for full videos skip opening titles (~45s in)
        if args.start_sec > 0 or frames_done <= int(fps * 60):
            compare_idx = max(1, min(frames_done - 2, int(frames_done * 0.45)))
        else:
            compare_idx = max(1, min(frames_done - 2, int(fps * 45)))
        if save_before_after_comparison(src, dst, comp_jpg, compare_idx, args.start_sec, args.vhs_crop, target_w, target_h):
            comp_path = str(comp_jpg)

    emit_event(args, {
        "event": "done",
        "file": src.name,
        "output": str(dst),
        "compare_image": comp_path,
        "size_mb": round(size_mb, 2),
        "frames": frames_done,
        "elapsed_sec": round(elapsed, 1),
        "fps": round(frames_done / max(0.01, elapsed), 1),
        "mode": mode,
        "is_bw": is_bw,
        "target_width": target_w,
        "target_height": target_h,
    })


def main():
    p = argparse.ArgumentParser(description="Romy Vintage Commercial & Video Restoration Pipeline (CUDA FP16 + FFmpeg NVENC)")
    p.add_argument("input", help="Input video file OR folder of videos")
    p.add_argument("-o", "--out", default="", help="Output file or directory (default: <input_dir>/restored/)")
    p.add_argument("--mode", choices=["auto", "animated", "live"], default="auto", help="Content restoration profile (default: auto)")
    p.add_argument("--height", type=int, default=1080, help="Target output height in pixels (default: 1080 -> 1440x1080 for 4:3)")
    p.add_argument("--aspect", choices=["auto", "4:3", "16:9"], default="auto", help="Force display aspect ratio (default: auto with VCD SAR fix)")
    p.add_argument("--vhs-crop", type=int, default=0, help="Crop N pixels off bottom to remove VHS head-switching noise bar (e.g. 8-12)")
    p.add_argument("--grain", type=int, default=3, help="Subtle organic film grain strength 0..10 (default: 3; 0 = ultra-clean)")
    p.add_argument("--blend", type=float, default=0.0, help="Blend fraction (0.0-0.5) of original bicubic frame to keep micro-texture")
    p.add_argument("--no-auto-blend", action="store_true", help="Disable automatic 0.12 natural texture blend on live-action clips")
    p.add_argument("--no-deinterlace", action="store_true", help="Skip automatic idet/bwdif deinterlacing")
    p.add_argument("--no-color-restore", action="store_true", help="Skip subtle contrast/saturation restoration")
    p.add_argument("--keep-color", action="store_true", help="Do not enforce neutral monochrome on detected B&W footage")
    p.add_argument("--no-audio-clean", action="store_true", help="Skip FFT tape-hiss removal & loudness normalization")
    p.add_argument("--remove-hum", action="store_true", help="Apply 60 Hz / 120 Hz broadcast AC hum notch filter")
    p.add_argument("--codec", choices=["h264", "hevc"], default="h264", help="Output video codec (default: h264)")
    p.add_argument("--crf", type=int, default=18, help="Quality target (lower=better, default: 18)")
    p.add_argument("--x264", action="store_true", help="Use CPU libx264/libx265 instead of NVIDIA NVENC")
    p.add_argument("--batch-size", type=int, default=4, help="GPU frame batch size (auto-scales down if VRAM is tight)")
    p.add_argument("--tile-size", type=int, default=384, help="Tile size for >384px inputs (default: 384)")
    p.add_argument("--cpu", action="store_true", help="Force CPU inference instead of CUDA")
    p.add_argument("--start-sec", type=float, default=0.0, help="Optional start timestamp (seconds) for test previews")
    p.add_argument("--preview-sec", type=float, default=0.0, help="Render only N seconds for quick preview testing")
    p.add_argument("--compare", action="store_true", help="Save a side-by-side BEFORE/AFTER comparison JPEG")
    p.add_argument("--progress-json", action="store_true", help="Emit single-line JSON progress events for Romy Core integration")
    p.add_argument("--models-dir", default=str(MODELS_DEFAULT_DIR), help="Directory for cached Real-ESRGAN weights")
    args = p.parse_args()

    inp = Path(args.input).expanduser().resolve()
    if not inp.exists():
        print(f"Error: input path not found: {inp}", file=sys.stderr)
        sys.exit(1)

    upscaler_cache = {}
    if inp.is_file():
        if args.out:
            out_p = Path(args.out).expanduser().resolve()
            if out_p.is_dir() or str(args.out).endswith("/"):
                out_p = out_p / f"{inp.stem}_restored.mp4"
        else:
            out_p = inp.parent / "restored" / f"{inp.stem}_restored.mp4"
        restore_file(inp, out_p, args, upscaler_cache)
    else:
        out_dir = Path(args.out).expanduser().resolve() if args.out else (inp / "restored")
        files = sorted(f for f in inp.iterdir() if f.is_file() and f.suffix.lower() in VIDEO_EXTS)
        if not files:
            print(f"No video files found in {inp}", file=sys.stderr)
            sys.exit(1)
        print(f"[romy-restore] Batch restoring {len(files)} video(s) -> {out_dir}", flush=True)
        for f in files:
            dst = out_dir / f"{f.stem}_restored.mp4"
            restore_file(f, dst, args, upscaler_cache)


if __name__ == "__main__":
    main()
