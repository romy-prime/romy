// @ts-check

const STORAGE_KEY = "romy_face_form_drafts_v1";
const MAX_FIELD_LENGTH = 200_000;
const MAX_STORE_LENGTH = 1_500_000;
const CONTROL_SELECTOR = "input, textarea, select";
const SKIP_TYPES = new Set(["button", "submit", "reset", "image", "hidden", "file", "password"]);
const restored = new WeakSet();

/** @type {Record<string, {kind:string, value:string|string[]|boolean}>} */
let values = {};
let installed = false;

function loadStore() {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw || raw.length > MAX_STORE_LENGTH) return {};
    const parsed = JSON.parse(raw);
    return parsed?.version === 1 && parsed.values && typeof parsed.values === "object" ? parsed.values : {};
  } catch { return {}; }
}

function persistStore() {
  try {
    const raw = JSON.stringify({ version: 1, values });
    if (raw.length <= MAX_STORE_LENGTH) window.localStorage.setItem(STORAGE_KEY, raw);
  } catch {
    // Storage restrictions and quota errors must not interrupt a user's work.
  }
}

/**
 * @param {Element} node
 * @returns {node is HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement}
 */
function eligible(node) {
  if (!(node instanceof HTMLInputElement || node instanceof HTMLTextAreaElement || node instanceof HTMLSelectElement)) return false;
  if (node.disabled || node.readOnly || node.hasAttribute("data-sensitive") ||
      node.hasAttribute("data-no-draft") || node.dataset.draftPersist === "false") return false;
  if (node instanceof HTMLInputElement) {
    if (SKIP_TYPES.has(node.type.toLowerCase())) return false;
    if (["one-time-code", "current-password", "new-password"].includes(node.autocomplete)) return false;
  }
  const identity = [node.dataset.draftKey, node.id, node.name].filter(Boolean).join(" ");
  if (/password|passwd|secret|token|api[-_]?key|credential|authorization/i.test(identity)) return false;
  return Boolean(node.dataset.draftKey || node.id || node.name);
}

/** @param {HTMLElement} node */
function scope(node) {
  const explicit = node.dataset.draftScope || node.closest("[data-draft-scope]")?.getAttribute("data-draft-scope");
  if (explicit) return explicit;
  const form = node.closest("form");
  if (form?.id) return `form:${form.id}`;
  const view = node.closest(".view[id]");
  return view?.id ? `view:${view.id}` : "face";
}

/** @param {HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement} node */
function key(node) {
  const root = scope(node);
  if (node instanceof HTMLInputElement && node.type === "radio" && node.name) return `${root}::radio::${node.name}`;
  const identity = node.dataset.draftKey || node.id ||
    (node instanceof HTMLInputElement && node.type === "checkbox" ? `${node.name}::${node.value}` : node.name);
  return `${root}::${node.tagName.toLowerCase()}::${identity}`;
}

/** @param {HTMLInputElement} node */
function radioGroup(node) {
  const root = node.form || node.closest("[data-draft-scope]") || document;
  return Array.from(root.querySelectorAll('input[type="radio"]')).filter((radio) => radio.name === node.name);
}

/** @param {HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement} node */
function read(node) {
  if (node instanceof HTMLInputElement) {
    if (node.type === "checkbox") return { kind: "checkbox", value: node.checked };
    if (node.type === "radio") {
      const chosen = radioGroup(node).find((radio) => radio.checked);
      return chosen ? { kind: "radio", value: chosen.value } : null;
    }
    return node.value.length <= MAX_FIELD_LENGTH ? { kind: node.type, value: node.value } : null;
  }
  if (node instanceof HTMLSelectElement && node.multiple) {
    return { kind: "select-multiple", value: Array.from(node.selectedOptions).map((option) => option.value) };
  }
  return node.value.length <= MAX_FIELD_LENGTH
    ? { kind: node instanceof HTMLSelectElement ? "select" : "textarea", value: node.value }
    : null;
}

/** @param {HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement} node */
function save(node) {
  if (!eligible(node)) return;
  const k = key(node), record = read(node);
  if (record) values[k] = record;
  else delete values[k];
  persistStore();
}

/** @param {HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement} node */
function restore(node) {
  if (!eligible(node) || restored.has(node)) return;
  const record = values[key(node)];
  if (!record) { restored.add(node); return; }
  if (document.activeElement === node) return;

  let changed = false;
  try {
    if (node instanceof HTMLInputElement && node.type === "checkbox" && record.kind === "checkbox") {
      const next = Boolean(record.value);
      changed = node.checked !== next;
      node.checked = next;
    } else if (node instanceof HTMLInputElement && node.type === "radio" && record.kind === "radio") {
      const next = node.value === record.value;
      changed = node.checked !== next;
      node.checked = next;
    } else if (node instanceof HTMLSelectElement && node.multiple &&
               record.kind === "select-multiple" && Array.isArray(record.value)) {
      const available = new Set(Array.from(node.options).map((option) => option.value));
      if (record.value.some((value) => !available.has(value))) return;
      const selected = new Set(record.value);
      const before = Array.from(node.selectedOptions).map((option) => option.value);
      changed = before.length !== selected.size || before.some((value) => !selected.has(value));
      for (const option of Array.from(node.options)) option.selected = selected.has(option.value);
    } else if (node instanceof HTMLSelectElement) {
      const next = String(record.value);
      if (!Array.from(node.options).some((option) => option.value === next)) return;
      changed = node.value !== next;
      node.value = next;
    } else if (typeof record.value === "string") {
      changed = node.value !== record.value;
      node.value = record.value;
    } else return;

    restored.add(node);
    if (changed) {
      const textLike = node instanceof HTMLTextAreaElement ||
        (node instanceof HTMLInputElement && ["text", "search", "email", "url", "tel", "number", "range"].includes(node.type));
      node.dispatchEvent(new Event(textLike ? "input" : "change", { bubbles: true }));
    }
  } catch {
    // A view may remove the control while its options or parent are rebuilding.
  }
}

/**
 * @param {Element|null|undefined} node
 */
export function clearDraftForElement(node) {
  if (!node || !eligible(node)) return;
  delete values[key(node)];
  persistStore();
}

/**
 * @param {ParentNode|null|undefined} root
 */
export function clearDraftsWithin(root) {
  if (!root) return;
  if (root instanceof Element && eligible(root)) delete values[key(root)];
  for (const node of Array.from(root.querySelectorAll(CONTROL_SELECTOR))) {
    if (eligible(node)) delete values[key(node)];
  }
  persistStore();
}

/** Install once; covers static forms and controls recreated by view renders. */
export function installDraftPersistence() {
  if (installed || typeof document === "undefined") return;
  installed = true;
  values = loadStore();

  /** @param {ParentNode} root */
  const restoreTree = (root) => {
    if (root instanceof Element && eligible(root)) restore(root);
    for (const node of Array.from(root.querySelectorAll(CONTROL_SELECTOR))) if (eligible(node)) restore(node);
  };

  document.addEventListener("input", (event) => {
    const node = event.target;
    if (node instanceof Element && eligible(node)) save(node);
  }, true);
  document.addEventListener("change", (event) => {
    const node = event.target;
    if (node instanceof Element && eligible(node)) save(node);
  }, true);
  document.addEventListener("focusin", (event) => {
    const node = event.target;
    if (node instanceof Element && eligible(node)) restore(node);
  }, true);
  document.addEventListener("reset", (event) => {
    const form = event.target;
    if (form instanceof HTMLFormElement) queueMicrotask(() => clearDraftsWithin(form));
  }, true);

  restoreTree(document);
  const observer = new MutationObserver((mutations) => {
    for (const mutation of mutations) {
      const target = mutation.target;
      if (target instanceof Element) {
        const select = target instanceof HTMLSelectElement ? target : target.closest("select");
        if (select) restore(select);
      }
      for (const node of Array.from(mutation.addedNodes)) if (node instanceof Element) restoreTree(node);
    }
  });
  observer.observe(document.documentElement, { childList: true, subtree: true });
}
