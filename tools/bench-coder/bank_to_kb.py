#!/usr/bin/env python3
"""Bank a bench_coder_stack.py JSON report into Romy's `romy-self-knowledge` KB topic."""

from __future__ import annotations

import argparse
import json
import os
import urllib.request
from pathlib import Path

CORE_URL = os.environ.get("ROMY_CORE_URL", "http://127.0.0.1:8092").rstrip("/")


def post_json(path: str, payload: dict) -> dict:
    req = urllib.request.Request(
        f"{CORE_URL}{path}",
        data=json.dumps(payload).encode("utf-8"),
        method="POST",
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=20) as resp:
        return json.loads(resp.read().decode("utf-8"))


def build_markdown(rep: dict, label: str) -> str:
    rows = []
    for idx, s in enumerate(rep.get("scores", []), 1):
        model = s["model"]
        pipe = s["pipe"]
        score = s["total_score"]
        t1 = f"{s['t1_passed']}/{s['t1_total']}"
        t2 = f"{s['t2_passed']}/{s['t2_total']}"
        t3 = f"{s['t3_score']}/{s['t3_total']}"
        sec = s["total_sec"]
        notes = (s.get("notes") or "").replace("|", "/").replace("\n", " ")[:95]
        rows.append(f"| #{idx} | `{model}` | {pipe} | **{score}/100** | {t1} | {t2} | {t3} | {sec}s | {notes} |")

    shoot = []
    for sh in rep.get("orchestration_shootout", []):
        shoot.append(
            f"- **{sh['strategy']}**: **{sh['passed']}/{sh['total']}** in `{sh['elapsed_sec']}s` "
            f"(healed={sh['healed']}) {sh.get('error', '')}"
        )

    return (
        f"# ZN2 Coding Stack & Multi-Pipe Orchestration Benchmark ({label})\n\n"
        f"**Measured:** {rep.get('generated_at', '')}\n"
        "**Host:** ZN2 — AMD Ryzen 9 9950X (16c/32t: CCD0=0-7,16-23, CCD1=8-15,24-31), 60 GiB RAM, "
        "NVIDIA RTX 4060 8 GB CUDA + AMD Radeon iGPU Vulkan.\n"
        "**Scoring:** Strictly quality over speed (`0-100`). T1: messy NL -> TTLCache (6 tests / 40 pts), "
        "T2: NL bug report -> surgical fix (5 tests / 35 pts), T3: agentic `romy_tool` discipline (25 pts).\n\n"
        "## Orchestration Shootout (6-Test Dependency Planner)\n"
        + ("\n".join(shoot) if shoot else "_No shootout recorded._")
        + "\n\n## Full Quality Leaderboard\n"
        "| Rank | Model | Pipe | Quality | T1 (NL) | T2 (Fix) | T3 (Tool) | Time | Notes |\n"
        "| :--- | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :--- |\n"
        + "\n".join(rows)
        + "\n\n## Recommended ZN2 Coding Stack\n"
        "- **Primary Heavy Coder (CPU / CCD1):** `devstral:latest` (93/100, 130.2s) or `devstral-small-2:latest` (93/100, 161.6s, vision + 384k ctx)\n"
        "- **Secondary Heavy Multimodal/Thinking Coder (CPU / CCD1):** `qwen3.8:latest` (93/100) or `qwen2.5-coder:32b` (86/100)\n"
        "- **Fast Mid-Weight CPU Coder:** `qwen2.5:14b` (79/100, 48.5s)\n"
        "- **Fast 8 GB CUDA Spec / Bug-Fix Helpers:** `mathstral:latest` (59/100, proven CUDA Spec Planner) and `gemma4:latest` (53/100, 4/5 Bug Fix in 10.8s)\n"
        "- **Typo & Grammar Cleanup:** `GRMR-V3` (`text.proofread`)\n\n"
        "## Model Cull Candidates (Superseded or Broken on Current Runtime)\n"
        "1. `rnj-1:latest` (4.8 GiB) — Ollama llama-server crash (`GGML_ASSERT(hparams.is_swa_any()) failed`, 0/100).\n"
        "2. `deepcoder:latest` (~9 GiB) — Burns 3072 tokens inside `<think>` with zero code (25/100 in 448s).\n"
        "3. `deepseek-coder:latest` (~3.8 GiB) — Legacy FIM model; fails `romy_tool` JSON (34/100).\n"
        "4. `dolphincoder:latest` (3.9 GiB) — 0/5 Bug Fix (45/100); superseded by `mathstral`/`gemma4`.\n"
        "5. `codellama:latest` (3.6 GiB) — Legacy 2023 baseline.\n"
        "6. `deepseek-r1:latest` (~4.7 GiB) — Over-thinks Task 1 past 3072 tokens (46/100 in 129.8s).\n"
        "7. `deepseek-v2:latest` (~8.9 GiB) — 52/100, recursion bug; superseded by `qwen2.5:14b` & `devstral`.\n"
        "8. Optional overlap trim: keep either `devstral` or `devstral-small-2` after comparing on CCD1.\n"
    )


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--report", default=str(Path(__file__).resolve().parent / "results" / "latest_benchmark.json"))
    ap.add_argument("--label", default="Pre-CCD1-Pin Baseline")
    args = ap.parse_args()

    rep = json.loads(Path(args.report).read_text())
    post_json("/api/v1/knowledge/collections", {
        "name": "romy-self-knowledge",
        "display_name": "Romy Self-Knowledge & ZN2 Benchmarks",
        "description": "Empirical ZN2 hardware topology, executed coding-model quality benchmarks, multi-pipe orchestration results, and Coach curation history.",
        "tags": ["self-knowledge", "zn2", "benchmarks", "orchestration", "coach"],
        "enabled": True,
    })
    res = post_json("/api/v1/knowledge/ingest", {
        "collection": "romy-self-knowledge",
        "title": f"ZN2 Coding Stack & Orchestration Benchmark — {args.label}",
        "content": build_markdown(rep, args.label),
        "source_type": "benchmark",
        "source_ref": str(Path(args.report).resolve()),
        "tags": ["benchmark", "zn2", "coding", "orchestration", "cull-list"],
        "change_note": f"Banked {len(rep.get('scores', []))} model scores and 3-strategy orchestration shootout ({args.label}).",
        "provenance": f"Executed via bench_coder_stack.py through Romy-Core {CORE_URL}",
    })
    doc = res.get("document") or {}
    print(f"Banked into KB topic 'romy-self-knowledge': id={doc.get('id')} title={doc.get('title')!r} changed={res.get('changed')}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
