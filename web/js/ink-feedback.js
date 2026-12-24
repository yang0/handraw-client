// Hand-drawn local micro-feedback anchored near the interacted button (#846).
// Replaces redundant bottom-right toasts for instant UI actions with a warm
// rice-paper stamp, animated vermilion brush stroke, and subtle button ink ring.
// Honors prefers-reduced-motion: reduce.

const SVG_NS = "http://www.w3.org/2000/svg";
const INTERACT_SELECTOR = 'button, [role="button"], [role="menuitem"], a, summary, label, input[type="checkbox"], input[type="radio"], select, .btn, .chip, .tab, .pill';

let trackerInstalled = false;
let lastInteract = null; // { el, rect, x, y, ts }
const activeByAnchor = new WeakMap();
const activeFloating = new Set();

function svgNode(tag, attrs = {}) {
  const n = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v != null) n.setAttribute(k, String(v));
  }
  return n;
}

function validRect(r) {
  return Boolean(r && Number.isFinite(r.left) && Number.isFinite(r.top) && (r.width > 0 || r.height > 0));
}

function cloneRect(r) {
  return {
    left: r.left,
    top: r.top,
    right: r.right,
    bottom: r.bottom,
    width: r.width,
    height: r.height,
  };
}

function resolveInteractiveTarget(raw) {
  if (!(raw instanceof Element)) return null;
  return raw.closest(INTERACT_SELECTOR) || raw;
}

function recordInteraction(target, clientX = null, clientY = null) {
  const el = resolveInteractiveTarget(target);
  if (!el) return;
  let rect = null;
  try {
    const r = el.getBoundingClientRect();
    if (validRect(r)) rect = cloneRect(r);
  } catch {}
  if (!rect && Number.isFinite(clientX) && Number.isFinite(clientY)) {
    rect = { left: clientX - 12, top: clientY - 12, right: clientX + 12, bottom: clientY + 12, width: 24, height: 24 };
  }
  if (!rect) return;
  lastInteract = {
    el,
    rect,
    x: Number.isFinite(clientX) ? clientX : rect.left + rect.width / 2,
    y: Number.isFinite(clientY) ? clientY : rect.top + rect.height / 2,
    ts: Date.now(),
  };
}

export function initInkInteractionTracker() {
  if (trackerInstalled || typeof document === "undefined") return;
  trackerInstalled = true;
  document.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 && e.pointerType === "mouse") return;
    recordInteraction(e.target, e.clientX, e.clientY);
  }, { capture: true, passive: true });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const active = document.activeElement;
    if (active && active !== document.body && active !== document.documentElement) {
      recordInteraction(active);
    }
  }, { capture: true, passive: true });
}

function getTopFeedbackHost() {
  if (typeof document === "undefined") return null;
  const openDialogs = Array.from(document.querySelectorAll("dialog[open]"));
  for (let i = openDialogs.length - 1; i >= 0; i--) {
    const d = openDialogs[i];
    if (d && d.isConnected) return d;
  }
  return document.body || document.documentElement;
}

function ensureFeedbackLayer() {
  const host = getTopFeedbackHost();
  if (!host) return null;
  let layer = document.getElementById("ink-feedback-layer");
  if (!layer) {
    layer = document.createElement("div");
    layer.id = "ink-feedback-layer";
    layer.className = "hm-ink-fb-layer";
    layer.setAttribute("aria-live", "polite");
    layer.setAttribute("aria-atomic", "true");
  }
  if (layer.parentElement !== host) {
    host.appendChild(layer);
  }
  return layer;
}

function buildHandDrawnIcon(kind) {
  const k = String(kind || "check").toLowerCase();
  if (k === "none") return null;
  const svg = svgNode("svg", {
    class: "hm-ink-fb-icon",
    viewBox: "0 0 20 20",
    width: "15",
    height: "15",
    "aria-hidden": "true",
  });
  if (k === "copy") {
    svg.appendChild(svgNode("path", {
      d: "M7.2 6.2 H15.4 Q16.6 6.2 16.5 7.5 L16.3 15.8 Q16.3 16.8 15.1 16.8 L7.4 16.7 Q6.3 16.6 6.4 15.4 L6.5 7.2 Q6.5 6.2 7.2 6.2 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-soft",
    }));
    svg.appendChild(svgNode("path", {
      d: "M4.1 13.4 L3.9 4.5 Q3.9 3.3 5.2 3.3 L13.1 3.4",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-soft",
    }));
    svg.appendChild(svgNode("path", {
      d: "M8.8 11.4 Q10.3 13.0 11.1 13.6 Q12.8 10.6 14.9 8.8",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main",
    }));
  } else if (k === "heart") {
    svg.appendChild(svgNode("path", {
      d: "M10.1 16.4 C7.1 14.0 3.3 11.1 3.5 7.4 C3.6 5.1 5.4 3.8 7.3 4.0 C8.6 4.1 9.5 4.9 10.0 6.0 C10.6 4.8 11.7 3.9 13.0 3.9 C15.0 3.9 16.6 5.3 16.5 7.6 C16.4 11.2 12.8 14.0 10.1 16.4 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main hm-ink-fb-fill-soft",
    }));
  } else if (k === "star") {
    svg.appendChild(svgNode("path", {
      d: "M10.1 2.8 L12.2 7.2 L17.0 7.8 L13.4 11.1 L14.4 15.9 L10.0 13.5 L5.6 15.8 L6.6 11.0 L3.1 7.7 L7.9 7.1 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main hm-ink-fb-fill-soft",
    }));
  } else if (k === "pin") {
    svg.appendChild(svgNode("path", {
      d: "M12.8 3.6 L16.4 7.2 L13.4 10.2 L13.8 12.4 L10.8 12.0 L7.6 8.8 L9.8 8.4 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main hm-ink-fb-fill-soft",
    }));
    svg.appendChild(svgNode("path", {
      d: "M9.0 10.8 L4.1 15.9",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main",
    }));
  } else if (k === "lock") {
    svg.appendChild(svgNode("path", {
      d: "M6.8 9.0 V6.8 C6.8 4.6 8.2 3.4 10.0 3.4 C11.8 3.4 13.2 4.6 13.2 6.8 V9.0",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-soft",
    }));
    svg.appendChild(svgNode("path", {
      d: "M5.1 9.2 H14.9 Q15.8 9.2 15.7 10.3 L15.5 15.4 Q15.4 16.5 14.3 16.5 H5.6 Q4.5 16.5 4.5 15.4 L4.4 10.2 Q4.4 9.2 5.1 9.2 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main hm-ink-fb-fill-soft",
    }));
  } else if (k === "spark") {
    svg.appendChild(svgNode("path", {
      d: "M10 2.6 Q10.8 8.6 17.2 10 Q10.8 11.4 10 17.4 Q9.2 11.4 2.8 10 Q9.2 8.6 10 2.6 Z",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main hm-ink-fb-fill-soft",
    }));
  } else {
    // Organic calligraphy checkmark
    svg.appendChild(svgNode("path", {
      d: "M3.4 10.2 Q6.7 13.8 8.1 14.8 Q11.5 8.5 16.8 4.4",
      class: "hm-ink-fb-stroke hm-ink-fb-stroke-main",
    }));
  }
  return svg;
}

function buildSparkBurst() {
  const svg = svgNode("svg", {
    class: "hm-ink-fb-sparks",
    viewBox: "0 0 28 24",
    width: "24",
    height: "20",
    "aria-hidden": "true",
  });
  svg.appendChild(svgNode("path", { d: "M4 17 Q9 12 13 6", class: "hm-ink-fb-spark-line" }));
  svg.appendChild(svgNode("path", { d: "M10 20 Q16 16 23 13", class: "hm-ink-fb-spark-line" }));
  svg.appendChild(svgNode("path", { d: "M16 10 Q21 7 25 4", class: "hm-ink-fb-spark-line" }));
  return svg;
}

function buildSketchUnderline() {
  const svg = svgNode("svg", {
    class: "hm-ink-fb-underline",
    viewBox: "0 0 100 7",
    preserveAspectRatio: "none",
    "aria-hidden": "true",
  });
  svg.appendChild(svgNode("path", {
    d: "M 3 4.6 Q 28 1.5 54 4.3 T 97 3.2",
    class: "hm-ink-fb-underline-path",
  }));
  return svg;
}

function resolveAnchorTarget(explicitAnchor) {
  if (explicitAnchor instanceof Element) {
    try {
      const r = explicitAnchor.getBoundingClientRect();
      if (validRect(r)) return { el: explicitAnchor, rect: cloneRect(r) };
    } catch {}
  }
  const now = Date.now();
  if (lastInteract && now - lastInteract.ts <= 3500) {
    if (lastInteract.el && lastInteract.el.isConnected) {
      try {
        const r = lastInteract.el.getBoundingClientRect();
        if (validRect(r)) return { el: lastInteract.el, rect: cloneRect(r) };
      } catch {}
    }
    if (validRect(lastInteract.rect)) {
      return { el: null, rect: lastInteract.rect };
    }
  }
  if (typeof document !== "undefined") {
    const active = document.activeElement;
    if (active instanceof Element && active !== document.body && active !== document.documentElement) {
      try {
        const r = active.getBoundingClientRect();
        if (validRect(r)) return { el: active, rect: cloneRect(r) };
      } catch {}
    }
  }
  return null;
}

/**
 * Briefly pulse a warm vermilion hand-drawn ink halo on the interacted button.
 */
export function pulseAnchor(anchorEl = null, tone = "ink") {
  const resolved = resolveAnchorTarget(anchorEl);
  const el = resolved?.el;
  if (!el || !el.isConnected) return false;
  const cls = tone === "muted" ? "is-ink-confirmed-muted" : "is-ink-confirmed";
  el.classList.remove("is-ink-confirmed", "is-ink-confirmed-muted");
  try { void el.offsetWidth; } catch {}
  el.classList.add(cls);
  const prevTimer = Number(el.dataset?.inkPulseTimer || 0);
  if (prevTimer) window.clearTimeout(prevTimer);
  const tid = window.setTimeout(() => {
    el.classList.remove("is-ink-confirmed", "is-ink-confirmed-muted");
    if (el.dataset) delete el.dataset.inkPulseTimer;
  }, 520);
  if (el.dataset) el.dataset.inkPulseTimer = String(tid);
  return true;
}

/**
 * Show a lightweight hand-drawn ink micro-feedback pill anchored near the clicked button.
 * @param {string} text Short confirmation label (e.g. "已复制", "已保存", "已收藏")
 * @param {object} [opts]
 * @param {Element} [opts.anchor] Explicit button/control element (auto-detected if omitted)
 * @param {"ink"|"seal"|"muted"} [opts.tone="ink"] Visual palette tone
 * @param {"check"|"copy"|"heart"|"star"|"pin"|"lock"|"spark"|"none"} [opts.icon="check"] Hand-drawn icon
 * @param {number} [opts.duration] Visible duration in ms (default 1350–1750ms)
 */
export function inkFeedback(text, opts = {}) {
  initInkInteractionTracker();
  const clean = String(text || "").trim().replace(/^[✓✔✅♥★📌🔒🔓✨🎨📋🧹🗑📥🚀⚡]+\s*/, "");
  if (!clean) return null;
  const layer = ensureFeedbackLayer();
  if (!layer) return null;

  const tone = opts.tone === "seal" ? "seal" : (opts.tone === "muted" ? "muted" : "ink");
  const icon = opts.icon || (tone === "muted" ? "none" : "check");
  const resolved = resolveAnchorTarget(opts.anchor || null);

  if (resolved?.el) {
    pulseAnchor(resolved.el, tone);
    const prev = activeByAnchor.get(resolved.el);
    if (prev && prev.isConnected) {
      prev.remove();
      activeFloating.delete(prev);
    }
  } else if (resolved?.rect) {
    // Deduplicate overlapping pills near the same coordinates.
    const cx = resolved.rect.left + resolved.rect.width / 2;
    const cy = resolved.rect.top + resolved.rect.height / 2;
    for (const node of Array.from(activeFloating)) {
      const nx = Number(node.dataset?.inkCx || -9999);
      const ny = Number(node.dataset?.inkCy || -9999);
      if (Math.hypot(cx - nx, cy - ny) < 36) {
        node.remove();
        activeFloating.delete(node);
      }
    }
  }

  const chip = document.createElement("div");
  chip.className = `hm-ink-fb is-tone-${tone}`;
  chip.setAttribute("role", "status");

  const iconEl = buildHandDrawnIcon(icon);
  if (iconEl) chip.appendChild(iconEl);

  const labelEl = document.createElement("span");
  labelEl.className = "hm-ink-fb-text";
  labelEl.textContent = clean;
  chip.appendChild(labelEl);

  chip.appendChild(buildSketchUnderline());
  if (tone !== "muted") {
    chip.appendChild(buildSparkBurst());
  }

  layer.appendChild(chip);

  const vw = window.innerWidth || 1280;
  const vh = window.innerHeight || 800;
  const chipRect = chip.getBoundingClientRect();
  const cw = chipRect.width || 96;
  const ch = chipRect.height || 30;

  let left;
  let top;
  let placedBelow = false;

  if (resolved?.rect) {
    const r = resolved.rect;
    const cx = r.left + r.width / 2;
    const cy = r.top + r.height / 2;
    chip.dataset.inkCx = String(Math.round(cx));
    chip.dataset.inkCy = String(Math.round(cy));
    left = cx - cw / 2;
    if (r.top >= ch + 18) {
      top = r.top - ch - 10;
    } else if (r.bottom + ch + 18 <= vh) {
      top = r.bottom + 10;
      placedBelow = true;
    } else {
      top = Math.max(12, Math.min(vh - ch - 12, r.top - ch - 8));
    }
  } else {
    // Graceful top-center fallback if triggered without a pointer/keyboard anchor
    left = (vw - cw) / 2;
    top = 56;
    placedBelow = true;
  }

  left = Math.max(12, Math.min(vw - cw - 12, left));
  top = Math.max(10, Math.min(vh - ch - 10, top));
  chip.style.left = `${Math.round(left)}px`;
  chip.style.top = `${Math.round(top)}px`;
  if (placedBelow) chip.classList.add("is-below");

  if (resolved?.el) activeByAnchor.set(resolved.el, chip);
  activeFloating.add(chip);

  // Trigger enter animation on next frame
  window.requestAnimationFrame(() => {
    if (chip.isConnected) chip.classList.add("is-visible");
  });

  const baseDur = Number(opts.duration) > 0
    ? Number(opts.duration)
    : Math.max(1350, Math.min(2000, 1050 + clean.length * 45));

  window.setTimeout(() => {
    if (!chip.isConnected) return;
    chip.classList.remove("is-visible");
    chip.classList.add("is-leaving");
    window.setTimeout(() => {
      chip.remove();
      activeFloating.delete(chip);
    }, 260);
  }, baseDur);

  return chip;
}

if (typeof document !== "undefined") {
  initInkInteractionTracker();
}
