// @ts-check

import { RomyCoreClient } from "./api.js";
import { renderMarkdown } from "./markdown.js";
import {
  connectivityVariant,
  declaredVariant,
  el,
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
 */

const state = {
  /** @type {"studio"|"connectors"|"models"|"memory"|"router"|"system"} */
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
  /** @type {string} */
  memorySearch: "",
  /** @type {string} */
  memoryTier: "all",
};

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
 * @param {"studio"|"connectors"|"models"|"memory"|"router"|"system"} nextView
 */
function setView(nextView) {
  state.view = nextView;
  document.querySelectorAll(".nav-btn").forEach((btn) => {
    const v = btn.getAttribute("data-view");
    btn.classList.toggle("active", v === nextView);
  });
  document.querySelectorAll(".view").forEach((section) => {
    section.classList.toggle("active", section.id === `view-${nextView}`);
  });
  if (nextView === "system" && !state.hardware) {
    void loadSystemData();
  }
  if (nextView === "memory") {
    void loadMemoryData();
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
    const [hw, rt, jobs] = await Promise.all([
      api.hardware(),
      api.runtime(),
      api.jobs(),
    ]);
    state.hardware = hw.hardware;
    state.runtime = rt.runtime;
    state.jobs = jobs.jobs || [];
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
  countEl.textContent = String(state.sessions.length);

  if (state.sessions.length === 0) {
    replaceChildren(listEl, el("div", { className: "muted small" }, "No saved sessions yet."));
    return;
  }

  const nodes = state.sessions.map((s) => {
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
  await Promise.all([loadAvailability(), loadCatalogueAndPipelines(), loadSessions(), loadKnowledgeCollectionsForStudio()]);
  if (state.view === "system") {
    await loadSystemData();
  }
  if (state.view === "memory") {
    await loadMemoryData();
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
    return el(
      "div",
      { className: `msg msg-${item.role}` },
      el(
        "div",
        { className: "msg-meta" },
        el("strong", null, roleLabel),
        el("span", null, item.meta || "")
      ),
      bodyEl,
      imageGallery,
      recalledEl
    );
  });
  replaceChildren(container, ...nodes);
  container.scrollTop = container.scrollHeight;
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
  const liveBodyNode = lastMsg ? lastMsg.querySelector(".md-body") || lastMsg.lastElementChild : null;

  const started = performance.now();
  /** @type {any} */
  let selected = null;
  /** @type {any} */
  let finalEvent = null;
  let accumulated = "";

  try {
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
            if (liveBodyNode) liveBodyNode.textContent = accumulated;
            container.scrollTop = container.scrollHeight;
          }
        },
        onDone: (ev) => {
          finalEvent = ev;
          const finalText =
            (ev?.message && typeof ev.message.content === "string" ? ev.message.content : "") ||
            (typeof ev?.text === "string" ? ev.text : "");
          if (finalText.length > accumulated.length) {
            accumulated = finalText;
            assistantEntry.content = accumulated;
            if (liveBodyNode) liveBodyNode.textContent = accumulated;
          }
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
    state.studioAbort = null;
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

  const jobsBody = byId("jobs-body");
  if (!state.jobs || state.jobs.length === 0) {
    replaceChildren(jobsBody, el("div", { className: "empty-state" }, "No jobs recorded yet."));
    return;
  }
  const jobRows = state.jobs.map((j) =>
    el(
      "tr",
      null,
      el("td", null, el("code", null, String(j.id || "").slice(0, 12))),
      el("td", null, j.type || "—"),
      el("td", null, pill(j.status || "unknown", j.status === "succeeded" ? "ok" : j.status === "failed" ? "err" : "info")),
      el("td", { className: "small muted" }, j.message || "—"),
      el("td", { className: "muted small" }, formatTime(j.updated_at || j.created_at))
    )
  );

  replaceChildren(
    jobsBody,
    el(
      "table",
      null,
      el(
        "thead",
        null,
        el(
          "tr",
          null,
          el("th", null, "Job"),
          el("th", null, "Type"),
          el("th", null, "Status"),
          el("th", null, "Message"),
          el("th", null, "Updated")
        )
      ),
      el("tbody", null, ...jobRows)
    )
  );
}

/* ==================== WIRING & BOOTSTRAP ==================== */

function bindEvents() {
  document.querySelectorAll(".nav-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      const target = btn.getAttribute("data-view");
      if (target === "studio" || target === "connectors" || target === "models" || target === "router" || target === "system") {
        setView(target);
      }
    });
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
      state.studioAbort.abort();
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
    if (!enabled && state.view !== "studio") {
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

  byId("studio-kb-topic").addEventListener("change", (e) => {
    state.selectedKBCollection = /** @type {HTMLSelectElement} */ (e.target).value;
    const badge = byId("studio-auto-badge-text");
    if (state.selectedKBCollection) {
      badge.textContent = `Auto · Coach · KB: ${state.selectedKBCollection}`;
    } else {
      badge.textContent = "Auto · Coach";
    }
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

/* ==================== MEMORY & KNOWLEDGE VIEW ==================== */

async function loadKnowledgeCollectionsForStudio() {
  try {
    const res = await api.knowledgeCollections();
    state.kbCollections = res.collections || [];
    renderStudioKBTopicSelector();
  } catch {}
}

function renderStudioKBTopicSelector() {
  const sel = /** @type {HTMLSelectElement} */ (byId("studio-kb-topic"));
  const prev = state.selectedKBCollection;
  replaceChildren(
    sel,
    el("option", { value: "" }, "All Active Knowledge Bases"),
    ...state.kbCollections.map((/** @type {any} */ c) =>
      el(
        "option",
        { value: c.name },
        `${c.display_name || c.name} (${c.document_count || 0} docs${c.enabled === false ? " · paused" : ""})`
      )
    )
  );
  sel.value = state.kbCollections.some((c) => c.name === prev) ? prev : "";
  state.selectedKBCollection = sel.value;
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

bindEvents();
renderStudioTranscript();
void refreshAll();
