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
 * Safe inline/block-inline LaTeX delimiter matcher:
 * - Skips escaped \$
 * - For $...$, rejects leading/trailing whitespace and closing $ followed by a digit (avoids $100 ~ $200).
 */
export const INLINE_MATH_RE = /(?<!\\)(?:\$\$(?!\$)([\s\S]+?)\$\$(?!\$)|\$(?!\s|\$)([^\r\n$]+?)(?<!\s|\\)\$(?![\d$]))/g;
