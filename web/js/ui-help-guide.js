// Live DOM UI Scanner & Hand-Drawn Interactive Help Guide Engine (#854).
// Works on BOTH pre-registered semantic anchors (`data-help-id`) AND any
// live interactive control on screen (`data-ai-ref="u1".."uN"`), so AI assistants
// can analyze arbitrary current views on the fly and annotate buttons/inputs with
// handraw-coachmark's sketchy ink borders, curved arrows, and cotton-paper notes.
import { dismissActiveCoachmark, showHandrawCoachmark, startHandrawTour } from "./handraw-coachmark.js";
import { openDiagramLightbox } from "./ui-help-diagram.js";
import { captureRealGuideSteps } from "./ui-real-capture.js";
import { el, toast } from "./api.js";

const VIEW_LABELS = {
  home: "首页",
  create: "生图工作台",
  comic: "有声漫",
  remix: "灵感复刻",
  canvas: "画布工作流",
  article: "文章创作",
  distill: "蒸馏工坊",
  works: "作品与历史",
  "asset-kits": "资产库",
  atlas: "画风与图型库",
  inspirations: "灵感库",
  viral: "爆款雷达",
  plugins: "插件与扩展",
  settings: "软件设置",
};

const INTERACTIVE_SELECTOR = [
  "[data-help-id]",
  "button",
  '[role="button"]',
  '[role="tab"]',
  "a.nav-item",
  'input:not([type="hidden"])',
  "textarea",
  "select",
  "summary",
  ".preset-card",
  ".pc-preset-card",
  ".pc-node-head",
  ".ns-mode-btn",
].join(", ");

const lastSnapshotMeta = new Map();
let lastCapturedView = "";

function normalizeSpace(s, maxLen = 48) {
  const clean = String(s ?? "").replace(/\s+/g, " ").trim();
  if (!clean) return "";
  if (clean.length <= maxLen) return clean;
  return clean.slice(0, Math.max(1, maxLen - 1)) + "…";
}

function detectCurrentView() {
  try {
    const activeNav = document.querySelector(".nav-item.active[data-view]");
    if (activeNav) {
      const v = String(activeNav.getAttribute("data-view") || "").trim();
      if (v) return v;
    }
    const visiblePane = document.querySelector(".view-pane.active[data-view], .view-pane:not(.hidden)[data-view]");
    if (visiblePane) {
      const v = String(visiblePane.getAttribute("data-view") || "").trim();
      if (v) return v;
    }
    const hashView = String(location.hash || "").replace(/^#\/?/, "").split("?")[0].trim();
    if (hashView && VIEW_LABELS[hashView]) return hashView;
  } catch {}
  return "";
}

function isElementVisibleForGuide(node, { allowOffscreenInMain = false } = {}) {
  if (!node || !node.isConnected) return false;
  if (node.closest(".hm-coach-root, .hidden, [hidden], .is-staging")) return false;
  const doc = node.ownerDocument || document;
  const win = doc.defaultView || window;
  let style;
  try {
    style = win.getComputedStyle(node);
  } catch {
    return false;
  }
  if (!style || style.display === "none" || style.visibility === "hidden" || Number(style.opacity) === 0) {
    return false;
  }
  const rect = node.getBoundingClientRect();
  if (rect.width < 8 || rect.height < 8) return false;
  if (allowOffscreenInMain && node.closest("#main, .modal, .pc-drawer")) {
    return true;
  }
  const vw = doc.documentElement?.clientWidth || win.innerWidth || 1280;
  const vh = doc.documentElement?.clientHeight || win.innerHeight || 800;
  if (rect.right < -80 || rect.left > vw + 80 || rect.bottom < -120 || rect.top > vh + 120) {
    return false;
  }
  return true;
}

function inferElementKind(node) {
  const tag = String(node.tagName || "").toLowerCase();
  const role = String(node.getAttribute?.("role") || "").toLowerCase();
  if (role === "tab") return "tab";
  if (tag === "input") {
    const t = String(node.getAttribute("type") || "text").toLowerCase();
    if (t === "checkbox" || t === "radio") return "checkbox";
    return "input";
  }
  if (tag === "textarea") return "input";
  if (tag === "select") return "select";
  if (tag === "a") return "link";
  if (tag === "button" || role === "button" || tag === "summary") return "button";
  return "area";
}

function inferElementRegion(node) {
  // 1. Canvas node card title (e.g. "第3步 · 批量出图")
  const pcNode = node.closest(".pc-node");
  if (pcNode) {
    const titleEl = pcNode.querySelector(".pc-node-head strong, .pc-node-head input, .pc-node-title");
    const t = normalizeSpace(titleEl ? (titleEl.value ?? titleEl.textContent) : "", 28);
    if (t) return `画布节点「${t}」`;
  }
  // 2. Stacked or regular modal
  const modal = node.closest(".modal, .pc-sheet-modal, .ak-modal, [role='dialog']");
  if (modal) {
    const mh = modal.querySelector(".modal-head h2, .modal-head h3, .modal-head strong, .ak-lc-title, h2, h3");
    const t = normalizeSpace(mh?.textContent || "", 26);
    if (t) return `弹窗「${t}」`;
  }
  // 3. Drawer (e.g. "预览清单")
  const drawer = node.closest(".pc-drawer, .drawer");
  if (drawer) {
    const dh = drawer.querySelector(".pc-drawer-head strong, .pc-drawer-head h3, h3");
    const t = normalizeSpace(dh?.textContent || "", 24);
    if (t) return `右侧面板「${t}」`;
  }
  // 4. Sidebar / Topbar
  if (node.closest(".sidebar, nav.nav")) return "左侧导航栏";
  if (node.closest(".topbar, .pc-toolbar, .pc-topbar, .page-head")) return "顶部工具栏";
  // 5. Section / Card heading
  const card = node.closest(".card, .settings-section, section, article");
  if (card) {
    const ch = card.querySelector("h2, h3, h4, .card-title, strong");
    const t = normalizeSpace(ch?.textContent || "", 24);
    if (t && !ch.contains(node)) return t;
  }
  return "";
}

function inferElementLabel(node) {
  const helpLabel = normalizeSpace(node.getAttribute?.("data-help-label") || "", 42);
  if (helpLabel) return helpLabel;
  const aria = normalizeSpace(node.getAttribute?.("aria-label") || "", 42);
  const tag = String(node.tagName || "").toLowerCase();
  if (tag === "input" || tag === "textarea" || tag === "select") {
    const ph = normalizeSpace(node.getAttribute("placeholder") || "", 42);
    const wrapLabel = node.closest("label");
    let lblTxt = "";
    if (wrapLabel) {
      const cloneTxt = Array.from(wrapLabel.childNodes)
        .filter((c) => c !== node && !c.contains?.(node))
        .map((c) => c.textContent || "")
        .join(" ");
      lblTxt = normalizeSpace(cloneTxt, 28);
    }
    if (!lblTxt) {
      const prev = node.previousElementSibling;
      if (prev && prev.textContent) lblTxt = normalizeSpace(prev.textContent, 24);
    }
    return lblTxt || aria || ph || normalizeSpace(node.getAttribute("title") || "", 42);
  }
  const text = normalizeSpace(node.textContent || "", 42);
  return text || aria || normalizeSpace(node.getAttribute("title") || "", 42);
}

/**
 * Scans the currently visible UI (excluding the AI assistant panel itself) and
 * returns a compact, token-efficient snapshot for on-demand AI inspection (#854).
 */
export function captureLiveUISnapshot({ excludeRoot = null, maxItems = 75 } = {}) {
  const view = detectCurrentView();
  lastCapturedView = view;
  lastSnapshotMeta.clear();

  // Clear previous transient refs so IDs stay deterministic for this snapshot.
  try {
    document.querySelectorAll("[data-ai-ref]").forEach((elNode) => elNode.removeAttribute("data-ai-ref"));
  } catch {}

  const candidates = [];
  let rawNodes = [];
  try {
    rawNodes = Array.from(document.querySelectorAll(INTERACTIVE_SELECTOR));
  } catch {
    rawNodes = [];
  }

  let seq = 0;
  const seenKeys = new Set();
  for (const node of rawNodes) {
    if (excludeRoot && excludeRoot.contains(node)) continue;
    if (node.closest(".agp-root, .hc-backdrop")) continue;
    // Skip left navigation sidebar icons so AI focuses on INNER workspace controls (#855).
    if (node.closest(".sidebar, nav.nav")) continue;
    if (!isElementVisibleForGuide(node, { allowOffscreenInMain: true })) continue;

    const helpId = String(node.getAttribute("data-help-id") || "").trim();
    if (helpId === "topbar.help") continue;
    const kind = inferElementKind(node);
    const label = inferElementLabel(node);
    const titleAttr = normalizeSpace(node.getAttribute("title") || "", 52);
    const placeholder = normalizeSpace(node.getAttribute("placeholder") || "", 48);
    const hint = (placeholder && placeholder !== label)
      ? placeholder
      : (titleAttr && titleAttr !== label ? titleAttr : "");

    if (!helpId && !label && !hint) continue;

    const region = inferElementRegion(node);
    const dedupeKey = helpId ? `h:${helpId}` : `${region}|${kind}|${label}|${hint}`;
    if (!helpId && seenKeys.has(dedupeKey)) continue;
    seenKeys.add(dedupeKey);

    let id = helpId;
    if (!id) {
      id = `u${++seq}`;
      try { node.setAttribute("data-ai-ref", id); } catch {}
    }

    const rect = node.getBoundingClientRect();
    const item = {
      id,
      kind,
      label: label || hint || id,
      region,
      rect: {
        x: Math.round(rect.left),
        y: Math.round(rect.top),
        w: Math.round(rect.width),
        h: Math.round(rect.height),
      },
    };
    if (hint && hint !== item.label) item.hint = hint;
    if (node.disabled) item.disabled = true;

    const inMain = Boolean(node.closest("#main, .modal, .pc-drawer"));
    const priority = (helpId && inMain) ? 4 : (inMain ? 3 : (helpId ? 2 : 1));
    candidates.push({ item, priority });
    lastSnapshotMeta.set(id, { ...item, helpId });
  }

  // Keep registered semantic anchors & active workspace controls first.
  candidates.sort((a, b) => b.priority - a.priority);
  const elements = candidates.slice(0, maxItems).map((c) => c.item);

  let modalTitle = "";
  try {
    const topModal = Array.from(document.querySelectorAll(".modal, .pc-sheet-modal, [role='dialog']"))
      .filter((m) => !m.classList.contains("hm-coach-root") && isElementVisibleForGuide(m))
      .pop();
    if (topModal) {
      modalTitle = normalizeSpace(topModal.querySelector("h2, h3, strong")?.textContent || "", 36);
    }
  } catch {}

  return {
    view,
    viewLabel: VIEW_LABELS[view] || view || "当前页面",
    modalTitle,
    elements,
  };
}

function cssEsc(s) {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") return CSS.escape(String(s));
  return String(s).replace(/["\\]/g, "\\$&");
}

/**
 * Resolves a guide step to a live DOM element inside the given document
 * (works identically on both the main window `document` AND the hidden
 * offscreen capture iframe's `contentDocument`):
 * 1) Exact data-help-id (preferring #main / modal over sidebar)
 * 2) Exact data-ai-ref
 * 3) Live keyword / text match inside #main / modal (supports targetText like "小说|导入小说")
 * 4) Last-resort sidebar nav.<view> only if explicitly requested
 */
export function resolveGuideTargetInDoc(doc = document, step = {}) {
  const rootDoc = doc || document;
  const tid = String(step.targetId || "").trim();
  if (tid && !tid.startsWith("nav.")) {
    const byHelp = rootDoc.querySelector(`[data-help-id="${cssEsc(tid)}"]`);
    if (byHelp && isElementVisibleForGuide(byHelp, { allowOffscreenInMain: true })) return byHelp;

    const byRef = rootDoc.querySelector(`[data-ai-ref="${cssEsc(tid)}"]`);
    if (byRef && isElementVisibleForGuide(byRef, { allowOffscreenInMain: true })) return byRef;
  }

  // Live keyword matching inside #main & open modals/drawers (never steals sidebar buttons!)
  const meta = rootDoc === document ? (lastSnapshotMeta.get(tid) || {}) : {};
  const rawTerms = [
    String(step.targetText || ""),
    String(step.label || ""),
    String(meta.label || ""),
  ]
    .join("|")
    .split(/[|｜,/／]+/)
    .map((s) => normalizeSpace(s, 36).toLowerCase())
    .filter((s) => s.length >= 2);
  const terms = [...new Set(rawTerms)];
  const wantRegion = normalizeSpace(step.region || meta.region || "", 28).toLowerCase();
  const wantKind = String(step.kind || meta.kind || "").toLowerCase();

  if (terms.length) {
    let bestEl = null;
    let bestScore = 0;
    try {
      const scopeRoot = rootDoc.querySelector("#main .view-pane:not(.is-staging)") || rootDoc.getElementById("main") || rootDoc;
      const nodes = Array.from(scopeRoot.querySelectorAll(INTERACTIVE_SELECTOR));
      // Also search open topbar/modals/dialogs (excluding sidebar & help modal)
      rootDoc.querySelectorAll(".modal, dialog[open], .pc-sheet-modal, .pc-drawer, .topbar").forEach((box) => {
        if (box.closest(".hc-backdrop, .agp-root, .hm-coach-root")) return;
        box.querySelectorAll(INTERACTIVE_SELECTOR).forEach((n) => nodes.push(n));
      });
      const visited = new Set();
      for (const node of nodes) {
        if (visited.has(node)) continue;
        visited.add(node);
        if (node.closest(".agp-root, .hm-coach-root, .hc-backdrop, .sidebar, nav.nav")) continue;
        if (node.getAttribute?.("data-help-id") === "topbar.help") continue;
        if (!isElementVisibleForGuide(node, { allowOffscreenInMain: true })) continue;

        const lbl = inferElementLabel(node).toLowerCase();
        const titleTxt = normalizeSpace(node.getAttribute?.("title") || "", 60).toLowerCase();
        const phTxt = normalizeSpace(node.getAttribute?.("placeholder") || "", 60).toLowerCase();
        const hay = `${lbl} ${titleTxt} ${phTxt}`.trim();
        if (!hay) continue;

        let score = 0;
        for (let ti = 0; ti < terms.length; ti++) {
          const term = terms[ti];
          const weight = ti === 0 ? 1.2 : 1.0;
          if (lbl === term) score = Math.max(score, Math.round(10 * weight));
          else if (lbl.includes(term)) score = Math.max(score, Math.round(7 * weight));
          else if (hay.includes(term)) score = Math.max(score, Math.round(4 * weight));
        }
        if (score <= 0) continue;
        if (node.closest("#main, .modal, dialog[open], .pc-sheet-modal")) score += 3;
        if (wantKind && inferElementKind(node) === wantKind) score += 2;
        if (wantRegion && inferElementRegion(node).toLowerCase() === wantRegion) score += 4;
        if (score > bestScore) {
          bestScore = score;
          bestEl = node;
        }
      }
    } catch {}
    if (bestEl && bestScore >= 4) return bestEl;
  }

  // Last-resort fallback: explicit nav.<view> only if no inner workspace control matched.
  if (tid.startsWith("nav.")) {
    const v = tid.slice(4);
    const navEl = rootDoc.querySelector(`.nav-item[data-view="${cssEsc(v)}"]`);
    if (navEl && isElementVisibleForGuide(navEl)) return navEl;
  }
  return null;
}

export function resolveGuideTarget(step = {}) {
  return resolveGuideTargetInDoc(document, step);
}

function waitMs(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function waitForAnyStepTarget(list, timeoutMs = 1800) {
  const deadline = Date.now() + timeoutMs;
  let firstMatchedAt = 0;
  while (Date.now() < deadline) {
    let matchedCount = 0;
    for (const s of list) {
      if (resolveGuideTarget(s)) matchedCount++;
    }
    if (matchedCount >= list.length && matchedCount > 0) return true;
    if (matchedCount > 0) {
      if (!firstMatchedAt) firstMatchedAt = Date.now();
      if (Date.now() - firstMatchedAt >= 260) return true;
    }
    await waitMs(120);
  }
  return firstMatchedAt > 0;
}

/**
 * Shows 1-step or multi-step hand-drawn coachmarks on the live UI (#854, #855).
 * When navigating to another view, waits for the new view's inner DOM to mount
 * and highlights the real workspace controls inside #main.
 */
export async function executeUIGuideSteps(steps = [], { allowNavigate = false } = {}) {
  const list = Array.isArray(steps) ? steps.filter(Boolean) : [];
  if (!list.length) return { shown: false, count: 0 };

  const curView = detectCurrentView();
  const firstView = String(list[0]?.targetView || "").trim();
  if (firstView && curView && firstView !== curView) {
    if (!allowNavigate) {
      return { shown: false, count: 0, needsNavigateView: firstView };
    }
    if (typeof window.__handrawGo === "function") {
      try {
        await window.__handrawGo(firstView);
        await waitForAnyStepTarget(list, 2000);
      } catch {
        return { shown: false, count: 0, needsNavigateView: firstView };
      }
    }
  }

  const resolved = [];
  for (const s of list) {
    const targetEl = resolveGuideTarget(s);
    if (!targetEl) continue;
    resolved.push({
      target: targetEl,
      title: String(s.title || s.label || "操作指引").trim(),
      text: String(s.text || "").trim(),
      highlightKind: ["round", "ellipse", "underline"].includes(s.highlightKind) ? s.highlightKind : "round",
    });
  }

  if (!resolved.length) {
    return { shown: false, count: 0 };
  }

  const scrollTargetIntoView = async (elNode) => {
    try {
      const r = elNode.getBoundingClientRect();
      const vh = window.innerHeight || 800;
      const vw = window.innerWidth || 1280;
      if (r.top < 24 || r.bottom > vh - 24 || r.left < 24 || r.right > vw - 24) {
        elNode.scrollIntoView({ behavior: "smooth", block: "center", inline: "center" });
        await waitMs(240);
      }
    } catch {}
  };

  await scrollTargetIntoView(resolved[0].target);

  if (resolved.length === 1) {
    const s0 = resolved[0];
    showHandrawCoachmark({
      target: s0.target,
      title: s0.title,
      text: s0.text,
      highlightKind: s0.highlightKind,
      closeLabel: "知道了",
      dismissOnOutside: true,
      dismissOnTarget: true,
      dismissOnEscape: true,
      force: true,
    });
  } else {
    startHandrawTour(
      resolved.map((s) => ({
        target: () => {
          try {
            const r = s.target.getBoundingClientRect();
            const vh = window.innerHeight || 800;
            if (r.top < 24 || r.bottom > vh - 24) {
              s.target.scrollIntoView({ behavior: "auto", block: "center", inline: "center" });
            }
          } catch {}
          return s.target;
        },
        title: s.title,
        text: s.text,
        highlightKind: s.highlightKind,
        dismissOnOutside: true,
        dismissOnTarget: false,
        dismissOnEscape: true,
      })),
      { force: true }
    );
  }
  return { shown: true, count: resolved.length };
}

// Singleton controller for the optional non-intrusive cross-page floating stepper (#857).
let activeStepperCleanup = null;

export function stopFloatingGuideStepper() {
  if (typeof activeStepperCleanup === "function") {
    const fn = activeStepperCleanup;
    activeStepperCleanup = null;
    fn();
  }
}

/**
 * Starts an optional bottom-right warm-paper floating stepper that follows the
 * user across views and modals WITHOUT forcibly hijacking or jumping screens.
 * When the user arrives on a step's view/modal, it automatically highlights the
 * matching real control with a hand-drawn vermilion coachmark (#857).
 */
export function startFloatingGuideStepper(steps = [], { title = "跨页操作跟练", onReturnToHelp = null } = {}) {
  stopFloatingGuideStepper();
  const list = Array.isArray(steps) ? steps.filter(Boolean) : [];
  if (!list.length) return;

  let curIdx = 0;
  let lastHighlightedEl = null;
  let lastHighlightedStepIdx = -1;
  let boundTargetClick = null;

  const clearTargetClickHook = () => {
    if (boundTargetClick && boundTargetClick.el) {
      try { boundTargetClick.el.removeEventListener("click", boundTargetClick.fn, true); } catch {}
    }
    boundTargetClick = null;
  };

  const stepBadgeEl = el("span", { class: "hm-stepper-badge" });
  const statusEl = el("div", { class: "hm-stepper-status" });
  const titleEl = el("strong", { class: "hm-stepper-title" });
  const textEl = el("p", { class: "hm-stepper-text" });
  const navJumpBtn = el("button", {
    type: "button",
    class: "btn btn-sm hm-stepper-jump",
    onClick: async () => {
      const s = list[curIdx];
      const v = String(s?.targetView || "").trim();
      if (v && typeof window.__handrawGo === "function") {
        try { await window.__handrawGo(v); } catch {}
        lastHighlightedEl = null;
        syncWatcher(true);
      }
    },
  }, "切过去 ↗");

  const prevBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      if (curIdx > 0) {
        curIdx--;
        lastHighlightedEl = null;
        renderStepper();
        syncWatcher(true);
      }
    },
  }, "← 上一步");

  const nextBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: () => {
      if (curIdx < list.length - 1) {
        curIdx++;
        lastHighlightedEl = null;
        renderStepper();
        syncWatcher(true);
      } else {
        stopFloatingGuideStepper();
        toast("已完成全部指引步骤", { type: "ok" });
      }
    },
  }, "下一步 →");

  const relightBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "在当前页重新标亮本步控件",
    onClick: () => {
      lastHighlightedEl = null;
      syncWatcher(true);
    },
  }, "✏️ 标亮");

  const returnBtn = typeof onReturnToHelp === "function"
    ? el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        stopFloatingGuideStepper();
        onReturnToHelp();
      },
    }, "📖 返回帮助")
    : null;

  const closeBtn = el("button", {
    type: "button",
    class: "btn btn-sm hm-stepper-close",
    title: "结束跟练 (Esc)",
    onClick: () => stopFloatingGuideStepper(),
  }, "✕");

  const root = el("aside", { class: "hm-stepper-card", role: "region", "aria-label": title },
    el("div", { class: "hm-stepper-head" },
      el("div", { class: "hm-stepper-head-left" },
        stepBadgeEl,
        el("span", { class: "hm-stepper-main-title" }, title)
      ),
      el("div", { class: "hm-stepper-head-right" }, returnBtn, closeBtn)
    ),
    el("div", { class: "hm-stepper-status-row" }, statusEl, navJumpBtn),
    titleEl,
    textEl,
    el("div", { class: "hm-stepper-foot" },
      prevBtn,
      relightBtn,
      nextBtn
    )
  );

  const renderStepper = () => {
    const s = list[curIdx] || {};
    stepBadgeEl.textContent = `步骤 ${curIdx + 1} / ${list.length}`;
    titleEl.textContent = String(s.title || s.label || "操作位置");
    textEl.textContent = String(s.text || "");
    prevBtn.disabled = curIdx <= 0;
    nextBtn.textContent = curIdx >= list.length - 1 ? "✓ 完成" : "下一步 →";
  };

  const syncWatcher = (forceHighlight = false) => {
    const s = list[curIdx];
    if (!s) return;
    const curView = detectCurrentView();
    const wantView = String(s.targetView || "").trim();
    const wantViewName = VIEW_LABELS[wantView] || wantView;

    if (wantView && curView && wantView !== curView) {
      statusEl.textContent = `📍 请切到「${wantViewName}」栏目，切过去后会自动标亮`;
      statusEl.className = "hm-stepper-status is-wait";
      navJumpBtn.style.display = typeof window.__handrawGo === "function" ? "" : "none";
      navJumpBtn.textContent = `去「${wantViewName}」↗`;
      if (lastHighlightedEl) {
        dismissActiveCoachmark("switch");
        lastHighlightedEl = null;
      }
      return;
    }

    navJumpBtn.style.display = "none";
    const targetEl = resolveGuideTarget(s);
    if (!targetEl) {
      const reg = String(s.region || "").trim();
      statusEl.textContent = reg
        ? `⏳ 打开「${reg}」后将自动标亮对应按钮`
        : "⏳ 在当前页展开对应面板后将自动标亮";
      statusEl.className = "hm-stepper-status is-wait";
      return;
    }

    statusEl.textContent = "✓ 已在当前页定位到真实按钮";
    statusEl.className = "hm-stepper-status is-ready";

    if (forceHighlight || targetEl !== lastHighlightedEl || lastHighlightedStepIdx !== curIdx) {
      lastHighlightedEl = targetEl;
      lastHighlightedStepIdx = curIdx;
      try {
        const r = targetEl.getBoundingClientRect();
        const vh = window.innerHeight || 800;
        if (r.top < 24 || r.bottom > vh - 24) {
          targetEl.scrollIntoView({ behavior: "smooth", block: "center", inline: "center" });
        }
      } catch {}

      showHandrawCoachmark({
        target: targetEl,
        title: `${curIdx + 1}/${list.length} · ${String(s.title || s.label || "点这里")}`,
        text: String(s.text || ""),
        highlightKind: ["round", "ellipse", "underline"].includes(s.highlightKind) ? s.highlightKind : "round",
        closeLabel: curIdx < list.length - 1 ? "知道了" : "完成",
        dismissOnOutside: true,
        dismissOnTarget: true,
        dismissOnEscape: false,
        force: true,
      });

      clearTargetClickHook();
      const onTargetClicked = () => {
        clearTargetClickHook();
        if (curIdx < list.length - 1) {
          setTimeout(() => {
            if (!root.isConnected) return;
            curIdx++;
            lastHighlightedEl = null;
            renderStepper();
            syncWatcher(true);
          }, 360);
        }
      };
      targetEl.addEventListener("click", onTargetClicked, true);
      boundTargetClick = { el: targetEl, fn: onTargetClicked };
    }
  };

  const onKey = (ev) => {
    if (ev.key === "Escape") {
      stopFloatingGuideStepper();
    }
  };

  renderStepper();
  document.body.appendChild(root);
  syncWatcher(true);
  const timer = window.setInterval(() => syncWatcher(false), 450);
  window.addEventListener("keydown", onKey, true);

  activeStepperCleanup = () => {
    window.clearInterval(timer);
    window.removeEventListener("keydown", onKey, true);
    clearTargetClickHook();
    dismissActiveCoachmark("close");
    if (root.isConnected) root.remove();
  };
}

/**
 * Renders 100% REAL annotated screenshots of the actual Handraw UI directly
 * inside the chat bubble (capturing either the live window or an isolated
 * offscreen iframe — never fake wireframes, never forced page jumps), plus an
 * optional cross-page floating stepper (#854, #855, #857).
 */
export function renderUIGuideArtifactCard(art, { onBeforeShow = null, onReturnToHelp = null } = {}) {
  const data = art?.data && typeof art.data === "object" ? art.data : {};
  const steps = Array.isArray(data.steps) ? data.steps.filter(Boolean) : [];
  if (!steps.length) return null;

  const shots = Array.isArray(art._realShots) && art._realShots.length === steps.length
    ? art._realShots
    : new Array(steps.length).fill(null);

  const galleryEl = el("div", {
    class: `agp-uiguide-gallery${steps.length === 1 ? " is-single" : ""}`,
  });

  const renderSlot = (idx, item) => {
    const s = steps[idx] || {};
    const title = `${idx + 1}. ${String(s.title || s.label || "操作位置")}`;
    const viewName = VIEW_LABELS[String(s.targetView || "").trim()] || "";
    if (!item) {
      return el("div", { class: "agp-uiguide-diag-loading" },
        el("span", { class: "agp-uiguide-spin", "aria-hidden": "true" }),
        el("strong", null, title),
        el("span", { class: "muted" }, viewName ? `正在实时截取「${viewName}」真实界面…` : "正在实时截取真实界面…")
      );
    }
    if (item.cardDataUrl) {
      return el("button", {
        type: "button",
        class: "agp-uiguide-diag-btn",
        title: "点击放大查看完整真实界面标注截图",
        onClick: () => openDiagramLightbox(shots, idx),
      },
        el("img", {
          class: "agp-uiguide-diag-img",
          src: item.cardDataUrl,
          alt: item.title || title,
        }),
        el("span", { class: "agp-uiguide-diag-zoom" }, "🔍 查看完整实景图")
      );
    }
    return el("div", { class: "agp-uiguide-diag-fallback" },
      el("strong", null, title),
      s.text ? el("p", { class: "muted" }, String(s.text)) : null,
      el("span", { class: "muted" }, "该步骤暂未截到实景，可点下方「📌 边看边做」在真实界面跟练")
    );
  };

  const slotWraps = steps.map((_, idx) => {
    const wrap = el("div", { class: "agp-uiguide-slot" }, renderSlot(idx, shots[idx]));
    galleryEl.appendChild(wrap);
    return wrap;
  });

  const runCapture = (forceRefresh = false) => {
    if (!forceRefresh && shots.every((it) => it && it.cardDataUrl)) return;
    if (forceRefresh) {
      for (let i = 0; i < steps.length; i++) {
        shots[i] = null;
        slotWraps[i].replaceChildren(renderSlot(i, null));
      }
    }
    void captureRealGuideSteps(steps, {
      currentView: detectCurrentView(),
      resolveInDoc: resolveGuideTargetInDoc,
      onStepCaptured: (idx, item) => {
        shots[idx] = item;
        art._realShots = shots;
        if (slotWraps[idx] && slotWraps[idx].isConnected) {
          slotWraps[idx].replaceChildren(renderSlot(idx, item));
        }
      },
    });
  };

  // Start capturing real screenshots immediately on mount (cached across re-renders)
  runCapture(false);

  const zoomBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      if (!shots.some((it) => it && (it.fullDataUrl || it.cardDataUrl))) {
        toast("真实界面截图正在生成中，请稍候片刻", { type: "info" });
        return;
      }
      openDiagramLightbox(shots, 0);
    },
  }, steps.length > 1 ? `🔍 看完整大图 (${steps.length} 张)` : "🔍 看完整大图");

  const refreshBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "重新实时抓取最新软件界面截图",
    onClick: () => runCapture(true),
  }, "🔄 重截实景");

  const stepperBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    title: "在右下角开启跨页悬浮跟练条，不会强行跳转当前页面",
    onClick: async () => {
      if (typeof onBeforeShow === "function") {
        await onBeforeShow({ steps, mode: "stepper" });
      }
      startFloatingGuideStepper(steps, {
        title: art.title || "跨页操作跟练",
        onReturnToHelp,
      });
    },
  }, steps.length > 1 ? `📌 边看边做（跨页跟练 ${steps.length} 步）` : "📌 边看边做（在真界面标亮）");

  return el("div", { class: "agp-artifact-card agp-uiguide-card" },
    el("div", { class: "agp-uiguide-head" },
      el("span", { class: "agp-uiguide-badge" }, "📸 真实界面实时标注"),
      el("strong", null, art.title || `共 ${steps.length} 步实景图文指引`),
      el("span", { class: "agp-uiguide-sub" }, "直接截取软件真实画面 · 点击放大")
    ),
    galleryEl,
    el("div", { class: "agp-uiguide-acts" }, stepperBtn, zoomBtn, refreshBtn)
  );
}

export function getLastCapturedView() {
  return lastCapturedView;
}
