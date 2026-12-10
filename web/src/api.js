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
}
