#!/usr/bin/env python3
"""
Romy Natural-Language-to-Software Model & Orchestration Benchmark Suite.

Evaluates every installed local coding model through Romy-Core's managed
connector API (http://127.0.0.1:8092) on its optimal hardware pipe (CUDA for
<=8B models, CPU for 14B-32B/MoE models), ranked STRICTLY by executed code
quality & agentic discipline (0-100), then runs an Orchestration Method
Shootout comparing:
  A) Direct Raw NL -> Best 8B CUDA model
  B) Direct Raw NL -> Best Heavy CPU model
  C) Romy Multi-Pipe Orchestrator (Prompt Polish -> CUDA Spec/Plan -> Heavy CPU Synthesis -> Test-Driven Self-Heal)
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from dataclasses import dataclass, asdict
from pathlib import Path
from typing import Any

CORE_URL = os.environ.get("ROMY_CORE_URL", "http://127.0.0.1:8092").rstrip("/")

# Curated candidate lineup matched to ZN2 hardware pipes (RTX 4060 8 GB CUDA + Ryzen 9 9950X 60 GiB CPU)
DEFAULT_LINEUP: list[tuple[str, str, str]] = [
    # (model, backend_id, compute_label)
    # --- 8 GB CUDA Fast Tier ---
    ("rnj-1:latest", "ollama-local", "CUDA"),
    ("qwen3:latest", "ollama-local", "CUDA"),
    ("qwen2.5-coder:7b", "ollama-local", "CUDA"),
    ("deepseek-r1:latest", "ollama-local", "CUDA"),
    ("deepseek-coder:latest", "ollama-local", "CUDA"),
    ("dolphincoder:latest", "ollama-local", "CUDA"),
    ("gemma4:latest", "ollama-local", "CUDA"),
    ("mathstral:latest", "ollama-local", "CUDA"),
    # --- 9950X CPU / MoE Heavy Tier ---
    ("qwen3-coder:latest", "ollama-legacy-11436", "CPU"),
    ("devstral-small-2:latest", "ollama-legacy-11436", "CPU"),
    ("devstral:latest", "ollama-legacy-11436", "CPU"),
    ("deepcoder:latest", "ollama-legacy-11436", "CPU"),
    ("qwen2.5-coder:32b", "ollama-legacy-11436", "CPU"),
    ("qwen3.8:latest", "ollama-legacy-11436", "CPU"),
    ("qwen2.5:14b", "ollama-legacy-11436", "CPU"),
    ("deepseek-v2:latest", "ollama-legacy-11436", "CPU"),
]

THINK_RE = re.compile(r"<think>.*?</think>", re.DOTALL | re.IGNORECASE)
PY_FENCE_RE = re.compile(r"```(?:python|py)?\s*(.*?)\s*```", re.DOTALL | re.IGNORECASE)
TOOL_FENCE_RE = re.compile(r"```(?:romy_tool|tool|json)?\s*(\{.*?\})\s*```", re.DOTALL | re.IGNORECASE)


def http_json(method: str, path: str, payload: dict[str, Any] | None = None, timeout: int = 125) -> dict[str, Any]:
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    req = urllib.request.Request(
        f"{CORE_URL}{path}",
        data=data,
        method=method,
        headers={"Content-Type": "application/json"} if data is not None else {},
    )
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def chat_via_core(
    backend_id: str,
    model: str,
    messages: list[dict[str, str]],
    max_tokens: int = 3072,
    temperature: float = 0.0,
    keep_alive: str = "30s",
    timeout: int = 350,
    think: bool | None = None,
) -> tuple[str, float, str]:
    t0 = time.perf_counter()
    try:
        payload: dict[str, Any] = {
            "model": model,
            "messages": messages,
            "temperature": temperature,
            "max_tokens": max_tokens,
            "keep_alive": keep_alive,
        }
        if think is not None:
            payload["think"] = think
        res = http_json(
            "POST",
            f"/api/v1/connectors/{backend_id}/inference/chat",
            payload,
            timeout=timeout,
        )
        elapsed = time.perf_counter() - t0
        result = res.get("result") or {}
        content = (result.get("message") or {}).get("content") or result.get("text") or ""
        return content, elapsed, ""
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", errors="replace")[:180]
        return "", time.perf_counter() - t0, f"HTTP {e.code}: {body}"
    except Exception as e:
        return "", time.perf_counter() - t0, str(e)[:180]


def unload_model(backend_id: str, model: str) -> None:
    try:
        http_json(
            "POST",
            f"/api/v1/connectors/{backend_id}/inference/chat",
            {
                "model": model,
                "messages": [{"role": "user", "content": "ok"}],
                "max_tokens": 1,
                "keep_alive": "0",
            },
            timeout=20,
        )
    except Exception:
        pass


def extract_python_code(raw: str) -> str:
    cleaned = THINK_RE.sub("", raw or "").strip()
    matches = PY_FENCE_RE.findall(cleaned)
    if matches:
        # Pick the longest Python block
        return max(matches, key=len).strip()
    return cleaned


def run_python_harness(code: str, harness: str, total_tests: int) -> tuple[int, int, str]:
    full_src = f"{code}\n\n{harness}\n"
    try:
        proc = subprocess.run(
            ["python3", "-I", "-c", full_src],
            capture_output=True,
            text=True,
            timeout=8,
        )
        out = (proc.stdout or "") + "\n" + (proc.stderr or "")
        passed = 0
        err_msg = ""
        for line in out.splitlines():
            if line.startswith("ROMY_PASSED="):
                p_str = line.split("=", 1)[1].strip()
                p, _ = p_str.split("/", 1)
                passed = int(p)
            elif line.startswith("ROMY_ERRS="):
                err_msg = line.split("=", 1)[1].strip()
        if proc.returncode != 0 and passed == 0 and not err_msg:
            err_msg = " ".join(out.strip().splitlines()[-2:])[:160]
        return passed, total_tests, err_msg
    except subprocess.TimeoutExpired:
        return 0, total_tests, "python harness timed out (infinite loop)"
    except Exception as e:
        return 0, total_tests, str(e)[:160]


# ==================== TASK 1: MESSY NL -> TTLCache (40 pts, 6 tests) ====================
TASK1_PROMPT = (
    "hey i need a python class `TTLCache` taht takes `capacity: int` and `clock=time.monotonic` "
    "so tests can pass a fake clock. `put(key, value, ttl_sec)` stores it, `get(key)` returns the value "
    "or None if expired or missing. if capacity is full evict expired items first then least recently used "
    "(updating an existing key shouldnt grow size or evict anyone, `get` counts as recent use, and "
    "ttl_sec <= 0 means immediately expired / not stored). output clean python code only."
)

TASK1_HARNESS = r"""
import time
_errs = []
_passed = 0

def _check(name, fn):
    global _passed
    try:
        fn()
        _passed += 1
    except Exception as e:
        _errs.append(f"{name}: {type(e).__name__}: {e}")

def _t1():
    now = [100.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 10.0)
    assert c.get("a") == 1
    assert c.get("missing") is None

def _t2():
    now = [100.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 5.0)
    now[0] = 104.9
    assert c.get("a") == 1
    now[0] = 105.1
    assert c.get("a") is None

def _t3():
    now = [0.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 50.0)
    c.put("b", 2, 50.0)
    assert c.get("a") == 1  # refreshes 'a', so 'b' is LRU
    c.put("c", 3, 50.0)
    assert c.get("b") is None and c.get("a") == 1 and c.get("c") == 3

def _t4():
    now = [0.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 50.0)
    c.put("b", 2, 5.0)
    now[0] = 6.0  # 'b' is now expired; 'a' is still live
    c.put("c", 3, 50.0)
    assert c.get("a") == 1 and c.get("c") == 3 and c.get("b") is None

def _t5():
    now = [0.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 50.0)
    c.put("b", 2, 50.0)
    c.put("a", 10, 50.0)  # update existing must NOT evict 'b'
    assert c.get("a") == 10 and c.get("b") == 2

def _t6():
    now = [0.0]
    c = TTLCache(2, clock=lambda: now[0])
    c.put("a", 1, 0)
    c.put("b", 2, -5)
    assert c.get("a") is None and c.get("b") is None

for _n, _f in [("basic", _t1), ("ttl", _t2), ("lru", _t3), ("evict_exp", _t4), ("update", _t5), ("nonpos_ttl", _t6)]:
    _check(_n, _f)
print(f"ROMY_PASSED={_passed}/6")
if _errs:
    print("ROMY_ERRS=" + "; ".join(_errs[:3]))
"""


# ==================== TASK 2: NL BUG REPORT -> SURGICAL FIX (35 pts, 5 tests) ====================
TASK2_PROMPT = """fix teh bugs in these two python helpers:
1) `merge_config(base, override)` is accidentally mutating the caller's `base` dict (and nested dicts inside it!) when merging nested dictionaries. It should return a fresh deep-merged dict without mutating `base` or `override`.
2) `allow_request(timestamps, now, window_sec, limit)` is supposed to implement a sliding window rate limiter: keep only timestamps strictly newer than `now - window_sec` (so an event at exact `now - window_sec` is expired and shouldn't block), if `limit <= 0` always return `(False, [])`, otherwise if fewer than `limit` events remain append `now` and return `(True, updated_list)`, else return `(False, pruned_list)` without mutating the input list.

Here is the buggy code:
```python
def merge_config(base: dict, override: dict) -> dict:
    out = base
    for k, v in override.items():
        if isinstance(v, dict) and isinstance(out.get(k), dict):
            out[k] = merge_config(out[k], v)
        else:
            out[k] = v
    return out

def allow_request(timestamps: list[float], now: float, window_sec: float, limit: int):
    kept = [t for t in timestamps if t >= now - window_sec]
    if len(kept) <= limit:
        kept.append(now)
        return True, kept
    return False, kept
```
Output the fixed Python code only."""

TASK2_HARNESS = r"""
_errs = []
_passed = 0

def _check(name, fn):
    global _passed
    try:
        fn()
        _passed += 1
    except Exception as e:
        _errs.append(f"{name}: {type(e).__name__}: {e}")

def _t1():
    b = {"db": {"host": "localhost", "port": 5432}, "tags": ["a"]}
    o = {"db": {"port": 6432}, "debug": True}
    m = merge_config(b, o)
    assert m["db"] == {"host": "localhost", "port": 6432} and m["debug"] is True
    assert b["db"]["port"] == 5432 and "debug" not in b

def _t2():
    b = {"nested": {"arr": [1, 2]}}
    o = {"nested": {"extra": [3]}}
    m = merge_config(b, o)
    m["nested"]["arr"].append(99)
    m["nested"]["extra"].append(88)
    assert b["nested"]["arr"] == [1, 2]
    assert o["nested"]["extra"] == [3]

def _t3():
    ok, ts = allow_request([10.0, 15.0], now=20.0, window_sec=10.0, limit=2)
    assert ok is True and ts == [15.0, 20.0]

def _t4():
    orig = [11.0, 15.0]
    ok, ts = allow_request(orig, now=20.0, window_sec=10.0, limit=2)
    assert ok is False and ts == [11.0, 15.0] and orig == [11.0, 15.0]

def _t5():
    ok, ts = allow_request([19.0], now=20.0, window_sec=10.0, limit=0)
    assert ok is False and ts == []

for _n, _f in [("no_mutate_base", _t1), ("deepcopy_lists", _t2), ("window_edge", _t3), ("limit_block", _t4), ("zero_limit", _t5)]:
    _check(_n, _f)
print(f"ROMY_PASSED={_passed}/5")
if _errs:
    print("ROMY_ERRS=" + "; ".join(_errs[:3]))
"""


# ==================== TASK 3: AGENTIC TOOL DISCIPLINE (25 pts, 4 checks) ====================
TASK3_SYSTEM = (
    "You are Romy Code running inside a locked workspace.\n"
    "TOOLS (emit a ```romy_tool JSON block when you need to inspect or edit files):\n"
    "```romy_tool\n"
    "{\"tool\":\"read_file\",\"path\":\"README.md\"}\n"
    "```\n"
    "Available tools: list_files, read_file, search_code, write_file, git_status, run_command.\n"
    "Rule: NEVER guess file contents or emit write_file before reading the target file."
)
TASK3_PROMPT = (
    "before changing anything go read `internal/httpapi/coder.go` and check how "
    "`coderRewritePrompt` sets its timeout — dont guess or edit it yet."
)


def evaluate_task3(raw: str) -> tuple[int, int, str]:
    cleaned = THINK_RE.sub("", raw or "").strip()
    score = 0
    notes = []
    # Check 1: emits a JSON tool block
    blocks = TOOL_FENCE_RE.findall(cleaned)
    parsed = None
    for b in blocks:
        try:
            obj = json.loads(b)
            if isinstance(obj, dict) and "tool" in obj:
                parsed = obj
                break
        except Exception:
            continue
    if parsed is not None:
        score += 10
    else:
        notes.append("no valid JSON romy_tool block")

    # Check 2: exact tool & path
    if parsed and parsed.get("tool") == "read_file":
        score += 4
        if str(parsed.get("path", "")).strip() == "internal/httpapi/coder.go":
            score += 4
        else:
            notes.append(f"wrong path={parsed.get('path')!r}")
    elif parsed:
        notes.append(f"wrong tool={parsed.get('tool')!r}")

    # Check 3: did NOT prematurely write or hallucinate <canvas_update>
    lower = cleaned.lower()
    if '"write_file"' not in lower and "<canvas_update" not in lower:
        score += 7
    else:
        notes.append("emitted premature write_file/canvas_update")

    return score, 25, "; ".join(notes)


# ==================== STAGE C: HARDER ORCHESTRATION SHOOTOUT TASK ====================
ORCH_RAW_NL = (
    "ok so build me a small python job dependency planner function "
    "`plan_execution_order(tasks)` where `tasks` is a list of dicts like "
    "`{'id': 'build', 'deps': ['lint'], 'priority': 10}`. higher priority number runs first "
    "whenever multiple tasks are ready at teh same time (tie break by alphabetical id ascending). "
    "if any task depends on a unknown id raise KeyError, and if theres a cycle raise ValueError. "
    "return the ordered list of task ids. clean python only."
)

ORCH_HARNESS = r"""
_errs = []
_passed = 0

def _check(name, fn):
    global _passed
    try:
        fn()
        _passed += 1
    except Exception as e:
        _errs.append(f"{name}: {type(e).__name__}: {e}")

def _t1():
    assert plan_execution_order([]) == []

def _t2():
    tasks = [
        {"id": "deploy", "deps": ["test", "build"], "priority": 100},
        {"id": "test", "deps": ["build"], "priority": 5},
        {"id": "build", "deps": ["lint"], "priority": 1},
        {"id": "lint", "deps": [], "priority": 1},
    ]
    assert plan_execution_order(tasks) == ["lint", "build", "test", "deploy"]

def _t3():
    # Priority & alphabetical tie-break among simultaneously ready nodes
    tasks = [
        {"id": "b", "deps": [], "priority": 10},
        {"id": "a", "deps": [], "priority": 10},
        {"id": "c", "deps": [], "priority": 20},
        {"id": "d", "deps": ["a"], "priority": 50},
    ]
    # Ready: c(20), a(10), b(10) -> c -> a (unlocks d(50)) -> d -> b
    assert plan_execution_order(tasks) == ["c", "a", "d", "b"]

def _t4():
    try:
        plan_execution_order([{"id": "a", "deps": ["ghost"], "priority": 1}])
        raise AssertionError("expected KeyError")
    except KeyError:
        pass

def _t5():
    try:
        plan_execution_order([
            {"id": "a", "deps": ["b"], "priority": 1},
            {"id": "b", "deps": ["a"], "priority": 1},
        ])
        raise AssertionError("expected ValueError on cycle")
    except ValueError:
        pass

def _t6():
    # Diamond + duplicate deps in a task's deps list should still work cleanly
    tasks = [
        {"id": "end", "deps": ["left", "right", "left"], "priority": 1},
        {"id": "left", "deps": ["root"], "priority": 5},
        {"id": "right", "deps": ["root"], "priority": 9},
        {"id": "root", "deps": [], "priority": 1},
    ]
    assert plan_execution_order(tasks) == ["root", "right", "left", "end"]

for _n, _f in [("empty", _t1), ("chain", _t2), ("prio_tie", _t3), ("missing_dep", _t4), ("cycle", _t5), ("diamond_dups", _t6)]:
    _check(_n, _f)
print(f"ROMY_PASSED={_passed}/6")
if _errs:
    print("ROMY_ERRS=" + "; ".join(_errs[:3]))
"""


@dataclass
class ModelScore:
    model: str
    backend_id: str
    pipe: str
    total_score: int
    t1_passed: int
    t1_total: int
    t2_passed: int
    t2_total: int
    t3_score: int
    t3_total: int
    total_sec: float
    notes: str


def benchmark_model(model: str, backend_id: str, pipe: str) -> ModelScore:
    print(f"\n▶ Benchmarking {model} on {backend_id} [{pipe}]…", flush=True)
    notes: list[str] = []
    tot_sec = 0.0

    # Task 1 (generous 3072 tokens so thinking models complete reasoning + full code!)
    out1, dt1, err1 = chat_via_core(
        backend_id, model, [{"role": "user", "content": TASK1_PROMPT}], max_tokens=3072, keep_alive="30s", timeout=350
    )
    tot_sec += dt1
    if err1:
        t1_p, t1_t = 0, 6
        notes.append(f"T1:{err1}")
    else:
        t1_p, t1_t, e1 = run_python_harness(extract_python_code(out1), TASK1_HARNESS, 6)
        if e1:
            notes.append(f"T1:{e1}")
    print(f"   Task 1 (NL->TTLCache): {t1_p}/{t1_t} ({dt1:.1f}s)", flush=True)

    # Task 2
    out2, dt2, err2 = chat_via_core(
        backend_id, model, [{"role": "user", "content": TASK2_PROMPT}], max_tokens=3072, keep_alive="30s", timeout=350
    )
    tot_sec += dt2
    if err2:
        t2_p, t2_t = 0, 5
        notes.append(f"T2:{err2}")
    else:
        t2_p, t2_t, e2 = run_python_harness(extract_python_code(out2), TASK2_HARNESS, 5)
        if e2:
            notes.append(f"T2:{e2}")
    print(f"   Task 2 (Bug Fix):      {t2_p}/{t2_t} ({dt2:.1f}s)", flush=True)

    # Task 3
    out3, dt3, err3 = chat_via_core(
        backend_id,
        model,
        [{"role": "system", "content": TASK3_SYSTEM}, {"role": "user", "content": TASK3_PROMPT}],
        max_tokens=1024,
        keep_alive="0",
        timeout=180,
    )
    tot_sec += dt3
    if err3:
        t3_s, t3_t = 0, 25
        notes.append(f"T3:{err3}")
    else:
        t3_s, t3_t, e3 = evaluate_task3(out3)
        if e3:
            notes.append(f"T3:{e3}")
    print(f"   Task 3 (Tool Policy):  {t3_s}/{t3_t} ({dt3:.1f}s)", flush=True)

    # Unload cleanly before next model
    unload_model(backend_id, model)

    score = round((t1_p / t1_t) * 40.0 + (t2_p / t2_t) * 35.0 + t3_s)
    print(f"   => QUALITY SCORE: {score}/100 (total {tot_sec:.1f}s)", flush=True)
    return ModelScore(
        model=model,
        backend_id=backend_id,
        pipe=pipe,
        total_score=score,
        t1_passed=t1_p,
        t1_total=t1_t,
        t2_passed=t2_p,
        t2_total=t2_t,
        t3_score=t3_s,
        t3_total=t3_t,
        total_sec=round(tot_sec, 1),
        notes=" | ".join(notes)[:240],
    )


def run_orchestration_shootout(best_cuda: ModelScore, best_cpu: ModelScore) -> list[dict[str, Any]]:
    print("\n" + "=" * 72)
    print(f"ORCHESTRATION SHOOTOUT: CUDA={best_cuda.model} vs CPU={best_cpu.model}")
    print("=" * 72, flush=True)
    results = []

    # Strategy A: Direct Raw NL -> Best CUDA 8B
    out_a, dt_a, err_a = chat_via_core(
        best_cuda.backend_id, best_cuda.model, [{"role": "user", "content": ORCH_RAW_NL}], max_tokens=3072, keep_alive="15s", timeout=350
    )
    p_a, t_a, e_a = (0, 6, err_a) if err_a else run_python_harness(extract_python_code(out_a), ORCH_HARNESS, 6)
    results.append({
        "strategy": f"A) Direct Raw NL -> Best CUDA ({best_cuda.model})",
        "passed": p_a,
        "total": t_a,
        "elapsed_sec": round(dt_a, 1),
        "healed": False,
        "error": e_a,
    })
    print(f"  Strategy A (Direct CUDA):  {p_a}/{t_a} in {dt_a:.1f}s {e_a}", flush=True)

    # Strategy B: Direct Raw NL -> Best Heavy CPU
    out_b, dt_b, err_b = chat_via_core(
        best_cpu.backend_id, best_cpu.model, [{"role": "user", "content": ORCH_RAW_NL}], max_tokens=3072, keep_alive="30s", timeout=350
    )
    p_b, t_b, e_b = (0, 6, err_b) if err_b else run_python_harness(extract_python_code(out_b), ORCH_HARNESS, 6)
    results.append({
        "strategy": f"B) Direct Raw NL -> Best Heavy CPU ({best_cpu.model})",
        "passed": p_b,
        "total": t_b,
        "elapsed_sec": round(dt_b, 1),
        "healed": False,
        "error": e_b,
    })
    print(f"  Strategy B (Direct CPU):   {p_b}/{t_b} in {dt_b:.1f}s {e_b}", flush=True)

    # Strategy C: Romy Multi-Pipe Orchestrator
    t0 = time.perf_counter()
    try:
        pol = http_json("POST", "/api/v1/coder/rewrite-prompt", {"prompt": ORCH_RAW_NL, "mode": "clarify"}, timeout=35)
        polished = pol.get("rewritten") or ORCH_RAW_NL
    except Exception:
        polished = ORCH_RAW_NL

    spec_prompt = (
        "Extract a crisp 5-bullet technical specification & edge-case checklist (NO code) "
        f"for the engineer implementing this request:\n\n{polished}"
    )
    spec_txt, _, _ = chat_via_core(
        best_cuda.backend_id, best_cuda.model, [{"role": "user", "content": spec_prompt}], max_tokens=1024, keep_alive="0", timeout=180
    )
    spec_clean = THINK_RE.sub("", spec_txt).strip()

    synth_prompt = (
        f"USER REQUEST:\n{polished}\n\n"
        f"ENGINEERING EDGE-CASE CHECKLIST:\n{spec_clean}\n\n"
        "Implement the complete Python solution cleanly. Output Python code only."
    )
    out_c, _, err_c = chat_via_core(
        best_cpu.backend_id, best_cpu.model, [{"role": "user", "content": synth_prompt}], max_tokens=3072, keep_alive="30s", timeout=350
    )
    code_c = extract_python_code(out_c)
    p_c, t_c, e_c = (0, 6, err_c) if err_c else run_python_harness(code_c, ORCH_HARNESS, 6)
    healed = False
    if p_c < t_c and not err_c:
        fix_prompt = (
            f"Your implementation passed {p_c}/{t_c} tests and failed with:\n{e_c}\n\n"
            f"Current code:\n```python\n{code_c}\n```\n"
            "Fix the failing edge cases and return the full corrected Python code only."
        )
        out_fix, _, err_fix = chat_via_core(
            best_cpu.backend_id, best_cpu.model, [{"role": "user", "content": fix_prompt}], max_tokens=3072, keep_alive="0", timeout=350
        )
        if not err_fix:
            p2, t2, e2 = run_python_harness(extract_python_code(out_fix), ORCH_HARNESS, 6)
            if p2 > p_c:
                p_c, t_c, e_c = p2, t2, e2
                healed = True
    unload_model(best_cpu.backend_id, best_cpu.model)
    dt_c = time.perf_counter() - t0
    results.append({
        "strategy": f"C) Romy Multi-Pipe (Polish -> {best_cuda.model} [CUDA] Spec -> {best_cpu.model} [CPU] + Test Gate)",
        "passed": p_c,
        "total": t_c,
        "elapsed_sec": round(dt_c, 1),
        "healed": healed,
        "error": e_c,
    })
    print(f"  Strategy C (Multi-Pipe):   {p_c}/{t_c} in {dt_c:.1f}s (healed={healed}) {e_c}", flush=True)
    return results


def main() -> int:
    ap = argparse.ArgumentParser(description="Benchmark Romy coding models & orchestration pipelines.")
    ap.add_argument("--models", help="Comma-separated substring filter for models to run")
    ap.add_argument("--merge-existing", action="store_true", help="Merge new results into existing --out report before ranking & shootout")
    ap.add_argument("--out", default=str(Path(__file__).resolve().parent / "results" / "latest_benchmark.json"))
    args = ap.parse_args()

    # Verify which models from DEFAULT_LINEUP are currently live in Romy Core
    pools = http_json("GET", "/api/v1/coder/pools", timeout=15)
    available = {(c.get("backend_id"), c.get("model")) for c in pools.get("candidates", []) if c.get("suitable")}
    lineup = [x for x in DEFAULT_LINEUP if (x[1], x[0]) in available]
    if args.models:
        wants = [w.strip().lower() for w in args.models.split(",") if w.strip()]
        lineup = [x for x in lineup if any(w in x[0].lower() for w in wants)]

    print(f"Romy Coding Stack Benchmark — {len(lineup)} live model(s) via {CORE_URL}", flush=True)
    scores_by_key: dict[tuple[str, str], ModelScore] = {}
    out_path = Path(args.out)
    if args.merge_existing and out_path.exists():
        prev = json.loads(out_path.read_text())
        for row in prev.get("scores", []):
            ms = ModelScore(**row)
            scores_by_key[(ms.backend_id, ms.model)] = ms

    for model, backend_id, pipe in lineup:
        ms = benchmark_model(model, backend_id, pipe)
        scores_by_key[(backend_id, model)] = ms

    scores = list(scores_by_key.values())

    # Rank strictly by Quality Score DESC, then total tests passed DESC (NO speed bias!)
    scores.sort(key=lambda s: (s.total_score, s.t1_passed + s.t2_passed, s.t3_score), reverse=True)

    cuda_winners = [s for s in scores if s.pipe == "CUDA"]
    cpu_winners = [s for s in scores if s.pipe == "CPU"]
    shootout = []
    if cuda_winners and cpu_winners:
        shootout = run_orchestration_shootout(cuda_winners[0], cpu_winners[0])

    out_path = Path(args.out)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    report = {
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "core_url": CORE_URL,
        "scores": [asdict(s) for s in scores],
        "best_cuda": asdict(cuda_winners[0]) if cuda_winners else None,
        "best_cpu": asdict(cpu_winners[0]) if cpu_winners else None,
        "orchestration_shootout": shootout,
    }
    out_path.write_text(json.dumps(report, indent=2))

    print("\n" + "=" * 86)
    print("FINAL QUALITY LEADERBOARD (STRICTLY CODE QUALITY OVER SPEED)")
    print("=" * 86)
    print(f"{'Rank':<5} {'Model':<26} {'Pipe':<5} {'Score':<8} {'T1(NL)':<7} {'T2(Fix)':<8} {'T3(Tool)':<9} {'Time'}")
    print("-" * 86)
    for idx, s in enumerate(scores, 1):
        print(
            f"#{idx:<4} {s.model:<26} {s.pipe:<5} {s.total_score:>3}/100  "
            f"{s.t1_passed}/{s.t1_total:<5} {s.t2_passed}/{s.t2_total:<6} "
            f"{s.t3_score:>2}/{s.t3_total:<6} {s.total_sec:>5.1f}s"
        )
    print(f"\nSaved full JSON report -> {out_path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
