const vscode = require("vscode");
const http = require("http");
const https = require("https");
const path = require("path");

function getApiBase() {
  const cfg = vscode.workspace.getConfiguration("romyCode");
  return String(cfg.get("apiUrl") || "http://127.0.0.1:8092").replace(/\/+$/, "");
}

function apiRootRequest(apiPath, method = "GET", body = undefined, timeoutMs = 0) {
  return new Promise((resolve, reject) => {
    const full = new URL(getApiBase() + "/api/v1" + apiPath);
    const mod = full.protocol === "https:" ? https : http;
    const payload = body !== undefined ? JSON.stringify(body) : null;
    const reqOpts = {
      method,
      headers: {
        "Content-Type": "application/json",
        ...(payload ? { "Content-Length": Buffer.byteLength(payload) } : {}),
      },
    };
    if (timeoutMs > 0) reqOpts.timeout = timeoutMs;
    const req = mod.request(
      full,
      reqOpts,
      (res) => {
        let chunks = "";
        res.on("data", (d) => (chunks += d));
        res.on("end", () => {
          try {
            const parsed = JSON.parse(chunks || "{}");
            if (res.statusCode >= 300 && !parsed.pending) {
              return reject(new Error(parsed.error || `HTTP ${res.statusCode}`));
            }
            resolve(parsed);
          } catch (err) {
            reject(err);
          }
        });
      }
    );
    req.on("error", reject);
    req.on("timeout", () => {
      req.destroy(new Error("Romy-Core request timed out"));
    });
    if (payload) req.write(payload);
    req.end();
  });
}

function apiRequest(endpoint, method = "GET", body = undefined) {
  return apiRootRequest("/coder" + endpoint, method, body, 0);
}

function getWorkspaceFolderPath() {
  const folders = vscode.workspace.workspaceFolders;
  return folders && folders.length > 0 ? folders[0].uri.fsPath : "";
}

function getRelativePath(fsPath) {
  const root = getWorkspaceFolderPath();
  if (!root || !fsPath) return path.basename(fsPath || "untitled.txt");
  const rel = path.relative(root, fsPath);
  return rel.startsWith("..") ? path.basename(fsPath) : rel.split(path.sep).join("/");
}

class RomySidebarProvider {
  constructor(extensionUri) {
    this._extensionUri = extensionUri;
    this._view = null;
  }

  resolveWebviewView(webviewView) {
    this._view = webviewView;
    webviewView.webview.options = { enableScripts: true };
    webviewView.webview.html = this._getHtml();

    webviewView.webview.onDidReceiveMessage(async (msg) => {
      try {
        if (msg.type === "init" || msg.type === "refresh") {
          const [status, pools, messages, kbRes] = await Promise.all([
            apiRequest("/status"),
            apiRequest("/pools"),
            apiRequest("/messages"),
            apiRootRequest("/knowledge/collections", "GET", undefined, 15000).catch(() => ({ collections: [] })),
          ]);
          this._post({
            type: "state",
            status,
            pools,
            messages: messages.messages || [],
            collections: kbRes.collections || [],
          });
        } else if (msg.type === "lockWorkspace") {
          const folder = getWorkspaceFolderPath();
          if (!folder) {
            vscode.window.showWarningMessage("Open a folder in VSCodium / VS Code first.");
            return;
          }
          await apiRequest("/workspace", "POST", { path: folder });
          vscode.window.showInformationMessage(`Romy workspace locked to ${folder}`);
          await this.refresh();
        } else if (msg.type === "pushCanvas") {
          await vscode.commands.executeCommand("romyCode.pushToCanvas");
          await this.refresh();
        } else if (msg.type === "pullCanvas") {
          await vscode.commands.executeCommand("romyCode.pullFromCanvas");
        } else if (msg.type === "polishPrompt") {
          const res = await apiRequest("/rewrite-prompt", "POST", { prompt: msg.prompt, mode: "clarify" });
          this._post({ type: "polishDone", res });
        } else if (msg.type === "chat") {
          await vscode.commands.executeCommand("romyCode.pushToCanvas", true);
          const res = await apiRequest("/chat", "POST", {
            prompt: msg.prompt,
            backend_id: msg.backend_id || "",
            model: msg.model || "",
            web_mode: msg.web_mode || "auto",
            knowledge_collection: msg.knowledge_collection || "",
            architect_mode: Boolean(msg.architect_mode),
            verify_command: msg.verify_command || "",
            include_canvas: true,
          });
          this._post({ type: "chatDone", res });
          await this.refresh();
        } else if (msg.type === "approve") {
          await apiRequest(`/approvals/${encodeURIComponent(msg.id)}/approve`, "POST");
          await this.refresh();
        } else if (msg.type === "reject") {
          await apiRequest(`/approvals/${encodeURIComponent(msg.id)}/reject`, "POST");
          await this.refresh();
        } else if (msg.type === "gitPush") {
          await apiRequest("/git/push", "POST", { remote: "origin" });
          await this.refresh();
        }
      } catch (err) {
        this._post({ type: "error", error: err.message });
      }
    });
  }

  async refresh() {
    if (!this._view) return;
    try {
      const [status, pools, messages, kbRes] = await Promise.all([
        apiRequest("/status"),
        apiRequest("/pools"),
        apiRequest("/messages"),
        apiRootRequest("/knowledge/collections", "GET", undefined, 15000).catch(() => ({ collections: [] })),
      ]);
      this._post({
        type: "state",
        status,
        pools,
        messages: messages.messages || [],
        collections: kbRes.collections || [],
      });
    } catch (err) {
      this._post({ type: "error", error: err.message });
    }
  }

  _post(obj) {
    if (this._view) this._view.webview.postMessage(obj);
  }

  _getHtml() {
    return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8" />
<style>
  body { font-family: var(--vscode-font-family); color: var(--vscode-foreground); background: var(--vscode-sideBar-background); margin: 0; padding: 8px; display: flex; flex-direction: column; height: 100vh; box-sizing: border-box; gap: 8px; }
  .bar { display: flex; gap: 4px; flex-wrap: wrap; }
  button { background: var(--vscode-button-background); color: var(--vscode-button-foreground); border: none; border-radius: 4px; padding: 4px 8px; cursor: pointer; font-size: 11px; }
  button.sec { background: var(--vscode-button-secondaryBackground); color: var(--vscode-button-secondaryForeground); }
  select, textarea, input[type="text"] { background: var(--vscode-input-background); color: var(--vscode-input-foreground); border: 1px solid var(--vscode-input-border); border-radius: 4px; padding: 5px; font-size: 12px; width: 100%; box-sizing: border-box; }
  .meta { font-size: 11px; opacity: 0.8; }
  .arch-row { display: flex; flex-direction: column; gap: 4px; padding: 5px 6px; border-radius: 4px; background: rgba(56, 189, 248, 0.1); border: 1px solid rgba(56, 189, 248, 0.3); font-size: 11px; }
  .arch-row label { display: flex; align-items: center; gap: 6px; cursor: pointer; font-weight: 600; color: #7dd3fc; }
  .pill-row { display: flex; gap: 4px; flex-wrap: wrap; margin-bottom: 4px; }
  .pill { font-size: 10px; padding: 1px 5px; border-radius: 3px; background: rgba(56, 189, 248, 0.14); border: 1px solid rgba(56, 189, 248, 0.32); }
  .pill.err { background: rgba(248, 113, 113, 0.15); border-color: rgba(248, 113, 113, 0.4); }
  .hidden { display: none; }
  .log { flex: 1; overflow-y: auto; display: flex; flex-direction: column; gap: 6px; border: 1px solid var(--vscode-panel-border); border-radius: 4px; padding: 6px; }
  .msg { padding: 6px 8px; border-radius: 6px; font-size: 12px; white-space: pre-wrap; border: 1px solid var(--vscode-panel-border); }
  .msg.user { border-color: #38bdf8; }
  .apr { padding: 6px; border: 1px solid #f59e0b; border-radius: 4px; font-size: 11px; display: flex; flex-direction: column; gap: 4px; }
  .err { color: #f87171; font-size: 11px; }
</style>
</head>
<body>
  <div class="bar">
    <button id="btn-lock">📂 Lock Folder</button>
    <button id="btn-push-c" class="sec">⬆ To Canvas</button>
    <button id="btn-pull-c" class="sec">⬇ From Canvas</button>
    <button id="btn-git-push" class="sec">Git Push</button>
    <button id="btn-ref" class="sec">↻</button>
  </div>
  <div class="meta" id="meta">Connecting to Romy-Core…</div>
  <select id="sel-model"><option value="">Auto Orchestrator (Best Code Pool)</option></select>
  <select id="sel-web">
    <option value="auto">🌐 WebBridge: Auto (WG Pool)</option>
    <option value="on">🌐 WebBridge: Always Search</option>
    <option value="off">🌐 WebBridge: Offline</option>
  </select>
  <select id="sel-kb" title="Focus Romy Code's RAG recall on a specific Topic Knowledge Base">
    <option value="">📚 KB Focus: All Active Knowledge Bases</option>
  </select>
  <div class="arch-row">
    <label title="3-stage Multi-Pipe Architect: ✨ Polish → ⚡ CUDA Spec Checklist → 🧠 Heavy CPU Coder → 🧪 Executed Test Self-Heal Gate">
      <input type="checkbox" id="chk-architect" /> 🏗️ Multi-Pipe Architect Mode
    </label>
    <input type="text" id="verify-cmd" class="hidden" placeholder="Optional test gate cmd (e.g. go test ./... or pytest)" />
  </div>
  <div id="approvals"></div>
  <div class="log" id="log"></div>
  <div class="err" id="err"></div>
  <textarea id="prompt" rows="3" placeholder="Ask Romy (local LLM stack + Canvas + GitHub)…"></textarea>
  <button id="btn-polish" class="sec">✨ Polish Prompt (Fix Typos &amp; Clarify Intent)</button>
  <button id="btn-send">Send to Romy Orchestrator</button>
<script>
  const vscode = acquireVsCodeApi();
  const $ = (id) => document.getElementById(id);
  $("btn-lock").onclick = () => vscode.postMessage({ type: "lockWorkspace" });
  $("btn-push-c").onclick = () => vscode.postMessage({ type: "pushCanvas" });
  $("btn-pull-c").onclick = () => vscode.postMessage({ type: "pullCanvas" });
  $("btn-git-push").onclick = () => vscode.postMessage({ type: "gitPush" });
  $("btn-ref").onclick = () => vscode.postMessage({ type: "refresh" });
  $("chk-architect").onchange = () => {
    $("verify-cmd").classList.toggle("hidden", !$("chk-architect").checked);
  };
  function send() {
    const p = $("prompt").value.trim();
    if (!p) return;
    const archOn = Boolean($("chk-architect").checked);
    const verifyCmd = archOn ? ($("verify-cmd").value || "").trim() : "";
    const kbFocus = $("sel-kb").value || "";
    $("err").textContent = "";
    $("btn-send").disabled = true;
    $("btn-send").textContent = archOn ? "🏗️ Architecting…" : "⏳ Thinking…";
    const log = $("log");
    const uDiv = document.createElement("div");
    uDiv.className = "msg user";
    uDiv.textContent = "You: " + p;
    log.appendChild(uDiv);
    const tDiv = document.createElement("div");
    tDiv.id = "thinking-msg";
    tDiv.className = "msg";
    tDiv.style.opacity = "0.75";
    tDiv.textContent = archOn
      ? "🏗️ Architect Mode: ✨ Polish → ⚡ CUDA Spec → 🧠 Heavy CPU Coder" + (verifyCmd ? " → 🧪 Test Gate…" : "…")
      : "⏳ Romy Orchestrator is routing to your local LLM stack" + (kbFocus ? " + 📚 KB:" + kbFocus : "") + "…";
    log.appendChild(tDiv);
    log.scrollTop = log.scrollHeight;

    const pick = $("sel-model").value || "";
    let backend_id = "", model = "";
    if (pick.includes("::")) [backend_id, model] = pick.split("::", 2);
    vscode.postMessage({
      type: "chat",
      prompt: p,
      backend_id,
      model,
      web_mode: $("sel-web").value,
      knowledge_collection: kbFocus,
      architect_mode: archOn,
      verify_command: verifyCmd,
    });
    $("prompt").value = "";
  }
  $("btn-polish").onclick = () => {
    const p = $("prompt").value.trim();
    if (!p) return;
    $("err").textContent = "";
    $("btn-polish").disabled = true;
    $("btn-polish").textContent = "✨ Polishing…";
    vscode.postMessage({ type: "polishPrompt", prompt: p });
  };
  $("btn-send").onclick = send;
  $("prompt").addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); send(); } });
  window.addEventListener("message", (ev) => {
    const msg = ev.data;
    if (msg.type === "polishDone") {
      $("btn-polish").disabled = false;
      $("btn-polish").textContent = "✨ Polish Prompt (Fix Typos & Clarify Intent)";
      if (msg.res && msg.res.rewritten) {
        $("prompt").value = msg.res.rewritten;
        $("prompt").focus();
      }
      return;
    }
    if (msg.type === "error") {
      const tm = $("thinking-msg"); if (tm) tm.remove();
      $("err").textContent = msg.error || "Error";
      $("btn-polish").disabled = false;
      $("btn-polish").textContent = "✨ Polish Prompt (Fix Typos & Clarify Intent)";
      $("btn-send").disabled = false;
      $("btn-send").textContent = "Send to Romy Orchestrator";
      return;
    }
    if (msg.type === "chatDone") {
      $("btn-send").disabled = false;
      $("btn-send").textContent = "Send to Romy Orchestrator";
      return;
    }
    if (msg.type === "state") {
      $("btn-send").disabled = false;
      $("btn-send").textContent = "Send to Romy Orchestrator";
      const st = msg.status || {};
      const wb = (msg.pools && msg.pools.web_bridge && msg.pools.web_bridge.ready) ? "WG WebBridge ON" : "WebBridge OFF";
      $("meta").textContent = (st.workspace_root || "No workspace locked") + " · " + wb;
      const sel = $("sel-model");
      const prev = sel.value;
      sel.innerHTML = "";
      const smokeMap = new Map();
      for (const r of (msg.pools && msg.pools.smoke_results) || []) {
        smokeMap.set(r.backend_id + "::" + r.model, r);
      }
      const badge = (c) => {
        const sr = smokeMap.get(c.backend_id + "::" + c.model);
        const tag = c.compute_tag ? (" [" + c.compute_tag + "]") : "";
        if (!sr) return tag;
        return sr.usable ? (tag + " ✓ " + (sr.quality_score || 0) + "/100") : (tag + " ✕ fail");
      };
      const rec = msg.pools && msg.pools.recommended;
      const opt0 = document.createElement("option");
      opt0.value = "";
      opt0.textContent = rec ? ("Auto · " + rec.model + badge(rec)) : "Auto Orchestrator";
      sel.appendChild(opt0);
      for (const c of (msg.pools && msg.pools.candidates) || []) {
        if (!c.suitable) continue;
        const o = document.createElement("option");
        o.value = c.backend_id + "::" + c.model;
        o.textContent = c.model + " · " + c.backend_id + badge(c);
        sel.appendChild(o);
      }
      if (prev) sel.value = prev;

      const kbSel = $("sel-kb");
      const prevKb = kbSel.value;
      kbSel.innerHTML = "";
      const kbAll = document.createElement("option");
      kbAll.value = "";
      kbAll.textContent = "📚 KB Focus: All Active Knowledge Bases";
      kbSel.appendChild(kbAll);
      for (const col of msg.collections || []) {
        if (col.enabled === false) continue;
        const ko = document.createElement("option");
        ko.value = col.name;
        ko.textContent = "📚 " + (col.display_name || col.name) + " (" + (col.document_count || 0) + ")";
        kbSel.appendChild(ko);
      }
      if (prevKb) kbSel.value = prevKb;

      const aprs = (st.pending_approvals || []).filter((a) => a.status === "pending");
      const aHost = $("approvals");
      aHost.innerHTML = "";
      for (const a of aprs) {
        const d = document.createElement("div");
        d.className = "apr";
        d.innerHTML = "<strong>⚠ " + a.summary + "</strong><code>" + (a.command || []).join(" ") + "</code>";
        const row = document.createElement("div");
        row.className = "bar";
        const ok = document.createElement("button"); ok.textContent = "✓ Approve"; ok.onclick = () => vscode.postMessage({ type: "approve", id: a.id });
        const no = document.createElement("button"); no.className = "sec"; no.textContent = "✕ Reject"; no.onclick = () => vscode.postMessage({ type: "reject", id: a.id });
        row.appendChild(ok); row.appendChild(no); d.appendChild(row); aHost.appendChild(d);
      }

      const log = $("log");
      log.innerHTML = "";
      for (const m of msg.messages || []) {
        const div = document.createElement("div");
        div.className = "msg " + m.role;
        if (m.tool_events && m.tool_events.length) {
          const pr = document.createElement("div");
          pr.className = "pill-row";
          for (const te of m.tool_events) {
            const sp = document.createElement("span");
            sp.className = "pill" + (te.ok ? "" : " err");
            sp.title = te.args || "";
            sp.textContent = te.tool + ": " + te.summary;
            pr.appendChild(sp);
          }
          div.appendChild(pr);
        }
        const txt = document.createElement("div");
        txt.textContent = (m.role === "user" ? "You: " : "Romy: ") + (m.content || "");
        div.appendChild(txt);
        log.appendChild(div);
      }
      log.scrollTop = log.scrollHeight;
    }
  });
  vscode.postMessage({ type: "init" });
</script>
</body>
</html>`;
  }
}

function activate(context) {
  let lastKnownRev = 0;
  const provider = new RomySidebarProvider(context.extensionUri);
  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider("romyCode.sidebarView", provider)
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("romyCode.lockWorkspace", async () => {
      const folder = getWorkspaceFolderPath();
      if (!folder) {
        vscode.window.showWarningMessage("Open a workspace folder first.");
        return;
      }
      try {
        await apiRequest("/workspace", "POST", { path: folder });
        vscode.window.showInformationMessage(`Romy workspace locked to ${folder}`);
        await provider.refresh();
      } catch (err) {
        vscode.window.showErrorMessage(`Romy lock workspace failed: ${err.message}`);
      }
    })
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("romyCode.pushToCanvas", async (silent = false) => {
      const ed = vscode.window.activeTextEditor;
      if (!ed) return;
      const doc = ed.document;
      const sel = ed.selection && !ed.selection.isEmpty ? doc.getText(ed.selection) : "";
      try {
        const res = await apiRequest("/canvas", "POST", {
          path: getRelativePath(doc.uri.fsPath),
          title: path.basename(doc.uri.fsPath),
          language: doc.languageId,
          content: doc.getText(),
          selection: sel,
          cursor_line: ed.selection.active.line + 1,
          updated_by: "vscode",
          save: false,
        });
        if (res.canvas) lastKnownRev = Number(res.canvas.revision || lastKnownRev);
        if (!silent) vscode.window.showInformationMessage(`Shared ${path.basename(doc.uri.fsPath)} to Romy-Face Canvas.`);
      } catch (err) {
        if (!silent) vscode.window.showErrorMessage(`Romy Canvas sync failed: ${err.message}`);
      }
    })
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("romyCode.pullFromCanvas", async () => {
      const ed = vscode.window.activeTextEditor;
      if (!ed) {
        vscode.window.showWarningMessage("Open a file in the editor to apply Romy Canvas content.");
        return;
      }
      try {
        const res = await apiRequest("/canvas");
        const canvas = res.canvas;
        if (!canvas || typeof canvas.content !== "string") return;
        const fullRange = new vscode.Range(
          ed.document.positionAt(0),
          ed.document.positionAt(ed.document.getText().length)
        );
        await ed.edit((eb) => eb.replace(fullRange, canvas.content));
        lastKnownRev = Number(canvas.revision || lastKnownRev);
        vscode.window.showInformationMessage(`Applied Romy Canvas rev #${lastKnownRev} into editor.`);
      } catch (err) {
        vscode.window.showErrorMessage(`Pull Canvas failed: ${err.message}`);
      }
    })
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("romyCode.askSelection", async () => {
      const prompt = await vscode.window.showInputBox({ prompt: "Ask Romy Code about the active file / selection" });
      if (!prompt) return;
      await vscode.commands.executeCommand("romyCode.pushToCanvas", true);
      try {
        await apiRequest("/chat", "POST", { prompt, web_mode: "auto", include_canvas: true });
        await provider.refresh();
        vscode.window.showInformationMessage("Romy Code replied in the Romy Code sidebar.");
      } catch (err) {
        vscode.window.showErrorMessage(`Romy Chat failed: ${err.message}`);
      }
    })
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("romyCode.gitPush", async () => {
      try {
        await apiRequest("/git/push", "POST", { remote: "origin" });
        await provider.refresh();
        vscode.window.showInformationMessage("GitHub push queued in Romy Approval Gate.");
      } catch (err) {
        vscode.window.showErrorMessage(`Romy Git Push failed: ${err.message}`);
      }
    })
  );

  // Auto-sync active saves to Romy-Face Canvas when enabled
  context.subscriptions.push(
    vscode.workspace.onDidSaveTextDocument(() => {
      const cfg = vscode.workspace.getConfiguration("romyCode");
      if (cfg.get("autoSyncCanvas", true)) {
        void vscode.commands.executeCommand("romyCode.pushToCanvas", true);
      }
    })
  );

  // Poll for LLM/Romy-Face Canvas updates and offer one-click apply inside VSCodium
  const poll = setInterval(async () => {
    try {
      const res = await apiRequest("/canvas");
      const c = res.canvas;
      if (c && Number(c.revision || 0) > lastKnownRev && c.updated_by && c.updated_by !== "vscode") {
        lastKnownRev = Number(c.revision);
        const pick = await vscode.window.showInformationMessage(
          `Romy Canvas updated by ${c.updated_by} (${c.path || c.title}, rev #${c.revision}).`,
          "Apply to Active Editor"
        );
        if (pick === "Apply to Active Editor") {
          await vscode.commands.executeCommand("romyCode.pullFromCanvas");
        }
      }
    } catch (_) {}
  }, 4000);
  context.subscriptions.push({ dispose: () => clearInterval(poll) });
}

function deactivate() {}

module.exports = { activate, deactivate };
