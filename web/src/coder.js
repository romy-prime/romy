// Romy-Face Programmer's Workspace: Shared Monaco (VS Code) Canvas +
// Orchestrated Local LLM Coding Chat (6-pool routing + WireGuard WebBridge) +
// Workspace-Locked File Explorer, Git/GitHub Panel & Risky-Command Approval Gate.

import { renderMarkdown } from "./markdown.js";
import { escapeHtml } from "./ui.js";

const API_BASE = "/api/v1/coder";

const coderState = {
  initialized: false,
  workspaceRoot: "",
  recentWorkspaces: [],
  canvasRev: 0,
  canvasPath: "",
  canvasLang: "markdown",
  monacoEditor: null,
  monacoReady: false,
  monacoLoading: false,
  suppressEditorChange: false,
  pollTimer: null,
  busyChat: false,
  busyPolish: false,
  abortController: null,
  lastUnpolishedPrompt: "",
  lastPolishedPrompt: "",
  activeLeftTab: "files",
  candidates: [],
};

async function reqJSON(path, opts = {}) {
  const init = {
    method: opts.method || "GET",
    headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
  };
  if (opts.body !== undefined) {
    init.body = JSON.stringify(opts.body);
  }
  const resp = await fetch(API_BASE + path, init);
  const data = await resp.json().catch(() => ({ ok: false, error: resp.statusText }));
  if (!resp.ok && !data.pending) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
}

function $(id) {
  return document.getElementById(id);
}

function setBanner(msg, isErr = false) {
  const el = $("coder-status-msg");
  if (!el) return;
  el.textContent = msg || "";
  el.style.color = isErr ? "#f87171" : "#94a3b8";
}

/* ==================== MONACO (VS CODE) CANVAS ==================== */

function getCanvasValue() {
  if (coderState.monacoEditor) {
    return coderState.monacoEditor.getValue();
  }
  const ta = $("coder-fallback-editor");
  return ta ? ta.value : "";
}

function getCanvasSelection() {
  if (coderState.monacoEditor) {
    const sel = coderState.monacoEditor.getSelection();
    if (sel && !sel.isEmpty()) {
      return coderState.monacoEditor.getModel().getValueInRange(sel);
    }
  }
  return "";
}

function setCanvasValue(content, lang) {
  coderState.suppressEditorChange = true;
  try {
    const cleanLang = lang || coderState.canvasLang || "plaintext";
    coderState.canvasLang = cleanLang;
    const langSel = $("coder-canvas-lang");
    if (langSel && [...langSel.options].some((o) => o.value === cleanLang)) {
      langSel.value = cleanLang;
    }
    if (coderState.monacoEditor && window.monaco) {
      const model = coderState.monacoEditor.getModel();
      if (model) {
        if (model.getValue() !== content) {
          model.setValue(content || "");
        }
        window.monaco.editor.setModelLanguage(model, cleanLang);
      }
    }
    const ta = $("coder-fallback-editor");
    if (ta && ta.value !== content) {
      ta.value = content || "";
    }
  } finally {
    coderState.suppressEditorChange = false;
  }
}

function revealLineInCanvas(lineNo) {
  if (!lineNo || lineNo <= 0) return;
  if (coderState.monacoEditor) {
    coderState.monacoEditor.revealLineInCenter(lineNo);
    coderState.monacoEditor.setPosition({ lineNumber: lineNo, column: 1 });
    coderState.monacoEditor.focus();
  }
}

function initMonacoEditor() {
  if (coderState.monacoReady || coderState.monacoLoading) return;
  const host = $("coder-monaco-host");
  if (!host) return;
  coderState.monacoLoading = true;

  const boot = () => {
    if (!window.require) {
      coderState.monacoLoading = false;
      return;
    }
    window.require.config({
      paths: { vs: "https://cdn.jsdelivr.net/npm/monaco-editor@0.52.2/min/vs" },
    });
    window.require(
      ["vs/editor/editor.main"],
      () => {
        const initialVal = getCanvasValue();
        const ta = $("coder-fallback-editor");
        if (ta) ta.classList.add("hidden");
        host.classList.remove("hidden");

        coderState.monacoEditor = window.monaco.editor.create(host, {
          value: initialVal,
          language: coderState.canvasLang || "markdown",
          theme: "vs-dark",
          automaticLayout: true,
          fontSize: 13,
          minimap: { enabled: true },
          scrollBeyondLastLine: false,
          wordWrap: "on",
          tabSize: 2,
        });
        coderState.monacoEditor.addCommand(
          window.monaco.KeyMod.CtrlCmd | window.monaco.KeyCode.KeyS,
          () => {
            void saveCanvasToDisk();
          }
        );
        let debounce = null;
        coderState.monacoEditor.onDidChangeModelContent(() => {
          if (coderState.suppressEditorChange) return;
          if (debounce) clearTimeout(debounce);
          debounce = setTimeout(() => {
            void syncCanvasToCore(false);
          }, 600);
        });
        coderState.monacoReady = true;
        coderState.monacoLoading = false;
      },
      () => {
        // Offline / CDN blocked -> keep crisp fallback code editor cleanly visible
        coderState.monacoLoading = false;
      }
    );
  };

  if (window.require && window.monaco) {
    boot();
    return;
  }
  const s = document.createElement("script");
  s.src = "https://cdn.jsdelivr.net/npm/monaco-editor@0.52.2/min/vs/loader.js";
  s.async = true;
  s.onload = boot;
  s.onerror = () => {
    coderState.monacoLoading = false;
  };
  document.head.appendChild(s);
}

function setProjectDrawer(open) {
  const el = $("coder-drawer-project");
  const btn = $("coder-toggle-project-btn");
  if (!el) return;
  const show = Boolean(open);
  el.classList.toggle("hidden", !show);
  if (btn) btn.classList.toggle("active", show);
  if (show && coderState.workspaceRoot) {
    void Promise.all([loadFileTree(), refreshGitStatus()]);
  }
  if (coderState.monacoEditor) {
    setTimeout(() => coderState.monacoEditor?.layout(), 40);
  }
}

function setCanvasDrawer(open) {
  const el = $("coder-drawer-canvas");
  const btn = $("coder-toggle-canvas-btn");
  if (!el) return;
  const show = Boolean(open);
  el.classList.toggle("hidden", !show);
  if (btn) btn.classList.toggle("active", show);
  if (show) {
    initMonacoEditor();
    if (coderState.monacoEditor) {
      setTimeout(() => coderState.monacoEditor?.layout(), 40);
    }
  }
}

function applyCanvasDoc(doc, autoOpen = false) {
  if (!doc) return;
  const prevRev = coderState.canvasRev;
  coderState.canvasRev = Number(doc.revision || 0);
  coderState.canvasPath = doc.path || "";
  const label = doc.path || doc.title || "Untitled Scratchpad.md";
  const titleEl = $("coder-canvas-path");
  if (titleEl) {
    titleEl.textContent = label;
  }
  const chipEl = $("coder-canvas-chip");
  if (chipEl) {
    chipEl.textContent = `📄 ${label}`;
  }
  const metaEl = $("coder-canvas-meta");
  if (metaEl) {
    const dirtyTag = doc.dirty ? " · unsaved" : " · saved";
    metaEl.textContent = `rev #${doc.revision || 0} · by ${doc.updated_by || "user"}${dirtyTag}`;
  }
  setCanvasValue(doc.content || "", doc.language || "plaintext");
  if (autoOpen || (prevRev > 0 && coderState.canvasRev > prevRev && doc.updated_by && doc.updated_by !== "system")) {
    setCanvasDrawer(true);
  }
}

async function syncCanvasToCore(saveToDisk = false) {
  try {
    const data = await reqJSON("/canvas", {
      method: "POST",
      body: {
        path: coderState.canvasPath,
        language: $("coder-canvas-lang")?.value || coderState.canvasLang,
        content: getCanvasValue(),
        selection: getCanvasSelection(),
        updated_by: "user",
        save: saveToDisk,
      },
    });
    if (data.canvas) {
      coderState.canvasRev = Number(data.canvas.revision || coderState.canvasRev);
      const metaEl = $("coder-canvas-meta");
      if (metaEl) {
        metaEl.textContent = `rev #${data.canvas.revision} · by ${data.canvas.updated_by}${data.canvas.dirty ? " · unsaved" : " · saved"}`;
      }
    }
    if (saveToDisk) {
      setBanner(`Saved ${coderState.canvasPath || "Canvas"} to disk.`);
      void refreshGitStatus();
    }
  } catch (err) {
    setBanner(`Canvas save failed: ${err.message}`, true);
  }
}

async function saveCanvasToDisk() {
  if (!coderState.canvasPath) {
    const rel = window.prompt("Save Canvas as workspace-relative path (e.g. docs/notes.md):", "notes.md");
    if (!rel || !rel.trim()) return;
    coderState.canvasPath = rel.trim();
  }
  await syncCanvasToCore(true);
  await loadFileTree();
}

/* ==================== WORKSPACE, POOLS & FILE TREE ==================== */

async function loadPools() {
  try {
    const data = await reqJSON("/pools");
    coderState.candidates = data.candidates || [];
    const smokeMap = new Map();
    for (const r of data.smoke_results || []) {
      smokeMap.set(`${r.backend_id}::${r.model}`, r);
    }
    const sel = $("coder-model-select");
    if (sel) {
      const prev = sel.value;
      sel.innerHTML = "";
      const rec = data.recommended;
      const optAuto = document.createElement("option");
      optAuto.value = "";
      optAuto.textContent = rec
        ? `★ Auto Best · ${rec.model} [${rec.compute_tag || rec.backend_id}]`
        : `★ Auto Orchestrator (${data.pool_count || 0} pool(s))`;
      sel.appendChild(optAuto);

      if (data.heavy_best) {
        const oh = document.createElement("option");
        oh.value = "auto-heavy::";
        oh.textContent = `🧠 Auto Heavy Coder · ${data.heavy_best.model} [${data.heavy_best.compute_tag || data.heavy_best.backend_id}]`;
        sel.appendChild(oh);
      }
      if (data.fast_best) {
        const of = document.createElement("option");
        of.value = "auto-fast::";
        of.textContent = `⚡ Auto Fast Coder · ${data.fast_best.model} [${data.fast_best.compute_tag || data.fast_best.backend_id}]`;
        sel.appendChild(of);
      }

      for (const c of coderState.candidates) {
        if (!c.suitable) continue;
        const opt = document.createElement("option");
        const key = `${c.backend_id}::${c.model}`;
        opt.value = key;
        const sr = smokeMap.get(key);
        const badge = sr
          ? sr.usable
            ? ` ✓ ${sr.quality_score}/100 (${sr.tests_passed}/${sr.tests_total})`
            : ` ✕ ${sr.quality_score || 0}/100`
          : "";
        opt.textContent = `${c.model} · ${c.compute_tag || c.backend_id} (${c.backend_id})${badge}`;
        sel.appendChild(opt);
      }
      if (prev && [...sel.options].some((o) => o.value === prev)) {
        sel.value = prev;
      }
    }
    if (data.smoke_results && data.smoke_results.length) {
      renderSmokeTestResults(data.smoke_results, false);
    }
    const wbPill = $("coder-webbridge-pill");
    if (wbPill && data.web_bridge) {
      wbPill.textContent = data.web_bridge.ready
        ? `🌐 WebBridge: ${data.web_bridge.active_wg_count} WG route(s)`
        : "🌐 WebBridge: Offline";
      wbPill.className = `pill ${data.web_bridge.ready ? "pill-ok" : "pill-unknown"}`;
      wbPill.title = data.web_bridge.note || "";
    }
  } catch (err) {
    setBanner(`Pool probe failed: ${err.message}`, true);
  }
}

function renderSmokeTestResults(results, forceOpen = true) {
  const host = $("coder-smoketest-panel");
  if (!host) return;
  if (!forceOpen && host.classList.contains("hidden")) return;
  host.classList.remove("hidden");
  const rows = (results || []).map((r) => {
    const score = Number(r.quality_score || 0);
    const tp = `${r.tests_passed || 0}/${r.tests_total || 5}`;
    const sec = `${((r.latency_ms || 0) / 1000).toFixed(1)}s`;
    const status = r.usable
      ? `<span style="color:#4ade80;font-weight:700;">✓ ${score}/100 (${tp} tests)</span>`
      : `<span style="color:#f87171;font-weight:700;">✕ ${score}/100 (${tp})</span>`;
    const detail = r.error ? `${r.error}` : (r.sample || "verified");
    const useBtn = r.usable
      ? `<button type="button" class="btn btn-sm coder-use-smoke" data-key="${escapeHtml(r.backend_id + "::" + r.model)}">Use</button>`
      : "";
    return `<div class="coder-commit-row" style="justify-content:space-between;">
      <div style="min-width:0;overflow:hidden;text-overflow:ellipsis;">
        ${status} <strong>${escapeHtml(r.model)}</strong> <span class="muted small">[${escapeHtml(r.compute_tag || r.backend_id)} · ${sec}]</span>
        <div class="muted small" style="white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">${escapeHtml(detail)}</div>
      </div>
      ${useBtn}
    </div>`;
  });
  host.innerHTML = `
    <div class="coder-approval-hdr">
      <strong>🧪 Coding Quality Benchmark (Executed Unit Tests)</strong>
      <div style="display:flex;gap:4px;">
        <button type="button" class="btn btn-sm btn-primary" id="coder-run-smoke-quick">Quick (All Pipes)</button>
        <button type="button" class="btn btn-sm" id="coder-run-smoke-all">Deep (All)</button>
        <button type="button" class="btn btn-sm" id="coder-close-smoke">✕</button>
      </div>
    </div>
    <div style="max-height:190px;overflow-y:auto;">${rows.length ? rows.join("") : '<div class="muted small">Runs an executed Python edge-case benchmark (5 tests) across CUDA, Vulkan & CPU — ranked strictly by code quality over speed.</div>'}</div>
  `;
  $("coder-run-smoke-quick")?.addEventListener("click", () => void runSmokeTest("quick"));
  $("coder-run-smoke-all")?.addEventListener("click", () => void runSmokeTest("all"));
  $("coder-close-smoke")?.addEventListener("click", () => host.classList.add("hidden"));
  host.querySelectorAll(".coder-use-smoke").forEach((b) => {
    b.addEventListener("click", () => {
      const sel = $("coder-model-select");
      const k = b.getAttribute("data-key") || "";
      if (sel && k) {
        sel.value = k;
        setBanner(`Selected verified model: ${k}`);
      }
    });
  });
}

async function runSmokeTest(mode = "quick") {
  const btn = $("coder-smoketest-btn");
  if (btn) {
    btn.disabled = true;
    btn.textContent = "🧪 Testing…";
  }
  setBanner(`Running ${mode} coding smoke test across CUDA, Vulkan & CPU pools…`);
  try {
    const res = await reqJSON("/pools/smoketest", { method: "POST", body: { mode } });
    renderSmokeTestResults(res.results || [], true);
    await loadPools();
    const okCount = (res.results || []).filter((r) => r.usable).length;
    setBanner(`Smoke test complete: ${okCount}/${(res.results || []).length} tested coder models verified usable!`);
  } catch (err) {
    setBanner(`Smoke test error: ${err.message}`, true);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.textContent = "🧪 Smoke Test";
    }
  }
}

function renderEngineeringResults(results, forceOpen = true) {
  const host = $("coder-engineering-panel");
  if (!host) return;
  if (!forceOpen && host.classList.contains("hidden")) return;
  host.classList.remove("hidden");
  const rows = (results || []).map((r) => {
    const passed = Boolean(r.passed);
    const status = passed
      ? `<span style="color:#4ade80;font-weight:700;">✓ PASS · ${Number(r.score || 0)}/100</span>`
      : `<span style="color:#f87171;font-weight:700;">✕ FAIL</span>`;
    const detail = r.error || r.patch_summary || "No successful patch";
    const output = r.test_output
      ? `<details style="margin-top:4px;"><summary class="muted small">Test output</summary><pre class="small" style="white-space:pre-wrap;max-height:180px;overflow:auto;">${escapeHtml(r.test_output)}</pre></details>`
      : "";
    return `<div class="coder-commit-row" style="display:block;">
      <div style="display:flex;justify-content:space-between;gap:8px;flex-wrap:wrap;">
        <div>${status} <strong>${escapeHtml(r.model || "Unknown model")}</strong>
          <span class="muted small">[${escapeHtml(r.compute_tag || r.backend_id || "local")} · ${Number(r.attempts || 0)} attempt(s) · ${(Number(r.latency_ms || 0) / 1000).toFixed(1)}s]</span>
        </div>
      </div>
      <div class="muted small">${escapeHtml(detail)}</div>
      ${output}
    </div>`;
  });
  host.innerHTML = `
    <div class="coder-approval-hdr">
      <strong>🛠 Engineering Benchmark · Disposable Go Repository</strong>
      <div style="display:flex;gap:4px;flex-wrap:wrap;">
        <button type="button" class="btn btn-sm btn-primary" id="coder-engineering-quick">Run 3 models</button>
        <button type="button" class="btn btn-sm" id="coder-engineering-all">Run up to 12</button>
        <button type="button" class="btn btn-sm" id="coder-engineering-close">✕</button>
      </div>
    </div>
    <div class="muted small" style="margin-bottom:8px;">Each model receives a fresh temporary Git repository with a broken dependency planner and protected tests. Romy applies its patch, runs Go tests and gives failures back for up to two repairs. Only planner.go can be changed. Model-generated code executes locally as the Romy service user; this is not an OS security sandbox.</div>
    <div style="max-height:280px;overflow-y:auto;">${rows.length ? rows.join("") : '<div class="muted small">No engineering benchmark has been run yet.</div>'}</div>
  `;
  $("coder-engineering-quick")?.addEventListener("click", () => void runEngineeringBenchmark("quick"));
  $("coder-engineering-all")?.addEventListener("click", () => void runEngineeringBenchmark("all"));
  $("coder-engineering-close")?.addEventListener("click", () => host.classList.add("hidden"));
}

async function loadEngineeringResults() {
  try {
    const res = await reqJSON("/engineering-benchmark");
    renderEngineeringResults(res.results || [], false);
  } catch (err) {
    setBanner(`Could not load engineering benchmark results: ${err.message}`, true);
  }
}

async function runEngineeringBenchmark(mode = "quick") {
  const btn = $("coder-engineering-btn");
  if (btn) {
    btn.disabled = true;
    btn.textContent = "🛠 Running…";
  }
  setBanner(`Running ${mode} engineering benchmark. Models will edit disposable repositories and run real Go tests…`);
  try {
    const res = await reqJSON("/engineering-benchmark", { method: "POST", body: { mode } });
    renderEngineeringResults(res.results || [], true);
    const passed = (res.results || []).filter((r) => r.passed).length;
    setBanner(`Engineering benchmark complete: ${passed}/${(res.results || []).length} models repaired the repository and passed its tests.`);
  } catch (err) {
    setBanner(`Engineering benchmark failed: ${err.message}`, true);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.textContent = "🛠 Engineering Test";
    }
  }
}

async function refreshStatus() {
  try {
    const st = await reqJSON("/status");
    coderState.workspaceRoot = st.workspace_root || "";
    coderState.recentWorkspaces = st.recent_workspaces || [];

    const inp = $("coder-workspace-input");
    if (inp && document.activeElement !== inp && st.workspace_root) {
      inp.value = st.workspace_root;
    }
    const dl = $("coder-recent-workspaces");
    if (dl) {
      dl.innerHTML = "";
      for (const p of coderState.recentWorkspaces) {
        const o = document.createElement("option");
        o.value = p;
        dl.appendChild(o);
      }
    }

    const modePill = $("coder-agent-mode-pill");
    if (modePill) {
      if (st.bridge_online) {
        modePill.textContent = "⚡ Agent: User Bridge (R/W + GitHub)";
        modePill.className = "pill pill-ok";
      } else if (st.writable) {
        modePill.textContent = "⚡ Agent: Direct Local R/W";
        modePill.className = "pill pill-ok";
      } else {
        modePill.textContent = "🔒 Read-Only (Start romy-code-agent)";
        modePill.className = "pill pill-warn";
        modePill.title = "romy.service has ProtectHome=read-only. Run `romy-code-agent` as your desktop user for local writes & GitHub push.";
      }
    }

    if (st.canvas && Number(st.canvas.revision || 0) > coderState.canvasRev) {
      applyCanvasDoc(st.canvas);
    }
    renderApprovals(st.pending_approvals || []);
    if (st.git) {
      renderGitStatus(st.git);
    }
  } catch (err) {
    setBanner(`Status error: ${err.message}`, true);
  }
}

async function lockWorkspaceFolder() {
  const inp = $("coder-workspace-input");
  const dir = inp ? inp.value.trim() : "";
  if (!dir) return;
  try {
    setBanner(`Locking workspace to ${dir}…`);
    const res = await reqJSON("/workspace", { method: "POST", body: { path: dir } });
    coderState.workspaceRoot = res.workspace_root || dir;
    setBanner(`Workspace locked: ${coderState.workspaceRoot}`);
    await Promise.all([refreshStatus(), loadFileTree(), refreshGitStatus()]);
  } catch (err) {
    setBanner(`Workspace error: ${err.message}`, true);
  }
}

function renderTreeNodes(entries, container, depth = 0) {
  for (const item of entries || []) {
    const row = document.createElement("div");
    row.className = `coder-tree-row ${item.is_dir ? "is-dir" : "is-file"}`;
    row.style.paddingLeft = `${8 + depth * 12}px`;
    row.innerHTML = `<span class="coder-tree-icon">${item.is_dir ? "📁" : "📄"}</span><span class="coder-tree-name">${escapeHtml(item.name)}</span>`;
    if (item.is_dir) {
      const kidsWrap = document.createElement("div");
      kidsWrap.className = depth >= 1 ? "coder-tree-kids hidden" : "coder-tree-kids";
      row.addEventListener("click", () => {
        kidsWrap.classList.toggle("hidden");
      });
      container.appendChild(row);
      renderTreeNodes(item.children || [], kidsWrap, depth + 1);
      container.appendChild(kidsWrap);
    } else {
      row.addEventListener("click", () => {
        void openFileInCanvas(item.path);
      });
      container.appendChild(row);
    }
  }
}

async function loadFileTree() {
  const host = $("coder-file-tree");
  if (!host) return;
  if (!coderState.workspaceRoot) {
    host.innerHTML = `<div class="muted small" style="padding:10px;">Enter a local source directory above (e.g. <code>/home/h3x/src/romy</code>) and click <strong>Lock Folder</strong>.</div>`;
    return;
  }
  try {
    const data = await reqJSON("/tree?depth=3");
    host.innerHTML = "";
    renderTreeNodes(data.entries || [], host, 0);
  } catch (err) {
    host.innerHTML = `<div class="muted small" style="padding:10px;color:#f87171;">${escapeHtml(err.message)}</div>`;
  }
}

async function openFileInCanvas(relPath, lineNo = 0) {
  try {
    const data = await reqJSON(`/file?path=${encodeURIComponent(relPath)}&open_canvas=1`);
    setCanvasDrawer(true);
    if (data.canvas) {
      applyCanvasDoc(data.canvas, true);
    } else {
      coderState.canvasPath = data.path || relPath;
      const chipEl = $("coder-canvas-chip");
      if (chipEl) chipEl.textContent = `📄 ${coderState.canvasPath}`;
      setCanvasValue(data.content || "", data.language || "plaintext");
    }
    if (lineNo > 0) revealLineInCanvas(lineNo);
    setBanner(`Opened ${relPath} in Shared Canvas.`);
  } catch (err) {
    setBanner(`Open failed: ${err.message}`, true);
  }
}

async function runWorkspaceSearch() {
  const q = $("coder-search-input")?.value.trim() || "";
  const host = $("coder-search-results");
  if (!host) return;
  if (!q) {
    host.innerHTML = "";
    return;
  }
  try {
    const data = await reqJSON(`/search?q=${encodeURIComponent(q)}`);
    const hits = data.hits || [];
    if (!hits.length) {
      host.innerHTML = `<div class="muted small" style="padding:8px;">No matches for "${escapeHtml(q)}".</div>`;
      return;
    }
    host.innerHTML = "";
    for (const h of hits) {
      const div = document.createElement("div");
      div.className = "coder-search-hit";
      div.innerHTML = `<div class="coder-hit-path">${escapeHtml(h.path)}:${h.line}</div><div class="coder-hit-snip">${escapeHtml(h.snippet)}</div>`;
      div.addEventListener("click", () => void openFileInCanvas(h.path, h.line));
      host.appendChild(div);
    }
  } catch (err) {
    host.innerHTML = `<div class="muted small" style="color:#f87171;padding:8px;">${escapeHtml(err.message)}</div>`;
  }
}

/* ==================== GIT & GITHUB PANEL ==================== */

function renderGitStatus(git) {
  const hdr = $("coder-git-branch-pill");
  if (hdr) {
    if (!git || !git.is_repo) {
      hdr.textContent = "Not a Git repo";
      hdr.className = "pill pill-unknown";
    } else {
      const ab = (git.ahead || git.behind) ? ` ↑${git.ahead} ↓${git.behind}` : "";
      hdr.textContent = `🌿 ${git.branch || "HEAD"}${ab}`;
      hdr.className = `pill ${git.clean ? "pill-ok" : "pill-warn"}`;
    }
  }
  const filesHost = $("coder-git-files");
  if (filesHost) {
    if (!git || !git.is_repo) {
      filesHost.innerHTML = `<div class="muted small">Select a Git repository to inspect diffs, commit, pull, and push to GitHub.</div>`;
    } else if (!git.files || !git.files.length) {
      filesHost.innerHTML = `<div class="muted small" style="color:#4ade80;">✓ Working tree clean</div>`;
    } else {
      filesHost.innerHTML = "";
      for (const f of git.files) {
        const r = document.createElement("div");
        r.className = "coder-git-file";
        r.innerHTML = `<span class="coder-git-badge">${escapeHtml(f.status)}</span><span>${escapeHtml(f.path)}</span>`;
        r.addEventListener("click", () => void showGitDiffInCanvas(f.path));
        filesHost.appendChild(r);
      }
    }
  }
}

async function refreshGitStatus() {
  if (!coderState.workspaceRoot) return;
  try {
    const [stRes, logRes] = await Promise.all([reqJSON("/git/status"), reqJSON("/git/log?limit=10")]);
    if (stRes.git) renderGitStatus(stRes.git);
    const logHost = $("coder-git-log");
    if (logHost) {
      const commits = logRes.commits || [];
      logHost.innerHTML = commits.length
        ? commits
            .map(
              (c) =>
                `<div class="coder-commit-row"><code>${escapeHtml(c.short)}</code> <span>${escapeHtml(c.subject)}</span> <span class="muted small">(${escapeHtml(c.date)})</span></div>`
            )
            .join("")
        : `<div class="muted small">No commits yet.</div>`;
    }
  } catch (_) {}
}

async function showGitDiffInCanvas(relPath = "") {
  try {
    const res = await reqJSON(`/git/diff?path=${encodeURIComponent(relPath)}`);
    const txt = res.diff && res.diff.trim() ? res.diff : "(No unstaged diff)";
    coderState.canvasPath = "";
    const label = relPath ? `diff: ${relPath}` : "git diff (workspace)";
    const titleEl = $("coder-canvas-path");
    if (titleEl) titleEl.textContent = label;
    const chipEl = $("coder-canvas-chip");
    if (chipEl) chipEl.textContent = `📋 ${label}`;
    setCanvasValue(txt, "diff");
    setCanvasDrawer(true);
  } catch (err) {
    setBanner(`Diff failed: ${err.message}`, true);
  }
}

async function commitGitChanges() {
  const msg = $("coder-commit-msg")?.value.trim() || "";
  if (!msg) {
    setBanner("Enter a commit message first.", true);
    return;
  }
  try {
    await reqJSON("/git/commit", { method: "POST", body: { message: msg } });
    if ($("coder-commit-msg")) $("coder-commit-msg").value = "";
    setBanner(`Committed locally: "${msg}"`);
    await refreshGitStatus();
  } catch (err) {
    setBanner(`Commit failed: ${err.message}`, true);
  }
}

async function triggerGitPush() {
  try {
    const res = await reqJSON("/git/push", { method: "POST", body: { remote: "origin" } });
    if (res.approval) {
      setBanner("Push queued — review and click Approve & Run in the Approval Queue.");
      await refreshStatus();
    }
  } catch (err) {
    setBanner(`Push queue failed: ${err.message}`, true);
  }
}

async function triggerGitPull() {
  try {
    const res = await reqJSON("/git/pull", { method: "POST", body: { remote: "origin" } });
    if (res.approval) {
      setBanner("Pull queued — review and click Approve & Run in the Approval Queue.");
      await refreshStatus();
    }
  } catch (err) {
    setBanner(`Pull queue failed: ${err.message}`, true);
  }
}

/* ==================== APPROVAL GATE & QUICK CMD ==================== */

function renderApprovals(list) {
  const host = $("coder-approvals-list");
  if (!host) return;
  const visible = (list || []).slice(-6).reverse();
  if (!visible.length) {
    host.innerHTML = "";
    host.classList.add("hidden");
    return;
  }
  host.classList.remove("hidden");
  host.innerHTML = "";
  for (const apr of visible) {
    const card = document.createElement("div");
    card.className = `coder-approval-card status-${apr.status} risk-${apr.risk_level}`;
    const cmdStr = (apr.command || []).join(" ");
    const outHtml = apr.output
      ? `<pre class="coder-approval-out">${escapeHtml(apr.output.slice(0, 1200))}</pre>`
      : "";
    card.innerHTML = `
      <div class="coder-approval-hdr">
        <strong>${apr.status === "pending" ? "⚠ Approval Required" : apr.status.toUpperCase()}</strong>
        <span class="pill ${apr.risk_level === "high" ? "pill-error" : "pill-warn"}">${escapeHtml(apr.action)}</span>
      </div>
      <div class="small">${escapeHtml(apr.summary)}</div>
      <code class="coder-approval-cmd">${escapeHtml(cmdStr)}</code>
      ${outHtml}
    `;
    if (apr.status === "pending") {
      const actions = document.createElement("div");
      actions.className = "coder-approval-actions";
      const btnOk = document.createElement("button");
      btnOk.type = "button";
      btnOk.className = "btn btn-sm btn-primary";
      btnOk.textContent = "✓ Approve & Run";
      btnOk.addEventListener("click", async () => {
        btnOk.disabled = true;
        btnOk.textContent = "Running…";
        try {
          await reqJSON(`/approvals/${encodeURIComponent(apr.id)}/approve`, { method: "POST" });
          await Promise.all([refreshStatus(), refreshGitStatus(), loadFileTree()]);
        } catch (e) {
          setBanner(`Approval execution error: ${e.message}`, true);
        }
      });
      const btnNo = document.createElement("button");
      btnNo.type = "button";
      btnNo.className = "btn btn-sm";
      btnNo.textContent = "✕ Reject";
      btnNo.addEventListener("click", async () => {
        await reqJSON(`/approvals/${encodeURIComponent(apr.id)}/reject`, { method: "POST" });
        await refreshStatus();
      });
      actions.appendChild(btnOk);
      actions.appendChild(btnNo);
      card.appendChild(actions);
    }
    host.appendChild(card);
  }
}

async function runQuickCommand() {
  const inp = $("coder-cmd-input");
  const cmd = inp ? inp.value.trim() : "";
  if (!cmd) return;
  try {
    setBanner(`Running: ${cmd}…`);
    const res = await reqJSON("/exec", { method: "POST", body: { command: cmd } });
    if (res.pending) {
      setBanner("Command paused for approval — see Approval Queue.");
      await refreshStatus();
      return;
    }
    if (inp) inp.value = "";
    const out = res.result?.output || "(no output)";
    appendSystemNotice(`$ ${cmd} (exit ${res.result?.exit_code ?? 0})\n${out.slice(0, 2000)}`);
    setBanner(`Command finished (exit ${res.result?.exit_code ?? 0}).`);
  } catch (err) {
    setBanner(`Command error: ${err.message}`, true);
  }
}

/* ==================== ORCHESTRATED CODING CHAT ==================== */

function renderChatMessages(messages) {
  const host = $("coder-chat-log");
  if (!host) return;
  if (!messages || !messages.length) {
    host.innerHTML = `<div class="coder-msg coder-msg-assistant" style="text-align:center;padding:24px 20px;border-style:dashed;">
      <strong style="font-size:15px;">✦ Romy Design &amp; Code Chat</strong>
      <p class="muted" style="margin:8px auto 0;max-width:640px;">Design, brainstorm, review architecture, and collaborate in a full-width chat. Lock a project folder above or connect from <strong>VS Code</strong> — open <strong>📁 Project &amp; Git</strong> or <strong>📄 Shared Canvas</strong> anytime you want to co-edit a doc side-by-side or approve a GitHub push/pull.</p>
    </div>`;
    return;
  }
  host.innerHTML = "";
  for (const m of messages) {
    const bubble = document.createElement("div");
    bubble.className = `coder-msg coder-msg-${m.role}`;
    const meta = m.model ? `<span class="muted small"> · ${escapeHtml(m.model)}</span>` : "";
    let toolsHtml = "";
    if (m.tool_events && m.tool_events.length) {
      toolsHtml = `<div class="coder-task-list coder-task-list-compact">${m.tool_events
        .map((t) => {
          const isWarn = !t.ok && (t.tool === "architect_audit" || /paused|self-heal|flagged|inconclusive/i.test(t.summary || ""));
          const dotCls = t.ok ? "dot-pass" : isWarn ? "dot-warn" : "dot-fail";
          return `<div class="coder-task-row" title="${escapeHtml(t.args || "")}">
            <span class="coder-status-dot ${dotCls}"></span>
            <span class="coder-task-name">${escapeHtml(t.tool)}</span>
            <span class="coder-task-synopsis">${escapeHtml(t.summary || "")}</span>
          </div>`;
        })
        .join("")}</div>`;
    }
    bubble.innerHTML = `<div class="coder-msg-role">${m.role === "user" ? "You" : "Romy Code"}${meta}</div>${toolsHtml}`;
    const bodyEl = document.createElement("div");
    bodyEl.className = "coder-msg-body";
    if (m.role === "assistant") {
      const rendered = renderMarkdown(m.content || "");
      if (rendered instanceof Node) {
        bodyEl.appendChild(rendered);
      } else {
        bodyEl.innerHTML = String(rendered || "");
      }
    } else {
      bodyEl.textContent = m.content || "";
    }
    bubble.appendChild(bodyEl);
    host.appendChild(bubble);
  }
  host.scrollTop = host.scrollHeight;
}

function appendSystemNotice(text) {
  const host = $("coder-chat-log");
  if (!host) return;
  const div = document.createElement("div");
  div.className = "coder-msg coder-msg-tool";
  div.innerHTML = `<pre class="coder-approval-out">${escapeHtml(text)}</pre>`;
  host.appendChild(div);
  host.scrollTop = host.scrollHeight;
}

async function loadKBCollections() {
  const sel = $("coder-kb-focus");
  const topSel = $("topbar-kb-focus");
  try {
    const res = await fetch("/api/v1/knowledge/collections");
    const data = await res.json();
    const cols = Array.isArray(data.collections) ? data.collections : [];
    const currentVal = (sel && sel.value) || (topSel && topSel.value) || "";
    if (sel) {
      sel.innerHTML = "";
      const optAll = document.createElement("option");
      optAll.value = "";
      optAll.textContent = "All Active KBs";
      sel.appendChild(optAll);
      for (const c of cols) {
        if (c.enabled === false) continue;
        const o = document.createElement("option");
        o.value = c.name;
        o.textContent = `${c.display_name || c.name} (${c.document_count || 0})`;
        sel.appendChild(o);
      }
      if (currentVal && cols.some((c) => c.name === currentVal)) {
        sel.value = currentVal;
      }
    }
  } catch (_) {}
}

async function loadMessages() {
  try {
    const res = await reqJSON("/messages");
    renderChatMessages(res.messages || []);
  } catch (_) {}
}

async function polishCoderPrompt() {
  if (coderState.busyPolish || coderState.busyChat) return;
  const inp = $("coder-chat-input");
  const raw = inp ? inp.value.trim() : "";
  if (!raw) {
    setBanner("Type a rough draft first, then click ✨ Polish to clean up your wording & intent.");
    return;
  }
  coderState.busyPolish = true;
  const btn = $("coder-polish-prompt-btn");
  const undoBtn = $("coder-polish-undo-btn");
  if (btn) {
    btn.disabled = true;
    btn.textContent = "✨ …";
  }
  try {
    setBanner("Running Romy AI typo cleanup & intent clarification pass…");
    const res = await reqJSON("/rewrite-prompt", {
      method: "POST",
      body: { prompt: raw, mode: "clarify" },
    });
    const rewritten = (res.rewritten || "").trim();
    if (rewritten && inp) {
      coderState.lastUnpolishedPrompt = raw;
      coderState.lastPolishedPrompt = rewritten;
      inp.value = rewritten;
      inp.focus();
      if (undoBtn) undoBtn.classList.remove("hidden");
      const sec = ((res.latency_ms || 0) / 1000).toFixed(1);
      const by = res.model ? `${res.model}${res.compute_tag ? ` [${res.compute_tag}]` : ""}` : "text.proofread";
      setBanner(`✨ Polished via ${by} (${sec}s) — review or tweak, then press Send (↩ to undo).`);
    } else {
      setBanner("Prompt already looks clear — ready to send.");
    }
  } catch (err) {
    setBanner(`Polish failed: ${err.message}`, true);
  } finally {
    coderState.busyPolish = false;
    if (btn) {
      btn.disabled = false;
      btn.textContent = "✨ Polish";
    }
  }
}

function setSendButtonStreaming(streaming) {
  const sendBtn = $("coder-chat-send-btn");
  if (!sendBtn) return;
  if (streaming) {
    sendBtn.disabled = false;
    sendBtn.textContent = "⏹ Stop";
    sendBtn.classList.remove("btn-primary");
    sendBtn.classList.add("btn-danger");
    sendBtn.title = "Stop generating immediately";
  } else {
    sendBtn.disabled = false;
    sendBtn.textContent = "Send";
    sendBtn.classList.remove("btn-danger");
    sendBtn.classList.add("btn-primary");
    sendBtn.title = "";
  }
}

function stopCoderStream() {
  if (coderState.abortController) {
    try {
      coderState.abortController.abort();
    } catch (_) {}
  }
}

async function sendCoderPrompt() {
  if (coderState.busyChat) {
    stopCoderStream();
    return;
  }
  const inp = $("coder-chat-input");
  const prompt = inp ? inp.value.trim() : "";
  if (!prompt) return;

  coderState.busyChat = true;
  const controller = new AbortController();
  coderState.abortController = controller;
  setSendButtonStreaming(true);

  if (inp) inp.value = "";
  const undoBtn = $("coder-polish-undo-btn");
  if (undoBtn) undoBtn.classList.add("hidden");
  const alreadyPolished = Boolean(coderState.lastPolishedPrompt && prompt === coderState.lastPolishedPrompt);
  coderState.lastUnpolishedPrompt = "";
  coderState.lastPolishedPrompt = "";
  const architectMode = Boolean($("coder-architect-mode")?.checked);
  const verifyCmd = ($("coder-verify-cmd")?.value || "").trim();
  const kbFocus = ($("coder-kb-focus")?.value ?? $("topbar-kb-focus")?.value ?? "").trim();

  const logHost = $("coder-chat-log");
  let liveRoleEl = null;
  let liveTaskListEl = null;
  let liveTelemetryEl = null;
  let livePeekBox = null;
  let livePeekPre = null;
  let peekOpen = false;
  const liveTasks = [];
  const taskMap = new Map();
  const runStartMS = Date.now();
  let synthStartMS = 0;
  let approxTokens = 0;
  let liveText = "";
  let tickTimer = null;

  const formatElapsed = (ms) => {
    const s = Math.max(0, Math.floor(ms / 1000));
    const m = Math.floor(s / 60);
    const rem = s % 60;
    return m > 0 ? `${m}m ${String(rem).padStart(2, "0")}s` : `${rem}s`;
  };

  const renderLiveTasks = () => {
    if (!liveTaskListEl) return;
    liveTaskListEl.innerHTML = liveTasks
      .map((t) => {
        const dotCls =
          t.status === "pass"
            ? "dot-pass"
            : t.status === "warn"
            ? "dot-warn"
            : t.status === "fail"
            ? "dot-fail"
            : "dot-running";
        return `<div class="coder-task-row" title="${escapeHtml(t.detail || "")}">
          <span class="coder-status-dot ${dotCls}"></span>
          <span class="coder-task-name">${escapeHtml(t.name)}</span>
          <span class="coder-task-synopsis">${escapeHtml(t.synopsis)}</span>
        </div>`;
      })
      .join("");
    if (liveTelemetryEl) {
      const elapsed = formatElapsed(Date.now() - runStartMS);
      let tokPart = "";
      if (approxTokens > 0 && synthStartMS > 0) {
        const dtSec = Math.max(0.2, (Date.now() - synthStartMS) / 1000);
        const tps = (approxTokens / dtSec).toFixed(1);
        tokPart = ` · ~${approxTokens} tok · ${tps} tok/s`;
      }
      liveTelemetryEl.textContent = `Elapsed ${elapsed}${tokPart} · Output displays automatically when complete`;
    }
    if (logHost) {
      const nearBottom = logHost.scrollHeight - logHost.scrollTop - logHost.clientHeight < 140;
      if (nearBottom) logHost.scrollTop = logHost.scrollHeight;
    }
  };

  const completeRunningTasks = () => {
    for (const t of liveTasks) {
      if (t.status === "running") t.status = "pass";
    }
  };

  const upsertTask = (key, name, synopsis, status = "running", detail = "") => {
    if (status === "running") {
      completeRunningTasks();
    }
    let item = taskMap.get(key);
    if (!item) {
      item = { key, name, synopsis, status, detail };
      taskMap.set(key, item);
      liveTasks.push(item);
    } else {
      if (name) item.name = name;
      if (synopsis) item.synopsis = synopsis;
      item.status = status;
      if (detail) item.detail = detail;
    }
    renderLiveTasks();
  };

  if (logHost) {
    const u = document.createElement("div");
    u.className = "coder-msg coder-msg-user";
    u.innerHTML = `<div class="coder-msg-role">You</div><div class="coder-msg-body">${escapeHtml(prompt)}</div>`;
    logHost.appendChild(u);

    const th = document.createElement("div");
    th.id = "coder-thinking-bubble";
    th.className = "coder-msg coder-msg-assistant coder-activity-card";
    const hdr = document.createElement("div");
    hdr.className = "coder-activity-hdr";
    liveRoleEl = document.createElement("div");
    liveRoleEl.className = "coder-msg-role";
    liveRoleEl.style.marginBottom = "0";
    liveRoleEl.textContent = architectMode ? "Romy Code · Architect Pipeline" : "Romy Code · Working";
    const peekBtn = document.createElement("button");
    peekBtn.type = "button";
    peekBtn.className = "btn btn-sm coder-peek-btn";
    peekBtn.textContent = "👁 Peek live";
    peekBtn.addEventListener("click", () => {
      peekOpen = !peekOpen;
      peekBtn.textContent = peekOpen ? "🙈 Hide live" : "👁 Peek live";
      if (livePeekBox) {
        livePeekBox.classList.toggle("hidden", !peekOpen);
        if (peekOpen && livePeekPre) {
          livePeekPre.textContent = liveText || "(waiting for tokens…)";
          livePeekPre.scrollTop = livePeekPre.scrollHeight;
        }
      }
    });
    hdr.appendChild(liveRoleEl);
    hdr.appendChild(peekBtn);

    liveTaskListEl = document.createElement("div");
    liveTaskListEl.className = "coder-task-list";

    liveTelemetryEl = document.createElement("div");
    liveTelemetryEl.className = "coder-activity-meta muted small";

    livePeekBox = document.createElement("div");
    livePeekBox.className = "coder-peek-drawer hidden";
    livePeekPre = document.createElement("pre");
    livePeekPre.className = "coder-peek-pre";
    livePeekPre.textContent = "(waiting for tokens…)";
    livePeekBox.appendChild(livePeekPre);

    th.appendChild(hdr);
    th.appendChild(liveTaskListEl);
    th.appendChild(liveTelemetryEl);
    th.appendChild(livePeekBox);
    logHost.appendChild(th);

    upsertTask(
      "init",
      "Orchestrator",
      architectMode
        ? "Starting Multi-Pipe Architect pipeline" + (kbFocus ? ` + KB:${kbFocus}` : "")
        : "Connecting to Romy Orchestrator" + (kbFocus ? ` + KB:${kbFocus}` : ""),
      "running"
    );
    tickTimer = setInterval(renderLiveTasks, 1000);
  }

  // Push latest user edits in Canvas to core before LLM reads it!
  await syncCanvasToCore(false);

  const modelPick = $("coder-model-select")?.value || "";
  let backendID = "";
  let model = "";
  if (modelPick.includes("::")) {
    [backendID, model] = modelPick.split("::", 2);
  }
  const webMode = $("coder-web-mode")?.value || "auto";
  const includeCanvas = Boolean($("coder-include-canvas")?.checked);
  const autoCleanup = !alreadyPolished && Boolean($("coder-auto-cleanup")?.checked ?? true);

  let peekTimer = null;
  const flushPeek = () => {
    peekTimer = null;
    if (!peekOpen || !livePeekPre) return;
    livePeekPre.textContent = liveText;
    livePeekPre.scrollTop = livePeekPre.scrollHeight;
  };

  try {
    setBanner(
      architectMode
        ? "🏗️ Running Multi-Pipe Architect Pipeline (click ⏹ Stop anytime)…"
        : "Running Romy Orchestrator (click ⏹ Stop anytime)…"
    );
    const resp = await fetch(`${API_BASE}/chat/stream`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
      signal: controller.signal,
      body: JSON.stringify({
        prompt,
        backend_id: backendID,
        model,
        web_mode: webMode,
        include_canvas: includeCanvas,
        auto_cleanup: autoCleanup,
        knowledge_collection: kbFocus,
        architect_mode: architectMode,
        verify_command: architectMode ? verifyCmd : "",
      }),
    });
    if (!resp.ok || !resp.body) {
      const errData = await resp.json().catch(() => ({ error: resp.statusText }));
      throw new Error(errData.error || `HTTP ${resp.status}`);
    }

    const reader = resp.body.getReader();
    const decoder = new TextDecoder();
    let buf = "";
    let finalRes = null;
    let streamErr = "";
    let stageSeq = 0;

    const stageDisplayName = (st) => {
      switch (st) {
        case "polish": return "Prompt Polish";
        case "kb": return "KB Recall";
        case "spec": return "CUDA Blueprint";
        case "synthesize": return "Code Synthesis";
        case "tool": return "Tool Call";
        case "verify": return "Test Gate";
        case "audit": return "CUDA Audit";
        default: return st || "Step";
      }
    };

    const handleFrame = (rawFrame) => {
      let evName = "message";
      const dataLines = [];
      for (const line of rawFrame.split("\n")) {
        if (line.startsWith("event:")) evName = line.slice(6).trim();
        else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
      }
      if (!dataLines.length) return;
      let ev = null;
      try {
        ev = JSON.parse(dataLines.join("\n"));
      } catch (_) {
        return;
      }
      const kind = ev.event || evName;
      if (kind === "stage") {
        const st = ev.stage || `step-${++stageSeq}`;
        const key = st === "synthesize" ? `synthesize-${++stageSeq}` : st;
        if (st === "synthesize" && synthStartMS === 0) {
          synthStartMS = Date.now();
        }
        const label = ev.label || `${stageDisplayName(st)}…`;
        upsertTask(key, stageDisplayName(st), label, "running");
        setBanner(label);
        if (ev.model && liveRoleEl) {
          liveRoleEl.innerHTML = `Romy Code<span class="muted small"> · ${escapeHtml(ev.model)}</span>`;
        }
      } else if (kind === "tool" && ev.tool) {
        const t = ev.tool;
        const isWarn = !t.ok && (t.tool === "architect_audit" || /paused|self-heal|flagged/i.test(t.summary || ""));
        const status = t.ok ? "pass" : isWarn ? "warn" : "fail";
        const mappedKey =
          t.tool === "architect_polish"
            ? "polish"
            : t.tool === "kb_recall"
            ? "kb"
            : t.tool === "architect_spec"
            ? "spec"
            : t.tool === "architect_audit"
            ? "audit"
            : t.tool === "architect_verify"
            ? "verify"
            : `tool-${t.tool}-${liveTasks.length}`;
        upsertTask(mappedKey, stageDisplayName(mappedKey === "polish" || mappedKey === "kb" || mappedKey === "spec" || mappedKey === "audit" || mappedKey === "verify" ? mappedKey : t.tool), t.summary || "Completed", status, t.args || "");
      } else if (kind === "delta" && ev.delta) {
        if (synthStartMS === 0) synthStartMS = Date.now();
        liveText += ev.delta;
        approxTokens += Math.max(1, Math.round(ev.delta.length / 4));
        if (peekOpen && !peekTimer) {
          peekTimer = setTimeout(flushPeek, 120);
        }
      } else if (kind === "done" && ev.done) {
        completeRunningTasks();
        finalRes = ev.done;
      } else if (kind === "error") {
        streamErr = ev.error || "Streaming error";
      }
    };

    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += decoder.decode(value, { stream: true });
      let sep;
      while ((sep = buf.indexOf("\n\n")) !== -1) {
        const frame = buf.slice(0, sep);
        buf = buf.slice(sep + 2);
        if (frame.trim()) handleFrame(frame);
      }
    }
    if (buf.trim()) handleFrame(buf);
    if (peekTimer) {
      clearTimeout(peekTimer);
      flushPeek();
    }
    if (streamErr) {
      throw new Error(streamErr);
    }

    const res = finalRes || {};
    if (res.canvas) {
      const updated = Number(res.canvas.revision || 0) > coderState.canvasRev;
      applyCanvasDoc(res.canvas, updated);
    }
    renderApprovals(res.pending_approvals || []);
    await loadMessages();
    await Promise.all([loadFileTree(), refreshGitStatus(), loadKBCollections()]);
    const routeTxt = res.model ? `${res.model} (${res.backend_id || "auto"})` : "Orchestrator";
    const cleanTag = res.cleanup_used ? " · ✨ polished" : "";
    const kbTag = res.recalled_context && res.recalled_context.length
      ? ` · 📚 ${res.recalled_context.length} KB hit(s)`
      : "";
    const archTag = res.architect_used && res.architect_stages && res.architect_stages.length
      ? `🏗️ Architect (${res.architect_stages.map((s) => s.label).join(" → ")}) via `
      : "Done via ";
    setBanner(`${archTag}${routeTxt}${res.web_bridge_used ? " + 🌐 WebBridge" : ""}${kbTag}${cleanTag}.`);
  } catch (err) {
    if (peekTimer) {
      clearTimeout(peekTimer);
      flushPeek();
    }
    if (err && err.name === "AbortError") {
      upsertTask("stopped", "Cancelled", "Stopped by user", "warn");
      if (liveText && livePeekBox && livePeekPre) {
        livePeekBox.classList.remove("hidden");
        livePeekPre.textContent = liveText;
      }
      setBanner("Generation stopped.");
    } else {
      upsertTask("error", "Error", err.message || "Request failed", "fail");
      setBanner(`Chat error: ${err.message}`, true);
    }
  } finally {
    if (tickTimer) {
      clearInterval(tickTimer);
      tickTimer = null;
    }
    coderState.busyChat = false;
    coderState.abortController = null;
    setSendButtonStreaming(false);
  }
}

/* ==================== LIVE VSCODIUM CANVAS SYNC ==================== */

function startCanvasPoll() {
  if (coderState.pollTimer) return;
  coderState.pollTimer = setInterval(async () => {
    const view = $("view-coder");
    if (!view || !view.classList.contains("active")) return;
    try {
      const res = await reqJSON("/canvas");
      const doc = res.canvas;
      if (doc && Number(doc.revision || 0) > coderState.canvasRev && doc.updated_by !== "user") {
        applyCanvasDoc(doc, true);
        setBanner(`Canvas synced live from ${doc.updated_by} (rev #${doc.revision}).`);
      }
    } catch (_) {}
  }, 2500);
}

/* ==================== PUBLIC INIT & VIEW HOOK ==================== */

export function initCoderWorkspace() {
  if (coderState.initialized) return;
  coderState.initialized = true;

  $("coder-lock-workspace-btn")?.addEventListener("click", () => void lockWorkspaceFolder());
  $("coder-toggle-project-btn")?.addEventListener("click", () => {
    const el = $("coder-drawer-project");
    setProjectDrawer(el ? el.classList.contains("hidden") : true);
  });
  $("coder-close-project-btn")?.addEventListener("click", () => setProjectDrawer(false));
  $("coder-toggle-canvas-btn")?.addEventListener("click", () => {
    const el = $("coder-drawer-canvas");
    setCanvasDrawer(el ? el.classList.contains("hidden") : true);
  });
  $("coder-canvas-chip")?.addEventListener("click", () => {
    const el = $("coder-drawer-canvas");
    setCanvasDrawer(el ? el.classList.contains("hidden") : true);
  });
  $("coder-close-canvas-btn")?.addEventListener("click", () => setCanvasDrawer(false));
  $("coder-toggle-cmd-btn")?.addEventListener("click", () => {
    const wrap = $("coder-cmd-wrap");
    if (!wrap) return;
    const willOpen = wrap.classList.contains("hidden");
    wrap.classList.toggle("hidden", !willOpen);
    if (willOpen) $("coder-cmd-input")?.focus();
  });
  $("coder-engineering-btn")?.addEventListener("click", async () => {
    const host = $("coder-engineering-panel");
    if (host && !host.classList.contains("hidden")) {
      host.classList.add("hidden");
      return;
    }
    await loadEngineeringResults();
    if (host) host.classList.remove("hidden");
  });
  $("coder-smoketest-btn")?.addEventListener("click", async () => {
    const host = $("coder-smoketest-panel");
    if (host && !host.classList.contains("hidden")) {
      host.classList.add("hidden");
      return;
    }
    const cur = await reqJSON("/pools/smoketest").catch(() => ({ results: [] }));
    renderSmokeTestResults(cur.results || [], true);
  });
  $("coder-workspace-input")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") void lockWorkspaceFolder();
  });

  $("coder-refresh-tree-btn")?.addEventListener("click", () => void Promise.all([loadFileTree(), refreshGitStatus()]));
  $("coder-new-file-btn")?.addEventListener("click", async () => {
    const rel = window.prompt("New doc/file path inside workspace (e.g. docs/design.md):");
    if (!rel || !rel.trim()) return;
    coderState.canvasPath = rel.trim();
    const chipEl = $("coder-canvas-chip");
    if (chipEl) chipEl.textContent = `📄 ${coderState.canvasPath}`;
    setCanvasValue("", "markdown");
    setCanvasDrawer(true);
    await syncCanvasToCore(true);
    await loadFileTree();
  });

  $("coder-search-btn")?.addEventListener("click", () => void runWorkspaceSearch());
  $("coder-search-input")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") void runWorkspaceSearch();
  });

  // Left pane sub-tabs (Files | Search | Git)
  document.querySelectorAll(".coder-left-tab").forEach((btn) => {
    btn.addEventListener("click", () => {
      const tab = btn.getAttribute("data-ctab") || "files";
      coderState.activeLeftTab = tab;
      document.querySelectorAll(".coder-left-tab").forEach((b) => b.classList.toggle("active", b === btn));
      ["files", "search", "git"].forEach((name) => {
        const pane = $(`coder-pane-${name}`);
        if (pane) pane.classList.toggle("hidden", name !== tab);
      });
      if (tab === "git") void refreshGitStatus();
    });
  });

  $("coder-save-canvas-btn")?.addEventListener("click", () => void saveCanvasToDisk());
  $("coder-diff-canvas-btn")?.addEventListener("click", () => void showGitDiffInCanvas(coderState.canvasPath));
  $("coder-canvas-lang")?.addEventListener("change", () => {
    setCanvasValue(getCanvasValue(), $("coder-canvas-lang").value);
    void syncCanvasToCore(false);
  });
  $("coder-fallback-editor")?.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      void saveCanvasToDisk();
    }
  });

  $("coder-git-commit-btn")?.addEventListener("click", () => void commitGitChanges());
  $("coder-git-pull-btn")?.addEventListener("click", () => void triggerGitPull());
  $("coder-git-push-btn")?.addEventListener("click", () => void triggerGitPush());
  $("coder-git-refresh-btn")?.addEventListener("click", () => void refreshGitStatus());

  $("coder-cmd-run-btn")?.addEventListener("click", () => void runQuickCommand());
  $("coder-cmd-input")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") void runQuickCommand();
  });

  $("coder-architect-mode")?.addEventListener("change", (e) => {
    const on = Boolean(e.target.checked);
    $("coder-architect-wrap")?.classList.toggle("hidden", !on);
  });
  $("coder-kb-focus")?.addEventListener("change", (e) => {
    const topSel = $("topbar-kb-focus");
    if (topSel && topSel.value !== e.target.value) {
      topSel.value = e.target.value;
      topSel.dispatchEvent(new Event("change"));
    }
  });
  $("topbar-kb-focus")?.addEventListener("change", (e) => {
    const cSel = $("coder-kb-focus");
    if (cSel && cSel.value !== e.target.value) {
      cSel.value = e.target.value;
    }
  });
  $("coder-polish-prompt-btn")?.addEventListener("click", () => void polishCoderPrompt());
  $("coder-polish-undo-btn")?.addEventListener("click", () => {
    const inp = $("coder-chat-input");
    if (inp && coderState.lastUnpolishedPrompt) {
      inp.value = coderState.lastUnpolishedPrompt;
      coderState.lastPolishedPrompt = "";
      $("coder-polish-undo-btn")?.classList.add("hidden");
      setBanner("Restored original draft text.");
      inp.focus();
    }
  });
  $("coder-chat-send-btn")?.addEventListener("click", () => void sendCoderPrompt());
  $("coder-chat-clear-btn")?.addEventListener("click", async () => {
    await reqJSON("/messages", { method: "DELETE" });
    renderChatMessages([]);
  });
  $("coder-chat-input")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      void sendCoderPrompt();
    }
  });
}

export async function onCoderViewShown() {
  initCoderWorkspace();
  startCanvasPoll();
  await Promise.all([loadPools(), refreshStatus(), loadMessages(), loadKBCollections()]);
  if (coderState.workspaceRoot) {
    await Promise.all([loadFileTree(), refreshGitStatus()]);
  }
}
