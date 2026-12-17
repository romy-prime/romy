// @ts-check

/**
 * RomyCoreClient is a read/execute client for Romy-Face against Romy Core's
 * versioned HTTP API (/api/v1). Configuration, backend registration, runtime
 * supervision, and model lifecycle administration belong to Romy-Manager.
 */
export class RomyCoreClient {
  /**
   * @param {string} [basePath]
   */
  constructor(basePath = "/api/v1") {
    this.basePath = basePath.replace(/\/+$/, "");
  }

  /**
   * @template T
   * @param {string} method
   * @param {string} path
   * @param {unknown} [body]
   * @returns {Promise<T>}
   */
  async request(method, path, body) {
    /** @type {RequestInit} */
    const init = {
      method,
      headers: { Accept: "application/json" },
    };
    if (body !== undefined) {
      init.headers = {
        Accept: "application/json",
        "Content-Type": "application/json",
      };
      init.body = JSON.stringify(body);
    }

    const response = await fetch(this.basePath + path, init);
    const text = await response.text();
    let payload = null;
    if (text.trim().length > 0) {
      try {
        payload = JSON.parse(text);
      } catch {
        payload = null;
      }
    }

    if (!response.ok) {
      const msg =
        (payload && typeof payload.error === "string" && payload.error) ||
        text.trim() ||
        `HTTP ${response.status} ${response.statusText}`;
      throw new Error(msg);
    }
    return /** @type {T} */ (payload);
  }

  /** @returns {Promise<import("./types.js").CoreHealthResponse>} */
  health() {
    return this.request("GET", "/health");
  }

  /** @returns {Promise<{ ok: boolean, connector_types: import("./types.js").ConnectorTypeProfile[] }>} */
  connectorTypes() {
    return this.request("GET", "/connector-types");
  }

  /** @returns {Promise<{ ok: boolean, connectors: import("./types.js").ConnectorInstanceSummary[] }>} */
  connectors() {
    return this.request("GET", "/connectors");
  }

  /**
   * @param {string} id
   * @returns {Promise<import("./types.js").ConnectorCapabilitiesResponse>}
   */
  connectorCapabilities(id) {
    return this.request("GET", `/connectors/${encodeURIComponent(id)}/capabilities`);
  }

  /** @returns {Promise<{ ok: boolean, pipelines: any[] }>} */
  pipelines() {
    return this.request("GET", "/pipelines");
  }

  /**
   * @param {object} payload
   * @returns {Promise<{ ok: boolean, result: any }>}
   */
  executePipeline(payload) {
    return this.request("POST", "/pipelines/execute", payload);
  }

  /** @param {{
   * goal: string,
   * session_id?: string,
   * messages?: Array<{ role: "system" | "user" | "assistant", content: string }>,
   * system?: string,
   * temperature?: number,
   * top_p?: number,
   * max_tokens?: number,
   * max_wait_seconds?: number,
   * max_sources?: number
   * }} payload
   * @returns {Promise<{ ok: boolean, job: any, status_url: string }>}
   */
  startAgentRun(payload) {
    return this.request("POST", "/agent/run", payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  getJob(id) {
    return this.request("GET", `/jobs/${encodeURIComponent(id)}`);
  }

  /**
   * Execute a pipeline over Server-Sent Events (SSE).
   * @param {object} payload
   * @param {{
   *   onSelected?: (data: any) => void,
   *   onDelta?: (data: any) => void,
   *   onDone?: (data: any) => void,
   * }} handlers
   * @param {AbortSignal} [signal]
   * @returns {Promise<void>}
   */
  async executePipelineStream(payload, handlers = {}, signal) {
    const response = await fetch(this.basePath + "/pipelines/execute/stream", {
      method: "POST",
      headers: {
        Accept: "text/event-stream",
        "Content-Type": "application/json",
      },
      body: JSON.stringify(payload),
      signal,
    });

    if (!response.ok) {
      const text = await response.text();
      let errPayload = null;
      if (text.trim().length > 0) {
        try {
          errPayload = JSON.parse(text);
        } catch {
          errPayload = null;
        }
      }
      const msg =
        (errPayload && typeof errPayload.error === "string" && errPayload.error) ||
        text.trim() ||
        `HTTP ${response.status} ${response.statusText}`;
      throw new Error(msg);
    }

    if (!response.body) {
      throw new Error("Streaming response body is unavailable.");
    }

    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";

    /** @param {string} rawBlock */
    const dispatchBlock = (rawBlock) => {
      const block = rawBlock.trim();
      if (!block) return;
      let eventName = "message";
      /** @type {string[]} */
      const dataLines = [];
      for (const line of block.split("\n")) {
        if (line.startsWith(":")) continue;
        if (line.startsWith("event:")) {
          eventName = line.slice(6).trim() || "message";
        } else if (line.startsWith("data:")) {
          dataLines.push(line.slice(5).trimStart());
        }
      }
      if (dataLines.length === 0) return;
      const rawData = dataLines.join("\n");
      /** @type {any} */
      let parsed = rawData;
      try {
        parsed = JSON.parse(rawData);
      } catch {
        parsed = { raw: rawData };
      }

      if (eventName === "selected") {
        handlers.onSelected?.(parsed);
      } else if (eventName === "delta") {
        handlers.onDelta?.(parsed);
      } else if (eventName === "done") {
        handlers.onDone?.(parsed);
      } else if (eventName === "error") {
        throw new Error(
          (parsed && typeof parsed.error === "string" && parsed.error) ||
            "Streaming execution failed"
        );
      }
    };

    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, "\n");
        let splitIdx = buffer.indexOf("\n\n");
        while (splitIdx !== -1) {
          const frame = buffer.slice(0, splitIdx);
          buffer = buffer.slice(splitIdx + 2);
          dispatchBlock(frame);
          splitIdx = buffer.indexOf("\n\n");
        }
      }
      buffer += decoder.decode().replace(/\r\n/g, "\n");
      if (buffer.trim().length > 0) {
        dispatchBlock(buffer);
      }
    } finally {
      reader.releaseLock();
    }
  }

  /** @returns {Promise<{ ok: boolean, summary: string, catalogue: import("./types.js").ModelCatalogueSnapshot }>} */
  modelCatalogue() {
    return this.request("GET", "/models/catalog");
  }

  /**
   * @param {string} task
   * @returns {Promise<{ ok: boolean, execution_started: boolean, plan: import("./types.js").TaskRoutePlan }>}
   */
  planRoute(task) {
    return this.request("POST", "/router/plan", { task });
  }

  /** @returns {Promise<{ ok: boolean, hardware: any }>} */
  hardware() {
    return this.request("GET", "/system/hardware");
  }

  /** @returns {Promise<{ ok: boolean, runtime: any }>} */
  runtime() {
    return this.request("GET", "/runtime");
  }

  /** @returns {Promise<{ ok: boolean, jobs: any[] }>} */
  jobs() {
    return this.request("GET", "/jobs?limit=50");
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  cancelJob(id) {
    return this.request("POST", `/jobs/${encodeURIComponent(id)}/cancel`, {});
  }

  /** @returns {Promise<{ ok: boolean, sessions: any[] }>} */
  listSessions() {
    return this.request("GET", "/sessions?limit=100");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, session: any }>} */
  createSession(payload) {
    return this.request("POST", "/sessions", payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, session: any }>} */
  getSession(id) {
    return this.request("GET", `/sessions/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @param {object} payload @returns {Promise<{ ok: boolean, session: any }>} */
  updateSession(id, payload) {
    return this.request("PATCH", `/sessions/${encodeURIComponent(id)}`, payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean }>} */
  deleteSession(id) {
    return this.request("DELETE", `/sessions/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @param {any[]} messages @returns {Promise<{ ok: boolean, session: any }>} */
  appendSessionMessages(id, messages) {
    return this.request("POST", `/sessions/${encodeURIComponent(id)}/messages`, { messages });
  }

  /** @returns {Promise<{ ok: boolean, memory: any }>} */
  memoryStatus() {
    return this.request("GET", "/memory/status");
  }

  /** @param {string} [query] @param {string} [tier] @returns {Promise<{ ok: boolean, records: any[] }>} */
  memoryRecords(query = "", tier = "") {
    const params = new URLSearchParams();
    if (query) params.set("q", query);
    if (tier && tier !== "all") params.set("tier", tier);
    params.set("limit", "60");
    return this.request("GET", `/memory/records?${params.toString()}`);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, detail: any }>} */
  createMemoryRecord(payload) {
    return this.request("POST", "/memory/records", payload);
  }

  /** @param {string} id @param {object} payload @returns {Promise<{ ok: boolean, detail: any }>} */
  updateMemoryRecord(id, payload) {
    return this.request("PATCH", `/memory/records/${encodeURIComponent(id)}`, payload);
  }

  /** @param {string} [sessionId] @returns {Promise<{ ok: boolean, report: any }>} */
  consolidateMemory(sessionId = "") {
    return this.request("POST", "/memory/consolidate", sessionId ? { session_id: sessionId } : {});
  }

  /** @returns {Promise<{ ok: boolean, report: any }>} */
  runMemoryLifecycle() {
    return this.request("POST", "/memory/lifecycle/run", {});
  }

  /** @param {string} [status] @returns {Promise<{ ok: boolean, queue: any[] }>} */
  curationQueue(status = "") {
    const q = status ? `?status=${encodeURIComponent(status)}` : "";
    return this.request("GET", `/memory/queue${q}`);
  }

  /** @param {string} id @param {"approve"|"dismiss"} decision */
  reviewCurationJob(id, decision) {
    return this.request("POST", `/memory/queue/${encodeURIComponent(id)}/review`, { decision });
  }

  /** @returns {Promise<{ ok: boolean, collections: any[] }>} */
  knowledgeCollections() {
    return this.request("GET", "/knowledge/collections");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, collection: any }>} */
  createKnowledgeCollection(payload) {
    return this.request("POST", "/knowledge/collections", payload);
  }

  /** @param {string} name @param {object} payload @returns {Promise<{ ok: boolean, collection: any }>} */
  updateKnowledgeCollection(name, payload) {
    return this.request("PATCH", `/knowledge/collections/${encodeURIComponent(name)}`, payload);
  }

  /** @param {string} name */
  deleteKnowledgeCollection(name) {
    return this.request("DELETE", `/knowledge/collections/${encodeURIComponent(name)}`);
  }

  /** @param {string} [collection] @returns {Promise<{ ok: boolean, documents: any[] }>} */
  knowledgeDocuments(collection = "") {
    const q = collection ? `?collection=${encodeURIComponent(collection)}` : "";
    return this.request("GET", `/knowledge/documents${q}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, document: any, asset?: any }>} */
  knowledgeDocument(id) {
    return this.request("GET", `/knowledge/documents/${encodeURIComponent(id)}`);
  }

  /** @param {string} [collection] @param {string} [category] @returns {Promise<{ ok: boolean, assets: any[] }>} */
  knowledgeAssets(collection = "", category = "") {
    const params = new URLSearchParams();
    if (collection) params.set("collection", collection);
    if (category && category !== "all") params.set("category", category);
    const q = params.toString();
    return this.request("GET", `/knowledge/assets${q ? "?" + q : ""}`);
  }

  /** @param {string} id */
  deleteKnowledgeDocument(id) {
    return this.request("DELETE", `/knowledge/documents/${encodeURIComponent(id)}`);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, changed: boolean, document: any }>} */
  ingestKnowledge(payload) {
    return this.request("POST", "/knowledge/ingest", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, report: any }>} */
  ingestKnowledgeFolder(payload) {
    return this.request("POST", "/knowledge/ingest/folder", payload);
  }

  /** @returns {Promise<{ ok: boolean, capabilities: any }>} */
  intakeCapabilities() {
    return this.request("GET", "/knowledge/intake/capabilities");
  }

  /** @returns {Promise<{ ok: boolean, jobs: any[] }>} */
  listVisionIntakeJobs() {
    return this.request("GET", "/knowledge/intake/jobs");
  }

  /**
   * Multipart upload of 1..20 files (MD, PDF, EPUB, MOBI, DOCX, DOC, STL, Images).
   * @param {FormData} formData
   * @returns {Promise<{ ok: boolean, reports: any[] }>}
   */
  async uploadKnowledgeFiles(formData) {
    const response = await fetch(this.basePath + "/knowledge/intake/upload", {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const text = await response.text();
    let payload = null;
    if (text.trim().length > 0) {
      try { payload = JSON.parse(text); } catch { payload = null; }
    }
    if (!response.ok) {
      const msg = (payload && typeof payload.error === "string" && payload.error) || text.trim() || `HTTP ${response.status}`;
      throw new Error(msg);
    }
    return payload;
  }

  /**
   * @param {string} query
   * @param {string} [collection]
   * @param {number} [limit]
   * @returns {Promise<{ ok: boolean, hits: any[] }>}
   */
  searchKnowledge(query, collection = "", limit = 10) {
    const params = new URLSearchParams();
    params.set("q", query);
    if (collection) params.set("collection", collection);
    params.set("limit", String(limit));
    return this.request("GET", `/knowledge/search?${params.toString()}`);
  }

  /** @returns {Promise<{ ok: boolean, credentials: any[] }>} */
  listCredentials() {
    return this.request("GET", "/credentials");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, credential: any }>} */
  putCredential(payload) {
    return this.request("POST", "/credentials", payload);
  }

  /** @param {string} id */
  deleteCredential(id) {
    return this.request("DELETE", `/credentials/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, message: string }>} */
  testCredential(id) {
    return this.request("POST", `/credentials/${encodeURIComponent(id)}/test`, {});
  }

  /** @returns {Promise<{ ok: boolean, wireguard: any }>} */
  wireguardStatus() {
    return this.request("GET", "/network/wireguard");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, result: any }>} */
  convertWireGuardSplitTunnel(payload) {
    return this.request("POST", "/network/wireguard/split-tunnel-convert", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, result: any }>} */
  stageWireGuardSplitTunnelBatch(payload) {
    return this.request("POST", "/network/wireguard/split-tunnel-batch", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, message: string, auto_sync_active: boolean, activate_command: string }>} */
  connectWireGuard(payload) {
    return this.request("POST", "/network/wireguard/connect", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, message: string, auto_sync_active: boolean, activate_command: string }>} */
  teardownWireGuard(payload) {
    return this.request("POST", "/network/wireguard/teardown", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, preview: any }>} */
  previewWebAcquire(payload) {
    return this.request("POST", "/knowledge/web/preview", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, job: any }>} */
  startWebCrawl(payload) {
    return this.request("POST", "/knowledge/web/crawl", payload);
  }

  /** @returns {Promise<{ ok: boolean, jobs: any[] }>} */
  listWebCrawlJobs() {
    return this.request("GET", "/knowledge/web/jobs");
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, view: any }>} */
  getWebCrawlJob(id) {
    return this.request("GET", `/knowledge/web/jobs/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, message: string }>} */
  cancelWebCrawlJob(id) {
    return this.request("POST", `/knowledge/web/jobs/${encodeURIComponent(id)}/cancel`, {});
  }

  /** @returns {Promise<{ ok: boolean, bridge: any }>} */
  webBridgeStatus() {
    return this.request("GET", "/web/bridge/status");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, result: any }>} */
  queryWebBridge(payload) {
    return this.request("POST", "/web/bridge/query", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, page: any }>} */
  browseResearchPage(payload) {
    return this.request("POST", "/web/browser/open", payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, detected_language: string, job: any }>} */
  translateKnowledgeDocument(id) {
    return this.request("POST", `/knowledge/documents/${encodeURIComponent(id)}/translate`, {});
  }

  /** @returns {Promise<{ ok: boolean, speech: any, install_job: any }>} */
  speechStatus() {
    return this.request("GET", "/speech/status");
  }

  /** @returns {Promise<{ ok: boolean, job: any }>} */
  installSpeechRuntime() {
    return this.request("POST", "/speech/install", {});
  }

  /** @param {FormData} formData @returns {Promise<any>} */
  async dubSpeechAudio(formData) {
    const response = await fetch(this.basePath + "/speech/dub", {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const text = await response.text();
    let payload = null;
    if (text.trim().length > 0) {
      try { payload = JSON.parse(text); } catch { payload = null; }
    }
    if (!response.ok) {
      const msg = (payload && typeof payload.error === "string" && payload.error) || text.trim() || `HTTP ${response.status}`;
      throw new Error(msg);
    }
    return payload;
  }

  /** @param {object} payload @returns {Promise<any>} */
  synthesizeSpeech(payload) {
    return this.request("POST", "/speech/synthesize", payload);
  }

  /** @returns {Promise<{ ok: boolean, message: string }>} */
  resetSpeechSpeakers() {
    return this.request("POST", "/speech/speakers/reset", {});
  }

  /** @returns {Promise<{ ok: boolean, voices: string[], custom_voices: any[] }>} */
  listSpeechVoices() {
    return this.request("GET", "/speech/voices");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, voice: any, custom_voices: any[] }>} */
  saveSpeechVoice(payload) {
    return this.request("POST", "/speech/voices", payload);
  }

  /** @param {string} slug @returns {Promise<{ ok: boolean, custom_voices: any[] }>} */
  deleteSpeechVoice(slug) {
    return this.request("DELETE", `/speech/voices/${encodeURIComponent(slug)}`);
  }

  /** @param {FormData} formData @returns {Promise<any>} */
  async analyzeSeedVoice(formData) {
    const response = await fetch(this.basePath + "/speech/voices/analyze-seed", {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const payload = await response.json();
    if (!response.ok) throw new Error(payload?.error || `HTTP ${response.status}`);
    return payload;
  }

  /** @returns {Promise<any>} */
  pipewireBridgeStatus() {
    return this.request("GET", "/speech/pipewire/status");
  }

  /** @param {object} payload @returns {Promise<any>} */
  pipewireBridgeStart(payload) {
    return this.request("POST", "/speech/pipewire/start", payload);
  }

  /** @returns {Promise<any>} */
  pipewireBridgeStop() {
    return this.request("POST", "/speech/pipewire/stop", {});
  }

  /** @returns {Promise<any>} */
  cinemaCapabilities() {
    return this.request("GET", "/speech/cinema/capabilities");
  }

  /** @returns {Promise<{ ok: boolean, sessions: any[] }>} */
  listCinemaSessions() {
    return this.request("GET", "/speech/cinema/sessions");
  }

  /** @returns {Promise<{ ok: boolean, job: any }>} */
  installCinemaProPack() {
    return this.request("POST", "/speech/install-pro", {});
  }

  /** @param {string} [engine] @returns {Promise<{ ok: boolean, job: any }>} */
  installLipSyncPack(engine = "wav2lip_gan") {
    return this.request("POST", "/speech/install-lipsync", { engine });
  }

  /** @returns {Promise<{ ok: boolean, job: any }>} */
  installSpeechOverlapSeparator() {
    return this.request("POST", "/speech/install-overlap", {});
  }

  /** @param {{ voice_id?: string, slug?: string, name: string, gender?: string, age_group?: string, role?: string }} payload */
  saveSpeechVoiceProfile(payload) {
    return this.request("POST", "/speech/voices/save-profile", payload);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, session: any }>} */
  startCinema(payload) {
    return this.request("POST", "/speech/cinema/start", payload);
  }

  /** @param {FormData} formData @returns {Promise<{ ok: boolean, session: any }>} */
  async startCinemaUpload(formData) {
    const response = await fetch(this.basePath + "/speech/cinema/start-upload", {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload?.error || `HTTP ${response.status}`);
    return payload;
  }

  /** @param {string} id @param {number} [playingIndex] @returns {Promise<{ ok: boolean, session: any }>} */
  getCinemaSession(id, playingIndex = -1) {
    const q = playingIndex >= 0 ? `?playing_index=${playingIndex}` : "";
    return this.request("GET", `/speech/cinema/${encodeURIComponent(id)}${q}`);
  }

  /** @param {string} id @param {FormData} formData @returns {Promise<{ ok: boolean, session: any }>} */
  async ingestCinemaChunk(id, formData) {
    const response = await fetch(`${this.basePath}/speech/cinema/${encodeURIComponent(id)}/ingest`, {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload?.error || `HTTP ${response.status}`);
    return payload;
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, session: any }>} */
  finishCinemaIngest(id) {
    return this.request("POST", `/speech/cinema/${encodeURIComponent(id)}/finish`, {});
  }

  /** @param {string} id @param {Record<string,string>|{voice_overrides?:Record<string,string>,gender_overrides?:Record<string,string>,role_overrides?:Record<string,string>}} [overrides] @returns {Promise<{ ok: boolean, session: any }>} */
  renderCinemaPass2(id, overrides = {}) {
    const payload = (overrides && (overrides.voice_overrides || overrides.gender_overrides || overrides.role_overrides))
      ? overrides
      : { voice_overrides: overrides || {} };
    return this.request("POST", `/speech/cinema/${encodeURIComponent(id)}/render`, payload);
  }

  /** @param {string} id @param {boolean} [cleanup] @returns {Promise<any>} */
  stopCinemaSession(id, cleanup = false) {
    return this.request("POST", `/speech/cinema/${encodeURIComponent(id)}/stop${cleanup ? "?cleanup=true" : ""}`, {});
  }

  /** @returns {Promise<{ ok: boolean, restore: any, install_job?: any }>} */
  restoreStatus() {
    return this.request("GET", "/restore/status");
  }

  /** @returns {Promise<{ ok: boolean, job: any }>} */
  installRestoreRuntime() {
    return this.request("POST", "/restore/install", {});
  }

  /** @returns {Promise<{ ok: boolean, jobs: any[] }>} */
  listRestoreJobs() {
    return this.request("GET", "/restore/jobs");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, job: any }>} */
  startRestoreJob(payload) {
    return this.request("POST", "/restore/jobs", payload);
  }

  /** @param {FormData} formData @returns {Promise<{ ok: boolean, job: any }>} */
  async uploadRestoreVideo(formData) {
    const response = await fetch(this.basePath + "/restore/upload", {
      method: "POST",
      headers: { Accept: "application/json" },
      body: formData,
    });
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload?.error || `HTTP ${response.status}`);
    return payload;
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  getRestoreJob(id) {
    return this.request("GET", `/restore/jobs/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  cancelRestoreJob(id) {
    return this.request("POST", `/restore/jobs/${encodeURIComponent(id)}/cancel`, {});
  }

  /** @param {string} id @returns {Promise<{ ok: boolean }>} */
  deleteRestoreJob(id) {
    return this.request("DELETE", `/restore/jobs/${encodeURIComponent(id)}`);
  }

  /** @returns {Promise<{ ok: boolean, videogen: any }>} */
  videogenStatus() {
    return this.request("GET", "/videogen/status");
  }

  /** @param {string} [kind] @returns {Promise<{ ok: boolean, sheets: any[] }>} */
  listVideoSheets(kind = "") {
    const q = kind ? `?kind=${encodeURIComponent(kind)}` : "";
    return this.request("GET", `/videogen/sheets${q}`);
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, sheet: any }>} */
  upsertVideoSheet(payload) {
    return this.request("POST", "/videogen/sheets", payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean }>} */
  deleteVideoSheet(id) {
    return this.request("DELETE", `/videogen/sheets/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, sheet: any }>} */
  generateVideoSheetImage(id) {
    return this.request("POST", `/videogen/sheets/${encodeURIComponent(id)}/generate-image`, {});
  }

  /** @param {string} id @param {File} file @returns {Promise<{ ok: boolean, sheet: any }>} */
  async uploadVideoSheetImage(id, file) {
    const fd = new FormData();
    fd.append("file", file, file.name);
    const response = await fetch(`${this.basePath}/videogen/sheets/${encodeURIComponent(id)}/upload-image`, {
      method: "POST",
      headers: { Accept: "application/json" },
      body: fd,
    });
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload?.error || `HTTP ${response.status}`);
    return payload;
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, title: string, shots: any[], planner: string }>} */
  planVideoStoryboard(payload) {
    return this.request("POST", "/videogen/storyboard/plan", payload);
  }

  /** @returns {Promise<{ ok: boolean, jobs: any[] }>} */
  listVideoGenJobs() {
    return this.request("GET", "/videogen/jobs");
  }

  /** @param {object} payload @returns {Promise<{ ok: boolean, job: any }>} */
  startVideoGenJob(payload) {
    return this.request("POST", "/videogen/jobs", payload);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  getVideoGenJob(id) {
    return this.request("GET", `/videogen/jobs/${encodeURIComponent(id)}`);
  }

  /** @param {string} id @returns {Promise<{ ok: boolean, job: any }>} */
  cancelVideoGenJob(id) {
    return this.request("POST", `/videogen/jobs/${encodeURIComponent(id)}/cancel`, {});
  }
}
