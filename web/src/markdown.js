// @ts-check

import { el } from "./ui.js";

const KEYWORDS_BY_LANG = {
  js: new Set(["async", "await", "break", "case", "catch", "class", "const", "continue", "default", "delete", "else", "export", "extends", "false", "finally", "for", "from", "function", "if", "import", "in", "instanceof", "let", "new", "null", "of", "return", "static", "super", "switch", "this", "throw", "true", "try", "typeof", "undefined", "var", "void", "while", "yield"]),
  go: new Set(["break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough", "false", "for", "func", "go", "goto", "if", "import", "interface", "iota", "map", "nil", "package", "range", "return", "select", "struct", "switch", "true", "type", "var"]),
  py: new Set(["and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else", "except", "False", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "None", "nonlocal", "not", "or", "pass", "raise", "return", "True", "try", "while", "with", "yield"]),
  cpp: new Set(["auto", "bool", "break", "case", "catch", "char", "class", "const", "constexpr", "continue", "default", "delete", "do", "double", "else", "enum", "explicit", "extern", "false", "float", "for", "if", "inline", "int", "long", "namespace", "new", "nullptr", "operator", "override", "private", "protected", "public", "return", "short", "signed", "sizeof", "static", "struct", "switch", "template", "this", "throw", "true", "try", "typedef", "typename", "unsigned", "using", "virtual", "void", "while"]),
  sh: new Set(["case", "do", "done", "elif", "else", "esac", "export", "fi", "for", "function", "if", "in", "local", "return", "set", "then", "unset", "until", "while"]),
  sql: new Set(["ALL", "AND", "AS", "ASC", "BY", "CREATE", "DELETE", "DESC", "DISTINCT", "DROP", "FROM", "GROUP", "HAVING", "IN", "INDEX", "INNER", "INSERT", "INTO", "IS", "JOIN", "LEFT", "LIMIT", "NOT", "NULL", "ON", "OR", "ORDER", "PRIMARY", "SELECT", "SET", "TABLE", "UPDATE", "VALUES", "WHERE"]),
};

/**
 * @param {string} rawLang
 * @returns {"js"|"go"|"py"|"cpp"|"sh"|"sql"|"json"|"plain"}
 */
function normalizeLang(rawLang) {
  const l = rawLang.trim().toLowerCase();
  if (["js", "javascript", "ts", "typescript", "jsx", "tsx"].includes(l)) return "js";
  if (["go", "golang"].includes(l)) return "go";
  if (["py", "python", "python3"].includes(l)) return "py";
  if (["c", "cpp", "c++", "cc", "cxx", "h", "hpp", "rust", "rs", "java"].includes(l)) return "cpp";
  if (["sh", "bash", "zsh", "shell", "ebuild"].includes(l)) return "sh";
  if (["sql", "sqlite"].includes(l)) return "sql";
  if (["json", "jsonc"].includes(l)) return "json";
  return "plain";
}

/**
 * Copy text to clipboard with fallback for non-HTTPS localhost contexts.
 * @param {string} text
 * @returns {Promise<boolean>}
 */
async function copyText(text) {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall back to execCommand below.
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

/**
 * Tokenize and highlight source code into safe DOM nodes (no innerHTML).
 * @param {string} code
 * @param {string} rawLang
 * @returns {DocumentFragment}
 */
function highlightCodeFragment(code, rawLang) {
  const frag = document.createDocumentFragment();
  const lang = normalizeLang(rawLang);
  if (lang === "plain") {
    frag.appendChild(document.createTextNode(code));
    return frag;
  }

  const tokenRe =
    lang === "py" || lang === "sh"
      ? /(#[^\n]*|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b)/g
      : lang === "sql"
        ? /(--[^\n]*|'(?:''|[^'])*'|"(?:\\.|[^"\\])*"|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b)/g
        : lang === "json"
          ? /("(?:\\.|[^"\\])*"\s*:|"(?:\\.|[^"\\])*"|\b(?:true|false|null)\b|-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b)/g
          : /(\/\/[^\n]*|\/\*[\s\S]*?\*\/|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b)/g;

  const keywords = lang === "json" ? null : KEYWORDS_BY_LANG[lang];
  let lastIndex = 0;
  let match;
  while ((match = tokenRe.exec(code)) !== null) {
    if (match.index > lastIndex) {
      frag.appendChild(document.createTextNode(code.slice(lastIndex, match.index)));
    }
    const tok = match[0];
    let cls = "";
    if (lang === "json") {
      if (tok.startsWith('"') && tok.endsWith(":")) {
        cls = "tok-key";
      } else if (tok.startsWith('"')) {
        cls = "tok-str";
      } else if (tok === "true" || tok === "false" || tok === "null") {
        cls = "tok-kw";
      } else {
        cls = "tok-num";
      }
    } else if (tok.startsWith("//") || tok.startsWith("/*") || tok.startsWith("#") || tok.startsWith("--")) {
      cls = "tok-com";
    } else if (tok.startsWith('"') || tok.startsWith("'") || tok.startsWith("`")) {
      cls = "tok-str";
    } else if (/^\d/.test(tok)) {
      cls = "tok-num";
    } else if (keywords && (keywords.has(tok) || (lang === "sql" && keywords.has(tok.toUpperCase())))) {
      cls = "tok-kw";
    }

    if (cls) {
      const span = document.createElement("span");
      span.className = cls;
      span.textContent = tok;
      frag.appendChild(span);
    } else {
      frag.appendChild(document.createTextNode(tok));
    }
    lastIndex = tokenRe.lastIndex;
  }
  if (lastIndex < code.length) {
    frag.appendChild(document.createTextNode(code.slice(lastIndex)));
  }
  return frag;
}

/**
 * Render inline markdown (`code`, **bold**, *italic*, [label](https://...)) safely.
 * @param {string} text
 * @returns {DocumentFragment}
 */
function renderInline(text) {
  const frag = document.createDocumentFragment();
  const re = /(`[^`]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\))/g;
  let last = 0;
  let m;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      frag.appendChild(document.createTextNode(text.slice(last, m.index)));
    }
    const full = m[0];
    if (full.startsWith("`")) {
      frag.appendChild(el("code", { className: "md-inline-code" }, full.slice(1, -1)));
    } else if (full.startsWith("**")) {
      frag.appendChild(el("strong", null, full.slice(2, -2)));
    } else if (full.startsWith("*")) {
      frag.appendChild(el("em", null, full.slice(1, -1)));
    } else if (full.startsWith("[")) {
      frag.appendChild(
        el(
          "a",
          { href: m[3], target: "_blank", rel: "noopener noreferrer", className: "md-link" },
          m[2]
        )
      );
    }
    last = re.lastIndex;
  }
  if (last < text.length) {
    frag.appendChild(document.createTextNode(text.slice(last)));
  }
  return frag;
}

/**
 * Build a fenced code block element with language badge and Copy button.
 * @param {string} code
 * @param {string} lang
 * @returns {HTMLElement}
 */
function renderCodeBlock(code, lang) {
  const label = lang.trim() || "text";
  const copyBtn = el("button", { type: "button", className: "code-copy-btn" }, "Copy");
  copyBtn.addEventListener("click", async () => {
    const ok = await copyText(code);
    copyBtn.textContent = ok ? "Copied" : "Copy failed";
    copyBtn.classList.toggle("copied", ok);
    window.setTimeout(() => {
      copyBtn.textContent = "Copy";
      copyBtn.classList.remove("copied");
    }, 1800);
  });

  const codeEl = document.createElement("code");
  codeEl.appendChild(highlightCodeFragment(code, label));
  const preEl = document.createElement("pre");
  preEl.appendChild(codeEl);

  return el(
    "div",
    { className: "md-code-block" },
    el(
      "div",
      { className: "md-code-head" },
      el("span", { className: "md-code-lang" }, label),
      copyBtn
    ),
    preEl
  );
}

/**
 * Render Markdown text into a safe container DOM node (zero innerHTML).
 * @param {string} source
 * @returns {HTMLElement}
 */
export function renderMarkdown(source) {
  const root = el("div", { className: "md-body" });
  const text = (source || "").replace(/\r\n/g, "\n");
  if (!text) return root;

  const lines = text.split("\n");
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block
    const fenceMatch = line.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fenceMatch) {
      const lang = fenceMatch[1] || "";
      i++;
      const codeLines = [];
      while (i < lines.length && !lines[i].startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length && lines[i].startsWith("```")) {
        i++;
      }
      root.appendChild(renderCodeBlock(codeLines.join("\n"), lang));
      continue;
    }

    // Blank line
    if (line.trim() === "") {
      i++;
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(line.trim())) {
      root.appendChild(document.createElement("hr"));
      i++;
      continue;
    }

    // Headings
    const headingMatch = line.match(/^(#{1,4})\s+(.+)$/);
    if (headingMatch) {
      const level = Math.min(headingMatch[1].length + 1, 5);
      const h = document.createElement(`h${level}`);
      h.className = "md-heading";
      h.appendChild(renderInline(headingMatch[2]));
      root.appendChild(h);
      i++;
      continue;
    }

    // Blockquote
    if (line.startsWith(">")) {
      const quoteLines = [];
      while (i < lines.length && lines[i].startsWith(">")) {
        quoteLines.push(lines[i].replace(/^>\s?/, ""));
        i++;
      }
      const bq = el("blockquote", { className: "md-quote" });
      bq.appendChild(renderInline(quoteLines.join(" ")));
      root.appendChild(bq);
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const ul = el("ul", { className: "md-list" });
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        const li = document.createElement("li");
        li.appendChild(renderInline(lines[i].replace(/^\s*[-*+]\s+/, "")));
        ul.appendChild(li);
        i++;
      }
      root.appendChild(ul);
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const ol = el("ol", { className: "md-list" });
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        const li = document.createElement("li");
        li.appendChild(renderInline(lines[i].replace(/^\s*\d+\.\s+/, "")));
        ol.appendChild(li);
        i++;
      }
      root.appendChild(ol);
      continue;
    }

    // Paragraph
    const paraLines = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].startsWith("```") &&
      !/^#{1,4}\s+/.test(lines[i]) &&
      !lines[i].startsWith(">") &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i])
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    const p = el("p", { className: "md-para" });
    paraLines.forEach((pl, idx) => {
      if (idx > 0) p.appendChild(document.createElement("br"));
      p.appendChild(renderInline(pl));
    });
    root.appendChild(p);
  }

  return root;
}
