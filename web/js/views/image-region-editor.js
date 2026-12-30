import {
  api,
  bindLocalImgFallback,
  clear,
  confirmModal,
  el,
  ensureLoggedIn,
  getCachedApi,
  inkFeedback,
  invalidateApiCache,
  isAuthCanceledError,
  isLoggedIn,
  isSiteImageModelRef,
  localImg,
  localRawImg,
  money,
  onEvent,
  pulseAnchor,
  showStackedModal,
  toast,
} from "../api.js";
import {
  maybeHandleGenerationPermissionError,
  parseEconomy,
  preflightGeneratePermissions,
} from "../economy.js";
import { readModelPref, writeModelPref } from "./studio-controls.js";

const MAX_MARKERS = 5;
const MAX_MASK_EDGE = 1536;

const STANDARD_RATIOS = [
  ["3:4", 3 / 4],
  ["1:1", 1],
  ["4:3", 4 / 3],
  ["16:9", 16 / 9],
  ["9:16", 9 / 16],
  ["2.35:1", 2.35],
];

const QUICK_INSPIRATION_CHIPS = [
  {
    id: "typo",
    label: "改错别字",
    template: "把这里的错别字改成「」",
    focusInsideQuotes: true,
  },
  {
    id: "headline",
    label: "修改标题/数字",
    template: "把这里的文字改成「」",
    focusInsideQuotes: true,
  },
  {
    id: "remove",
    label: "删掉多余物",
    template: "删掉这里多余的元素，自然补齐周围背景",
    focusInsideQuotes: false,
  },
  {
    id: "replace",
    label: "局部换元素",
    template: "把这里的元素替换成「」，保持原图画风与光影一致",
    focusInsideQuotes: true,
  },
];

const RES_OPTIONS = [
  ["1k", "1K"],
  ["2k", "2K"],
  ["4k", "4K"],
];

function clamp01(v) {
  const n = Number(v);
  if (!Number.isFinite(n)) return 0;
  return Math.max(0, Math.min(1, n));
}

function snapRatioFromDimensions(w, h, fallback = "3:4") {
  if (!(w > 0 && h > 0)) return fallback || "3:4";
  const aspect = w / h;
  let best = fallback || "3:4";
  let bestDiff = Infinity;
  for (const [label, val] of STANDARD_RATIOS) {
    const diff = Math.abs(Math.log(aspect / val));
    if (diff < bestDiff) {
      bestDiff = diff;
      best = label;
    }
  }
  return best;
}

function extractRefPathFromUrl(rawUrl) {
  const s = String(rawUrl || "").trim();
  if (!s) return "";
  if (s.startsWith("/files/local") || /\/files\/local(?:[/?#]|$)/.test(s)) {
    try {
      const u = new URL(s, typeof location !== "undefined" ? location.origin : "http://127.0.0.1");
      if (u.pathname.startsWith("/files/local")) {
        const p = u.searchParams.get("p") || u.searchParams.get("path");
        if (p) return p;
      }
    } catch {}
  }
  return s;
}

function shortImageModelName(modelRef, modelsData) {
  const ref = String(modelRef || "").trim();
  if (!ref) return "默认模型";
  if (ref.startsWith("site:")) {
    const rawId = ref.slice(5);
    const rawSite = modelsData?.site;
    const siteModels = Array.isArray(rawSite)
      ? rawSite
      : (rawSite?.specifications || rawSite?.models || rawSite?.items || []);
    const hit = siteModels.find((m) => (m?.model || m?.id) === rawId);
    const lbl = String(hit?.label || hit?.name || rawId).trim();
    return lbl.replace(/\s*[·•]\s*文字海报.*$/, "").trim() || rawId;
  }
  const idx = ref.indexOf(":");
  if (idx > 0) {
    const pid = ref.slice(0, idx);
    const mid = ref.slice(idx + 1);
    const prov = (Array.isArray(modelsData?.providers) ? modelsData.providers : []).find((p) => p?.id === pid);
    const mod = (prov?.models || []).find((m) => m?.id === mid);
    const lbl = String(mod?.label || mod?.name || mid).trim();
    const parts = lbl.split("/");
    return parts[parts.length - 1] || lbl;
  }
  return ref;
}

function collectAvailableImageModels(modelsData = {}) {
  const groups = [];
  const rawSite = modelsData?.site;
  const siteModels = Array.isArray(rawSite)
    ? rawSite
    : (rawSite?.specifications || rawSite?.models || rawSite?.items || []);
  const siteItems = [];
  const seen = new Set();
  for (const m of siteModels) {
    if (m && m.enabled === false) continue;
    const id = String(m?.model || m?.id || "").trim();
    if (!id) continue;
    const ref = `site:${id}`;
    if (seen.has(ref)) continue;
    seen.add(ref);
    const base = String(m?.label || m?.name || id).trim();
    const isPosterRec = `${id} ${base}`.toLowerCase().includes("sunburst");
    siteItems.push({
      ref,
      label: base,
      hint: isPosterRec ? "改字/排版推荐" : "官方模型",
    });
  }
  if (!siteItems.length) {
    siteItems.push({
      ref: "site:gpt-image-2.6",
      label: "gpt-image-2.6",
      hint: "默认官方模型",
    });
  }
  groups.push({
    title: modelsData?.loggedIn ? "网站生图模型" : "网站生图模型（需登录）",
    items: siteItems,
  });

  const providers = Array.isArray(modelsData?.providers) ? modelsData.providers : [];
  for (const p of providers) {
    const models = Array.isArray(p?.models) ? p.models : [];
    if (!models.length) continue;
    groups.push({
      title: `自带生图接口 · ${p.name || p.id}`,
      items: models.map((m) => ({
        ref: `${p.id}:${m.id}`,
        label: String(m?.label || m?.name || m.id).trim(),
        hint: p.name || "第三方接口",
      })),
    });
  }
  return groups;
}

function drawRoundedRectPath(ctx, x, y, w, h, r) {
  const rr = Math.max(0, Math.min(r, w / 2, h / 2));
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
}

function loadCleanCanvasImage(srcUrl) {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.decoding = "async";
    if (/^https?:\/\//i.test(srcUrl)) {
      try {
        const u = new URL(srcUrl, location.origin);
        if (u.origin !== location.origin) {
          img.crossOrigin = "anonymous";
        }
      } catch {}
    }
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error("原图读取失败，请确认本地图片文件存在"));
    img.src = srcUrl;
  });
}

/**
 * Renders both:
 * 1. `maskDataUrl` (black #000000 = keep, white #ffffff soft-feathered = modify)
 * 2. `annotatedGuideDataUrl` (clean image overlaid with numbered vermilion circles 1..N + subtle dashed box)
 * Compatible with both Chromium WebView2 and macOS 12 WebKit 15 (no ctx.filter dependency).
 */
function buildRegionEditCanvases(sourceImg, validMarkers) {
  const natW = Math.max(64, Number(sourceImg.naturalWidth || sourceImg.width || 1024));
  const natH = Math.max(64, Number(sourceImg.naturalHeight || sourceImg.height || 1024));
  const scale = Math.min(1, MAX_MASK_EDGE / Math.max(natW, natH));
  const outW = Math.max(64, Math.round(natW * scale));
  const outH = Math.max(64, Math.round(natH * scale));
  const minEdge = Math.min(outW, outH);

  // 1. Soft-feathered binary/alpha-blended black & white mask PNG
  const maskCanvas = document.createElement("canvas");
  maskCanvas.width = outW;
  maskCanvas.height = outH;
  const mCtx = maskCanvas.getContext("2d");
  if (!mCtx) throw new Error("无法初始化精修遮罩画布");
  mCtx.fillStyle = "#000000";
  mCtx.fillRect(0, 0, outW, outH);

  const featherPx = Math.max(10, Math.round(minEdge * 0.024));
  const expandPad = Math.max(6, Math.round(minEdge * 0.015));

  for (const m of validMarkers) {
    const cx = clamp01(m.x) * outW;
    const cy = clamp01(m.y) * outH;
    if (m.kind === "box" && m.w > 0.01 && m.h > 0.01) {
      const bw = Math.max(20, m.w * outW + expandPad * 2);
      const bh = Math.max(20, m.h * outH + expandPad * 2);
      const bx = cx - bw / 2;
      const by = cy - bh / 2;
      const cornerR = Math.max(8, Math.round(Math.min(bw, bh) * 0.16));
      mCtx.save();
      mCtx.shadowColor = "#ffffff";
      mCtx.shadowBlur = featherPx;
      mCtx.fillStyle = "#ffffff";
      drawRoundedRectPath(mCtx, bx, by, bw, bh, cornerR);
      mCtx.fill();
      // Second pass guarantees solid #ffffff core inside feathered halo
      mCtx.shadowBlur = Math.round(featherPx * 0.5);
      mCtx.fill();
      mCtx.restore();
    } else {
      const innerR = Math.max(18, Math.round(minEdge * 0.068));
      const outerR = innerR + featherPx * 1.4;
      const grad = mCtx.createRadialGradient(cx, cy, innerR * 0.55, cx, cy, outerR);
      grad.addColorStop(0, "rgba(255, 255, 255, 1)");
      grad.addColorStop(0.55, "rgba(255, 255, 255, 0.96)");
      grad.addColorStop(1, "rgba(255, 255, 255, 0)");
      mCtx.save();
      mCtx.fillStyle = grad;
      mCtx.beginPath();
      mCtx.arc(cx, cy, outerR, 0, Math.PI * 2);
      mCtx.fill();
      mCtx.restore();
    }
  }
  const maskDataUrl = maskCanvas.toDataURL("image/png");
  maskCanvas.width = 0;
  maskCanvas.height = 0;

  // 2. Numbered visual guide PNG matching buildAnnotateEditPrompt in h_create.go
  const guideCanvas = document.createElement("canvas");
  guideCanvas.width = outW;
  guideCanvas.height = outH;
  const gCtx = guideCanvas.getContext("2d");
  if (!gCtx) throw new Error("无法初始化位置指引画布");
  gCtx.drawImage(sourceImg, 0, 0, outW, outH);

  const badgeR = Math.max(15, Math.min(28, Math.round(minEdge * 0.026)));
  const strokeW = Math.max(2.5, Math.round(minEdge * 0.004));
  const dashUnit = Math.max(6, Math.round(minEdge * 0.012));

  validMarkers.forEach((m, idx) => {
    const num = idx + 1;
    const cx = clamp01(m.x) * outW;
    const cy = clamp01(m.y) * outH;
    let badgeX = cx;
    let badgeY = cy;

    if (m.kind === "box" && m.w > 0.01 && m.h > 0.01) {
      const bw = Math.max(16, m.w * outW);
      const bh = Math.max(16, m.h * outH);
      const bx = Math.max(2, Math.min(outW - bw - 2, cx - bw / 2));
      const by = Math.max(2, Math.min(outH - bh - 2, cy - bh / 2));
      const cornerR = Math.max(6, Math.round(Math.min(bw, bh) * 0.08));

      // Subtle white contrast halo under dashed vermilion box
      gCtx.save();
      drawRoundedRectPath(gCtx, bx, by, bw, bh, cornerR);
      gCtx.strokeStyle = "rgba(255, 255, 255, 0.88)";
      gCtx.lineWidth = strokeW + 2;
      gCtx.setLineDash([dashUnit, Math.round(dashUnit * 0.7)]);
      gCtx.stroke();

      drawRoundedRectPath(gCtx, bx, by, bw, bh, cornerR);
      gCtx.strokeStyle = "#D9381E";
      gCtx.lineWidth = strokeW;
      gCtx.setLineDash([dashUnit, Math.round(dashUnit * 0.7)]);
      gCtx.stroke();
      gCtx.restore();

      badgeX = Math.max(badgeR + 4, Math.min(outW - badgeR - 4, bx));
      badgeY = Math.max(badgeR + 4, Math.min(outH - badgeR - 4, by));
    } else {
      badgeX = Math.max(badgeR + 4, Math.min(outW - badgeR - 4, cx));
      badgeY = Math.max(badgeR + 4, Math.min(outH - badgeR - 4, cy));
    }

    // Crisp vermilion numbered circle with white stroke & bold white digit
    gCtx.save();
    gCtx.shadowColor = "rgba(0, 0, 0, 0.28)";
    gCtx.shadowBlur = Math.max(4, Math.round(badgeR * 0.35));
    gCtx.shadowOffsetY = 1;
    gCtx.beginPath();
    gCtx.arc(badgeX, badgeY, badgeR, 0, Math.PI * 2);
    gCtx.fillStyle = "#D9381E";
    gCtx.fill();
    gCtx.shadowColor = "transparent";
    gCtx.lineWidth = Math.max(2.5, Math.round(badgeR * 0.2));
    gCtx.strokeStyle = "#FFFFFF";
    gCtx.stroke();

    gCtx.fillStyle = "#FFFFFF";
    gCtx.font = `700 ${Math.round(badgeR * 1.12)}px "PingFang SC", "Microsoft YaHei", system-ui, sans-serif`;
    gCtx.textAlign = "center";
    gCtx.textBaseline = "middle";
    gCtx.fillText(String(num), badgeX, badgeY + 0.5);
    gCtx.restore();
  });

  const annotatedGuideDataUrl = guideCanvas.toDataURL("image/png");
  guideCanvas.width = 0;
  guideCanvas.height = 0;

  return { maskDataUrl, annotatedGuideDataUrl, width: outW, height: outH };
}

let markerUidSeq = 0;
function nextMarkerId() {
  markerUidSeq += 1;
  return `ire_m_${Date.now().toString(36)}_${markerUidSeq}`;
}

/**
 * Opens the interactive region inpainting / text-fix modal (#988).
 * Safely stacks over `#works` detail modal via `showStackedModal` (`HP-008`).
 */
export async function openImageRegionEditorModal({
  imageUrl = "",
  refPath = "",
  ratio = "",
  parentRunId = "",
  defaultModelRef = "",
  defaultResolution = "",
  title = "",
  onCompleted = null,
} = {}) {
  let currentRefPath = String(refPath || "").trim() || extractRefPathFromUrl(imageUrl);
  if (!currentRefPath) {
    toast("未找到可精修的本地原图路径");
    return null;
  }
  let currentPreviewUrl = String(imageUrl || "").trim() || localImg(currentRefPath, 1440);
  let currentRawUrl = localRawImg(currentRefPath);
  let currentParentRunId = String(parentRunId || "").trim();
  let effectiveRatio = String(ratio || "").trim();
  const baseTitle = String(title || "局部改图").trim() || "局部改图";

  const cachedModels = getCachedApi("/api/models");
  const cachedBal = getCachedApi("/api/account/balance?cached=1") || getCachedApi("/api/account/balance");
  let modelsData = cachedModels || { site: [], providers: [], loggedIn: isLoggedIn() };
  let economyState = parseEconomy(cachedBal || { loggedIn: isLoggedIn() });

  const savedStudioImgModel = readModelPref("studio", "image");
  let selectedModelRef = String(
    defaultModelRef || savedStudioImgModel || modelsData?.defaultModel || "site:gpt-image-2.6"
  ).trim();
  const normRes = String(defaultResolution || "1k").trim().toLowerCase();
  let selectedResolution = ["1k", "2k", "4k"].includes(normRes) ? normRes : "1k";

  let markers = [];
  let activeMarkerId = "";
  let globalNote = "";
  let isRunning = false;
  let runningRunId = "";
  let runningImageId = "";
  let runningStageText = "正在准备局部遮罩与位置指引…";
  let runningStartedAt = 0;
  let elapsedTimer = null;
  let pollTimer = null;
  let unsubEvents = null;
  let closed = false;

  // Result comparison state once a refinement round completes
  let compareState = null; // { beforeUrl, afterUrl, result: { run, image, runId, imageId, path, thumb }, mode: "hold" | "split", holdingBefore: false }
  let latestDeliveredResult = null;
  let pendingDeliverOnClose = null;

  let latestQuote = null;
  let quoteSeq = 0;
  let modelPopoverEl = null;
  let modelPopoverCleanup = null;

  const markerInputs = new Map();

  function closeModelPopover() {
    if (modelPopoverCleanup) {
      try { modelPopoverCleanup(); } catch {}
      modelPopoverCleanup = null;
    }
    if (modelPopoverEl && modelPopoverEl.isConnected) {
      modelPopoverEl.remove();
    }
    modelPopoverEl = null;
    modelTriggerBtn.setAttribute("aria-expanded", "false");
  }

  function formatCostBadgeText() {
    if (!isSiteImageModelRef(selectedModelRef)) {
      const idx = selectedModelRef.indexOf(":");
      if (idx > 0) {
        const pid = selectedModelRef.slice(0, idx);
        const mid = selectedModelRef.slice(idx + 1);
        const prov = (modelsData?.providers || []).find((p) => p?.id === pid);
        const bm = (prov?.models || []).find((m) => m?.id === mid);
        if (bm?.priceCents > 0) return `预估 ${money(bm.priceCents)}`;
      }
      const provCents = Number(latestQuote?.unitCents ?? latestQuote?.totalCents ?? 0);
      if (provCents > 0) return `预估 ${money(provCents)}`;
      return "自带接口直出";
    }
    if (!isLoggedIn()) return "登录可用免费额度";
    const qDisplay = String(latestQuote?.display || latestQuote?.priceText || "").trim();
    if (qDisplay) return qDisplay;
    const free1k = Number(economyState?.tier1k?.remaining ?? latestQuote?.freeCount ?? 0);
    if (selectedResolution === "1k" && free1k > 0) {
      return `免额抵扣 1 张（剩 ${free1k}）`;
    }
    if (Number(latestQuote?.freeCount ?? 0) > 0 && Number(latestQuote?.totalCents ?? 0) <= 0) {
      return `免额抵扣 1 张`;
    }
    const unitCents = Number(latestQuote?.unitCents ?? latestQuote?.totalCents ?? 0);
    if (unitCents > 0) {
      return `预计 ${money(unitCents)}`;
    }
    return `${selectedResolution.toUpperCase()} 官方计费`;
  }

  async function refreshQuoteBadge() {
    latestQuote = null;
    costBadgeEl.textContent = formatCostBadgeText();
    if (!isSiteImageModelRef(selectedModelRef) || !isLoggedIn()) return;
    const seq = ++quoteSeq;
    try {
      const q = await api("POST", "/api/quote", {
        modelRef: selectedModelRef,
        resolution: selectedResolution,
        quality: "standard",
        count: 1,
      });
      if (closed || seq !== quoteSeq) return;
      latestQuote = q || null;
      costBadgeEl.textContent = formatCostBadgeText();
    } catch {
      if (!closed && seq === quoteSeq) {
        costBadgeEl.textContent = formatCostBadgeText();
      }
    }
  }

  // ---------- Left Column: Interactive Image Canvas / Result Comparison ----------
  const canvasHintText = el("span", { class: "ire-toolbar-hint" },
    "在图上拖拽框选要改的字/物，或单击打点标记（最多 5 处）"
  );
  const undoBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    disabled: true,
    onClick: () => {
      if (isRunning || !markers.length) return;
      markers.pop();
      activeMarkerId = markers.length ? markers[markers.length - 1].id : "";
      syncAll();
    },
  }, "↩ 撤销上一处");

  const clearMarkersBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    disabled: true,
    onClick: () => {
      if (isRunning || !markers.length) return;
      markers = [];
      activeMarkerId = "";
      syncAll();
    },
  }, "清空标记");

  const editToolbar = el("div", { class: "ire-stage-toolbar" },
    canvasHintText,
    el("div", { class: "ire-toolbar-actions" }, undoBtn, clearMarkersBtn)
  );

  // Comparison toolbar (shown when compareState !== null)
  const cmpSingleModeBtn = el("button", {
    type: "button",
    class: "sc-res-btn is-active",
    onClick: () => {
      if (!compareState) return;
      compareState.mode = "hold";
      compareState.holdingBefore = false;
      syncComparisonStage();
    },
  }, "单图切换");

  const cmpSplitModeBtn = el("button", {
    type: "button",
    class: "sc-res-btn",
    onClick: () => {
      if (!compareState) return;
      compareState.mode = "split";
      compareState.holdingBefore = false;
      syncComparisonStage();
    },
  }, "并排对比");

  const holdOriginalBtn = el("button", {
    type: "button",
    class: "btn btn-sm ire-hold-compare-btn",
    title: "按住查看修改前原图，松开查看精修后新图",
  }, "👁 按住看原图");

  const setHoldOriginal = (holding) => {
    if (!compareState || compareState.mode !== "hold") return;
    compareState.holdingBefore = Boolean(holding);
    syncComparisonStage();
  };
  holdOriginalBtn.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    setHoldOriginal(true);
  });
  holdOriginalBtn.addEventListener("pointerup", () => setHoldOriginal(false));
  holdOriginalBtn.addEventListener("pointerleave", () => setHoldOriginal(false));
  holdOriginalBtn.addEventListener("pointercancel", () => setHoldOriginal(false));
  holdOriginalBtn.addEventListener("keydown", (e) => {
    if (e.key === " " || e.key === "Enter") {
      e.preventDefault();
      setHoldOriginal(true);
    }
  });
  holdOriginalBtn.addEventListener("keyup", (e) => {
    if (e.key === " " || e.key === "Enter") {
      setHoldOriginal(false);
    }
  });

  const compareToolbar = el("div", { class: "ire-stage-toolbar", hidden: true },
    el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
      el("span", { class: "badge badge-ok" }, "✓ 局部精修已完成"),
      el("div", { class: "sc-res-seg", role: "group", "aria-label": "对比方式" },
        cmpSingleModeBtn,
        cmpSplitModeBtn
      )
    ),
    el("div", { class: "ire-toolbar-actions" }, holdOriginalBtn)
  );

  const sourceImgEl = bindLocalImgFallback(el("img", {
    class: "ire-source-img",
    src: currentPreviewUrl,
    alt: baseTitle,
    draggable: "false",
  }), { fallbackSrc: currentRawUrl });

  sourceImgEl.addEventListener("load", () => {
    if (!effectiveRatio && sourceImgEl.naturalWidth > 0 && sourceImgEl.naturalHeight > 0) {
      effectiveRatio = snapRatioFromDimensions(sourceImgEl.naturalWidth, sourceImgEl.naturalHeight, "3:4");
      void refreshQuoteBadge();
    }
  });

  const overlayLayer = el("div", { class: "ire-overlay-layer" });
  const rubberBox = el("div", { class: "ire-rubber-box", hidden: true });

  const progressTextEl = el("strong", { class: "ire-progress-title" }, runningStageText);
  const progressElapsedEl = el("span", { class: "ire-progress-sub muted" }, "正在保持未标注区域原样不变…");
  const cancelJobBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      if (!isRunning) return;
      cancelJobBtn.disabled = true;
      cancelJobBtn.textContent = "正在取消…";
      try {
        if (runningImageId) {
          await api("POST", `/api/images/${encodeURIComponent(runningImageId)}/cancel`);
        }
      } catch {}
      stopPollingAndReset("已取消本次局部精修");
    },
  }, "取消本次精修");

  const progressOverlay = el("div", { class: "ire-progress-overlay", hidden: true },
    el("div", { class: "ire-progress-card" },
      el("span", { class: "dot-pulse", "aria-hidden": "true" }),
      progressTextEl,
      progressElapsedEl,
      cancelJobBtn
    )
  );

  const canvasStage = el("div", {
    class: "ire-canvas-stage",
    role: "application",
    "aria-label": "局部改图圈选画布：拖拽框选或单击打点",
  },
    sourceImgEl,
    overlayLayer,
    rubberBox,
    progressOverlay
  );

  const compareStageHost = el("div", { class: "ire-compare-host", hidden: true });

  const canvasViewport = el("div", { class: "ire-canvas-viewport" },
    canvasStage,
    compareStageHost
  );

  // Pointer drag / click state on canvasStage
  let dragCtx = null;

  function clientToNorm(clientX, clientY) {
    const rect = sourceImgEl.getBoundingClientRect();
    if (!(rect.width > 0 && rect.height > 0)) return null;
    return {
      x: clamp01((clientX - rect.left) / rect.width),
      y: clamp01((clientY - rect.top) / rect.height),
      pxX: clientX - rect.left,
      pxY: clientY - rect.top,
      wPx: rect.width,
      hPx: rect.height,
    };
  }

  canvasStage.addEventListener("pointerdown", (e) => {
    if (isRunning || compareState || e.button !== 0) return;
    if (e.target.closest?.(".ire-marker-item, .ire-progress-overlay")) return;
    if (markers.length >= MAX_MARKERS) {
      toast(`单次最多标记 ${MAX_MARKERS} 处，完成本轮后可点「继续在此新图上微调」`);
      return;
    }
    const pt = clientToNorm(e.clientX, e.clientY);
    if (!pt) return;
    e.preventDefault();
    dragCtx = {
      pointerId: e.pointerId,
      startX: pt.x,
      startY: pt.y,
      startClientX: e.clientX,
      startClientY: e.clientY,
      curX: pt.x,
      curY: pt.y,
      isBox: false,
    };
    try { canvasStage.setPointerCapture(e.pointerId); } catch {}
  });

  canvasStage.addEventListener("pointermove", (e) => {
    if (!dragCtx || e.pointerId !== dragCtx.pointerId) return;
    const pt = clientToNorm(e.clientX, e.clientY);
    if (!pt) return;
    dragCtx.curX = pt.x;
    dragCtx.curY = pt.y;
    const dist = Math.hypot(e.clientX - dragCtx.startClientX, e.clientY - dragCtx.startClientY);
    if (dist > 7) {
      dragCtx.isBox = true;
      const left = Math.min(dragCtx.startX, dragCtx.curX) * 100;
      const top = Math.min(dragCtx.startY, dragCtx.curY) * 100;
      const width = Math.abs(dragCtx.curX - dragCtx.startX) * 100;
      const height = Math.abs(dragCtx.curY - dragCtx.startY) * 100;
      rubberBox.hidden = false;
      rubberBox.style.left = `${left}%`;
      rubberBox.style.top = `${top}%`;
      rubberBox.style.width = `${width}%`;
      rubberBox.style.height = `${height}%`;
    }
  });

  function finishCanvasPointer(e, canceled = false) {
    if (!dragCtx || e.pointerId !== dragCtx.pointerId) return;
    const stateSnap = dragCtx;
    dragCtx = null;
    rubberBox.hidden = true;
    try { canvasStage.releasePointerCapture(e.pointerId); } catch {}
    if (canceled || isRunning || compareState) return;
    if (markers.length >= MAX_MARKERS) return;

    const w = Math.abs(stateSnap.curX - stateSnap.startX);
    const h = Math.abs(stateSnap.curY - stateSnap.startY);
    const useBox = stateSnap.isBox && (w >= 0.018 || h >= 0.018);
    const marker = useBox
      ? {
          id: nextMarkerId(),
          kind: "box",
          x: (stateSnap.startX + stateSnap.curX) / 2,
          y: (stateSnap.startY + stateSnap.curY) / 2,
          w: Math.max(0.025, w),
          h: Math.max(0.025, h),
          text: "",
        }
      : {
          id: nextMarkerId(),
          kind: "pin",
          x: stateSnap.startX,
          y: stateSnap.startY,
          w: 0,
          h: 0,
          text: "",
        };
    markers.push(marker);
    activeMarkerId = marker.id;
    syncAll();
    requestAnimationFrame(() => {
      const inp = markerInputs.get(marker.id);
      if (inp) inp.focus({ preventScroll: true });
    });
  }

  canvasStage.addEventListener("pointerup", (e) => finishCanvasPointer(e, false));
  canvasStage.addEventListener("pointercancel", (e) => finishCanvasPointer(e, true));

  function removeMarkerById(id) {
    if (isRunning) return;
    const idx = markers.findIndex((m) => m.id === id);
    if (idx < 0) return;
    markers.splice(idx, 1);
    if (activeMarkerId === id) {
      const next = markers[Math.min(idx, markers.length - 1)];
      activeMarkerId = next ? next.id : "";
    }
    syncAll();
  }

  function renderOverlayMarkers() {
    clear(overlayLayer);
    markers.forEach((m, idx) => {
      const num = idx + 1;
      const isAct = m.id === activeMarkerId;
      const delBtn = el("button", {
        type: "button",
        class: "ire-marker-del",
        title: `删除标记 ${num}`,
        "aria-label": `删除标记 ${num}`,
        disabled: isRunning,
        onClick: (e) => {
          e.stopPropagation();
          removeMarkerById(m.id);
        },
      }, "×");

      if (m.kind === "box") {
        const leftPct = Math.max(0, (m.x - m.w / 2) * 100);
        const topPct = Math.max(0, (m.y - m.h / 2) * 100);
        const boxNode = el("div", {
          class: "ire-marker-item ire-marker-box" + (isAct ? " is-active" : ""),
          style: {
            left: `${leftPct}%`,
            top: `${topPct}%`,
            width: `${m.w * 100}%`,
            height: `${m.h * 100}%`,
          },
          onClick: (e) => {
            e.stopPropagation();
            activeMarkerId = m.id;
            syncOverlaySelectionOnly();
            const inp = markerInputs.get(m.id);
            if (inp) inp.focus({ preventScroll: true });
          },
        },
          el("span", { class: "ire-marker-badge" }, String(num)),
          delBtn
        );
        boxNode.dataset.markerId = m.id;
        overlayLayer.appendChild(boxNode);
      } else {
        const pinNode = el("div", {
          class: "ire-marker-item ire-marker-pin" + (isAct ? " is-active" : ""),
          style: {
            left: `${m.x * 100}%`,
            top: `${m.y * 100}%`,
          },
          onClick: (e) => {
            e.stopPropagation();
            activeMarkerId = m.id;
            syncOverlaySelectionOnly();
            const inp = markerInputs.get(m.id);
            if (inp) inp.focus({ preventScroll: true });
          },
        },
          el("span", { class: "ire-marker-badge" }, String(num)),
          delBtn
        );
        pinNode.dataset.markerId = m.id;
        overlayLayer.appendChild(pinNode);
      }
    });
  }

  function syncOverlaySelectionOnly() {
    overlayLayer.querySelectorAll(".ire-marker-item").forEach((node) => {
      node.classList.toggle("is-active", node.dataset.markerId === activeMarkerId);
    });
    markersListHost.querySelectorAll(".ire-marker-row").forEach((row) => {
      row.classList.toggle("is-active", row.dataset.markerId === activeMarkerId);
    });
  }

  // ---------- Right Column: Quick Chips + Per-Marker Instructions + Model/Cost + CTA ----------
  const quickChipsWrap = el("div", { class: "ire-quick-chips" });
  QUICK_INSPIRATION_CHIPS.forEach((chip) => {
    quickChipsWrap.appendChild(el("button", {
      type: "button",
      class: "ire-quick-chip",
      onClick: () => {
        if (isRunning || compareState) return;
        if (!markers.length) {
          pulseAnchor(canvasHintText, "seal");
          toast("请先在左图拖拽框选或点击一处要修改的位置，再点快捷指令");
          return;
        }
        let target = markers.find((m) => m.id === activeMarkerId) || markers[markers.length - 1];
        activeMarkerId = target.id;
        target.text = chip.template;
        const inp = markerInputs.get(target.id);
        if (inp) {
          inp.value = chip.template;
          syncOverlaySelectionOnly();
          inp.focus({ preventScroll: true });
          if (chip.focusInsideQuotes) {
            const qIdx = chip.template.indexOf("「」");
            if (qIdx >= 0) {
              const caret = qIdx + 1;
              try { inp.setSelectionRange(caret, caret); } catch {}
            }
          }
        } else {
          syncAll();
        }
      },
    }, chip.label));
  });

  const markersListHost = el("div", { class: "ire-markers-list" });

  function renderMarkersList() {
    markerInputs.clear();
    clear(markersListHost);
    if (!markers.length) {
      markersListHost.appendChild(el("div", { class: "ire-empty-guide" },
        el("strong", null, "2 步改错字或换局部元素"),
        el("p", { class: "muted" }, "① 在左侧图上拖拽框选错别字/标题/物体（或单击打点）"),
        el("p", { class: "muted" }, "② 点上方快捷指令，写明要改成什么（其余画面保持不变）")
      ));
      return;
    }

    markers.forEach((m, idx) => {
      const num = idx + 1;
      const isAct = m.id === activeMarkerId;
      const inp = el("input", {
        type: "text",
        class: "input ire-marker-input",
        value: m.text || "",
        disabled: isRunning,
        placeholder: m.kind === "box"
          ? `标记 ${num}：如 把这里的文字改成「春日手作市集」`
          : `标记 ${num}：如 删掉这里多余的杂物 / 换成一杯拿铁`,
        "aria-label": `标记 ${num} 修改说明`,
      });
      inp.addEventListener("focus", () => {
        if (activeMarkerId !== m.id) {
          activeMarkerId = m.id;
          syncOverlaySelectionOnly();
        }
      });
      inp.addEventListener("input", () => {
        m.text = inp.value;
      });
      inp.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          void executeRegionEdit(false);
        }
      });
      markerInputs.set(m.id, inp);

      const row = el("div", {
        class: "ire-marker-row" + (isAct ? " is-active" : ""),
        dataset: { markerId: m.id },
      },
        el("div", { class: "ire-marker-row-head" },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("span", { class: "ire-row-num" }, String(num)),
            el("span", { class: "ire-row-kind" }, m.kind === "box" ? "框选区域" : "点选位置")
          ),
          el("button", {
            type: "button",
            class: "ire-row-rm",
            disabled: isRunning,
            title: `移除标记 ${num}`,
            "aria-label": `移除标记 ${num}`,
            onClick: () => removeMarkerById(m.id),
          }, "×")
        ),
        inp
      );
      markersListHost.appendChild(row);
    });
  }

  const globalNoteInput = el("input", {
    type: "text",
    class: "input",
    value: globalNote,
    placeholder: "如：保持原有手写字体风格与整体暖色调不变",
    "aria-label": "整体补充说明（选填）",
  });
  globalNoteInput.addEventListener("input", () => {
    globalNote = globalNoteInput.value;
  });
  globalNoteInput.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      void executeRegionEdit(false);
    }
  });

  // Model popover trigger (no <select> >8 options -> HP-001 clean!)
  const modelLabelSpan = el("span", { class: "ire-model-btn-text" }, shortImageModelName(selectedModelRef, modelsData));
  const modelTriggerBtn = el("button", {
    type: "button",
    class: "ire-model-btn",
    "aria-haspopup": "listbox",
    "aria-expanded": "false",
    title: "切换精修出图模型",
    onClick: () => {
      if (isRunning) return;
      if (modelPopoverEl) {
        closeModelPopover();
        return;
      }
      openModelPopover();
    },
  },
    el("span", { "aria-hidden": "true" }, "⚡"),
    modelLabelSpan,
    el("span", { class: "muted", "aria-hidden": "true" }, "▾")
  );

  function openModelPopover() {
    closeModelPopover();
    const groups = collectAvailableImageModels(modelsData);
    const pop = el("div", { class: "ire-model-popover", role: "listbox", "aria-label": "选择出图模型" });
    groups.forEach((grp) => {
      pop.appendChild(el("div", { class: "ire-model-pop-group" }, grp.title));
      grp.items.forEach((item) => {
        const isAct = item.ref === selectedModelRef;
        pop.appendChild(el("button", {
          type: "button",
          role: "option",
          "aria-selected": String(isAct),
          class: "ire-model-pop-item" + (isAct ? " is-active" : ""),
          onClick: () => {
            selectedModelRef = item.ref;
            writeModelPref("studio", "image", selectedModelRef);
            modelLabelSpan.textContent = shortImageModelName(selectedModelRef, modelsData);
            closeModelPopover();
            void refreshQuoteBadge();
          },
        },
          el("span", { class: "ire-model-pop-name" }, isAct ? `✓ ${item.label}` : item.label),
          item.hint ? el("span", { class: "ire-model-pop-hint muted" }, item.hint) : null
        ));
      });
    });

    dlg.appendChild(pop);
    const rect = modelTriggerBtn.getBoundingClientRect();
    const dlgRect = dlg.getBoundingClientRect();
    const popW = 272;
    let left = Math.round(rect.left - dlgRect.left);
    if (left + popW > dlgRect.width - 12) left = Math.max(12, dlgRect.width - popW - 12);
    pop.style.width = `${popW}px`;
    pop.style.left = `${Math.max(12, left)}px`;
    pop.style.bottom = `${Math.max(12, Math.round(dlgRect.bottom - rect.top + 6))}px`;

    modelPopoverEl = pop;
    modelTriggerBtn.setAttribute("aria-expanded", "true");

    const onDocDown = (ev) => {
      if (pop.contains(ev.target) || modelTriggerBtn.contains(ev.target)) return;
      closeModelPopover();
    };
    const onKey = (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        closeModelPopover();
      }
    };
    const raf = requestAnimationFrame(() => {
      document.addEventListener("pointerdown", onDocDown, true);
      document.addEventListener("keydown", onKey, true);
    });
    modelPopoverCleanup = () => {
      cancelAnimationFrame(raf);
      document.removeEventListener("pointerdown", onDocDown, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }

  const resSegWrap = el("div", { class: "sc-res-seg", role: "group", "aria-label": "输出画质" });
  RES_OPTIONS.forEach(([val, lbl]) => {
    resSegWrap.appendChild(el("button", {
      type: "button",
      class: "sc-res-btn" + (val === selectedResolution ? " is-active" : ""),
      dataset: { res: val },
      "aria-pressed": String(val === selectedResolution),
      onClick: () => {
        if (isRunning || selectedResolution === val) return;
        selectedResolution = val;
        syncResButtons();
        void refreshQuoteBadge();
      },
    }, lbl));
  });

  function syncResButtons() {
    resSegWrap.querySelectorAll("button[data-res]").forEach((b) => {
      const on = b.dataset.res === selectedResolution;
      b.classList.toggle("is-active", on);
      b.setAttribute("aria-pressed", String(on));
    });
  }

  const costBadgeEl = el("span", { class: "ire-cost-badge" }, formatCostBadgeText());

  const runEditBtn = el("button", {
    type: "button",
    class: "btn btn-primary ire-submit-btn",
    onClick: () => void executeRegionEdit(false),
  }, "✨ 执行局部精修");

  const editControlsPanel = el("div", { class: "ire-side-panel" },
    el("div", { class: "ire-side-section" },
      el("span", { class: "ire-section-label" }, "快捷改图灵感"),
      quickChipsWrap
    ),
    el("div", { class: "ire-side-section ire-markers-section" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("span", { class: "ire-section-label" }, "标记修改清单"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "最多 5 处")
      ),
      markersListHost
    ),
    el("label", { class: "ire-side-section" },
      el("span", { class: "ire-section-label" }, "整体补充说明（选填）"),
      globalNoteInput
    ),
    el("div", { class: "ire-engine-box" },
      el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        modelTriggerBtn,
        resSegWrap
      ),
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "仅重绘标注区域，其余像素与排版保持一致"),
        costBadgeEl
      )
    ),
    runEditBtn
  );

  // Result side panel (shown when compareState !== null)
  const resultSummaryList = el("div", { class: "ire-result-summary" });
  const continueRefineBtn = el("button", {
    type: "button",
    class: "btn ire-full-btn",
    onClick: () => {
      if (!compareState?.result?.path) return;
      const r = compareState.result;
      pendingDeliverOnClose = r;
      currentRefPath = r.path;
      currentPreviewUrl = localImg(r.path, 1440);
      currentRawUrl = localRawImg(r.path);
      if (r.runId) currentParentRunId = r.runId;
      sourceImgEl.src = currentPreviewUrl;
      markers = [];
      activeMarkerId = "";
      globalNote = "";
      globalNoteInput.value = "";
      compareState = null;
      syncAll();
      inkFeedback("已切至新图，可继续框选微调下一处", { tone: "seal" });
    },
  }, "🖌 继续在此新图上微调");

  const retryFromBeforeBtn = el("button", {
    type: "button",
    class: "btn ire-full-btn",
    onClick: () => {
      compareState = null;
      syncAll();
    },
  }, "↩ 返回调整刚才的标记重跑");

  const finishAcceptBtn = el("button", {
    type: "button",
    class: "btn btn-primary ire-full-btn",
    onClick: () => {
      const r = compareState?.result || pendingDeliverOnClose;
      latestDeliveredResult = r;
      pendingDeliverOnClose = null;
      closeEditorModal();
      if (r && typeof onCompleted === "function") {
        onCompleted(r);
      }
    },
  }, "✓ 完成并查看新图");

  const resultSidePanel = el("div", { class: "ire-side-panel", hidden: true },
    el("div", { class: "ire-side-section" },
      el("span", { class: "ire-section-label" }, "本轮修改记录"),
      resultSummaryList
    ),
    el("div", { class: "ire-result-tips muted" },
      "提示：在左侧可「按住看原图」或切换「并排对比」，确认文字笔触与画面衔接无误。"
    ),
    el("div", { class: "col", style: { gap: "8px", marginTop: "auto" } },
      finishAcceptBtn,
      continueRefineBtn,
      retryFromBeforeBtn
    )
  );

  const shell = el("div", { class: "ire-shell" },
    el("div", { class: "ire-left-col" },
      editToolbar,
      compareToolbar,
      canvasViewport
    ),
    el("div", { class: "ire-right-col" },
      editControlsPanel,
      resultSidePanel
    )
  );

  function syncComparisonStage() {
    if (!compareState) {
      editToolbar.hidden = false;
      compareToolbar.hidden = true;
      canvasStage.hidden = false;
      compareStageHost.hidden = true;
      editControlsPanel.hidden = false;
      resultSidePanel.hidden = true;
      return;
    }

    editToolbar.hidden = true;
    compareToolbar.hidden = false;
    canvasStage.hidden = true;
    compareStageHost.hidden = false;
    editControlsPanel.hidden = true;
    resultSidePanel.hidden = false;

    const isSplit = compareState.mode === "split";
    cmpSingleModeBtn.classList.toggle("is-active", !isSplit);
    cmpSplitModeBtn.classList.toggle("is-active", isSplit);
    holdOriginalBtn.hidden = isSplit;
    holdOriginalBtn.classList.toggle("is-holding", Boolean(compareState.holdingBefore));
    holdOriginalBtn.textContent = compareState.holdingBefore ? "👁 正在显示改前原图" : "👁 按住看原图";

    clear(compareStageHost);
    if (isSplit) {
      compareStageHost.appendChild(el("div", { class: "ire-split-grid" },
        el("div", { class: "ire-split-pane" },
          el("span", { class: "ire-compare-tag is-before" }, "改前原图"),
          bindLocalImgFallback(el("img", {
            class: "ire-compare-img",
            src: compareState.beforeUrl,
            alt: "改前原图",
          }))
        ),
        el("div", { class: "ire-split-pane" },
          el("span", { class: "ire-compare-tag is-after" }, "✓ 改后新图"),
          bindLocalImgFallback(el("img", {
            class: "ire-compare-img",
            src: compareState.afterUrl,
            alt: "改后新图",
          }))
        )
      ));
    } else {
      const showBefore = Boolean(compareState.holdingBefore);
      compareStageHost.appendChild(el("div", { class: "ire-single-compare" },
        el("span", {
          class: "ire-compare-tag " + (showBefore ? "is-before" : "is-after"),
        }, showBefore ? "改前原图" : "✓ 改后新图"),
        bindLocalImgFallback(el("img", {
          class: "ire-compare-img",
          src: showBefore ? compareState.beforeUrl : compareState.afterUrl,
          alt: showBefore ? "改前原图" : "改后新图",
        }))
      ));
    }
  }

  function syncAll() {
    undoBtn.disabled = isRunning || markers.length === 0;
    clearMarkersBtn.disabled = isRunning || markers.length === 0;
    globalNoteInput.disabled = isRunning;
    modelTriggerBtn.disabled = isRunning;
    runEditBtn.disabled = isRunning;
    runEditBtn.textContent = isRunning ? "正在局部精修…" : "✨ 执行局部精修";
    progressOverlay.hidden = !isRunning;

    renderOverlayMarkers();
    renderMarkersList();
    syncComparisonStage();
  }

  function cleanupAsyncWatchers() {
    if (elapsedTimer) {
      clearInterval(elapsedTimer);
      elapsedTimer = null;
    }
    if (pollTimer) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
    if (unsubEvents) {
      try { unsubEvents(); } catch {}
      unsubEvents = null;
    }
  }

  function stopPollingAndReset(toastMsg = "") {
    cleanupAsyncWatchers();
    isRunning = false;
    runningRunId = "";
    runningImageId = "";
    cancelJobBtn.disabled = false;
    cancelJobBtn.textContent = "取消本次精修";
    if (!closed) {
      syncAll();
      if (toastMsg) toast(toastMsg);
    }
  }

  async function handleRunCompleted(runObj, imgObj, appliedNotes) {
    cleanupAsyncWatchers();
    const afterUrl = localImg(imgObj.path, 1440);
    // Pre-decode new image before revealing comparison so there is zero blank flash
    await new Promise((resolve) => {
      const pre = new Image();
      const done = () => resolve();
      pre.onload = done;
      pre.onerror = done;
      pre.src = afterUrl;
    });
    if (closed) return;

    invalidateApiCache(["/api/works", "/api/account/balance"]);
    isRunning = false;
    runningRunId = "";
    runningImageId = "";
    cancelJobBtn.disabled = false;
    cancelJobBtn.textContent = "取消本次精修";

    clear(resultSummaryList);
    appliedNotes.forEach((txt, i) => {
      resultSummaryList.appendChild(el("div", { class: "ire-result-note-item" },
        el("span", { class: "ire-row-num" }, String(i + 1)),
        el("span", null, txt)
      ));
    });

    compareState = {
      beforeUrl: currentPreviewUrl,
      afterUrl,
      mode: "hold",
      holdingBefore: false,
      result: {
        run: runObj,
        image: imgObj,
        runId: runObj.id,
        imageId: imgObj.id,
        path: imgObj.path,
        thumb: imgObj.thumb || imgObj.path,
        width: imgObj.width || 0,
        height: imgObj.height || 0,
      },
    };
    syncAll();
    inkFeedback("局部精修完成", { icon: "check", tone: "seal" });
  }

  function watchJobCompletion(runId, imageId, appliedNotes) {
    let checking = false;
    const checkOnce = async () => {
      if (closed || !isRunning || runningRunId !== runId || checking) return;
      checking = true;
      try {
        const detail = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
        if (closed || !isRunning || runningRunId !== runId) return;
        const r = detail?.run;
        const imgs = Array.isArray(r?.images) ? r.images : [];
        const im = (imageId ? imgs.find((x) => x.id === imageId) : null) || imgs[0];
        if (!im) return;
        if (im.status === "done" && im.path) {
          await handleRunCompleted(r, im, appliedNotes);
          return;
        }
        if (im.status === "failed" || im.status === "canceled") {
          stopPollingAndReset(im.error || (im.status === "canceled" ? "精修已取消" : "局部精修失败，请微调描述后重试"));
          return;
        }
        if (im.status === "running") {
          progressTextEl.textContent = "AI 正在按编号位置精准重绘局部细节…";
        }
      } catch {
        // Keep polling transiently
      } finally {
        checking = false;
      }
      if (!closed && isRunning && runningRunId === runId) {
        pollTimer = setTimeout(checkOnce, 2000);
      }
    };

    unsubEvents = onEvent((msg) => {
      if (closed || !isRunning) return;
      if (msg.type !== "job" && msg.type !== "run") return;
      const rid = msg.data?.runId || msg.data?.id;
      if (rid && rid === runId) {
        clearTimeout(pollTimer);
        void checkOnce();
      }
    });

    pollTimer = setTimeout(checkOnce, 1500);
  }

  async function executeRegionEdit(confirmed = false) {
    if (isRunning || closed) return;
    closeModelPopover();

    if (!markers.length) {
      pulseAnchor(canvasHintText, "seal");
      toast("请先在左侧图片上拖拽框选或点击要修改的位置");
      return;
    }

    const emptyMarker = markers.find((m) => !String(m.text || "").trim());
    if (emptyMarker) {
      activeMarkerId = emptyMarker.id;
      syncOverlaySelectionOnly();
      const inp = markerInputs.get(emptyMarker.id);
      if (inp) inp.focus({ preventScroll: true });
      toast("请为每个标记填写修改内容（或删除不需要的空标记）");
      return;
    }

    if (isSiteImageModelRef(selectedModelRef) && !isLoggedIn()) {
      const ok = await ensureLoggedIn({
        mode: "feature",
        featureName: "局部改图精修",
        allowByok: true,
      });
      if (!ok || closed) return;
      modelsData.loggedIn = true;
      economyState.loggedIn = true;
    }

    if (preflightGeneratePermissions({
      modelRef: selectedModelRef,
      items: [],
      resolution: selectedResolution,
      imageCount: 1,
      stacked: true,
      actionLabel: "继续精修",
      onUnlocked: () => {
        if (!closed) void executeRegionEdit(confirmed);
      },
    })) {
      return;
    }

    isRunning = true;
    runningStartedAt = Date.now();
    progressTextEl.textContent = "正在生成局部遮罩与编号指引图…";
    progressElapsedEl.textContent = "仅修改框选/打点区域，保持原图其余部分不变";
    syncAll();

    let launchedAsyncJob = false;
    try {
      const cleanImg = await loadCleanCanvasImage(currentRawUrl || currentPreviewUrl);
      if (closed) return;
      const effRatio = effectiveRatio || snapRatioFromDimensions(cleanImg.naturalWidth, cleanImg.naturalHeight, "3:4");
      effectiveRatio = effRatio;

      const validMarkers = markers.map((m) => ({
        ...m,
        text: String(m.text || "").trim(),
      }));
      const { maskDataUrl, annotatedGuideDataUrl } = buildRegionEditCanvases(cleanImg, validMarkers);
      const cleanGlobalNote = String(globalNote || "").trim();
      const appliedNotes = validMarkers.map((m) => m.text);
      const summaryText = appliedNotes.join("；").slice(0, 120) || "局部精修";

      const annotationsPayload = validMarkers.map((m) => {
        const item = {
          x: Number(clamp01(m.x).toFixed(4)),
          y: Number(clamp01(m.y).toFixed(4)),
          text: m.text,
        };
        if (m.kind === "box" && m.w > 0 && m.h > 0) {
          item.w = Number(clamp01(m.w).toFixed(4));
          item.h = Number(clamp01(m.h).toFixed(4));
        }
        return item;
      });

      progressTextEl.textContent = "正在提交局部精修任务…";
      const res = await api("POST", "/api/generate", {
        mode: "edit",
        title: `${baseTitle} · 局部精修`.slice(0, 28),
        originalRequest: summaryText,
        refs: [currentRefPath],
        refMeta: [{
          index: 1,
          source: "upload",
          role: "edit",
          label: "待精修原图",
          localPath: currentRefPath,
        }],
        ...(currentParentRunId ? { parentId: currentParentRunId } : {}),
        annotations: annotationsPayload,
        maskDataUrl,
        annotatedGuideDataUrl,
        items: [{
          theme: summaryText,
          ratio: effRatio,
          mode: "图文",
          ...(cleanGlobalNote ? { extra: cleanGlobalNote } : {}),
        }],
        ...(cleanGlobalNote ? { input: { extra: cleanGlobalNote } } : {}),
        modelRef: selectedModelRef,
        resolution: selectedResolution,
        quality: "standard",
        confirmed: Boolean(confirmed),
        directPrompt: false,
      });

      if (closed) return;

      if (res?.needConfirm) {
        isRunning = false;
        syncAll();
        const ok = await confirmModal({
          title: "费用二次确认",
          tone: "billing",
          message: `本次局部精修预计使用网站计费额度 ${money(res.totalCents)}（含免费次数 ${res.freeCount} 次），超过单次确认阈值 ${money(res.limitCents)}。`,
          confirmText: "确认执行精修",
        });
        if (ok && !closed) {
          await executeRegionEdit(true);
        }
        return;
      }

      const newRun = res?.run;
      const imgs = res?.images || newRun?.images || [];
      const firstIm = imgs[0];
      if (!newRun?.id || !firstIm?.id) {
        throw new Error("未获取到精修任务 ID，请稍后重试");
      }

      if (firstIm.status === "done" && firstIm.path) {
        launchedAsyncJob = true;
        await handleRunCompleted(newRun, firstIm, appliedNotes);
        return;
      }

      launchedAsyncJob = true;
      runningRunId = newRun.id;
      runningImageId = firstIm.id;
      progressTextEl.textContent = "AI 正在按标记位置精修画面…";
      elapsedTimer = setInterval(() => {
        if (closed || !isRunning) return;
        const sec = Math.max(1, Math.round((Date.now() - runningStartedAt) / 1000));
        progressElapsedEl.textContent = `已耗时 ${sec}s · 仅重绘标注区域，其余画面保持不变`;
      }, 1000);
      watchJobCompletion(newRun.id, firstIm.id, appliedNotes);
    } catch (err) {
      if (!closed && !isAuthCanceledError(err)) {
        const handled = maybeHandleGenerationPermissionError(err, {
          resolution: selectedResolution,
          stacked: true,
          actionLabel: "继续精修",
          onRetry: () => {
            if (!closed) void executeRegionEdit(confirmed);
          },
          onSwitchTo1k: () => {
            selectedResolution = "1k";
            syncResButtons();
            void refreshQuoteBadge();
            if (!closed) void executeRegionEdit(false);
          },
        });
        if (!handled) {
          toast(err?.message || "提交局部精修失败");
        }
      }
    } finally {
      if (!launchedAsyncJob) {
        isRunning = false;
        if (!closed) syncAll();
      }
    }
  }

  let dlg = null;
  function closeEditorModal() {
    if (dlg && typeof dlg._closeSelf === "function") {
      dlg._closeSelf();
    }
  }

  dlg = showStackedModal(
    `🖌 局部改图 / 改字 · ${baseTitle}`,
    shell,
    [],
    {
      className: "modal-wide ire-modal",
      hideFooter: true,
      onClose: () => {
        closed = true;
        closeModelPopover();
        cleanupAsyncWatchers();
        if (!latestDeliveredResult && pendingDeliverOnClose && typeof onCompleted === "function") {
          onCompleted(pendingDeliverOnClose);
        }
      },
    }
  );

  syncAll();

  // Warm models & economy asynchronously if cache was cold
  if (!cachedModels) {
    api("GET", "/api/models").then((fresh) => {
      if (closed || !fresh) return;
      modelsData = fresh;
      if (!defaultModelRef && !savedStudioImgModel && fresh.defaultModel) {
        selectedModelRef = fresh.defaultModel;
      }
      modelLabelSpan.textContent = shortImageModelName(selectedModelRef, modelsData);
      void refreshQuoteBadge();
    }).catch(() => {});
  }
  if (!cachedBal && isLoggedIn()) {
    api("GET", "/api/account/balance?cached=1").then((fresh) => {
      if (closed || !fresh) return;
      economyState = parseEconomy(fresh);
      costBadgeEl.textContent = formatCostBadgeText();
    }).catch(() => {});
  }
  void refreshQuoteBadge();

  return dlg;
}
