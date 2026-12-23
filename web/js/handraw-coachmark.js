// Reusable hand-drawn annotation coachmark & multi-step interactive tour engine.
// Visual grammar adapted from handraw-mark (E:\projectHome\handraw-mark):
// vermilion ink (#C93B2B), two-pass organic contours with corner pen flicks,
// curved sketchy arrow with filled arrowhead, and warm cotton sticky-paper note.

const SVG_NS = "http://www.w3.org/2000/svg";
const DEFAULT_COLOR = "#C93B2B";
let activeHandle = null;
let coachSeq = 0;

function seededRand(seed, idx) {
  const x = Math.sin((seed || 1337) * 12.9898 + idx * 78.233) * 43758.5453;
  return x - Math.floor(x);
}

function hexToRgba(hex, alpha) {
  const clean = String(hex || DEFAULT_COLOR).replace("#", "").trim();
  let r = 201, g = 59, b = 43;
  if (clean.length === 3) {
    r = parseInt(clean[0] + clean[0], 16);
    g = parseInt(clean[1] + clean[1], 16);
    b = parseInt(clean[2] + clean[2], 16);
  } else if (clean.length >= 6) {
    r = parseInt(clean.slice(0, 2), 16);
    g = parseInt(clean.slice(2, 4), 16);
    b = parseInt(clean.slice(4, 6), 16);
  }
  return `rgba(${r}, ${g}, ${b}, ${alpha})`;
}

function svgEl(tag, attrs = {}) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v != null) node.setAttribute(k, String(v));
  }
  return node;
}

function f(n) {
  return Number(n).toFixed(1);
}

// Deterministic organic hand-inked rounded rect SVG path matching handraw-mark's traceOrganicRect.
function organicRectPath(x, y, w, h, r, seed, wobble) {
  const rad = Math.min(r, w / 2, h / 2);
  const wb = Math.max(0, Math.min(3.8, wobble || 0));
  const j = (i, scale = 1) => (seededRand(seed, i) - 0.5) * 2 * wb * scale;

  const rTL = Math.max(2, Math.min(w / 2, h / 2, rad + j(11, 0.7)));
  const rTR = Math.max(2, Math.min(w / 2, h / 2, rad + j(12, 0.7)));
  const rBR = Math.max(2, Math.min(w / 2, h / 2, rad + j(13, 0.7)));
  const rBL = Math.max(2, Math.min(w / 2, h / 2, rad + j(14, 0.7)));

  const x0 = x + j(1, 0.42);
  const y0 = y + j(2, 0.42);
  const x1 = x + w + j(3, 0.42);
  const y1 = y + h + j(4, 0.42);

  const seg = (ax, ay, bx, by, segSeed) => {
    const len = Math.hypot(bx - ax, by - ay);
    if (len < 24 || wb < 0.15) return `L ${f(bx)} ${f(by)}`;
    const nx = -(by - ay) / len;
    const ny = (bx - ax) / len;
    const steps = len > 180 ? 3 : 2;
    let out = "";
    let px = ax, py = ay;
    for (let s = 1; s <= steps; s++) {
      const t = s / steps;
      const ex = ax + (bx - ax) * t + (s < steps ? nx * j(segSeed + s * 3, 0.72) : 0);
      const ey = ay + (by - ay) * t + (s < steps ? ny * j(segSeed + s * 3 + 1, 0.72) : 0);
      const cx = (px + ex) / 2 + nx * j(segSeed + s * 3 + 2, 1.0);
      const cy = (py + ey) / 2 + ny * j(segSeed + s * 3 + 5, 1.0);
      out += ` Q ${f(cx)} ${f(cy)} ${f(ex)} ${f(ey)}`;
      px = ex;
      py = ey;
    }
    return out;
  };

  return [
    `M ${f(x0 + rTL)} ${f(y0)}`,
    seg(x0 + rTL, y0, x1 - rTR, y0, 20),
    `Q ${f(x1 + j(51, 0.35))} ${f(y0 + j(52, 0.35))} ${f(x1)} ${f(y0 + rTR)}`,
    seg(x1, y0 + rTR, x1, y1 - rBR, 40),
    `Q ${f(x1 + j(53, 0.35))} ${f(y1 + j(54, 0.35))} ${f(x1 - rBR)} ${f(y1)}`,
    seg(x1 - rBR, y1, x0 + rBL, y1, 60),
    `Q ${f(x0 + j(55, 0.35))} ${f(y1 + j(56, 0.35))} ${f(x0)} ${f(y1 - rBL)}`,
    seg(x0, y1 - rBL, x0, y0 + rTL, 80),
    `Q ${f(x0 + j(57, 0.35))} ${f(y0 + j(58, 0.35))} ${f(x0 + rTL)} ${f(y0)}`,
    "Z",
  ].join(" ");
}

function appendHandInkedRect(parent, x, y, w, h, r, color, lineWidth, seed, roughness, opts = {}) {
  const rough = Math.max(0.2, roughness == null ? 1.35 : roughness);
  const wb = Math.min(3.4, rough * 1.5);
  const group = svgEl("g");

  if (opts.fill) {
    group.appendChild(svgEl("path", {
      d: organicRectPath(x, y, w, h, r, seed, wb),
      fill: opts.fill,
      stroke: "none",
    }));
  }

  group.appendChild(svgEl("path", {
    d: organicRectPath(x, y, w, h, r, seed, wb),
    fill: "none",
    stroke: color,
    "stroke-width": f(lineWidth),
    "stroke-linecap": "round",
    "stroke-linejoin": "round",
    class: opts.animate ? "hm-coach-draw" : "",
  }));

  if (rough >= 0.45) {
    const off = Math.min(2.1, 0.7 + rough * 0.5);
    const dx = (seededRand(seed, 91) - 0.5) * off;
    const dy = (seededRand(seed, 92) - 0.5) * off;
    group.appendChild(svgEl("path", {
      d: organicRectPath(x + dx, y + dy, w, h, r, seed + 19, wb * 1.15),
      fill: "none",
      stroke: hexToRgba(color, opts.echoAlpha || 0.42),
      "stroke-width": f(Math.max(1.1, lineWidth * 0.48)),
      "stroke-linecap": "round",
      "stroke-linejoin": "round",
    }));

    if (!opts.noOvershoot && w > 54 && h > 28) {
      const flick = Math.min(8.5, Math.max(4.5, lineWidth * 2.1));
      const rad = Math.min(r, w / 2, h / 2);
      const flickStroke = hexToRgba(color, 0.62);
      const flickW = f(Math.max(1.2, lineWidth * 0.55));
      group.appendChild(svgEl("path", {
        d: `M ${f(x + rad - flick * 0.45)} ${f(y + (seededRand(seed, 95) - 0.5) * 1.6)} Q ${f(x + rad + flick * 0.7)} ${f(y - 0.8)} ${f(x + rad + flick * 1.9)} ${f(y + (seededRand(seed, 96) - 0.5) * 1.4)}`,
        fill: "none",
        stroke: flickStroke,
        "stroke-width": flickW,
        "stroke-linecap": "round",
      }));
      group.appendChild(svgEl("path", {
        d: `M ${f(x + w - rad + flick * 0.35)} ${f(y + h + (seededRand(seed, 97) - 0.5) * 1.5)} Q ${f(x + w - rad - flick * 0.7)} ${f(y + h + 0.9)} ${f(x + w - rad - flick * 1.8)} ${f(y + h + (seededRand(seed, 98) - 0.5) * 1.3)}`,
        fill: "none",
        stroke: flickStroke,
        "stroke-width": flickW,
        "stroke-linecap": "round",
      }));
    }
  }

  parent.appendChild(group);
  return group;
}

function appendSketchUnderline(parent, x, y, w, h, color, lineWidth, seed, roughness) {
  const uy = y + h + 4;
  const g = svgEl("g");
  const j = (i) => (seededRand(seed, i) - 0.5) * 2 * Math.max(1.2, roughness * 1.4);
  g.appendChild(svgEl("path", {
    d: `M ${f(x - 3)} ${f(uy + j(1))} Q ${f(x + w / 2)} ${f(uy + j(2))} ${f(x + w + 3)} ${f(uy + j(3))}`,
    fill: "none",
    stroke: color,
    "stroke-width": f(lineWidth * 1.1),
    "stroke-linecap": "round",
    class: "hm-coach-draw",
  }));
  g.appendChild(svgEl("path", {
    d: `M ${f(x + 2)} ${f(uy + 5 + j(4))} Q ${f(x + w / 2)} ${f(uy + 4 + j(5))} ${f(x + w - 2)} ${f(uy + 5 + j(6))}`,
    fill: "none",
    stroke: hexToRgba(color, 0.52),
    "stroke-width": f(Math.max(1.2, lineWidth * 0.65)),
    "stroke-linecap": "round",
  }));
  parent.appendChild(g);
}

function appendSketchEllipse(parent, x, y, w, h, color, lineWidth, seed, roughness) {
  const cx = x + w / 2;
  const cy = y + h / 2;
  const rx = w / 2 + 8;
  const ry = h / 2 + 7;
  const j = (i) => (seededRand(seed, i) - 0.5) * 2 * Math.min(2.8, roughness * 1.4);
  const g = svgEl("g");
  const mk = (sOff, dx, dy) =>
    `M ${f(cx - rx + dx)} ${f(cy + dy + j(sOff + 1))} ` +
    `C ${f(cx - rx + dx)} ${f(cy - ry * 1.3 + dy + j(sOff + 2))}, ${f(cx + rx + dx)} ${f(cy - ry * 1.3 + dy + j(sOff + 3))}, ${f(cx + rx + dx)} ${f(cy + dy + j(sOff + 4))} ` +
    `C ${f(cx + rx + dx)} ${f(cy + ry * 1.3 + dy + j(sOff + 5))}, ${f(cx - rx + dx)} ${f(cy + ry * 1.3 + dy + j(sOff + 6))}, ${f(cx - rx + dx + 3)} ${f(cy + dy - 2 + j(sOff + 7))}`;
  g.appendChild(svgEl("path", {
    d: mk(10, 0, 0),
    fill: hexToRgba(color, 0.08),
    stroke: color,
    "stroke-width": f(lineWidth),
    "stroke-linecap": "round",
    class: "hm-coach-draw",
  }));
  g.appendChild(svgEl("path", {
    d: mk(30, 1.2, -0.8),
    fill: "none",
    stroke: hexToRgba(color, 0.42),
    "stroke-width": f(Math.max(1.1, lineWidth * 0.48)),
    "stroke-linecap": "round",
  }));
  parent.appendChild(g);
}

function rayBoxEdge(cx, cy, hx, hy, dx, dy) {
  if (Math.abs(dx) < 1e-6 && Math.abs(dy) < 1e-6) return { x: cx, y: cy };
  const tx = Math.abs(dx) > 1e-6 ? hx / Math.abs(dx) : Infinity;
  const ty = Math.abs(dy) > 1e-6 ? hy / Math.abs(dy) : Infinity;
  const t = Math.min(tx, ty);
  return { x: cx + dx * t, y: cy + dy * t };
}

function appendSketchArrow(parent, fromBox, toBox, color, seed) {
  const fcx = fromBox.x + fromBox.w / 2;
  const fcy = fromBox.y + fromBox.h / 2;
  const tcx = toBox.x + toBox.w / 2;
  const tcy = toBox.y + toBox.h / 2;

  const from = rayBoxEdge(fcx, fcy, fromBox.w / 2 + 5, fromBox.h / 2 + 5, tcx - fcx, tcy - fcy);
  const to = rayBoxEdge(tcx, tcy, toBox.w / 2 + 8, toBox.h / 2 + 8, fcx - tcx, fcy - tcy);

  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const dist = Math.hypot(dx, dy);
  if (dist < 14) return;

  const nx = -dy / dist;
  const ny = dx / dist;
  const bowDir = dx >= 0 ? -1 : 1;
  const bow = Math.min(34, Math.max(14, dist * 0.24)) * bowDir;
  const mx = (from.x + to.x) / 2 + nx * bow;
  const my = (from.y + to.y) / 2 + ny * bow;

  const g = svgEl("g");
  const primaryD = `M ${f(from.x)} ${f(from.y)} Q ${f(mx)} ${f(my)} ${f(to.x)} ${f(to.y)}`;
  g.appendChild(svgEl("path", {
    d: primaryD,
    fill: "none",
    stroke: color,
    "stroke-width": "3.1",
    "stroke-linecap": "round",
    class: "hm-coach-draw hm-coach-arrow-path",
  }));

  const j = (i) => (seededRand(seed + 77, i) - 0.5) * 2.2;
  g.appendChild(svgEl("path", {
    d: `M ${f(from.x + j(1))} ${f(from.y + j(2))} Q ${f(mx + j(3) * 1.4)} ${f(my + j(4) * 1.4)} ${f(to.x + j(5) * 0.5)} ${f(to.y + j(6) * 0.5)}`,
    fill: "none",
    stroke: hexToRgba(color, 0.36),
    "stroke-width": "1.35",
    "stroke-linecap": "round",
  }));

  const angle = Math.atan2(to.y - my, to.x - mx);
  const headLen = Math.min(18, Math.max(13, dist * 0.16));
  const spread = 0.5;
  const x1 = to.x - headLen * Math.cos(angle - spread);
  const y1 = to.y - headLen * Math.sin(angle - spread);
  const x2 = to.x - headLen * Math.cos(angle + spread);
  const y2 = to.y - headLen * Math.sin(angle + spread);

  // Hand-drawn filled arrowhead matching handraw-mark's sketch-filled tip.
  const headPts = `${f(to.x)},${f(to.y)} ${f(x1)},${f(y1)} ${f(x2)},${f(y2)}`;
  g.appendChild(svgEl("polygon", {
    points: headPts,
    fill: color,
    stroke: color,
    "stroke-width": "1.6",
    "stroke-linejoin": "round",
    class: "hm-coach-arrow-head",
  }));

  parent.appendChild(g);
}

function resolveTargetEl(target) {
  if (!target) return null;
  if (typeof target === "function") return target();
  if (typeof target === "string") return document.querySelector(target);
  return target instanceof Element ? target : null;
}

function pickNotePosition(tRect, noteW, noteH, preferred) {
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const pad = 16;
  const gapX = 56;
  const gapY = 58;
  const cx = tRect.left + tRect.width / 2;
  const cy = tRect.top + tRect.height / 2;

  const fits = (side) => {
    if (side === "bottom") return vh - tRect.bottom >= noteH + gapY + pad;
    if (side === "top") return tRect.top >= noteH + gapY + pad;
    if (side === "right") return vw - tRect.right >= noteW + gapX + pad;
    if (side === "left") return tRect.left >= noteW + gapX + pad;
    return false;
  };

  let side = preferred && preferred !== "auto" && fits(preferred) ? preferred : "";
  if (!side) {
    const order = ["bottom", "top", "left", "right"];
    side = order.find(fits) || "bottom";
  }

  let left = 0, top = 0;
  if (side === "bottom") {
    left = cx - noteW * 0.35;
    top = tRect.bottom + gapY;
  } else if (side === "top") {
    left = cx - noteW * 0.35;
    top = tRect.top - gapY - noteH;
  } else if (side === "right") {
    left = tRect.right + gapX;
    top = cy - noteH * 0.35;
  } else {
    left = tRect.left - gapX - noteW;
    top = cy - noteH * 0.35;
  }

  left = Math.max(pad, Math.min(vw - noteW - pad, left));
  top = Math.max(pad, Math.min(vh - noteH - pad, top));
  return { left, top, side };
}

function mountHost() {
  const openDialogs = Array.from(document.querySelectorAll("dialog[open]"));
  return openDialogs.length ? openDialogs[openDialogs.length - 1] : document.body;
}

export function resetHandrawCoachmark(onceKey) {
  if (!onceKey) return;
  try { localStorage.removeItem(onceKey); } catch {}
}

export function dismissActiveCoachmark(reason = "replace") {
  if (activeHandle) {
    const h = activeHandle;
    activeHandle = null;
    h.close(reason);
  }
}

export function showHandrawCoachmark(opts = {}) {
  const {
    target,
    title = "",
    text = "",
    stepNumber = 0,
    stepLabel = "",
    color = DEFAULT_COLOR,
    placement = "auto",
    closeLabel = "知道了",
    prevLabel = "上一步",
    nextLabel = "",
    showPrev = false,
    showSkip = false,
    skipLabel = "跳过教程",
    dismissOnOutside = true,
    dismissOnTarget = true,
    dismissOnEscape = true,
    onceKey = "",
    force = false,
    highlightKind = "round",
    roughness = 1.35,
    onPrev = null,
    onNext = null,
    onSkip = null,
    onClose = null,
  } = opts;

  if (onceKey && !force) {
    try {
      if (localStorage.getItem(onceKey) === "1") return null;
    } catch {}
  }

  const targetEl = resolveTargetEl(target);
  if (!targetEl || !targetEl.isConnected) return null;

  dismissActiveCoachmark("replace");

  const seed = 1000 + (++coachSeq) * 97;
  const maskId = `hm-coach-mask-${coachSeq}`;
  const paperGradId = `hm-coach-paper-${coachSeq}`;
  let closed = false;
  let rafId = 0;

  const root = document.createElement("div");
  root.className = "hm-coach-root";
  root.setAttribute("role", "dialog");
  root.setAttribute("aria-modal", "false");
  if (title) root.setAttribute("aria-label", title);

  const svg = svgEl("svg", { class: "hm-coach-svg", "aria-hidden": "true" });
  const defs = svgEl("defs");
  const mask = svgEl("mask", { id: maskId });
  const maskBg = svgEl("rect", { x: "0", y: "0", width: "100%", height: "100%", fill: "white" });
  const maskHole = svgEl("rect", { fill: "black", rx: "10", ry: "10" });
  mask.append(maskBg, maskHole);
  const paperGrad = svgEl("linearGradient", { id: paperGradId, x1: "0", y1: "0", x2: "0", y2: "1" });
  paperGrad.append(
    svgEl("stop", { offset: "0%", "stop-color": "#FFFDF8" }),
    svgEl("stop", { offset: "100%", "stop-color": "#FFF5DF" }),
  );
  defs.append(mask, paperGrad);

  const veil = svgEl("rect", {
    x: "0", y: "0", width: "100%", height: "100%",
    fill: "rgba(38, 28, 20, 0.13)",
    mask: `url(#${maskId})`,
    class: "hm-coach-veil",
  });
  const inkLayer = svgEl("g", { class: "hm-coach-ink-layer" });
  svg.append(defs, veil, inkLayer);

  const note = document.createElement("div");
  note.className = "hm-coach-note";
  const tiltDeg = ((seededRand(seed, 7) - 0.5) * 1.4).toFixed(2);
  note.style.setProperty("--hm-tilt", `${tiltDeg}deg`);
  note.style.setProperty("--hm-accent", color);

  const noteSvg = svgEl("svg", { class: "hm-coach-note-bg", "aria-hidden": "true" });
  const noteContent = document.createElement("div");
  noteContent.className = "hm-coach-note-content";

  const closeIcon = document.createElement("button");
  closeIcon.type = "button";
  closeIcon.className = "hm-coach-close";
  closeIcon.setAttribute("aria-label", "关闭提示");
  closeIcon.textContent = "×";
  closeIcon.addEventListener("click", (e) => {
    e.stopPropagation();
    close("close");
  });

  if (stepNumber > 0) {
    const badge = document.createElement("div");
    badge.className = "hm-coach-step-badge";
    badge.textContent = String(stepNumber);
    note.appendChild(badge);
  }

  const head = document.createElement("div");
  head.className = "hm-coach-head";
  if (title) {
    const h = document.createElement("strong");
    h.className = "hm-coach-title";
    h.textContent = title;
    head.appendChild(h);
  }
  head.appendChild(closeIcon);
  noteContent.appendChild(head);

  if (text) {
    const p = document.createElement("div");
    p.className = "hm-coach-text";
    p.textContent = text;
    noteContent.appendChild(p);
  }

  const foot = document.createElement("div");
  foot.className = "hm-coach-foot";
  if (stepLabel) {
    const prog = document.createElement("span");
    prog.className = "hm-coach-progress";
    prog.textContent = stepLabel;
    foot.appendChild(prog);
  }
  const acts = document.createElement("div");
  acts.className = "hm-coach-acts";
  if (showSkip) {
    const skipBtn = document.createElement("button");
    skipBtn.type = "button";
    skipBtn.className = "hm-coach-btn is-ghost";
    skipBtn.textContent = skipLabel;
    skipBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      if (onSkip) onSkip();
      else close("skip");
    });
    acts.appendChild(skipBtn);
  }
  if (showPrev) {
    const prevBtn = document.createElement("button");
    prevBtn.type = "button";
    prevBtn.className = "hm-coach-btn";
    prevBtn.textContent = prevLabel;
    prevBtn.addEventListener("click", (e) => {
      e.stopPropagation();
      onPrev?.();
    });
    acts.appendChild(prevBtn);
  }
  const okBtn = document.createElement("button");
  okBtn.type = "button";
  okBtn.className = "hm-coach-btn is-primary";
  okBtn.textContent = nextLabel || closeLabel;
  okBtn.addEventListener("click", (e) => {
    e.stopPropagation();
    if (onNext) onNext();
    else close("confirm");
  });
  acts.appendChild(okBtn);
  foot.appendChild(acts);
  noteContent.appendChild(foot);

  note.append(noteSvg, noteContent);
  root.append(svg, note);
  mountHost().appendChild(root);

  const renderGeometry = () => {
    if (closed) return;
    const liveEl = resolveTargetEl(target);
    if (!liveEl || !liveEl.isConnected) {
      close("detached");
      return;
    }
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    svg.setAttribute("viewBox", `0 0 ${vw} ${vh}`);
    svg.setAttribute("width", String(vw));
    svg.setAttribute("height", String(vh));

    const tr = liveEl.getBoundingClientRect();
    const pad = 6;
    const tBox = {
      x: tr.left - pad,
      y: tr.top - pad,
      w: tr.width + pad * 2,
      h: tr.height + pad * 2,
    };

    maskHole.setAttribute("x", f(tBox.x));
    maskHole.setAttribute("y", f(tBox.y));
    maskHole.setAttribute("width", f(Math.max(0, tBox.w)));
    maskHole.setAttribute("height", f(Math.max(0, tBox.h)));

    const nRect = note.getBoundingClientRect();
    const nw = nRect.width || 280;
    const nh = nRect.height || 132;
    const pos = pickNotePosition(tr, nw, nh, placement);
    note.style.left = `${Math.round(pos.left)}px`;
    note.style.top = `${Math.round(pos.top)}px`;

    // Render organic cotton-paper note SVG border + offset zine shadow.
    const margin = 8;
    noteSvg.setAttribute("viewBox", `${-margin} ${-margin} ${nw + margin * 2} ${nh + margin * 2}`);
    noteSvg.style.left = `${-margin}px`;
    noteSvg.style.top = `${-margin}px`;
    noteSvg.style.width = `${nw + margin * 2}px`;
    noteSvg.style.height = `${nh + margin * 2}px`;
    while (noteSvg.firstChild) noteSvg.removeChild(noteSvg.firstChild);
    // Offset zine shadow
    noteSvg.appendChild(svgEl("path", {
      d: organicRectPath(4, 5, nw, nh, 12, seed + 41, Math.min(3.0, roughness * 1.35)),
      fill: hexToRgba(color, 0.16),
      stroke: "none",
    }));
    appendHandInkedRect(noteSvg, 0, 0, nw, nh, 12, color, 2.35, seed + 41, roughness, {
      fill: `url(#${paperGradId})`,
      echoAlpha: 0.4,
    });

    while (inkLayer.firstChild) inkLayer.removeChild(inkLayer.firstChild);
    if (highlightKind === "ellipse") {
      appendSketchEllipse(inkLayer, tBox.x, tBox.y, tBox.w, tBox.h, color, 2.6, seed + 3, roughness);
    } else if (highlightKind === "underline") {
      appendSketchUnderline(inkLayer, tr.left, tr.top, tr.width, tr.height, color, 2.8, seed + 3, roughness);
    } else {
      appendHandInkedRect(inkLayer, tBox.x, tBox.y, tBox.w, tBox.h, 10, color, 2.6, seed + 3, roughness, {
        fill: hexToRgba(color, 0.08),
        animate: true,
        echoAlpha: 0.45,
      });
    }

    const nBox = { x: pos.left, y: pos.top, w: nw, h: nh };
    appendSketchArrow(inkLayer, nBox, tBox, color, seed);
  };

  const scheduleRender = () => {
    if (rafId || closed) return;
    rafId = requestAnimationFrame(() => {
      rafId = 0;
      renderGeometry();
    });
  };

  const onPointerDown = (e) => {
    if (closed) return;
    if (note.contains(e.target)) return;
    const liveEl = resolveTargetEl(target);
    if (liveEl && liveEl.contains(e.target)) {
      if (dismissOnTarget) close("target");
      return;
    }
    if (dismissOnOutside) close("outside");
  };

  const onKeyDown = (e) => {
    if (closed || !dismissOnEscape) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close("escape");
    }
  };

  function close(reason = "close") {
    if (closed) return;
    closed = true;
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
    document.removeEventListener("pointerdown", onPointerDown, true);
    document.removeEventListener("keydown", onKeyDown, true);
    window.removeEventListener("resize", scheduleRender);
    window.removeEventListener("scroll", scheduleRender, true);
    if (onceKey && reason !== "replace" && reason !== "detached") {
      try { localStorage.setItem(onceKey, "1"); } catch {}
    }
    root.remove();
    if (activeHandle?.root === root) activeHandle = null;
    try { onClose?.(reason); } catch {}
  }

  // Defer outside-click listener one tick so the triggering click never immediately closes it.
  setTimeout(() => {
    if (closed) return;
    document.addEventListener("pointerdown", onPointerDown, true);
  }, 0);
  document.addEventListener("keydown", onKeyDown, true);
  window.addEventListener("resize", scheduleRender);
  window.addEventListener("scroll", scheduleRender, true);

  renderGeometry();
  requestAnimationFrame(() => {
    if (!closed) root.classList.add("is-visible");
  });

  const handle = { root, close, refresh: scheduleRender };
  activeHandle = handle;
  return handle;
}

export function startHandrawTour(steps = [], opts = {}) {
  const list = Array.isArray(steps) ? steps.filter(Boolean) : [];
  if (!list.length) return null;
  const {
    onceKey = "",
    force = false,
    color = DEFAULT_COLOR,
    onComplete = null,
    onCancel = null,
  } = opts;
  if (onceKey && !force) {
    try {
      if (localStorage.getItem(onceKey) === "1") return null;
    } catch {}
  }

  let idx = 0;
  let stopped = false;

  const finish = (completed) => {
    if (stopped) return;
    stopped = true;
    dismissActiveCoachmark("tour-end");
    if (onceKey) {
      try { localStorage.setItem(onceKey, "1"); } catch {}
    }
    if (completed) onComplete?.();
    else onCancel?.();
  };

  const showStep = (i) => {
    if (stopped) return;
    idx = Math.max(0, Math.min(list.length - 1, i));
    const step = list[idx];
    const isLast = idx === list.length - 1;
    const h = showHandrawCoachmark({
      ...step,
      color: step.color || color,
      stepNumber: step.stepNumber ?? (idx + 1),
      stepLabel: `${idx + 1} / ${list.length}`,
      showPrev: idx > 0,
      showSkip: !isLast,
      nextLabel: isLast ? (step.closeLabel || "完成") : (step.nextLabel || "下一步"),
      dismissOnOutside: false,
      dismissOnTarget: false,
      onPrev: () => showStep(idx - 1),
      onNext: () => (isLast ? finish(true) : showStep(idx + 1)),
      onSkip: () => finish(false),
      onClose: (reason) => {
        if (reason === "replace" || reason === "tour-end") return;
        finish(false);
      },
    });
    if (!h && !isLast) showStep(idx + 1);
  };

  showStep(0);
  return {
    stop: () => finish(false),
    goTo: (i) => showStep(i),
  };
}
