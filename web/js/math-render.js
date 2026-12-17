// Shared offline KaTeX math rendering helper for Live Preview & Typeset Preview (#596).

function escapeMathFallback(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

/**
 * Renders a LaTeX expression to HTML using the locally bundled KaTeX library.
 * Falls back gracefully to styled monospace code if KaTeX is unavailable.
 */
export function renderMathHTML(tex, displayMode = false) {
  const src = String(tex || "").trim();
  if (!src) return "";
  const katex = typeof window !== "undefined" ? window.katex : null;
  if (katex && typeof katex.renderToString === "function") {
    try {
      return katex.renderToString(src, {
        displayMode: Boolean(displayMode),
        throwOnError: false,
        strict: false,
        trust: false,
      });
    } catch {}
  }
  return `<code class="cm-lp-math">${escapeMathFallback(src)}</code>`;
}

/**
 * Returns true when str[index] is preceded by an odd number of backslashes.
 * Used instead of regex lookbehind for macOS 12 / Safari < 16.4 compatibility (#633).
 */
export function isEscapedAt(str, index) {
  let count = 0;
  for (let i = index - 1; i >= 0 && str.charCodeAt(i) === 92; i--) {
    count++;
  }
  return (count & 1) === 1;
}

/**
 * Safe inline/block-inline LaTeX delimiter matcher (no regex lookbehind):
 * - Callers must skip matches where isEscapedAt(str, index) is true.
 * - For $...$, rejects leading/trailing whitespace, trailing backslash, and closing $ followed by a digit (avoids $100 ~ $200).
 */
export const INLINE_MATH_RE = /(?:\$\$(?!\$)([\s\S]+?)\$\$(?!\$)|\$(?!\s|\$)([^\r\n$\s\\]|[^\r\n$\s][^\r\n$]*?[^\r\n$\s\\])\$(?![\d$]))/g;

/**
 * Replaces unescaped inline/block LaTeX delimiters without consuming across escaped \$.
 */
export function replaceInlineMath(str, replacer) {
  const input = String(str || "");
  const re = new RegExp(INLINE_MATH_RE.source, "g");
  let out = "";
  let cursor = 0;
  let m;
  while ((m = re.exec(input)) !== null) {
    if (isEscapedAt(input, m.index)) {
      re.lastIndex = m.index + 1;
      continue;
    }
    out += input.slice(cursor, m.index);
    out += replacer(m[0], m[1], m[2], m.index, input);
    cursor = m.index + m[0].length;
  }
  return cursor === 0 ? input : out + input.slice(cursor);
}
