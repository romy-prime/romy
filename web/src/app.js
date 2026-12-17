// @ts-check

import { RomyCoreClient } from "./api.js";
import { initCoderWorkspace, onCoderViewShown } from "./coder.js";
import { renderMarkdown } from "./markdown.js";
import {
  connectivityVariant,
  declaredVariant,
  el,
  escapeHtml,
  formatBytes,
  formatTime,
  observedVariant,
  pill,
  readinessVariant,
  replaceChildren,
} from "./ui.js";

const api = new RomyCoreClient("/api/v1");

/**
 * @typedef {object} StudioImage
 * @property {string} filename
 * @property {string} mime_type
 * @property {string} data_base64
 * @property {number} [width]
 * @property {number} [height]
 */

/**
 * @typedef {object} StudioEntry
 * @property {"user"|"assistant"|"error"} role
 * @property {string} content
 * @property {string} [meta]
 * @property {StudioImage[]} [images]
 * @property {any[]} [recalled]
 * @property {string} [workStatus]
 * @property {string} [workDetail]
 * @property {string} [agentJobId]
 * @property {any[]} [approvals]
 * @property {any[]} [toolEvents]
 */

const state = {
  /** @type {"studio"|"kb"|"dub"|"connections"|"connectors"|"models"|"memory"|"router"|"system"} */
  view: "studio",
  /** @type {import("./types.js").ConnectorTypeProfile[]} */
  connectorTypes: [],
  /** @type {import("./types.js").ConnectorInstanceSummary[]} */
  connectors: [],
  /** @type {string} */
  selectedConnectorId: "",
  /** @type {import("./types.js").ConnectorCapabilitiesResponse | null} */
  selectedCapabilities: null,
  /** @type {any[]} */
  pipelines: [],
  /** @type {string} */
  selectedPipelineId: "auto",
  /** @type {string} */
  selectedTargetKey: "auto",
  /** @type {boolean} */
  sidebarCollapsed: false,
  /** @type {boolean} */
  expertMode: false,
  /** @type {import("./types.js").ModelCatalogueSnapshot | null} */
  catalogue: null,
  /** @type {string} */
  catalogueSummary: "",
  /** @type {string} */
  modelsFilter: "",
  /** @type {StudioEntry[]} */
  studioTranscript: [],
  /** @type {import("./types.js").ChatMessage[]} */
  chatHistory: [],
  /** @type {boolean} */
  studioBusy: false,
  /** @type {AbortController | null} */
  studioAbort: null,
  /** @type {string} */
  studioAgentJobId: "",
  /** @type {any} */
  hardware: null,
  /** @type {any} */
  runtime: null,
  /** @type {any[]} */
  jobs: [],
  /** @type {any[]} */
  sessions: [],
  /** @type {string} */
  activeSessionId: "",
  /** @type {any} */
  memoryStatus: null,
  /** @type {any[]} */
  memoryRecords: [],
  /** @type {any[]} */
  memoryQueue: [],
  /** @type {any[]} */
  kbDocs: [],
  /** @type {any[]} */
  kbCollections: [],
  /** @type {string} */
  selectedKBCollection: "",
  /** @type {"auto"|"on"|"off"} */
  webMode: "auto",
  /** @type {any} */
  webBridge: null,
  /** @type {string} */
  memorySearch: "",
  /** @type {string} */
  memoryTier: "all",
  /** @type {string} */
  sessionsFilter: "",
  /** @type {string} */
  kbActiveTopic: "",
  /** @type {"browse"|"gallery"|"web"|"research"|"add"} */
  kbSubTab: "browse",
  /** @type {string} */
  kbDocsFilter: "",
  /** @type {any[]} */
  kbAssets: [],
  /** @type {string} */
  kbGalleryCategory: "all",
  /** @type {string} */
  kbGallerySearch: "",
  /** @type {{ open: boolean, loading: boolean, doc: any, asset: any, activeVersion: number, compareVersion: number|null, showRaw: boolean, showPDFEmbed: boolean, showSTL3D: boolean }} */
  kbDocModal: {
    open: false,
    loading: false,
    doc: null,
    asset: null,
    activeVersion: 0,
    compareVersion: null,
    showRaw: false,
    showPDFEmbed: false,
    showSTL3D: false,
  },
  /** @type {string} */
  kbSearchQuery: "",
  /** @type {any[]} */
  kbSearchHits: [],
  /** @type {any[]} */
  credentials: [],
  /** @type {any} */
  wireguard: null,
  /** @type {{ filename: string, raw_config: string }[]} */
  wgQueuedFiles: [],
  /** @type {any[]} */
  webCrawlJobs: [],
  /** @type {any} */
  webPreview: null,
  /** @type {any} */
  intakeCaps: null,
  /** @type {File[]} */
  intakeQueuedFiles: [],
  /** @type {any[]} */
  visionJobs: [],
};

/** @type {number | undefined} */
let webCrawlPollTimer;
/** @type {number | undefined} */
let visionJobsPollTimer;

/** @param {string} id @returns {HTMLElement} */
function byId(id) {
  const node = document.getElementById(id);
  if (!node) throw new Error(`Missing required element #${id}`);
  return node;
}

/** @type {number | undefined} */
let toastTimer;

/**
 * @param {string} message
 * @param {"ok"|"err"|"info"} [kind]
 */
function showToast(message, kind = "info") {
  const bar = byId("toast-bar");
  bar.textContent = message;
  bar.className = `toast-bar ${kind === "info" ? "" : kind}`;
  if (toastTimer) window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    bar.classList.add("hidden");
  }, 5000);
}

/**
 * @param {"studio"|"kb"|"dub"|"restore"|"videogen"|"connections"|"connectors"|"models"|"memory"|"router"|"system"} nextView
 */
function setView(nextView) {
  state.view = nextView;
  document.querySelectorAll(".nav-btn").forEach((btn) => {
    const v = btn.getAttribute("data-view");
    btn.classList.toggle("active", v === nextView);
  });
  document.querySelectorAll(".ws-tab").forEach((btn) => {
    const v = btn.getAttribute("data-view");
    const isActive = v === nextView;
    btn.classList.toggle("active", isActive);
    btn.setAttribute("aria-selected", isActive ? "true" : "false");
  });
  document.querySelectorAll(".view").forEach((section) => {
    section.classList.toggle("active", section.id === `view-${nextView}`);
  });
  if (nextView === "system") {
    void loadSystemData();
  }
  if (nextView === "memory") {
    void loadMemoryData();
  }
  if (nextView === "kb") {
    void loadKBControlCenterData();
  }
  if (nextView === "connections") {
    void loadConnectionsData();
  }
  if (nextView === "dub") {
    void loadSpeechDubStatus();
  }
  if (nextView === "restore") {
    void loadVideoRestoreView();
  }
  if (nextView === "videogen") {
    void loadVideoGenView();
  }
  if (nextView === "coder") {
    void onCoderViewShown();
  }
}

async function loadCoreHealth() {
  const pillEl = byId("core-status-pill");
  const verEl = byId("core-api-version");
  const metaEl = byId("core-status-meta");
  try {
    const res = await api.health();
    pillEl.textContent = "online";
    pillEl.className = "pill pill-ok";
    verEl.textContent = `API v${res.api_version}`;
    metaEl.textContent = `${res.service} · checked ${formatTime(res.time)}`;
  } catch (err) {
    pillEl.textContent = "offline";
    pillEl.className = "pill pill-err";
    metaEl.textContent = err instanceof Error ? err.message : "Core unreachable";
  }
}

async function loadAvailability() {
  const [typesRes, connectorsRes] = await Promise.all([
    api.connectorTypes(),
    api.connectors(),
  ]);
  state.connectorTypes = typesRes.connector_types || [];
  state.connectors = connectorsRes.connectors || [];
  byId("nav-connectors-count").textContent = String(state.connectors.length);

  if (
    !state.selectedConnectorId ||
    !state.connectors.some((c) => c.id === state.selectedConnectorId)
  ) {
    state.selectedConnectorId = state.connectors[0]?.id || "";
  }

  renderAvailabilityView();

  if (state.selectedConnectorId) {
    await loadCapabilities(state.selectedConnectorId);
  } else {
    state.selectedCapabilities = null;
    renderCapabilitiesPanel();
  }
}

/** @param {string} connectorId */
async function loadCapabilities(connectorId) {
  try {
    state.selectedCapabilities = await api.connectorCapabilities(connectorId);
  } catch (err) {
    state.selectedCapabilities = null;
    showToast(err instanceof Error ? err.message : "Failed to load capabilities", "err");
  }
  renderCapabilitiesPanel();
}

async function loadCatalogueAndPipelines() {
  try {
    const [catRes, pipeRes] = await Promise.all([
      api.modelCatalogue(),
      api.pipelines(),
    ]);
    state.catalogue = catRes.catalogue;
    state.catalogueSummary = catRes.summary || "";
    const count = catRes.catalogue?.entries?.length || 0;
    byId("nav-models-count").textContent = String(count);

    state.pipelines = pipeRes.pipelines || [];
    if (
      state.selectedPipelineId !== "auto" &&
      state.pipelines.length > 0 &&
      !state.pipelines.some((p) => p.pipeline?.id === state.selectedPipelineId)
    ) {
      state.selectedPipelineId = "auto";
    }
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load catalogue/pipelines", "err");
  }
  renderModelsView();
  renderStudioPipelines();
}

async function loadSystemData() {
  try {
    const [hw, rt] = await Promise.all([
      api.hardware(),
      api.runtime(),
      loadUnifiedJobs(true),
    ]);
    state.hardware = hw.hardware;
    state.runtime = rt.runtime;
    renderSystemView();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load activity data", "err");
  }
}

async function loadSessions() {
  try {
    const res = await api.listSessions();
    state.sessions = res.sessions || [];
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load saved sessions", "err");
  }
  renderSessionsList();
}

function renderSessionsList() {
  const listEl = byId("studio-sessions-list");
  const countEl = byId("studio-sessions-count");
  const filter = state.sessionsFilter.trim().toLowerCase();
  const visible = filter
    ? state.sessions.filter((s) =>
        `${s.title || ""} ${s.pipeline_id || ""}`.toLowerCase().includes(filter)
      )
    : state.sessions;
  countEl.textContent = filter
    ? `${visible.length}/${state.sessions.length}`
    : String(state.sessions.length);

  if (visible.length === 0) {
    replaceChildren(
      listEl,
      el("div", { className: "muted small" }, filter ? "No matching conversations." : "No saved sessions yet.")
    );
    return;
  }

  const nodes = visible.map((s) => {
    const active = s.id === state.activeSessionId;
    const renameBtn = el("button", { type: "button", className: "session-icon-btn", title: "Rename session" }, "✎");
    renameBtn.addEventListener("click", async (e) => {
      e.stopPropagation();
      const next = window.prompt("Rename session:", s.title || "");
      if (next === null || !next.trim()) return;
      try {
        await api.updateSession(s.id, { title: next.trim() });
        await loadSessions();
        showToast("Session renamed.", "ok");
      } catch (err) {
        showToast(err instanceof Error ? err.message : "Failed to rename session", "err");
      }
    });

    const delBtn = el("button", { type: "button", className: "session-icon-btn", title: "Delete session" }, "×");
    delBtn.addEventListener("click", async (e) => {
      e.stopPropagation();
      if (!window.confirm(`Delete saved session "${s.title}"?`)) return;
      try {
        await api.deleteSession(s.id);
        if (state.activeSessionId === s.id) {
          state.activeSessionId = "";
          state.studioTranscript = [];
          state.chatHistory = [];
          renderStudioTranscript();
        }
        await loadSessions();
        showToast("Session deleted.", "ok");
      } catch (err) {
        showToast(err instanceof Error ? err.message : "Failed to delete session", "err");
      }
    });

    const row = el(
      "div",
      { className: `session-item${active ? " active" : ""}` },
      el(
        "div",
        { className: "session-item-main" },
        el("div", { className: "session-item-title" }, s.title || "Untitled Session"),
        el("div", { className: "session-item-meta" }, `${s.pipeline_id || "chat"} · ${s.message_count || 0} msg`)
      ),
      el("div", { className: "session-item-actions" }, renameBtn, delBtn)
    );
    row.addEventListener("click", () => {
      void openSession(s.id);
    });
    return row;
  });

  replaceChildren(listEl, ...nodes);
}

/** @param {string} id */
async function openSession(id) {
  if (state.studioBusy) return;
  try {
    const res = await api.getSession(id);
    const sess = res.session;
    state.activeSessionId = sess.id;
    byId("studio-chat-title").textContent = sess.title || "Romy";
    if (sess.pipeline_id === "auto" || (sess.pipeline_id && state.pipelines.some((p) => p.pipeline?.id === sess.pipeline_id))) {
      state.selectedPipelineId = sess.pipeline_id;
    }
    const sysEl = /** @type {HTMLTextAreaElement} */ (byId("studio-system"));
    sysEl.value = sess.system_prompt || "";
    state.studioTranscript = (sess.messages || []).map((/** @type {any} */ m) => ({
      role: m.role,
      content: m.content,
      meta: m.meta || "",
    }));
    state.chatHistory = (sess.messages || [])
      .filter((/** @type {any} */ m) => m.role === "user" || m.role === "assistant")
      .map((/** @type {any} */ m) => ({ role: m.role, content: m.content }));
    setView("studio");
    renderStudioPipelines();
    renderStudioTranscript();
    renderSessionsList();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load session", "err");
  }
}

function startNewSession() {
  if (state.studioAbort) {
    state.studioAbort.abort();
  }
  state.activeSessionId = "";
  state.studioTranscript = [];
  state.chatHistory = [];
  byId("studio-chat-title").textContent = "Romy";
  setView("studio");
  renderStudioTranscript();
  renderSessionsList();
}

/**
 * Persist a completed user + assistant turn to Core's SQLite session store.
 * @param {string} userContent
 * @param {string} userMeta
 * @param {string} assistantContent
 * @param {string} assistantMeta
 * @param {string} backendId
 * @param {string} model
 */
async function persistSessionTurn(userContent, userMeta, assistantContent, assistantMeta, backendId, model) {
  try {
    if (!state.activeSessionId) {
      const sysOverride = /** @type {HTMLTextAreaElement} */ (byId("studio-system")).value.trim();
      const created = await api.createSession({
        pipeline_id: state.selectedPipelineId,
        backend_id: backendId || "",
        model: model || "",
        system_prompt: sysOverride,
      });
      state.activeSessionId = created.session.id;
    }
    await api.appendSessionMessages(state.activeSessionId, [
      { role: "user", content: userContent, meta: userMeta },
      { role: "assistant", content: assistantContent, meta: assistantMeta },
    ]);
    await loadSessions();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to save session turn", "err");
  }
}

async function refreshAll() {
  await loadCoreHealth();
  await Promise.all([
    loadAvailability(),
    loadCatalogueAndPipelines(),
    loadSessions(),
    loadKnowledgeCollectionsForStudio(),
    loadWebCrawlJobsQuiet(),
    loadConnectionsQuiet(),
    loadUnifiedJobs(true).catch(() => {}),
  ]);
  if (state.view === "system") {
    await loadSystemData();
  }
  if (state.view === "memory") {
    await loadMemoryData();
  }
  if (state.view === "kb") {
    await loadKBControlCenterData();
  }
  if (state.view === "connections") {
    await loadConnectionsData();
  }
}

/* ==================== STUDIO & PIPELINES VIEW ==================== */

/** @returns {any | null} */
function currentPipelineEval() {
  return state.pipelines.find((p) => p.pipeline?.id === state.selectedPipelineId) || null;
}

function renderStudioPipelines() {
  const strip = byId("studio-pipeline-strip");
  const select = /** @type {HTMLSelectElement} */ (byId("studio-pipeline-select"));

  replaceChildren(strip);
  replaceChildren(select);

  const anyReady = state.pipelines.some((p) => p.available);
  strip.appendChild(
    el(
      "button",
      {
        type: "button",
        className: `pipeline-chip${state.selectedPipelineId === "auto" ? " active" : ""}`,
        onClick: () => {
          state.selectedPipelineId = "auto";
          state.selectedTargetKey = "auto";
          renderStudioPipelines();
        },
      },
      el(
        "div",
        { className: "status-row" },
        el("span", { className: "pipeline-chip-title" }, "Auto (Coach)"),
        pill(anyReady ? "smart" : "setup", anyReady ? "ok" : "warn")
      ),
      el("div", { className: "pipeline-chip-sub" }, "Picks chat, code, or image tool automatically")
    )
  );
  select.appendChild(
    el("option", { value: "auto" }, "Auto — Coach selects the right pipe & tool")
  );

  for (const evalItem of state.pipelines) {
    const p = evalItem.pipeline;
    const active = p.id === state.selectedPipelineId;
    const statusText = evalItem.available
      ? evalItem.recommended
        ? `${evalItem.recommended.display_label || evalItem.recommended.backend_id} · ${evalItem.recommended.model}`
        : "ready"
      : "unavailable";

    strip.appendChild(
      el(
        "button",
        {
          type: "button",
          className: `pipeline-chip${active ? " active" : ""}${evalItem.available ? "" : " unavailable"}`,
          onClick: () => {
            state.selectedPipelineId = p.id;
            state.selectedTargetKey = "auto";
            renderStudioPipelines();
          },
        },
        el(
          "div",
          { className: "status-row" },
          el("span", { className: "pipeline-chip-title" }, p.name),
          pill(evalItem.available ? "ready" : "off", evalItem.available ? "ok" : "unknown")
        ),
        el("div", { className: "pipeline-chip-sub" }, statusText)
      )
    );

    select.appendChild(
      el("option", { value: p.id }, `${p.name} (${evalItem.available ? "available" : "unavailable"})`)
    );
  }

  select.value = state.selectedPipelineId;
  renderStudioPipelineDetails();
}

function renderStudioPipelineDetails() {
  const badgeText = byId("studio-auto-badge-text");
  const descEl = byId("studio-pipeline-desc");
  const targetSelect = /** @type {HTMLSelectElement} */ (byId("studio-target"));
  const targetHint = byId("studio-target-hint");
  const systemField = byId("studio-system-field");
  const metaEl = byId("studio-pipeline-meta");
  const unsuitableWrap = byId("studio-unsuitable-wrap");
  const sendBtn = /** @type {HTMLButtonElement} */ (byId("studio-send-btn"));
  const runMeta = byId("studio-run-meta");

  if (state.selectedPipelineId === "auto") {
    const readyPipes = state.pipelines.filter((p) => p.available);
    const hasImage = readyPipes.some((p) => p.pipeline?.id === "media.image.generate");
    badgeText.textContent = hasImage ? "Auto · Coach (Chat + Code + Image)" : "Auto · Coach";
    descEl.textContent = "Romy's Coach inspects each request and automatically routes it to the right pipeline and idle compute pipe.";
    systemField.classList.remove("hidden");
    byId("studio-text-params").classList.remove("hidden");
    byId("studio-image-params").classList.add("hidden");
    /** @type {HTMLTextAreaElement} */ (byId("studio-input")).placeholder =
      "Message Romy — ask anything, write code, or describe an image to create… (Enter to send, Shift+Enter for new line)";
    replaceChildren(targetSelect, el("option", { value: "auto" }, "Automatic (Coach chooses best idle pipe & model)"));
    targetSelect.disabled = true;
    targetHint.textContent = readyPipes.length > 0
      ? `Coach has ${readyPipes.length} active pipeline(s) ready.`
      : "No compute pipes are running yet — run Setup Wizard in Romy Manager.";
    sendBtn.disabled = state.studioBusy || readyPipes.length === 0;
    runMeta.textContent = readyPipes.length > 0
      ? "Coach automatically selects the right pipe & tool"
      : "Run Setup Wizard in Romy Manager to start your compute pipes";
    replaceChildren(
      metaEl,
      pill("coach-auto", "ok"),
      pill(`${readyPipes.length} ready`, readyPipes.length > 0 ? "info" : "warn")
    );
    unsuitableWrap.classList.add("hidden");
    return;
  }

  const evalItem = currentPipelineEval();
  if (!evalItem) {
    descEl.textContent = "Loading pipelines from Core...";
    replaceChildren(targetSelect, el("option", { value: "auto" }, "Auto"));
    return;
  }

  const p = evalItem.pipeline;
  badgeText.textContent = `Manual · ${p.name}`;
  const isImage = p.modality === "image";
  descEl.textContent = p.description || "";
  systemField.classList.toggle("hidden", p.required_operation !== "inference.chat");
  byId("studio-text-params").classList.toggle("hidden", isImage);
  byId("studio-image-params").classList.toggle("hidden", !isImage);
  /** @type {HTMLTextAreaElement} */ (byId("studio-input")).placeholder = isImage
    ? "Describe the image to generate… (Enter to send)"
    : "Message Romy… (Enter to send, Shift+Enter for new line)";

  const suitable = (evalItem.candidates || []).filter((/** @type {any} */ c) => c.suitable);
  const unsuitable = (evalItem.candidates || []).filter((/** @type {any} */ c) => !c.suitable);

  replaceChildren(targetSelect);
  if (evalItem.available && evalItem.recommended) {
    const rec = evalItem.recommended;
    targetSelect.disabled = false;
    targetSelect.appendChild(
      el("option", { value: "auto" }, `Auto → ${rec.display_label || rec.backend_id} · ${rec.model}`)
    );
    for (const c of suitable) {
      const key = `${c.backend_id}::${c.model}`;
      const label = c.display_label || `${c.backend_id} (${c.provider})`;
      targetSelect.appendChild(
        el("option", { value: key }, `${label} · ${c.model}`)
      );
    }
    const validKey =
      state.selectedTargetKey === "auto" ||
      suitable.some((/** @type {any} */ c) => `${c.backend_id}::${c.model}` === state.selectedTargetKey);
    targetSelect.value = validKey ? state.selectedTargetKey : "auto";
    state.selectedTargetKey = targetSelect.value;

    targetHint.textContent =
      state.selectedTargetKey === "auto"
        ? `Auto-selected: ${rec.reason}`
        : "Manual override selected.";
    sendBtn.disabled = state.studioBusy;
    runMeta.textContent = `Pipeline: ${p.name} (${p.required_operation})`;
  } else {
    targetSelect.disabled = true;
    targetSelect.appendChild(el("option", { value: "auto" }, "Unavailable"));
    targetHint.textContent = evalItem.unavailable_reason || "Pipeline is currently unavailable.";
    sendBtn.disabled = true;
    runMeta.textContent = evalItem.unavailable_reason || "Unavailable";
  }

  replaceChildren(
    metaEl,
    pill(p.required_operation, "purple"),
    pill(p.modality, "info"),
    pill(`${suitable.length} suitable`, suitable.length > 0 ? "ok" : "warn")
  );

  if (unsuitable.length > 0) {
    unsuitableWrap.classList.remove("hidden");
    const items = unsuitable.slice(0, 5).map((/** @type {any} */ u) =>
      el(
        "div",
        null,
        el("strong", null, u.model ? `${u.backend_id} · ${u.model}: ` : `${u.backend_id}: `),
        u.reason
      )
    );
    replaceChildren(
      unsuitableWrap,
      el("div", { className: "small", style: "font-weight:600;color:var(--text);" }, `Excluded / Unsuitable (${unsuitable.length})`),
      ...items
    );
  } else {
    unsuitableWrap.classList.add("hidden");
  }
}

function renderStudioTranscript() {
  const container = byId("studio-messages");
  if (state.studioTranscript.length === 0) {
    replaceChildren(
      container,
      el(
        "div",
        { className: "empty-state" },
        el("strong", null, "Ready to run a local pipeline."),
        el(
          "p",
          null,
          "Select a pipeline above and send a prompt below. Configure backends, local discovery, and model installs in Romy-Manager."
        )
      )
    );
    return;
  }

  const nodes = state.studioTranscript.map((item) => {
    const roleLabel =
      item.role === "user" ? "You" : item.role === "assistant" ? "Romy" : "Error";
    const imageGallery =
      item.images && item.images.length > 0
        ? el(
            "div",
            { className: "msg-images" },
            ...item.images.map((img) => {
              const dataUrl = `data:${img.mime_type || "image/png"};base64,${img.data_base64}`;
              const dimText =
                img.width && img.height ? `${img.width}×${img.height}` : img.filename;
              return el(
                "div",
                { className: "msg-image-card" },
                el("img", { src: dataUrl, alt: img.filename || "Generated image" }),
                el(
                  "div",
                  { className: "msg-image-footer" },
                  el("span", null, dimText),
                  el(
                    "a",
                    {
                      href: dataUrl,
                      download: img.filename || "romy-image.png",
                      className: "btn btn-secondary btn-sm",
                    },
                    "Download"
                  )
                )
              );
            })
          )
        : null;
    const recalledEl =
      item.role === "assistant" && Array.isArray(item.recalled) && item.recalled.length > 0
        ? el(
            "details",
            { className: "recalled-box" },
            el(
              "summary",
              null,
              `✦ Recalled ${item.recalled.length} context ${item.recalled.length === 1 ? "item" : "items"}`
            ),
            el(
              "div",
              { className: "recalled-list" },
              ...item.recalled.map((/** @type {any} */ h) =>
                el(
                  "div",
                  { className: "recalled-item" },
                  h.webp_url
                    ? el("img", { className: "recalled-thumb", src: h.webp_url, alt: h.title || "Visual memory" })
                    : null,
                  el(
                    "div",
                    null,
                    el("div", null, el("strong", null, h.title || "Memory"), " ", pill(h.source_layer || "warm", "info")),
                    el("div", { className: "muted small" }, h.excerpt || ""),
                    h.citation ? el("div", { className: "muted small" }, h.citation) : null
                  )
                )
              )
            )
          )
        : null;
    const bodyEl =
      item.role === "assistant"
        ? renderMarkdown(item.content)
        : el("div", { className: "msg-plain" }, item.content);
    const workStatusLabels = {
      not_performed: ["NO WORK PERFORMED", "err"],
      response_only: ["RESPONSE ONLY — TASK NOT EXECUTED", "err"],
      in_progress: ["WORK IN PROGRESS", "info"],
      partial: ["PARTIAL — NOT VERIFIED", "warn"],
      verified: ["TASK EXECUTION VERIFIED", "ok"],
      verified_with_warnings: ["VERIFIED — WITH WARNINGS", "warn"],
    };
    const workStatus = item.role === "assistant" && item.workStatus
      ? (workStatusLabels[item.workStatus] || ["WORK STATUS UNKNOWN", "unknown"])
      : null;
    const workStatusEl = workStatus
      ? el("span", {
          className: `work-status-tag work-status-${item.workStatus}`,
          title: item.workDetail || "Server-reported execution state",
          role: "status",
        }, workStatus[0])
      : null;
    const approvalsEl =
      item.role === "assistant" && Array.isArray(item.approvals) && item.approvals.length > 0
        ? el(
            "div",
            { className: "msg-approval-notice" },
            el("strong", null, `Approval required (${item.approvals.length})`),
            el("span", null, "Risky operations are paused and have not executed."),
            el("button", {
              type: "button",
              className: "btn btn-secondary btn-sm",
              onClick: () => setView("coder"),
            }, "Review in Coder")
          )
        : null;
    const toolEventsEl =
      item.role === "assistant" && Array.isArray(item.toolEvents) && item.toolEvents.length > 0
        ? el(
            "details",
            { className: "msg-tool-record" },
            el("summary", null, `Execution record · ${item.toolEvents.length} tool event(s)`),
            el(
              "div",
              { className: "msg-tool-record-list" },
              ...item.toolEvents.map((event) =>
                el(
                  "div",
                  { className: "msg-tool-record-item" },
                  el("span", {
                    className: `msg-tool-result ${event.ok ? "msg-tool-result-ok" : "msg-tool-result-failed"}`,
                  }, event.ok ? "OK" : "FAILED"),
                  el("strong", null, event.tool || "tool"),
                  event.args ? el("code", null, event.args) : null,
                  el("span", null, event.summary || "")
                )
              )
            )
          )
        : null;
    return el(
      "div",
      { className: `msg msg-${item.role}` },
      el(
        "div",
        { className: "msg-meta" },
        el("strong", null, roleLabel),
        el("span", null, item.meta || ""),
        workStatusEl
      ),
      workStatus && item.workDetail
        ? el("div", { className: "work-status-detail" }, item.workDetail)
        : null,
      approvalsEl,
      toolEventsEl,
      bodyEl,
      imageGallery,
      recalledEl
    );
  });
  replaceChildren(container, ...nodes);
  container.scrollTop = container.scrollHeight;
}

/**
 * Wait for a durable Core agent job to reach a terminal state.
 * Polling observes persisted job state; it does not infer completion from elapsed time.
 * @param {string} jobId
 * @param {AbortSignal} signal
 * @param {(job: any) => void} [onUpdate]
 * @returns {Promise<any>}
 */
async function waitForAgentJob(jobId, signal, onUpdate) {
  while (true) {
    if (signal.aborted) throw new DOMException("Agent job polling stopped.", "AbortError");
    const response = await api.getJob(jobId);
    if (signal.aborted) throw new DOMException("Agent job polling stopped.", "AbortError");
    const job = response?.job;
    if (!job) throw new Error("Core returned no persisted agent job record.");
    if (typeof onUpdate === "function") onUpdate(job);
    const status = String(job.status || "").toLowerCase();
    if (["succeeded", "failed", "cancelled"].includes(status)) return job;
    await new Promise((resolve, reject) => {
      const timer = window.setTimeout(done, 1000);
      function done() {
        signal.removeEventListener("abort", aborted);
        resolve();
      }
      function aborted() {
        window.clearTimeout(timer);
        signal.removeEventListener("abort", aborted);
        reject(new DOMException("Agent job polling stopped.", "AbortError"));
      }
      signal.addEventListener("abort", aborted, { once: true });
      if (signal.aborted) aborted();
    });
  }
}

/** @param {SubmitEvent} event */
async function handleStudioSubmit(event) {
  event.preventDefault();
  if (state.studioBusy) return;

  const isAutoMode = state.selectedPipelineId === "auto";
  const evalItem = isAutoMode ? null : currentPipelineEval();
  if (!isAutoMode && (!evalItem || !evalItem.available)) {
    showToast(evalItem?.unavailable_reason || "Selected pipeline is unavailable.", "err");
    return;
  }

  const inputEl = /** @type {HTMLTextAreaElement} */ (byId("studio-input"));
  const prompt = inputEl.value.trim();
  if (!prompt) return;

  const tempRaw = /** @type {HTMLInputElement} */ (byId("studio-temp")).value.trim();
  const topPRaw = /** @type {HTMLInputElement} */ (byId("studio-top-p")).value.trim();
  const maxTokensRaw = /** @type {HTMLInputElement} */ (byId("studio-max-tokens")).value.trim();
  const systemOverride = /** @type {HTMLTextAreaElement} */ (byId("studio-system")).value.trim();

  /** @type {Record<string, any>} */
  const payload = {
    pipeline_id: isAutoMode ? "auto" : state.selectedPipelineId,
    prompt,
    session_id: state.activeSessionId || undefined,
    knowledge_collection: state.selectedKBCollection || undefined,
    web_mode: state.webMode || "auto",
  };
  if (isAutoMode || evalItem?.pipeline?.required_operation === "inference.chat") {
    payload.messages = state.chatHistory;
    if (systemOverride) payload.system = systemOverride;
  }
  if (!isAutoMode && state.selectedTargetKey !== "auto") {
    const [backendId, ...modelParts] = state.selectedTargetKey.split("::");
    payload.backend_id = backendId;
    payload.model = modelParts.join("::");
  }
  if (!isAutoMode && evalItem?.pipeline?.modality === "image") {
    const negPrompt = /** @type {HTMLTextAreaElement} */ (byId("studio-neg-prompt")).value.trim();
    const widthRaw = /** @type {HTMLInputElement} */ (byId("studio-img-width")).value.trim();
    const heightRaw = /** @type {HTMLInputElement} */ (byId("studio-img-height")).value.trim();
    const stepsRaw = /** @type {HTMLInputElement} */ (byId("studio-img-steps")).value.trim();
    const cfgRaw = /** @type {HTMLInputElement} */ (byId("studio-img-cfg")).value.trim();
    const seedRaw = /** @type {HTMLInputElement} */ (byId("studio-img-seed")).value.trim();
    if (negPrompt) payload.negative_prompt = negPrompt;
    if (widthRaw !== "") payload.width = Number.parseInt(widthRaw, 10);
    if (heightRaw !== "") payload.height = Number.parseInt(heightRaw, 10);
    if (stepsRaw !== "") payload.steps = Number.parseInt(stepsRaw, 10);
    if (cfgRaw !== "") payload.cfg_scale = Number(cfgRaw);
    if (seedRaw !== "") payload.seed = Number.parseInt(seedRaw, 10);
  } else {
    if (tempRaw !== "") payload.temperature = Number(tempRaw);
    if (topPRaw !== "") payload.top_p = Number(topPRaw);
    if (maxTokensRaw !== "") payload.max_tokens = Number.parseInt(maxTokensRaw, 10);
  }

  state.studioBusy = true;
  const controller = new AbortController();
  state.studioAbort = controller;
  state.studioAgentJobId = "";

  const sendBtn = /** @type {HTMLButtonElement} */ (byId("studio-send-btn"));
  const stopBtn = /** @type {HTMLButtonElement} */ (byId("studio-stop-btn"));
  const runMeta = byId("studio-run-meta");
  sendBtn.disabled = true;
  sendBtn.textContent = "Working…";
  stopBtn.classList.remove("hidden");
  runMeta.textContent = isAutoMode ? "Coach is choosing the best pipe & tool…" : `Running ${evalItem?.pipeline?.name || "pipeline"}…`;

  const userMeta = isAutoMode ? "" : `${evalItem?.pipeline?.name || "Manual"}`;
  state.studioTranscript.push({
    role: "user",
    content: prompt,
    meta: userMeta,
  });
  /** @type {StudioEntry} */
  const assistantEntry = {
    role: "assistant",
    content: "",
    meta: "Selecting managed connector...",
  };
  state.studioTranscript.push(assistantEntry);
  inputEl.value = "";
  renderStudioTranscript();

  const container = byId("studio-messages");
  const lastMsg = container.lastElementChild;
  const liveMetaNode = lastMsg ? lastMsg.querySelector(".msg-meta span") : null;
  let liveBodyNode = lastMsg ? lastMsg.querySelector(".md-body") || lastMsg.lastElementChild : null;

  const started = performance.now();
  /** @type {any} */
  let selected = null;
  /** @type {any} */
  let finalEvent = null;
  let accumulated = "";
  let lastMdRenderAt = 0;
  /** @type {number | null} */
  let mdRenderTimer = null;

  const renderLiveMarkdown = () => {
    if (!liveBodyNode || !liveBodyNode.parentNode) return;
    const nextNode = renderMarkdown(accumulated);
    liveBodyNode.replaceWith(nextNode);
    liveBodyNode = nextNode;
    lastMdRenderAt = performance.now();
    container.scrollTop = container.scrollHeight;
  };

  const scheduleLiveMarkdown = () => {
    const now = performance.now();
    if (now - lastMdRenderAt >= 140) {
      if (mdRenderTimer !== null) {
        window.clearTimeout(mdRenderTimer);
        mdRenderTimer = null;
      }
      renderLiveMarkdown();
    } else if (mdRenderTimer === null) {
      mdRenderTimer = window.setTimeout(() => {
        mdRenderTimer = null;
        renderLiveMarkdown();
      }, 140);
    }
  };

  try {
    if (isAutoMode) {
      // Give Core the same durable session ID that Romy-Face persists against,
      // so Think/Know recall and the visible conversation stay connected.
      if (!state.activeSessionId) {
        const created = await api.createSession({
          pipeline_id: state.selectedPipelineId,
          backend_id: "",
          model: "",
          system_prompt: systemOverride,
        });
        state.activeSessionId = created.session.id;
      }
      const accepted = await api.startAgentRun({
        goal: prompt,
        session_id: state.activeSessionId || undefined,
        messages: state.chatHistory,
        system: systemOverride || undefined,
        temperature: payload.temperature,
        top_p: payload.top_p,
        max_tokens: payload.max_tokens,
      });
      const jobId = String(accepted?.job?.id || "");
      if (!jobId) throw new Error("Core accepted no durable agent job ID.");
      state.studioAgentJobId = jobId;
      assistantEntry.agentJobId = jobId;
      assistantEntry.meta = `Agent job ${jobId} · queued`;
      assistantEntry.content = "";
      assistantEntry.workStatus = "in_progress";
      assistantEntry.workDetail = "Core accepted the request. The result will not be called complete until the persisted agent job reports its execution evidence.";
      renderStudioTranscript();
      const agentMessageNode = container.lastElementChild;
      const agentMetaNode = agentMessageNode ? agentMessageNode.querySelector(".msg-meta span") : null;
      const agentDetailNode = agentMessageNode ? agentMessageNode.querySelector(".work-status-detail") : null;
      runMeta.textContent = `Agent job ${jobId} · waiting for persisted result`;

      const job = await waitForAgentJob(jobId, controller.signal, (current) => {
        const message = String(current.message || "Agent job is running.");
        assistantEntry.meta = `Agent job ${jobId} · ${current.status || "running"}`;
        assistantEntry.workDetail = message;
        if (agentMetaNode) agentMetaNode.textContent = assistantEntry.meta;
        if (agentDetailNode) agentDetailNode.textContent = message;
        runMeta.textContent = message;
      });
      const result = job.result && typeof job.result === "object" ? job.result : {};
      assistantEntry.workStatus = String(result.work_status || (job.status === "succeeded" ? "partial" : "not_performed"));
      assistantEntry.workDetail = String(result.work_detail || job.error || job.message || "Core did not return execution evidence.");
      assistantEntry.approvals = Array.isArray(result.coder?.pending_approvals) ? result.coder.pending_approvals : [];
      assistantEntry.toolEvents = Array.isArray(result.coder?.message?.tool_events) ? result.coder.message.tool_events : [];
      assistantEntry.content = String(result.output || "");
      if (Array.isArray(result.thinking) && result.thinking.length > 0) {
        assistantEntry.recalled = result.thinking;
      } else if (Array.isArray(result.coder?.recalled_context) && result.coder.recalled_context.length > 0) {
        assistantEntry.recalled = result.coder.recalled_context;
      }
      if (!assistantEntry.content && job.error) assistantEntry.content = `The agent run did not complete: ${job.error}`;
      if (!assistantEntry.content && !job.error) assistantEntry.content = "The agent job ended without a response or verifiable task output.";

      const elapsedSec = ((performance.now() - started) / 1000).toFixed(2);
      assistantEntry.meta = `Agent job ${jobId} · ${job.status || "unknown"} · ${elapsedSec}s`;
      state.chatHistory.push({ role: "user", content: prompt });
      state.chatHistory.push({ role: "assistant", content: assistantEntry.content });
      void persistSessionTurn(
        prompt,
        userMeta,
        assistantEntry.content,
        assistantEntry.meta,
        result.pipeline?.backend_id || result.coder?.backend_id || "",
        result.pipeline?.model || result.coder?.model || ""
      );
      runMeta.textContent = assistantEntry.workStatus === "verified" || assistantEntry.workStatus === "verified_with_warnings"
        ? `Verified task execution · ${elapsedSec}s`
        : `Task not verified · ${assistantEntry.workStatus.replaceAll("_", " ")} · ${elapsedSec}s`;
      void loadUnifiedJobs(true);
      void loadAvailability();
      void loadWebCrawlJobsQuiet();
      return;
    }

    await api.executePipelineStream(
      payload,
      {
        onSelected: (sel) => {
          selected = sel;
          if (Array.isArray(sel.recalled_context) && sel.recalled_context.length > 0) {
            assistantEntry.recalled = sel.recalled_context;
          }
          const label = `${sel.selection_mode}: ${sel.backend_id} · ${sel.model} · streaming...`;
          assistantEntry.meta = label;
          if (liveMetaNode) liveMetaNode.textContent = label;
          runMeta.textContent = `Streaming from ${sel.backend_id} (${sel.model})...`;
        },
        onDelta: (ev) => {
          if (typeof ev.delta === "string" && ev.delta.length > 0) {
            accumulated += ev.delta;
            assistantEntry.content = accumulated;
            scheduleLiveMarkdown();
          }
        },
        onDone: (ev) => {
          finalEvent = ev;
          if (mdRenderTimer !== null) {
            window.clearTimeout(mdRenderTimer);
            mdRenderTimer = null;
          }
          const finalText =
            (ev?.message && typeof ev.message.content === "string" ? ev.message.content : "") ||
            (typeof ev?.text === "string" ? ev.text : "");
          if (finalText.length > accumulated.length) {
            accumulated = finalText;
            assistantEntry.content = accumulated;
          }
          renderLiveMarkdown();
          if (Array.isArray(ev?.images) && ev.images.length > 0) {
            assistantEntry.images = ev.images;
          }
        },
      },
      controller.signal
    );

    const elapsedSec = ((performance.now() - started) / 1000).toFixed(2);
    const usage = finalEvent?.usage
      ? ` · tokens ${finalEvent.usage.prompt_tokens || 0}+${finalEvent.usage.completion_tokens || 0}=${finalEvent.usage.total_tokens || 0}`
      : "";
    const backendLabel = selected
      ? (selected.selection_reason || `${selected.selection_mode}: ${selected.backend_id} · ${selected.model}`)
      : (evalItem?.pipeline?.name || "Romy");
    assistantEntry.meta = `${backendLabel} · ${elapsedSec}s${usage}`;
    assistantEntry.content = accumulated;
    const generatedImageCount = Array.isArray(finalEvent?.images) ? finalEvent.images.length : 0;
    if (selected?.operation_id === "media.generate" && generatedImageCount > 0) {
      assistantEntry.workStatus = "verified";
      assistantEntry.workDetail = `The managed media pipeline returned ${generatedImageCount} generated image artifact(s).`;
    } else {
      assistantEntry.workStatus = "response_only";
      assistantEntry.workDetail = "This direct inference pipeline generated a response. It did not report a separate task-specific action or independent verification.";
    }

    if (!selected || selected.operation_id === "inference.chat") {
      state.chatHistory.push({ role: "user", content: prompt });
      state.chatHistory.push({ role: "assistant", content: accumulated });
    }
    void persistSessionTurn(
      prompt,
      userMeta,
      accumulated,
      assistantEntry.meta,
      selected?.backend_id || "",
      selected?.model || ""
    );
    runMeta.textContent = selected
      ? `Coach routed to ${selected.model} (${selected.backend_id}) in ${elapsedSec}s`
      : `Completed in ${elapsedSec}s`;
    void loadAvailability();
    void loadWebCrawlJobsQuiet();
  } catch (err) {
    const isAbort =
      controller.signal.aborted ||
      (err instanceof Error && err.name === "AbortError");
    const elapsedSec = ((performance.now() - started) / 1000).toFixed(2);
    if (isAbort) {
      const targetPrefix = selected
        ? `${selected.selection_mode}: ${selected.backend_id} · ${selected.model} · `
        : "";
      assistantEntry.meta = `${targetPrefix}stopped · ${elapsedSec}s`;
      assistantEntry.workStatus = "partial";
      assistantEntry.workDetail = "The request was stopped before a task result could be independently verified.";
      if (!accumulated) {
        assistantEntry.content = "(stopped before first token)";
      } else if (!selected || selected.operation_id === "inference.chat") {
        state.chatHistory.push({ role: "user", content: prompt });
        state.chatHistory.push({ role: "assistant", content: accumulated });
      }
      runMeta.textContent = `Stream stopped after ${elapsedSec}s`;
    } else {
      if (!accumulated && state.studioTranscript[state.studioTranscript.length - 1] === assistantEntry) {
        state.studioTranscript.pop();
      }
      const message = err instanceof Error ? err.message : String(err);
      state.studioTranscript.push({ role: "error", content: message, meta: "Romy" });
      runMeta.textContent = "Request could not be completed";
    }
  } finally {
    if (mdRenderTimer !== null) {
      window.clearTimeout(mdRenderTimer);
      mdRenderTimer = null;
    }
    state.studioAbort = null;
    state.studioAgentJobId = "";
    state.studioBusy = false;
    stopBtn.classList.add("hidden");
    sendBtn.disabled = false;
    sendBtn.textContent = "Send";
    renderStudioTranscript();
  }
}

/* ==================== AVAILABILITY VIEW (READ-ONLY) ==================== */

function renderAvailabilityView() {
  const list = byId("connectors-list");
  if (state.connectors.length === 0) {
    replaceChildren(
      list,
      el(
        "div",
        { className: "card empty-state" },
        el("strong", null, "No connectors configured in Core."),
        el("p", null, "Open Romy-Manager → Backends to scan local services and connect your Ollama or llama.cpp endpoints.")
      )
    );
  } else {
    const cards = state.connectors.map((c) => {
      const selected = c.id === state.selectedConnectorId;
      const pills = [
        pill(c.type_id, "purple"),
        pill(c.ownership === "managed" ? "Romy-managed" : "external (unowned)", c.ownership === "managed" ? "info" : "unknown"),
        pill(c.enabled ? "enabled" : "disabled", c.enabled ? "ok" : "unknown"),
        pill(c.connectivity || "unknown", connectivityVariant(c.connectivity)),
      ];
      if (c.readiness) pills.push(pill(c.readiness, readinessVariant(c.readiness)));
      if (c.version) pills.push(pill(`v${c.version}`, "unknown"));

      return el(
        "div",
        {
          className: `connector-card${selected ? " selected" : ""}`,
          onClick: async () => {
            state.selectedConnectorId = c.id;
            renderAvailabilityView();
            await loadCapabilities(c.id);
          },
        },
        el(
          "div",
          { className: "connector-card-head" },
          el(
            "div",
            null,
            el("div", { className: "connector-card-title" }, c.display_label || c.name || c.id),
            el("div", { className: "muted small" }, c.id)
          ),
          c.checked_at ? el("span", { className: "muted small" }, formatTime(c.checked_at)) : null
        ),
        el("div", { className: "connector-pills" }, ...pills)
      );
    });
    replaceChildren(list, ...cards);
  }

  renderConnectorTypeProfiles();
}

function renderCapabilitiesPanel() {
  const title = byId("caps-panel-title");
  const sub = byId("caps-panel-sub");
  const body = byId("caps-panel-body");

  if (!state.selectedConnectorId || !state.selectedCapabilities) {
    title.textContent = "Capability Matrix";
    sub.textContent = "Select a connector above to inspect declared vs. observed capabilities.";
    replaceChildren(body, el("div", { className: "empty-state" }, "No connector selected."));
    return;
  }

  title.textContent = `Capabilities: ${state.selectedConnectorId}`;
  sub.textContent =
    state.selectedCapabilities.detail ||
    "Declared profile support kept separate from runtime observed state.";

  const rows = (state.selectedCapabilities.capabilities || []).map((cap) =>
    el(
      "tr",
      null,
      el("td", null, el("code", null, cap.operation_id)),
      el("td", null, pill(cap.declared, declaredVariant(cap.declared))),
      el("td", null, pill(cap.observed, observedVariant(cap.observed))),
      el("td", { className: "small muted" }, cap.evidence || "—"),
      el("td", { className: "small muted" }, cap.detail || (cap.checked_at ? formatTime(cap.checked_at) : "—"))
    )
  );

  replaceChildren(
    body,
    el(
      "table",
      null,
      el(
        "thead",
        null,
        el(
          "tr",
          null,
          el("th", null, "Operation"),
          el("th", null, "Declared"),
          el("th", null, "Observed"),
          el("th", null, "Evidence"),
          el("th", null, "Detail")
        )
      ),
      el("tbody", null, ...rows)
    )
  );
}

function renderConnectorTypeProfiles() {
  const body = byId("connector-types-body");
  if (state.connectorTypes.length === 0) {
    replaceChildren(body, el("div", { className: "empty-state" }, "No connector type profiles found."));
    return;
  }
  const items = state.connectorTypes.map((t) => {
    const ops = (t.operations || []).map((o) =>
      pill(`${o.id}: ${o.support}`, declaredVariant(o.support))
    );
    return el(
      "div",
      { className: "profile-item" },
      el(
        "div",
        { className: "status-row" },
        el("strong", null, `${t.name} (${t.id})`),
        pill(t.category || "other", "purple")
      ),
      el("p", { className: "muted small", style: "margin: 4px 0 8px 0;" }, t.description || ""),
      el("div", { className: "connector-pills" }, ...ops)
    );
  });
  replaceChildren(body, ...items);
}

/* ==================== MODELS VIEW ==================== */

function renderModelsView() {
  const summaryEl = byId("models-summary");
  const errEl = byId("models-errors");
  const wrap = byId("models-table-wrap");

  summaryEl.textContent = state.catalogueSummary || "Unified Model Catalogue";

  const errors = state.catalogue?.errors || [];
  if (errors.length > 0) {
    errEl.classList.remove("hidden");
    errEl.textContent =
      "Inventory warnings: " +
      errors.map((e) => `${e.backend_id} (${e.provider}): ${e.error}`).join(" · ");
  } else {
    errEl.classList.add("hidden");
    errEl.textContent = "";
  }

  const filter = state.modelsFilter.trim().toLowerCase();
  /** @type {HTMLElement[]} */
  const rows = [];

  for (const entry of state.catalogue?.entries || []) {
    for (const artifact of entry.artifacts || []) {
      const installs = artifact.installations || [];
      const searchable = [
        entry.name,
        entry.family || "",
        artifact.format || "",
        artifact.parameter_size || "",
        artifact.quantization || "",
        ...installs.map((i) => `${i.provider} ${i.backend_id} ${i.model_id}`),
      ]
        .join(" ")
        .toLowerCase();
      if (filter && !searchable.includes(filter)) continue;

      const installNodes = installs.map((inst) =>
        el(
          "div",
          { style: "display:flex;align-items:center;gap:6px;margin-bottom:4px;flex-wrap:wrap;" },
          pill(inst.provider, "purple"),
          el("code", null, `${inst.backend_id} → ${inst.model_id}`),
          el(
            "button",
            {
              type: "button",
              className: "btn btn-primary btn-sm",
              onClick: () => openInStudio(inst.backend_id, inst.model_id),
            },
            "Use in Studio"
          )
        )
      );

      rows.push(
        el(
          "tr",
          null,
          el(
            "td",
            null,
            el("strong", null, entry.name),
            entry.family ? el("div", { className: "muted small" }, entry.family) : null
          ),
          el("td", null, artifact.format || "—"),
          el(
            "td",
            { className: "small" },
            [artifact.parameter_size, artifact.quantization].filter(Boolean).join(" · ") || "—"
          ),
          el("td", { className: "small" }, formatBytes(artifact.size_bytes)),
          el("td", null, ...installNodes)
        )
      );
    }
  }

  if (rows.length === 0) {
    replaceChildren(
      wrap,
      el(
        "div",
        { className: "empty-state" },
        filter
          ? "No models match your filter."
          : "No models available yet. Configure connectors and install models in Romy-Manager, then refresh."
      )
    );
    return;
  }

  replaceChildren(
    wrap,
    el(
      "table",
      null,
      el(
        "thead",
        null,
        el(
          "tr",
          null,
          el("th", null, "Model"),
          el("th", null, "Format"),
          el("th", null, "Params / Quant"),
          el("th", null, "Size"),
          el("th", null, "Connector Installations")
        )
      ),
      el("tbody", null, ...rows)
    )
  );
}

/**
 * @param {string} backendId
 * @param {string} modelId
 */
function openInStudio(backendId, modelId) {
  setView("studio");
  const lower = modelId.toLowerCase();
  const connector = state.connectors.find((c) => c.id === backendId);
  if (connector?.type_id === "comfyui" || lower.endsWith(".safetensors") || lower.endsWith(".ckpt")) {
    state.selectedPipelineId = "media.image.generate";
  } else if (lower.includes("coder") || lower.includes("codellama") || lower.includes("starcoder")) {
    state.selectedPipelineId = "code.assist";
  } else {
    state.selectedPipelineId = "chat.general";
  }
  state.selectedTargetKey = `${backendId}::${modelId}`;
  renderStudioPipelines();
  byId("studio-input").focus();
}

/* ==================== ROUTER VIEW ==================== */

/** @param {SubmitEvent} event */
async function handleRouterSubmit(event) {
  event.preventDefault();
  const taskEl = /** @type {HTMLTextAreaElement} */ (byId("router-task"));
  const btn = /** @type {HTMLButtonElement} */ (byId("router-submit-btn"));
  const resultEl = byId("router-result");
  const task = taskEl.value.trim();
  if (!task) return;

  btn.disabled = true;
  btn.textContent = "Planning...";
  try {
    const res = await api.planRoute(task);
    const plan = res.plan;
    resultEl.classList.remove("hidden");

    const stepsList = (plan.steps || []).map((s, idx) =>
      el(
        "div",
        { className: "profile-item" },
        el("strong", null, `${idx + 1}. ${s.capability_id}`),
        el("div", { className: "muted small" }, `Backend: ${s.backend_id} · Model: ${s.model}`)
      )
    );

    replaceChildren(
      resultEl,
      el(
        "div",
        { className: "card-header" },
        el("h3", null, plan.summary || "Proposed Pipeline"),
        el(
          "div",
          { className: "connector-pills" },
          pill(plan.feasible ? "feasible" : "not feasible", plan.feasible ? "ok" : "warn"),
          pill("execution_started: false", "info"),
          pill(`confidence ${(plan.confidence * 100).toFixed(0)}%`, "unknown")
        )
      ),
      el(
        "div",
        { className: "kv-list", style: "margin-bottom:12px;" },
        el("div", { className: "kv-key" }, "Dispatcher"),
        el("div", null, `${plan.dispatcher_backend_id} / ${plan.dispatcher_model}`),
        el("div", { className: "kv-key" }, "Intent"),
        el("div", null, plan.intent || "—"),
        el("div", { className: "kv-key" }, "Clarification"),
        el("div", null, plan.clarification || "—")
      ),
      stepsList.length > 0
        ? el("div", null, el("h4", { style: "margin:0 0 8px 0;" }, "Validated Steps"), ...stepsList)
        : el("p", { className: "muted" }, "No executable steps proposed."),
      plan.missing_integrations && plan.missing_integrations.length > 0
        ? el(
            "div",
            { className: "banner-warn", style: "margin-top:12px;" },
            "Missing integrations: " + plan.missing_integrations.join(", ")
          )
        : null,
      plan.validation_errors && plan.validation_errors.length > 0
        ? el(
            "div",
            { className: "banner-warn", style: "margin-top:8px;" },
            "Validation notes: " + plan.validation_errors.join(" · ")
          )
        : null
    );
  } catch (err) {
    resultEl.classList.remove("hidden");
    replaceChildren(
      resultEl,
      el("div", { className: "msg msg-error" }, err instanceof Error ? err.message : String(err))
    );
  } finally {
    btn.disabled = false;
    btn.textContent = "Propose Pipeline";
  }
}

/* ==================== ACTIVITY VIEW (READ-ONLY) ==================== */

function renderSystemView() {
  const hw = state.hardware;
  const hwHost = byId("hardware-host");
  const hwBody = byId("hardware-body");

  if (!hw) {
    replaceChildren(hwBody, el("div", { className: "empty-state" }, "Loading hardware inventory..."));
  } else {
    hwHost.textContent = `${hw.hostname || "localhost"} · ${hw.os || ""}/${hw.arch || ""}`;
    const gpus = (hw.gpus || []).map((/** @type {any} */ g) =>
      el(
        "div",
        { className: "profile-item" },
        el("strong", null, g.name || g.vendor || "GPU"),
        el(
          "div",
          { className: "muted small" },
          [g.vendor, g.driver, g.render_node, g.vram_bytes ? formatBytes(g.vram_bytes) : ""]
            .filter(Boolean)
            .join(" · ")
        )
      )
    );
    replaceChildren(
      hwBody,
      el(
        "div",
        { className: "kv-list", style: "margin-bottom:10px;" },
        el("div", { className: "kv-key" }, "CPU"),
        el("div", null, `${hw.cpu?.model || "Unknown"} (${hw.cpu?.logical_cores || 0} cores)`),
        el("div", { className: "kv-key" }, "Memory"),
        el("div", null, formatBytes(hw.memory_total_bytes))
      ),
      gpus.length > 0 ? el("div", null, ...gpus) : el("p", { className: "muted small" }, "No GPUs reported.")
    );
  }

  const rt = state.runtime;
  const rtBadge = byId("runtime-mode-badge");
  const rtBody = byId("runtime-body");
  if (!rt) {
    replaceChildren(rtBody, el("div", { className: "empty-state" }, "Loading runtime state..."));
  } else {
    rtBadge.textContent = `mode: ${rt.settings?.mode || "unknown"}`;
    const providers = rt.providers || [];
    if (providers.length === 0) {
      replaceChildren(rtBody, el("div", { className: "empty-state" }, "No Core-managed runtimes registered."));
    } else {
      const items = providers.map((/** @type {any} */ p) =>
        el(
          "div",
          { className: "profile-item" },
          el(
            "div",
            { className: "status-row" },
            el("strong", null, p.backend_id),
            pill(p.state || p.management || "unknown", p.state === "running" ? "ok" : "unknown")
          ),
          el("div", { className: "muted small" }, `${p.management} · ${p.executable || "external"}`)
        )
      );
      replaceChildren(rtBody, ...items);
    }
  }

  renderUnifiedJobsPanel();
}

/* ==================== UNIFIED JOBS CONTROL CENTER ==================== */
const unifiedJobsUI = {
  filter: "all",
  /** @type {any[]} */
  items: [],
  /** @type {number | null} */
  pollTimer: null,
};

function isUnifiedJobActive(status) {
  const s = String(status || "").toLowerCase();
  return s === "running" || s === "queued" || s === "buffering" || s === "starting" || s === "active" || s === "analyzing_cast" || s === "cast_ready" || s === "rendering";
}

function normalizeUnifiedJobs(coreJobs, restoreJobs, webJobs, visionJobs, cinemaSessions, videoGenJobs = []) {
  /** @type {any[]} */
  const items = [];
  const webIds = new Set();
  const visionIds = new Set();
  const hasRestoreEntries = Array.isArray(restoreJobs) && restoreJobs.length > 0;
  const hasVideoGenEntries = Array.isArray(videoGenJobs) && videoGenJobs.length > 0;

  for (const vj of videoGenJobs || []) {
    const active = isUnifiedJobActive(vj.status);
    const metaParts = [
      `${vj.width || 832}×${vj.height || 480}`,
      `${vj.shots_done || 0}/${vj.shots_total || 1} shots`,
      vj.use_causvid ? "CausVid" : "",
      vj.generate_audio ? "MMAudio" : "",
    ].filter(Boolean);
    items.push({
      uid: `videogen:${vj.id}`,
      id: vj.id,
      category: "videogen",
      categoryLabel: "🎥 Video Gen",
      title: vj.title || vj.id,
      status: vj.status || "running",
      active,
      progress: Number(vj.percent) || (vj.status === "completed" ? 100 : 0),
      message: vj.message || "",
      error: vj.error || "",
      meta: metaParts.join(" · "),
      updatedAt: vj.updated_at || vj.created_at || "",
      canCancel: active,
      canClear: false,
      openTarget: "videogen",
      openLabel: "Open Video Studio",
      raw: vj,
    });
  }

  for (const rj of restoreJobs || []) {
    const active = isUnifiedJobActive(rj.status);
    const eta = formatRestoreETA(rj.eta_sec);
    const metaParts = [
      `${rj.target_height || 1080}p`,
      (rj.mode_requested || "auto").toUpperCase(),
      rj.files_total > 1 ? `Batch ${rj.files_done || 0}/${rj.files_total}` : "",
      active && rj.frames_total > 0 ? `${rj.frames_done || 0}/${rj.frames_total} frames` : "",
      rj.fps > 0 ? `${Number(rj.fps).toFixed(1)} fps` : "",
      active && eta ? `ETA ${eta}` : "",
    ].filter(Boolean);
    items.push({
      uid: `restore:${rj.id}`,
      id: rj.id,
      category: "restore",
      categoryLabel: "🎞 Video Restore",
      title: `${rj.display_name || rj.input_path || rj.id}${rj.preview_sec > 0 ? ` (${rj.preview_sec}s Preview)` : ""}`,
      status: rj.status || "running",
      active,
      progress: Number(rj.percent) || (rj.status === "completed" ? 100 : 0),
      message: rj.message || "",
      error: rj.error || "",
      meta: metaParts.join(" · "),
      updatedAt: rj.updated_at || rj.created_at || "",
      canCancel: active,
      canClear: !active,
      openTarget: "restore",
      openLabel: "Open Studio",
      raw: rj,
    });
  }

  for (const v of webJobs || []) {
    const j = v.job || {};
    const prog = v.progress || null;
    if (j.id) webIds.add(j.id);
    const active = isUnifiedJobActive(j.status);
    const metaParts = [];
    if (prog) {
      if (prog.pages_ingested || prog.pages_crawled) {
        metaParts.push(`${prog.pages_ingested || 0} ingested / ${prog.pages_crawled || 0} crawled`);
      }
      if (prog.pages_skipped) metaParts.push(`${prog.pages_skipped} skipped`);
    }
    items.push({
      uid: `web:${j.id}`,
      id: j.id,
      category: "web",
      categoryLabel: "🌐 Web Absorb",
      title: j.name || "Web Absorption",
      status: j.status || "unknown",
      active,
      progress: Number(j.progress) || (j.status === "succeeded" ? 100 : 0),
      message: j.message || "",
      error: j.error || "",
      meta: metaParts.join(" · "),
      updatedAt: j.updated_at || j.created_at || "",
      canCancel: active,
      canClear: false,
      openTarget: "kb-web",
      openLabel: "Open Web Absorb",
      auditLog: prog?.log || [],
      raw: v,
    });
  }

  for (const vj of visionJobs || []) {
    if (vj.id) visionIds.add(vj.id);
    const active = isUnifiedJobActive(vj.status);
    items.push({
      uid: `vision:${vj.id}`,
      id: vj.id,
      category: "vision",
      categoryLabel: "👁 Vision Intake",
      title: vj.name || "Vision 2nd Pass",
      status: vj.status || "unknown",
      active,
      progress: Number(vj.progress) || (vj.status === "succeeded" ? 100 : 0),
      message: vj.message || "",
      error: vj.error || "",
      meta: vj.type || "",
      updatedAt: vj.updated_at || vj.created_at || "",
      canCancel: active,
      canClear: false,
      openTarget: "kb-add",
      openLabel: "Open KB Intake",
      raw: vj,
    });
  }

  for (const cs of cinemaSessions || []) {
    const active = isUnifiedJobActive(cs.status);
    const segs = Array.isArray(cs.segments) ? cs.segments.length : Number(cs.ready_segments || 0);
    items.push({
      uid: `cinema:${cs.id}`,
      id: cs.id,
      category: "cinema",
      categoryLabel: "🎬 Live Cinema",
      title: cs.title || cs.source_url || cs.id,
      status: cs.status || "unknown",
      active,
      progress: Number(cs.buffer_percent) || (cs.status === "completed" ? 100 : 0),
      message: cs.status_note || cs.message || `${segs} buffered segment(s)`,
      error: cs.error || "",
      meta: [cs.source_mode || "", `${segs} segment(s)`].filter(Boolean).join(" · "),
      updatedAt: cs.updated_at || cs.created_at || "",
      canCancel: active,
      canClear: false,
      openTarget: "dub-cinema",
      openLabel: "Open Cinema",
      raw: cs,
    });
  }

  for (const cj of coreJobs || []) {
    const t = String(cj.type || "").toLowerCase();
    // Deduplicate specialized jobs already shown with richer controls above
    if (webIds.has(cj.id) || visionIds.has(cj.id)) continue;
    if (t === "video.restore" && hasRestoreEntries) continue;
    if (t === "video.gen" && hasVideoGenEntries) continue;
    const active = isUnifiedJobActive(cj.status);
    items.push({
      uid: `core:${cj.id}`,
      id: cj.id,
      category: "core",
      categoryLabel: "⚙ Core",
      title: cj.name || cj.type || cj.id,
      status: cj.status || "unknown",
      active,
      progress: Number(cj.progress) || (cj.status === "succeeded" ? 100 : 0),
      message: cj.message || "",
      error: cj.error || "",
      meta: cj.type || "",
      updatedAt: cj.updated_at || cj.created_at || "",
      canCancel: active,
      canClear: false,
      openTarget: "",
      openLabel: "",
      raw: cj,
    });
  }

  items.sort((a, b) => {
    if (a.active !== b.active) return a.active ? -1 : 1;
    const ta = Date.parse(a.updatedAt || "") || 0;
    const tb = Date.parse(b.updatedAt || "") || 0;
    return tb - ta;
  });
  return items;
}

function updateUnifiedJobsBadge() {
  const jobsBadge = document.getElementById("sidebar-jobs-count");
  if (!jobsBadge) return;
  const activeCount = unifiedJobsUI.items.filter((i) => i.active).length;
  jobsBadge.textContent = activeCount > 0 ? `${activeCount} run` : String(unifiedJobsUI.items.length);
}

function ensureUnifiedJobsPolling(hasActive) {
  const shouldPoll = hasActive || state.view === "system";
  if (shouldPoll && unifiedJobsUI.pollTimer === null) {
    unifiedJobsUI.pollTimer = window.setInterval(() => {
      if (state.view === "system" || unifiedJobsUI.items.some((i) => i.active)) {
        void loadUnifiedJobs(true);
      } else {
        ensureUnifiedJobsPolling(false);
      }
    }, 2500);
  } else if (!shouldPoll && unifiedJobsUI.pollTimer !== null) {
    window.clearInterval(unifiedJobsUI.pollTimer);
    unifiedJobsUI.pollTimer = null;
  }
}

async function loadUnifiedJobs(quiet = false) {
  try {
    const [coreRes, restoreRes, webRes, visionRes, cinemaRes, vgenRes] = await Promise.all([
      api.jobs().catch(() => ({ jobs: [] })),
      api.listRestoreJobs().catch(() => ({ jobs: [] })),
      api.listWebCrawlJobs().catch(() => ({ jobs: [] })),
      api.listVisionIntakeJobs().catch(() => ({ jobs: [] })),
      api.listCinemaSessions().catch(() => ({ sessions: [] })),
      api.listVideoGenJobs().catch(() => ({ jobs: [] })),
    ]);
    state.jobs = coreRes.jobs || [];
    state.webCrawlJobs = webRes.jobs || [];
    state.visionJobs = visionRes.jobs || [];
    unifiedJobsUI.items = normalizeUnifiedJobs(
      state.jobs,
      restoreRes.jobs || [],
      state.webCrawlJobs,
      state.visionJobs,
      cinemaRes.sessions || [],
      vgenRes.jobs || []
    );
    updateUnifiedJobsBadge();
    if (state.view === "system") {
      renderUnifiedJobsPanel();
    }
    if (state.view === "restore") {
      renderRestoreJobs(restoreRes.jobs || []);
    }
    if (state.view === "videogen") {
      videoGenUI.jobs = vgenRes.jobs || [];
      renderVideoGenOutputs();
    }
    ensureUnifiedJobsPolling(unifiedJobsUI.items.some((i) => i.active));
  } catch (err) {
    if (!quiet) {
      showToast(err instanceof Error ? err.message : "Failed to load unified jobs", "err");
    }
  }
}

function openUnifiedJobs(filter = "all") {
  unifiedJobsUI.filter = filter || "all";
  setView("system");
  renderUnifiedJobsPanel();
  void loadUnifiedJobs(true);
}

function renderUnifiedJobsPanel() {
  const wrap = document.getElementById("jobs-body");
  const summaryEl = document.getElementById("unified-jobs-summary");
  if (!wrap) return;

  const all = unifiedJobsUI.items || [];
  const counts = {
    all: all.length,
    active: all.filter((i) => i.active).length,
    restore: all.filter((i) => i.category === "restore").length,
    videogen: all.filter((i) => i.category === "videogen").length,
    web: all.filter((i) => i.category === "web").length,
    vision: all.filter((i) => i.category === "vision").length,
    cinema: all.filter((i) => i.category === "cinema").length,
    core: all.filter((i) => i.category === "core").length,
  };

  document.querySelectorAll("#unified-jobs-filters [data-jobs-filter]").forEach((btn) => {
    const f = btn.getAttribute("data-jobs-filter") || "all";
    btn.classList.toggle("active", f === unifiedJobsUI.filter);
    const baseLabels = {
      all: "All",
      active: "Active",
      restore: "🎞 Restore",
      videogen: "🎥 Video Gen",
      web: "🌐 Web",
      vision: "👁 Vision",
      cinema: "🎬 Cinema",
      core: "⚙ Core",
    };
    const c = counts[f] ?? 0;
    btn.textContent = c > 0 ? `${baseLabels[f] || f} (${c})` : (baseLabels[f] || f);
  });

  if (summaryEl) {
    summaryEl.textContent = counts.active > 0
      ? `${counts.active} active · ${counts.all} total job(s) across all Romy subsystems`
      : `${counts.all} total job(s) across Video Restore, Web Absorb, Vision, Cinema & Core`;
  }

  const visible = all.filter((i) => {
    if (unifiedJobsUI.filter === "all") return true;
    if (unifiedJobsUI.filter === "active") return i.active;
    return i.category === unifiedJobsUI.filter;
  });

  if (visible.length === 0) {
    wrap.innerHTML = `<div class="empty-state">No jobs match this filter.</div>`;
    return;
  }

  wrap.innerHTML = visible.map((item) => {
    const st = String(item.status || "unknown").toLowerCase();
    const pillClass =
      st === "succeeded" || st === "completed" ? "pill-ok" :
      st === "failed" || st === "error" ? "pill-err" :
      st === "cancelled" || st === "stopped" ? "pill-warn" : "pill-info";
    const pct = Math.max(0, Math.min(100, Number(item.progress) || 0));

    let extraHTML = "";
    if (item.category === "restore" && Array.isArray(item.raw?.outputs) && item.raw.outputs.length > 0) {
      const links = item.raw.outputs.map((o) => {
        const idx = Number(o.index || 0);
        const dlURL = `/api/v1/restore/jobs/${encodeURIComponent(item.id)}/files/${idx}/video?download=1`;
        const cmpURL = `/api/v1/restore/jobs/${encodeURIComponent(item.id)}/files/${idx}/compare.jpg`;
        return `<div class="ujob-meta" style="margin-top:4px;">
          <strong>${escapeHtml(o.source_file || "Output")}</strong>
          <span>${escapeHtml(`${o.target_width || 0}×${o.target_height || 0} · ${o.size_mb ?? 0} MB`)}</span>
          <a class="btn btn-secondary btn-sm" href="${dlURL}" download>⬇ MP4</a>
          ${o.has_compare ? `<a class="btn btn-secondary btn-sm" href="${cmpURL}" target="_blank" rel="noopener">🖼 Before/After</a>` : ""}
        </div>`;
      }).join("");
      extraHTML = `<details><summary class="small muted" style="cursor:pointer;">Restored outputs (${item.raw.outputs.length})</summary>${links}</details>`;
    } else if (item.category === "web" && Array.isArray(item.auditLog) && item.auditLog.length > 0) {
      const entries = item.auditLog.slice(-25).reverse().map((e) =>
        `<div class="kb-audit-entry"><span class="pill ${e.decision === "ingested" ? "pill-ok" : e.decision === "unchanged" ? "pill-info" : "pill-warn"}">${escapeHtml(e.decision || "")}</span><span>${escapeHtml(e.url || "")}</span>${e.reason ? `<span class="muted">— ${escapeHtml(e.reason)}</span>` : ""}</div>`
      ).join("");
      extraHTML = `<details class="kb-audit-log"><summary>Acquisition audit log (${item.auditLog.length} URL${item.auditLog.length === 1 ? "" : "s"})</summary><div class="kb-audit-list">${entries}</div></details>`;
    }

    return `
      <div class="ujob-card ${item.active ? "ujob-running" : ""}" data-ujob-uid="${escapeHtml(item.uid)}">
        <div class="ujob-head">
          <div>
            <div class="ujob-title-row">
              <span class="pill pill-purple">${escapeHtml(item.categoryLabel)}</span>
              <span class="pill ${pillClass}">${escapeHtml(item.status)}</span>
              <span class="ujob-title">${escapeHtml(item.title)}</span>
            </div>
            <div class="ujob-meta" style="margin-top:4px;">
              ${item.meta ? `<span>${escapeHtml(item.meta)}</span>` : ""}
              ${item.updatedAt ? `<span>· ${escapeHtml(formatTime(item.updatedAt))}</span>` : ""}
            </div>
          </div>
          <div class="ujob-actions">
            ${item.openTarget ? `<button type="button" class="btn btn-secondary btn-sm" data-ujob-open="${escapeHtml(item.openTarget)}">↗ ${escapeHtml(item.openLabel || "Open")}</button>` : ""}
            ${item.canCancel ? `<button type="button" class="btn btn-danger btn-sm" data-ujob-cancel="${escapeHtml(item.category)}" data-ujob-id="${escapeHtml(item.id)}">⏹ Stop</button>` : ""}
            ${item.canClear ? `<button type="button" class="btn btn-secondary btn-sm" data-ujob-clear="${escapeHtml(item.category)}" data-ujob-id="${escapeHtml(item.id)}">✕ Clear</button>` : ""}
          </div>
        </div>
        ${item.active ? `
          <div class="restore-progress-track"><div class="restore-progress-fill" style="width:${pct.toFixed(1)}%;"></div></div>
        ` : ""}
        ${item.message ? `<div class="muted small">${escapeHtml(item.message)}</div>` : ""}
        ${item.error ? `<div class="small" style="color:#f87171;word-break:break-word;">${escapeHtml(item.error)}</div>` : ""}
        ${extraHTML}
      </div>
    `;
  }).join("");
}

function bindUnifiedJobsEvents() {
  document.getElementById("unified-jobs-filters")?.addEventListener("click", (ev) => {
    const btn = /** @type {HTMLElement | null} */ (ev.target)?.closest("[data-jobs-filter]");
    if (!btn) return;
    unifiedJobsUI.filter = btn.getAttribute("data-jobs-filter") || "all";
    renderUnifiedJobsPanel();
  });

  document.addEventListener("click", (ev) => {
    const btn = /** @type {HTMLElement | null} */ (ev.target)?.closest("[data-open-jobs-filter]");
    if (!btn) return;
    openUnifiedJobs(btn.getAttribute("data-open-jobs-filter") || "all");
  });

  document.getElementById("jobs-body")?.addEventListener("click", async (ev) => {
    const target = /** @type {HTMLElement | null} */ (ev.target);
    const openBtn = target?.closest("[data-ujob-open]");
    if (openBtn) {
      const dest = openBtn.getAttribute("data-ujob-open") || "";
      if (dest === "restore") {
        setView("restore");
      } else if (dest === "videogen") {
        setView("videogen");
      } else if (dest === "kb-web") {
        setView("kb");
        setKBSubTab("web");
      } else if (dest === "kb-add") {
        setView("kb");
        setKBSubTab("add");
      } else if (dest === "dub-cinema") {
        setView("dub");
        document.querySelector('.dub-subtab[data-dub-tab="cinema"]')?.dispatchEvent(new Event("click"));
      }
      return;
    }

    const cancelBtn = target?.closest("[data-ujob-cancel]");
    if (cancelBtn) {
      const cat = cancelBtn.getAttribute("data-ujob-cancel");
      const id = cancelBtn.getAttribute("data-ujob-id");
      if (!id) return;
      try {
        if (cat === "restore") await api.cancelRestoreJob(id);
        else if (cat === "videogen") await api.cancelVideoGenJob(id);
        else if (cat === "web") await api.cancelWebCrawlJob(id);
        else if (cat === "cinema") await api.stopCinemaSession(id, false);
        else await api.cancelJob(id);
        showToast("Stopping job…", "info");
        await loadUnifiedJobs(true);
      } catch (err) {
        showToast(`Could not stop job: ${err?.message || err}`, "err");
      }
      return;
    }

    const clearBtn = target?.closest("[data-ujob-clear]");
    if (clearBtn) {
      const cat = clearBtn.getAttribute("data-ujob-clear");
      const id = clearBtn.getAttribute("data-ujob-id");
      if (!id) return;
      try {
        if (cat === "restore") await api.deleteRestoreJob(id);
        await loadUnifiedJobs(true);
      } catch (err) {
        showToast(`Could not clear job: ${err?.message || err}`, "err");
      }
    }
  });
}

/* ==================== WIRING & BOOTSTRAP ==================== */

function bindEvents() {
  document.querySelectorAll(".nav-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      const target = btn.getAttribute("data-view");
      if (
        target === "studio" ||
        target === "kb" ||
        target === "dub" ||
        target === "restore" ||
        target === "connections" ||
        target === "connectors" ||
        target === "models" ||
        target === "memory" ||
        target === "router" ||
        target === "system"
      ) {
        setView(target);
      }
    });
  });

  document.querySelectorAll(".ws-tab").forEach((btn) => {
    btn.addEventListener("click", () => {
      const target = btn.getAttribute("data-view");
      if (
        target === "studio" ||
        target === "coder" ||
        target === "kb" ||
        target === "dub" ||
        target === "restore" ||
        target === "videogen" ||
        target === "connections"
      ) {
        setView(target);
      }
    });
  });

  bindLiveDubEvents();
  bindResearchBrowserEvents();
  initCoderWorkspace();

  byId("kbcc-manage-routes-btn").addEventListener("click", () => {
    setView("connections");
  });

  byId("conn-refresh-btn").addEventListener("click", () => {
    void loadConnectionsData().then(() => showToast("Connections & WireGuard pool refreshed.", "ok"));
  });

  byId("topbar-crawl-pill").addEventListener("click", () => {
    openUnifiedJobs("web");
  });

  document.querySelectorAll("#kb-subnav .kb-subtab").forEach((btn) => {
    btn.addEventListener("click", () => {
      const tab = btn.getAttribute("data-kb-tab");
      if (tab === "browse" || tab === "gallery" || tab === "web" || tab === "research" || tab === "add") {
        setKBSubTab(tab);
      }
    });
  });

  document.querySelectorAll("#kb-gallery-filters .ujobs-filter-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      state.kbGalleryCategory = btn.getAttribute("data-gallery-cat") || "all";
      document.querySelectorAll("#kb-gallery-filters .ujobs-filter-btn").forEach((b) => {
        b.classList.toggle("active", (b.getAttribute("data-gallery-cat") || "all") === state.kbGalleryCategory);
      });
      renderKBGallery();
    });
  });

  const gallerySearch = document.getElementById("kb-gallery-search");
  if (gallerySearch) {
    gallerySearch.addEventListener("input", (e) => {
      state.kbGallerySearch = /** @type {HTMLInputElement} */ (e.target).value;
      renderKBGallery();
    });
  }

  const galleryRefreshBtn = document.getElementById("kb-gallery-refresh-btn");
  if (galleryRefreshBtn) {
    galleryRefreshBtn.addEventListener("click", () => {
      void loadKBGalleryData().then(() => showToast("Visual Gallery refreshed.", "ok"));
    });
  }

  const docModalBackdrop = document.getElementById("kb-doc-modal");
  if (docModalBackdrop) {
    docModalBackdrop.addEventListener("click", (e) => {
      if (e.target === docModalBackdrop) closeKBDocModal();
    });
  }
  const docModalClose = document.getElementById("kb-doc-modal-close-btn");
  if (docModalClose) docModalClose.addEventListener("click", closeKBDocModal);

  const docModalRaw = document.getElementById("kb-doc-modal-raw-btn");
  if (docModalRaw) {
    docModalRaw.addEventListener("click", () => {
      state.kbDocModal.showRaw = !state.kbDocModal.showRaw;
      renderKBDocModal();
    });
  }

  const docModalCopy = document.getElementById("kb-doc-modal-copy-btn");
  if (docModalCopy) {
    docModalCopy.addEventListener("click", async () => {
      const ver = getActiveModalVersion();
      const text = ver?.content || state.kbDocModal.doc?.excerpt || "";
      if (!text) return;
      try {
        await navigator.clipboard.writeText(text);
        showToast("Copied document Markdown to clipboard.", "ok");
      } catch {
        showToast("Clipboard unavailable in this browser context.", "err");
      }
    });
  }

  const docModalTranslate = document.getElementById("kb-doc-modal-translate-btn");
  if (docModalTranslate) {
    docModalTranslate.addEventListener("click", async () => {
      const doc = state.kbDocModal.doc;
      if (!doc?.id) return;
      try {
        const res = await api.translateKnowledgeDocument(doc.id);
        showToast(`Queued English translation (${res.detected_language} → EN) on ${res.job?.model || "CUDA"}.`, "ok");
        void loadKBControlCenterData();
        void loadUnifiedJobs(true);
      } catch (err) {
        showToast(err instanceof Error ? err.message : "Could not queue translation", "err");
      }
    });
  }

  window.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && state.kbDocModal.open) {
      closeKBDocModal();
    }
  });

  const webColPick = /** @type {HTMLSelectElement | null} */ (document.getElementById("kbcc-web-collection-pick"));
  if (webColPick) {
    webColPick.addEventListener("change", () => {
      if (webColPick.value) {
        /** @type {HTMLInputElement} */ (byId("kbcc-web-collection")).value = webColPick.value;
      }
    });
  }

  byId("sessions-filter").addEventListener("input", (e) => {
    state.sessionsFilter = /** @type {HTMLInputElement} */ (e.target).value;
    renderSessionsList();
  });

  byId("refresh-all-btn").addEventListener("click", () => {
    void refreshAll().then(() => showToast("Refreshed Core state.", "ok"));
  });

  byId("refresh-availability-btn").addEventListener("click", () => {
    void loadAvailability().then(() => showToast("Connector availability refreshed.", "ok"));
  });

  byId("studio-pipeline-select").addEventListener("change", (e) => {
    state.selectedPipelineId = /** @type {HTMLSelectElement} */ (e.target).value;
    state.selectedTargetKey = "auto";
    renderStudioPipelines();
  });

  byId("studio-target").addEventListener("change", (e) => {
    state.selectedTargetKey = /** @type {HTMLSelectElement} */ (e.target).value;
    renderStudioPipelineDetails();
  });

  byId("studio-new-session-btn").addEventListener("click", () => {
    startNewSession();
  });

  byId("studio-clear-btn").addEventListener("click", () => {
    startNewSession();
  });

  byId("studio-stop-btn").addEventListener("click", () => {
    if (state.studioAbort) {
      const jobId = state.studioAgentJobId;
      state.studioAbort.abort();
      if (jobId) {
        void api.cancelJob(jobId).then(() => {
          showToast("Agent job cancellation requested.", "info");
          void loadUnifiedJobs(true);
        }).catch((err) => {
          showToast(`Could not cancel agent job: ${err instanceof Error ? err.message : String(err)}`, "err");
        });
      }
    }
  });

  byId("studio-form").addEventListener("submit", (e) => {
    void handleStudioSubmit(/** @type {SubmitEvent} */ (e));
  });

  byId("studio-input").addEventListener("keydown", (e) => {
    const ke = /** @type {KeyboardEvent} */ (e);
    if (ke.key === "Enter" && (!ke.shiftKey || ke.ctrlKey || ke.metaKey)) {
      ke.preventDefault();
      /** @type {HTMLFormElement} */ (byId("studio-form")).requestSubmit();
    }
  });

  const applySidebarState = (collapsed) => {
    state.sidebarCollapsed = collapsed;
    byId("app-shell").classList.toggle("sidebar-collapsed", collapsed);
    byId("sidebar-expand-btn").classList.toggle("hidden", !collapsed);
    try { window.localStorage.setItem("romy_face_sidebar_collapsed", collapsed ? "1" : "0"); } catch {}
  };
  byId("sidebar-collapse-btn").addEventListener("click", () => applySidebarState(true));
  byId("sidebar-expand-btn").addEventListener("click", () => applySidebarState(false));
  try {
    if (window.localStorage.getItem("romy_face_sidebar_collapsed") === "1") {
      applySidebarState(true);
    }
  } catch {}

  const expertToggle = /** @type {HTMLInputElement} */ (byId("face-expert-toggle"));
  const applyExpertMode = (enabled) => {
    state.expertMode = enabled;
    byId("expert-nav").classList.toggle("hidden", !enabled);
    if (!enabled && state.view !== "studio" && state.view !== "kb" && state.view !== "connections") {
      setView("studio");
    }
    try { window.localStorage.setItem("romy_face_expert", enabled ? "1" : "0"); } catch {}
  };
  expertToggle.addEventListener("change", () => applyExpertMode(expertToggle.checked));
  try {
    const savedExpert = window.localStorage.getItem("romy_face_expert") === "1";
    expertToggle.checked = savedExpert;
    applyExpertMode(savedExpert);
  } catch {}

  byId("studio-auto-badge").addEventListener("click", () => {
    byId("studio-config-panel").classList.toggle("hidden");
  });

  byId("models-filter").addEventListener("input", (e) => {
    state.modelsFilter = /** @type {HTMLInputElement} */ (e.target).value;
    renderModelsView();
  });

  byId("refresh-models-btn").addEventListener("click", () => {
    void loadCatalogueAndPipelines().then(() => showToast("Models and pipelines refreshed.", "ok"));
  });

  byId("router-form").addEventListener("submit", (e) => {
    void handleRouterSubmit(/** @type {SubmitEvent} */ (e));
  });

  byId("refresh-system-btn").addEventListener("click", () => {
    void loadSystemData().then(() => showToast("Activity refreshed.", "ok"));
  });

  byId("refresh-memory-btn").addEventListener("click", () => {
    void loadMemoryData().then(() => showToast("Memory & knowledge refreshed.", "ok"));
  });

  byId("memory-consolidate-btn").addEventListener("click", async () => {
    try {
      const res = await api.consolidateMemory(state.activeSessionId || "");
      const rep = res.report || {};
      showToast(
        `Consolidated ${rep.sessions_processed || 0} session(s): +${rep.records_created || 0} memory, +${rep.knowledge_promoted || 0} KB, ${rep.pending_review || 0} pending review.`,
        "ok"
      );
      await loadMemoryData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Consolidation failed", "err");
    }
  });

  byId("memory-lifecycle-btn").addEventListener("click", async () => {
    try {
      const res = await api.runMemoryLifecycle();
      const rep = res.report || {};
      showToast(
        `Tier lifecycle: staged ${rep.hot_staged || 0} hot, promoted ${rep.promoted_warm || 0} warm, demoted ${rep.demoted_deep || 0} deep.`,
        "ok"
      );
      await loadMemoryData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Lifecycle run failed", "err");
    }
  });

  byId("memory-search-input").addEventListener("input", (e) => {
    state.memorySearch = /** @type {HTMLInputElement} */ (e.target).value;
    void loadMemoryRecordsOnly();
  });

  byId("memory-tier-filter").addEventListener("change", (e) => {
    state.memoryTier = /** @type {HTMLSelectElement} */ (e.target).value;
    void loadMemoryRecordsOnly();
  });

  const syncKBTopicFocus = (val) => {
    state.selectedKBCollection = val;
    /** @type {HTMLSelectElement} */ (byId("studio-kb-topic")).value = val;
    /** @type {HTMLSelectElement} */ (byId("topbar-kb-focus")).value = val;
    const badge = byId("studio-auto-badge-text");
    if (state.selectedPipelineId === "auto") {
      badge.textContent = val ? `Auto · Coach · KB: ${val}` : "Auto · Coach";
    }
  };

  byId("studio-kb-topic").addEventListener("change", (e) => {
    syncKBTopicFocus(/** @type {HTMLSelectElement} */ (e.target).value);
  });

  byId("topbar-kb-focus").addEventListener("change", (e) => {
    syncKBTopicFocus(/** @type {HTMLSelectElement} */ (e.target).value);
  });

  const webModeSel = document.getElementById("topbar-web-mode");
  if (webModeSel) {
    webModeSel.addEventListener("change", (e) => {
      const val = /** @type {HTMLSelectElement} */ (e.target).value;
      state.webMode = val === "on" || val === "off" ? val : "auto";
    });
  }

  /* ---- Knowledge Base Control Center Events ---- */
  byId("kbcc-refresh-btn").addEventListener("click", () => {
    void loadKBControlCenterData().then(() => showToast("Knowledge Base Control Center refreshed.", "ok"));
  });

  byId("kbcc-topic-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const nameEl = /** @type {HTMLInputElement} */ (byId("kbcc-topic-name"));
    const descEl = /** @type {HTMLInputElement} */ (byId("kbcc-topic-desc"));
    const name = nameEl.value.trim();
    if (!name) return;
    try {
      const res = await api.createKnowledgeCollection({
        name,
        display_name: name,
        description: descEl.value.trim(),
        enabled: true,
      });
      nameEl.value = "";
      descEl.value = "";
      const colName = res.collection?.name || name;
      state.kbActiveTopic = colName;
      /** @type {HTMLInputElement} */ (byId("kbcc-web-collection")).value = colName;
      /** @type {HTMLInputElement} */ (byId("kbcc-note-collection")).value = colName;
      showToast(`Created Topic Knowledge Base "${res.collection?.display_name || name}".`, "ok");
      await loadKBControlCenterData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not create topic KB", "err");
    }
  });

  const applyCredPresetUI = (preset) => {
    const nameEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-name"));
    const epEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-endpoint"));
    const epLabel = byId("kbcc-cred-endpoint-label");
    const dnsWrap = byId("kbcc-cred-dns-wrap");
    const authRow = byId("kbcc-cred-auth-row");
    const hintEl = byId("kbcc-cred-hint");
    const saveBtn = byId("kbcc-cred-save-btn");
    const liveIface =
      (state.wireguard?.interfaces || []).find((i) => i.up && i.addresses?.length > 0)?.name ||
      state.wireguard?.interfaces?.[0]?.name ||
      "romy-wg0";

    if (preset === "hideme_wg" || preset === "custom_wg") {
      nameEl.value = preset === "hideme_wg" ? "hide.me WireGuard" : "Host WireGuard";
      epEl.value = liveIface;
      epEl.placeholder = "romy-wg0";
      epLabel.textContent = "WireGuard Interface Name";
      dnsWrap.classList.remove("hidden");
      authRow.classList.add("hidden");
      hintEl.textContent = "Fail-closed split-tunnel: refuses to fall back to direct network if tunnel is down.";
      saveBtn.textContent = "Save Route";
    } else if (preset === "hideme_socks5") {
      nameEl.value = "hide.me SOCKS5";
      epEl.value = "socks.hide.me:1080";
      epEl.placeholder = "socks.hide.me:1080";
      epLabel.textContent = "Proxy Endpoint (host:port)";
      dnsWrap.classList.add("hidden");
      authRow.classList.remove("hidden");
      hintEl.textContent = "DNS resolves remotely through SOCKS5. Note: hide.me SOCKS5 requires active VPN.";
      saveBtn.textContent = "Save Encrypted";
    } else if (preset === "hideme_http") {
      nameEl.value = "hide.me HTTP Proxy";
      epEl.value = "proxy.hide.me:8080";
      epEl.placeholder = "proxy.hide.me:8080";
      epLabel.textContent = "Proxy Endpoint (host:port)";
      dnsWrap.classList.add("hidden");
      authRow.classList.remove("hidden");
      hintEl.textContent = "Stored AES-256-GCM encrypted at rest (0600).";
      saveBtn.textContent = "Save Encrypted";
    } else if (preset === "custom_socks5") {
      nameEl.value = "Custom SOCKS5";
      epEl.value = "";
      epEl.placeholder = "proxy.example.com:1080";
      epLabel.textContent = "Proxy Endpoint (host:port)";
      dnsWrap.classList.add("hidden");
      authRow.classList.remove("hidden");
      hintEl.textContent = "DNS resolves remotely through SOCKS5 proxy.";
      saveBtn.textContent = "Save Encrypted";
    } else {
      nameEl.value = "Custom HTTP Proxy";
      epEl.value = "";
      epEl.placeholder = "http://proxy.example.com:8080";
      epLabel.textContent = "Proxy Endpoint (host:port or URL)";
      dnsWrap.classList.add("hidden");
      authRow.classList.remove("hidden");
      hintEl.textContent = "Stored AES-256-GCM encrypted at rest (0600).";
      saveBtn.textContent = "Save Encrypted";
    }
  };

  byId("kbcc-cred-preset").addEventListener("change", (e) => {
    applyCredPresetUI(/** @type {HTMLSelectElement} */ (e.target).value);
  });

  byId("kbcc-cred-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const preset = /** @type {HTMLSelectElement} */ (byId("kbcc-cred-preset")).value;
    const nameEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-name"));
    const epEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-endpoint"));
    const dnsEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-dns"));
    const userEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-user"));
    const secretEl = /** @type {HTMLInputElement} */ (byId("kbcc-cred-secret"));
    const provider = preset.startsWith("hideme_") ? "hide.me" : "custom";
    const kind = preset.endsWith("_wg")
      ? "wireguard_iface"
      : preset.endsWith("socks5")
      ? "socks5_proxy"
      : "http_proxy";
    try {
      const res = await api.putCredential({
        name: nameEl.value.trim(),
        provider,
        kind,
        endpoint: epEl.value.trim(),
        tunnel_dns: kind === "wireguard_iface" ? dnsEl.value.trim() : "",
        username: kind === "wireguard_iface" ? "" : userEl.value.trim(),
        secret: kind === "wireguard_iface" ? "" : secretEl.value,
      });
      secretEl.value = "";
      showToast(`Saved route "${res.credential?.name || nameEl.value.trim()}".`, "ok");
      await loadKBControlCenterData();
      if (res.credential?.id) {
        /** @type {HTMLSelectElement} */ (byId("kbcc-web-cred")).value = res.credential.id;
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Failed to save route/credential", "err");
    }
  });

  byId("kbcc-wg-ifname").addEventListener("input", (e) => {
    /** @type {HTMLInputElement} */ (e.target).dataset.userEdited = "1";
  });

  const renderWGQueuedFiles = () => {
    const wrap = byId("wg-queued-files");
    const batchBtn = /** @type {HTMLButtonElement} */ (byId("kbcc-wg-batch-btn"));
    const clearBtn = byId("wg-clear-queue-btn");
    if (state.wgQueuedFiles.length === 0) {
      wrap.classList.add("hidden");
      clearBtn.classList.add("hidden");
      batchBtn.disabled = true;
      batchBtn.textContent = "Convert, Save & Stage All";
      replaceChildren(wrap);
      return;
    }
    wrap.classList.remove("hidden");
    clearBtn.classList.remove("hidden");
    batchBtn.disabled = false;
    batchBtn.textContent = `Convert, Save & Stage ${state.wgQueuedFiles.length} Config${state.wgQueuedFiles.length === 1 ? "" : "s"}`;
    replaceChildren(
      wrap,
      ...state.wgQueuedFiles.map((f, idx) =>
        el(
          "span",
          { className: "pill pill-info", style: "gap:6px;" },
          f.filename,
          el(
            "button",
            {
              type: "button",
              className: "session-icon-btn",
              style: "padding:0 3px;color:inherit;",
              title: "Remove from batch",
              onClick: () => {
                state.wgQueuedFiles.splice(idx, 1);
                renderWGQueuedFiles();
              },
            },
            "×"
          )
        )
      )
    );
  };

  /** @param {FileList | File[]} fileList */
  const enqueueWGFiles = async (fileList) => {
    const arr = Array.from(fileList || []).filter((f) => /\.(conf|txt)$/i.test(f.name) || f.type === "text/plain" || f.type === "");
    if (arr.length === 0) {
      showToast("Drop .conf WireGuard files.", "err");
      return;
    }
    for (const f of arr) {
      if (state.wgQueuedFiles.length >= 16) {
        showToast("Maximum 16 WireGuard configs per batch.", "info");
        break;
      }
      try {
        const text = await f.text();
        if (!state.wgQueuedFiles.some((q) => q.filename === f.name)) {
          state.wgQueuedFiles.push({ filename: f.name, raw_config: text });
        }
      } catch (err) {
        showToast(err instanceof Error ? err.message : `Could not read ${f.name}`, "err");
      }
    }
    renderWGQueuedFiles();
  };

  const dropzone = byId("wg-dropzone");
  const filesInput = /** @type {HTMLInputElement} */ (byId("kbcc-wg-files"));
  dropzone.addEventListener("click", () => filesInput.click());
  dropzone.addEventListener("keydown", (e) => {
    const ke = /** @type {KeyboardEvent} */ (e);
    if (ke.key === "Enter" || ke.key === " ") {
      ke.preventDefault();
      filesInput.click();
    }
  });
  dropzone.addEventListener("dragover", (e) => {
    e.preventDefault();
    dropzone.classList.add("dragover");
  });
  dropzone.addEventListener("dragleave", () => dropzone.classList.remove("dragover"));
  dropzone.addEventListener("drop", (e) => {
    e.preventDefault();
    dropzone.classList.remove("dragover");
    const de = /** @type {DragEvent} */ (e);
    if (de.dataTransfer?.files) {
      void enqueueWGFiles(de.dataTransfer.files);
    }
  });
  filesInput.addEventListener("change", () => {
    if (filesInput.files) {
      void enqueueWGFiles(filesInput.files);
      filesInput.value = "";
    }
  });

  byId("wg-clear-queue-btn").addEventListener("click", () => {
    state.wgQueuedFiles = [];
    renderWGQueuedFiles();
  });

  const pollConnectionsShortly = () => {
    let tries = 0;
    const tick = async () => {
      tries++;
      await loadConnectionsData();
      if (tries < 5 && (state.wireguard?.pending_staged || 0) > 0) {
        window.setTimeout(tick, 1200);
      }
    };
    window.setTimeout(tick, 1000);
  };

  const renderBatchStageResult = (r) => {
    const outBox = byId("kbcc-wg-conv-result");
    outBox.classList.remove("hidden");
    const rows = (r.entries || []).map((/** @type {any} */ e) =>
      el(
        "li",
        null,
        `${e.interface_name} (table ${e.routing_table}) ← ${e.profile_name} · ${e.endpoint}${e.primary_dns ? ` · DNS ${e.primary_dns}` : ""}`
      )
    );
    replaceChildren(
      outBox,
      el(
        "div",
        { className: "status-row" },
        el("strong", null, `Staged ${r.entries?.length || 0} Split-Tunnel Route(s) & Saved Profiles`),
        pill(r.auto_sync_active ? "auto-activating…" : "ready to activate", r.auto_sync_active ? "ok" : "info")
      ),
      el("ul", { className: "kb-preview-links" }, ...rows),
      r.auto_sync_active
        ? el("div", { className: "muted small" }, "romy-wg-sync.path is active — systemd is installing /etc/wireguard/romy-wg*.conf and bringing up all tunnels automatically.")
        : el(
            "div",
            null,
            el("div", { className: "small", style: "font-weight:600;margin-top:4px;" }, "Activate all staged tunnels with 1 command:"),
            el("pre", { className: "kb-hit-excerpt", style: "margin:3px 0;" }, r.activate_command || "sudo romy-provision wg-sync"),
            el("div", { className: "muted small", style: "margin-top:4px;" }, "Or enable permanent zero-command auto-activation once:"),
            el("pre", { className: "kb-hit-excerpt", style: "margin:3px 0 0 0;" }, (r.enable_auto_commands || []).join("\n"))
          )
    );
  };

  byId("kbcc-wg-batch-btn").addEventListener("click", async () => {
    if (state.wgQueuedFiles.length === 0) return;
    const replaceExisting = /** @type {HTMLInputElement} */ (byId("wg-replace-existing")).checked;
    const btn = /** @type {HTMLButtonElement} */ (byId("kbcc-wg-batch-btn"));
    btn.disabled = true;
    btn.textContent = "Converting & Staging…";
    try {
      const resp = await api.stageWireGuardSplitTunnelBatch({
        files: state.wgQueuedFiles,
        replace_existing: replaceExisting,
      });
      state.wgQueuedFiles = [];
      renderWGQueuedFiles();
      renderBatchStageResult(resp.result);
      showToast(
        resp.result.auto_sync_active
          ? `Staged ${resp.result.entries.length} route(s) — auto-activating now!`
          : `Staged ${resp.result.entries.length} route(s) & saved profiles. Run: sudo romy-provision wg-sync`,
        "ok"
      );
      await loadConnectionsData();
      if (resp.result.auto_sync_active) {
        pollConnectionsShortly();
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Batch staging failed", "err");
      renderWGQueuedFiles();
    }
  });

  byId("kbcc-wg-convert-btn").addEventListener("click", async () => {
    const rawEl = /** @type {HTMLTextAreaElement} */ (byId("kbcc-wg-raw"));
    const ifEl = /** @type {HTMLInputElement} */ (byId("kbcc-wg-ifname"));
    const raw = rawEl.value.trim();
    if (!raw) {
      showToast("Paste a hide.me WireGuard .conf first.", "err");
      return;
    }
    const desiredName = ifEl.value.trim();
    const startMatch = desiredName.match(/^romy-wg(\d+)$/);
    const startIdx = startMatch ? Number.parseInt(startMatch[1], 10) : 0;
    try {
      const resp = await api.stageWireGuardSplitTunnelBatch({
        files: [{ filename: `${desiredName || "romy-wg"}.conf`, raw_config: raw }],
        replace_existing: false,
        start_index: startIdx,
      });
      rawEl.value = "";
      delete ifEl.dataset.userEdited;
      renderBatchStageResult(resp.result);
      showToast("Staged split-tunnel config & saved route.", "ok");
      await loadConnectionsData();
      if (resp.result.auto_sync_active) {
        pollConnectionsShortly();
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Staging pasted config failed", "err");
    }
  });

  byId("conn-wg-connect-all-btn").addEventListener("click", async (e) => {
    const btn = /** @type {HTMLButtonElement} */ (e.currentTarget);
    btn.disabled = true;
    btn.textContent = "⚡ Connecting…";
    try {
      const res = await api.connectWireGuard({ all: true });
      showToast(res.message || "Staged Connect All for romy-wg* routes.", "ok");
      await loadConnectionsData();
      if (res.auto_sync_active) {
        pollConnectionsShortly();
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Connect All failed", "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "⚡ Connect All";
    }
  });

  byId("conn-wg-reset-all-btn").addEventListener("click", async () => {
    if (!window.confirm("Tear down and remove ALL Romy-managed romy-wg* split-tunnel interfaces and saved routes? (Your workstation and any non-Romy interfaces are untouched.)")) {
      return;
    }
    try {
      const res = await api.teardownWireGuard({ all: true });
      showToast(res.message || "Staged full romy-wg* teardown.", "ok");
      await loadConnectionsData();
      if (res.auto_sync_active) {
        pollConnectionsShortly();
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Reset failed", "err");
    }
  });

  const setWebFeedback = (message, kind = "info") => {
    const box = byId("kbcc-web-feedback");
    if (!message) {
      box.className = "hidden";
      box.textContent = "";
      return;
    }
    box.className = kind === "err" ? "msg msg-error small" : kind === "warn" ? "banner-warn small" : "kb-preview-box small";
    box.textContent = message;
  };

  const buildWebAcquirePayload = () => {
    const urlEl = /** @type {HTMLInputElement} */ (byId("kbcc-web-url"));
    const colEl = /** @type {HTMLInputElement} */ (byId("kbcc-web-collection"));
    const scopeEl = /** @type {HTMLSelectElement} */ (byId("kbcc-web-scope"));
    const maxPagesEl = /** @type {HTMLInputElement} */ (byId("kbcc-web-max-pages"));
    const minSecEl = /** @type {HTMLInputElement} */ (byId("kbcc-web-min-sec"));
    const maxSecEl = /** @type {HTMLInputElement} */ (byId("kbcc-web-max-sec"));
    const credEl = /** @type {HTMLSelectElement} */ (byId("kbcc-web-cred"));
    let seedURL = urlEl.value.trim();
    if (seedURL && !/^https?:\/\//i.test(seedURL)) {
      seedURL = "https://" + seedURL;
      urlEl.value = seedURL;
    }
    const minMS = Math.max(1000, Math.round((Number(minSecEl.value) || 1.8) * 1000));
    const maxMS = Math.max(minMS + 200, Math.round((Number(maxSecEl.value) || 4.5) * 1000));
    return {
      seed_url: seedURL,
      collection: colEl.value.trim() || state.kbActiveTopic || "",
      scope: scopeEl.value,
      max_pages: Math.max(1, Math.min(200, Number.parseInt(maxPagesEl.value, 10) || 25)),
      min_delay_ms: minMS,
      max_delay_ms: maxMS,
      credential_id: credEl.value || "",
    };
  };

  byId("kbcc-web-preview-btn").addEventListener("click", async () => {
    const payload = buildWebAcquirePayload();
    if (!payload.seed_url) {
      setWebFeedback("Enter a seed URL (e.g. https://docs.python.org/3/tutorial/) to preview first.", "err");
      showToast("Enter a seed URL to preview first.", "err");
      return;
    }
    const btn = /** @type {HTMLButtonElement} */ (byId("kbcc-web-preview-btn"));
    btn.disabled = true;
    btn.textContent = "Checking robots.txt…";
    setWebFeedback(`Checking robots.txt and fetching seed page via ${payload.credential_id || "direct"}…`, "info");
    try {
      const res = await api.previewWebAcquire(payload);
      state.webPreview = res.preview || null;
      setWebFeedback("", "info");
      renderKBWebPreview();
    } catch (err) {
      state.webPreview = null;
      renderKBWebPreview();
      const msg = err instanceof Error ? err.message : "Preview failed";
      setWebFeedback(`Preview failed: ${msg}`, "err");
      showToast(msg, "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "Preview Scope";
    }
  });

  byId("kbcc-web-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const payload = buildWebAcquirePayload();
    if (!payload.seed_url) {
      setWebFeedback("Enter a valid http:// or https:// URL first.", "err");
      showToast("Enter a valid URL first.", "err");
      return;
    }
    const btn = /** @type {HTMLButtonElement} */ (byId("kbcc-web-crawl-btn"));
    btn.disabled = true;
    btn.textContent = "Starting…";
    setWebFeedback(`Starting polite absorption for ${payload.seed_url}…`, "info");
    try {
      const res = await api.startWebCrawl(payload);
      state.webPreview = null;
      renderKBWebPreview();
      const msg = `Started polite absorption (${res.job?.name || payload.seed_url}). Live progress appears below.`;
      setWebFeedback(msg, "info");
      showToast(msg, "ok");
      await loadKBControlCenterData();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not start polite web crawl";
      setWebFeedback(`Could not start crawl: ${msg}`, "err");
      showToast(msg, "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "Start Polite Absorb";
    }
  });

  byId("kbcc-search-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const q = /** @type {HTMLInputElement} */ (byId("kbcc-search-input")).value.trim();
    state.kbSearchQuery = q;
    if (!q) {
      state.kbSearchHits = [];
      renderKBSearchResults();
      return;
    }
    try {
      const res = await api.searchKnowledge(q, state.kbActiveTopic, 10);
      state.kbSearchHits = res.hits || [];
      renderKBSearchResults();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Knowledge search failed", "err");
    }
  });

  byId("kbcc-search-clear-btn").addEventListener("click", () => {
    /** @type {HTMLInputElement} */ (byId("kbcc-search-input")).value = "";
    state.kbSearchQuery = "";
    state.kbSearchHits = [];
    renderKBSearchResults();
  });

  byId("kbcc-note-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const titleEl = /** @type {HTMLInputElement} */ (byId("kbcc-note-title"));
    const colEl = /** @type {HTMLInputElement} */ (byId("kbcc-note-collection"));
    const contentEl = /** @type {HTMLTextAreaElement} */ (byId("kbcc-note-content"));
    try {
      const res = await api.ingestKnowledge({
        title: titleEl.value.trim(),
        collection: colEl.value.trim() || state.kbActiveTopic || "general",
        content: contentEl.value.trim(),
      });
      titleEl.value = "";
      contentEl.value = "";
      showToast(
        res.changed
          ? `Saved "${res.document?.title}" (v${res.document?.current_version || 1}) to Knowledge Base.`
          : `"${res.document?.title}" is already up to date.`,
        "ok"
      );
      await loadKBControlCenterData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not save note", "err");
    }
  });

  byId("kbcc-folder-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const pathEl = /** @type {HTMLInputElement} */ (byId("kbcc-folder-path"));
    const colEl = /** @type {HTMLInputElement} */ (byId("kbcc-folder-collection"));
    const recEl = /** @type {HTMLInputElement} */ (byId("kbcc-folder-recursive"));
    const btn = /** @type {HTMLButtonElement} */ (byId("kbcc-folder-btn"));
    const outBox = byId("kbcc-folder-result");
    const folderPath = pathEl.value.trim();
    if (!folderPath) return;
    btn.disabled = true;
    btn.textContent = "Importing…";
    try {
      const res = await api.ingestKnowledgeFolder({
        folder_path: folderPath,
        collection: colEl.value.trim() || state.kbActiveTopic || "general",
        recursive: recEl.checked,
      });
      const rep = res.report || {};
      outBox.classList.remove("hidden");
      replaceChildren(
        outBox,
        el("strong", null, `Imported folder into "${rep.collection || colEl.value.trim()}"`),
        el(
          "div",
          { className: "muted small" },
          `Added ${rep.added || 0} · Updated ${rep.updated || 0} · Unchanged ${rep.unchanged || 0} · Skipped ${rep.skipped || 0}`
        )
      );
      showToast(`Imported ${rep.added || 0} new / ${rep.updated || 0} updated doc(s) from folder.`, "ok");
      await loadKBControlCenterData();
    } catch (err) {
      outBox.classList.remove("hidden");
      replaceChildren(outBox, el("div", { className: "msg msg-error small" }, err instanceof Error ? err.message : "Folder import failed"));
      showToast(err instanceof Error ? err.message : "Folder import failed", "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "Import Folder";
    }
  });

  /* ---- Universal Vivid File Dropzone Events ---- */
  const renderIntakeQueuedFiles = () => {
    const wrap = byId("kb-intake-queued");
    const uploadBtn = /** @type {HTMLButtonElement} */ (byId("kbcc-intake-upload-btn"));
    const clearBtn = byId("kb-intake-clear-btn");
    if (state.intakeQueuedFiles.length === 0) {
      wrap.classList.add("hidden");
      clearBtn.classList.add("hidden");
      uploadBtn.disabled = true;
      uploadBtn.textContent = "Process & Ingest Files";
      replaceChildren(wrap);
      return;
    }
    wrap.classList.remove("hidden");
    clearBtn.classList.remove("hidden");
    uploadBtn.disabled = false;
    uploadBtn.textContent = `Process & Ingest ${state.intakeQueuedFiles.length} File${state.intakeQueuedFiles.length === 1 ? "" : "s"}`;
    replaceChildren(
      wrap,
      ...state.intakeQueuedFiles.map((f, idx) =>
        el(
          "span",
          { className: "pill pill-info", style: "gap:6px;" },
          `${f.name} (${formatBytes(f.size)})`,
          el(
            "button",
            {
              type: "button",
              className: "session-icon-btn",
              style: "padding:0 3px;color:inherit;",
              title: "Remove from batch",
              onClick: () => {
                state.intakeQueuedFiles.splice(idx, 1);
                renderIntakeQueuedFiles();
              },
            },
            "×"
          )
        )
      )
    );
  };

  /** @param {FileList | File[]} fileList */
  const enqueueIntakeFiles = (fileList) => {
    for (const f of Array.from(fileList || [])) {
      if (state.intakeQueuedFiles.length >= 20) {
        showToast("Maximum 20 files per upload batch.", "info");
        break;
      }
      if (!state.intakeQueuedFiles.some((q) => q.name === f.name && q.size === f.size)) {
        state.intakeQueuedFiles.push(f);
      }
    }
    renderIntakeQueuedFiles();
  };

  const kbDropzone = byId("kb-file-dropzone");
  const kbFilesInput = /** @type {HTMLInputElement} */ (byId("kbcc-intake-files"));
  kbDropzone.addEventListener("click", () => kbFilesInput.click());
  kbDropzone.addEventListener("keydown", (e) => {
    const ke = /** @type {KeyboardEvent} */ (e);
    if (ke.key === "Enter" || ke.key === " ") {
      ke.preventDefault();
      kbFilesInput.click();
    }
  });
  kbDropzone.addEventListener("dragover", (e) => {
    e.preventDefault();
    kbDropzone.classList.add("dragover");
  });
  kbDropzone.addEventListener("dragleave", () => kbDropzone.classList.remove("dragover"));
  kbDropzone.addEventListener("drop", (e) => {
    e.preventDefault();
    kbDropzone.classList.remove("dragover");
    const de = /** @type {DragEvent} */ (e);
    if (de.dataTransfer?.files) {
      enqueueIntakeFiles(de.dataTransfer.files);
    }
  });
  kbFilesInput.addEventListener("change", () => {
    if (kbFilesInput.files) {
      enqueueIntakeFiles(kbFilesInput.files);
      kbFilesInput.value = "";
    }
  });
  byId("kb-intake-clear-btn").addEventListener("click", () => {
    state.intakeQueuedFiles = [];
    renderIntakeQueuedFiles();
  });

  byId("kbcc-intake-upload-btn").addEventListener("click", async () => {
    if (state.intakeQueuedFiles.length === 0) return;
    const btn = /** @type {HTMLButtonElement} */ (byId("kbcc-intake-upload-btn"));
    const colEl = /** @type {HTMLInputElement} */ (byId("kbcc-intake-collection"));
    const polEl = /** @type {HTMLSelectElement} */ (byId("kbcc-intake-policy"));
    const visEl = /** @type {HTMLInputElement} */ (byId("kbcc-intake-vision"));
    const resWrap = byId("kbcc-intake-results");

    const fd = new FormData();
    fd.append("collection", colEl.value.trim() || state.kbActiveTopic || "general");
    fd.append("storage_policy", polEl.value || "auto");
    fd.append("vision_pass", visEl.checked ? "true" : "false");
    for (const f of state.intakeQueuedFiles) {
      fd.append("files", f, f.name);
    }

    btn.disabled = true;
    btn.textContent = "Processing files…";
    try {
      const resp = await api.uploadKnowledgeFiles(fd);
      const reports = resp.reports || [];
      state.intakeQueuedFiles = [];
      renderIntakeQueuedFiles();
      resWrap.classList.remove("hidden");
      replaceChildren(
        resWrap,
        ...reports.map((/** @type {any} */ r) => {
          if (r.error) {
            return el("div", { className: "msg msg-error small" }, `${r.filename}: ${r.error}`);
          }
          const sizeMeta =
            r.storage_mode === "reduced" && r.original_bytes > 0
              ? `${formatBytes(r.original_bytes)} → ${formatBytes(r.reduced_bytes)} Markdown (reduced via ${r.extractor})`
              : `${formatBytes(r.original_bytes)} preserved vivid (${r.extractor})`;
          return el(
            "div",
            { className: "memory-record-card", style: "margin-bottom:0;" },
            r.preview_url
              ? el("img", { className: "memory-record-thumb", src: r.preview_url, alt: r.title || r.filename })
              : null,
            el(
              "div",
              { style: "flex:1;min-width:0;" },
              el(
                "div",
                { className: "status-row", style: "flex-wrap:wrap;gap:6px;" },
                el("strong", null, r.title || r.filename),
                el(
                  "div",
                  { className: "connector-pills" },
                  pill(r.storage_mode || "reduced", r.storage_mode === "vivid" ? "purple" : "ok"),
                  pill(r.category || "text", "info"),
                  r.vision_job_id ? pill(`vision pass: ${r.vision_model || "queued"}`, "warn") : null
                )
              ),
              el("div", { className: "muted small", style: "margin-top:3px;" }, sizeMeta),
              ...(r.notes || []).map((/** @type {string} */ n) => el("div", { className: "muted small" }, n)),
              r.asset_url
                ? el(
                    "div",
                    { style: "margin-top:6px;" },
                    el("a", { href: r.asset_url, target: "_blank", rel: "noreferrer", className: "btn btn-secondary btn-sm" }, "Open Vivid Original")
                  )
                : null
            )
          );
        })
      );
      const okCount = reports.filter((r) => !r.error).length;
      const visionCount = reports.filter((r) => r.vision_job_id).length;
      showToast(
        visionCount > 0
          ? `Ingested ${okCount} file(s) — Vision 2nd pass queued for ${visionCount} item(s)!`
          : `Ingested ${okCount} file(s) into "${colEl.value.trim() || state.kbActiveTopic || "general"}".`,
        "ok"
      );
      await loadKBControlCenterData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "File upload failed", "err");
      renderIntakeQueuedFiles();
    }
  });

  byId("kbcc-docs-filter").addEventListener("input", (e) => {
    state.kbDocsFilter = /** @type {HTMLInputElement} */ (e.target).value;
    renderKBCCDocs();
  });

  byId("kb-topic-create-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const nameEl = /** @type {HTMLInputElement} */ (byId("kb-new-topic-name"));
    const descEl = /** @type {HTMLInputElement} */ (byId("kb-new-topic-desc"));
    const name = nameEl.value.trim();
    if (!name) return;
    try {
      const res = await api.createKnowledgeCollection({
        name,
        display_name: name,
        description: descEl.value.trim(),
        enabled: true,
      });
      nameEl.value = "";
      descEl.value = "";
      const colInput = /** @type {HTMLInputElement} */ (byId("kb-collection"));
      if (res.collection?.name) colInput.value = res.collection.name;
      showToast(`Created Topic Knowledge Base "${res.collection?.display_name || name}".`, "ok");
      await loadMemoryData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not create topic KB", "err");
    }
  });

  byId("knowledge-ingest-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const titleEl = /** @type {HTMLInputElement} */ (byId("kb-title"));
    const colEl = /** @type {HTMLInputElement} */ (byId("kb-collection"));
    const contentEl = /** @type {HTMLTextAreaElement} */ (byId("kb-content"));
    try {
      const res = await api.ingestKnowledge({
        title: titleEl.value.trim(),
        collection: colEl.value.trim() || "general",
        content: contentEl.value.trim(),
      });
      titleEl.value = "";
      contentEl.value = "";
      showToast(
        res.changed
          ? `Saved "${res.document?.title}" (v${res.document?.current_version || 1}) to Knowledge Base.`
          : `"${res.document?.title}" is already up to date.`,
        "ok"
      );
      await loadMemoryData();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Knowledge ingest failed", "err");
    }
  });
}

async function loadWebBridgeStatus() {
  try {
    const res = await api.webBridgeStatus();
    state.webBridge = res.bridge || null;
    const sel = /** @type {HTMLSelectElement | null} */ (document.getElementById("topbar-web-mode"));
    if (sel && sel.options.length > 0 && state.webBridge) {
      const n = Number(state.webBridge.active_wg_count || 0);
      sel.options[0].textContent = n > 0 ? `Auto (${n} WG)` : "Auto (Clock)";
      sel.title = state.webBridge.note || "Live WebBridge over Romy's split-tunnel WireGuard pool";
    }
  } catch {
    // Non-fatal if core is still warming up.
  }
}

/* ==================== MEMORY & KNOWLEDGE VIEW ==================== */

async function loadKnowledgeCollectionsForStudio() {
  void loadWebBridgeStatus();
  try {
    const res = await api.knowledgeCollections();
    state.kbCollections = res.collections || [];
    renderStudioKBTopicSelector();
  } catch {}
}

function renderStudioKBTopicSelector() {
  const sel = /** @type {HTMLSelectElement} */ (byId("studio-kb-topic"));
  const topSel = /** @type {HTMLSelectElement} */ (byId("topbar-kb-focus"));
  const prev = state.selectedKBCollection;
  const buildOpts = (allLabel) => [
    el("option", { value: "" }, allLabel),
    ...state.kbCollections.map((/** @type {any} */ c) =>
      el(
        "option",
        { value: c.name },
        `${c.display_name || c.name} (${c.document_count || 0}${c.enabled === false ? " · paused" : ""})`
      )
    ),
  ];
  replaceChildren(sel, ...buildOpts("All Active Knowledge Bases"));
  replaceChildren(topSel, ...buildOpts("All Active"));

  const valid = state.kbCollections.some((c) => c.name === prev) ? prev : "";
  sel.value = valid;
  topSel.value = valid;
  state.selectedKBCollection = valid;

  const totalDocs = state.kbCollections.reduce((sum, c) => sum + (c.document_count || 0), 0);
  byId("topbar-kb-count").textContent = String(totalDocs);
  const subDocsCount = document.getElementById("kb-subtab-docs-count");
  if (subDocsCount) subDocsCount.textContent = String(totalDocs);

  const datalist = byId("kbcc-collections-datalist");
  replaceChildren(
    datalist,
    ...state.kbCollections.map((/** @type {any} */ c) => el("option", { value: c.name }))
  );

  const webColPick = /** @type {HTMLSelectElement | null} */ (document.getElementById("kbcc-web-collection-pick"));
  if (webColPick) {
    const curVal = webColPick.value;
    replaceChildren(
      webColPick,
      el("option", { value: "" }, "Existing KB…"),
      ...state.kbCollections.map((/** @type {any} */ c) =>
        el("option", { value: c.name }, `${c.display_name || c.name} (${c.document_count || 0})`)
      )
    );
    if (curVal && state.kbCollections.some((c) => c.name === curVal)) {
      webColPick.value = curVal;
    }
  }
}

/** @param {"browse"|"gallery"|"web"|"research"|"add"} tab */
function setKBSubTab(tab) {
  state.kbSubTab = tab;
  document.querySelectorAll("#kb-subnav .kb-subtab").forEach((btn) => {
    const isActive = btn.getAttribute("data-kb-tab") === tab;
    btn.classList.toggle("active", isActive);
    btn.setAttribute("aria-selected", isActive ? "true" : "false");
  });
  document.querySelectorAll("#view-kb .kb-tab-panel").forEach((panel) => {
    panel.classList.toggle("active", panel.id === `kb-panel-${tab}`);
  });
  if (tab === "gallery") {
    void loadKBGalleryData();
  }
}

/* ==================== KNOWLEDGE BASE CONTROL CENTER ==================== */

async function loadWebCrawlJobsQuiet() {
  try {
    const res = await api.listWebCrawlJobs();
    state.webCrawlJobs = res.jobs || [];
    updateTopbarCrawlPill();
    scheduleWebCrawlPollIfNeeded();
  } catch {}
}

function updateTopbarCrawlPill() {
  const pillEl = byId("topbar-crawl-pill");
  const active = state.webCrawlJobs.filter(
    (v) => v.job?.status === "queued" || v.job?.status === "running"
  );
  if (active.length === 0) {
    pillEl.classList.add("hidden");
    return;
  }
  const first = active[0];
  const count = first.progress ? `${first.progress.ingested || 0}/${first.progress.max_pages || "?"}` : "active";
  pillEl.textContent = `Absorbing (${count})…`;
  pillEl.classList.remove("hidden");
}

function scheduleWebCrawlPollIfNeeded() {
  const hasActive = state.webCrawlJobs.some(
    (v) => v.job?.status === "queued" || v.job?.status === "running"
  );
  if (!hasActive) {
    if (webCrawlPollTimer) {
      window.clearTimeout(webCrawlPollTimer);
      webCrawlPollTimer = undefined;
    }
    return;
  }
  if (webCrawlPollTimer) return;
  webCrawlPollTimer = window.setTimeout(async () => {
    webCrawlPollTimer = undefined;
    const prevRunning = state.webCrawlJobs.some(
      (v) => v.job?.status === "queued" || v.job?.status === "running"
    );
    try {
      const res = await api.listWebCrawlJobs();
      state.webCrawlJobs = res.jobs || [];
      updateTopbarCrawlPill();
      if (state.view === "kb") {
        renderKBWebJobs();
      }
      const stillRunning = state.webCrawlJobs.some(
        (v) => v.job?.status === "queued" || v.job?.status === "running"
      );
      if (prevRunning && !stillRunning) {
        await loadKnowledgeCollectionsForStudio();
        if (state.view === "kb") {
          await loadKBControlCenterData();
        }
      } else if (stillRunning) {
        scheduleWebCrawlPollIfNeeded();
      }
    } catch {
      scheduleWebCrawlPollIfNeeded();
    }
  }, 2500);
}

async function loadKBControlCenterData() {
  try {
    const [colRes, docsRes, assetsRes, credRes, jobsRes, wgRes, capsRes, visRes] = await Promise.all([
      api.knowledgeCollections(),
      api.knowledgeDocuments(state.kbActiveTopic),
      api.knowledgeAssets(state.kbActiveTopic, "").catch(() => ({ assets: [] })),
      api.listCredentials(),
      api.listWebCrawlJobs(),
      api.wireguardStatus().catch(() => ({ wireguard: null })),
      api.intakeCapabilities().catch(() => ({ capabilities: null })),
      api.listVisionIntakeJobs().catch(() => ({ jobs: [] })),
    ]);
    state.kbCollections = colRes.collections || [];
    state.kbDocs = docsRes.documents || [];
    state.kbAssets = assetsRes.assets || [];
    state.credentials = credRes.credentials || [];
    state.webCrawlJobs = jobsRes.jobs || [];
    state.wireguard = wgRes?.wireguard || null;
    state.intakeCaps = capsRes?.capabilities || null;
    state.visionJobs = visRes?.jobs || [];

    if (state.kbActiveTopic && !state.kbCollections.some((c) => c.name === state.kbActiveTopic)) {
      state.kbActiveTopic = "";
    }
    renderStudioKBTopicSelector();
    updateTopbarCrawlPill();
    scheduleWebCrawlPollIfNeeded();
    scheduleVisionJobsPollIfNeeded();
    renderKBControlCenter();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load Knowledge Base Control Center", "err");
  }
}

function scheduleVisionJobsPollIfNeeded() {
  const active = state.visionJobs.some((j) => j.status === "queued" || j.status === "running");
  if (!active) {
    if (visionJobsPollTimer) {
      window.clearTimeout(visionJobsPollTimer);
      visionJobsPollTimer = undefined;
    }
    return;
  }
  if (visionJobsPollTimer) return;
  visionJobsPollTimer = window.setTimeout(async () => {
    visionJobsPollTimer = undefined;
    try {
      const res = await api.listVisionIntakeJobs();
      const prevActive = state.visionJobs.some((j) => j.status === "queued" || j.status === "running");
      state.visionJobs = res.jobs || [];
      renderKBIntakeCapabilitiesAndVisionJobs();
      const stillActive = state.visionJobs.some((j) => j.status === "queued" || j.status === "running");
      if (prevActive && !stillActive) {
        await loadKBControlCenterData();
      } else if (stillActive) {
        scheduleVisionJobsPollIfNeeded();
      }
    } catch {
      scheduleVisionJobsPollIfNeeded();
    }
  }, 2500);
}

function renderKBControlCenter() {
  renderKBCCTopics();
  renderKBCCCredentials();
  renderKBWebPreview();
  renderKBWebJobs();
  renderKBIntakeCapabilitiesAndVisionJobs();
  renderKBSearchResults();
  renderKBCCDocs();
  renderKBGallery();
}

function renderKBIntakeCapabilitiesAndVisionJobs() {
  const capsWrap = byId("kbcc-intake-caps");
  const c = state.intakeCaps;
  if (c) {
    const items = [];
    if (c.pandoc) items.push(pill("pandoc ✓", "ok"));
    if (c.pdftotext) items.push(pill("PDF text+figs ✓", "ok"));
    if (c.mutool) items.push(pill("MuPDF (EPUB/MOBI) ✓", "ok"));
    if (c.libreoffice) items.push(pill("LibreOffice (.doc) ✓", "ok"));
    if (c.stl_builtin) items.push(pill("3D STL render ✓", "ok"));
    if (c.archives_builtin) items.push(pill(c.seven_zip ? "Archives (.zip/.tar/.7z) ✓" : "Archives (.zip/.tar) ✓", "ok"));
    if (c.vision_available && c.vision_model) {
      items.push(pill(`Vision 2nd pass: ${c.vision_model}`, "purple"));
      byId("kbcc-intake-vision-label").textContent = `Run Vision Model 2nd Pass with ${c.vision_model} on images, PDF figures & 3D STL renders`;
    } else {
      items.push(pill("Vision model: none installed", "warn"));
    }
    replaceChildren(capsWrap, ...items);
  }

  const jobsWrap = byId("kbcc-vision-jobs-list");
  byId("kbcc-vision-jobs-count").textContent = `${state.visionJobs.length} job(s)`;
  const activeCnt = state.visionJobs.filter((j) => j.status === "queued" || j.status === "running").length;
  const subVis = document.getElementById("kb-subtab-vision-count");
  if (subVis) {
    if (activeCnt > 0) {
      subVis.textContent = `${activeCnt} vision`;
      subVis.classList.remove("hidden");
    } else {
      subVis.classList.add("hidden");
    }
  }

  if (state.visionJobs.length === 0) {
    replaceChildren(jobsWrap, el("div", { className: "muted small" }, "No Vision 2nd-pass jobs yet. Drop an image, PDF, or 3D .stl file above."));
    return;
  }
  const latestV = state.visionJobs[0];
  replaceChildren(
    jobsWrap,
    el(
      "div",
      { className: "muted small" },
      activeCnt > 0
        ? `${activeCnt} Vision 2nd-pass job(s) running · Latest: ${latestV.name || "Vision"} (${latestV.status})`
        : `${state.visionJobs.length} recorded · Latest: ${latestV.name || "Vision"} (${latestV.status})`
    )
  );
}

function renderKBCCTopics() {
  const wrap = byId("kbcc-topics-list");
  byId("kbcc-topics-count").textContent = `${state.kbCollections.length} topic(s)`;
  byId("kbcc-active-topic-label").textContent = state.kbActiveTopic
    ? `Scope: ${state.kbActiveTopic}`
    : "Scope: All Topics";

  const totalDocs = state.kbCollections.reduce((sum, c) => sum + (c.document_count || 0), 0);
  const allRow = el(
    "div",
    {
      className: `kb-topic-row${state.kbActiveTopic === "" ? " active" : ""}`,
      onClick: () => {
        state.kbActiveTopic = "";
        void loadKBControlCenterData();
      },
    },
    el(
      "div",
      { className: "kb-topic-main" },
      el("strong", null, "All Knowledge Bases"),
      el("div", { className: "muted small" }, "Browse and search across every active topic")
    ),
    el("div", { className: "kb-topic-actions" }, pill(`${totalDocs} docs`, "info"))
  );

  const topicRows = state.kbCollections.map((/** @type {any} */ c) => {
    const isActive = state.kbActiveTopic === c.name;
    const toggleBtn = el(
      "button",
      {
        type: "button",
        className: "btn btn-secondary btn-sm",
        onClick: async (e) => {
          e.stopPropagation();
          try {
            await api.updateKnowledgeCollection(c.name, { enabled: !c.enabled });
            await loadKBControlCenterData();
          } catch (err) {
            showToast(err instanceof Error ? err.message : "Could not toggle topic", "err");
          }
        },
      },
      c.enabled === false ? "Paused" : "Active"
    );
    const delBtn = el(
      "button",
      {
        type: "button",
        className: "session-icon-btn",
        title: "Delete topic",
        onClick: async (e) => {
          e.stopPropagation();
          if (!window.confirm(`Delete Topic Knowledge Base "${c.display_name || c.name}"?`)) return;
          try {
            await api.deleteKnowledgeCollection(c.name);
            if (state.kbActiveTopic === c.name) state.kbActiveTopic = "";
            showToast(`Deleted topic "${c.display_name || c.name}".`, "ok");
            await loadKBControlCenterData();
          } catch (err) {
            showToast(err instanceof Error ? err.message : "Could not delete topic", "err");
          }
        },
      },
      "×"
    );
    return el(
      "div",
      {
        className: `kb-topic-row${isActive ? " active" : ""}`,
        onClick: () => {
          state.kbActiveTopic = c.name;
          /** @type {HTMLInputElement} */ (byId("kbcc-web-collection")).value = c.name;
          /** @type {HTMLInputElement} */ (byId("kbcc-note-collection")).value = c.name;
          /** @type {HTMLInputElement} */ (byId("kbcc-folder-collection")).value = c.name;
          /** @type {HTMLInputElement} */ (byId("kbcc-intake-collection")).value = c.name;
          void loadKBControlCenterData();
        },
      },
      el(
        "div",
        { className: "kb-topic-main" },
        el("strong", null, c.display_name || c.name),
        c.description ? el("div", { className: "muted small" }, c.description) : null
      ),
      el(
        "div",
        { className: "kb-topic-actions" },
        pill(`${c.document_count || 0} docs`, "purple"),
        toggleBtn,
        delBtn
      )
    );
  });

  replaceChildren(wrap, allRow, ...topicRows);
}

async function loadConnectionsQuiet() {
  try {
    const [credRes, wgRes] = await Promise.all([
      api.listCredentials(),
      api.wireguardStatus().catch(() => ({ wireguard: null })),
    ]);
    state.credentials = credRes.credentials || [];
    state.wireguard = wgRes?.wireguard || null;
    updateConnectionsBadge();
    renderKBCCCredentials();
  } catch {}
}

async function loadConnectionsData() {
  try {
    const [credRes, wgRes] = await Promise.all([
      api.listCredentials(),
      api.wireguardStatus().catch(() => ({ wireguard: null })),
    ]);
    state.credentials = credRes.credentials || [];
    state.wireguard = wgRes?.wireguard || null;
    updateConnectionsBadge();
    renderKBCCCredentials();
    const ifEl = /** @type {HTMLInputElement} */ (byId("kbcc-wg-ifname"));
    if (ifEl && !ifEl.dataset.userEdited) {
      ifEl.value = nextAvailableWGName();
    }
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load Connections state", "err");
  }
}

function nextAvailableWGName() {
  const taken = new Set();
  for (const i of state.wireguard?.interfaces || []) {
    if (i.name) taken.add(i.name);
  }
  for (const c of state.credentials || []) {
    if (c.kind === "wireguard_iface" && c.endpoint) taken.add(c.endpoint);
  }
  for (let n = 0; n < 20; n++) {
    const cand = `romy-wg${n}`;
    if (!taken.has(cand)) return cand;
  }
  return "romy-wg0";
}

function updateConnectionsBadge() {
  const activeSplit = (state.wireguard?.interfaces || []).filter(
    (i) => i.up && !i.is_default_route && i.addresses?.length > 0
  );
  const label = activeSplit.length > 0 ? `${activeSplit.length} UP` : String(state.credentials.length);
  const sideBadge = document.getElementById("sidebar-conn-count");
  if (sideBadge) sideBadge.textContent = label;
  const topBadge = document.getElementById("topbar-conn-count");
  if (topBadge) topBadge.textContent = label;
}

function renderKBCCCredentials() {
  const selectEl = /** @type {HTMLSelectElement} */ (byId("kbcc-web-cred"));
  const prevCred = selectEl.value;
  const wgHintEl = byId("kbcc-wg-status-hint");
  const wgIfaces = state.wireguard?.interfaces || [];
  const activeWG = wgIfaces.filter((i) => i.up && i.addresses?.length > 0);
  const activeSplitWG = activeWG.filter((i) => !i.is_default_route);
  updateConnectionsBadge();

  wgHintEl.textContent =
    state.wireguard?.hint ||
    "Direct routing active. Open ☍ Connections to add hide.me split-tunnel WireGuard routes.";

  // Populate Outbound Route dropdown in Knowledge Bases
  const routeOptions = [el("option", { value: "" }, "Direct (local host network)")];
  if (activeSplitWG.length >= 2) {
    routeOptions.push(
      el(
        "option",
        { value: "wg-pool:auto" },
        `Auto Split-Tunnel Pool (${activeSplitWG.length} active routes · round-robin · fail-closed)`
      )
    );
  }
  for (const iface of activeWG) {
    routeOptions.push(
      el(
        "option",
        { value: `wg-live:${iface.name}` },
        `WireGuard (live): ${iface.name} · ${iface.addresses[0]}${iface.is_default_route ? " · host default" : " · split-tunnel"}`
      )
    );
  }
  for (const c of state.credentials) {
    if (c.kind === "wireguard_iface") {
      routeOptions.push(
        el("option", { value: c.id }, `${c.name} (WireGuard iface: ${c.endpoint} · fail-closed)`)
      );
    } else if (c.kind === "socks5_proxy" || c.kind === "http_proxy") {
      routeOptions.push(
        el("option", { value: c.id }, `${c.name} (${c.provider} · ${c.endpoint || c.kind})`)
      );
    }
  }
  replaceChildren(selectEl, ...routeOptions);
  if (prevCred && Array.from(selectEl.options).some((opt) => opt.value === prevCred)) {
    selectEl.value = prevCred;
  } else if (!prevCred && activeSplitWG.length >= 2) {
    selectEl.value = "wg-pool:auto";
  } else if (!prevCred && activeWG.length > 0) {
    selectEl.value = `wg-live:${activeWG[0].name}`;
  }

  // Render Live Active Split-Tunnel WireGuard Pool card inside Connections view
  const autoBadge = byId("conn-wg-autosync-badge");
  const autoOn = Boolean(state.wireguard?.auto_sync_active);
  const pending = state.wireguard?.pending_staged || 0;
  autoBadge.textContent = autoOn
    ? "auto-sync: ON"
    : pending > 0
    ? `${pending} staged · run wg-sync`
    : "auto-sync: manual";
  autoBadge.className = autoOn ? "pill pill-ok" : pending > 0 ? "pill pill-warn" : "pill pill-unknown";

  const syncNoteEl = byId("conn-wg-sync-note");
  if (state.wireguard?.last_sync_note) {
    syncNoteEl.textContent = `Last sync: ${state.wireguard.last_sync_note}`;
    syncNoteEl.classList.remove("hidden");
  } else {
    syncNoteEl.classList.add("hidden");
  }

  const poolBadge = byId("conn-wg-pool-badge");
  poolBadge.textContent = `${activeSplitWG.length} split-tunnel UP`;
  poolBadge.className = activeSplitWG.length > 0 ? "pill pill-ok" : "pill pill-warn";
  byId("conn-wg-summary").textContent =
    activeSplitWG.length >= 2
      ? `Multi-route pool ready (${activeSplitWG.length} simultaneous split-tunnel routes). Romy rotates outbound requests cleanly across them while keeping your workstation 100% off VPN.`
      : activeSplitWG.length === 1
      ? `1 split-tunnel WireGuard route active (${activeSplitWG[0].name}). Drop additional hide.me configs below to enable automatic multi-route pooling.`
      : state.wireguard?.hint || "No active split-tunnel WireGuard interfaces detected yet.";

  const liveWrap = byId("conn-wg-live-list");
  if (wgIfaces.length === 0) {
    replaceChildren(
      liveWrap,
      el("div", { className: "muted small" }, "No host WireGuard interfaces detected yet. Drop your hide.me .conf files below.")
    );
  } else {
    replaceChildren(
      liveWrap,
      ...wgIfaces.map((/** @type {any} */ iface) => {
        const isManaged = /^romy-wg\d{1,2}$/.test(iface.name || "");
        return el(
          "div",
          { className: "profile-item" },
          el(
            "div",
            { className: "status-row" },
            el("strong", null, iface.name),
            el(
              "div",
              { className: "connector-pills" },
              pill(iface.link_type || "wireguard", "info"),
              pill(
                iface.up && iface.addresses?.length > 0
                  ? iface.is_default_route
                    ? "UP · host default route!"
                    : "UP · split-tunnel ✓"
                  : "DOWN",
                iface.up && iface.addresses?.length > 0
                  ? iface.is_default_route
                    ? "warn"
                    : "ok"
                  : "warn"
              ),
              isManaged
                ? el(
                    "button",
                    {
                      type: "button",
                      className: iface.up && iface.addresses?.length > 0 ? "btn btn-secondary btn-sm" : "btn btn-primary btn-sm",
                      onClick: async (e) => {
                        const btn = /** @type {HTMLButtonElement} */ (e.currentTarget);
                        btn.disabled = true;
                        btn.textContent = "Connecting…";
                        try {
                          const res = await api.connectWireGuard({ interface: iface.name });
                          showToast(res.message || `Staged connect for ${iface.name}.`, "ok");
                          await loadConnectionsData();
                          if (res.auto_sync_active) pollConnectionsShortly();
                        } catch (err) {
                          showToast(err instanceof Error ? err.message : "Connect failed", "err");
                        } finally {
                          btn.disabled = false;
                        }
                      },
                    },
                    iface.up && iface.addresses?.length > 0 ? "↻ Reconnect" : "⚡ Connect"
                  )
                : null,
              isManaged
                ? el(
                    "button",
                    {
                      type: "button",
                      className: "btn btn-danger btn-sm",
                      onClick: async () => {
                        if (!window.confirm(`Tear down and remove ${iface.name}?`)) return;
                        try {
                          const res = await api.teardownWireGuard({ interface: iface.name });
                          showToast(res.message || `Staged teardown for ${iface.name}.`, "ok");
                          await loadConnectionsData();
                        } catch (err) {
                          showToast(err instanceof Error ? err.message : "Teardown failed", "err");
                        }
                      },
                    },
                    "Teardown"
                  )
                : null
            )
          ),
          el(
            "div",
            { className: "muted small", style: "margin-top:4px;" },
            `${(iface.addresses || []).join(", ") || "no IP"} · MTU ${iface.mtu || "—"}`
          )
        );
      })
    );
  }

  byId("conn-routes-count").textContent = `${state.credentials.length} saved`;
  const listWrap = byId("kbcc-cred-list");
  if (state.credentials.length === 0) {
    replaceChildren(
      listWrap,
      el(
        "div",
        { className: "muted small" },
        activeWG.length > 0
          ? `Live host WireGuard interface(s) detected (${activeWG.map((i) => i.name).join(", ")}) — ready in Knowledge Bases, or save named profiles with tunnel DNS below.`
          : "No saved outbound routes or proxy credentials yet."
      )
    );
    return;
  }

  replaceChildren(
    listWrap,
    ...state.credentials.map((/** @type {any} */ c) => {
      const isWG = c.kind === "wireguard_iface";
      const liveMatch = isWG ? wgIfaces.find((i) => i.name === c.endpoint) : null;
      return el(
        "div",
        { className: "profile-item" },
        el(
          "div",
          { className: "status-row" },
          el("strong", null, c.name),
          el(
            "div",
            { className: "connector-pills" },
            pill(c.provider || "custom", "purple"),
            pill(
              isWG ? "WireGuard" : c.kind === "socks5_proxy" ? "SOCKS5" : c.kind === "http_proxy" ? "HTTP Proxy" : c.kind,
              "info"
            ),
            isWG
              ? pill(
                  liveMatch && liveMatch.up && liveMatch.addresses?.length > 0
                    ? liveMatch.is_default_route
                      ? "UP · host default route!"
                      : "UP · split-tunnel ✓"
                    : "tunnel DOWN",
                  liveMatch && liveMatch.up && liveMatch.addresses?.length > 0
                    ? liveMatch.is_default_route
                      ? "warn"
                      : "ok"
                    : "warn"
                )
              : c.has_secret
              ? pill("secret encrypted", "ok")
              : pill("no password", "unknown")
          )
        ),
        el(
          "div",
          { className: "muted small", style: "margin-top:4px;" },
          isWG
            ? `interface: ${c.endpoint}` +
                (liveMatch && liveMatch.addresses?.length > 0 ? ` · ${liveMatch.addresses[0]}` : "") +
                (c.tunnel_dns ? ` · DNS: ${c.tunnel_dns}` : " · DNS: in-tunnel") +
                " · fail-closed"
            : `${c.endpoint || "—"}` + (c.username ? ` · user: ${c.username}` : "")
        ),
        el(
          "div",
          { style: "display:flex;gap:8px;margin-top:8px;flex-wrap:wrap;" },
          isWG && /^romy-wg\d{1,2}$/.test(c.endpoint || "")
            ? el(
                "button",
                {
                  type: "button",
                  className: liveMatch && liveMatch.up && liveMatch.addresses?.length > 0 ? "btn btn-secondary btn-sm" : "btn btn-primary btn-sm",
                  onClick: async (e) => {
                    const btn = /** @type {HTMLButtonElement} */ (e.currentTarget);
                    btn.disabled = true;
                    btn.textContent = "Connecting…";
                    try {
                      const res = await api.connectWireGuard({ interface: c.endpoint });
                      showToast(res.message || `Connecting ${c.endpoint}…`, "ok");
                      await loadConnectionsData();
                      if (res.auto_sync_active) pollConnectionsShortly();
                    } catch (err) {
                      showToast(err instanceof Error ? err.message : "Connect failed", "err");
                    } finally {
                      btn.disabled = false;
                    }
                  },
                },
                liveMatch && liveMatch.up && liveMatch.addresses?.length > 0 ? "↻ Reconnect" : "⚡ Connect"
              )
            : null,
          el(
            "button",
            {
              type: "button",
              className: "btn btn-secondary btn-sm",
              onClick: async (e) => {
                const btn = /** @type {HTMLButtonElement} */ (e.currentTarget);
                btn.disabled = true;
                btn.textContent = "Testing…";
                try {
                  const res = await api.testCredential(c.id);
                  showToast(res.message || "Route test succeeded.", "ok");
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Route test failed", "err");
                } finally {
                  btn.disabled = false;
                  btn.textContent = "Test Connection";
                }
              },
            },
            "Test Connection"
          ),
          el(
            "button",
            {
              type: "button",
              className: "btn btn-danger btn-sm",
              onClick: async () => {
                if (!window.confirm(`Remove stored route "${c.name}"?`)) return;
                try {
                  await api.deleteCredential(c.id);
                  showToast(`Removed route "${c.name}".`, "ok");
                  await loadConnectionsData();
                } catch (err) {
                  showToast(err instanceof Error ? err.message : "Could not delete route", "err");
                }
              },
            },
            "Remove"
          )
        )
      );
    })
  );
}

function renderKBWebPreview() {
  const box = byId("kbcc-web-preview-box");
  const p = state.webPreview;
  if (!p) {
    box.classList.add("hidden");
    replaceChildren(box);
    return;
  }
  box.classList.remove("hidden");
  const sampleItems = (p.sample_links || []).map((/** @type {string} */ u) => el("li", null, u));
  const rawTransport = p.transport || "direct";
  const shortTransport = rawTransport.length > 34
    ? rawTransport.replace(/\s*\(([^)]+)\)/, (_, inner) => {
        const m = inner.match(/^(\d+\s+routes)/);
        return m ? ` · ${m[1]}` : "";
      })
    : rawTransport;
  replaceChildren(
    box,
    el(
      "div",
      { className: "status-row", style: "flex-wrap:wrap;gap:6px;" },
      el("strong", null, p.seed_title || p.host),
      el(
        "div",
        { className: "connector-pills" },
        pill(p.robots_allowed ? "robots.txt: allowed" : "robots.txt: DISALLOWED", p.robots_allowed ? "ok" : "err"),
        el("span", { className: "pill pill-info", title: rawTransport }, `route: ${shortTransport}`),
        pill(`jitter: ${(p.effective_min_delay_ms / 1000).toFixed(1)}–${(p.effective_max_delay_ms / 1000).toFixed(1)}s`, "purple")
      )
    ),
    el(
      "div",
      { className: "muted small" },
      `Scope: ${p.scope}` +
        (p.path_prefix ? ` (${p.path_prefix})` : "") +
        ` · Discovered ${p.in_scope_links || 0} in-scope link(s) on seed page` +
        (p.robots_crawl_delay_sec > 0 ? ` · robots Crawl-delay: ${p.robots_crawl_delay_sec}s` : "")
    ),
    p.warning ? el("div", { className: "banner-warn" }, p.warning) : null,
    sampleItems.length > 0 ? el("ul", { className: "kb-preview-links" }, ...sampleItems) : null
  );
}

function renderKBWebJobs() {
  const wrap = byId("kbcc-web-jobs-list");
  byId("kbcc-web-jobs-count").textContent = `${state.webCrawlJobs.length} job(s)`;
  const subJobsEl = document.getElementById("kb-subtab-jobs-count");
  if (subJobsEl) {
    const activeCnt = state.webCrawlJobs.filter((v) => v.job?.status === "queued" || v.job?.status === "running").length;
    subJobsEl.textContent = activeCnt > 0 ? `${activeCnt} running` : String(state.webCrawlJobs.length);
  }
  if (state.webCrawlJobs.length === 0) {
    replaceChildren(wrap, el("div", { className: "muted small" }, "No web absorptions run yet. Queue progress, logs, and cancel controls live in Settings & Jobs."));
    return;
  }
  const activeWeb = state.webCrawlJobs.filter((v) => v.job?.status === "queued" || v.job?.status === "running");
  const latestW = state.webCrawlJobs[0]?.job || {};
  replaceChildren(
    wrap,
    el(
      "div",
      { className: "muted small" },
      activeWeb.length > 0
        ? `${activeWeb.length} active web absorption(s) running · Latest: ${latestW.name || "Web absorption"} — ${latestW.message || latestW.status}`
        : `${state.webCrawlJobs.length} web absorption(s) recorded · Latest: ${latestW.name || "Web absorption"} (${latestW.status || "done"})`
    )
  );
}

function renderKBSearchResults() {
  const wrap = byId("kbcc-search-results");
  const clearBtn = byId("kbcc-search-clear-btn");
  if (!state.kbSearchQuery) {
    wrap.classList.add("hidden");
    clearBtn.classList.add("hidden");
    replaceChildren(wrap);
    return;
  }
  wrap.classList.remove("hidden");
  clearBtn.classList.remove("hidden");

  if (state.kbSearchHits.length === 0) {
    replaceChildren(wrap, el("div", { className: "muted small" }, `No matching excerpts found for "${state.kbSearchQuery}".`));
    return;
  }
  replaceChildren(
    wrap,
    ...state.kbSearchHits.map((/** @type {any} */ h) =>
      el(
        "div",
        { className: "kb-hit-card" },
        el(
          "div",
          { className: "status-row" },
          el(
            "button",
            {
              type: "button",
              className: "kb-doc-title-link",
              onClick: () => {
                if (h.document_id) void openKBDocumentModal(h.document_id);
              },
            },
            h.title || "Document"
          ),
          el(
            "div",
            { className: "connector-pills" },
            pill(h.collection || "general", "purple"),
            pill(`v${h.version || 1} · sec ${(h.chunk_index ?? 0) + 1}`, "info"),
            h.document_id
              ? el(
                  "button",
                  {
                    type: "button",
                    className: "btn btn-sm",
                    onClick: () => void openKBDocumentModal(h.document_id),
                  },
                  "👁 Inspect"
                )
              : null
          )
        ),
        h.citation ? el("div", { className: "muted small" }, h.citation) : null,
        h.source_ref && /^https?:\/\//i.test(h.source_ref)
          ? el("div", { className: "small" }, el("a", { href: h.source_ref, target: "_blank", rel: "noreferrer", className: "md-link" }, h.source_ref))
          : null,
        el("div", { className: "kb-hit-excerpt" }, h.excerpt || "")
      )
    )
  );
}

function renderKBCCDocs() {
  const wrap = byId("kbcc-docs-body");
  const titleEl = byId("kbcc-docs-title");
  const countEl = byId("kbcc-docs-count");
  titleEl.textContent = state.kbActiveTopic
    ? `Curated Documents — ${state.kbActiveTopic}`
    : "Curated Documents — All Topics";

  const filter = state.kbDocsFilter.trim().toLowerCase();
  const visible = filter
    ? state.kbDocs.filter((d) =>
        `${d.title || ""} ${d.collection || ""} ${d.source_ref || ""} ${d.excerpt || ""}`
          .toLowerCase()
          .includes(filter)
      )
    : state.kbDocs;

  countEl.textContent = filter ? `${visible.length}/${state.kbDocs.length} docs` : `${state.kbDocs.length} doc(s)`;

  if (visible.length === 0) {
    replaceChildren(
      wrap,
      el(
        "div",
        { className: "empty-state" },
        filter
          ? "No documents match your filter."
          : "No documents in this Topic Knowledge Base yet. Drop a web link on the left or add a manual note above."
      )
    );
    return;
  }

  replaceChildren(
    wrap,
    el(
      "table",
      null,
      el(
        "thead",
        null,
        el(
          "tr",
          null,
          el("th", null, "Title & Source"),
          el("th", null, "Topic"),
          el("th", null, "Ver"),
          el("th", null, "Excerpt"),
          el("th", null, "")
        )
      ),
      el(
        "tbody",
        null,
        ...visible.map((/** @type {any} */ d) => {
          const isVividAsset = typeof d.source_ref === "string" && d.source_ref.startsWith("/api/v1/knowledge/assets/");
          const sourceNode =
            d.source_type === "web" && d.source_ref
              ? el(
                  "div",
                  { className: "small" },
                  el(
                    "a",
                    {
                      href: d.source_ref,
                      target: "_blank",
                      rel: "noreferrer",
                      className: "md-link",
                    },
                    d.source_ref
                  )
                )
              : isVividAsset
              ? el(
                  "div",
                  { style: "display:flex;align-items:center;gap:8px;margin-top:4px;" },
                  el("img", {
                    src: d.source_ref.includes("?") ? d.source_ref : `${d.source_ref}?variant=preview`,
                    alt: d.title,
                    style: "width:42px;height:42px;object-fit:cover;border-radius:6px;border:1px solid var(--border);",
                    onError: (e) => { /** @type {HTMLElement} */ (e.currentTarget).style.display = "none"; },
                  }),
                  el("a", { href: d.source_ref.split("?")[0], target: "_blank", rel: "noreferrer", className: "md-link small" }, "Open Vivid File")
                )
              : el("div", { className: "muted small" }, d.source_ref || d.source_type || "note");

          return el(
            "tr",
            null,
            el(
              "td",
              null,
              el(
                "button",
                {
                  type: "button",
                  className: "kb-doc-title-link",
                  title: "Open full document viewer & version history",
                  onClick: () => void openKBDocumentModal(d.id),
                },
                d.title
              ),
              sourceNode
            ),
            el("td", null, pill(d.collection || "general", "purple")),
            el("td", { className: "small" }, `v${d.current_version || 1}`),
            el("td", { className: "small muted" }, d.excerpt || ""),
            el(
              "td",
              { style: "white-space:nowrap;display:flex;gap:6px;" },
              el(
                "button",
                {
                  type: "button",
                  className: "btn btn-sm btn-primary",
                  title: "Inspect full Markdown, Vision v1/v2 versions & vivid media preview",
                  onClick: () => void openKBDocumentModal(d.id),
                },
                "👁 View"
              ),
              el(
                "button",
                {
                  type: "button",
                  className: "btn btn-sm",
                  title: "Auto-translate foreign document to English (immutable new version)",
                  onClick: async () => {
                    try {
                      const res = await api.translateKnowledgeDocument(d.id);
                      showToast(`Queued English translation (${res.detected_language} → EN) on ${res.job?.model || "CUDA"}.`, "ok");
                      void loadKBControlCenterData();
        void loadUnifiedJobs(true);
                    } catch (err) {
                      showToast(err instanceof Error ? err.message : "Could not queue translation", "err");
                    }
                  },
                },
                "🌐 EN"
              ),
              el(
                "button",
                {
                  type: "button",
                  className: "btn btn-danger btn-sm",
                  onClick: async () => {
                    if (!window.confirm(`Remove "${d.title}" from Knowledge Base?`)) return;
                    try {
                      await api.deleteKnowledgeDocument(d.id);
                      showToast(`Removed "${d.title}".`, "ok");
                      await loadKBControlCenterData();
                    } catch (err) {
                      showToast(err instanceof Error ? err.message : "Could not remove document", "err");
                    }
                  },
                },
                "Remove"
              )
            )
          );
        })
      )
    )
  );
}

/* ==================== VISUAL / MEDIA GALLERY & DOCUMENT VIEWER MODAL ==================== */

function classifyAssetCategory(a) {
  const mime = String(a?.mime_type || "").toLowerCase();
  const cat = String(a?.category || "").toLowerCase();
  const fn = String(a?.filename || "").toLowerCase();
  if (cat === "image" || mime.startsWith("image/")) return "image";
  if (cat === "pdf" || mime === "application/pdf" || fn.endsWith(".pdf")) return "pdf";
  if (cat === "cad" || cat === "3d" || mime === "model/stl" || fn.endsWith(".stl")) return "cad";
  return "document";
}

function assetCategoryBadge(cat) {
  switch (cat) {
    case "image": return "🖼 Image";
    case "pdf": return "📄 PDF";
    case "cad": return "🧊 3D STL";
    default: return "📑 Doc";
  }
}

async function loadKBGalleryData() {
  try {
    const res = await api.knowledgeAssets(state.kbActiveTopic, "");
    state.kbAssets = res.assets || [];
    renderKBGallery();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load Visual Gallery", "err");
  }
}

function renderKBGallery() {
  const countBadge = document.getElementById("kb-subtab-gallery-count");
  if (countBadge) countBadge.textContent = String(state.kbAssets.length);

  const grid = document.getElementById("kb-gallery-grid");
  const summaryEl = document.getElementById("kb-gallery-summary");
  if (!grid) return;

  const catFilter = state.kbGalleryCategory || "all";
  const q = (state.kbGallerySearch || "").trim().toLowerCase();

  const filtered = state.kbAssets.filter((a) => {
    const kind = classifyAssetCategory(a);
    if (catFilter !== "all" && kind !== catFilter) return false;
    if (q) {
      const hay = `${a.filename || ""} ${a.document_title || ""} ${a.collection || ""} ${a.mime_type || ""} ${a.category || ""}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  if (summaryEl) {
    const scope = state.kbActiveTopic ? `Topic: ${state.kbActiveTopic}` : "All Topics";
    summaryEl.textContent = `${filtered.length} of ${state.kbAssets.length} vivid media asset(s) · ${scope}`;
  }

  if (filtered.length === 0) {
    replaceChildren(
      grid,
      el(
        "div",
        { className: "empty-state", style: "grid-column:1 / -1;" },
        state.kbAssets.length === 0
          ? "No vivid visual assets preserved yet. Drop images, PDFs, or 3D STL files in '✎ Drop Files / Add Note' to build your Visual Gallery."
          : "No visual assets match the current filter."
      )
    );
    return;
  }

  replaceChildren(
    grid,
    ...filtered.map((a) => {
      const kind = classifyAssetCategory(a);
      const thumbSrc = a.preview_url || (kind === "image" ? a.asset_url : "");
      const iconText = kind === "pdf" ? "📄" : kind === "cad" ? "🧊" : kind === "image" ? "🖼" : "📑";
      const openItem = () => {
        if (a.document_id) {
          void openKBDocumentModal(a.document_id, a);
        } else {
          openKBAssetLightbox(a);
        }
      };

      const thumbChildren = [];
      if (thumbSrc) {
        thumbChildren.push(
          el("img", {
            src: thumbSrc,
            alt: a.document_title || a.filename || "Asset preview",
            loading: "lazy",
            onError: (e) => {
              const img = /** @type {HTMLImageElement} */ (e.currentTarget);
              img.style.display = "none";
            },
          })
        );
      } else {
        thumbChildren.push(el("div", { className: "kb-gallery-thumb-icon" }, iconText));
      }
      thumbChildren.push(el("span", { className: "kb-gallery-badge" }, assetCategoryBadge(kind)));

      return el(
        "div",
        { className: "kb-gallery-card" },
        el("div", { className: "kb-gallery-thumb", onClick: openItem }, ...thumbChildren),
        el(
          "div",
          { className: "kb-gallery-info" },
          el(
            "div",
            { className: "kb-gallery-title", onClick: openItem, title: a.filename || a.document_title },
            a.document_title || a.filename || a.id
          ),
          el(
            "div",
            { className: "kb-gallery-meta" },
            a.collection ? pill(a.collection, "purple") : null,
            a.current_version ? pill(`v${a.current_version}`, "info") : null,
            a.original_bytes ? el("span", null, formatBytes(a.original_bytes)) : null
          ),
          el(
            "div",
            { className: "kb-gallery-actions" },
            el(
              "button",
              { type: "button", className: "btn btn-sm btn-primary", onClick: openItem },
              a.document_id ? "👁 Inspect Doc" : "👁 Preview"
            ),
            el(
              "a",
              {
                href: a.asset_url,
                target: "_blank",
                rel: "noreferrer",
                className: "btn btn-sm btn-secondary",
              },
              "⬇ Original"
            )
          )
        )
      );
    })
  );
}

function getActiveModalVersion() {
  const doc = state.kbDocModal.doc;
  const versions = Array.isArray(doc?.versions) ? doc.versions : [];
  if (versions.length === 0) return null;
  const match = versions.find((v) => v.version === state.kbDocModal.activeVersion);
  return match || versions[versions.length - 1];
}

async function openKBDocumentModal(docId, fallbackAsset = null) {
  state.kbDocModal = {
    open: true,
    loading: true,
    doc: null,
    asset: fallbackAsset,
    activeVersion: 0,
    compareVersion: null,
    showRaw: false,
    showPDFEmbed: false,
    showSTL3D: false,
  };
  const modal = document.getElementById("kb-doc-modal");
  if (modal) modal.classList.remove("hidden");
  renderKBDocModal();

  try {
    const res = await api.knowledgeDocument(docId);
    const doc = res.document;
    const versions = Array.isArray(doc?.versions) ? doc.versions : [];
    const latestVer = versions.length > 0 ? versions[versions.length - 1].version : (doc?.current_version || 1);
    const asset = res.asset || fallbackAsset || null;
    state.kbDocModal.loading = false;
    state.kbDocModal.doc = doc;
    state.kbDocModal.asset = asset;
    state.kbDocModal.activeVersion = latestVer;
    renderKBDocModal();
  } catch (err) {
    state.kbDocModal.loading = false;
    showToast(err instanceof Error ? err.message : "Failed to load document", "err");
    closeKBDocModal();
  }
}

function openKBAssetLightbox(asset) {
  state.kbDocModal = {
    open: true,
    loading: false,
    doc: {
      id: "",
      title: asset.document_title || asset.filename || asset.id,
      collection: asset.collection || "general",
      source_type: "asset",
      source_ref: asset.asset_url,
      current_version: asset.current_version || 1,
      versions: [],
    },
    asset,
    activeVersion: 1,
    compareVersion: null,
    showRaw: false,
    showPDFEmbed: classifyAssetCategory(asset) === "pdf",
    showSTL3D: classifyAssetCategory(asset) === "cad",
  };
  const modal = document.getElementById("kb-doc-modal");
  if (modal) modal.classList.remove("hidden");
  renderKBDocModal();
}

function closeKBDocModal() {
  state.kbDocModal.open = false;
  const modal = document.getElementById("kb-doc-modal");
  if (modal) modal.classList.add("hidden");
}

function renderKBDocModal() {
  const m = state.kbDocModal;
  const titleEl = document.getElementById("kb-doc-modal-title");
  const topicEl = document.getElementById("kb-doc-modal-topic");
  const verBadgeEl = document.getElementById("kb-doc-modal-ver-badge");
  const metaEl = document.getElementById("kb-doc-modal-meta");
  const versionsBar = document.getElementById("kb-doc-modal-versions");
  const mediaWrap = document.getElementById("kb-doc-modal-media");
  const contentWrap = document.getElementById("kb-doc-modal-content");
  const rawBtn = document.getElementById("kb-doc-modal-raw-btn");
  const translateBtn = document.getElementById("kb-doc-modal-translate-btn");
  if (!titleEl || !contentWrap) return;

  if (rawBtn) {
    rawBtn.classList.toggle("btn-primary", !!m.showRaw);
    rawBtn.textContent = m.showRaw ? "✦ Rendered" : "{ } Raw";
  }

  if (m.loading) {
    titleEl.textContent = "Loading document…";
    if (topicEl) replaceChildren(topicEl);
    if (verBadgeEl) replaceChildren(verBadgeEl);
    if (metaEl) metaEl.textContent = "";
    if (versionsBar) versionsBar.classList.add("hidden");
    if (mediaWrap) mediaWrap.classList.add("hidden");
    replaceChildren(contentWrap, el("div", { className: "empty-state" }, "Loading immutable document versions and vivid previews…"));
    return;
  }

  const doc = m.doc;
  const asset = m.asset;
  if (!doc) return;

  titleEl.textContent = doc.title || "Untitled Document";
  if (topicEl) replaceChildren(topicEl, pill(doc.collection || "general", "purple"));
  if (verBadgeEl) replaceChildren(verBadgeEl, pill(`v${m.activeVersion || doc.current_version || 1}`, "info"));
  if (translateBtn) translateBtn.classList.toggle("hidden", !doc.id);

  if (metaEl) {
    const parts = [];
    if (doc.source_type) parts.push(`Source: ${doc.source_type}`);
    if (doc.updated_at) parts.push(`Updated: ${new Date(doc.updated_at).toLocaleString()}`);
    if (Array.isArray(doc.tags) && doc.tags.length > 0) parts.push(`Tags: ${doc.tags.join(", ")}`);
    const metaNodes = [el("span", null, parts.join(" · "))];
    if (doc.source_ref && /^https?:\/\//i.test(doc.source_ref)) {
      metaNodes.push(
        el("span", null, " · "),
        el("a", { href: doc.source_ref, target: "_blank", rel: "noreferrer", className: "md-link" }, doc.source_ref)
      );
    }
    replaceChildren(metaEl, ...metaNodes);
  }

  const versions = Array.isArray(doc.versions) ? doc.versions : [];
  if (versionsBar) {
    if (versions.length > 0) {
      versionsBar.classList.remove("hidden");
      const btns = versions.map((v) => {
        const note = v.change_note || v.provenance || (v.version === 1 ? "Initial capture" : `Revision ${v.version}`);
        const shortNote = note.length > 38 ? `${note.slice(0, 35)}…` : note;
        const isActive = v.version === m.activeVersion;
        return el(
          "button",
          {
            type: "button",
            className: `romy-ver-btn${isActive ? " active" : ""}`,
            title: `${note}${v.created_at ? " · " + new Date(v.created_at).toLocaleString() : ""}`,
            onClick: () => {
              state.kbDocModal.activeVersion = v.version;
              if (state.kbDocModal.compareVersion === v.version) {
                state.kbDocModal.compareVersion = null;
              }
              renderKBDocModal();
            },
          },
          el("strong", null, `v${v.version}`),
          el("span", { className: "muted" }, shortNote)
        );
      });

      if (versions.length >= 2) {
        const otherVer = versions.find((v) => v.version !== m.activeVersion)?.version || versions[0].version;
        const comparing = m.compareVersion !== null;
        btns.push(
          el(
            "button",
            {
              type: "button",
              className: `btn btn-sm${comparing ? " btn-primary" : ""}`,
              style: "margin-left:auto;",
              onClick: () => {
                state.kbDocModal.compareVersion = comparing ? null : otherVer;
                renderKBDocModal();
              },
            },
            comparing ? `✕ Exit Compare (v${m.compareVersion})` : `⇄ Compare v${otherVer} vs v${m.activeVersion}`
          )
        );
      }
      replaceChildren(versionsBar, ...btns);
    } else {
      versionsBar.classList.add("hidden");
    }
  }

  if (mediaWrap) {
    if (asset) {
      mediaWrap.classList.remove("hidden");
      const kind = classifyAssetCategory(asset);
      const controls = [
        el(
          "div",
          { style: "display:flex;align-items:center;gap:8px;flex-wrap:wrap;" },
          pill(assetCategoryBadge(kind), "info"),
          el("strong", { className: "small" }, asset.filename || asset.id),
          asset.original_bytes ? el("span", { className: "muted small" }, formatBytes(asset.original_bytes)) : null
        ),
        el(
          "div",
          { style: "display:flex;gap:6px;flex-wrap:wrap;" },
          kind === "pdf"
            ? el(
                "button",
                {
                  type: "button",
                  className: `btn btn-sm${m.showPDFEmbed ? " btn-primary" : ""}`,
                  onClick: () => {
                    state.kbDocModal.showPDFEmbed = !state.kbDocModal.showPDFEmbed;
                    renderKBDocModal();
                  },
                },
                m.showPDFEmbed ? "🖼 Show Thumbnail" : "📄 Open Inline PDF Reader"
              )
            : null,
          kind === "cad"
            ? el(
                "button",
                {
                  type: "button",
                  className: `btn btn-sm${m.showSTL3D ? " btn-primary" : ""}`,
                  onClick: () => {
                    state.kbDocModal.showSTL3D = !state.kbDocModal.showSTL3D;
                    renderKBDocModal();
                  },
                },
                m.showSTL3D ? "🖼 Show Ortho Preview" : "🧊 Interactive 3D Orbit"
              )
            : null,
          el(
            "a",
            {
              href: asset.asset_url,
              target: "_blank",
              rel: "noreferrer",
              className: "btn btn-sm btn-secondary",
            },
            "⬇ Open Original"
          )
        ),
      ];

      const stageNodes = [el("div", { className: "romy-modal-media-bar" }, ...controls)];

      if (kind === "pdf" && m.showPDFEmbed) {
        stageNodes.push(
          el("iframe", {
            src: asset.asset_url,
            className: "romy-modal-pdf-frame",
            title: asset.filename || "PDF Preview",
          })
        );
      } else if (kind === "cad" && m.showSTL3D) {
        const canvas = /** @type {HTMLCanvasElement} */ (
          el("canvas", { className: "stl-viewer-canvas", width: 760, height: 360 })
        );
        const hint = el("div", { className: "muted small" }, "Drag to orbit 3D STL mesh · Scroll to zoom");
        stageNodes.push(el("div", { className: "stl-viewer-wrap" }, canvas, hint));
        queueMicrotask(() => void mountSTLCanvasViewer(canvas, asset.asset_url, hint));
      } else if (asset.preview_url || kind === "image") {
        stageNodes.push(
          el("img", {
            src: kind === "image" ? asset.asset_url : asset.preview_url,
            alt: asset.filename || doc.title || "Media Preview",
            className: "romy-modal-preview-img",
          })
        );
      }
      replaceChildren(mediaWrap, ...stageNodes);
    } else {
      mediaWrap.classList.add("hidden");
      replaceChildren(mediaWrap);
    }
  }

  const activeVer = getActiveModalVersion();
  const renderBody = (text) =>
    m.showRaw
      ? el("pre", { className: "romy-modal-raw-pre" }, text || "(empty)")
      : renderMarkdown(text || "_No Markdown body recorded for this version._");

  if (m.compareVersion !== null && versions.length >= 2) {
    const leftVer = versions.find((v) => v.version === m.compareVersion) || versions[0];
    const rightVer = activeVer || versions[versions.length - 1];
    replaceChildren(
      contentWrap,
      el(
        "div",
        { className: "kb-doc-compare-grid" },
        el(
          "div",
          { className: "kb-doc-compare-pane" },
          el("div", { className: "muted small", style: "margin-bottom:8px;font-weight:600;" }, `v${leftVer.version} — ${leftVer.change_note || leftVer.provenance || "Earlier version"}`),
          renderBody(leftVer.content)
        ),
        el(
          "div",
          { className: "kb-doc-compare-pane" },
          el("div", { className: "muted small", style: "margin-bottom:8px;font-weight:600;" }, `v${rightVer.version} — ${rightVer.change_note || rightVer.provenance || "Selected version"}`),
          renderBody(rightVer.content)
        )
      )
    );
  } else if (activeVer) {
    replaceChildren(contentWrap, renderBody(activeVer.content));
  } else if (doc.excerpt) {
    replaceChildren(contentWrap, renderBody(doc.excerpt));
  } else {
    replaceChildren(contentWrap, el("div", { className: "muted small" }, "Standalone vivid visual asset (no linked Markdown document)."));
  }
}

/**
 * Pure vanilla-JS 3D STL Orbit Viewer (supports both binary and ASCII STL).
 * Renders flat-shaded directional lighting directly onto an HTML5 Canvas.
 * @param {HTMLCanvasElement} canvas
 * @param {string} url
 * @param {HTMLElement} statusEl
 */
async function mountSTLCanvasViewer(canvas, url, statusEl) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  statusEl.textContent = "Loading 3D STL mesh…";
  try {
    const resp = await fetch(url);
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
    const buf = await resp.arrayBuffer();
    const tris = parseSTLTriangles(buf);
    if (tris.length === 0) {
      statusEl.textContent = "No 3D triangles found in STL file.";
      return;
    }

    let minX = Infinity, minY = Infinity, minZ = Infinity;
    let maxX = -Infinity, maxY = -Infinity, maxZ = -Infinity;
    for (let i = 0; i < tris.length; i++) {
      const t = tris[i];
      for (let k = 0; k < 9; k += 3) {
        const x = t[k], y = t[k + 1], z = t[k + 2];
        if (x < minX) minX = x; if (x > maxX) maxX = x;
        if (y < minY) minY = y; if (y > maxY) maxY = y;
        if (z < minZ) minZ = z; if (z > maxZ) maxZ = z;
      }
    }
    const cx = (minX + maxX) / 2;
    const cy = (minY + maxY) / 2;
    const cz = (minZ + maxZ) / 2;
    const span = Math.max(maxX - minX, maxY - minY, maxZ - minZ) || 1;
    const inv = 1.7 / span;

    const stride = tris.length > 18000 ? Math.ceil(tris.length / 18000) : 1;
    const normTris = [];
    for (let i = 0; i < tris.length; i += stride) {
      const t = tris[i];
      normTris.push([
        (t[0] - cx) * inv, (t[1] - cy) * inv, (t[2] - cz) * inv,
        (t[3] - cx) * inv, (t[4] - cy) * inv, (t[5] - cz) * inv,
        (t[6] - cx) * inv, (t[7] - cy) * inv, (t[8] - cz) * inv,
      ]);
    }

    statusEl.textContent = `${tris.length.toLocaleString()} triangles (${(maxX - minX).toFixed(1)} × ${(maxY - minY).toFixed(1)} × ${(maxZ - minZ).toFixed(1)} units) · Drag to orbit · Scroll to zoom`;

    let yaw = 0.65;
    let pitch = 0.45;
    let zoom = 1.0;
    let dragging = false;
    let lastX = 0;
    let lastY = 0;

    const draw = () => {
      const w = canvas.width;
      const h = canvas.height;
      ctx.clearRect(0, 0, w, h);

      const cyaw = Math.cos(yaw), syaw = Math.sin(yaw);
      const cp = Math.cos(pitch), sp = Math.sin(pitch);
      const scale = Math.min(w, h) * 0.42 * zoom;
      const ox = w * 0.5;
      const oy = h * 0.5;

      const proj = new Array(normTris.length);
      for (let i = 0; i < normTris.length; i++) {
        const t = normTris[i];
        const rx0 = t[0] * cyaw - t[1] * syaw, ry0 = t[0] * syaw + t[1] * cyaw, rz0 = t[2];
        const y0 = ry0 * cp - rz0 * sp, z0 = ry0 * sp + rz0 * cp;

        const rx1 = t[3] * cyaw - t[4] * syaw, ry1 = t[3] * syaw + t[4] * cyaw, rz1 = t[5];
        const y1 = ry1 * cp - rz1 * sp, z1 = ry1 * sp + rz1 * cp;

        const rx2 = t[6] * cyaw - t[7] * syaw, ry2 = t[6] * syaw + t[7] * cyaw, rz2 = t[8];
        const y2 = ry2 * cp - rz2 * sp, z2 = ry2 * sp + rz2 * cp;

        const ux = rx1 - rx0, uy = y1 - y0, uz = z1 - z0;
        const vx = rx2 - rx0, vy = y2 - y0, vz = z2 - z0;
        const nx = uy * vz - uz * vy;
        const ny = uz * vx - ux * vz;
        const nz = ux * vy - uy * vx;
        const nl = Math.hypot(nx, ny, nz) || 1;
        const shade = Math.max(0.18, Math.min(1.0, (Math.abs((nx * 0.35 + ny * 0.45 + nz * 0.82) / nl) * 0.78) + 0.22));

        proj[i] = {
          z: (z0 + z1 + z2) / 3,
          x0: ox + rx0 * scale, y0: oy - y0 * scale,
          x1: ox + rx1 * scale, y1: oy - y1 * scale,
          x2: ox + rx2 * scale, y2: oy - y2 * scale,
          shade,
        };
      }
      proj.sort((a, b) => a.z - b.z);
      ctx.lineWidth = 0.4;
      for (let i = 0; i < proj.length; i++) {
        const p = proj[i];
        const r = Math.round(74 + 130 * p.shade);
        const g = Math.round(118 + 115 * p.shade);
        const b = Math.round(188 + 65 * p.shade);
        ctx.fillStyle = `rgb(${r},${g},${b})`;
        ctx.strokeStyle = `rgba(12,18,32,0.22)`;
        ctx.beginPath();
        ctx.moveTo(p.x0, p.y0);
        ctx.lineTo(p.x1, p.y1);
        ctx.lineTo(p.x2, p.y2);
        ctx.closePath();
        ctx.fill();
        ctx.stroke();
      }
    };

    canvas.addEventListener("pointerdown", (e) => {
      dragging = true;
      lastX = e.clientX;
      lastY = e.clientY;
      canvas.setPointerCapture(e.pointerId);
    });
    canvas.addEventListener("pointermove", (e) => {
      if (!dragging) return;
      const dx = e.clientX - lastX;
      const dy = e.clientY - lastY;
      lastX = e.clientX;
      lastY = e.clientY;
      yaw += dx * 0.012;
      pitch = Math.max(-1.45, Math.min(1.45, pitch + dy * 0.012));
      draw();
    });
    const endDrag = () => { dragging = false; };
    canvas.addEventListener("pointerup", endDrag);
    canvas.addEventListener("pointercancel", endDrag);
    canvas.addEventListener("wheel", (e) => {
      e.preventDefault();
      zoom = Math.max(0.35, Math.min(3.5, zoom * (e.deltaY > 0 ? 0.9 : 1.1)));
      draw();
    }, { passive: false });

    draw();
  } catch (err) {
    statusEl.textContent = `Could not render 3D STL: ${err instanceof Error ? err.message : String(err)}`;
  }
}

/** @param {ArrayBuffer} buf */
function parseSTLTriangles(buf) {
  const tris = [];
  if (buf.byteLength >= 84) {
    const dv = new DataView(buf);
    const count = dv.getUint32(80, true);
    if (84 + count * 50 === buf.byteLength) {
      let off = 84;
      for (let i = 0; i < count; i++) {
        off += 12;
        tris.push([
          dv.getFloat32(off, true), dv.getFloat32(off + 4, true), dv.getFloat32(off + 8, true),
          dv.getFloat32(off + 12, true), dv.getFloat32(off + 16, true), dv.getFloat32(off + 20, true),
          dv.getFloat32(off + 24, true), dv.getFloat32(off + 28, true), dv.getFloat32(off + 32, true),
        ]);
        off += 38;
      }
      return tris;
    }
  }
  const text = new TextDecoder("utf-8", { fatal: false }).decode(buf);
  const re = /vertex\s+([+-]?\d*\.?\d+(?:[eE][+-]?\d+)?)\s+([+-]?\d*\.?\d+(?:[eE][+-]?\d+)?)\s+([+-]?\d*\.?\d+(?:[eE][+-]?\d+)?)/g;
  const verts = [];
  let match;
  while ((match = re.exec(text)) !== null) {
    verts.push(parseFloat(match[1]), parseFloat(match[2]), parseFloat(match[3]));
    if (verts.length === 9) {
      tris.push(verts.splice(0, 9));
    }
  }
  return tris;
}

async function loadMemoryData() {
  try {
    const [stRes, recRes, qRes, kbRes, colRes] = await Promise.all([
      api.memoryStatus(),
      api.memoryRecords(state.memorySearch, state.memoryTier),
      api.curationQueue(""),
      api.knowledgeDocuments(""),
      api.knowledgeCollections(),
    ]);
    state.memoryStatus = stRes.memory || null;
    state.memoryRecords = recRes.records || [];
    state.memoryQueue = qRes.queue || [];
    state.kbDocs = kbRes.documents || [];
    state.kbCollections = colRes.collections || [];
    renderStudioKBTopicSelector();
    const totalCount = (state.memoryStatus?.total_records || 0) + state.kbDocs.length;
    byId("nav-memory-count").textContent = String(totalCount);
    renderMemoryView();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to load memory engine state", "err");
  }
}

async function loadMemoryRecordsOnly() {
  try {
    const recRes = await api.memoryRecords(state.memorySearch, state.memoryTier);
    state.memoryRecords = recRes.records || [];
    renderMemoryRecords();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Failed to filter memory records", "err");
  }
}

function renderMemoryView() {
  const layersWrap = byId("memory-layers-grid");
  const layers = state.memoryStatus?.layers || [];
  if (layers.length === 0) {
    replaceChildren(layersWrap, el("div", { className: "empty-state" }, "Memory engine status unavailable."));
  } else {
    replaceChildren(
      layersWrap,
      ...layers.map((/** @type {any} */ l) =>
        el(
          "div",
          { className: "memory-layer-card" },
          el(
            "div",
            { className: "status-row" },
            el("strong", null, `L${l.layer} · ${l.name}`),
            pill(l.active ? (l.volatile ? "volatile" : "active") : "inactive", l.active ? (l.volatile ? "info" : "ok") : "warn")
          ),
          el("div", { className: "small muted" }, l.medium || ""),
          el(
            "div",
            { className: "small" },
            `${l.record_count || 0} items · ${formatBytes(l.used_bytes || 0)}${l.max_bytes ? ` / ${formatBytes(l.max_bytes)}` : ""}`
          ),
          l.note ? el("div", { className: "muted small" }, l.note) : null
        )
      )
    );
  }

  // Curation queue
  const queueWrap = byId("memory-queue-body");
  const reviewItems = state.memoryQueue.filter((q) => q.status === "needs_review" || q.status === "pending");
  byId("memory-queue-summary").textContent = `${reviewItems.length} pending / review`;
  if (state.memoryQueue.length === 0) {
    replaceChildren(queueWrap, el("div", { className: "empty-state" }, "No curation backlog items yet. Active sessions consolidate automatically after idle intervals."));
  } else {
    replaceChildren(
      queueWrap,
      ...state.memoryQueue.slice(0, 8).map((/** @type {any} */ q) =>
        el(
          "div",
          { className: "profile-item" },
          el(
            "div",
            { className: "status-row" },
            el("strong", null, q.summary || q.job_kind),
            pill(q.status, q.status === "needs_review" ? "warn" : q.status === "completed" ? "ok" : "info")
          ),
          el("div", { className: "muted small" }, `Session: ${q.session_id || "—"} · Model: ${q.model_used || "deterministic"}`),
          q.status === "needs_review"
            ? el(
                "div",
                { style: "display:flex;gap:8px;margin-top:6px;" },
                el(
                  "button",
                  {
                    type: "button",
                    className: "btn btn-primary btn-sm",
                    onClick: async () => {
                      await api.reviewCurationJob(q.id, "approve");
                      showToast("Approved curation candidate.", "ok");
                      void loadMemoryData();
                    },
                  },
                  "Approve"
                ),
                el(
                  "button",
                  {
                    type: "button",
                    className: "btn btn-secondary btn-sm",
                    onClick: async () => {
                      await api.reviewCurationJob(q.id, "dismiss");
                      showToast("Dismissed curation candidate.", "info");
                      void loadMemoryData();
                    },
                  },
                  "Dismiss"
                )
              )
            : null
        )
      )
    );
  }

  renderMemoryRecords();

  // Topic Knowledge Bases chips
  const topicsWrap = byId("kb-topics-list");
  byId("kb-topics-summary").textContent = `${state.kbCollections.length} topic(s)`;
  if (state.kbCollections.length === 0) {
    replaceChildren(topicsWrap, el("span", { className: "muted small" }, "No Topic Knowledge Bases yet. Create one above to curate topic-specific notes and files."));
  } else {
    replaceChildren(
      topicsWrap,
      ...state.kbCollections.map((/** @type {any} */ c) =>
        el(
          "div",
          { className: "profile-item", style: "display:flex;align-items:center;gap:8px;padding:6px 10px;" },
          el("strong", null, c.display_name || c.name),
          pill(`${c.document_count || 0} docs`, "purple"),
          el(
            "button",
            {
              type: "button",
              className: "btn btn-secondary btn-sm",
              onClick: async () => {
                await api.updateKnowledgeCollection(c.name, { enabled: !c.enabled });
                void loadMemoryData();
              },
            },
            c.enabled ? "Active" : "Paused"
          )
        )
      )
    );
  }

  // Knowledge base docs
  const kbWrap = byId("kb-docs-body");
  byId("kb-docs-summary").textContent = `${state.kbDocs.length} document(s)`;
  if (state.kbDocs.length === 0) {
    replaceChildren(kbWrap, el("div", { className: "empty-state" }, "No Knowledge Base documents yet. Add notes above or promote confirmed knowledge from sessions."));
  } else {
    replaceChildren(
      kbWrap,
      el(
        "table",
        null,
        el(
          "thead",
          null,
          el(
            "tr",
            null,
            el("th", null, "Title"),
            el("th", null, "Collection"),
            el("th", null, "Version"),
            el("th", null, "Excerpt")
          )
        ),
        el(
          "tbody",
          null,
          ...state.kbDocs.map((/** @type {any} */ d) =>
            el(
              "tr",
              null,
              el("td", null, el("strong", null, d.title)),
              el("td", null, pill(d.collection || "general", "purple")),
              el("td", null, `v${d.current_version || 1}`),
              el("td", { className: "small muted" }, d.excerpt || "")
            )
          )
        )
      )
    );
  }
}

function renderMemoryRecords() {
  const wrap = byId("memory-records-body");
  if (state.memoryRecords.length === 0) {
    replaceChildren(wrap, el("div", { className: "empty-state" }, "No memory records match your filter yet."));
    return;
  }
  replaceChildren(
    wrap,
    ...state.memoryRecords.map((/** @type {any} */ r) =>
      el(
        "div",
        { className: "memory-record-card" },
        r.media
          ? el("img", {
              className: "memory-record-thumb",
              src: `/api/v1/memory/media/${encodeURIComponent(r.media.id)}?variant=webp`,
              alt: r.title || "Visual memory",
            })
          : null,
        el(
          "div",
          { style: "flex:1;min-width:0;" },
          el(
            "div",
            { className: "status-row", style: "flex-wrap:wrap;gap:6px;" },
            el("strong", null, r.title || r.id),
            pill(r.tier || "warm", r.tier === "deep" ? "warn" : "ok"),
            r.hot_cached ? pill("RAM hot", "info") : null,
            pill(r.kind || "fact", "purple"),
            r.pinned ? pill("pinned", "ok") : null
          ),
          el("div", { className: "small", style: "margin:4px 0;" }, r.content || ""),
          el(
            "div",
            { className: "muted small" },
            `Reuses: ${r.reuse_count || 0} · Score: ${(r.retention_score || 0).toFixed(2)} · Source: ${r.provenance?.source_type || "user"}` +
              (r.media ? ` · Visual: ${r.media.width || 0}×${r.media.height || 0} (${r.media.webp_status})` : "")
          ),
          el(
            "div",
            { style: "display:flex;gap:8px;margin-top:6px;flex-wrap:wrap;" },
            el(
              "button",
              {
                type: "button",
                className: "btn btn-secondary btn-sm",
                onClick: async () => {
                  await api.updateMemoryRecord(r.id, { pinned: !r.pinned });
                  void loadMemoryData();
                },
              },
              r.pinned ? "Unpin" : "Pin to SSD/RAM"
            ),
            r.media
              ? el(
                  "a",
                  {
                    href: `/api/v1/memory/media/${encodeURIComponent(r.media.id)}?variant=original`,
                    target: "_blank",
                    rel: "noreferrer",
                    className: "btn btn-secondary btn-sm",
                  },
                  "Open Original"
                )
              : null
          )
        )
      )
    )
  );
}

/* ==================== LIVE AUDIO TRANSLATOR & VOICE DUBBER ==================== */

const dubRuntime = {
  /** @type {MediaStream | null} */
  stream: null,
  /** @type {AudioContext | null} */
  audioCtx: null,
  /** @type {ScriptProcessorNode | null} */
  processor: null,
  /** @type {Float32Array[]} */
  pcmChunks: [],
  pcmSamples: 0,
  sampleRate: 48000,
  silenceMs: 0,
  hasSpeech: false,
  inFlight: false,
  /** @type {string[]} */
  playQueue: [],
  playing: false,
  /** @type {number | null} */
  installPollTimer: null,
};

async function refreshDubAudioInputs() {
  const sel = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-audio-device"));
  if (!sel || !navigator.mediaDevices?.enumerateDevices) return;
  try {
    const devices = await navigator.mediaDevices.enumerateDevices();
    const inputs = devices.filter((d) => d.kind === "audioinput");
    const prev = sel.value;
    replaceChildren(
      sel,
      el("option", { value: "" }, "Default Input / Ask Browser"),
      ...inputs.map((d, idx) =>
        el("option", { value: d.deviceId }, d.label || `Audio Input ${idx + 1} (grant access to see names)`)
      )
    );
    if (prev && inputs.some((d) => d.deviceId === prev)) {
      sel.value = prev;
    } else {
      // Automatically highlight a PipeWire/PulseAudio Monitor source if visible!
      const mon = inputs.find((d) => /monitor/i.test(d.label || ""));
      if (mon) sel.value = mon.deviceId;
    }
  } catch {
    // Non-fatal if browser restricts enumerateDevices before permission grant.
  }
}

async function loadSpeechDubStatus() {
  void refreshDubAudioInputs();
  void loadPipeWireBridgeStatus();
  void loadVoiceCreatorCatalog();
  const pillEl = document.getElementById("dub-engine-pill");
  const installBtn = document.getElementById("dub-install-btn");
  const repairBtn = document.getElementById("dub-repair-btn");
  const metaEl = document.getElementById("dub-status-meta");
  if (!pillEl || !metaEl) return;
  try {
    const res = await api.speechStatus();
    const st = res.speech || {};
    const job = res.install_job || null;
    if (job && (job.status === "queued" || job.status === "running")) {
      pillEl.textContent = `installing ${Math.round(job.progress || 0)}%`;
      pillEl.className = "pill pill-info";
      metaEl.textContent = job.message || "Installing faster-whisper + Kokoro-82M…";
      if (installBtn) installBtn.classList.add("hidden");
      if (repairBtn) repairBtn.classList.add("hidden");
      if (dubRuntime.installPollTimer === null) {
        dubRuntime.installPollTimer = window.setInterval(() => {
          void loadSpeechDubStatus();
        }, 2500);
      }
      return;
    }
    if (dubRuntime.installPollTimer !== null) {
      window.clearInterval(dubRuntime.installPollTimer);
      dubRuntime.installPollTimer = null;
    }
    if (st.installed) {
      pillEl.textContent = st.worker_running ? "live · warm" : "ready";
      pillEl.className = "pill pill-ok";
      metaEl.textContent = st.note || "faster-whisper + Kokoro-82M ready.";
      if (installBtn) installBtn.classList.add("hidden");
      if (repairBtn) repairBtn.classList.remove("hidden");
    } else {
      pillEl.textContent = "not installed";
      pillEl.className = "pill pill-warn";
      metaEl.textContent =
        (job && job.status === "failed" && job.error)
          ? `Last install failed: ${job.error}`
          : (st.note || "Click Install Live Speech Engine (~120 MB) to set up automatically.");
      if (installBtn) installBtn.classList.remove("hidden");
      if (repairBtn) repairBtn.classList.add("hidden");
    }
  } catch (err) {
    pillEl.textContent = "error";
    pillEl.className = "pill pill-err";
    metaEl.textContent = err instanceof Error ? err.message : "Could not check speech status";
  }
}

function enqueueDubAudioPlayback(wavBase64) {
  const playToggle = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-play-audio"));
  if (!wavBase64 || (playToggle && !playToggle.checked)) return;
  dubRuntime.playQueue.push(wavBase64);
  if (!dubRuntime.playing) {
    void drainDubAudioQueue();
  }
}

async function drainDubAudioQueue() {
  dubRuntime.playing = true;
  while (dubRuntime.playQueue.length > 0) {
    const b64 = dubRuntime.playQueue.shift();
    if (!b64) continue;
    await new Promise((resolve) => {
      const audio = new Audio(`data:audio/wav;base64,${b64}`);
      audio.onended = () => resolve(null);
      audio.onerror = () => resolve(null);
      void audio.play().catch(() => resolve(null));
    });
  }
  dubRuntime.playing = false;
}

/**
 * Downsamples Float32 PCM chunks to 16 kHz mono 16-bit WAV Blob.
 * @param {Float32Array[]} chunks
 * @param {number} totalSamples
 * @param {number} srcRate
 * @returns {Blob}
 */
function encodeChunksToWAV16k(chunks, totalSamples, srcRate) {
  const merged = new Float32Array(totalSamples);
  let off = 0;
  for (const c of chunks) {
    merged.set(c, off);
    off += c.length;
  }
  const dstRate = 16000;
  const ratio = srcRate / dstRate;
  const dstLen = Math.max(1, Math.floor(merged.length / ratio));
  const out = new Int16Array(dstLen);
  for (let i = 0; i < dstLen; i++) {
    const srcIdx = Math.min(merged.length - 1, Math.floor(i * ratio));
    const s = Math.max(-1, Math.min(1, merged[srcIdx]));
    out[i] = s < 0 ? s * 0x8000 : s * 0x7fff;
  }
  const buf = new ArrayBuffer(44 + out.byteLength);
  const view = new DataView(buf);
  const writeStr = (pos, str) => {
    for (let i = 0; i < str.length; i++) view.setUint8(pos + i, str.charCodeAt(i));
  };
  writeStr(0, "RIFF");
  view.setUint32(4, 36 + out.byteLength, true);
  writeStr(8, "WAVE");
  writeStr(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, dstRate, true);
  view.setUint32(28, dstRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeStr(36, "data");
  view.setUint32(40, out.byteLength, true);
  new Int16Array(buf, 44).set(out);
  return new Blob([buf], { type: "audio/wav" });
}

function emotionPillForLine(line) {
  const em = String(line?.emotion || "").trim().toLowerCase();
  if (!em || em === "neutral") return null;
  const emoji = line?.emotion_emoji || "🎭";
  const label = line?.emotion_label || em;
  const pct = typeof line?.emotion_intensity === "number" && line.emotion_intensity > 0
    ? ` ${Math.round(line.emotion_intensity * 100)}%`
    : "";
  let variant = "info";
  if (em === "angry" || em === "hateful") variant = "danger";
  else if (em === "excited" || em === "happy") variant = "ok";
  else if (em === "sad" || em === "fearful") variant = "warn";
  else if (em === "sarcastic" || em === "whisper") variant = "purple";
  return pill(`${emoji} ${label}${pct}`, variant);
}

function appendDubTranscriptEntry(resp) {
  const box = document.getElementById("dub-transcript");
  if (!box || !resp || resp.silent || !resp.english_text) return;
  if (box.children.length === 1 && box.firstElementChild?.classList.contains("muted")) {
    box.innerHTML = "";
  }
  const segs = Array.isArray(resp.segments) && resp.segments.length > 0
    ? resp.segments
    : [{
        text: resp.english_text,
        speaker_id: resp.speaker_id || "Speaker 1",
        voice: resp.speaker_voice || "af_heart",
        speaker_changed: !!resp.speaker_changed,
      }];

  const card = el(
    "div",
    {
      className: "card",
      style: "padding: 10px 12px; margin: 0; border-left: 3px solid var(--accent);",
    },
    el(
      "div",
      { style: "display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-bottom:6px;" },
      pill((resp.detected_language || "auto").toUpperCase(), "info"),
      resp.scrubbed ? pill("voices scrubbed · music kept", "ok") : null,
      ...segs.slice(0, 3).map((sg) =>
        pill(`${sg.speaker_id || "Speaker"} · ${sg.voice || "voice"}${sg.speaker_changed ? " ⇄ shifted" : ""}`, sg.speaker_changed ? "ok" : "muted")
      ),
      el("span", { className: "muted small" }, `${resp.duration_ms || 0}ms · ${resp.whisper_model || "whisper"} (${resp.whisper_device || "cuda"})`),
      resp.srt
        ? el(
            "a",
            {
              href: "data:text/plain;charset=utf-8," + encodeURIComponent(resp.srt),
              download: "romy-dub-subtitles.srt",
              className: "btn btn-sm",
              style: "margin-left:auto;",
            },
            "⬇ .SRT"
          )
        : null
    ),
    ...segs.map((sg) =>
      el(
        "div",
        { style: "margin: 2px 0; line-height: 1.45;" },
        el("strong", null, `${sg.speaker_id || "Speaker"}: `),
        emotionPillForLine(sg),
        el("span", { style: "margin-left:4px;" }, sg.text || ""),
        sg.source_text && sg.source_text !== sg.text
          ? el("div", { className: "muted small", style: "margin-left:14px;font-style:italic;" }, `Original: ${sg.source_text}`)
          : null
      )
    ),
    resp.audio_wav_base64
      ? el("audio", {
          controls: true,
          src: `data:audio/wav;base64,${resp.audio_wav_base64}`,
          style: "width:100%;height:30px;margin-top:6px;",
        })
      : null
  );
  box.appendChild(card);
  box.scrollTop = box.scrollHeight;
}

async function submitDubBlob(blob, filename) {
  const modelEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-whisper-model"));
  const taskEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-task"));
  const voiceEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-voice"));
  const speedEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-speed"));
  const playEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-play-audio"));
  const scrubEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-scrub-vocals"));
  const polishEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-polish-dialogue"));
  const vgEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-voice-gain"));
  const bgEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-bg-gain"));
  const dgEl = /** @type {HTMLInputElement | null} */ (document.getElementById("dub-duck-gain"));

  const fd = new FormData();
  fd.append("audio", blob, filename);
  fd.append("whisper_model", modelEl?.value || "small");
  fd.append("task", taskEl?.value || "translate");
  fd.append("voice", voiceEl?.value || "auto");
  fd.append("speed", speedEl?.value || "1.12");
  fd.append("synthesize", playEl && !playEl.checked ? "false" : "true");
  fd.append("scrub_vocals", scrubEl && scrubEl.checked ? "true" : "false");
  fd.append("polish_dialogue", polishEl && !polishEl.checked ? "false" : "true");
  fd.append("voice_gain", vgEl?.value || "0.78");
  fd.append("bg_gain", bgEl?.value || "1.25");
  fd.append("duck_gain", dgEl?.value || "0.82");

  const resp = await api.dubSpeechAudio(fd);
  if (!resp.silent && resp.english_text) {
    appendDubTranscriptEntry(resp);
    if (resp.audio_wav_base64) {
      enqueueDubAudioPlayback(resp.audio_wav_base64);
    }
  }
  return resp;
}

async function flushLiveDubChunk() {
  if (dubRuntime.inFlight || dubRuntime.pcmSamples < dubRuntime.sampleRate * 0.7 || !dubRuntime.hasSpeech) {
    dubRuntime.pcmChunks = [];
    dubRuntime.pcmSamples = 0;
    dubRuntime.silenceMs = 0;
    dubRuntime.hasSpeech = false;
    return;
  }
  const chunks = dubRuntime.pcmChunks;
  const total = dubRuntime.pcmSamples;
  const sr = dubRuntime.sampleRate;
  dubRuntime.pcmChunks = [];
  dubRuntime.pcmSamples = 0;
  dubRuntime.silenceMs = 0;
  dubRuntime.hasSpeech = false;
  dubRuntime.inFlight = true;

  const livePill = document.getElementById("dub-live-pill");
  if (livePill) livePill.textContent = "Translating + voicing…";
  try {
    const wav = encodeChunksToWAV16k(chunks, total, sr);
    await submitDubBlob(wav, "live-chunk.wav");
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Live dubbing chunk failed", "err");
  } finally {
    dubRuntime.inFlight = false;
    if (livePill && dubRuntime.stream) livePill.textContent = "Listening live…";
  }
}

function stopLiveDubCapture() {
  if (dubRuntime.processor) {
    try { dubRuntime.processor.disconnect(); } catch {}
    dubRuntime.processor = null;
  }
  if (dubRuntime.audioCtx) {
    try { void dubRuntime.audioCtx.close(); } catch {}
    dubRuntime.audioCtx = null;
  }
  if (dubRuntime.stream) {
    dubRuntime.stream.getTracks().forEach((t) => t.stop());
    dubRuntime.stream = null;
  }
  dubRuntime.pcmChunks = [];
  dubRuntime.pcmSamples = 0;
  dubRuntime.silenceMs = 0;
  dubRuntime.hasSpeech = false;
  document.getElementById("dub-stop-btn")?.classList.add("hidden");
  document.getElementById("dub-live-pill")?.classList.add("hidden");
  document.getElementById("dub-capture-tab-btn")?.removeAttribute("disabled");
  document.getElementById("dub-capture-mic-btn")?.removeAttribute("disabled");
}

async function startLiveDubCapture(sourceType) {
  stopLiveDubCapture();
  try {
    /** @type {MediaStream} */
    let stream;
    if (sourceType === "tab") {
      stream = await navigator.mediaDevices.getDisplayMedia({ video: true, audio: true });
      // Drop video tracks immediately — we only want the tab/film's audio stream!
      stream.getVideoTracks().forEach((t) => {
        t.stop();
        stream.removeTrack(t);
      });
      if (stream.getAudioTracks().length === 0) {
        stopLiveDubCapture();
        showToast("Your browser didn't provide tab audio (Firefox on Linux doesn't expose it here). Use 'Start Listening (Input / Monitor)' and pick your PipeWire Monitor instead!", "err");
        return;
      }
    } else {
      const devSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-audio-device"));
      const devId = devSel?.value || "";
      /** @type {MediaTrackConstraints | boolean} */
      const audioConstraint = devId
        ? { deviceId: { exact: devId }, echoCancellation: false, noiseSuppression: false, autoGainControl: false }
        : { echoCancellation: false, noiseSuppression: false, autoGainControl: false };
      stream = await navigator.mediaDevices.getUserMedia({ audio: audioConstraint });
      void refreshDubAudioInputs();
    }

    const audioCtx = new AudioContext();
    const src = audioCtx.createMediaStreamSource(stream);
    const processor = audioCtx.createScriptProcessor(4096, 1, 1);

    dubRuntime.stream = stream;
    dubRuntime.audioCtx = audioCtx;
    dubRuntime.processor = processor;
    dubRuntime.sampleRate = audioCtx.sampleRate;
    dubRuntime.pcmChunks = [];
    dubRuntime.pcmSamples = 0;
    dubRuntime.silenceMs = 0;
    dubRuntime.hasSpeech = false;

    const chunkMs = (4096 / audioCtx.sampleRate) * 1000;
    processor.onaudioprocess = (ev) => {
      const input = ev.inputBuffer.getChannelData(0);
      let sumSq = 0;
      for (let i = 0; i < input.length; i++) sumSq += input[i] * input[i];
      const rms = Math.sqrt(sumSq / input.length);

      if (rms >= 0.008) {
        dubRuntime.hasSpeech = true;
        dubRuntime.silenceMs = 0;
      } else {
        dubRuntime.silenceMs += chunkMs;
      }

      if (dubRuntime.hasSpeech) {
        dubRuntime.pcmChunks.push(new Float32Array(input));
        dubRuntime.pcmSamples += input.length;
      }

      const bufferedSec = dubRuntime.pcmSamples / dubRuntime.sampleRate;
      // Flush cleanly at natural speech pauses (>= 650ms silence after >= 1.5s speech)
      // or at 5.5s max segment length so live dubbing stays snappy!
      if ((bufferedSec >= 1.5 && dubRuntime.silenceMs >= 650) || bufferedSec >= 5.5) {
        void flushLiveDubChunk();
      }
    };

    src.connect(processor);
    // Route through a muted GainNode so onaudioprocess ticks with zero mic/tab echo.
    const muteGain = audioCtx.createGain();
    muteGain.gain.value = 0;
    processor.connect(muteGain);
    muteGain.connect(audioCtx.destination);
    stream.getAudioTracks()[0].onended = () => stopLiveDubCapture();

    document.getElementById("dub-stop-btn")?.classList.remove("hidden");
    const livePill = document.getElementById("dub-live-pill");
    if (livePill) {
      livePill.textContent = "Listening live…";
      livePill.classList.remove("hidden");
    }
    document.getElementById("dub-capture-tab-btn")?.setAttribute("disabled", "true");
    document.getElementById("dub-capture-mic-btn")?.setAttribute("disabled", "true");
    showToast(sourceType === "tab" ? "Listening to shared tab/film audio live!" : "Listening to microphone live!", "ok");
  } catch (err) {
    stopLiveDubCapture();
    showToast(err instanceof Error ? err.message : "Could not capture audio stream", "err");
  }
}

function bindLiveDubEvents() {
  document.getElementById("dub-refresh-btn")?.addEventListener("click", () => {
    void loadSpeechDubStatus();
  });
  document.getElementById("dub-install-btn")?.addEventListener("click", async () => {
    try {
      await api.installSpeechRuntime();
      showToast("Installing faster-whisper + Kokoro-82M + CUDA 12 libs…", "ok");
      void loadSpeechDubStatus();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Speech install failed", "err");
    }
  });
  document.getElementById("dub-repair-btn")?.addEventListener("click", async () => {
    try {
      await api.installSpeechRuntime();
      showToast("Updating speech venv & CUDA 12 libraries (libcublas.so.12)…", "ok");
      void loadSpeechDubStatus();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Speech update failed", "err");
    }
  });
  document.getElementById("dub-capture-tab-btn")?.addEventListener("click", () => {
    void startLiveDubCapture("tab");
  });
  document.getElementById("dub-capture-mic-btn")?.addEventListener("click", () => {
    void startLiveDubCapture("mic");
  });
  document.getElementById("dub-stop-btn")?.addEventListener("click", () => {
    stopLiveDubCapture();
    showToast("Live dubbing stopped.", "ok");
  });
  document.getElementById("dub-reset-speakers-btn")?.addEventListener("click", async () => {
    try {
      await api.resetSpeechSpeakers();
      showToast("Speaker voice profiles cleared for a new film/stream.", "ok");
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not reset speakers", "err");
    }
  });
  document.getElementById("dub-clear-transcript-btn")?.addEventListener("click", () => {
    const box = document.getElementById("dub-transcript");
    if (box) box.innerHTML = '<div class="muted small">Transcript cleared.</div>';
  });
  document.getElementById("dub-file-input")?.addEventListener("change", async (e) => {
    const input = /** @type {HTMLInputElement} */ (e.target);
    const file = input.files?.[0];
    if (!file) return;
    input.value = "";
    showToast(`Translating & dubbing "${file.name}"…`, "ok");
    try {
      const resp = await submitDubBlob(file, file.name);
      if (resp.silent) {
        showToast("No speech detected in uploaded clip.", "err");
      } else {
        showToast(`Dubbed "${file.name}" (${resp.detected_language || "auto"} → EN, ${resp.active_speakers || 1} speaker(s))!`, "ok");
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "File dubbing failed", "err");
    }
  });
}

/* ==================== KNOWLEDGE BASE RESEARCH & TRANSLATION BROWSER ==================== */

const rbState = {
  /** @type {string[]} */
  history: [],
  historyIdx: -1,
  /** @type {any} */
  currentPage: null,
  /** @type {"translated"|"original"|"split"} */
  viewMode: "translated",
  busy: false,
};

function detectOSBrowserLanguageName() {
  const raw = (navigator.language || "en").toLowerCase();
  const prefix = raw.split(/[-_]/)[0];
  /** @type {Record<string, string>} */
  const map = {
    en: "English", fr: "French", de: "German", es: "Spanish",
    it: "Italian", pt: "Portuguese", zh: "Chinese", ja: "Japanese",
    ko: "Korean", ru: "Russian",
  };
  return map[prefix] || "English";
}

function updateResearchAbsorbDot(page) {
  const dot = document.getElementById("rb-absorb-dot");
  const sendBtn = document.getElementById("rb-send-absorb-btn");
  if (!dot) return;
  const st = page?.absorb_status || "";
  const reason = page?.absorb_reason || "Enter a URL to check absorbability";
  dot.title = reason;
  if (st === "green") {
    dot.style.background = "#22c55e";
    dot.style.boxShadow = "0 0 10px rgba(34,197,94,0.85)";
    if (sendBtn) sendBtn.classList.remove("hidden");
  } else if (st === "yellow") {
    dot.style.background = "#f59e0b";
    dot.style.boxShadow = "0 0 8px rgba(245,158,11,0.7)";
    if (sendBtn && page?.mode === "page") sendBtn.classList.remove("hidden");
    else if (sendBtn) sendBtn.classList.add("hidden");
  } else if (st === "red") {
    dot.style.background = "#ef4444";
    dot.style.boxShadow = "0 0 8px rgba(239,68,68,0.65)";
    if (sendBtn) sendBtn.classList.add("hidden");
  } else {
    dot.style.background = "#64748b";
    dot.style.boxShadow = "none";
    if (sendBtn) sendBtn.classList.add("hidden");
  }
}

function sendCurrentResearchPageToAbsorb() {
  const page = rbState.currentPage;
  if (!page || page.mode !== "page" || !page.final_url) {
    showToast("Open a web page first before absorbing it into a Knowledge Base.", "err");
    return;
  }
  if (page.absorb_status === "red") {
    showToast(page.absorb_reason || "This page is not absorbable (robots.txt or bot gate).", "err");
    return;
  }
  const urlInput = /** @type {HTMLInputElement | null} */ (document.getElementById("kbcc-web-url"));
  const colInput = /** @type {HTMLInputElement | null} */ (document.getElementById("kbcc-web-collection"));
  const credSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("kbcc-web-cred"));
  if (urlInput) urlInput.value = page.final_url;
  if (credSel) {
    const hasPool = Array.from(credSel.options).some((o) => o.value === "wg-pool:auto");
    if (hasPool) credSel.value = "wg-pool:auto";
  }
  setKBSubTab("web");
  if (colInput) {
    colInput.focus();
    colInput.select();
  }
  showToast("Page queued in Absorb from Web — select an existing KB or type a new KB name and click Start Polite Absorb!", "ok");
}

function renderResearchBrowserPage() {
  const page = rbState.currentPage;
  const titleEl = document.getElementById("rb-page-title");
  const metaEl = document.getElementById("rb-page-meta");
  const statusEl = document.getElementById("rb-status-line");
  const bodyEl = document.getElementById("rb-page-body");
  const linksEl = document.getElementById("rb-links-list");
  const linksCountEl = document.getElementById("rb-links-count");
  const viewControls = document.getElementById("rb-view-controls");
  const backBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("rb-back-btn"));
  const fwdBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("rb-fwd-btn"));
  if (backBtn) backBtn.disabled = rbState.historyIdx <= 0;
  if (fwdBtn) fwdBtn.disabled = rbState.historyIdx < 0 || rbState.historyIdx >= rbState.history.length - 1;
  if (!page || !bodyEl || !linksEl) return;

  updateResearchAbsorbDot(page);
  if (titleEl) titleEl.textContent = page.title || "Research Browser";
  const langNote = page.translated
    ? ` · ${page.detected_language || "foreign"} → ${page.target_language || "English"} (${page.translator_model || "CUDA"})`
    : page.detected_language
      ? ` · ${page.detected_language}`
      : "";
  if (metaEl) metaEl.textContent = `${page.transport || "wg-pool:auto"} · ${page.duration_ms || 0}ms${langNote}`;
  if (statusEl) statusEl.textContent = page.absorb_reason || "";

  if (viewControls) {
    if (page.mode === "page") viewControls.classList.remove("hidden");
    else viewControls.classList.add("hidden");
  }

  // Highlight active mode button.
  const btnT = document.getElementById("rb-mode-translated");
  const btnO = document.getElementById("rb-mode-original");
  const btnS = document.getElementById("rb-mode-split");
  if (btnT) btnT.classList.toggle("btn-primary", rbState.viewMode === "translated");
  if (btnO) btnO.classList.toggle("btn-primary", rbState.viewMode === "original");
  if (btnS) btnS.classList.toggle("btn-primary", rbState.viewMode === "split");

  if (page.mode === "search") {
    const hits = Array.isArray(page.search_hits) ? page.search_hits : [];
    if (hits.length === 0) {
      replaceChildren(bodyEl, el("p", { className: "muted" }, "No search results returned."));
    } else {
      replaceChildren(
        bodyEl,
        ...hits.map((h) =>
          el(
            "div",
            { className: "card", style: "padding:10px 12px;margin-bottom:8px;" },
            el(
              "a",
              {
                href: h.url || "#",
                style: "font-weight:600;color:var(--accent);text-decoration:none;display:block;margin-bottom:4px;",
                onClick: (ev) => {
                  ev.preventDefault();
                  if (h.url) void openResearchBrowserURL(h.url, true);
                },
              },
              h.title || h.url
            ),
            el("div", { className: "muted small", style: "margin-bottom:4px;word-break:break-all;" }, h.url || h.source || ""),
            el("div", { className: "small" }, h.snippet || "")
          )
        )
      );
    }
    if (linksCountEl) linksCountEl.textContent = `${hits.length} results`;
    replaceChildren(linksEl, el("span", { className: "muted small" }, "Click any search result on the left to open & translate it over WireGuard."));
    return;
  }

  // Page mode.
  const orig = page.original_markdown || "(no readable text extracted)";
  const trans = page.translated_markdown || "";
  if (rbState.viewMode === "split" && trans) {
    replaceChildren(
      bodyEl,
      el(
        "div",
        { style: "display:grid;grid-template-columns:1fr 1fr;gap:14px;" },
        el("div", null, el("h4", null, `${page.target_language || "English"} (Translated)`), renderMarkdown(trans)),
        el("div", { style: "border-left:1px solid var(--border);padding-left:12px;" }, el("h4", null, `${page.detected_language || "Original"}`), renderMarkdown(orig))
      )
    );
  } else if (rbState.viewMode === "translated" && trans) {
    replaceChildren(bodyEl, renderMarkdown(trans));
  } else {
    replaceChildren(bodyEl, renderMarkdown(orig));
  }

  const links = Array.isArray(page.links) ? page.links : [];
  if (linksCountEl) linksCountEl.textContent = `${links.length} links`;
  if (links.length === 0) {
    replaceChildren(linksEl, el("span", { className: "muted small" }, "No outbound links extracted."));
  } else {
    replaceChildren(
      linksEl,
      ...links.map((lk) =>
        el(
          "a",
          {
            href: lk.url,
            className: "small",
            title: lk.url,
            style: "color:var(--accent);text-decoration:none;padding:4px 6px;border-radius:6px;background:rgba(255,255,255,0.03);overflow:hidden;text-overflow:ellipsis;white-space:nowrap;",
            onClick: (ev) => {
              ev.preventDefault();
              void openResearchBrowserURL(lk.url, true);
            },
          },
          lk.text || lk.url
        )
      )
    );
  }
}

async function openResearchBrowserURL(rawInput, pushHistory = true) {
  const input = String(rawInput || "").trim();
  if (!input || rbState.busy) return;
  rbState.busy = true;
  const urlEl = /** @type {HTMLInputElement | null} */ (document.getElementById("rb-url-input"));
  const langEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("rb-target-lang"));
  const autoEl = /** @type {HTMLInputElement | null} */ (document.getElementById("rb-auto-translate"));
  const goBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("rb-go-btn"));
  const statusEl = document.getElementById("rb-status-line");
  if (urlEl) urlEl.value = input;
  if (goBtn) {
    goBtn.disabled = true;
    goBtn.textContent = "Loading…";
  }
  if (statusEl) statusEl.textContent = "Fetching over split-tunnel WireGuard pool (and translating if foreign)…";
  try {
    const res = await api.browseResearchPage({
      url_or_query: input,
      target_language: langEl?.value || detectOSBrowserLanguageName(),
      auto_translate: autoEl ? autoEl.checked : true,
      credential_id: "wg-pool:auto",
    });
    rbState.currentPage = res.page;
    rbState.viewMode = res.page?.translated ? "translated" : "original";
    if (pushHistory) {
      rbState.history = rbState.history.slice(0, rbState.historyIdx + 1);
      rbState.history.push(res.page?.final_url || input);
      rbState.historyIdx = rbState.history.length - 1;
    }
    if (urlEl && res.page?.final_url) urlEl.value = res.page.final_url;
    renderResearchBrowserPage();
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Research Browser request failed", "err");
    if (statusEl) statusEl.textContent = err instanceof Error ? err.message : "Request failed";
  } finally {
    rbState.busy = false;
    if (goBtn) {
      goBtn.disabled = false;
      goBtn.textContent = "Browse";
    }
  }
}

function bindResearchBrowserEvents() {
  const langEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("rb-target-lang"));
  if (langEl) {
    const osLang = detectOSBrowserLanguageName();
    if (Array.from(langEl.options).some((o) => o.value === osLang)) {
      langEl.value = osLang;
    }
  }
  document.getElementById("rb-nav-form")?.addEventListener("submit", (e) => {
    e.preventDefault();
    const val = /** @type {HTMLInputElement | null} */ (document.getElementById("rb-url-input"))?.value || "";
    void openResearchBrowserURL(val, true);
  });
  document.getElementById("rb-back-btn")?.addEventListener("click", () => {
    if (rbState.historyIdx > 0) {
      rbState.historyIdx--;
      void openResearchBrowserURL(rbState.history[rbState.historyIdx], false);
    }
  });
  document.getElementById("rb-fwd-btn")?.addEventListener("click", () => {
    if (rbState.historyIdx >= 0 && rbState.historyIdx < rbState.history.length - 1) {
      rbState.historyIdx++;
      void openResearchBrowserURL(rbState.history[rbState.historyIdx], false);
    }
  });
  document.getElementById("rb-reload-btn")?.addEventListener("click", () => {
    const val = /** @type {HTMLInputElement | null} */ (document.getElementById("rb-url-input"))?.value || "";
    if (val) void openResearchBrowserURL(val, false);
  });
  document.getElementById("rb-absorb-dot")?.addEventListener("click", () => {
    sendCurrentResearchPageToAbsorb();
  });
  document.getElementById("rb-send-absorb-btn")?.addEventListener("click", () => {
    sendCurrentResearchPageToAbsorb();
  });
  document.getElementById("rb-mode-translated")?.addEventListener("click", () => {
    rbState.viewMode = "translated";
    renderResearchBrowserPage();
  });
  document.getElementById("rb-mode-original")?.addEventListener("click", () => {
    rbState.viewMode = "original";
    renderResearchBrowserPage();
  });
  document.getElementById("rb-mode-split")?.addEventListener("click", () => {
    rbState.viewMode = "split";
    renderResearchBrowserPage();
  });
}

/* ==================== PIPEWIRE DESKTOP INTERCEPTOR & VOICE CREATOR STUDIO ==================== */

const pwBridgeUI = {
  /** @type {number | null} */
  pollTimer: null,
  lastSeq: 0,
};

async function loadPipeWireBridgeStatus() {
  const pillEl = document.getElementById("pw-bridge-pill");
  const metaEl = document.getElementById("pw-bridge-meta");
  const appSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("pw-app-select"));
  const startBtn = document.getElementById("pw-start-btn");
  const stopBtn = document.getElementById("pw-stop-btn");
  if (!pillEl || !metaEl) return;

  try {
    const res = await api.pipewireBridgeStatus();
    if (!res.bridge_ready) {
      pillEl.textContent = "bridge offline";
      pillEl.className = "pill pill-warn";
      metaEl.textContent = res.note || "Start user service: systemctl --user enable --now romy-audio-bridge";
      startBtn?.setAttribute("disabled", "true");
      stopBtn?.classList.add("hidden");
      return;
    }

    startBtn?.removeAttribute("disabled");
    const apps = Array.isArray(res.apps) ? res.apps : [];
    if (appSel) {
      const prev = appSel.value;
      const seenApps = new Set();
      /** @type {HTMLElement[]} */
      const opts = [el("option", { value: "" }, "All Desktop Audio (Default Output)")];
      for (const a of apps) {
        const key = String(a.app || a.media || "").trim();
        if (!key || seenApps.has(key.toLowerCase())) continue;
        seenApps.add(key.toLowerCase());
        const lbl = a.media && a.media !== a.app ? `${a.app} — ${a.media}` : key;
        opts.push(el("option", { value: a.app || key }, lbl));
      }
      replaceChildren(appSel, ...opts);
      if (prev && Array.from(appSel.options).some((o) => o.value === prev)) {
        appSel.value = prev;
      }
    }

    if (res.running) {
      pillEl.textContent = "intercepting live";
      pillEl.className = "pill pill-ok";
      const tgt = res.config?.app ? `app "${res.config.app}"` : "default desktop output";
      metaEl.textContent = `Intercepting ${tgt} silently → scrubbing voices → translating → outputting to ${res.orig_sink || "speakers"}.`;
      startBtn?.classList.add("hidden");
      stopBtn?.classList.remove("hidden");

      // Append any newly arrived live PipeWire dub events into the transcript!
      const events = Array.isArray(res.events) ? res.events : [];
      for (const ev of events) {
        if (typeof ev.seq === "number" && ev.seq > pwBridgeUI.lastSeq) {
          pwBridgeUI.lastSeq = ev.seq;
          if (ev.english_text) {
            appendDubTranscriptEntry({
              detected_language: ev.detected_language,
              scrubbed: ev.scrubbed,
              english_text: ev.english_text,
              speaker_id: ev.speaker_id,
              speaker_voice: ev.speaker_voice,
              speaker_changed: ev.speaker_changed,
              duration_ms: ev.duration_ms,
              whisper_model: res.config?.whisper_model || "whisper",
              whisper_device: "pipewire",
            });
          }
        }
      }

      if (pwBridgeUI.pollTimer === null) {
        pwBridgeUI.pollTimer = window.setInterval(() => {
          void loadPipeWireBridgeStatus();
        }, 1600);
      }
    } else {
      if (pwBridgeUI.pollTimer !== null) {
        window.clearInterval(pwBridgeUI.pollTimer);
        pwBridgeUI.pollTimer = null;
      }
      pillEl.textContent = `ready · ${apps.length} app(s)`;
      pillEl.className = "pill pill-info";
      metaEl.textContent = `PipeWire Audio Bridge online (${res.default_sink || "default sink"}). Pick an app (e.g. Firefox) and click Intercept & Dub Live!`;
      startBtn?.classList.remove("hidden");
      stopBtn?.classList.add("hidden");
    }
  } catch (err) {
    pillEl.textContent = "error";
    pillEl.className = "pill pill-err";
    metaEl.textContent = err instanceof Error ? err.message : "Bridge status failed";
  }
}

const voiceCreatorUI = {
  /** @type {string[]} */
  builtinVoices: [],
  /** @type {any[]} */
  customVoices: [],
};

function renderSavedCustomVoicesList() {
  const custom = voiceCreatorUI.customVoices || [];
  const countEl = document.getElementById("vc-saved-count");
  const listEl = document.getElementById("vc-saved-list");
  if (!listEl) return;

  const fGender = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-filter-gender"))?.value || "all";
  const fAge = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-filter-age"))?.value || "all";
  const fOrigin = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-filter-origin"))?.value || "all";
  const fSearch = (/** @type {HTMLInputElement | null} */ (document.getElementById("vc-filter-search"))?.value || "").trim().toLowerCase();

  const filtered = custom.filter((cv) => {
    const g = String(cv.gender || "neutral").toLowerCase();
    const a = String(cv.age_group || "average").toLowerCase();
    const o = String(cv.origin || "manual").toLowerCase();
    if (fGender !== "all" && g !== fGender) return false;
    if (fAge !== "all" && a !== fAge) return false;
    if (fOrigin !== "all" && o !== fOrigin) return false;
    if (fSearch) {
      const hay = `${cv.name || ""} ${cv.slug || ""} ${g} ${a} ${cv.timbre || ""} ${cv.source_title || ""} ${(cv.tags || []).join(" ")}`.toLowerCase();
      if (!hay.includes(fSearch)) return false;
    }
    return true;
  });

  if (countEl) {
    countEl.textContent = filtered.length !== custom.length ? `${filtered.length}/${custom.length} shown` : `${custom.length} saved`;
  }

  if (filtered.length === 0) {
    replaceChildren(
      listEl,
      el(
        "span",
        { className: "muted small" },
        custom.length === 0
          ? "No synthetic voices saved yet. Blend seed voices on the left or run Pass 1 Cast Discovery on any foreign title!"
          : "No saved synthetic voices match the selected gender/age/tag filter."
      )
    );
    return;
  }

  replaceChildren(
    listEl,
    ...filtered.map((cv) => {
      const recipeText = (cv.recipe || [])
        .map((p) => `${Math.round((p.weight || 0) * 100)}% ${p.voice}`)
        .join(" + ");
      const isNeuralTwin = cv.engine === "qwen3_twin" || Boolean(cv.twin_ref_path);
      const isSavedProfile = Boolean(cv.saved_profile) || cv.origin === "saved_profile" || cv.origin === "manual";
      const tagPills = [];
      if (isSavedProfile) tagPills.push(pill("⭐ Saved Profile", "ok"));
      tagPills.push(isNeuralTwin ? pill("🧬 Neural Twin (Qwen3-TTS)", "purple") : pill("Kokoro TTS", "muted"));
      if (cv.gender) tagPills.push(pill(cv.gender, cv.gender === "female" ? "purple" : cv.gender === "male" ? "info" : "muted"));
      if (cv.age_group) tagPills.push(pill(cv.age_group, "ok"));
      if (cv.timbre) tagPills.push(pill(cv.timbre, "muted"));
      if (!isSavedProfile && cv.origin === "auto_cast") tagPills.push(pill("session-cast", "muted"));
      for (const t of Array.isArray(cv.tags) ? cv.tags : []) {
        const tl = String(t).toLowerCase();
        if (tl && tl !== cv.gender && tl !== cv.age_group && tl !== cv.timbre && tl !== "auto-cast" && tl !== "synthetic" && tl !== "neural-twin" && tl !== "saved-profile") {
          tagPills.push(pill(tl, "muted"));
        }
      }
      return el(
        "div",
        { className: "card", style: "padding:10px 12px;margin:0;" },
        el(
          "div",
          { style: "display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap;" },
          el(
            "div",
            { style: "display:flex;align-items:center;gap:6px;flex-wrap:wrap;" },
            el("strong", null, cv.name),
            el("code", { className: "muted small" }, cv.slug || cv.id)
          ),
          el(
            "div",
            { style: "display:flex;gap:6px;" },
            el(
              "button",
              {
                type: "button",
                className: "btn btn-sm",
                onClick: async () => {
                  const txt = /** @type {HTMLTextAreaElement | null} */ (document.getElementById("vc-sample-text"))?.value || "Hello from your synthetic Romy voice.";
                  try {
                    const r = await api.synthesizeSpeech({ text: txt, voice: cv.id, speed: cv.speed || 1.05 });
                    if (r.audio_wav_base64) {
                      const audio = new Audio(`data:audio/wav;base64,${r.audio_wav_base64}`);
                      void audio.play();
                    }
                  } catch (e) {
                    showToast(e instanceof Error ? e.message : "Preview failed", "err");
                  }
                },
              },
              "▶ Test"
            ),
            el(
              "button",
              {
                type: "button",
                className: "btn btn-sm btn-primary",
                onClick: () => {
                  const dubSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-voice"));
                  if (dubSel) dubSel.value = cv.id;
                  setDubSubTab("live");
                  showToast(`Selected "${cv.name}" in Live Dub!`, "ok");
                },
              },
              "Use in Dub"
            ),
            el(
              "button",
              {
                type: "button",
                className: "btn btn-danger btn-sm",
                onClick: async () => {
                  await api.deleteSpeechVoice(cv.slug || cv.id);
                  showToast(`Deleted "${cv.name}".`, "ok");
                  void loadVoiceCreatorCatalog();
                },
              },
              "Delete"
            )
          )
        ),
        el("div", { className: "connector-pills", style: "margin-top:6px;" }, ...tagPills),
        el("div", { className: "muted small", style: "margin-top:4px;" }, `${recipeText} · pitch ${cv.pitch_semitones >= 0 ? "+" : ""}${Number(cv.pitch_semitones || 0).toFixed(1)} st · ${Number(cv.speed || 1.05).toFixed(2)}×${cv.source_title ? ` · from "${cv.source_title}"` : ""}`)
      );
    })
  );
}

async function loadVoiceCreatorCatalog() {
  try {
    const res = await api.listSpeechVoices();
    const builtin = Array.isArray(res.voices) ? res.voices : [];
    const custom = Array.isArray(res.custom_voices) ? res.custom_voices : [];
    voiceCreatorUI.builtinVoices = builtin;
    voiceCreatorUI.customVoices = custom;

    // Populate Voice Creator 3 seed dropdowns.
    const defaults = ["bm_george", "am_michael", "af_heart"];
    ["vc-seed-1", "vc-seed-2", "vc-seed-3"].forEach((id, idx) => {
      const sel = /** @type {HTMLSelectElement | null} */ (document.getElementById(id));
      if (!sel) return;
      const prev = sel.value || defaults[idx];
      replaceChildren(
        sel,
        ...builtin.map((v) => el("option", { value: v }, formatKokoroVoiceLabel(v)))
      );
      if (builtin.includes(prev)) sel.value = prev;
    });

    // Sync custom voices right into the Live Dub voice picker!
    const dubVoiceSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-voice"));
    if (dubVoiceSel) {
      const prev = dubVoiceSel.value || "auto";
      replaceChildren(
        dubVoiceSel,
        el("option", { value: "auto" }, "Auto-Shift by Speaker (Recommended)"),
        ...custom.map((cv) => el("option", { value: cv.id }, `★ ${cv.name} (${cv.gender || "neutral"} · ${cv.age_group || "average"})`)),
        ...builtin.map((v) => el("option", { value: v }, formatKokoroVoiceLabel(v)))
      );
      if (Array.from(dubVoiceSel.options).some((o) => o.value === prev)) {
        dubVoiceSel.value = prev;
      }
    }

    renderSavedCustomVoicesList();
    if (cinemaUI.session?.cast?.length > 0) {
      renderCinemaCastReviewBoard(cinemaUI.session);
    }
  } catch {
    // Non-fatal if speech engine not installed yet.
  }
}

function formatKokoroVoiceLabel(id) {
  const meta = {
    af_heart: "US Female · Warm", bf_emma: "UK Female · Crisp", af_bella: "US Female · Clear",
    af_nova: "US Female · Bright", af_sarah: "US Female · Soft", bf_isabella: "UK Female · Smooth",
    af_nicole: "US Female · Intimate", af_sky: "US Female · Light",
    am_michael: "US Male · Natural", bm_george: "UK Male · Deep", am_adam: "US Male · Smooth",
    am_echo: "US Male · Resonant", bm_lewis: "UK Male · Warm", am_fenrir: "US Male · Bold",
    am_onyx: "US Male · Rich", am_eric: "US Male · Steady",
  };
  return meta[id] ? `${id} (${meta[id]})` : id;
}

function setDubSubTab(tab) {
  document.querySelectorAll("#dub-subnav .kb-subtab").forEach((btn) => {
    const active = btn.getAttribute("data-dub-tab") === tab;
    btn.classList.toggle("active", active);
    btn.setAttribute("aria-selected", active ? "true" : "false");
  });
  document.getElementById("dub-panel-live")?.classList.toggle("active", tab === "live");
  document.getElementById("dub-panel-cinema")?.classList.toggle("active", tab === "cinema");
  document.getElementById("dub-panel-studio")?.classList.toggle("active", tab === "studio");
  if (tab === "cinema") {
    void loadCinemaCapabilities();
    void pollCinemaProInstall();
  }
}

function currentVoiceStudioRecipe() {
  /** @type {{voice: string, weight: number}[]} */
  const out = [];
  for (let i = 1; i <= 3; i++) {
    const v = /** @type {HTMLSelectElement | null} */ (document.getElementById(`vc-seed-${i}`))?.value || "";
    const w = Number(/** @type {HTMLInputElement | null} */ (document.getElementById(`vc-weight-${i}`))?.value || 0);
    if (v && w > 0) {
      out.push({ voice: v, weight: w / 100.0 });
    }
  }
  return out;
}

function bindPipeWireAndVoiceStudioEvents() {
  document.querySelectorAll("#dub-subnav .kb-subtab").forEach((btn) => {
    btn.addEventListener("click", () => {
      const t = btn.getAttribute("data-dub-tab");
      if (t === "live" || t === "cinema" || t === "studio") setDubSubTab(t);
    });
  });

  // Live audio mix slider readouts.
  const bindRange = (id, outId, fmt) => {
    const inp = /** @type {HTMLInputElement | null} */ (document.getElementById(id));
    const out = document.getElementById(outId);
    if (!inp || !out) return;
    const sync = () => { out.textContent = fmt(Number(inp.value)); };
    inp.addEventListener("input", sync);
    sync();
  };
  bindRange("dub-voice-gain", "dub-voice-gain-val", (n) => `${n.toFixed(2)}×`);
  bindRange("dub-bg-gain", "dub-bg-gain-val", (n) => `${n.toFixed(2)}×`);
  bindRange("dub-duck-gain", "dub-duck-gain-val", (n) => `${Math.round(n * 100)}%`);
  bindRange("vc-weight-1", "vc-weight-1-val", (n) => `${Math.round(n)}%`);
  bindRange("vc-weight-2", "vc-weight-2-val", (n) => `${Math.round(n)}%`);
  bindRange("vc-weight-3", "vc-weight-3-val", (n) => `${Math.round(n)}%`);
  bindRange("vc-pitch", "vc-pitch-val", (n) => `${n >= 0 ? "+" : ""}${n.toFixed(1)} st`);
  bindRange("vc-speed", "vc-speed-val", (n) => `${n.toFixed(2)}×`);

  // One-click PipeWire Live Interceptor Start / Stop.
  document.getElementById("pw-start-btn")?.addEventListener("click", async () => {
    try {
      const payload = {
        app: /** @type {HTMLSelectElement | null} */ (document.getElementById("pw-app-select"))?.value || "",
        whisper_model: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-whisper-model"))?.value || "small",
        task: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-task"))?.value || "translate",
        voice: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-voice"))?.value || "auto",
        speed: Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("dub-speed"))?.value || 1.12),
        chunk_sec: Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("pw-chunk-sec"))?.value || 4.0),
        scrub_vocals: /** @type {HTMLInputElement | null} */ (document.getElementById("dub-scrub-vocals"))?.checked !== false,
        polish_dialogue: /** @type {HTMLInputElement | null} */ (document.getElementById("dub-polish-dialogue"))?.checked !== false,
        voice_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-voice-gain"))?.value || 0.78),
        bg_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-bg-gain"))?.value || 1.25),
        duck_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-duck-gain"))?.value || 0.82),
      };
      await api.pipewireBridgeStart(payload);
      showToast("PipeWire live voice-scrub & English dubbing started!", "ok");
      void loadPipeWireBridgeStatus();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not start PipeWire interceptor", "err");
    }
  });

  document.getElementById("pw-stop-btn")?.addEventListener("click", async () => {
    try {
      await api.pipewireBridgeStop();
      showToast("Stopped live dubbing & restored your normal PipeWire speakers.", "ok");
      void loadPipeWireBridgeStatus();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not stop PipeWire interceptor", "err");
    }
  });

  // Voice Creator Studio: Preview, Save, and Seed Audio Matcher.
  document.getElementById("vc-preview-btn")?.addEventListener("click", async () => {
    const recipe = currentVoiceStudioRecipe();
    if (recipe.length === 0) {
      showToast("Set at least one seed voice weight above 0%.", "err");
      return;
    }
    const text = /** @type {HTMLTextAreaElement | null} */ (document.getElementById("vc-sample-text"))?.value.trim() || "Hello from Romy Voice Studio.";
    const pitch = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("vc-pitch"))?.value || 0);
    const speed = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("vc-speed"))?.value || 1.05);
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("vc-preview-btn"));
    if (btn) { btn.disabled = true; btn.textContent = "Rendering…"; }
    try {
      const r = await api.synthesizeSpeech({ text, recipe, pitch_semitones: pitch, speed });
      const wrap = document.getElementById("vc-preview-player");
      if (wrap && r.audio_wav_base64) {
        const audio = el("audio", {
          controls: true,
          autoplay: true,
          src: `data:audio/wav;base64,${r.audio_wav_base64}`,
          style: "width:100%;height:34px;",
        });
        replaceChildren(wrap, audio);
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Voice preview failed", "err");
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = "▶ Preview Blend"; }
    }
  });

  document.getElementById("vc-save-btn")?.addEventListener("click", async () => {
    const name = /** @type {HTMLInputElement | null} */ (document.getElementById("vc-name"))?.value.trim() || "";
    const recipe = currentVoiceStudioRecipe();
    if (!name) {
      showToast("Enter a name for your custom voice first.", "err");
      return;
    }
    if (recipe.length === 0) {
      showToast("Set at least one seed voice weight above 0%.", "err");
      return;
    }
    const pitch = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("vc-pitch"))?.value || 0);
    const speed = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("vc-speed"))?.value || 1.05);
    const gender = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-gender"))?.value || "neutral";
    const age_group = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-age-group"))?.value || "average";
    const timbre = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-timbre"))?.value || "balanced";
    const extraTags = (/** @type {HTMLInputElement | null} */ (document.getElementById("vc-tags"))?.value || "")
      .split(",")
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean);
    try {
      await api.saveSpeechVoice({
        name,
        recipe,
        pitch_semitones: pitch,
        speed,
        gender,
        age_group,
        timbre,
        tags: extraTags,
        origin: "manual",
        synthetic_only: true,
      });
      showToast(`Saved synthetic tagged voice "${name}" (${gender} · ${age_group})!`, "ok");
      void loadVoiceCreatorCatalog();
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not save custom voice", "err");
    }
  });

  ["vc-filter-gender", "vc-filter-age", "vc-filter-origin"].forEach((id) => {
    document.getElementById(id)?.addEventListener("change", () => renderSavedCustomVoicesList());
  });
  document.getElementById("vc-filter-search")?.addEventListener("input", () => renderSavedCustomVoicesList());

  document.getElementById("vc-seed-file")?.addEventListener("change", async (e) => {
    const inp = /** @type {HTMLInputElement} */ (e.target);
    const file = inp.files?.[0];
    if (!file) return;
    inp.value = "";
    showToast(`Analyzing seed clip "${file.name}"…`, "ok");
    try {
      const fd = new FormData();
      fd.append("audio", file, file.name);
      const res = await api.analyzeSeedVoice(fd);
      const rec = Array.isArray(res.suggested_recipe) ? res.suggested_recipe : [];
      for (let i = 1; i <= 3; i++) {
        const sEl = /** @type {HTMLSelectElement | null} */ (document.getElementById(`vc-seed-${i}`));
        const wEl = /** @type {HTMLInputElement | null} */ (document.getElementById(`vc-weight-${i}`));
        if (i - 1 < rec.length) {
          if (sEl) sEl.value = rec[i - 1].voice;
          if (wEl) { wEl.value = String(Math.round((rec[i - 1].weight || 0) * 100)); wEl.dispatchEvent(new Event("input")); }
        } else if (wEl) {
          wEl.value = "0";
          wEl.dispatchEvent(new Event("input"));
        }
      }
      const pEl = /** @type {HTMLInputElement | null} */ (document.getElementById("vc-pitch"));
      if (pEl && typeof res.suggested_pitch_semitones === "number") {
        pEl.value = String(res.suggested_pitch_semitones);
        pEl.dispatchEvent(new Event("input"));
      }
      const gEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-gender"));
      if (gEl && res.detected_gender) gEl.value = res.detected_gender;
      const aEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-age-group"));
      if (aEl && res.detected_age_group) aEl.value = res.detected_age_group;
      const tEl = /** @type {HTMLSelectElement | null} */ (document.getElementById("vc-timbre"));
      if (tEl && res.detected_timbre) tEl.value = res.detected_timbre;
      const tgEl = /** @type {HTMLInputElement | null} */ (document.getElementById("vc-tags"));
      if (tgEl && Array.isArray(res.suggested_tags)) tgEl.value = res.suggested_tags.join(", ");
      showToast(res.note || "Seed voice matched — click ▶ Preview Blend!", "ok");
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not analyze seed clip", "err");
    }
  });
}

/* ==================== BUFFERED CINEMA DUBBER (SYNCED VIDEO + AUDIO) ==================== */

const cinemaUI = {
  sessionId: "",
  /** @type {any} */
  session: null,
  /** @type {number | null} */
  pollTimer: null,
  playingIndex: -1,
  autoStarted: false,
  waitingForNext: false,
  renderedLinesCount: 0,
  loggedSegCount: 0,
  // Continuous single-<video> MediaSource state (zero skips, never exits fullscreen!)
  /** @type {MediaSource | null} */
  mediaSource: null,
  /** @type {SourceBuffer | null} */
  sourceBuffer: null,
  objectUrl: "",
  /** @type {Set<number>} */
  appendedIndices: new Set(),
  appending: false,
  mseFailed: false,
  mseEnded: false,
  /** @type {MediaStream | null} */
  captureStream: null,
  /** @type {MediaStream | null} */
  captureExtraAudio: null,
  /** @type {MediaRecorder | null} */
  captureRecorder: null,
  captureActive: false,
  /** @type {number | null} */
  captureSliceTimer: null,
  /** @type {Record<string, string>} */
  castOverrides: {},
  /** @type {Record<string, string>} */
  castGenderOverrides: {},
  /** @type {Record<string, string>} */
  castRoleOverrides: {},
  previewingOriginal: false,
  castVoicesSyncedSession: "",
  renderedCastKey: "",
};

function currentCinemaSharedOptions() {
  return {
    whisper_model: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-whisper-model"))?.value || "small",
    task: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-task"))?.value || "translate",
    voice: /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-voice"))?.value || "auto",
    speed: Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("dub-speed"))?.value || 1.05),
    scrub_vocals: /** @type {HTMLInputElement | null} */ (document.getElementById("dub-scrub-vocals"))?.checked !== false,
    separator_mode: /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-separator-mode"))?.value || "cinema_roformer",
    voice_clone_mode: /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-voice-clone-mode"))?.value || "neural_twin",
    cinema_dsp: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-dsp-toggle"))?.checked !== false,
    polish_dialogue: /** @type {HTMLInputElement | null} */ (document.getElementById("dub-polish-dialogue"))?.checked !== false,
    iso_sync: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-iso-sync"))?.checked !== false,
    lip_sync_mode: /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-lipsync-mode"))?.value || "off",
    active_speaker_only: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-asd-toggle"))?.checked !== false,
    voice_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-voice-gain"))?.value || 0.78),
    bg_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-bg-gain"))?.value || 1.25),
    duck_gain: Number(/** @type {HTMLInputElement | null} */ (document.getElementById("dub-duck-gain"))?.value || 0.82),
    chunk_sec: Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-chunk-sec"))?.value || 10),
    buffer_target_sec: Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-buffer-sec"))?.value || 20),
    pre_process_full: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-preprocess-full"))?.checked === true,
    cast_review_first: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-cast-review"))?.checked === true,
    reuse_existing_voices: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-reuse-voices"))?.checked !== false,
    narrator_detection: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-narrator-overlap"))?.checked !== false,
    separate_overlaps: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-narrator-overlap"))?.checked !== false,
    overlap_mix_mode: /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-overlap-mix"))?.value || "sequence",
    emotion_acting: /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-emotion-acting"))?.checked !== false,
    save_cast_voices: true,
  };
}

function getCinemaVideo() {
  return /** @type {HTMLVideoElement | null} */ (document.getElementById("cinema-video-a"));
}

function pickCinemaMSEMime() {
  if (typeof MediaSource === "undefined" || typeof MediaSource.isTypeSupported !== "function") {
    return "";
  }
  const candidates = [
    'video/mp4; codecs="avc1.640028, mp4a.40.2"',
    'video/mp4; codecs="avc1.4D4028, mp4a.40.2"',
    'video/mp4; codecs="avc1.42E01E, mp4a.40.2"',
    'video/mp4; codecs="avc1.64001F, mp4a.40.2"',
  ];
  return candidates.find((m) => MediaSource.isTypeSupported(m)) || "";
}

function teardownCinemaMSE() {
  cinemaUI.appending = false;
  cinemaUI.mseEnded = false;
  cinemaUI.appendedIndices.clear();
  if (cinemaUI.mediaSource) {
    try {
      if (cinemaUI.mediaSource.readyState === "open") {
        cinemaUI.mediaSource.endOfStream();
      }
    } catch { /* ignore */ }
  }
  cinemaUI.mediaSource = null;
  cinemaUI.sourceBuffer = null;
  if (cinemaUI.objectUrl) {
    try { URL.revokeObjectURL(cinemaUI.objectUrl); } catch { /* ignore */ }
    cinemaUI.objectUrl = "";
  }
}

function ensureCinemaMSE() {
  if (cinemaUI.mseFailed) return false;
  const video = getCinemaVideo();
  if (!video) return false;
  if (cinemaUI.mediaSource) return true;
  const mime = pickCinemaMSEMime();
  if (!mime) {
    cinemaUI.mseFailed = true;
    return false;
  }
  const ms = new MediaSource();
  cinemaUI.mediaSource = ms;
  cinemaUI.objectUrl = URL.createObjectURL(ms);
  ms.addEventListener("sourceopen", () => {
    if (cinemaUI.mediaSource !== ms || cinemaUI.sourceBuffer) return;
    try {
      const sb = ms.addSourceBuffer(mime);
      try { sb.mode = "sequence"; } catch { /* default segments mode */ }
      sb.addEventListener("updateend", () => {
        cinemaUI.appending = false;
        void pumpCinemaMSE();
      });
      sb.addEventListener("error", () => {
        console.warn("[romy-cinema] SourceBuffer error; switching to single-video fallback");
        cinemaUI.mseFailed = true;
        teardownCinemaMSE();
        if (cinemaUI.autoStarted) {
          playCinemaSegmentFallback(Math.max(0, cinemaUI.playingIndex));
        }
      });
      cinemaUI.sourceBuffer = sb;
      void pumpCinemaMSE();
    } catch (err) {
      console.warn("[romy-cinema] MSE init failed; falling back to single-video mode:", err);
      cinemaUI.mseFailed = true;
      teardownCinemaMSE();
    }
  });
  video.src = cinemaUI.objectUrl;
  return true;
}

async function pumpCinemaMSE() {
  if (cinemaUI.mseFailed || cinemaUI.appending) return;
  const sess = cinemaUI.session;
  const segs = Array.isArray(sess?.segments) ? sess.segments : [];
  if (segs.length === 0) return;

  if (!ensureCinemaMSE()) return;
  const ms = cinemaUI.mediaSource;
  const sb = cinemaUI.sourceBuffer;
  if (!ms || !sb || ms.readyState !== "open" || sb.updating) return;

  // Strictly append segments in contiguous order 0, 1, 2, ...
  let nextExpected = 0;
  while (cinemaUI.appendedIndices.has(nextExpected)) nextExpected++;
  const nextSeg = segs.find((s) => s.index === nextExpected);

  if (!nextSeg) {
    // All currently available segments are buffered; close stream cleanly on EOF.
    if (sess.source_eof && !cinemaUI.mseEnded && cinemaUI.appendedIndices.size >= segs.length && !sb.updating) {
      cinemaUI.mseEnded = true;
      try { ms.endOfStream(); } catch { /* ignore */ }
    }
    return;
  }

  cinemaUI.appending = true;
  const sessId = cinemaUI.sessionId;
  try {
    const resp = await fetch(nextSeg.url);
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
    const buf = await resp.arrayBuffer();
    if (cinemaUI.sessionId !== sessId || cinemaUI.mediaSource !== ms || !cinemaUI.sourceBuffer || ms.readyState !== "open") {
      cinemaUI.appending = false;
      return;
    }
    try {
      cinemaUI.appendedIndices.add(nextSeg.index);
      sb.appendBuffer(buf);
      console.debug(
        `[romy-cinema] buffered seg #${nextSeg.index + 1} (${formatCinemaClock(nextSeg.start_sec)}–${formatCinemaClock(nextSeg.end_sec)}) in ${nextSeg.dub_ms || 0}ms${nextSeg.lip_sync_frames ? ` · lipsync ${nextSeg.lip_sync_frames}f` : ""}`
      );
    } catch (appendErr) {
      cinemaUI.appendedIndices.delete(nextSeg.index);
      if (appendErr && appendErr.name === "QuotaExceededError") {
        // Evict already-watched media behind playhead - 30s and retry automatically on updateend.
        const v = getCinemaVideo();
        const trimTo = Math.max(0, (v?.currentTime || 0) - 30);
        if (trimTo > 5 && !sb.updating) {
          sb.remove(0, trimTo);
          return;
        }
      }
      throw appendErr;
    }
  } catch (err) {
    console.warn("[romy-cinema] MSE append failed; switching to single-video fallback:", err);
    cinemaUI.appending = false;
    cinemaUI.mseFailed = true;
    teardownCinemaMSE();
    if (cinemaUI.autoStarted) {
      playCinemaSegmentFallback(Math.max(0, cinemaUI.playingIndex));
    }
  }
}

function formatCinemaClock(sec) {
  const s = Math.max(0, Math.floor(Number(sec) || 0));
  const m = Math.floor(s / 60);
  const r = s % 60;
  return `${m}:${String(r).padStart(2, "0")}`;
}

let cinemaProInstallPoll = null;

async function pollCinemaProInstall() {
  const bar = document.getElementById("cinema-pro-install-bar");
  const msgEl = document.getElementById("cinema-pro-install-msg");
  const pctEl = document.getElementById("cinema-pro-install-pct");
  const fillEl = document.getElementById("cinema-pro-install-fill");
  try {
    const st = await api.speechStatus();
    const job = st?.install_job;
    const isCinemaInstall = job && (job.type === "speech.install_pro" || job.type === "speech.install_lipsync");
    if (isCinemaInstall && (job.status === "queued" || job.status === "running")) {
      bar?.classList.remove("hidden");
      const p = Math.round(Number(job.progress || 0));
      if (msgEl) msgEl.textContent = job.message || "Installing Cinema AI Pack…";
      if (pctEl) pctEl.textContent = `${p}%`;
      if (fillEl) fillEl.style.width = `${Math.max(4, p)}%`;
      return;
    }
    if (cinemaProInstallPoll !== null) {
      window.clearInterval(cinemaProInstallPoll);
      cinemaProInstallPoll = null;
    }
    if (isCinemaInstall) {
      if (job.status === "succeeded") {
        bar?.classList.add("hidden");
        showToast(job.message || "Cinema AI Pack installed and ready!", "ok");
      } else if (job.status === "failed") {
        bar?.classList.remove("hidden");
        if (msgEl) msgEl.textContent = `Install failed: ${job.error || job.message || "unknown error"}`;
        if (pctEl) pctEl.textContent = "ERR";
      }
    }
    await loadCinemaCapabilities();
  } catch {
    // transient poll error
  }
}

async function loadCinemaCapabilities() {
  const pillEl = document.getElementById("cinema-caps-pill");
  const proPill = document.getElementById("cinema-pro-pill");
  const proBtn = document.getElementById("cinema-install-pro-btn");
  const lsPill = document.getElementById("cinema-lipsync-pill");
  const w2lBtn = document.getElementById("cinema-install-wav2lip-btn");
  const mtBtn = document.getElementById("cinema-install-musetalk-btn");
  const cloneSelect = /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-voice-clone-mode"));
  if (!pillEl) return;
  try {
    const res = await api.cinemaCapabilities();
    const caps = res.capabilities || {};
    const tools = [];
    if (caps.has_ffmpeg) tools.push("ffmpeg");
    if (caps.has_ytdlp) tools.push("yt-dlp");
    if (caps.has_rubberband) tools.push("rubberband");
    if (caps.has_mpv) tools.push("mpv");
    pillEl.textContent = tools.length > 0 ? `ready · ${tools.join(" + ")}` : "ffmpeg missing";
    pillEl.className = caps.has_ffmpeg ? "pill pill-ok" : "pill pill-err";

    const proReady = Boolean(caps.has_roformer && caps.has_voice_cloner);
    if (proPill) {
      proPill.classList.remove("hidden");
      if (proReady) {
        proPill.textContent = "✨ BS-RoFormer + Qwen3-TTS Cloner Ready";
        proPill.className = "pill pill-ok";
      } else if (caps.has_torch_cuda) {
        proPill.textContent = "Acoustic Twin Ready · Pro Pack partial";
        proPill.className = "pill pill-info";
      } else {
        proPill.textContent = "Acoustic Twin Active (MDX-Net)";
        proPill.className = "pill pill-purple";
      }
    }
    if (proBtn) {
      proBtn.classList.toggle("hidden", proReady);
    }
    const hasW2L = Boolean(caps.has_wav2lip);
    const hasMT = Boolean(caps.has_musetalk);
    if (lsPill) {
      lsPill.classList.remove("hidden");
      if (hasMT && hasW2L) {
        lsPill.textContent = "👄 Lip-Sync Ready (Wav2Lip + MuseTalk 1.5)";
        lsPill.className = "pill pill-ok";
      } else if (hasW2L) {
        lsPill.textContent = "👄 Wav2Lip-GAN Ready";
        lsPill.className = "pill pill-ok";
      } else if (hasMT) {
        lsPill.textContent = "👄 MuseTalk 1.5 Ready";
        lsPill.className = "pill pill-ok";
      } else {
        lsPill.textContent = "Stage 2 Lip-Sync Optional";
        lsPill.className = "pill pill-muted";
      }
    }
    w2lBtn?.classList.toggle("hidden", hasW2L);
    mtBtn?.classList.toggle("hidden", hasMT);
    const ovPill = document.getElementById("cinema-overlap-pill");
    const ovBtn = document.getElementById("cinema-install-overlap-btn");
    const hasOv = Boolean(caps.has_overlap_separator);
    if (ovPill) {
      ovPill.classList.remove("hidden");
      ovPill.textContent = hasOv ? "🔀 SepFormer Overlap Ready" : "🔀 Spatial Overlap Active";
      ovPill.className = hasOv ? "pill pill-ok" : "pill pill-info";
    }
    ovBtn?.classList.toggle("hidden", hasOv);
    if (proReady && cloneSelect && !cloneSelect.dataset.userPicked) {
      cloneSelect.value = "neural_twin";
    }
  } catch {
    pillEl.textContent = "unavailable";
    pillEl.className = "pill pill-muted";
  }
}

function resetCinemaPlayerElements() {
  teardownCinemaMSE();
  const video = getCinemaVideo();
  if (video) {
    video.pause();
    video.removeAttribute("src");
    video.load();
  }
  cinemaUI.playingIndex = -1;
  cinemaUI.autoStarted = false;
  cinemaUI.waitingForNext = false;
  cinemaUI.renderedLinesCount = 0;
  cinemaUI.loggedSegCount = 0;
  cinemaUI.mseFailed = false;
  cinemaUI.castOverrides = {};
  cinemaUI.castGenderOverrides = {};
  cinemaUI.castRoleOverrides = {};
  cinemaUI.previewingOriginal = false;
  cinemaUI.castVoicesSyncedSession = "";
  cinemaUI.renderedCastKey = "";
  document.getElementById("cinema-cast-review-card")?.classList.add("hidden");
  const subEl = document.getElementById("cinema-subtitle-overlay");
  if (subEl) subEl.innerHTML = "";
  const posterEl = /** @type {HTMLImageElement | null} */ (document.getElementById("cinema-poster-bg"));
  if (posterEl) {
    posterEl.removeAttribute("src");
    posterEl.classList.add("hidden");
  }
  const veil = document.getElementById("cinema-buffering-veil");
  veil?.classList.remove("is-ready");
  document.getElementById("cinema-veil-processing")?.classList.remove("hidden");
  document.getElementById("cinema-veil-ready")?.classList.add("hidden");
  const logEl = document.getElementById("cinema-script-log");
  if (logEl) {
    replaceChildren(logEl, el("div", { className: "muted small" }, "Buffering first synchronized dubbed segments…"));
  }
}

function updateCinemaSubtitleOverlay(videoEl) {
  const overlay = document.getElementById("cinema-subtitle-overlay");
  const ccToggle = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-cc-toggle"));
  if (!overlay) return;
  if (ccToggle && !ccToggle.checked) {
    overlay.innerHTML = "";
    return;
  }
  const segs = Array.isArray(cinemaUI.session?.segments) ? cinemaUI.session.segments : [];
  if (segs.length === 0) {
    overlay.innerHTML = "";
    return;
  }
  const t = Number(videoEl?.currentTime || 0);
  let seg = null;
  let localT = t;
  if (!cinemaUI.mseFailed && cinemaUI.mediaSource) {
    // Continuous MSE timeline: map global video.currentTime -> matching segment & local offset.
    seg = segs.find((s) => t >= (s.start_sec || 0) - 0.05 && t <= (s.end_sec || 0) + 0.05) || segs[segs.length - 1];
    if (seg) {
      cinemaUI.playingIndex = seg.index;
      localT = Math.max(0, t - (seg.start_sec || 0));
    }
  } else {
    seg = segs.find((s) => s.index === cinemaUI.playingIndex);
  }
  if (!seg || !Array.isArray(seg.lines) || seg.lines.length === 0) {
    overlay.innerHTML = "";
    return;
  }
  const activeLines = seg.lines.filter((ln) => localT >= Math.max(0, (ln.start || 0) - 0.15) && localT <= (ln.end || 0) + 0.45);
  if (activeLines.length === 0) {
    overlay.innerHTML = "";
    return;
  }
  const ln = activeLines[activeLines.length - 1];
  replaceChildren(
    overlay,
    el(
      "div",
      {
        style: "display:inline-block;max-width:92%;padding:6px 14px;border-radius:8px;background:rgba(7,9,14,0.82);color:#fff;font-size:1.05rem;line-height:1.35;box-shadow:0 2px 10px rgba(0,0,0,0.5);",
      },
      el("span", { style: "color:var(--accent);font-weight:600;margin-right:6px;" }, `${ln.speaker_id || "Speaker"}:`),
      el("span", null, ln.text || ""),
      ln.source_text && ln.source_text !== ln.text
        ? el("div", { style: "font-size:0.78rem;color:#cbd5e1;font-style:italic;margin-top:2px;" }, ln.source_text)
        : null
    )
  );
}

function playCinemaSegmentFallback(idx) {
  const segs = Array.isArray(cinemaUI.session?.segments) ? cinemaUI.session.segments : [];
  const seg = segs.find((s) => s.index === idx);
  const video = getCinemaVideo();
  if (!seg || !video) return;
  document.getElementById("cinema-buffering-veil")?.classList.add("hidden");
  cinemaUI.waitingForNext = false;
  cinemaUI.playingIndex = idx;
  // Reuse the SAME <video> element in-place so native fullscreen never drops!
  video.src = seg.url;
  video.currentTime = 0;
  void video.play().catch(() => {});
}

function seekOrPlayCinemaAt(segIndex, offsetSec = 0) {
  const segs = Array.isArray(cinemaUI.session?.segments) ? cinemaUI.session.segments : [];
  const seg = segs.find((s) => s.index === segIndex);
  const video = getCinemaVideo();
  if (!seg || !video) return;

  document.getElementById("cinema-buffering-veil")?.classList.add("hidden");
  cinemaUI.autoStarted = true;
  cinemaUI.waitingForNext = false;

  if (!cinemaUI.mseFailed && ensureCinemaMSE()) {
    void pumpCinemaMSE();
    const targetSec = Math.max(0, (seg.start_sec || 0) + Math.max(0, offsetSec));
    if (video.buffered && video.buffered.length > 0) {
      const maxBuf = video.buffered.end(video.buffered.length - 1);
      if (targetSec <= maxBuf) {
        try { video.currentTime = targetSec; } catch { /* ignore */ }
      }
    }
    cinemaUI.playingIndex = segIndex;
    void video.play().catch(() => {});
    return;
  }
  playCinemaSegmentFallback(segIndex);
}

function renderCinemaCastReviewBoard(sess) {
  const card = document.getElementById("cinema-cast-review-card");
  const summaryEl = document.getElementById("cinema-cast-summary");
  const listEl = document.getElementById("cinema-cast-list");
  const pass2Btn = document.getElementById("cinema-start-pass2-btn");
  if (!card || !listEl) return;

  const cast = Array.isArray(sess?.cast) ? sess.cast : [];
  const isReview = sess?.state === "cast_ready";
  const castToggleBtn = document.getElementById("cinema-cast-toggle-btn");
  if (castToggleBtn) {
    castToggleBtn.classList.toggle("hidden", cast.length === 0 && !isReview);
    castToggleBtn.textContent = cast.length > 0 ? `🎭 Cast (${cast.length})` : "🎭 Cast";
  }
  if (cast.length === 0 && !isReview) {
    card.classList.add("hidden");
    return;
  }
  card.classList.remove("hidden");

  pass2Btn?.classList.toggle("hidden", !isReview);
  const canWatchOrig = isReview && Boolean(sess?.source_url);
  document.getElementById("cinema-watch-orig-btn")?.classList.toggle("hidden", !canWatchOrig);
  document.getElementById("cinema-cast-all-male-btn")?.classList.toggle("hidden", !isReview || cast.length === 0);
  document.getElementById("cinema-cast-all-female-btn")?.classList.toggle("hidden", !isReview || cast.length === 0);
  document.getElementById("cinema-cast-reset-btn")?.classList.toggle("hidden", !isReview || cast.length === 0);

  if (summaryEl) {
    summaryEl.textContent = isReview
      ? (cast.length > 0
          ? `Pass 1 heard ${sess.utterances_analyzed || 0} lines across the whole title → ${cast.length} character(s) profiled. Watch Original or jump to any character, flip Male/Female/Narrator, then start Pass 2 from 00:00.`
          : `Pass 1 completed — no distinct multi-second speech clusters met threshold yet. Click Start Pass 2 to render with automatic speaker detection.`)
      : `${cast.length} locked Voice Maker character(s) (${sess.utterances_analyzed || 0} lines analyzed across full title) — rendered from 00:00 with real Neural Voice Twins.`;
  }

  const customVoices = voiceCreatorUI.customVoices || [];
  const builtinVoices = voiceCreatorUI.builtinVoices || [];
  const ovSig = JSON.stringify([cinemaUI.castOverrides, cinemaUI.castGenderOverrides, cinemaUI.castRoleOverrides]);
  const castKey = `${sess.id}:${sess.state}:${cast.map((c) => `${c.speaker_id}=${c.voice_id}:${c.gender}:${c.role}`).join(",")}:${customVoices.length}:${ovSig}`;
  if (cinemaUI.renderedCastKey === castKey) return;
  cinemaUI.renderedCastKey = castKey;

  if (cast.length === 0) {
    replaceChildren(listEl, el("div", { className: "muted small" }, "Click '🎬 Start Pass 2: Render Complete Film from 00:00' to proceed with rendering."));
    return;
  }

  const jumpOriginalTo = (sec) => {
    const srcUrl = sess?.source_url;
    const video = getCinemaVideo();
    if (!srcUrl || !video) return;
    cinemaUI.previewingOriginal = true;
    document.getElementById("cinema-poster-veil")?.classList.add("hidden");
    const absUrl = new URL(srcUrl, window.location.origin).href;
    if (video.src !== absUrl) {
      video.src = absUrl;
      video.load();
    }
    const seekAndPlay = () => {
      try {
        video.currentTime = Math.max(0, Number(sec || 0));
      } catch {
        // ignore seek before metadata
      }
      void video.play().catch(() => {});
    };
    if (video.readyState >= 1) {
      seekAndPlay();
    } else {
      video.addEventListener("loadedmetadata", seekAndPlay, { once: true });
    }
    video.scrollIntoView({ behavior: "smooth", block: "nearest" });
  };

  replaceChildren(
    listEl,
    ...cast.map((cm) => {
      const selectedVoice = cinemaUI.castOverrides[cm.speaker_id] || cm.voice_id;
      const effGender = cinemaUI.castGenderOverrides[cm.speaker_id] || cm.gender || "neutral";
      const effRole = cinemaUI.castRoleOverrides[cm.speaker_id] || cm.role || "character";
      const voiceSel = /** @type {HTMLSelectElement} */ (
        el(
          "select",
          {
            disabled: !isReview,
            style: "flex:1;min-width:155px;",
            onChange: (e) => {
              cinemaUI.castOverrides[cm.speaker_id] = /** @type {HTMLSelectElement} */ (e.target).value;
            },
          },
          ...customVoices.map((cv) =>
            el(
              "option",
              { value: cv.id, selected: cv.id === selectedVoice },
              `${cv.engine === "qwen3_twin" || cv.twin_ref_path ? "🧬" : "★"} ${cv.name} (${cv.gender || "neutral"} · ${cv.age_group || "average"}${cv.timbre ? " · " + cv.timbre : ""})`
            )
          ),
          ...builtinVoices.map((v) =>
            el("option", { value: v, selected: v === selectedVoice }, formatKokoroVoiceLabel(v))
          )
        )
      );
      if (!Array.from(voiceSel.options).some((o) => o.value === selectedVoice)) {
        voiceSel.prepend(el("option", { value: selectedVoice, selected: true }, `🧬 ${cm.voice_name || selectedVoice} (${effGender} · ${cm.age_group})`));
      }
      voiceSel.value = selectedVoice;

      const genderSel = /** @type {HTMLSelectElement} */ (
        el(
          "select",
          {
            disabled: !isReview,
            title: "Override speaker gender if auto-detection guessed wrong (e.g. excited male voice)",
            style: "width:auto;min-width:96px;padding:4px 8px;",
            onChange: (e) => {
              cinemaUI.castGenderOverrides[cm.speaker_id] = /** @type {HTMLSelectElement} */ (e.target).value;
              cinemaUI.renderedCastKey = "";
              renderCinemaCastReviewBoard(sess);
            },
          },
          el("option", { value: "male", selected: effGender === "male" }, "👨 Male"),
          el("option", { value: "female", selected: effGender === "female" }, "👩 Female"),
          el("option", { value: "neutral", selected: effGender === "neutral" }, "Neutral")
        )
      );
      genderSel.value = effGender;

      const roleSel = /** @type {HTMLSelectElement} */ (
        el(
          "select",
          {
            disabled: !isReview,
            title: "Override whether this speaker is an on-screen character or off-screen voice-over narrator",
            style: "width:auto;min-width:118px;padding:4px 8px;",
            onChange: (e) => {
              cinemaUI.castRoleOverrides[cm.speaker_id] = /** @type {HTMLSelectElement} */ (e.target).value;
              cinemaUI.renderedCastKey = "";
              renderCinemaCastReviewBoard(sess);
            },
          },
          el("option", { value: "character", selected: effRole !== "narrator" }, "🎬 Character"),
          el("option", { value: "narrator", selected: effRole === "narrator" }, "🎙 Narrator")
        )
      );
      roleSel.value = effRole === "narrator" ? "narrator" : "character";

      const nameInput = /** @type {HTMLInputElement} */ (
        el("input", {
          type: "text",
          value: cm.voice_name || `Voice-${cm.speaker_id?.replace(/\D+/g, "") || "1"}`,
          placeholder: "Name this voice profile…",
          style: "flex:1;min-width:130px;padding:4px 8px;font-size:12px;",
        })
      );
      const saveProfileBtn = /** @type {HTMLButtonElement} */ (
        el(
          "button",
          {
            type: "button",
            className: "btn btn-sm",
            title: "Set this name and save the voice profile permanently to your Voice Profiles stack for reuse",
            onClick: async () => {
              const chosenName = (nameInput.value || "").trim();
              if (!chosenName) {
                showToast("Enter a name for this voice profile first.", "err");
                return;
              }
              const targetId = cinemaUI.castOverrides[cm.speaker_id] || cm.voice_id;
              if (!String(targetId || "").startsWith("custom:")) {
                showToast("Select a Neural Twin / custom voice profile to save.", "err");
                return;
              }
              saveProfileBtn.disabled = true;
              const prevTxt = saveProfileBtn.textContent;
              saveProfileBtn.textContent = "Saving…";
              try {
                const res = await api.saveSpeechVoiceProfile({
                  voice_id: targetId,
                  name: chosenName,
                  gender: effGender,
                  age_group: cm.age_group || "average",
                  role: effRole,
                });
                if (Array.isArray(res?.custom_voices)) {
                  voiceCreatorUI.customVoices = res.custom_voices;
                  renderSavedCustomVoicesList();
                }
                cm.voice_name = chosenName;
                cinemaUI.renderedCastKey = "";
                renderCinemaCastReviewBoard(sess);
                showToast(`💾 Saved "${chosenName}" to your Voice Profiles stack!`, "ok");
              } catch (e) {
                showToast(e instanceof Error ? e.message : "Failed to save voice profile", "err");
              } finally {
                saveProfileBtn.disabled = false;
                saveProfileBtn.textContent = prevTxt || "💾 Save Profile";
              }
            },
          },
          "💾 Save Profile"
        )
      );

      return el(
        "div",
        { className: "cinema-cast-card" },
        el(
          "div",
          { style: "display:flex;justify-content:space-between;align-items:center;gap:6px;flex-wrap:wrap;" },
          el("strong", null, `${cm.speaker_id} → ${cm.voice_name || cm.voice_id}`),
          el("span", { className: "muted small" }, `${cm.utterance_count || 0} lines · ${Number(cm.speech_sec || 0).toFixed(1)}s heard`)
        ),
        el(
          "div",
          { className: "connector-pills" },
          cm.voice_engine === "qwen3-tts-twin" || cm.twin_ref_path
            ? pill("🧬 Neural Voice Twin (Qwen3-TTS)", "purple")
            : pill("Kokoro TTS", "muted"),
          effRole === "narrator"
            ? pill("🎙 NARRATOR (Voice-Over)", "warn")
            : pill("🎬 ON-SCREEN CHARACTER", "ok"),
          pill(effGender, effGender === "female" ? "purple" : effGender === "male" ? "info" : "muted"),
          pill(cm.age_group || "average", "ok"),
          cm.timbre ? pill(cm.timbre, "muted") : null,
          cm.reused_existing ? pill("♻ Reused Saved Profile", "info") : pill("✦ Fresh Voice Twin", "purple"),
          cm.pitch_hz ? el("span", { className: "muted small" }, `${Math.round(cm.pitch_hz)} Hz · first @ ${formatCinemaClock(cm.first_seen_sec || 0)}`) : null
        ),
        isReview
          ? el(
              "div",
              { style: "display:flex;gap:6px;align-items:center;flex-wrap:wrap;margin:4px 0;" },
              genderSel,
              roleSel,
              canWatchOrig
                ? el(
                    "button",
                    {
                      type: "button",
                      className: "btn btn-sm",
                      title: `Watch & hear this speaker in the original video at ${formatCinemaClock(cm.first_seen_sec || 0)}`,
                      onClick: () => jumpOriginalTo(cm.first_seen_sec || 0),
                    },
                    `👀 @ ${formatCinemaClock(cm.first_seen_sec || 0)}`
                  )
                : null
            )
          : null,
        String(selectedVoice || "").startsWith("custom:")
          ? el(
              "div",
              { style: "display:flex;gap:6px;align-items:center;margin:2px 0;" },
              nameInput,
              saveProfileBtn
            )
          : null,
        cm.role_reason ? el("div", { className: "muted small" }, `Role: ${cm.role_reason}`) : null,
        cm.match_note ? el("div", { className: "muted small" }, cm.match_note) : null,
        cm.sample_quote ? el("div", { className: "cinema-cast-quote" }, `“${cm.sample_quote}”`) : null,
        el(
          "div",
          { style: "display:flex;gap:6px;align-items:center;margin-top:auto;" },
          voiceSel,
          el(
            "button",
            {
              type: "button",
              className: "btn btn-sm",
              title: "Preview this character's assigned Neural Voice Twin",
              onClick: async () => {
                const vid = cinemaUI.castOverrides[cm.speaker_id] || cm.voice_id;
                const sample = `Hello, I am the voice profile assigned to ${cm.speaker_id} for this video.`;
                try {
                  const r = await api.synthesizeSpeech({ text: sample, voice: vid, speed: cm.speed || 1.04 });
                  if (r.qwen_tts_error && r.voice_engine !== "qwen3-tts-twin") {
                    showToast(`Qwen3-TTS error (fallback Kokoro): ${r.qwen_tts_error}`, "err");
                  } else if (r.voice_engine === "qwen3-tts-twin") {
                    showToast(`🧬 Playing real Qwen3-TTS Neural Voice Twin (${cm.voice_name || cm.speaker_id})`, "ok");
                  }
                  if (r.audio_wav_base64) {
                    const audio = new Audio(`data:audio/wav;base64,${r.audio_wav_base64}`);
                    void audio.play();
                  }
                } catch (e) {
                  showToast(e instanceof Error ? e.message : "Voice preview failed", "err");
                }
              },
            },
            "▶ Preview"
          )
        )
      );
    })
  );
}

function renderCinemaSessionSnapshot(sess) {
  if (!sess) return;
  cinemaUI.session = sess;

  const titleEl = document.getElementById("cinema-session-title");
  const statePill = document.getElementById("cinema-state-pill");
  const langPill = document.getElementById("cinema-lang-pill");
  const noteEl = document.getElementById("cinema-status-note");
  const statsEl = document.getElementById("cinema-buffer-stats");
  const barEl = document.getElementById("cinema-buffer-bar");
  const playBtn = document.getElementById("cinema-play-btn");
  const dlBtn = /** @type {HTMLAnchorElement | null} */ (document.getElementById("cinema-download-btn"));
  const mpvBtn = document.getElementById("cinema-mpv-btn");
  const stopBtn = document.getElementById("cinema-stop-btn");
  const veil = document.getElementById("cinema-buffering-veil");
  const veilProc = document.getElementById("cinema-veil-processing");
  const veilReady = document.getElementById("cinema-veil-ready");
  const veilTitle = document.getElementById("cinema-veil-title");
  const veilSub = document.getElementById("cinema-veil-sub");
  const veilPct = document.getElementById("cinema-veil-pct");
  const veilFill = document.getElementById("cinema-veil-progress-fill");
  const posterEl = /** @type {HTMLImageElement | null} */ (document.getElementById("cinema-poster-bg"));
  const readyMeta = document.getElementById("cinema-ready-meta");
  const readyTitle = document.getElementById("cinema-ready-title");
  const readySub = document.getElementById("cinema-ready-sub");

  if (posterEl && sess.poster_url) {
    if (!posterEl.getAttribute("src") || !posterEl.getAttribute("src").includes(sess.poster_url)) {
      posterEl.src = sess.poster_url;
    }
    posterEl.classList.remove("hidden");
  }

  if (titleEl) titleEl.textContent = sess.title || "Cinema Player";
  if (statePill) {
    statePill.textContent = sess.state || "buffering";
    statePill.className =
      sess.state === "ready" || sess.state === "completed"
        ? "pill pill-ok"
        : sess.state === "error"
          ? "pill pill-err"
          : sess.state === "buffering" || sess.state === "analyzing_cast" || sess.state === "rendering" || sess.state === "cast_ready"
            ? "pill pill-info"
            : "pill pill-muted";
  }

  // Refresh Voice Maker catalog automatically once Pass 1 discovers & saves new tagged cast voices!
  if (Array.isArray(sess.cast) && sess.cast.length > 0 && cinemaUI.castVoicesSyncedSession !== sess.id) {
    cinemaUI.castVoicesSyncedSession = sess.id;
    cinemaUI.castOverrides = {};
    void loadVoiceCreatorCatalog();
  }
  renderCinemaCastReviewBoard(sess);
  if (langPill) {
    if (sess.detected_language) {
      langPill.textContent = `${String(sess.detected_language).toUpperCase()} → EN${sess.polished_by ? ` (${sess.polished_by})` : ""}`;
      langPill.classList.remove("hidden");
    } else {
      langPill.classList.add("hidden");
    }
  }
  if (noteEl) noteEl.textContent = sess.last_error || sess.note || "";
  const totalHint = sess.total_duration_sec > 0 ? ` / ${formatCinemaClock(sess.total_duration_sec)}` : "";
  const segs = Array.isArray(sess.segments) ? sess.segments : [];
  if (statsEl) {
    statsEl.textContent = `${Number(sess.buffered_sec || 0).toFixed(1)}s buffered (${segs.length} segs${totalHint})`;
  }
  if (barEl) {
    const pct = Math.min(100, Math.max(0, Number(sess.buffer_pct || 0)));
    barEl.style.width = `${pct}%`;
    barEl.style.background = sess.ready_to_play ? "#22c55e" : "var(--accent)";
  }

  const hasSegs = segs.length > 0;
  const canView = sess.pre_process_full ? Boolean(sess.ready_to_play && hasSegs) : hasSegs;
  playBtn?.classList.toggle("hidden", !canView);
  document.getElementById("cinema-fullscreen-btn")?.classList.toggle("hidden", !canView);
  if (dlBtn) {
    dlBtn.classList.toggle("hidden", !canView);
    if (sess.download_url) dlBtn.href = sess.download_url;
  }
  mpvBtn?.classList.toggle("hidden", !canView);
  stopBtn?.classList.toggle("hidden", sess.state === "stopped" || sess.state === "completed");

  // Quietly feed newly buffered fMP4 segments into continuous MediaSource (zero UI popups, zero skips!).
  if (hasSegs && (!sess.pre_process_full || sess.ready_to_play)) {
    if (segs.length > cinemaUI.loggedSegCount) {
      cinemaUI.loggedSegCount = segs.length;
    }
    void pumpCinemaMSE();
  }

  const pctNum = Math.min(100, Math.max(0, Number(sess.pre_process_full ? (sess.render_pct || sess.buffer_pct || 0) : (sess.buffer_pct || 0))));
  if (veilPct) veilPct.textContent = `${Math.round(pctNum)}%`;
  if (veilFill) veilFill.style.width = `${Math.max(pctNum, (sess.state === "buffering" || sess.state === "analyzing_cast" || sess.state === "rendering") ? 6 : 0)}%`;

  // Light up the animated Cinema processing stages live as chunks arrive.
  const stepsHost = document.getElementById("cinema-stage-steps");
  const lsStepEl = document.getElementById("cinema-step-lipsync");
  const hasNeuralLS = sess.lip_sync_mode === "wav2lip_gan" || sess.lip_sync_mode === "musetalk";
  lsStepEl?.classList.toggle("hidden", !hasNeuralLS);
  if (stepsHost) {
    const activeStep = sess.ready_to_play ? 6 : sess.state === "analyzing_cast" ? 1 : sess.state === "cast_ready" ? 2 : segs.length > 0 ? (hasNeuralLS ? 5 : 4) : Number(sess.ingested_chunks || 0) > 0 ? 2 : 1;
    stepsHost.querySelectorAll(".cinema-step").forEach((node) => {
      const n = Number(node.getAttribute("data-step") || 0);
      node.classList.toggle("done", n < activeStep);
      node.classList.toggle("active", n === activeStep);
    });
  }

  if (!cinemaUI.autoStarted && (sess.state === "buffering" || sess.state === "analyzing_cast" || sess.state === "cast_ready" || sess.state === "rendering") && !(sess.state === "cast_ready" && cinemaUI.previewingOriginal)) {
    veil?.classList.remove("hidden", "is-ready");
    veilProc?.classList.remove("hidden");
    veilReady?.classList.add("hidden");
    document.getElementById("cinema-veil-pass2-actions")?.classList.toggle("hidden", sess.state !== "cast_ready");
    if (veilTitle) {
      if (sess.state === "analyzing_cast") {
        veilTitle.textContent = "Pass 1/2: Whole-Title Cast Discovery & Synthetic Voice Profiling…";
      } else if (sess.state === "cast_ready") {
        veilTitle.textContent = "Cast Voices Ready — Preview Below or Start Pass 2 Render";
      } else if (sess.state === "rendering") {
        veilTitle.textContent = `Pass 2/2: Rendering Complete Film from 00:00 (${Math.round(pctNum)}%)…`;
      } else {
        veilTitle.textContent = sess.title && !sess.title.startsWith("http")
          ? sess.title
          : `Filling Cinema Buffer (${Number(sess.buffered_sec || 0).toFixed(1)}s / ${Number(sess.buffer_target_sec || 20).toFixed(0)}s)…`;
      }
    }
    if (veilSub) veilSub.textContent = sess.note || "Scrubbing old voices, translating natural spoken English, locking mouth timing…";
  } else if (sess.ready_to_play && !cinemaUI.autoStarted && hasSegs) {
    document.getElementById("cinema-veil-pass2-actions")?.classList.add("hidden");
    // Pre-buffer complete! Show sleek glowing Play Dubbed Video launch screen over the poster.
    veil?.classList.remove("hidden");
    veil?.classList.add("is-ready");
    veilProc?.classList.add("hidden");
    veilReady?.classList.remove("hidden");
    const langTag = sess.detected_language ? `${String(sess.detected_language).toUpperCase()} → EN` : "ENGLISH DUB";
    const engineTag = (sess.voice_engine === "qwen3-tts-twin" || sess.voice_engine === "qwen3-tts-clone")
      ? " · 🧬 NEURAL VOICE TWINS"
      : sess.voice_engine === "kokoro-acoustic-twin"
        ? " · 🎙 ACOUSTIC TWIN"
        : "";
    const lsTag = sess.lip_sync_engine
      ? ` · 👄 ${sess.lip_sync_engine.toUpperCase()}`
      : hasNeuralLS
        ? " · 👄 NEURAL LIP-SYNC"
        : "";
    if (readyMeta) readyMeta.textContent = `${langTag}${engineTag}${lsTag} · ${Number(sess.buffered_sec || 0).toFixed(1)}s PRE-BUFFERED · READY`;
    if (readyTitle) readyTitle.textContent = sess.title || "Dubbed Video Ready";
    if (readySub) {
      const sepTag = sess.separator_used ? ` · ${sess.separator_used.includes("roformer") ? "BS-RoFormer HQ" : "MDX-Net"}` : "";
      readySub.textContent = `Pure overlay-free video · Original voices scrubbed${sepTag} · English actors mixed into original music & SFX${sess.polished_by ? ` (${sess.polished_by})` : ""}`;
    }
  } else if (cinemaUI.mseFailed && cinemaUI.waitingForNext) {
    const nextSeg = segs.find((s) => s.index === cinemaUI.playingIndex + 1);
    if (nextSeg) {
      playCinemaSegmentFallback(nextSeg.index);
    } else if (sess.source_eof) {
      cinemaUI.waitingForNext = false;
    }
  }

  // Quietly update collapsible film script log (only visible if user expands <details>).
  const allLines = [];
  for (const sg of segs) {
    for (const ln of Array.isArray(sg.lines) ? sg.lines : []) {
      allLines.push({ seg: sg, line: ln });
    }
  }
  const countEl = document.getElementById("cinema-script-count");
  if (countEl) countEl.textContent = `${allLines.length} lines`;
  if (allLines.length !== cinemaUI.renderedLinesCount) {
    cinemaUI.renderedLinesCount = allLines.length;
    const logEl = document.getElementById("cinema-script-log");
    if (logEl) {
      if (allLines.length === 0) {
        replaceChildren(logEl, el("div", { className: "muted small" }, "No spoken dialogue lines detected yet…"));
      } else {
        replaceChildren(
          logEl,
          ...allLines.map(({ seg, line }) =>
            el(
              "div",
              {
                className: "card",
                style: "padding:8px 10px;margin:0;cursor:pointer;border-left:2px solid var(--accent);",
                onClick: () => seekOrPlayCinemaAt(seg.index, line.start || 0),
              },
              el(
                "div",
                { style: "display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-bottom:3px;" },
                pill(formatCinemaClock((seg.start_sec || 0) + (line.start || 0)), "muted"),
                pill(
                  `${(line.voice_engine === "qwen3-tts-twin" || line.voice_engine === "qwen3-tts-clone") ? "🧬 " : line.voice_engine === "kokoro-acoustic-twin" ? "🎙 " : ""}${line.speaker_id || "Speaker"} · ${line.voice || "voice"}`,
                  (line.voice_engine === "qwen3-tts-twin" || line.voice_engine === "qwen3-tts-clone") ? "purple" : line.speaker_changed ? "ok" : "info"
                ),
                line.role === "narrator" ? pill("🎙 Narrator", "warn") : null,
                emotionPillForLine(line),
                line.restored_from_overlap ? pill(`✨ Restored (${line.overlap_separator || "overlap"})`, "purple") : null
              ),
              el("div", { className: "small" }, line.text || ""),
              line.source_text && line.source_text !== line.text
                ? el("div", { className: "muted small", style: "font-style:italic;margin-top:2px;" }, `Original: ${line.source_text}`)
                : null
            )
          )
        );
        logEl.scrollTop = logEl.scrollHeight;
      }
    }
  }

  if (sess.state === "completed" || sess.state === "stopped" || sess.state === "error") {
    if (cinemaUI.pollTimer !== null) {
      window.clearInterval(cinemaUI.pollTimer);
      cinemaUI.pollTimer = null;
    }
    if (sess.state === "error") {
      veil?.classList.add("hidden");
    }
  }
}

function startCinemaPolling(sessionId) {
  cinemaUI.sessionId = sessionId;
  if (cinemaUI.pollTimer !== null) {
    window.clearInterval(cinemaUI.pollTimer);
  }
  cinemaUI.pollTimer = window.setInterval(async () => {
    if (!cinemaUI.sessionId) return;
    try {
      const res = await api.getCinemaSession(cinemaUI.sessionId, cinemaUI.playingIndex);
      if (res?.session) renderCinemaSessionSnapshot(res.session);
    } catch {
      // transient poll error
    }
  }, 1500);
}

async function stopCinemaWindowCapture(finishRemote = true) {
  cinemaUI.captureActive = false;
  if (cinemaUI.captureSliceTimer !== null) {
    window.clearTimeout(cinemaUI.captureSliceTimer);
    cinemaUI.captureSliceTimer = null;
  }
  try {
    if (cinemaUI.captureRecorder && cinemaUI.captureRecorder.state !== "inactive") {
      cinemaUI.captureRecorder.stop();
    }
  } catch { /* ignore */ }
  cinemaUI.captureRecorder = null;
  cinemaUI.captureStream?.getTracks().forEach((t) => t.stop());
  cinemaUI.captureExtraAudio?.getTracks().forEach((t) => t.stop());
  cinemaUI.captureStream = null;
  cinemaUI.captureExtraAudio = null;
  document.getElementById("cinema-capture-btn")?.classList.remove("hidden");
  document.getElementById("cinema-capture-stop-btn")?.classList.add("hidden");
  if (finishRemote && cinemaUI.sessionId) {
    try {
      const res = await api.finishCinemaIngest(cinemaUI.sessionId);
      if (res?.session) renderCinemaSessionSnapshot(res.session);
    } catch { /* ignore */ }
  }
}

async function startCinemaWindowCapture() {
  if (!navigator.mediaDevices?.getDisplayMedia) {
    showToast("Browser does not support screen/tab capture here.", "err");
    return;
  }
  try {
    const displayStream = await navigator.mediaDevices.getDisplayMedia({
      video: { frameRate: { ideal: 24, max: 30 } },
      audio: true,
    });

    let combinedTracks = [...displayStream.getVideoTracks()];
    let audioTracks = [...displayStream.getAudioTracks()];
    let extraAudio = null;

    // Firefox on Linux often omits tab audio in getDisplayMedia — seamlessly attach
    // the user's selected PipeWire Monitor / audio input so both video + audio are buffered!
    if (audioTracks.length === 0) {
      try {
        const devId = /** @type {HTMLSelectElement | null} */ (document.getElementById("dub-audio-device"))?.value || "";
        const audioConstraints = devId
          ? { deviceId: { exact: devId }, echoCancellation: false, noiseSuppression: false, autoGainControl: false }
          : { echoCancellation: false, noiseSuppression: false, autoGainControl: false };
        extraAudio = await navigator.mediaDevices.getUserMedia({ audio: audioConstraints });
        audioTracks = [...extraAudio.getAudioTracks()];
      } catch {
        showToast("Captured video without audio track — pick a PipeWire Monitor in Live Dub or check Share Audio.", "warn");
      }
    }
    const combined = new MediaStream([...combinedTracks, ...audioTracks]);

    if (cinemaUI.sessionId) {
      await api.stopCinemaSession(cinemaUI.sessionId, false).catch(() => {});
    }
    resetCinemaPlayerElements();

    const opts = currentCinemaSharedOptions();
    const res = await api.startCinema({
      ...opts,
      source_type: "capture",
      title: "Live Window / Tab Cinema Buffer",
    });
    cinemaUI.captureStream = displayStream;
    cinemaUI.captureExtraAudio = extraAudio;
    cinemaUI.captureActive = true;
    document.getElementById("cinema-capture-btn")?.classList.add("hidden");
    document.getElementById("cinema-capture-stop-btn")?.classList.remove("hidden");

    renderCinemaSessionSnapshot(res.session);
    startCinemaPolling(res.session.id);

    // Stop cleanly when user closes the shared tab/window.
    displayStream.getVideoTracks()[0]?.addEventListener("ended", () => {
      void stopCinemaWindowCapture(true);
    });

    const chunkMs = Math.max(5000, Math.round((opts.chunk_sec || 10) * 1000));
    const mimeCandidates = [
      "video/webm;codecs=vp8,opus",
      "video/webm;codecs=vp9,opus",
      "video/webm",
    ];
    const mimeType = mimeCandidates.find((m) => MediaRecorder.isTypeSupported(m)) || "";

    const recordOneSlice = () => {
      if (!cinemaUI.captureActive || !cinemaUI.sessionId) return;
      /** @type {BlobPart[]} */
      const parts = [];
      let rec;
      try {
        rec = mimeType ? new MediaRecorder(combined, { mimeType, videoBitsPerSecond: 2_500_000 }) : new MediaRecorder(combined);
      } catch (err) {
        showToast(err instanceof Error ? err.message : "MediaRecorder failed to start", "err");
        void stopCinemaWindowCapture(true);
        return;
      }
      cinemaUI.captureRecorder = rec;
      rec.ondataavailable = (ev) => {
        if (ev.data && ev.data.size > 0) parts.push(ev.data);
      };
      rec.onstop = () => {
        if (parts.length > 0 && cinemaUI.sessionId) {
          const blob = new Blob(parts, { type: mimeType || "video/webm" });
          const fd = new FormData();
          fd.append("chunk", blob, "capture.webm");
          void api.ingestCinemaChunk(cinemaUI.sessionId, fd).catch(() => {});
        }
        if (cinemaUI.captureActive) {
          recordOneSlice();
        }
      };
      rec.start();
      cinemaUI.captureSliceTimer = window.setTimeout(() => {
        if (rec.state !== "inactive") {
          try { rec.stop(); } catch { /* ignore */ }
        }
      }, chunkMs);
    };

    recordOneSlice();
    showToast(`Capturing window into ${opts.buffer_target_sec}s Cinema Buffer — playback starts automatically once filled!`, "ok");
  } catch (err) {
    showToast(err instanceof Error ? err.message : "Screen/tab capture cancelled", "err");
  }
}

function bindBufferedCinemaEvents() {
  const video = getCinemaVideo();
  if (video) {
    video.addEventListener("timeupdate", () => {
      updateCinemaSubtitleOverlay(video);
    });
    video.addEventListener("ended", () => {
      // Only needed in single-video non-MSE fallback; MSE plays seamlessly as one continuous file!
      if (!cinemaUI.mseFailed) return;
      const nextIdx = cinemaUI.playingIndex + 1;
      const segs = Array.isArray(cinemaUI.session?.segments) ? cinemaUI.session.segments : [];
      if (segs.some((s) => s.index === nextIdx)) {
        playCinemaSegmentFallback(nextIdx);
      } else if (cinemaUI.session && !cinemaUI.session.source_eof) {
        cinemaUI.waitingForNext = true;
      }
    });
  }

  const toggleCinemaFullscreen = () => {
    const stage = document.getElementById("cinema-video-stage");
    if (!stage) return;
    if (document.fullscreenElement === stage) {
      void document.exitFullscreen?.().catch(() => {});
    } else {
      void stage.requestFullscreen?.().catch(() => {});
    }
  };
  document.getElementById("cinema-fullscreen-btn")?.addEventListener("click", toggleCinemaFullscreen);

  document.getElementById("cinema-cc-toggle")?.addEventListener("change", () => {
    const v = getCinemaVideo();
    if (v) updateCinemaSubtitleOverlay(v);
  });

  const updateCinemaSettingsSummary = () => {
    const sumEl = document.getElementById("cinema-settings-summary");
    if (!sumEl) return;
    const pre = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-preprocess-full"))?.checked;
    const sep = /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-separator-mode"))?.value || "cinema_roformer";
    const ls = /** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-lipsync-mode"))?.value || "off";
    const parts = [
      pre ? "2-Pass" : `Stream ${/** @type {HTMLSelectElement | null} */ (document.getElementById("cinema-buffer-sec"))?.value || 20}s`,
      sep === "fast" ? "MDX" : "RoFormer",
      ls === "musetalk" ? "MuseTalk" : ls === "wav2lip_gan" ? "Wav2Lip" : "",
    ].filter(Boolean);
    sumEl.textContent = parts.join(" · ");
  };

  const toggleCinemaSettingsDrawer = (forceOpen = null) => {
    const drawer = document.getElementById("cinema-settings-drawer");
    const btn = document.getElementById("cinema-settings-toggle-btn");
    if (!drawer) return;
    const open = forceOpen === null ? drawer.classList.contains("hidden") : Boolean(forceOpen);
    drawer.classList.toggle("hidden", !open);
    btn?.setAttribute("aria-expanded", open ? "true" : "false");
    btn?.classList.toggle("btn-primary", open);
  };

  document.getElementById("cinema-settings-toggle-btn")?.addEventListener("click", () => toggleCinemaSettingsDrawer());
  document.getElementById("cinema-settings-close-btn")?.addEventListener("click", () => toggleCinemaSettingsDrawer(false));
  document.getElementById("cinema-cast-toggle-btn")?.addEventListener("click", () => {
    const card = document.getElementById("cinema-cast-review-card");
    if (card) {
      card.classList.remove("hidden");
      card.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  });
  ["cinema-preprocess-full", "cinema-separator-mode", "cinema-lipsync-mode", "cinema-buffer-sec", "cinema-cast-review", "cinema-reuse-voices"].forEach((id) => {
    document.getElementById(id)?.addEventListener("change", updateCinemaSettingsSummary);
  });
  updateCinemaSettingsSummary();

  const launchCinemaFromOmniInput = async () => {
    const raw = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-url-input"))?.value.trim() || "";
    if (!raw) {
      showToast("Paste a YouTube/video URL or a local /path/to/video file first.", "err");
      return;
    }
    const isURL = /^https?:\/\//i.test(raw);
    try {
      toggleCinemaSettingsDrawer(false);
      await stopCinemaWindowCapture(false);
      if (cinemaUI.sessionId) await api.stopCinemaSession(cinemaUI.sessionId, false).catch(() => {});
      resetCinemaPlayerElements();
      const opts = currentCinemaSharedOptions();
      const res = await api.startCinema({ ...opts, source_type: isURL ? "url" : "file", source: raw });
      renderCinemaSessionSnapshot(res.session);
      startCinemaPolling(res.session.id);
      showToast(opts.pre_process_full ? "Pass 1/2 started: analyzing full cast & building synthetic Voice Maker profiles…" : `Buffering into ${opts.buffer_target_sec}s synchronized Cinema Player…`, "ok");
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not start Cinema Dub session", "err");
    }
  };

  document.getElementById("cinema-start-url-btn")?.addEventListener("click", () => void launchCinemaFromOmniInput());
  document.getElementById("cinema-url-input")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void launchCinemaFromOmniInput();
    }
  });

  // Right-Click Video Player Context Menu on #cinema-video-stage
  const ctxMenu = document.getElementById("cinema-context-menu");
  const hideCinemaContextMenu = () => ctxMenu?.classList.add("hidden");
  const syncCinemaContextMenuPills = () => {
    const setPill = (id, on) => {
      const p = document.getElementById(id);
      if (!p) return;
      p.textContent = on ? "On" : "Off";
      p.className = `pill ${on ? "pill-ok" : "pill-muted"}`;
    };
    setPill("cctx-cc-state", /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-cc-toggle"))?.checked !== false);
    setPill("cctx-twopass-state", /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-preprocess-full"))?.checked === true);
    setPill("cctx-reuse-state", /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-reuse-voices"))?.checked !== false);
  };

  document.getElementById("cinema-video-stage")?.addEventListener("contextmenu", (e) => {
    if (!ctxMenu) return;
    e.preventDefault();
    syncCinemaContextMenuPills();
    ctxMenu.classList.remove("hidden");
    const mw = ctxMenu.offsetWidth || 250;
    const mh = ctxMenu.offsetHeight || 320;
    const x = Math.min(e.clientX, window.innerWidth - mw - 10);
    const y = Math.min(e.clientY, window.innerHeight - mh - 10);
    ctxMenu.style.left = `${Math.max(8, x)}px`;
    ctxMenu.style.top = `${Math.max(8, y)}px`;
  });

  document.addEventListener("click", (e) => {
    if (ctxMenu && !ctxMenu.classList.contains("hidden") && !ctxMenu.contains(/** @type {Node} */ (e.target))) {
      hideCinemaContextMenu();
    }
  });
  window.addEventListener("keydown", (e) => {
    if (e.key === "Escape") hideCinemaContextMenu();
  });

  ctxMenu?.addEventListener("click", (e) => {
    const btn = /** @type {HTMLElement | null} */ (e.target)?.closest("[data-cctx]");
    if (!btn) return;
    const act = btn.getAttribute("data-cctx") || "";
    hideCinemaContextMenu();
    const v = getCinemaVideo();
    if (act === "play-pause") {
      if (v && v.readyState >= 2) {
        if (v.paused) void v.play();
        else v.pause();
      } else {
        document.getElementById("cinema-play-btn")?.click();
      }
    } else if (act === "fullscreen") {
      toggleCinemaFullscreen();
    } else if (act === "toggle-cc") {
      const cb = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-cc-toggle"));
      if (cb) { cb.checked = !cb.checked; cb.dispatchEvent(new Event("change")); }
    } else if (act === "toggle-twopass") {
      const cb = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-preprocess-full"));
      if (cb) { cb.checked = !cb.checked; cb.dispatchEvent(new Event("change")); }
    } else if (act === "toggle-reuse") {
      const cb = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-reuse-voices"));
      if (cb) { cb.checked = !cb.checked; cb.dispatchEvent(new Event("change")); }
    } else if (act === "settings") {
      toggleCinemaSettingsDrawer(true);
    } else if (act === "cast") {
      const card = document.getElementById("cinema-cast-review-card");
      if (card) {
        card.classList.remove("hidden");
        card.scrollIntoView({ behavior: "smooth", block: "nearest" });
      }
    } else if (act === "script") {
      const det = /** @type {HTMLDetailsElement | null} */ (document.getElementById("cinema-script-details"));
      if (det) {
        det.open = !det.open;
        if (det.open) det.scrollIntoView({ behavior: "smooth", block: "nearest" });
      }
    } else if (act === "download") {
      const dl = /** @type {HTMLAnchorElement | null} */ (document.getElementById("cinema-download-btn"));
      if (dl && !dl.classList.contains("hidden") && dl.href && dl.href !== "#") dl.click();
      else showToast("Full dubbed MP4 will be ready once rendering completes.", "info");
    } else if (act === "mpv") {
      document.getElementById("cinema-mpv-btn")?.click();
    } else if (act === "stop") {
      document.getElementById("cinema-stop-btn")?.click();
    }
  });

  document.getElementById("cinema-start-path-btn")?.addEventListener("click", async () => {
    const p = /** @type {HTMLInputElement | null} */ (document.getElementById("cinema-path-input"))?.value.trim() || "";
    if (!p) {
      showToast("Enter a local video file path first (e.g. /home/h3x/Videos/film.mkv).", "err");
      return;
    }
    try {
      await stopCinemaWindowCapture(false);
      if (cinemaUI.sessionId) await api.stopCinemaSession(cinemaUI.sessionId, false).catch(() => {});
      resetCinemaPlayerElements();
      const opts = currentCinemaSharedOptions();
      const res = await api.startCinema({ ...opts, source_type: "file", source: p });
      renderCinemaSessionSnapshot(res.session);
      startCinemaPolling(res.session.id);
      showToast(`Buffering local video into ${opts.buffer_target_sec}s synchronized Cinema Buffer…`, "ok");
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not buffer local video file", "err");
    }
  });

  document.getElementById("cinema-file-upload")?.addEventListener("change", async (e) => {
    const inp = /** @type {HTMLInputElement} */ (e.target);
    const file = inp.files?.[0];
    if (!file) return;
    inp.value = "";
    try {
      await stopCinemaWindowCapture(false);
      if (cinemaUI.sessionId) await api.stopCinemaSession(cinemaUI.sessionId, false).catch(() => {});
      resetCinemaPlayerElements();
      const opts = currentCinemaSharedOptions();
      const fd = new FormData();
      fd.append("file", file, file.name);
      fd.append("title", file.name);
      fd.append("whisper_model", opts.whisper_model);
      fd.append("task", opts.task);
      fd.append("voice", opts.voice);
      fd.append("speed", String(opts.speed));
      fd.append("scrub_vocals", opts.scrub_vocals ? "true" : "false");
      fd.append("separator_mode", opts.separator_mode);
      fd.append("voice_clone_mode", opts.voice_clone_mode);
      fd.append("cinema_dsp", opts.cinema_dsp ? "true" : "false");
      fd.append("polish_dialogue", opts.polish_dialogue ? "true" : "false");
      fd.append("iso_sync", opts.iso_sync ? "true" : "false");
      fd.append("lip_sync_mode", opts.lip_sync_mode || "off");
      fd.append("active_speaker_only", opts.active_speaker_only ? "true" : "false");
      fd.append("voice_gain", String(opts.voice_gain));
      fd.append("bg_gain", String(opts.bg_gain));
      fd.append("duck_gain", String(opts.duck_gain));
      fd.append("chunk_sec", String(opts.chunk_sec));
      fd.append("buffer_target_sec", String(opts.buffer_target_sec));
      fd.append("pre_process_full", opts.pre_process_full ? "true" : "false");
      fd.append("cast_review_first", opts.cast_review_first ? "true" : "false");
      fd.append("reuse_existing_voices", opts.reuse_existing_voices ? "true" : "false");
      fd.append("narrator_detection", opts.narrator_detection ? "true" : "false");
      fd.append("separate_overlaps", opts.separate_overlaps ? "true" : "false");
      fd.append("overlap_mix_mode", opts.overlap_mix_mode || "sequence");
      fd.append("save_cast_voices", "true");
      showToast(opts.pre_process_full ? `Uploading "${file.name}" for 2-Pass Cast Discovery & Full Pre-Processing…` : `Uploading "${file.name}" into Cinema Buffer…`, "ok");
      const res = await api.startCinemaUpload(fd);
      renderCinemaSessionSnapshot(res.session);
      startCinemaPolling(res.session.id);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Video upload failed", "err");
    }
  });

  const triggerCinemaPass2 = async () => {
    const id = cinemaUI.sessionId || cinemaUI.session?.id;
    if (!id) return;
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("cinema-start-pass2-btn"));
    const veilBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("cinema-veil-start-pass2-btn"));
    if (btn) { btn.disabled = true; btn.textContent = "Starting Pass 2…"; }
    if (veilBtn) { veilBtn.disabled = true; veilBtn.textContent = "Starting Pass 2…"; }
    try {
      if (cinemaUI.previewingOriginal) {
        cinemaUI.previewingOriginal = false;
        const vid = getCinemaVideo();
        if (vid) {
          vid.pause();
          vid.removeAttribute("src");
          vid.load();
        }
      }
      const res = await api.renderCinemaPass2(id, {
        voice_overrides: cinemaUI.castOverrides || {},
        gender_overrides: cinemaUI.castGenderOverrides || {},
        role_overrides: cinemaUI.castRoleOverrides || {},
      });
      if (res?.session) renderCinemaSessionSnapshot(res.session);
      showToast("Pass 2 started — rendering complete dubbed film from 00:00 with your finalized cast!", "ok");
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not start Pass 2 render", "err");
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = "🎬 Start Pass 2: Render Complete Film from 00:00"; }
      if (veilBtn) { veilBtn.disabled = false; veilBtn.textContent = "🎬 Start Pass 2: Render Complete Film"; }
    }
  };

  const applyBulkCastGender = (targetGender) => {
    const sess = cinemaUI.session;
    const cast = Array.isArray(sess?.cast) ? sess.cast : [];
    if (!cast.length) return;
    if (!targetGender) {
      cinemaUI.castGenderOverrides = {};
      cinemaUI.castRoleOverrides = {};
    } else {
      for (const cm of cast) {
        cinemaUI.castGenderOverrides[cm.speaker_id] = targetGender;
      }
    }
    cinemaUI.renderedCastKey = "";
    renderCinemaCastReviewBoard(sess);
    showToast(
      targetGender
        ? `Set all ${cast.length} speaker(s) to ${targetGender.toUpperCase()} — click Start Pass 2 when ready!`
        : "Reset cast gender & role overrides back to auto-detected.",
      "ok"
    );
  };

  document.getElementById("cinema-cast-all-male-btn")?.addEventListener("click", () => applyBulkCastGender("male"));
  document.getElementById("cinema-cast-all-female-btn")?.addEventListener("click", () => applyBulkCastGender("female"));
  document.getElementById("cinema-cast-reset-btn")?.addEventListener("click", () => applyBulkCastGender(""));
  document.getElementById("cinema-watch-orig-btn")?.addEventListener("click", () => {
    const srcUrl = cinemaUI.session?.source_url;
    const video = getCinemaVideo();
    if (!srcUrl || !video) return;
    cinemaUI.previewingOriginal = true;
    document.getElementById("cinema-poster-veil")?.classList.add("hidden");
    const absUrl = new URL(srcUrl, window.location.origin).href;
    if (video.src !== absUrl) {
      video.src = absUrl;
      video.load();
    }
    void video.play().catch(() => {});
    video.scrollIntoView({ behavior: "smooth", block: "nearest" });
  });

  document.getElementById("cinema-start-pass2-btn")?.addEventListener("click", () => void triggerCinemaPass2());
  document.getElementById("cinema-veil-start-pass2-btn")?.addEventListener("click", () => void triggerCinemaPass2());
  document.getElementById("cinema-veil-review-cast-btn")?.addEventListener("click", () => {
    const card = document.getElementById("cinema-cast-review-card");
    if (card) {
      card.classList.remove("hidden");
      card.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  });

  document.getElementById("cinema-install-overlap-btn")?.addEventListener("click", async () => {
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("cinema-install-overlap-btn"));
    if (btn) btn.disabled = true;
    try {
      await api.installSpeechOverlapSeparator();
      showToast("Installing SpeechBrain SepFormer-WHAMR-16k (~110 MB) for Narrator-over-Character separation…", "ok");
      void pollCinemaProInstall();
      void loadUnifiedJobs(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not start Overlap Separator install", "err");
    } finally {
      if (btn) btn.disabled = false;
    }
  });

  document.getElementById("cinema-capture-btn")?.addEventListener("click", () => {
    void startCinemaWindowCapture();
  });

  document.getElementById("cinema-capture-stop-btn")?.addEventListener("click", () => {
    void stopCinemaWindowCapture(true);
    showToast("Stopped window capture — remaining buffered segments will finish playing.", "ok");
  });

  const triggerCinemaPlay = () => {
    const segs = Array.isArray(cinemaUI.session?.segments) ? cinemaUI.session.segments : [];
    if (segs.length === 0) return;
    if (!cinemaUI.autoStarted) {
      seekOrPlayCinemaAt(segs[0].index, 0);
    } else {
      const v = getCinemaVideo();
      if (v) void v.play().catch(() => {});
    }
  };
  document.getElementById("cinema-voice-clone-mode")?.addEventListener("change", (ev) => {
    const sel = /** @type {HTMLSelectElement} */ (ev.currentTarget);
    sel.dataset.userPicked = "1";
  });

  document.getElementById("cinema-install-pro-btn")?.addEventListener("click", async () => {
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("cinema-install-pro-btn"));
    if (btn) btn.disabled = true;
    try {
      await api.installCinemaProPack();
      showToast("Started installing Pro Cinema Pack (BS-RoFormer + Qwen3-TTS Actor Cloner)…", "info");
      await pollCinemaProInstall();
      if (cinemaProInstallPoll === null) {
        cinemaProInstallPoll = window.setInterval(() => void pollCinemaProInstall(), 2500);
      }
    } catch (err) {
      showToast(`Install failed: ${err?.message || err}`, "err");
    } finally {
      if (btn) btn.disabled = false;
    }
  });

  const triggerLipSyncInstall = async (engine, btnId, label) => {
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById(btnId));
    if (btn) btn.disabled = true;
    try {
      await api.installLipSyncPack(engine);
      showToast(`Started installing ${label}…`, "info");
      await pollCinemaProInstall();
      if (cinemaProInstallPoll === null) {
        cinemaProInstallPoll = window.setInterval(() => void pollCinemaProInstall(), 2500);
      }
    } catch (err) {
      showToast(`Lip-Sync install failed: ${err?.message || err}`, "err");
    } finally {
      if (btn) btn.disabled = false;
    }
  };
  document.getElementById("cinema-install-wav2lip-btn")?.addEventListener("click", () => {
    void triggerLipSyncInstall("wav2lip_gan", "cinema-install-wav2lip-btn", "Stage 2 Neural Lip-Sync (YuNet ASD + Wav2Lip-GAN)");
  });
  document.getElementById("cinema-install-musetalk-btn")?.addEventListener("click", () => {
    void triggerLipSyncInstall("musetalk", "cinema-install-musetalk-btn", "Stage 2 MuseTalk 1.5 Cinema HD Lip-Sync");
  });

  document.getElementById("cinema-play-btn")?.addEventListener("click", triggerCinemaPlay);
  document.getElementById("cinema-big-play-btn")?.addEventListener("click", triggerCinemaPlay);

  document.getElementById("cinema-mpv-btn")?.addEventListener("click", async () => {
    if (!cinemaUI.session?.playlist_url) return;
    const fullURL = `${window.location.origin}${cinemaUI.session.playlist_url}`;
    try {
      await navigator.clipboard.writeText(fullURL);
      showToast(`Copied MPV playlist URL: mpv "${fullURL}"`, "ok");
    } catch {
      showToast(`MPV playlist URL: ${fullURL}`, "info");
    }
  });

  document.getElementById("cinema-stop-btn")?.addEventListener("click", async () => {
    await stopCinemaWindowCapture(false);
    if (cinemaUI.sessionId) {
      try {
        await api.stopCinemaSession(cinemaUI.sessionId, false);
        const res = await api.getCinemaSession(cinemaUI.sessionId, cinemaUI.playingIndex).catch(() => null);
        if (res?.session) renderCinemaSessionSnapshot(res.session);
      } catch { /* ignore */ }
    }
    const v = getCinemaVideo();
    v?.pause();
    showToast("Cinema buffering session stopped (ready segments remain downloadable).", "ok");
  });
}

// =========================================================================
// VINTAGE VIDEO RESTORATION STUDIO
// =========================================================================
const restoreUI = {
  /** @type {any} */
  status: null,
  /** @type {any[]} */
  jobs: [],
  /** @type {number | null} */
  pollTimer: null,
  lastStructureSig: "",
};

function formatRestoreETA(sec) {
  const s = Math.max(0, Math.round(Number(sec) || 0));
  if (s <= 0) return "";
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return m > 0 ? `${m}m ${String(rem).padStart(2, "0")}s` : `${rem}s`;
}

function renderRestoreStatus(st, installJob) {
  restoreUI.status = st || null;
  const pill = document.getElementById("restore-status-pill");
  const capPills = document.getElementById("restore-cap-pills");
  const noteEl = document.getElementById("restore-status-note");
  const installBtn = document.getElementById("restore-install-btn");
  if (!pill || !capPills || !noteEl) return;

  const installing = installJob && (installJob.status === "queued" || installJob.status === "running");
  if (installing) {
    pill.textContent = `installing ${Math.round(installJob.progress || 0)}%`;
    pill.className = "pill pill-info";
  } else if (st?.ready) {
    pill.textContent = st.has_cuda ? "CUDA FP16 Ready" : "CPU Ready";
    pill.className = "pill pill-ok";
  } else {
    pill.textContent = "Setup Needed";
    pill.className = "pill pill-warn";
  }

  const badges = [
    `<span class="pill ${st?.has_ffmpeg ? "pill-ok" : "pill-err"}">${st?.has_ffmpeg ? "✓" : "✕"} FFmpeg</span>`,
    `<span class="pill ${st?.has_nvenc ? "pill-ok" : "pill-unknown"}">${st?.has_nvenc ? "✓ NVENC" : "x264"}</span>`,
    `<span class="pill ${st?.has_cuda ? "pill-ok" : "pill-warn"}">${st?.has_cuda ? "✓ CUDA FP16" : "CPU Mode"}</span>`,
    `<span class="pill ${st?.has_spandrel ? "pill-ok" : "pill-warn"}">${st?.has_spandrel ? "✓ Spandrel" : "Spandrel Missing"}</span>`,
    `<span class="pill ${st?.has_anime_model ? "pill-ok" : "pill-info"}">${st?.has_anime_model ? "✓ Anime 6B" : "Anime 6B (auto-dl)"}</span>`,
    `<span class="pill ${st?.has_live_model ? "pill-ok" : "pill-info"}">${st?.has_live_model ? "✓ Live 4×" : "Live 4× (auto-dl)"}</span>`,
  ];
  capPills.innerHTML = badges.join("");
  noteEl.textContent = installing
    ? (installJob.message || "Installing video restoration runtime & weights…")
    : (st?.note || "");

  if (installBtn) {
    const needsDownload = !st?.ready || !st?.has_anime_model || !st?.has_live_model;
    installBtn.classList.toggle("hidden", !needsDownload || installing);
  }
}

function buildRestoreJobOutputsHTML(job) {
  const outputs = Array.isArray(job.outputs) ? job.outputs : [];
  if (outputs.length === 0) return "";
  return outputs.map((o) => {
    const idx = Number(o.index || 0);
    const vidURL = `/api/v1/restore/jobs/${encodeURIComponent(job.id)}/files/${idx}/video`;
    const dlURL = `${vidURL}?download=1`;
    const cmpURL = `/api/v1/restore/jobs/${encodeURIComponent(job.id)}/files/${idx}/compare.jpg`;
    const modeLabel = (o.mode || "auto").toUpperCase();
    return `
      <div class="restore-output-card">
        <div class="restore-output-head">
          <div>
            <strong>${escapeHtml(o.source_file || "Restored Video")}</strong>
            <div class="restore-job-meta">
              <span class="pill pill-purple">${escapeHtml(modeLabel)}</span>
              ${o.is_bw ? `<span class="pill pill-info">B&amp;W</span>` : ""}
              <span>${escapeHtml(`${o.target_width || 0}×${o.target_height || 0}`)}</span>
              <span>· ${escapeHtml(String(o.size_mb ?? 0))} MB</span>
              <span>· ${escapeHtml(String(o.fps ?? 0))} fps</span>
              <span>· ${escapeHtml(String(o.elapsed_sec ?? 0))}s</span>
            </div>
          </div>
          <div style="display:flex;gap:6px;flex-wrap:wrap;">
            <a class="btn btn-primary btn-sm" href="${dlURL}" download>⬇ Download MP4</a>
          </div>
        </div>
        ${o.has_compare ? `
          <a class="restore-compare-link" href="${cmpURL}" target="_blank" rel="noopener" title="Click to open full-resolution Before / After comparison">
            <img class="restore-compare-img" src="${cmpURL}" alt="Before and After restoration comparison" loading="lazy" />
          </a>
        ` : ""}
        <video class="restore-video-player" controls preload="metadata" src="${vidURL}"></video>
        <div class="muted small" style="word-break:break-all;">Saved: <code>${escapeHtml(o.output_path || "")}</code></div>
      </div>
    `;
  }).join("");
}

function renderRestoreJobs(jobs) {
  restoreUI.jobs = Array.isArray(jobs) ? jobs : [];
  const countEl = document.getElementById("restore-jobs-count");
  const listEl = document.getElementById("restore-jobs-list");
  const bannerEl = document.getElementById("restore-active-banner");
  if (!listEl) return;

  const runningJobs = restoreUI.jobs.filter((j) => j.status === "running" || j.status === "queued");
  const completedOutputsCount = restoreUI.jobs.reduce((acc, j) => acc + (Array.isArray(j.outputs) ? j.outputs.length : 0), 0);

  if (countEl) {
    countEl.textContent = runningJobs.length > 0
      ? `${runningJobs.length} running · ${completedOutputsCount} ready`
      : `${completedOutputsCount} output${completedOutputsCount === 1 ? "" : "s"}`;
  }

  if (bannerEl) {
    if (runningJobs.length > 0) {
      const r = runningJobs[0];
      const pct = Math.max(0, Math.min(100, Number(r.percent) || 0));
      const eta = formatRestoreETA(r.eta_sec);
      bannerEl.classList.remove("hidden");
      bannerEl.innerHTML = `
        <div style="flex:1;min-width:200px;">
          <div><strong>Restoring:</strong> ${escapeHtml(r.current_file || r.display_name || r.id)} (${Math.round(pct)}%${r.fps > 0 ? ` · ${Number(r.fps).toFixed(1)} fps` : ""}${eta ? ` · ETA ${eta}` : ""})</div>
          <div class="restore-progress-track" style="margin-top:6px;"><div class="restore-progress-fill" style="width:${pct.toFixed(1)}%;"></div></div>
        </div>
        <button type="button" class="btn btn-secondary btn-sm" data-open-jobs-filter="restore">Manage / Stop in Jobs →</button>
      `;
    } else {
      bannerEl.classList.add("hidden");
      bannerEl.innerHTML = "";
    }
  }

  const jobsWithOutputs = restoreUI.jobs.filter((j) => Array.isArray(j.outputs) && j.outputs.length > 0);
  if (jobsWithOutputs.length === 0) {
    restoreUI.lastStructureSig = "empty";
    listEl.innerHTML = runningJobs.length > 0
      ? `<div class="muted small">Rendering in progress — completed 1080p clips &amp; frame-exact Before/After comparisons will appear here automatically. Control the queue in <strong>⚙ Settings &amp; Jobs</strong>.</div>`
      : `<div class="muted small">No restored outputs yet. Upload a vintage clip or paste a server folder path on the left and click <strong>⚡ Quick Preview</strong> or <strong>🎞 Restore Full Video / Folder</strong>. Queue progress &amp; cancel controls live in <strong>⚙ Settings &amp; Jobs</strong>.</div>`;
    return;
  }

  const structSig = jobsWithOutputs.map((j) => `${j.id}:${(j.outputs || []).length}`).join("|");
  if (structSig === restoreUI.lastStructureSig) {
    return;
  }
  restoreUI.lastStructureSig = structSig;
  listEl.innerHTML = jobsWithOutputs.map((job) => buildRestoreJobOutputsHTML(job)).join("");
}

function ensureRestorePolling(active) {
  if (active && restoreUI.pollTimer === null) {
    restoreUI.pollTimer = window.setInterval(() => {
      if (state.view === "restore") {
        void loadVideoRestoreView(true);
      }
    }, 2000);
  } else if (!active && restoreUI.pollTimer !== null) {
    window.clearInterval(restoreUI.pollTimer);
    restoreUI.pollTimer = null;
  }
}

async function loadVideoRestoreView(silent = false) {
  try {
    const [stRes, jobsRes] = await Promise.all([
      api.restoreStatus(),
      api.listRestoreJobs(),
    ]);
    renderRestoreStatus(stRes?.restore, stRes?.install_job);
    const jobs = jobsRes?.jobs || [];
    renderRestoreJobs(jobs);
    const hasActiveInstall = Boolean(
      stRes?.install_job && (stRes.install_job.status === "queued" || stRes.install_job.status === "running")
    );
    const hasActiveJob = jobs.some((j) => j.status === "running" || j.status === "queued");
    ensureRestorePolling(hasActiveInstall || hasActiveJob);
  } catch (err) {
    if (!silent) {
      showToast(`Video Restore status failed: ${err?.message || err}`, "err");
    }
  }
}

async function launchVideoRestore(isPreview) {
  const fileInput = /** @type {HTMLInputElement | null} */ (document.getElementById("restore-upload-file"));
  const file = fileInput?.files?.[0] || null;
  const inputPath = (/** @type {HTMLInputElement | null} */ (document.getElementById("restore-input-path"))?.value || "").trim();
  const outputPath = (/** @type {HTMLInputElement | null} */ (document.getElementById("restore-output-path"))?.value || "").trim();

  if (!file && !inputPath) {
    showToast("Select a video file to upload or enter a server file/folder path first.", "warn");
    return;
  }

  const mode = (/** @type {HTMLSelectElement | null} */ (document.getElementById("restore-mode"))?.value || "auto");
  const height = Number(/** @type {HTMLSelectElement | null} */ (document.getElementById("restore-height"))?.value || 1080);
  const aspect = (/** @type {HTMLSelectElement | null} */ (document.getElementById("restore-aspect"))?.value || "auto");
  const codec = (/** @type {HTMLSelectElement | null} */ (document.getElementById("restore-codec"))?.value || "h264");
  const grain = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-grain"))?.value ?? 3);
  const crf = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-crf"))?.value ?? 18);
  const vhsCrop = Number(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-vhs-crop"))?.value ?? 0);
  const startSec = isPreview ? Number(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-start-sec"))?.value ?? 0) : 0;
  const previewSec = isPreview ? Math.max(3, Number(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-preview-sec"))?.value ?? 10)) : 0;
  const compare = Boolean(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-compare"))?.checked);
  const audioClean = Boolean(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-audio-clean"))?.checked);
  const removeHum = Boolean(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-remove-hum"))?.checked);
  const keepColor = Boolean(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-keep-color"))?.checked);
  const noDeinterlace = Boolean(/** @type {HTMLInputElement | null} */ (document.getElementById("restore-no-deinterlace"))?.checked);

  const previewBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("restore-preview-btn"));
  const startBtn = /** @type {HTMLButtonElement | null} */ (document.getElementById("restore-start-btn"));
  if (previewBtn) previewBtn.disabled = true;
  if (startBtn) startBtn.disabled = true;

  try {
    if (file) {
      const fd = new FormData();
      fd.append("file", file, file.name);
      if (outputPath) fd.append("output_path", outputPath);
      fd.append("mode", mode);
      fd.append("height", String(height));
      fd.append("aspect", aspect);
      fd.append("codec", codec);
      fd.append("grain", String(grain));
      fd.append("crf", String(crf));
      fd.append("vhs_crop", String(vhsCrop));
      fd.append("start_sec", String(startSec));
      fd.append("preview_sec", String(previewSec));
      fd.append("compare", compare ? "true" : "false");
      fd.append("no_audio_clean", audioClean ? "false" : "true");
      fd.append("remove_hum", removeHum ? "true" : "false");
      fd.append("keep_color", keepColor ? "true" : "false");
      fd.append("no_deinterlace", noDeinterlace ? "true" : "false");
      showToast(isPreview ? `Uploading & rendering ${previewSec}s preview for ${file.name}…` : `Uploading & restoring ${file.name}…`, "info");
      await api.uploadRestoreVideo(fd);
    } else {
      await api.startRestoreJob({
        input_path: inputPath,
        output_path: outputPath,
        mode,
        height,
        aspect,
        codec,
        grain,
        crf,
        vhs_crop: vhsCrop,
        start_sec: startSec,
        preview_sec: previewSec,
        compare,
        no_audio_clean: !audioClean,
        remove_hum: removeHum,
        keep_color: keepColor,
        no_deinterlace: noDeinterlace,
      });
      showToast(isPreview ? `Started ${previewSec}s restoration preview…` : "Started CUDA FP16 video restoration job!", "ok");
    }
    await loadVideoRestoreView(true);
    void loadUnifiedJobs(true);
    ensureRestorePolling(true);
  } catch (err) {
    showToast(`Restore failed to start: ${err?.message || err}`, "err");
  } finally {
    if (previewBtn) previewBtn.disabled = false;
    if (startBtn) startBtn.disabled = false;
  }
}

function bindVideoRestoreEvents() {
  const grainSlider = document.getElementById("restore-grain");
  const grainVal = document.getElementById("restore-grain-val");
  grainSlider?.addEventListener("input", () => {
    if (grainVal) grainVal.textContent = /** @type {HTMLInputElement} */ (grainSlider).value;
  });

  const crfSlider = document.getElementById("restore-crf");
  const crfVal = document.getElementById("restore-crf-val");
  crfSlider?.addEventListener("input", () => {
    if (crfVal) crfVal.textContent = /** @type {HTMLInputElement} */ (crfSlider).value;
  });

  const fileInput = /** @type {HTMLInputElement | null} */ (document.getElementById("restore-upload-file"));
  const clearUploadBtn = document.getElementById("restore-clear-upload-btn");
  const uploadHint = document.getElementById("restore-upload-hint");
  fileInput?.addEventListener("change", () => {
    const f = fileInput.files?.[0];
    if (clearUploadBtn) clearUploadBtn.classList.toggle("hidden", !f);
    if (uploadHint) {
      uploadHint.textContent = f
        ? `Selected upload: ${f.name} (${(f.size / (1024 * 1024)).toFixed(1)} MB) — will upload and restore.`
        : "Drop/pick a local video file, OR leave empty and enter a server file/folder path below.";
    }
  });
  clearUploadBtn?.addEventListener("click", () => {
    if (fileInput) fileInput.value = "";
    clearUploadBtn.classList.add("hidden");
    if (uploadHint) uploadHint.textContent = "Drop/pick a local video file, OR leave empty and enter a server file/folder path below.";
  });

  document.getElementById("restore-refresh-btn")?.addEventListener("click", () => void loadVideoRestoreView());
  document.getElementById("restore-preview-btn")?.addEventListener("click", () => void launchVideoRestore(true));
  document.getElementById("restore-start-btn")?.addEventListener("click", () => void launchVideoRestore(false));

  document.getElementById("restore-install-btn")?.addEventListener("click", async () => {
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("restore-install-btn"));
    if (btn) btn.disabled = true;
    try {
      await api.installRestoreRuntime();
      showToast("Started downloading Real-ESRGAN weights & restoration runtime…", "info");
      await loadVideoRestoreView(true);
      ensureRestorePolling(true);
    } catch (err) {
      showToast(`Install failed: ${err?.message || err}`, "err");
    } finally {
      if (btn) btn.disabled = false;
    }
  });

  document.getElementById("restore-jobs-list")?.addEventListener("click", async (ev) => {
    const target = /** @type {HTMLElement | null} */ (ev.target);
    const cancelBtn = target?.closest("[data-restore-cancel]");
    if (cancelBtn) {
      const id = cancelBtn.getAttribute("data-restore-cancel");
      if (id) {
        try {
          await api.cancelRestoreJob(id);
          showToast("Cancelling restoration job…", "info");
          await loadVideoRestoreView(true);
        } catch (err) {
          showToast(`Cancel failed: ${err?.message || err}`, "err");
        }
      }
      return;
    }
    const delBtn = target?.closest("[data-restore-delete]");
    if (delBtn) {
      const id = delBtn.getAttribute("data-restore-delete");
      if (id) {
        try {
          await api.deleteRestoreJob(id);
          await loadVideoRestoreView(true);
        } catch (err) {
          showToast(`Clear failed: ${err?.message || err}`, "err");
        }
      }
    }
  });
}

/* ==================== VIDEO GENERATION & CONSISTENCY STUDIO ==================== */

const videoGenUI = {
  /** @type {any} */
  status: null,
  /** @type {any[]} */
  sheets: [],
  /** @type {any[]} */
  jobs: [],
  /** @type {string} */
  selectedJobId: "",
  /** @type {any[]} */
  draftShots: [
    {
      title: "Shot 1 — Establishing Beat",
      prompt: "",
      camera_motion: "slow dolly in, shallow depth of field",
      duration_sec: 3,
      continuity_mode: "kontext_lock",
      audio_prompt: "subtle atmospheric ambience",
    },
  ],
  /** @type {number|null} */
  pollTimer: null,
};

function ensureVideoGenPolling(active) {
  if (active && !videoGenUI.pollTimer) {
    videoGenUI.pollTimer = window.setInterval(() => {
      if (state.view === "videogen") {
        void loadVideoGenView(true);
      }
    }, 3000);
  } else if (!active && videoGenUI.pollTimer) {
    window.clearInterval(videoGenUI.pollTimer);
    videoGenUI.pollTimer = null;
  }
}

async function loadVideoGenView(quiet = false) {
  try {
    const [stRes, shRes, jobsRes] = await Promise.all([
      api.videogenStatus().catch(() => ({ videogen: null })),
      api.listVideoSheets().catch(() => ({ sheets: [] })),
      api.listVideoGenJobs().catch(() => ({ jobs: [] })),
    ]);
    videoGenUI.status = stRes.videogen || null;
    videoGenUI.sheets = shRes.sheets || [];
    videoGenUI.jobs = jobsRes.jobs || [];
    if (!videoGenUI.selectedJobId && videoGenUI.jobs.length > 0) {
      videoGenUI.selectedJobId = videoGenUI.jobs[0].id;
    }
    renderVideoGenStatus();
    renderVideoSheets();
    renderVideoShotsEditor();
    renderVideoGenOutputs();
    const anyActive = videoGenUI.jobs.some((j) => j.status === "running" || j.status === "queued");
    ensureVideoGenPolling(anyActive);
  } catch (err) {
    if (!quiet) {
      showToast(err instanceof Error ? err.message : "Failed to load Video Studio", "err");
    }
  }
}

function renderVideoGenStatus() {
  const st = videoGenUI.status;
  const pillEl = document.getElementById("vgen-status-pill");
  const noteEl = document.getElementById("vgen-status-note");
  const capsEl = document.getElementById("vgen-caps-pills");
  if (!pillEl || !capsEl) return;

  if (!st) {
    pillEl.textContent = "Unavailable";
    pillEl.className = "pill pill-err";
    return;
  }
  pillEl.textContent = st.ready ? `ComfyUI ${st.comfy_version || ""} Ready` : "ComfyUI Offline";
  pillEl.className = `pill ${st.ready ? "pill-ok" : "pill-warn"}`;
  if (noteEl) noteEl.textContent = st.note || "";

  const pills = [];
  if (st.has_flux_schnell) pills.push(pill("Flux.1 Schnell Sheets ✓", "ok"));
  if (st.has_flux_kontext) pills.push(pill("Flux.1 Kontext Lock ✓", "ok"));
  if (st.has_wan_i2v_14b) pills.push(pill("Wan 2.1 14B I2V ✓", "ok"));
  if (st.has_wan_t2v_13b) pills.push(pill("Wan 2.1 1.3B T2V ✓", "ok"));
  if (st.has_causvid_14b || st.has_causvid_13b) pills.push(pill("CausVid Fast LoRA ✓", "purple"));
  if (st.has_mmaudio) pills.push(pill("MMAudio 44k Foley ✓", "info"));
  if (pills.length === 0) pills.push(pill("No video models probed yet", "warn"));
  replaceChildren(capsEl, ...pills);
}

function renderVideoSheets() {
  const list = document.getElementById("vgen-sheets-list");
  const countEl = document.getElementById("vgen-sheets-count");
  const charSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("vgen-active-char"));
  const sceneSel = /** @type {HTMLSelectElement | null} */ (document.getElementById("vgen-active-scene"));

  const sheets = videoGenUI.sheets || [];
  if (countEl) countEl.textContent = `${sheets.length} sheet(s)`;

  const chars = sheets.filter((s) => s.kind === "character");
  const scenes = sheets.filter((s) => s.kind === "scene");

  if (charSel) {
    const prev = charSel.value;
    replaceChildren(
      charSel,
      el("option", { value: "" }, "(none)"),
      ...chars.map((c) => el("option", { value: c.id }, `👤 ${c.name}${c.has_image ? " ✓" : ""}`))
    );
    if (prev && chars.some((c) => c.id === prev)) charSel.value = prev;
  }
  if (sceneSel) {
    const prev = sceneSel.value;
    replaceChildren(
      sceneSel,
      el("option", { value: "" }, "(none)"),
      ...scenes.map((s) => el("option", { value: s.id }, `🌆 ${s.name}${s.has_image ? " ✓" : ""}`))
    );
    if (prev && scenes.some((s) => s.id === prev)) sceneSel.value = prev;
  }

  if (!list) return;
  if (sheets.length === 0) {
    replaceChildren(
      list,
      el("div", { className: "empty-state" }, "No Character or Scene sheets yet. Create one above to lock visual identity across multi-shot films (auto-indexed into romy-know).")
    );
    return;
  }

  replaceChildren(
    list,
    ...sheets.map((sh) => {
      const uploadInput = /** @type {HTMLInputElement} */ (
        el("input", {
          type: "file",
          accept: "image/*",
          style: "display:none;",
          onChange: async () => {
            const file = uploadInput.files?.[0];
            if (!file) return;
            try {
              await api.uploadVideoSheetImage(sh.id, file);
              showToast(`Uploaded reference sheet for ${sh.name} (synced to romy-know).`, "ok");
              await loadVideoGenView(true);
            } catch (err) {
              showToast(err instanceof Error ? err.message : "Upload failed", "err");
            }
          },
        })
      );

      return el(
        "div",
        { className: "vgen-sheet-card" },
        el(
          "div",
          { className: "vgen-sheet-thumb" },
          sh.has_image && sh.image_url
            ? el("img", { src: sh.image_url, alt: sh.name })
            : el("span", null, sh.kind === "scene" ? "🌆" : "👤")
        ),
        el(
          "div",
          { style: "display:flex;flex-direction:column;gap:5px;min-width:0;" },
          el(
            "div",
            { style: "display:flex;align-items:center;gap:6px;flex-wrap:wrap;" },
            el("strong", null, sh.name),
            pill(sh.kind === "scene" ? "Scene" : "Character", sh.kind === "scene" ? "info" : "purple"),
            sh.has_image ? pill("Ref Locked ✓", "ok") : pill("No Ref Image", "warn")
          ),
          el("div", { className: "muted small", style: "line-height:1.35;word-break:break-word;" }, sh.appearance_prompt || ""),
          el(
            "div",
            { style: "display:flex;gap:5px;flex-wrap:wrap;margin-top:2px;" },
            el(
              "button",
              {
                type: "button",
                className: "btn btn-sm btn-primary",
                title: "Generate canonical reference image with Flux.1 Schnell on ComfyUI",
                onClick: async (ev) => {
                  const btn = /** @type {HTMLButtonElement} */ (ev.currentTarget);
                  btn.disabled = true;
                  btn.textContent = "Generating…";
                  try {
                    await api.generateVideoSheetImage(sh.id);
                    showToast(`Generated canonical Flux sheet for ${sh.name}!`, "ok");
                    await loadVideoGenView(true);
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Generation failed", "err");
                  } finally {
                    btn.disabled = false;
                    btn.textContent = "✦ Gen Sheet";
                  }
                },
              },
              "✦ Gen Sheet"
            ),
            el(
              "button",
              {
                type: "button",
                className: "btn btn-sm",
                onClick: () => uploadInput.click(),
              },
              "⬆ Upload"
            ),
            sh.knowledge_doc_id
              ? el(
                  "button",
                  {
                    type: "button",
                    className: "btn btn-sm",
                    title: "Inspect canonical Markdown bible in Document Viewer",
                    onClick: () => void openKBDocumentModal(sh.knowledge_doc_id),
                  },
                  "👁 Bible"
                )
              : null,
            el(
              "button",
              {
                type: "button",
                className: "btn btn-sm btn-danger",
                onClick: async () => {
                  if (!window.confirm(`Delete consistency sheet "${sh.name}"?`)) return;
                  try {
                    await api.deleteVideoSheet(sh.id);
                    await loadVideoGenView(true);
                  } catch (err) {
                    showToast(err instanceof Error ? err.message : "Delete failed", "err");
                  }
                },
              },
              "✕"
            ),
            uploadInput
          )
        )
      );
    })
  );
}

function renderVideoShotsEditor() {
  const wrap = document.getElementById("vgen-shots-editor");
  if (!wrap) return;
  replaceChildren(
    wrap,
    ...videoGenUI.draftShots.map((shot, idx) =>
      el(
        "div",
        { className: "vgen-shot-row" },
        el(
          "div",
          { style: "display:flex;align-items:center;gap:8px;flex-wrap:wrap;" },
          pill(`Shot ${idx + 1}`, "purple"),
          el("input", {
            type: "text",
            value: shot.title || `Shot ${idx + 1}`,
            style: "flex:1;min-width:140px;",
            placeholder: "Shot title",
            onInput: (e) => { shot.title = /** @type {HTMLInputElement} */ (e.target).value; },
          }),
          el(
            "select",
            {
              value: shot.continuity_mode || "kontext_lock",
              onChange: (e) => { shot.continuity_mode = /** @type {HTMLSelectElement} */ (e.target).value; },
            },
            el("option", { value: "kontext_lock", selected: (shot.continuity_mode || "kontext_lock") === "kontext_lock" }, "🔒 Flux Kontext Lock"),
            el("option", { value: "chain_last_frame", selected: shot.continuity_mode === "chain_last_frame" }, "🔗 Chain Last Frame"),
            el("option", { value: "fresh_t2v", selected: shot.continuity_mode === "fresh_t2v" }, "⚡ Fresh Wan T2V")
          ),
          el(
            "select",
            {
              value: String(shot.duration_sec || 3),
              style: "width:96px;",
              onChange: (e) => { shot.duration_sec = Number(/** @type {HTMLSelectElement} */ (e.target).value) || 3; },
            },
            el("option", { value: "2", selected: Number(shot.duration_sec) === 2 }, "2.0s"),
            el("option", { value: "3", selected: !shot.duration_sec || Number(shot.duration_sec) === 3 }, "3.0s"),
            el("option", { value: "4", selected: Number(shot.duration_sec) === 4 }, "4.0s"),
            el("option", { value: "5", selected: Number(shot.duration_sec) === 5 }, "5.0s")
          ),
          videoGenUI.draftShots.length > 1
            ? el(
                "button",
                {
                  type: "button",
                  className: "btn btn-sm btn-danger",
                  onClick: () => {
                    videoGenUI.draftShots.splice(idx, 1);
                    renderVideoShotsEditor();
                  },
                },
                "✕"
              )
            : null
        ),
        el("textarea", {
          rows: 2,
          placeholder: "Shot visual action (linked Character & Scene canonical tokens are automatically fused)...",
          value: shot.prompt || "",
          onInput: (e) => { shot.prompt = /** @type {HTMLTextAreaElement} */ (e.target).value; },
        }),
        el(
          "div",
          { style: "display:grid;grid-template-columns:1fr 1fr;gap:8px;" },
          el("input", {
            type: "text",
            value: shot.camera_motion || "",
            placeholder: "Camera motion (e.g. slow dolly in, tracking shot)",
            onInput: (e) => { shot.camera_motion = /** @type {HTMLInputElement} */ (e.target).value; },
          }),
          el("input", {
            type: "text",
            value: shot.audio_prompt || "",
            placeholder: "MMAudio foley cue (e.g. rain on asphalt, footsteps)",
            onInput: (e) => { shot.audio_prompt = /** @type {HTMLInputElement} */ (e.target).value; },
          })
        )
      )
    )
  );
}

function renderVideoGenOutputs() {
  const wrap = document.getElementById("vgen-output-viewer");
  const summaryEl = document.getElementById("vgen-output-summary");
  const banner = document.getElementById("vgen-jobs-banner");
  if (!wrap) return;

  const jobs = videoGenUI.jobs || [];
  const active = jobs.filter((j) => j.status === "running" || j.status === "queued");
  if (banner) {
    if (active.length > 0) {
      banner.classList.remove("hidden");
      const top = active[0];
      replaceChildren(
        banner,
        el("span", null, `🎥 Rendering "${top.title}": ${Math.round(top.percent || 0)}% — ${top.message || ""}`),
        el("div", { style: "display:flex;gap:6px;" },
          el("button", { type: "button", className: "btn btn-sm btn-danger", onClick: () => void api.cancelVideoGenJob(top.id).then(() => loadVideoGenView(true)) }, "⏹ Stop"),
          el("button", { type: "button", className: "btn btn-sm btn-secondary", onClick: () => openUnifiedJobs("videogen") }, "⚙ Settings & Jobs →")
        )
      );
    } else {
      banner.classList.add("hidden");
    }
  }

  if (jobs.length === 0) {
    if (summaryEl) summaryEl.textContent = "No rendered films yet";
    replaceChildren(wrap, el("div", { className: "empty-state" }, "Plan or enter your storyboard shots above and click '🎬 Render Film' to generate a character-consistent video."));
    return;
  }

  const sel = jobs.find((j) => j.id === videoGenUI.selectedJobId) || jobs[0];
  videoGenUI.selectedJobId = sel.id;
  if (summaryEl) {
    summaryEl.textContent = `${jobs.length} render(s) · Showing "${sel.title}" (${sel.status}, ${sel.shots_done}/${sel.shots_total} shots)`;
  }

  const jobTabs = el(
    "div",
    { style: "display:flex;gap:6px;flex-wrap:wrap;margin-bottom:12px;" },
    ...jobs.slice(0, 8).map((j) =>
      el(
        "button",
        {
          type: "button",
          className: `btn btn-sm${j.id === sel.id ? " btn-primary" : ""}`,
          onClick: () => {
            videoGenUI.selectedJobId = j.id;
            renderVideoGenOutputs();
          },
        },
        `${j.status === "running" ? "⏳ " : j.status === "completed" ? "✓ " : "✕ "}${j.title}`
      )
    )
  );

  const nodes = [jobTabs];

  if (sel.has_final_video && sel.final_video_url) {
    nodes.push(
      el(
        "div",
        { style: "display:flex;flex-direction:column;gap:8px;" },
        el("video", {
          src: sel.final_video_url,
          controls: true,
          style: "width:100%;max-height:420px;border-radius:10px;background:#000;border:1px solid var(--border);",
        }),
        el(
          "div",
          { style: "display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;" },
          el("span", { className: "muted small" }, `${sel.width}×${sel.height} @ ${sel.fps}fps · ${sel.shots_total} shot(s) · ${sel.message || ""}`),
          el("a", { href: `${sel.final_video_url}?download=1`, className: "btn btn-sm btn-primary" }, "⬇ Download Final MP4")
        )
      )
    );
  } else {
    nodes.push(
      el(
        "div",
        { className: "empty-state", style: "padding:16px;" },
        sel.status === "failed"
          ? `Render failed: ${sel.error || sel.message}`
          : `${sel.status.toUpperCase()} (${Math.round(sel.percent || 0)}%) — ${sel.message || "Rendering…"}`
      )
    );
  }

  if (Array.isArray(sel.shots) && sel.shots.length > 0) {
    nodes.push(
      el(
        "div",
        { className: "vgen-shot-strip" },
        ...sel.shots.map((sh) =>
          el(
            "div",
            { className: "vgen-shot-output-card" },
            el(
              "div",
              { style: "display:flex;align-items:center;justify-content:space-between;gap:6px;" },
              el("strong", { className: "small" }, sh.title || `Shot ${sh.index + 1}`),
              pill(sh.status || "pending", sh.status === "completed" ? "ok" : sh.status === "failed" ? "err" : "info")
            ),
            sh.has_video && sh.video_url
              ? el("video", { src: sh.video_url, controls: true, muted: true })
              : sh.has_keyframe && sh.keyframe_url
              ? el("img", { src: sh.keyframe_url, alt: sh.title })
              : null,
            el("div", { className: "muted small" }, `${sh.continuity_mode}${sh.engine_used ? " · " + sh.engine_used : ""}${sh.elapsed_sec ? ` · ${sh.elapsed_sec.toFixed(1)}s` : ""}`)
          )
        )
      )
    );
  }

  replaceChildren(wrap, ...nodes);
}

function bindVideoGenEvents() {
  document.getElementById("vgen-refresh-btn")?.addEventListener("click", () => void loadVideoGenView());

  document.getElementById("vgen-sheet-form")?.addEventListener("submit", async (e) => {
    e.preventDefault();
    const kind = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-sheet-kind"))?.value || "character";
    const name = /** @type {HTMLInputElement} */ (document.getElementById("vgen-sheet-name"))?.value.trim() || "";
    const appearance_prompt = /** @type {HTMLTextAreaElement} */ (document.getElementById("vgen-sheet-prompt"))?.value.trim() || "";
    const style_preset = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-sheet-style"))?.value || "cinematic";
    const seedVal = Number(/** @type {HTMLInputElement} */ (document.getElementById("vgen-sheet-seed"))?.value || 0);
    if (!name || !appearance_prompt) return;
    try {
      await api.upsertVideoSheet({ kind, name, appearance_prompt, style_preset, seed: seedVal > 0 ? seedVal : 0 });
      /** @type {HTMLInputElement} */ (document.getElementById("vgen-sheet-name")).value = "";
      /** @type {HTMLTextAreaElement} */ (document.getElementById("vgen-sheet-prompt")).value = "";
      showToast(`Saved ${kind} consistency sheet "${name}" into romy-know.`, "ok");
      await loadVideoGenView(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not save sheet", "err");
    }
  });

  document.getElementById("vgen-add-shot-btn")?.addEventListener("click", () => {
    const idx = videoGenUI.draftShots.length + 1;
    videoGenUI.draftShots.push({
      title: `Shot ${idx}`,
      prompt: "",
      camera_motion: "smooth tracking shot",
      duration_sec: 3,
      continuity_mode: idx > 1 ? "chain_last_frame" : "kontext_lock",
      audio_prompt: "",
    });
    renderVideoShotsEditor();
  });

  document.getElementById("vgen-plan-btn")?.addEventListener("click", async () => {
    const idea = /** @type {HTMLInputElement} */ (document.getElementById("vgen-idea-input"))?.value.trim() || "";
    if (!idea) {
      showToast("Enter a film idea first.", "warn");
      return;
    }
    const btn = /** @type {HTMLButtonElement | null} */ (document.getElementById("vgen-plan-btn"));
    if (btn) { btn.disabled = true; btn.textContent = "Planning…"; }
    try {
      const shot_count = Number(/** @type {HTMLSelectElement} */ (document.getElementById("vgen-plan-shots"))?.value || 3);
      const style_preset = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-style"))?.value || "cinematic";
      const charId = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-active-char"))?.value || "";
      const sceneId = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-active-scene"))?.value || "";
      const res = await api.planVideoStoryboard({
        idea,
        shot_count,
        style_preset,
        character_ids: charId ? [charId] : [],
        scene_id: sceneId,
      });
      if (res.title) {
        const titleInput = /** @type {HTMLInputElement | null} */ (document.getElementById("vgen-film-title"));
        if (titleInput) titleInput.value = res.title;
      }
      if (Array.isArray(res.shots) && res.shots.length > 0) {
        videoGenUI.draftShots = res.shots;
        renderVideoShotsEditor();
        showToast(`Planned ${res.shots.length}-shot storyboard via ${res.planner || "Director"}.`, "ok");
      }
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Storyboard planning failed", "err");
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = "✨ Plan Storyboard"; }
    }
  });

  document.getElementById("vgen-render-btn")?.addEventListener("click", async () => {
    const validShots = videoGenUI.draftShots.filter((s) => String(s.prompt || "").trim() !== "");
    if (validShots.length === 0) {
      showToast("Add a prompt to at least one shot (or click ✨ Plan Storyboard).", "warn");
      return;
    }
    const resStr = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-res"))?.value || "832x480";
    const [w, h] = resStr.split("x").map((n) => parseInt(n, 10) || 480);
    const charId = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-active-char"))?.value || "";
    const sceneId = /** @type {HTMLSelectElement} */ (document.getElementById("vgen-active-scene"))?.value || "";

    const shots = validShots.map((s) => ({
      title: s.title || "",
      prompt: String(s.prompt || "").trim(),
      camera_motion: s.camera_motion || "",
      duration_sec: Number(s.duration_sec) || 3,
      continuity_mode: s.continuity_mode || "kontext_lock",
      audio_prompt: s.audio_prompt || "",
      character_ids: Array.isArray(s.character_ids) && s.character_ids.length > 0 ? s.character_ids : (charId ? [charId] : []),
      scene_id: s.scene_id || sceneId || "",
    }));

    try {
      const res = await api.startVideoGenJob({
        title: /** @type {HTMLInputElement} */ (document.getElementById("vgen-film-title"))?.value.trim() || "",
        engine: /** @type {HTMLSelectElement} */ (document.getElementById("vgen-engine"))?.value || "auto",
        style_preset: /** @type {HTMLSelectElement} */ (document.getElementById("vgen-style"))?.value || "cinematic",
        width: w,
        height: h,
        fps: 16,
        use_causvid: /** @type {HTMLInputElement} */ (document.getElementById("vgen-causvid"))?.checked ?? true,
        generate_audio: /** @type {HTMLInputElement} */ (document.getElementById("vgen-mmaudio"))?.checked ?? false,
        shots,
      });
      videoGenUI.selectedJobId = res.job?.id || "";
      showToast(`Started ${shots.length}-shot render "${res.job?.title || ""}"!`, "ok");
      await loadVideoGenView(true);
      void loadUnifiedJobs(true);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Could not start video render", "err");
    }
  });
}

bindEvents();
bindUnifiedJobsEvents();
bindPipeWireAndVoiceStudioEvents();
bindBufferedCinemaEvents();
bindVideoRestoreEvents();
bindVideoGenEvents();
renderStudioTranscript();
void refreshAll();
