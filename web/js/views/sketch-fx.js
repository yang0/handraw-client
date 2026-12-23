import { el } from "../api.js";

const SVG_NS = "http://www.w3.org/2000/svg";

function svgNode(tag, attrs = {}) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
  return node;
}

/**
 * Shared warm-paper + vermilion hand-drawn ring & bobbing fountain-pen nib icon.
 */
export function createSketchSpinnerSvg({ size = 64, className = "" } = {}) {
  const svg = svgNode("svg", {
    viewBox: "0 0 72 72",
    width: size,
    height: size,
    class: ("ak-rescan-sketch " + className).trim(),
    "aria-hidden": "true",
    fill: "none",
    stroke: "currentColor",
    "stroke-linecap": "round",
    "stroke-linejoin": "round",
  });
  const ring = svgNode("path", {
    class: "ak-rescan-ring",
    d: "M36 6C53 5 66 19 65 36C64 53 51 66 34 65C18 64 6 51 7 34C8 19 20 7 36 6Z",
    "stroke-width": size <= 36 ? "3.2" : "2.4",
  });
  const nib = svgNode("path", {
    class: "ak-rescan-nib",
    d: "M28 45L45 22L50 27L33 50L25 51Z",
    "stroke-width": size <= 36 ? "2.8" : "2.2",
  });
  const nibLine = svgNode("path", {
    class: "ak-rescan-nib",
    d: "M21 51Q25 53 31 52",
    "stroke-width": size <= 36 ? "2.4" : "1.8",
  });
  svg.append(ring, nib, nibLine);
  return svg;
}

/**
 * Reusable hand-drawn frosted overlay with live elapsed timer and rotating stage copy.
 * Works for fullscreen studio rescan, hero image generation, and slim drawer previews.
 */
export function createSketchOverlay({
  title = "正在绘制中…",
  stage = "",
  stages = [],
  startedAt = Date.now(),
  compact = false,
  className = "",
} = {}) {
  const titleEl = el("div", { class: "ak-rescan-title" }, title);
  const stageEl = el("div", { class: "ak-rescan-stage", role: "status", "aria-live": "polite" }, stage || stages[0] || "");
  const timeEl = el("div", { class: "ak-rescan-time" }, "已用时 0s");
  const root = el(
    "div",
    { class: `ak-drawer-rescan-overlay ak-sketch-overlay${compact ? " is-compact" : ""}${className ? " " + className : ""}` },
    createSketchSpinnerSvg({ size: compact ? 44 : 68 }),
    titleEl,
    stageEl,
    timeEl
  );

  let stageIdx = 0;
  const tick = () => {
    if (!root.isConnected) return;
    const sec = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
    timeEl.textContent = `已用时 ${sec}s`;
    if (stages.length > 1) {
      const nextIdx = Math.min(stages.length - 1, Math.floor(sec / 4));
      if (nextIdx !== stageIdx) {
        stageIdx = nextIdx;
        stageEl.textContent = stages[stageIdx];
      }
    }
  };
  const timer = setInterval(tick, 500);
  const destroy = () => {
    clearInterval(timer);
    root.remove();
  };
  return {
    el: root,
    update({ title: nextTitle, stage: nextStage } = {}) {
      if (nextTitle !== undefined) titleEl.textContent = nextTitle;
      if (nextStage !== undefined) stageEl.textContent = nextStage;
    },
    destroy,
  };
}

/**
 * Idempotently attaches, updates, or removes a hand-drawn overlay inside a container
 * without resetting the elapsed timer when re-rendering or polling.
 */
const _overlayByEl = new WeakMap();
export function setElementSketchOverlay(container, active, opts = {}) {
  if (!container) return;
  const existing = _overlayByEl.get(container);
  if (!active) {
    if (existing) {
      existing.destroy();
      _overlayByEl.delete(container);
    }
    container.classList.remove("is-generating");
    return;
  }
  container.classList.add("is-generating");
  if (existing && existing.el.isConnected) {
    existing.update({ title: opts.title, stage: opts.stage });
    return;
  }
  if (existing) existing.destroy();
  const ov = createSketchOverlay(opts);
  _overlayByEl.set(container, ov);
  container.appendChild(ov.el);
}

/**
 * Lightweight inline hand-drawn thinking indicator (mini nib + text + breathing ink dots).
 */
export function createInkThinking({ text = "正在思考" } = {}) {
  return el("span", { class: "ak-ink-thinking", role: "status", "aria-live": "polite" },
    createSketchSpinnerSvg({ size: 18, className: "ak-ink-thinking-svg" }),
    el("span", { class: "ak-ink-thinking-text" }, text),
    el("span", { class: "ak-ink-dots", "aria-hidden": "true" },
      el("i"), el("i"), el("i")
    )
  );
}
