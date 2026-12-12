// @ts-check

/**
 * Safe DOM creation helper. All string children are inserted as text nodes
 * (never innerHTML) to avoid XSS from model responses or connector error details.
 *
 * @param {string} tag
 * @param {Record<string, any> | null} [attrs]
 * @param {...(Node | string | null | undefined)} children
 * @returns {HTMLElement}
 */
export function el(tag, attrs = null, ...children) {
  const node = document.createElement(tag);
  if (attrs) {
    for (const [key, value] of Object.entries(attrs)) {
      if (value === undefined || value === null || value === false) continue;
      if (key === "className") {
        node.className = String(value);
      } else if (key.startsWith("on") && typeof value === "function") {
        node.addEventListener(key.slice(2).toLowerCase(), value);
      } else if (key === "dataset" && typeof value === "object") {
        for (const [dk, dv] of Object.entries(value)) {
          if (dv !== undefined && dv !== null) node.dataset[dk] = String(dv);
        }
      } else if (value === true) {
        node.setAttribute(key, "");
      } else {
        node.setAttribute(key, String(value));
      }
    }
  }
  for (const child of children) {
    if (child === null || child === undefined) continue;
    if (typeof child === "string") {
      node.appendChild(document.createTextNode(child));
    } else {
      node.appendChild(child);
    }
  }
  return node;
}

/**
 * @param {HTMLElement} target
 * @param {...(Node | string | null | undefined)} children
 */
export function replaceChildren(target, ...children) {
  target.replaceChildren();
  for (const child of children) {
    if (child === null || child === undefined) continue;
    target.appendChild(typeof child === "string" ? document.createTextNode(child) : child);
  }
}

/**
 * @param {string} text
 * @param {string} variant
 * @returns {HTMLElement}
 */
export function pill(text, variant = "unknown") {
  return el("span", { className: `pill pill-${variant}` }, text);
}

/**
 * @param {string | undefined} state
 * @returns {string}
 */
export function connectivityVariant(state) {
  switch (state) {
    case "reachable":
      return "ok";
    case "unreachable":
      return "err";
    default:
      return "unknown";
  }
}

/**
 * @param {string | undefined} state
 * @returns {string}
 */
export function readinessVariant(state) {
  switch (state) {
    case "ready":
      return "ok";
    case "loading":
    case "not_reported":
      return "warn";
    case "unavailable":
      return "err";
    default:
      return "unknown";
  }
}

/**
 * @param {string | undefined} state
 * @returns {string}
 */
export function observedVariant(state) {
  switch (state) {
    case "verified":
      return "ok";
    case "detected":
      return "info";
    case "unavailable":
      return "err";
    default:
      return "unknown";
  }
}

/**
 * @param {string | undefined} state
 * @returns {string}
 */
export function declaredVariant(state) {
  switch (state) {
    case "supported":
    case "native":
    case "translated":
      return "info";
    case "conditional":
      return "warn";
    case "unsupported":
      return "unknown";
    default:
      return "unknown";
  }
}

/**
 * @param {number | undefined} bytes
 * @returns {string}
 */
export function formatBytes(bytes) {
  if (!bytes || bytes <= 0) return "—";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toFixed(value >= 100 || unit === 0 ? 0 : 1)} ${units[unit]}`;
}

/**
 * @param {string | undefined} iso
 * @returns {string}
 */
export function formatTime(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/**
 * @param {any} value
 * @returns {string}
 */
export function escapeHtml(value) {
  return String(value ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}
