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

function createStoryboardSketchSvg(variant = 0) {
  const svg = svgNode("svg", {
    viewBox: "0 0 120 84",
    class: "sc-plan-sketch-svg",
    "aria-hidden": "true",
    fill: "none",
    stroke: "currentColor",
    "stroke-linecap": "round",
    "stroke-linejoin": "round",
  });
  // Hand-drawn outer panel frame
  svg.append(svgNode("path", {
    class: "sc-sketch-stroke is-frame",
    d: "M10 11 C40 9, 82 10, 110 11 C111 33, 110 56, 109 73 C78 75, 42 74, 11 73 C9 54, 10 31, 10 11 Z",
    "stroke-width": "1.6",
  }));

  const v = variant % 4;
  if (v === 0) {
    // Landscape / Cover hero composition: sun + hills + horizon + title bar
    svg.append(
      svgNode("path", { class: "sc-sketch-stroke is-accent", d: "M31 28 C31 23, 39 23, 39 28 C39 33, 31 33, 31 28 Z", "stroke-width": "1.7" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M16 61 Q38 38 58 55 T103 48", "stroke-width": "1.6" }),
      svgNode("path", { class: "sc-sketch-stroke is-soft", d: "M22 65 Q58 63 98 65", "stroke-width": "1.3" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M54 25 L96 25 M62 33 L90 33", "stroke-width": "1.5" })
    );
  } else if (v === 1) {
    // Character / Portrait & callout bubble composition
    svg.append(
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M38 33 C38 24, 52 24, 52 33 C52 41, 38 41, 38 33 Z", "stroke-width": "1.6" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M25 65 C27 50, 63 50, 65 65", "stroke-width": "1.6" }),
      svgNode("path", { class: "sc-sketch-stroke is-accent", d: "M68 23 Q98 22 100 32 Q100 44 82 44 L73 49 L75 43 Q66 42 68 23 Z", "stroke-width": "1.5" }),
      svgNode("path", { class: "sc-sketch-stroke is-soft", d: "M74 31 L93 31 M74 37 L88 37", "stroke-width": "1.3" })
    );
  } else if (v === 2) {
    // Editorial grid / Infographic split composition
    svg.append(
      svgNode("path", { class: "sc-sketch-stroke is-accent", d: "M20 22 L100 22", "stroke-width": "2.1" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M20 32 L54 32 L54 63 L20 63 Z", "stroke-width": "1.5" }),
      svgNode("path", { class: "sc-sketch-stroke is-soft", d: "M26 56 L36 43 L44 51 L49 46", "stroke-width": "1.4" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M63 35 L98 35 M63 45 L94 45 M63 55 L88 55", "stroke-width": "1.5" })
    );
  } else {
    // Checklist / Summary card composition
    svg.append(
      svgNode("path", { class: "sc-sketch-stroke is-accent", d: "M22 28 L26 32 L33 24", "stroke-width": "1.8" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M40 28 L96 28", "stroke-width": "1.5" }),
      svgNode("path", { class: "sc-sketch-stroke is-accent", d: "M22 44 L26 48 L33 40", "stroke-width": "1.8" }),
      svgNode("path", { class: "sc-sketch-stroke is-detail", d: "M40 44 L90 44", "stroke-width": "1.5" }),
      svgNode("path", { class: "sc-sketch-stroke is-soft", d: "M22 60 L29 60 M40 60 L82 60", "stroke-width": "1.4" })
    );
  }
  return svg;
}

/**
 * Rich warm-paper hand-drawn planning stage for the Image Studio (#844).
 * Replaces the blank waiting box with a nib emblem, live elapsed timer,
 * 4-step studio progress stepper, and animated hand-drawn storyboard sketch cards.
 */
export function createPlanningStage({
  prompt = "",
  isMultiSuite = false,
  pageCount = 1,
  engineLabel = "",
  startedAt = Date.now(),
} = {}) {
  const safeCount = Math.max(1, Number(pageCount) || 1);
  const steps = isMultiSuite && safeCount >= 2
    ? [
        { title: "解读主题与叙事", desc: "拆解核心观点与受众痛点" },
        { title: "匹配画风与配色", desc: "筛选统一的手绘视觉语言" },
        { title: "规划分镜与版式", desc: `编排 ${safeCount} 页图文节奏与留白` },
        { title: "润色出图提示词", desc: "精修每页细节与展示文案" },
      ]
    : [
        { title: "解读主题与叙事", desc: "提炼画面核心故事与情境" },
        { title: "匹配画风与配色", desc: "挑选贴合氛围的手绘质感" },
        { title: "编排构图与图型", desc: "平衡视觉主体与图文留白" },
        { title: "润色出图提示词", desc: "完善细节并整理可编辑方案" },
      ];

  const cardSpecs = isMultiSuite && safeCount >= 2
    ? [
        { tag: "P1 · 封面吸睛", sub: "视觉焦点与钩子标题", variant: 0 },
        { tag: "P2 · 干货展开", sub: "核心论点与图解结构", variant: 2 },
        { tag: "P3 · 场景细节", sub: "故事人物与氛围刻画", variant: 1 },
        { tag: safeCount > 4 ? `P4–P${safeCount} · 收尾互动` : "P4 · 收尾互动", sub: "要点总结与引导记忆", variant: 3 },
      ].slice(0, Math.min(safeCount, 4))
    : [
        { tag: "01 · 构图草图", sub: "主体视线与空间层次", variant: 0 },
        { tag: "02 · 角色与氛围", sub: "笔触情绪与光影基调", variant: 1 },
        { tag: "03 · 图文排版", sub: "留白节奏与可读信息", variant: 2 },
      ];

  const elapsedEl = el("span", { class: "sc-plan-elapsed", role: "status", "aria-live": "polite" }, "已构思 0s");
  const cleanPrompt = String(prompt || "").trim();
  const shortPrompt = cleanPrompt.length > 110 ? cleanPrompt.slice(0, 110) + "…" : cleanPrompt;

  const stepNodes = steps.map((st, idx) => {
    const dot = el("span", { class: "sc-plan-step-dot", "aria-hidden": "true" }, String(idx + 1));
    const node = el("div", { class: "sc-plan-step", dataset: { stepIdx: String(idx) } },
      dot,
      el("div", { class: "sc-plan-step-copy" },
        el("strong", null, st.title),
        el("span", null, st.desc)
      )
    );
    return { node, dot };
  });

  const deck = el("div", {
    class: "sc-plan-sketch-deck" + (cardSpecs.length === 4 ? " is-four" : ""),
    "aria-hidden": "true",
  },
    ...cardSpecs.map((c, idx) =>
      el("div", { class: "sc-plan-sketch-card", style: { "--card-i": String(idx) } },
        el("div", { class: "sc-plan-sketch-head" },
          el("span", { class: "sc-plan-sketch-tag" }, c.tag),
          el("span", { class: "sc-plan-sketch-dot" })
        ),
        el("div", { class: "sc-plan-sketch-canvas" },
          createStoryboardSketchSvg(c.variant)
        ),
        el("div", { class: "sc-plan-sketch-foot" },
          el("span", { class: "sc-plan-sketch-sub" }, c.sub),
          el("span", { class: "sc-plan-skel-line" }),
          el("span", { class: "sc-plan-skel-line is-short" })
        )
      )
    )
  );

  const root = el("div", { class: "sc-thinking-card sc-plan-motion" },
    el("div", { class: "sc-plan-hero" },
      el("div", { class: "sc-plan-emblem", "aria-hidden": "true" },
        createSketchSpinnerSvg({ size: 42 })
      ),
      el("div", { class: "sc-plan-hero-copy" },
        el("h3", { class: "sc-plan-title" },
          isMultiSuite && safeCount >= 2
            ? `正在为你规划 ${safeCount} 页爆款图文分镜…`
            : "正在结合手绘风画风库构思画面方案…"
        ),
        el("div", { class: "sc-plan-meta" },
          engineLabel ? el("span", { class: "sc-plan-engine-pill" }, `✦ ${engineLabel}`) : null,
          elapsedEl
        )
      )
    ),
    shortPrompt
      ? el("blockquote", { class: "sc-plan-quote" }, `「${shortPrompt}」`)
      : null,
    el("div", { class: "sc-plan-steps", role: "list", "aria-label": "规划进度" },
      ...stepNodes.map((s) => s.node)
    ),
    deck
  );

  const thresholds = [0, 3, 7, 12];
  let lastStage = -1;
  const sync = () => {
    const sec = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
    elapsedEl.textContent = `已构思 ${sec}s`;
    let cur = 0;
    for (let i = 0; i < thresholds.length; i++) {
      if (sec >= thresholds[i]) cur = i;
    }
    if (cur !== lastStage) {
      lastStage = cur;
      stepNodes.forEach(({ node, dot }, i) => {
        const done = i < cur;
        const active = i === cur;
        node.classList.toggle("is-done", done);
        node.classList.toggle("is-active", active);
        dot.textContent = done ? "✓" : String(i + 1);
      });
    }
  };

  sync();
  const timer = setInterval(() => {
    if (!root.isConnected) {
      clearInterval(timer);
      return;
    }
    sync();
  }, 500);

  return {
    el: root,
    destroy() {
      clearInterval(timer);
    },
  };
}
