// Hand-drawn editorial SVG progress overlay & inline stage loader (#878).
// Uses warm rice-paper cards, animated ink-brush strokes, a carved vermilion
// editorial chop seal, and phased plain-Chinese progress steps for long AI work.
// Strictly honors prefers-reduced-motion: reduce via CSS.

const SVG_NS = "http://www.w3.org/2000/svg";

function svgEl(tag, attrs = {}) {
  const n = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v != null) n.setAttribute(k, String(v));
  }
  return n;
}

export function buildHandrawBrushSceneSVG(sealChar = "墨") {
  const svg = svgEl("svg", {
    class: "hl-scene-svg",
    viewBox: "0 0 180 116",
    width: "168",
    height: "108",
    fill: "none",
    "aria-hidden": "true",
  });

  // Soft warm paper sheet with organic hand-sketched outline
  svg.appendChild(svgEl("path", {
    d: "M24 20 Q88 15 148 19 Q153 58 149 95 Q88 100 22 96 Q18 58 24 20 Z",
    class: "hl-paper-fill",
  }));
  svg.appendChild(svgEl("path", {
    d: "M24 20 Q88 15 148 19 Q153 58 149 95 Q88 100 22 96 Q18 58 24 20 Z",
    class: "hl-paper-outline",
  }));

  // Subtle folded top-right paper corner
  svg.appendChild(svgEl("path", {
    d: "M132 18 L149 34 L133 34 Z",
    class: "hl-paper-fold",
  }));

  // Three animated ink calligraphy strokes drawing on paper
  svg.appendChild(svgEl("path", {
    d: "M38 40 Q62 36 86 40 T124 38",
    class: "hl-ink-line hl-ink-line-1",
  }));
  svg.appendChild(svgEl("path", {
    d: "M38 57 Q68 53 96 57 T134 55",
    class: "hl-ink-line hl-ink-line-2",
  }));
  svg.appendChild(svgEl("path", {
    d: "M38 74 Q58 71 78 75 T104 73",
    class: "hl-ink-line hl-ink-line-3",
  }));

  // Vermilion hand-drawn highlight swoosh under line 1
  svg.appendChild(svgEl("path", {
    d: "M37 45 Q66 42 96 45",
    class: "hl-vermilion-swoosh",
  }));

  // Carved vermilion editorial chop seal (朱砂印章)
  const sealGroup = svgEl("g", { class: "hl-seal-group" });
  sealGroup.appendChild(svgEl("rect", {
    x: "112",
    y: "64",
    width: "26",
    height: "26",
    rx: "4.5",
    class: "hl-seal-box",
  }));
  sealGroup.appendChild(svgEl("rect", {
    x: "115.2",
    y: "67.2",
    width: "19.6",
    height: "19.6",
    rx: "2.5",
    class: "hl-seal-inner",
  }));
  const txt = svgEl("text", {
    x: "125",
    y: "82",
    "text-anchor": "middle",
    class: "hl-seal-char",
  });
  txt.textContent = String(sealChar || "墨").slice(0, 1);
  sealGroup.appendChild(txt);
  svg.appendChild(sealGroup);

  // Gliding hand-drawn fountain brush / nib (毛笔/钢笔尖)
  const penGroup = svgEl("g", { class: "hl-pen-group" });
  penGroup.appendChild(svgEl("path", {
    d: "M108 42 L134 14 Q138 10 143 15 Q147 19 143 24 L117 51 Z",
    class: "hl-pen-body",
  }));
  penGroup.appendChild(svgEl("path", {
    d: "M108 42 L100 54 L117 51 Z",
    class: "hl-pen-nib",
  }));
  penGroup.appendChild(svgEl("circle", {
    cx: "100.5",
    cy: "53.5",
    r: "2.2",
    class: "hl-pen-inkdot",
  }));
  svg.appendChild(penGroup);

  // Subtle ink sparkle stars around the sheet
  svg.appendChild(svgEl("path", {
    d: "M162 28 Q163 33 168 34 Q163 35 162 40 Q161 35 156 34 Q161 33 162 28 Z",
    class: "hl-spark hl-spark-1",
  }));
  svg.appendChild(svgEl("path", {
    d: "M13 68 Q14 71.5 17.5 72.5 Q14 73.5 13 77 Q12 73.5 8.5 72.5 Q12 71.5 13 68 Z",
    class: "hl-spark hl-spark-2",
  }));

  return svg;
}

function buildStepIconSVG(state) {
  const svg = svgEl("svg", {
    class: `hl-step-svg is-${state}`,
    viewBox: "0 0 18 18",
    width: "16",
    height: "16",
    fill: "none",
    "aria-hidden": "true",
  });
  if (state === "done") {
    svg.appendChild(svgEl("circle", { cx: "9", cy: "9", r: "7.5", class: "hl-step-ring-done" }));
    svg.appendChild(svgEl("path", { d: "M5.4 9.2 L7.9 11.7 L12.8 6.5", class: "hl-step-check" }));
  } else if (state === "active") {
    svg.appendChild(svgEl("circle", { cx: "9", cy: "9", r: "7.2", class: "hl-step-ring-active" }));
    svg.appendChild(svgEl("circle", { cx: "9", cy: "9", r: "3.2", class: "hl-step-dot-active" }));
  } else {
    svg.appendChild(svgEl("circle", { cx: "9", cy: "9", r: "6.8", class: "hl-step-ring-wait" }));
  }
  return svg;
}

/**
 * Mount a warm rice-paper hand-drawn SVG loader inside `host`.
 * @param {HTMLElement} host Container element (overlay requires positioned container; inline appends in flow)
 * @param {object} opts
 * @param {string} opts.title Main heading
 * @param {string} [opts.subtitle] Plain-language hint
 * @param {string} [opts.sealText="墨"] Single Chinese character on the vermilion chop seal
 * @param {Array<string|{label:string, durationMs?:number}>} [opts.steps] Ordered phases
 * @param {boolean} [opts.inline=false] Render as inline warm card instead of full overlay
 * @param {boolean} [opts.compact=false] Compact horizontal variant
 */
export function createHandrawLoaderOverlay(host, opts = {}) {
  const steps = (Array.isArray(opts.steps) && opts.steps.length ? opts.steps : [
    { label: "正在研墨读取内容…", durationMs: 2600 },
    { label: "结合社媒数据与规则深度分析…", durationMs: 4200 },
    { label: "整理白话结论与建议…", durationMs: 5000 },
  ]).map((s) => (typeof s === "string" ? { label: s, durationMs: 3200 } : { label: s.label || "", durationMs: Number(s.durationMs || 3200) }));

  let curStep = 0;
  let destroyed = false;
  let prevPosition = "";
  const startedAt = Date.now();
  const timers = [];

  const root = document.createElement("div");
  root.className = "hl-loader-root" + (opts.inline ? " is-inline" : " is-overlay") + (opts.compact ? " is-compact" : "");
  root.setAttribute("role", "status");
  root.setAttribute("aria-live", "polite");

  const card = document.createElement("div");
  card.className = "hl-loader-card";

  const visualWrap = document.createElement("div");
  visualWrap.className = "hl-loader-visual";
  visualWrap.appendChild(buildHandrawBrushSceneSVG(opts.sealText || "墨"));

  const copyWrap = document.createElement("div");
  copyWrap.className = "hl-loader-copy";

  const headRow = document.createElement("div");
  headRow.className = "hl-loader-head";
  const titleEl = document.createElement("strong");
  titleEl.className = "hl-loader-title";
  titleEl.textContent = String(opts.title || "AI 正在为你细心审稿…");
  const timerEl = document.createElement("span");
  timerEl.className = "hl-loader-timer";
  timerEl.textContent = "已用 0s";
  headRow.append(titleEl, timerEl);

  const subEl = document.createElement("p");
  subEl.className = "hl-loader-sub";
  subEl.textContent = String(opts.subtitle || "正在结合原文与社媒数据逐条分析，请稍候片刻");

  const stepList = document.createElement("div");
  stepList.className = "hl-loader-steps";

  const renderSteps = () => {
    stepList.textContent = "";
    steps.forEach((st, idx) => {
      const state = idx < curStep ? "done" : (idx === curStep ? "active" : "wait");
      const row = document.createElement("div");
      row.className = `hl-loader-step is-${state}`;
      row.appendChild(buildStepIconSVG(state));
      const lbl = document.createElement("span");
      lbl.textContent = st.label;
      row.appendChild(lbl);
      stepList.appendChild(row);
    });
  };
  renderSteps();

  copyWrap.append(headRow, subEl, stepList);
  card.append(visualWrap, copyWrap);
  root.appendChild(card);

  if (host) {
    if (!opts.inline) {
      const cs = window.getComputedStyle(host);
      if (cs.position === "static") {
        prevPosition = host.style.position;
        host.style.position = "relative";
      }
    }
    host.appendChild(root);
  }

  // Live elapsed timer
  const tickId = window.setInterval(() => {
    if (destroyed) return;
    const sec = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
    timerEl.textContent = `已用 ${sec}s`;
  }, 1000);

  // Smooth phased step progression (stops on last step until real response completes)
  let accMs = 0;
  for (let i = 1; i < steps.length; i++) {
    accMs += steps[i - 1].durationMs;
    const targetIdx = i;
    const tid = window.setTimeout(() => {
      if (destroyed) return;
      if (curStep < targetIdx) {
        curStep = targetIdx;
        renderSteps();
      }
    }, accMs);
    timers.push(tid);
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    window.clearInterval(tickId);
    timers.forEach((t) => window.clearTimeout(t));
    root.remove();
    if (host && !opts.inline && prevPosition !== undefined && host.style.position === "relative" && prevPosition === "") {
      host.style.position = "";
    }
  }

  return {
    el: root,
    setStep(idx, customLabel = "") {
      if (destroyed) return;
      curStep = Math.max(0, Math.min(steps.length, Number(idx) || 0));
      if (customLabel && steps[curStep]) steps[curStep].label = customLabel;
      renderSteps();
    },
    setMessage(msg) {
      if (destroyed) return;
      subEl.textContent = String(msg || "");
    },
    finish(doneText = "") {
      if (destroyed) return;
      curStep = steps.length;
      if (doneText) titleEl.textContent = doneText;
      renderSteps();
    },
    destroy,
  };
}
