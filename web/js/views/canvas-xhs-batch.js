import { api, clear, closeModal, confirmModal, copyText, el, imgCacheKey, inkFeedback, localImg, packImg, pulseAnchor, registerSaveShortcut, showModal, showStackedModal, toast } from "../api.js";
import { openMediaLightbox, revealWorkPath } from "../lightbox.js";
import { openPublishModal } from "./publish-modal.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { openSharedSkillPickerModal } from "../skills-ui.js";
import { extractVideoConfigFromNode } from "./canvas-novel-video.js";
import { openCustomLayoutStrategyModal, presetToCustomLayoutStrategy, summarizeCustomLayoutStrategy } from "./layout-strategy-modal.js";
import { buildGroupedModelSelect } from "./create.js";
import { RATIOS, isComicStoryboardLayout, openResourceDialog, randomFreeStyleCode, randomFreeStyleCodes, readModelPref, resourceDisplayCode, resourceId, resourceName, writeModelPref } from "./studio-controls.js";
import {
  buildNovelBibleFromNode, DIRECTOR_TEXT_OPTIONS,
  normalizeNovelCharacterItem,
  normalizeNovelPropItem,
  normalizeNovelSceneItem,
} from "./canvas-novel-promo.js";

function isBatchRunnerNode(n) {
  return Boolean(n && (n.type === "batch_runner" || n.type === "novel_director"));
}

export const XHS_BATCH_NODE_ENTRIES = [
  {
    type: "persona",
    name: "🪪 博主身份",
    group: "小红书批量",
    detail: "设定博主领域、受众、口吻与禁忌词，可保存复用并驱动批量选题与文案风格",
    out: true,
  },
  {
    type: "topics",
    name: "📋 批量选题",
    group: "小红书批量",
    detail: "AI 按身份批量出选题，支持人工审改、单篇张数设定，以及 .txt 文件导入/保存（一行一主题）",
    in: true,
    out: true,
  },
  {
    type: "batch_runner",
    name: "🔁 轮询出图+文",
    group: "小红书批量",
    detail: "统一管理风格策略（单风格/风格池/AI 决定）、图型比例与审核节奏，逐篇出图+配文并支持断点续跑",
    in: true,
  },
];

const GATE_MODES = [
  { id: "plan_first", group: "pause", short: "全部先审再出图", label: "先全出分镜，统一审文案", desc: "先规划全部篇目的分镜与图片文案并暂停，统一审改满意后再一键出图" },
  { id: "plan_each", group: "pause", short: "逐篇审完再出图", label: "逐篇出分镜，审完即出图", desc: "每篇先出分镜与图片文案即暂停，审改满意后立即出图再进入下一篇" },
  { id: "canary", group: "direct", short: "首篇出完暂停验收", label: "首篇试跑后暂停验收", desc: "第 1 篇直接出完图+文后暂停验收画风与文案，满意再自动跑完剩余" },
  { id: "auto", group: "direct", short: "全程不停直出", label: "全程不停，全自动直出", desc: "从主题 → 分镜设计 → 出图 → 配文一口气全部自动跑完" },
];

function isPlanPauseGate(mode) {
  return mode === "plan_first" || mode === "plan_each";
}

function isCoverSlide(sl, sIdx) {
  const role = String(sl?.role || "").trim().toLowerCase();
  if (role) return role === "cover";
  return sIdx === 0;
}

function slideUnifiedThemeText(sl) {
  const theme = String(sl?.theme || "").trim();
  const text = String(sl?.text || "").trim();
  if (!theme) return text;
  if (!text || theme.includes(text)) return theme;
  return `${theme}\n${text}`;
}

const XHS_HIDDEN_CARD_CONTEXT_MARKER = "背景上下文，仅供生图理解";

function effectiveSlideThemeForPreview(sl, sIdx, totalSlides = 0, topic = "", workflowKind = "xhs_batch") {
  const base = slideUnifiedThemeText(sl);
  if (!base) return "";
  const isNovel = String(workflowKind || "").trim().toLowerCase() === "novel_promo";
  if (isCoverSlide(sl, sIdx)) {
    if (isNovel) {
      if (sl.visualKind === "comic_panel" || sl.layout?.startsWith("SB-")) return base;
      return base.includes("封面") ? base : `小说推文悬念封面：${base}`;
    }
    return base.includes("小红书封面") ? base : `小红书封面图：${base}`;
  }
  if (isNovel || base.includes(XHS_HIDDEN_CARD_CONTEXT_MARKER)) {
    return base;
  }
  const pageNum = Math.max(2, Number(sIdx) + 1);
  const roleLabel = String(sl?.role || "").trim().toLowerCase() === "summary" ? "结尾总结卡片" : "内页卡片";
  const cardPos = totalSlides > 0
    ? `小红书图文笔记的第 ${pageNum}/${totalSlides} 张${roleLabel}`
    : `小红书图文笔记的第 ${pageNum} 张${roleLabel}`;
  const cleanTopic = String(topic || "").trim();
  const topicClause = cleanTopic ? `，所属整篇主题是：${cleanTopic}` : "";
  return `${base}\n（${XHS_HIDDEN_CARD_CONTEXT_MARKER}，严禁将括号内任何文字绘制或显示在图片上：本图是${cardPos}${topicClause}。请结合该总主题的领域场景与小红书卡片视觉节奏构图，图上文字仅呈现上方本页内容，切勿将平台名、页码卡片身份、总主题标注或本段说明画进图片。）`;
}

function resolveSlideImageFromDetail(item, sl, sIdx, runs = {}, imagesMap = {}) {
  if (sl?.imageId) {
    if (imagesMap && imagesMap[sl.imageId]) return imagesMap[sl.imageId];
    if (sl.imageRunId && runs?.[sl.imageRunId]?.images) {
      const hit = runs[sl.imageRunId].images.find((im) => im.id === sl.imageId);
      if (hit) return hit;
    }
    for (const runObj of Object.values(runs || {})) {
      const hit = (runObj?.images || []).find((im) => im.id === sl.imageId);
      if (hit) return hit;
    }
  }
  const runImgs = item?.runId ? (runs?.[item.runId]?.images || []) : [];
  if (runImgs.length) {
    return runImgs.find((im) => im.idx === sIdx) || runImgs[sIdx] || null;
  }
  return null;
}

function resolveTopicImagesFromDetail(item, runs = {}, imagesMap = {}) {
  const slides = Array.isArray(item?.planSlides) ? item.planSlides : [];
  if (slides.length) {
    return slides.map((sl, sIdx) => resolveSlideImageFromDetail(item, sl, sIdx, runs, imagesMap));
  }
  return item?.runId ? (runs?.[item.runId]?.images || []) : [];
}

function formatCopyStats(text) {
  const s = String(text || "");
  const chars = [...s].length;
  if (!chars) return "0 字";
  const lines = s.split(/\r?\n/).length;
  return lines > 1 ? `${chars} 字 · ${lines} 行` : `${chars} 字`;
}

// A pencil follows the same curve as the ink. Keep time across server repaints.
function reviewInkProgress(label) {
  const art = el("span", { class: "review-ink-art", "aria-hidden": "true" });
  art.innerHTML = `<svg viewBox="0 -12 116 78" fill="none" stroke="currentColor" stroke-linejoin="round" stroke-linecap="round" stroke-width="1.9">
    <path d="M23 18 Q53 14 86 16 L91 55 Q59 54 24 59Z" fill="#e5ceb0" stroke="#b39777" transform="translate(1 2)"/>
    <path d="M19 14 Q55 11 86 13 L89 53 Q56 52 21 56Z" fill="#fffaf0"/>
    <path d="M27 21l12-1m-12 6 23-1" stroke="#c8af91" stroke-width="1.5"/>
    <path class="review-ink-line" pathLength="1" d="M29 45 Q38 34 44 39 T57 36 Q65 26 74 36" stroke="#bc472b" stroke-width="2.6"/>
    <g class="review-ink-pencil">
      <path d="M0 0l3-12 23-25q3-3 7 1t1 7L11-4Z" fill="#ed8058"/>
      <path d="M0 0l3-12 8 8Z" fill="#ffe7b9"/><path d="M0 0l1-5 4 4Z" fill="currentColor"/>
      <path d="M7-9l19-21" stroke="#fff1cf"/><path d="M22-33l8 8 3-3-8-8Z" fill="#ffebc5"/>
    </g>
    <path class="review-ink-spark" d="M9 27q0 6-6 7 6 0 7 6 0-6 5-7-5 0-6-6Zm87 14 4-3m-3 9 7 1" stroke="#b4472e"/>
  </svg>`;
  art.style.setProperty("--ink-phase", `-${performance.now() % 2400}ms`);
  return el("div", { class: "review-ink", role: "status" }, art, el("span", null, label));
}

function bindAutoGrowTextarea(ta, minHeight = 64, maxHeight = 240) {
  const resize = () => {
    if (!ta) return;
    ta.style.height = "auto";
    const next = Math.min(maxHeight, Math.max(minHeight, ta.scrollHeight + 2));
    ta.style.height = `${next}px`;
  };
  ta.addEventListener("input", resize);
  ta.addEventListener("wheel", (e) => {
    if (ta.scrollHeight > ta.clientHeight + 2) {
      e.stopPropagation();
    }
  }, { passive: true });
  // The studio measures all mounted editors together before restoring the viewport.
  ta.style.height = "auto";
}

const STYLE_STRATEGY_LABELS = {
  single: "单风格",
  pool_round_robin: "风格池 · 轮换",
  pool_ai: "风格池 · AI 优选",
  ai_auto: "AI 自由决定",
};

const IP_REF_MODES = [
  { id: "auto", label: "✨ AI 按分镜智能决定（推荐）", short: "智能出镜" },
  { id: "cover_summary", label: "🎯 仅封面与结尾页出镜", short: "首尾出镜" },
  { id: "all", label: "🪪 每页都带 IP 形象", short: "全页出镜" },
  { id: "none", label: "🚫 本批暂不带参考图", short: "暂不带图" },
];

const IP_REF_MODE_SHORT = Object.fromEntries(IP_REF_MODES.map((m) => [m.id, m.short]));

const TOPIC_STATUS_META = {
  pending: { label: "待执行", cls: "" },
  planning: { label: "规划分镜中…", cls: "badge-accent" },
  plan_ready: { label: "分镜已就绪", cls: "badge-accent" },
  generating: { label: "批量出图中…", cls: "badge-accent" },
  copywriting: { label: "生成文案中…", cls: "badge-accent" },
  assembling: { label: "组装笔记中…", cls: "badge-accent" },
  done: { label: "已完成", cls: "badge-ok" },
  partial: { label: "部分完成", cls: "badge-warn" },
  failed: { label: "失败", cls: "badge-err" },
  copy_failed: { label: "文案失败", cls: "badge-err" },
  skipped: { label: "已跳过", cls: "" },
};

const BATCH_STATUS_META = {
  idle: { label: "待启动", cls: "" },
  running: { label: "批量运行中…", cls: "badge-accent" },
  paused: { label: "已暂停", cls: "badge-warn" },
  paused_canary: { label: "首篇试跑待验收", cls: "badge-warn" },
  paused_plan_review: { label: "分镜待人工审校", cls: "badge-warn" },
  paused_error: { label: "异常暂停（可续跑）", cls: "badge-err" },
  paused_recovered: { label: "重启已恢复（待续跑）", cls: "badge-warn" },
  completed: { label: "全部完成", cls: "badge-ok" },
  canceled: { label: "已取消", cls: "" },
};

function appendNodes(parent, ...items) {
  for (const item of items) {
    if (item === null || item === undefined || item === false) continue;
    if (Array.isArray(item)) appendNodes(parent, ...item);
    else parent.append(item);
  }
  return parent;
}

function clampInt(val, min, max, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
}

export function normalizeXhsBatchNode(n, catalog) {
  if (n.type === "persona") {
    return {
      ...n,
      title: n.title || "1. 博主身份",
      presetId: String(n.presetId || ""),
      name: String(n.name || ""),
      niche: String(n.niche || ""),
      audience: String(n.audience || ""),
      tone: String(n.tone || "干货种草"),
      pillars: String(n.pillars || ""),
      taboos: String(n.taboos || ""),
      ipDescription: String(n.ipDescription || ""),
      refSpecs: Array.isArray(n.refSpecs) ? n.refSpecs.filter(Boolean) : [],
      ipRefMode: ["auto", "cover_summary", "all", "none"].includes(n.ipRefMode) ? n.ipRefMode : "auto",
      defaultStyle: String(n.defaultStyle || ""),
      defaultLayout: String(n.defaultLayout || ""),
      defaultRatio: String(n.defaultRatio || "3:4"),
      defaultImageCount: clampInt(n.defaultImageCount, 1, 20, 6),
    };
  }
  if (n.type === "topics") {
    const defCnt = clampInt(n.defaultImageCount, 1, 20, 6);
    const rawItems = Array.isArray(n.items) ? n.items : [];
    return {
      ...n,
      title: n.title || "2. 批量选题清单",
      generateCount: clampInt(n.generateCount, 1, 30, 6),
      defaultImageCount: defCnt,
      direction: String(n.direction || ""),
      modelRef: String(n.modelRef || ""),
      topicFilePath: String(n.topicFilePath || ""),
      items: rawItems.map((it, idx) => ({
        id: String(it?.id || `tp_${Math.random().toString(36).slice(2, 8)}`),
        index: idx,
        topic: String(it?.topic || ""),
        angle: String(it?.angle || ""),
        imageCount: clampInt(it?.imageCount, 1, 20, defCnt),
        styleOverride: String(it?.styleOverride || ""),
        enabled: it?.enabled !== false,
        status: String(it?.status || (it?.enabled === false ? "skipped" : "pending")),
      })),
    };
  }
  if (n.type === "batch_runner") {
    const existingStyle1 = String(n.style1 || "").trim();
    const hasPool = Array.isArray(n.stylePool);
    const initialPool = (!existingStyle1 && !hasPool)
      ? Array.from(new Set(randomFreeStyleCodes(catalog?.styles, 2)))
      : [];
    const style1 = existingStyle1 || initialPool[0] || randomFreeStyleCode(catalog?.styles);
    const stylePool = hasPool
      ? n.stylePool.filter(Boolean)
      : (initialPool.length ? initialPool : Array.from(new Set([style1, ...randomFreeStyleCodes(catalog?.styles, 1, [style1])])));
    return {
      ...n,
      title: n.title || "3. 轮询出图 + 文案工厂",
      batchId: String(n.batchId || ""),
      gateMode: ["canary", "plan_first", "plan_each", "auto"].includes(n.gateMode) ? n.gateMode : "canary",
      styleStrategy: ["single", "pool_round_robin", "pool_ai", "ai_auto"].includes(n.styleStrategy) ? n.styleStrategy : "single",
      style1,
      layout: String(n.layout ?? ""),
      ratio: String(n.ratio || "3:4"),
      stylePool,
      onError: n.onError === "skip" ? "skip" : "pause",
      ipRefMode: ["auto", "cover_summary", "all", "none"].includes(n.ipRefMode) ? n.ipRefMode : "",
      modelRef: String(n.modelRef || ""),
      resolution: ["1k", "2k", "4k"].includes(n.resolution) ? n.resolution : "1k",
      platform: String(n.platform || "xiaohongshu"),
      tone: String(n.tone || "干货种草"),
      copyModelRef: String(n.copyModelRef || ""),
      copyRequirement: String(n.copyRequirement || ""),
      skillIds: Array.isArray(n.skillIds) ? n.skillIds.filter(Boolean) : [],
      planSkillIds: Array.isArray(n.planSkillIds) ? n.planSkillIds.filter(Boolean) : [],
    };
  }
  return n;
}

export function createXhsBatchController({
  state,
  ctx,
  catalog,
  modRes,
  recordEdit,
  renderWorkspace,
  renderDrawer,
  saveCanvas,
  autoSaveExecutedCanvas,
  normalizeRefList,
  openRefPickerForList,
  openCanvasById = null,
  ensureNovelBibleReady = null,
  ensureNovelPipelineReady = null,
  ensureUpstreamRefsReady = null,
  getStage1GateMode = null,
  setStage1GateMode = null,
}) {
  let personasCache = [];
  let personasLoaded = false;
  const batchDetails = new Map(); // batchId -> { batch, stats, runs, posts, running }
  const busyNodes = new Set();
  let drawerRenderSeq = 0;
  let drawerFilter = "all"; // all | active | done | issue | pending
  let drawerSearch = "";
  let drawerPageLimit = 15;
  let drawerSelectedTopicId = "";
  let drawerLastAutoCanaryBatchId = "";
  let drawerLastAutoPlanReviewBatchId = "";
  let lastAutoStudioKey = "";
  const handledPauseErrorKeys = new Set();
  const replanning = new Map();
  let activeReviewStudio = null; // { batchId, refreshFromServer, close }
  let slideReviewModalOpen = false;
  let slideEditsDirty = false;
  let sseRefreshTimer = null;
  let activeBannerEl = null;
  let activeBannerBatchId = "";
  let cachedRecoverableItems = null;
  const RECOVERABLE_PAUSED_STATUSES = new Set([
    "paused",
    "paused_canary",
    "paused_plan_review",
    "paused_error",
    "paused_recovered",
  ]);

  function isBatchBoundOnCurrentCanvasNodes(batchId) {
    if (!batchId) return false;
    return (state.graph.nodes || []).some((n) => isBatchRunnerNode(n) && n.batchId === batchId);
  }

  function isBatchOnCurrentCanvas(batchId) {
    return isBatchBoundOnCurrentCanvasNodes(batchId);
  }

  function currentCanvasBatchFlavor() {
    if (state.onboardingActive) return "";
    const nodes = state.graph?.nodes || [];
    if (nodes.some((n) => n.type === "novel_director" || n.type === "novel_book" || n.type === "novel_source" || n.type === "novel_bible")) {
      return "novel_promo";
    }
    if (nodes.some((n) => n.type === "batch_runner" || n.type === "persona" || n.type === "topics")) {
      return "xhs_batch";
    }
    return "";
  }

  function hideRecoverBannerIfMatch(batchId = "") {
    if (!activeBannerEl) return;
    if (batchId && activeBannerBatchId && activeBannerBatchId !== batchId) return;
    activeBannerEl.hidden = true;
    clear(activeBannerEl);
    activeBannerBatchId = "";
  }

  function findStyleObj(code) {
    if (!code) return null;
    const key = String(code).trim().toUpperCase();
    return (catalog?.styles || []).find(s => String(resourceId(s)).toUpperCase() === key || resourceDisplayCode(s).toUpperCase() === key) || null;
  }

  function findLayoutObj(code) {
    if (!code) return null;
    const key = String(code).trim().toUpperCase();
    return (catalog?.layouts || []).find((l) => String(resourceId(l) || "").toUpperCase() === key) || null;
  }

  function styleModelCompatibilityWarning(code, modelRef) {
    if (!code || !modelRef) return "";
    const st = findStyleObj(code);
    if (!st) return "";
    const isProtected = Boolean((st.promptHidden || st.siteModelOnly || st.source === "exclusive" || st.source === "community") && !st.isMine);
    if (!isProtected) return "";
    const isSite = String(modelRef || "").trim().startsWith("site:");
    if (!isSite) return "仅网站模型";
    if (!st.unlocked) return "未解锁";
    return "";
  }

  function renderStyleChip(code, { size = "sm", reason = "", onRemove = null, onClick = null, modelRef = "" } = {}) {
    const st = findStyleObj(code);
    const name = st ? resourceName(st) : "";
    const displayCode = resourceDisplayCode(st) || code;
    const imgSrc = st?.image ? packImg(st.image, 160) : "";
    const warn = modelRef ? styleModelCompatibilityWarning(code, modelRef) : "";
    const tag = onClick ? "button" : "div";
    const attrs = {
      class: `pc-xhs-style-chip is-${size}` + (onClick ? " is-clickable" : "") + (warn ? " is-warn" : ""),
      title: [displayCode, resourceId(st) && resourceId(st) !== displayCode ? "本地 " + resourceId(st) : "", name, warn ? `⚠ ${warn}` : "", reason].filter(Boolean).join(" · "),
    };
    if (onClick) {
      attrs.type = "button";
      attrs.onClick = onClick;
    }
    const thumb = imgSrc
      ? el("img", { class: "pc-xhs-style-thumb", src: imgSrc, alt: name || code, loading: "lazy" })
      : el("span", { class: "pc-xhs-style-thumb is-placeholder" }, "🎨");
    const subText = warn
      ? `${displayCode} · ⚠ ${warn}`
      : (reason ? `${displayCode} · ${reason}` : displayCode);
    const textCol = el("div", { class: "pc-xhs-style-meta" },
      el("strong", null, name || code || "未选择"),
      el("span", { class: "muted mono" + (warn ? " pc-xhs-warn-txt" : "") }, subText)
    );
    const rmBtn = onRemove
      ? el("button", {
          type: "button",
          class: "pc-xhs-chip-x",
          title: `移出 ${code}`,
          onClick: (e) => { e.stopPropagation(); onRemove(); },
        }, "×")
      : null;
    return el(tag, attrs, thumb, textCol, rmBtn);
  }

  async function ensurePersonasLoaded() {
    if (personasLoaded) return personasCache;
    try {
      const res = await api("GET", "/api/canvas/personas");
      personasCache = Array.isArray(res?.items) ? res.items : [];
      personasLoaded = true;
    } catch {
      personasCache = [];
    }
    return personasCache;
  }

  function upstreamNodesOf(nodeId, filterType = "") {
    const ids = (state.graph.edges || []).filter((e) => e.to === nodeId).map((e) => e.from);
    const out = [];
    for (const id of ids) {
      const n = (state.graph.nodes || []).find((x) => x.id === id);
      if (n && (!filterType || n.type === filterType)) out.push(n);
    }
    return out;
  }

  function findPersonaFor(node) {
    const direct = upstreamNodesOf(node.id, "persona")[0];
    if (direct) return direct;
    for (const tNode of upstreamNodesOf(node.id, "topics")) {
      const via = upstreamNodesOf(tNode.id, "persona")[0];
      if (via) return via;
    }
    return (state.graph.nodes || []).find((n) => n.type === "persona") || null;
  }

  function collectBatchVisualConfig(runnerNode, personaNode) {
    const refNodes = upstreamNodesOf(runnerNode.id, "reference");
    const paramNodes = upstreamNodesOf(runnerNode.id, "parameters");
    const firstVal = (arr) => (Array.isArray(arr) ? arr.find((x) => String(x || "").trim()) : "");

    let upStyle1 = "";
    let upStyle2 = "";
    let upLayout = "";
    let upRatio = "";
    let color = "";
    let tone = "";
    let mood = "";
    let mode = "graphic-text";
    let whitespace = "";
    let refs = [];

    for (const pn of paramNodes) {
      const f = pn.fields || {};
      const sVal = Array.isArray(f.style1) ? f.style1[0] : "";
      if (!upStyle1 && sVal) {
        if (typeof sVal === "object") {
          upStyle1 = String(sVal.style1 || "").trim();
          upStyle2 = String(sVal.style2 || "").trim();
        } else {
          upStyle1 = String(sVal).trim();
        }
      }
      if (!upLayout) upLayout = String(firstVal(f.layout) || "").trim();
      if (!upRatio) upRatio = String(firstVal(f.ratio) || "").trim();
      if (!color) color = String(firstVal(f.colors) || "").trim();
      if (!tone) tone = String(firstVal(f.tones) || "").trim();
      if (!mood) mood = Array.isArray(f.moods) ? f.moods.filter(Boolean).join("，") : "";
      if (firstVal(f.mode)) mode = String(firstVal(f.mode));
      if (!whitespace) whitespace = String(firstVal(f.whitespace) || "").trim();
      if (Array.isArray(f.refs)) refs = [...refs, ...f.refs];
    }
    const personaRefs = normalizeRefList
      ? normalizeRefList(personaNode?.refSpecs || [], "角色长相", String(personaNode?.ipDescription || "").trim())
      : [];
    for (const rn of refNodes) {
      if (Array.isArray(rn.refs)) refs = [...refs, ...rn.refs];
    }

    const cleanRefs = normalizeRefList ? normalizeRefList([...personaRefs, ...refs]) : [];
    const ipRefMode = runnerNode.ipRefMode || personaNode?.ipRefMode || "auto";
    const fallbackStyle = runnerNode._fallbackStyle || (runnerNode._fallbackStyle = randomFreeStyleCode(catalog?.styles));
    // Runner's own style1/layout/ratio is the single source of truth; upstream parameters act only as optional extras.
    return {
      modelRef: state.modelRef || runnerNode.modelRef || "",
      resolution: runnerNode.resolution || "1k",
      style1: String(runnerNode.style1 || "").trim() || upStyle1 || personaNode?.defaultStyle || runnerNode.stylePool?.[0] || fallbackStyle,
      style2: upStyle2,
      layout: runnerNode.layout !== undefined ? String(runnerNode.layout || "").trim() : (upLayout || personaNode?.defaultLayout || ""),
      comicNarration: runnerNode.comicNarration !== false,
      comicBubble: runnerNode.comicBubble !== false,
      ratio: String(runnerNode.ratio || "").trim() || upRatio || personaNode?.defaultRatio || "3:4",
      color,
      tone,
      mood,
      mode,
      whitespace,
      ipRefMode,
      refs: cleanRefs.map((r) => r.path),
      refSpecs: cleanRefs,
      refCount: cleanRefs.length,
      personaRefCount: personaRefs.length,
    };
  }

  const CUSTOM_PRESET_ID = "__custom__";

  function isBuiltinPresetId(id) {
    const raw = String(id || "").trim();
    if (!raw) return false;
    if (raw.startsWith("preset_")) return true;
    return Boolean(personasCache.find((p) => p.id === raw && p.builtin));
  }

  function derivePersonaNameFromNiche(niche, maxLen = 30) {
    const clean = String(niche || "").replace(/\s+/g, " ").trim();
    if (!clean) return "";
    return [...clean].slice(0, maxLen).join("").trim();
  }

  function personaObjFromNode(pNode) {
    if (!pNode) {
      return {
        name: "小红书博主",
        niche: "",
        audience: "",
        tone: "干货种草",
        pillars: "",
        taboos: "",
        defaultRatio: "3:4",
        defaultImageCount: 6,
      };
    }
    const presetId = String(pNode.presetId || "").trim();
    const isCustom = !presetId || presetId === CUSTOM_PRESET_ID;
    const nicheName = derivePersonaNameFromNiche(pNode.niche);
    const ipDesc = String(pNode.ipDescription || "").trim();
    const cleanIpRefs = normalizeRefList
      ? normalizeRefList(pNode.refSpecs || [], "角色长相", ipDesc).slice(0, 3)
      : [];
    return {
      id: isCustom || isBuiltinPresetId(presetId) ? "" : presetId,
      name: (isCustom ? (nicheName || pNode.name) : (pNode.name || nicheName)) || pNode.title || "博主身份",
      niche: pNode.niche || "",
      audience: pNode.audience || "",
      tone: pNode.tone || "干货种草",
      pillars: pNode.pillars || "",
      taboos: pNode.taboos || "",
      ipDescription: ipDesc,
      refSpecs: cleanIpRefs,
      ipRefMode: pNode.ipRefMode || "auto",
      defaultStyle: pNode.defaultStyle || "",
      defaultLayout: pNode.defaultLayout || "",
      defaultRatio: pNode.defaultRatio || "3:4",
      defaultImageCount: clampInt(pNode.defaultImageCount, 1, 20, 6),
    };
  }

  function syncNovelGraphFromAutopilotBatch(batch) {
    if (!batch || batch.workflowKind !== "novel_promo") return false;
    const nodes = state.graph?.nodes || [];
    const rNode = nodes.find((n) => n.type === "novel_director" && (n.batchId === batch.id || (batch.nodeId && n.id === batch.nodeId)));
    if (!rNode) return false;
    const bkNode = upstreamNodesOf(rNode.id, "novel_book")[0] || nodes.find((n) => n.type === "novel_book");
    const sNode = upstreamNodesOf(rNode.id, "novel_source")[0] || nodes.find((n) => n.type === "novel_source");
    const bNode = upstreamNodesOf(rNode.id, "novel_bible")[0] || nodes.find((n) => n.type === "novel_bible");

    let changed = false;
    const ap = batch.novelAutopilot;
    if (ap && ap.lastSliceEndRune > 0) {
      if (bkNode && ap.lastSliceEndRune > Number(bkNode.sliceEndRune || 0)) {
        bkNode.sliceStartRune = Number(ap.lastSliceStartRune || 0);
        bkNode.sliceEndRune = Number(ap.lastSliceEndRune || 0);
        if (ap.lastSliceLabel) bkNode.sliceLabel = ap.lastSliceLabel;
        changed = true;
      }
      if (sNode && ap.lastSliceEndRune > Number(sNode.sliceEndRune || 0)) {
        sNode.sliceStartRune = Number(ap.lastSliceStartRune || 0);
        sNode.sliceEndRune = Number(ap.lastSliceEndRune || 0);
        if (ap.lastSliceLabel) sNode.sliceLabel = ap.lastSliceLabel;
        changed = true;
      }
    }

    if (sNode && Array.isArray(batch.items) && batch.items.length > 0) {
      const curEps = Array.isArray(sNode.episodes) ? sNode.episodes : [];
      const curById = new Map(curEps.map((e) => [e.id, e]));
      const hasNewAppended = batch.items.some((it) => it.autoAppended && !curById.has(it.id));
      if (hasNewAppended || batch.items.length > curEps.length) {
        sNode.episodes = batch.items.map((it, idx) => {
          const prev = curById.get(it.id) || {};
          return {
            ...prev,
            id: it.id,
            index: idx,
            topic: it.topic || prev.topic || "",
            sourceLabel: it.sourceLabel || prev.sourceLabel || "",
            openingHook: it.openingHook || prev.openingHook || "",
            angle: it.angle || prev.angle || "",
            sourceExcerpt: it.sourceExcerpt || prev.sourceExcerpt || "",
            payoff: it.payoff || prev.payoff || "",
            cliffhanger: it.cliffhanger || prev.cliffhanger || "",
            suspense: it.suspense || prev.suspense || "",
            imageCount: it.imageCount || prev.imageCount || 7,
            styleOverride: it.styleOverride || prev.styleOverride || "",
            autoAppended: Boolean(it.autoAppended || prev.autoAppended),
            enabled: it.enabled !== false,
            status: it.status || prev.status || "pending",
          };
        });
        changed = true;
      }
    }

    if (bNode && batch.novelBible) {
      const nb = batch.novelBible;
      if (Array.isArray(nb.characters) && nb.characters.length > (bNode.characters?.length || 0)) {
        const prevMap = new Map((bNode.characters || []).map((c) => [c.id, c]));
        bNode.characters = nb.characters.map((ch, idx) => {
          const p = prevMap.get(ch.id);
          return normalizeNovelCharacterItem({ ...ch, layout: p?.layout || "", ratio: p?.ratio || "" }, idx);
        });
        changed = true;
      } else if (Array.isArray(nb.characters)) {
        // Sync any newly generated character refSpecs from autoCoreCharacterRefs
        const byName = new Map((bNode.characters || []).map((c) => [String(c.name || "").trim().toLowerCase(), c]));
        nb.characters.forEach((ch) => {
          if (ch.refSpecs?.length) {
            const hit = byName.get(String(ch.name || "").trim().toLowerCase());
            if (hit && !(hit.refSpecs?.length)) {
              hit.refSpecs = JSON.parse(JSON.stringify(ch.refSpecs));
              if (Array.isArray(hit.looks) && hit.looks[0] && !(hit.looks[0].refSpecs?.length)) {
                hit.looks[0].refSpecs = JSON.parse(JSON.stringify(ch.refSpecs));
              }
              changed = true;
            }
          }
        });
      }
      if (Array.isArray(nb.props) && nb.props.length > (bNode.props?.length || 0)) {
        const prevMap = new Map((bNode.props || []).map((p) => [p.id, p]));
        bNode.props = nb.props.map((pr, idx) => {
          const p = prevMap.get(pr.id);
          return normalizeNovelPropItem({ ...pr, layout: p?.layout || "", ratio: p?.ratio || "" }, idx);
        });
        changed = true;
      }
      if (Array.isArray(nb.scenes) && nb.scenes.length > (bNode.scenes?.length || 0)) {
        const prevMap = new Map((bNode.scenes || []).map((s) => [s.id, s]));
        bNode.scenes = nb.scenes.map((sc, idx) => {
          const p = prevMap.get(sc.id);
          return normalizeNovelSceneItem({ ...sc, layout: p?.layout || "", ratio: p?.ratio || "" }, idx);
        });
        changed = true;
      }
    }
    return changed;
  }

  function inspectNovelAutopilotBookState(runnerNode) {
    if (!runnerNode || runnerNode.type !== "novel_director") {
      return { isNovel: false, hasBook: false, hasMoreBook: false, bookId: "", remainingRunes: 0, totalRunes: 0, nextStartRune: 0, windowRunes: 12000 };
    }
    const nodes = state.graph?.nodes || [];
    const bkNode = upstreamNodesOf(runnerNode.id, "novel_book")[0] || nodes.find((n) => n.type === "novel_book");
    const sNode = upstreamNodesOf(runnerNode.id, "novel_source")[0] || nodes.find((n) => n.type === "novel_source");
    const bNode = upstreamNodesOf(runnerNode.id, "novel_bible")[0] || nodes.find((n) => n.type === "novel_bible");
    const liveBatch = runnerNode.batchId ? batchDetails.get(runnerNode.batchId)?.batch : null;
    const bookId = String(bkNode?.bookId || sNode?.bookId || liveBatch?.novelAutopilot?.bookId || "").trim();
    const totalRunes = Number(bkNode?.bookTotalRunes || sNode?.bookTotalRunes || 0);
    const nextStartRune = Math.max(
      Number(bkNode?.sliceEndRune || 0),
      Number(sNode?.sliceEndRune || 0),
      Number(liveBatch?.novelAutopilot?.nextStartRune || 0)
    );
    const windowRunes = clampInt(bkNode?.sliceWindowRunes || sNode?.sliceWindowRunes || liveBatch?.novelAutopilot?.windowRunes, 2000, 40000, 12000);
    const exhausted = Boolean(liveBatch?.novelAutopilot?.bookExhausted) || (totalRunes > 0 && nextStartRune >= totalRunes);
    const remainingRunes = totalRunes > 0 ? Math.max(0, totalRunes - nextStartRune) : 0;
    const lockedCharRefs = (bNode?.characters || []).filter((c) => c.refSpecs?.length).length;
    return {
      isNovel: true,
      hasBook: Boolean(bookId),
      hasMoreBook: Boolean(bookId && !exhausted),
      bookId,
      bookTitle: String(bkNode?.novelTitle || sNode?.novelTitle || bNode?.novelTitle || "").trim(),
      projectId: String(bkNode?.projectId || sNode?.projectId || bNode?.projectId || "").trim(),
      totalRunes,
      nextStartRune,
      remainingRunes,
      windowRunes,
      lockedCharRefs,
      sNode,
      bNode,
      bkNode,
    };
  }

  function buildNovelAutopilotConfig(runnerNode, overrides = {}) {
    const info = inspectNovelAutopilotBookState(runnerNode);
    if (!info.isNovel) return null;
    const { sNode, bNode } = info;
    return {
      enabled: overrides.enabled !== undefined ? Boolean(overrides.enabled) : Boolean(info.bookId),
      bookId: info.bookId,
      projectId: info.projectId,
      nextStartRune: info.nextStartRune,
      windowRunes: clampInt(overrides.windowRunes ?? info.windowRunes, 2000, 40000, 12000),
      splitMode: sNode?.splitMode === "single" ? "single" : "episodes",
      episodeCount: clampInt(sNode?.episodeCount, 0, 15, 0),
      episodeCountAuto: sNode?.episodeCountAuto !== false || !Number(sNode?.episodeCount),
      defaultImageCount: clampInt(sNode?.defaultImageCount, 1, 20, 7),
      imageCountAuto: Boolean(sNode?.imageCountAuto),
      narrativePov: sNode?.narrativePov || bNode?.narrativePov || "first_person",
      adaptStyle: sNode?.adaptStyle || "viral_hook",
      direction: String(sNode?.direction || "").trim(),
      analyzeModelRef: String(state.assistantModelRef || sNode?.analyzeModelRef || runnerNode.copyModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "").trim(),
      autoCoreCharacterRefs: Boolean(overrides.autoCoreCharacterRefs ?? runnerNode.autoCoreCharacterRefs),
      assetImageModelRef: String(bNode?.imageModelRef || "").trim(),
      assetResolution: String(bNode?.resolution || runnerNode.resolution || "1k").trim(),
    };
  }

  async function refreshBatchDetail(batchId, silent = true) {
    if (!batchId) return null;
    try {
      const res = await api("GET", `/api/canvas/batch/${encodeURIComponent(batchId)}`);
      if (res?.batch) {
        batchDetails.set(batchId, res);
        syncNovelGraphFromAutopilotBatch(res.batch);
        return res;
      }
    } catch (e) {
      if (!silent) toast(e.message || "加载批次状态失败");
    }
    return null;
  }

  function buildBatchPayloadFromNode(runnerNode) {
    if (runnerNode?.type === "novel_director") {
      const sNode = upstreamNodesOf(runnerNode.id, "novel_source")[0] || (state.graph.nodes || []).find((n) => n.type === "novel_source");
      const bNode = upstreamNodesOf(runnerNode.id, "novel_bible")[0] || (state.graph.nodes || []).find((n) => n.type === "novel_bible");
      const cNode = upstreamNodesOf(runnerNode.id, "copy")[0];
      const novelBible = buildNovelBibleFromNode(bNode, sNode, runnerNode);
      const defImgCnt = clampInt(sNode?.defaultImageCount, 1, 20, 7);
      const visualConfig = collectBatchVisualConfig(runnerNode, null);
      Object.assign(visualConfig, DIRECTOR_TEXT_OPTIONS, { mode: "graphic-text" });
      const canonicalBibleStyle = String(bNode?.style || novelBible?.style || runnerNode.style1 || "").trim();
      if (canonicalBibleStyle) {
        visualConfig.style1 = canonicalBibleStyle;
      }
      const persona = {
        name: novelBible?.title || sNode?.novelTitle || "小说推文导演",
        niche: novelBible?.genre ? `小说漫画推文（${novelBible.genre}）` : "小说漫画推文",
        audience: "小说读者与漫剧受众",
        tone: runnerNode.tone || "悬念沉浸",
        pillars: novelBible?.worldSummary || "",
        taboos: "严禁剧透大结局，严禁人物串脸与设定前后矛盾",
        defaultStyle: canonicalBibleStyle || runnerNode.style1 || "",
        defaultLayout: runnerNode.layout || "SB-002",
        defaultRatio: runnerNode.ratio || "3:4",
        defaultImageCount: defImgCnt,
      };
      // A one-episode adaptation can have an older, abbreviated AI synopsis.
      // Never substitute an entire chapter for a multi-episode excerpt.
      const script = sNode?.episodes?.length === 1 &&
        (sNode.sourceMode === "script" || sNode.novelStudioRef?.useAdaptation) &&
        /^(?:\s*)[【\[](?:画面|旁白|SFX|音效)[】\]]/im.test(sNode.novelText || "")
        ? sNode.novelText : "";
      const items = (sNode?.episodes || []).map((ep, idx) => ({
        id: ep.id,
        index: idx,
        topic: String(ep.topic || "").trim(),
        sourceLabel: String(ep.sourceLabel || "").trim(),
        openingHook: String(ep.openingHook || "").trim(),
        angle: String(ep.angle || "").trim(),
        sourceExcerpt: String(script || ep.sourceExcerpt || "").trim(),
        payoff: String(ep.payoff || "").trim(),
        cliffhanger: String(ep.cliffhanger || "").trim(),
        suspense: String(ep.suspense || "").trim(),
        imageCount: clampInt(ep.imageCount, 1, 20, defImgCnt),
        styleOverride: canonicalBibleStyle ? "" : String(ep.styleOverride || "").trim(),
        autoAppended: Boolean(ep.autoAppended),
        enabled: ep.enabled !== false,
      })).filter((it) => it.topic);

      const isGenericName = !state.name
        || state.name === "未命名画布"
        || state.name.startsWith("小说推文工坊");
      const batchTitle = isGenericName
        ? (novelBible?.title || sNode?.novelTitle || "小说漫画推文")
        : state.name;

      return {
        tNode: sNode,
        pNode: bNode,
        visualConfig,
        payload: {
          id: runnerNode.batchId || "",
          title: batchTitle,
          workflowKind: "novel_promo",
          formatStrategy: runnerNode.formatStrategy || "hybrid_promo",
          customLayoutStrategy: runnerNode.formatStrategy === "custom" ? (runnerNode.customLayoutStrategy || undefined) : undefined,
          storyboardStrategy: runnerNode.storyboardStrategy || undefined,
          novelBible,
          canvasId: state.docId || "",
          nodeId: runnerNode.id,
          persona,
          gateMode: runnerNode.gateMode || "plan_first",
          styleStrategy: canonicalBibleStyle ? "single" : runnerNode.styleStrategy || "single",
          stylePool: canonicalBibleStyle ? [] : (Array.isArray(runnerNode.stylePool) ? runnerNode.stylePool : []),
          onError: runnerNode.onError || "pause",
          visualConfig,
          copyConfig: {
            platform: cNode?.platform || runnerNode.platform || "xiaohongshu",
            tone: cNode?.tone || runnerNode.tone || "悬念沉浸",
            requirement: cNode?.requirement || runnerNode.copyRequirement || "",
            modelRef: state.assistantModelRef || cNode?.modelRef || runnerNode.copyModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
            skillIds: Array.isArray(cNode?.skillIds) && cNode.skillIds.length ? cNode.skillIds : (runnerNode.skillIds || []),
          },
          planSkillIds: Array.isArray(runnerNode.planSkillIds) ? runnerNode.planSkillIds.filter(Boolean) : [],
          items,
        },
      };
    }

    const pNode = findPersonaFor(runnerNode);
    const tNode = upstreamNodesOf(runnerNode.id, "topics")[0] || (state.graph.nodes || []).find((n) => n.type === "topics");
    const cNode = upstreamNodesOf(runnerNode.id, "copy")[0];
    const visualConfig = collectBatchVisualConfig(runnerNode, pNode);
    const persona = personaObjFromNode(pNode);
    if (tNode) persona.defaultImageCount = clampInt(tNode.defaultImageCount, 1, 20, 6);

    const items = (tNode?.items || []).map((it, idx) => ({
      id: it.id,
      index: idx,
      topic: String(it.topic || "").trim(),
      angle: String(it.angle || "").trim(),
      imageCount: clampInt(it.imageCount, 1, 20, persona.defaultImageCount),
      styleOverride: String(it.styleOverride || "").trim(),
      enabled: it.enabled !== false,
    })).filter((it) => it.topic);

    const isGenericCanvasName = !state.name
      || state.name === "未命名画布"
      || state.name === "小红书批量内容工厂（身份 → 选题 → 轮询图文）";
    const batchTitle = isGenericCanvasName
      ? (derivePersonaNameFromNiche(pNode?.niche) || persona.name || "小红书批量任务")
      : state.name;

    return {
      tNode,
      pNode,
      visualConfig,
      payload: {
        id: runnerNode.batchId || "",
        title: batchTitle,
        canvasId: state.docId || "",
        nodeId: runnerNode.id,
        persona,
        gateMode: runnerNode.gateMode || "canary",
        styleStrategy: runnerNode.styleStrategy || "single",
        stylePool: Array.isArray(runnerNode.stylePool) ? runnerNode.stylePool : [],
        onError: runnerNode.onError || "pause",
        visualConfig,
        copyConfig: {
          platform: cNode?.platform || runnerNode.platform || "xiaohongshu",
          tone: cNode?.tone || runnerNode.tone || persona.tone || "干货种草",
          requirement: cNode?.requirement || runnerNode.copyRequirement || "",
          modelRef: state.assistantModelRef || cNode?.modelRef || runnerNode.copyModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
          skillIds: Array.isArray(cNode?.skillIds) && cNode.skillIds.length ? cNode.skillIds : (runnerNode.skillIds || []),
        },
        planSkillIds: Array.isArray(runnerNode.planSkillIds) ? runnerNode.planSkillIds.filter(Boolean) : [],
        items,
        topicFilePath: tNode?.topicFilePath || "",
      },
    };
  }

  // ==================== Node 1: Persona ====================
  function renderPersonaNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body", style: { gap: "8px" } });

    const presetSel = el("select", {
      class: "select select-sm",
      style: { flex: "1", minWidth: "0" },
      "aria-label": "选择博主预设或已存身份",
    });

    const delPresetBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-danger",
      style: { flexShrink: "0", display: "none", padding: "4px 8px" },
      hidden: true,
      "aria-label": "删除当前常用身份",
      title: "删除当前选中的常用身份",
    }, "🗑");

    const getSelectedCustomPersona = () =>
      personasCache.find((p) => !p.builtin && p.id === node.presetId) || null;

    const syncDelBtn = () => {
      const cur = getSelectedCustomPersona();
      delPresetBtn.hidden = !cur;
      delPresetBtn.disabled = !cur;
      delPresetBtn.style.display = cur ? "" : "none";
      delPresetBtn.title = cur ? `删除常用身份「${cur.name}」` : "仅可删除「我的」常用身份";
    };

    const fillPresets = () => {
      clear(presetSel);
      presetSel.appendChild(el("option", { value: CUSTOM_PRESET_ID }, "✨ 其他（自定义空白身份）"));

      const customList = personasCache.filter((p) => !p.builtin);
      const builtinList = personasCache.filter((p) => p.builtin);
      if (customList.length) {
        const grp = el("optgroup", { label: "我的常用身份" });
        customList.forEach((p) => {
          grp.appendChild(el("option", { value: p.id }, `[我的] ${p.name}`));
        });
        presetSel.appendChild(grp);
      }
      if (builtinList.length) {
        const grp = el("optgroup", { label: "内置博主预设" });
        builtinList.forEach((p) => {
          grp.appendChild(el("option", { value: p.id }, `[内置] ${p.name}`));
        });
        presetSel.appendChild(grp);
      }

      const curId = String(node.presetId || "").trim();
      if (curId && curId !== CUSTOM_PRESET_ID && !personasLoaded) {
        const tag = curId.startsWith("preset_") ? "内置" : "我的";
        presetSel.appendChild(el("option", { value: curId }, `[${tag}] ${node.name || curId}`));
      }

      const hasCur = Boolean(curId && curId !== CUSTOM_PRESET_ID && Array.from(presetSel.options).some((opt) => opt.value === curId));
      presetSel.value = hasCur ? curId : CUSTOM_PRESET_ID;
      syncDelBtn();
    };
    fillPresets();
    if (!personasLoaded) {
      ensurePersonasLoaded().then(() => fillPresets());
    }

    const nicheIn = el("input", {
      class: "input",
      type: "text",
      value: node.niche || "",
      placeholder: "例如：宠物博主（柯基科学喂养与新手避坑）",
    });

    const audienceIn = el("input", {
      class: "input",
      type: "text",
      value: node.audience || "",
      placeholder: "例如：18-35岁新手铲屎官、注重性价比",
    });

    const toneSel = el("select", { class: "select select-sm" },
      ...["干货种草", "真实体验", "痛点反常识", "温暖治愈", "幽默吐槽", "极简清单"].map((t) =>
        el("option", { value: t, selected: (node.tone || "干货种草") === t }, t)
      )
    );

    const pillarsIn = el("textarea", {
      class: "textarea",
      rows: "2",
      style: { minHeight: "48px", fontSize: "12px" },
      placeholder: "内容方向：如 避坑指南 / 实测对比 / 季节清单…",
    });
    pillarsIn.value = node.pillars || "";

    const taboosIn = el("input", {
      class: "input",
      type: "text",
      value: node.taboos || "",
      placeholder: "禁忌/避雷：如 不制造焦虑、不用广告腔",
    });

    const detachBuiltinOnEdit = () => {
      if (isBuiltinPresetId(node.presetId)) {
        node.presetId = CUSTOM_PRESET_ID;
        presetSel.value = CUSTOM_PRESET_ID;
        node.name = derivePersonaNameFromNiche(node.niche);
        syncDelBtn();
      }
    };

    delPresetBtn.addEventListener("click", () => {
      const cur = getSelectedCustomPersona();
      if (!cur) return;
      let deleting = false;
      const doDelete = async () => {
        if (deleting) return;
        deleting = true;
        try {
          await api("DELETE", `/api/canvas/personas/${encodeURIComponent(cur.id)}`);
          node.presetId = CUSTOM_PRESET_ID;
          node.name = derivePersonaNameFromNiche(node.niche);
          personasLoaded = false;
          await ensurePersonasLoaded();
          fillPresets();
          recordEdit(false);
          closeModal();
          pulseAnchor(null, "muted");
        } catch (e) {
          toast(e.message || "删除身份失败");
        } finally {
          deleting = false;
        }
      };
      showModal(
        "删除常用博主身份",
        el("div", { class: "col", style: { gap: "8px" } },
          el("div", null, `确定要删除常用身份「${cur.name}」吗？`),
          el("div", { class: "muted", style: { fontSize: "12px" } },
            "删除后将从「我的常用身份」列表移除，不会影响已生成的作品；当前表单已填写的内容会保留为自定义状态。"
          )
        ),
        [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", { type: "button", class: "btn btn-danger", onClick: doDelete }, "确认删除"),
        ]
      );
    });

    presetSel.addEventListener("change", () => {
      if (presetSel.value === CUSTOM_PRESET_ID) {
        node.presetId = CUSTOM_PRESET_ID;
        node.name = "";
        node.niche = "";
        node.audience = "";
        node.tone = "干货种草";
        node.pillars = "";
        node.taboos = "";
        node.ipDescription = "";
        node.refSpecs = [];
        node.ipRefMode = "auto";
        node.defaultStyle = "";
        node.defaultLayout = "";
        nicheIn.value = "";
        audienceIn.value = "";
        toneSel.value = "干货种草";
        pillarsIn.value = "";
        taboosIn.value = "";
        syncDelBtn();
        recordEdit(true);
        pulseAnchor();
        return;
      }
      const picked = personasCache.find((p) => p.id === presetSel.value);
      if (!picked) return;
      node.presetId = picked.id;
      node.name = picked.name || "";
      node.niche = picked.niche || "";
      node.audience = picked.audience || "";
      node.tone = picked.tone || "干货种草";
      node.pillars = picked.pillars || "";
      node.taboos = picked.taboos || "";
      node.ipDescription = picked.ipDescription || "";
      node.refSpecs = Array.isArray(picked.refSpecs) ? picked.refSpecs.map((r) => ({ ...r })) : [];
      node.ipRefMode = picked.ipRefMode || "auto";
      if (picked.defaultRatio) node.defaultRatio = picked.defaultRatio;
      if (picked.defaultImageCount) node.defaultImageCount = picked.defaultImageCount;
      recordEdit(true);
      pulseAnchor();
    });

    const savePresetBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { flexShrink: "0" },
      title: "保存当前身份到我的常用身份库，下次新建画布可直接复用",
      onClick: () => {
        const nicheTrimmed = String(node.niche || "").trim();
        if (!nicheTrimmed) {
          toast("请先填写博主身份定位");
          nicheIn.focus();
          return;
        }
        const existingCustom = personasCache.find((p) => !p.builtin && p.id === node.presetId);
        const nicheTitle = derivePersonaNameFromNiche(nicheTrimmed);
        const keepSavedName = Boolean(
          existingCustom
          && existingCustom.name
          && nicheTrimmed === String(existingCustom.niche || "").trim()
        );
        const defaultSaveName = (keepSavedName ? existingCustom.name : nicheTitle) || "自定义博主身份";

        const nameIn = el("input", {
          class: "input",
          type: "text",
          value: defaultSaveName,
          placeholder: "默认使用博主身份定位作为名称",
        });

        let saving = false;
        const doSave = async (asNew = false) => {
          if (saving) return;
          const finalName = nameIn.value.trim() || nicheTitle || "自定义博主身份";
          saving = true;
          try {
            const payload = {
              ...personaObjFromNode(node),
              id: !asNew && existingCustom ? existingCustom.id : "",
              name: finalName,
            };
            const res = await api("POST", "/api/canvas/personas", payload);
            if (res?.persona) {
              node.presetId = res.persona.id;
              node.name = res.persona.name;
              personasLoaded = false;
              await ensurePersonasLoaded();
              fillPresets();
              recordEdit(false);
              closeModal();
              inkFeedback("已保存身份", { tone: "seal" });
            }
          } catch (e) {
            toast(e.message || "保存身份失败");
          } finally {
            saving = false;
          }
        };

        nameIn.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") {
            e.preventDefault();
            doSave(false);
          }
        });

        const modalBody = el("div", { class: "col", style: { gap: "10px" } },
          el("label", { class: "pc-xhs-field" },
            el("span", null, "方案名称"),
            nameIn
          ),
          el("div", { class: "muted", style: { fontSize: "12px" } },
            "默认以「博主身份定位」作为方案标题，可按需微调，按回车即可保存。"
          )
        );
        const actions = [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        ];
        if (existingCustom) {
          actions.push(
            el("button", { type: "button", class: "btn", onClick: () => doSave(true) }, "另存为新身份"),
            el("button", { type: "button", class: "btn btn-primary", onClick: () => doSave(false) }, "覆盖更新")
          );
        } else {
          actions.push(
            el("button", { type: "button", class: "btn btn-primary", onClick: () => doSave(false) }, "保存")
          );
        }
        showModal("保存常用博主身份", modalBody, actions);
        nameIn.focus();
        nameIn.select();
      },
    }, "💾 存为常用");

    nicheIn.addEventListener("input", () => {
      node.niche = nicheIn.value;
      if (isBuiltinPresetId(node.presetId)) {
        detachBuiltinOnEdit();
      } else {
        const existingCustom = personasCache.find((p) => !p.builtin && p.id === node.presetId);
        if (!existingCustom || nicheIn.value.trim() !== String(existingCustom.niche || "").trim()) {
          node.name = derivePersonaNameFromNiche(nicheIn.value);
        }
      }
      recordEdit(false);
    });

    audienceIn.addEventListener("input", () => {
      node.audience = audienceIn.value;
      detachBuiltinOnEdit();
      recordEdit(false);
    });

    toneSel.addEventListener("change", () => {
      node.tone = toneSel.value;
      detachBuiltinOnEdit();
      recordEdit(false);
    });

    pillarsIn.addEventListener("input", () => {
      node.pillars = pillarsIn.value;
      detachBuiltinOnEdit();
      recordEdit(false);
    });

    taboosIn.addEventListener("input", () => {
      node.taboos = taboosIn.value;
      detachBuiltinOnEdit();
      recordEdit(false);
    });

    // Fixed IP character reference images (persisted with persona!)
    const ipRefs = normalizeRefList
      ? normalizeRefList(node.refSpecs || [], "角色长相", String(node.ipDescription || "").trim()).slice(0, 3)
      : [];
    const pickIpRefs = () => {
      if (!openRefPickerForList) {
        toast("参考图选择器暂不可用");
        return;
      }
      openRefPickerForList(ipRefs, {
        defaultRole: "角色长相",
        defaultNote: String(node.ipDescription || "").trim(),
        title: "选择固定 IP 形象参考图（建议 1~3 张）",
        onPicked: (next) => {
          node.refSpecs = (Array.isArray(next) ? next : []).slice(0, 3).map((r) => ({
            ...r,
            role: r.role || "角色长相",
          }));
          detachBuiltinOnEdit();
          recordEdit(true);
        },
      });
    };

    const ipSection = el("div", { class: "col pc-xhs-ip-box", style: { gap: "6px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
        el("span", { class: "pc-xhs-sec-label" }, `🪪 固定 IP 形象参考图${ipRefs.length ? ` (${ipRefs.length}/3)` : "（可选）"}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { padding: "2px 8px", fontSize: "11px" },
          onClick: pickIpRefs,
        }, ipRefs.length ? "更换/添加" : "+ 上传/选择")
      )
    );
    const ipDescIn = el("input", {
      class: "input",
      type: "text",
      value: node.ipDescription || "",
      placeholder: "固定 IP 外貌锚点（选填）：如 小灵通，圆框眼镜短发、薄荷绿卫衣",
      "aria-label": "固定 IP 外貌锚点",
    });
    ipDescIn.addEventListener("input", () => {
      node.ipDescription = ipDescIn.value;
      detachBuiltinOnEdit();
      recordEdit(false);
    });

    const ipModeSel = el("select", {
      class: "select",
      style: { fontSize: "11px", padding: "3px 6px", flex: "1" },
      "aria-label": "IP 出镜策略",
    }, ...IP_REF_MODES.map((m) => el("option", { value: m.id, selected: (node.ipRefMode || "auto") === m.id }, m.label)));
    ipModeSel.addEventListener("change", () => {
      node.ipRefMode = ipModeSel.value;
      detachBuiltinOnEdit();
      recordEdit(true);
    });

    const ipModeRow = el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
      el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "出镜策略"),
      ipModeSel
    );
    const syncIpModeVisibility = () => {
      ipModeRow.classList.toggle("hidden", !ipRefs.length && !String(node.ipDescription || "").trim());
    };
    syncIpModeVisibility();
    ipDescIn.addEventListener("input", syncIpModeVisibility);

    if (ipRefs.length) {
      const thumbRow = el("div", { class: "pc-xhs-ip-thumbs" });
      ipRefs.forEach((rf, rIdx) => {
        thumbRow.appendChild(el("div", { class: "pc-xhs-ip-thumb" },
          el("img", {
            src: localImg(rf.path, 160),
            alt: rf.label || `IP参考图 ${rIdx + 1}`,
            title: `${rf.label || `IP参考图 ${rIdx + 1}`}（点击预览）`,
            onClick: () => openMediaLightbox({
              items: ipRefs.map((x, k) => ({ path: x.path, title: x.label || `IP 参考图 ${k + 1}` })),
              index: rIdx,
              title: "固定 IP 形象参考图",
            }),
          }),
          el("button", {
            type: "button",
            class: "pc-xhs-ip-thumb-x",
            title: "移除此参考图",
            onClick: (e) => {
              e.stopPropagation();
              node.refSpecs = ipRefs.filter((_, k) => k !== rIdx);
              detachBuiltinOnEdit();
              recordEdit(true);
            },
          }, "×")
        ));
      });
      appendNodes(ipSection,
        thumbRow,
        ipDescIn,
        ipModeRow,
        el("div", { class: "muted", style: { fontSize: "10.5px", lineHeight: "1.4" } },
          "规划分镜时将按此策略带入固定 IP 形象，并随「存为常用」一起保存。"
        )
      );
    } else {
      appendNodes(ipSection,
        ipDescIn,
        ipModeRow,
        el("div", { class: "muted", style: { fontSize: "10.5px", lineHeight: "1.4" } },
          "上传固定 IP 参考图（或在画布旁接「参考图」节点一键生成定妆照）后，每篇笔记都会自动保持角色一致。"
        )
      );
    }

    appendNodes(wrap,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "nowrap" } }, presetSel, savePresetBtn, delPresetBtn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "博主身份定位"), nicheIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "目标受众"), audienceIn),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "表达口吻"),
        toneSel
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, "内容方向"), pillarsIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "禁忌/避雷"), taboosIn),
      ipSection
    );
    return [wrap];
  }

  // ==================== Node 2: Topics Queue (+ .txt I/O) ====================
  async function generateTopicsForNode(node, append = false) {
    if (busyNodes.has(node.id)) return;
    const pNode = findPersonaFor(node);
    const persona = personaObjFromNode(pNode);
    if (!persona.niche && !node.direction?.trim()) {
      toast("请先连接「博主身份」节点并填写身份定位，或在下方填写本批选题方向");
      return;
    }
    busyNodes.add(node.id);
    renderWorkspace();
    try {
      const res = await api("POST", "/api/canvas/topics/generate", {
        persona,
        count: clampInt(node.generateCount, 1, 30, 6),
        defaultImageCount: clampInt(node.defaultImageCount, 1, 20, 6),
        direction: node.direction || "",
        avoidTopics: append ? (node.items || []).map((it) => it.topic).filter(Boolean) : [],
        modelRef: state.assistantModelRef || node.modelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      });
      const incoming = Array.isArray(res?.items) ? res.items : [];
      if (!incoming.length) {
        toast("AI 未生成有效选题，请重试");
        return;
      }
      node.items = append ? [...(node.items || []), ...incoming] : incoming;
      node.items.forEach((it, idx) => { it.index = idx; });
      recordEdit(true);
      if (typeof autoSaveExecutedCanvas === "function") {
        void autoSaveExecutedCanvas({ reason: "xhs_topics" });
      }
      toast(`已生成 ${incoming.length} 条选题（共 ${node.items.length} 条），请人工审校后开跑`);
    } catch (e) {
      toast(e.message || "AI 生成选题失败");
    } finally {
      busyNodes.delete(node.id);
      renderWorkspace();
    }
  }

  async function saveTopicsToFile(node, pickDir = false) {
    const items = (node.items || []).filter((it) => String(it.topic || "").trim());
    if (!items.length) {
      toast("当前没有可保存的选题，请先生成或添加选题");
      return;
    }
    let dir = "";
    if (pickDir) {
      try {
        const picked = await api("POST", "/api/host/pick-directory", {});
        if (!picked?.path) return;
        dir = picked.path;
      } catch (e) {
        toast(e.message || "选择目录失败");
        return;
      }
    }
    const pNode = findPersonaFor(node);
    const runner = (state.graph.nodes || []).find((n) => n.type === "batch_runner");
    try {
      const res = await api("POST", "/api/canvas/topics/export-file", {
        personaLabel: pNode?.name || pNode?.niche || state.name || "小红书选题",
        defaultCount: clampInt(node.defaultImageCount, 1, 20, 6),
        styleStrategy: runner?.styleStrategy || "single",
        items,
        dir,
        reveal: true,
      });
      if (res?.path) {
        node.topicFilePath = res.path;
        recordEdit(true);
        toast(`已保存 ${res.count} 条选题到：${res.path}`);
      }
    } catch (e) {
      toast(e.message || "保存选题文件失败");
    }
  }

  function importTopicsFromFile(node, onImported = null) {
    const picker = el("input", { type: "file", accept: ".txt,.md,.tsv,.csv,text/plain", style: { display: "none" } });
    document.body.appendChild(picker);
    picker.addEventListener("change", async () => {
      const file = picker.files?.[0];
      picker.remove();
      if (!file) return;
      try {
        const text = await file.text();
        const res = await api("POST", "/api/canvas/topics/import-file", {
          content: text,
          defaultCount: clampInt(node.defaultImageCount, 1, 20, 6),
        });
        const parsed = Array.isArray(res?.items) ? res.items : [];
        if (!parsed.length) return;
        if (res?.meta?.defaultCount) node.defaultImageCount = res.meta.defaultCount;
        node.items = parsed;
        node.topicFilePath = file.name || "";
        recordEdit(true);
        toast(`已从「${file.name}」导入 ${parsed.length} 条选题`);
        onImported?.(parsed);
      } catch (e) {
        toast(e.message || "导入选题文件失败");
      }
    });
    picker.click();
  }

  function openTopicsReviewModal(node) {
    const listBox = el("div", { class: "col pc-xhs-topic-modal-list", style: { gap: "6px", maxHeight: "56vh", overflowY: "auto" } });
    const summaryEl = el("span", { class: "badge badge-accent" }, "");

    const paint = () => {
      clear(listBox);
      const items = node.items || [];
      const enabledItems = items.filter((it) => it.enabled !== false && String(it.topic || "").trim());
      const totalImgs = enabledItems.reduce((acc, it) => acc + clampInt(it.imageCount, 1, 20, node.defaultImageCount), 0);
      summaryEl.textContent = `已勾选 ${enabledItems.length} / ${items.length} 篇 · 共预计 ${totalImgs} 张图`;

      if (!items.length) {
        listBox.appendChild(el("div", { class: "muted", style: { padding: "14px", textAlign: "center" } }, "暂无选题，点击「+ 添加一条」或「📂 导入 .txt」开始。"));
        return;
      }

      items.forEach((it, idx) => {
        const chk = el("input", { type: "checkbox", checked: it.enabled !== false, "aria-label": `启用第 ${idx + 1} 条选题` });
        chk.addEventListener("change", () => { it.enabled = chk.checked; paint(); recordEdit(false); });

        const topicIn = el("input", { class: "input", type: "text", value: it.topic || "", placeholder: "输入本篇小红书主题…" });
        topicIn.addEventListener("input", () => { it.topic = topicIn.value; recordEdit(false); });

        const cntIn = el("input", {
          class: "input",
          type: "number",
          min: "1",
          max: "20",
          value: String(clampInt(it.imageCount, 1, 20, node.defaultImageCount)),
          style: { width: "58px", textAlign: "center" },
          title: "本篇配图张数 (1~20)",
        });
        cntIn.addEventListener("input", () => {
          it.imageCount = clampInt(cntIn.value, 1, 20, node.defaultImageCount);
          paint();
          recordEdit(false);
        });

        const pickTopicStyle = () => {
          openResourceDialog("为本篇指定画风（留空则跟随右侧批次策略）", catalog?.styles || [], it.styleOverride || "", (picked) => {
            it.styleOverride = picked || "";
            paint();
            recordEdit(true);
          }, { empty: "跟随批次风格策略", allowRandom: false, kind: "style" });
        };

        const styleControl = it.styleOverride
          ? renderStyleChip(it.styleOverride, { size: "xs", onClick: pickTopicStyle, onRemove: () => { it.styleOverride = ""; paint(); recordEdit(true); } })
          : el("button", { type: "button", class: "btn btn-sm", onClick: pickTopicStyle, title: "可选：为本篇单独指定画风" }, "画风: 跟随");

        const upBtn = el("button", {
          type: "button",
          class: "icon-btn",
          disabled: idx === 0,
          title: "上移",
          onClick: () => {
            const [moved] = node.items.splice(idx, 1);
            node.items.splice(idx - 1, 0, moved);
            paint();
            recordEdit(true);
          },
        }, "↑");

        const delBtn = el("button", {
          type: "button",
          class: "icon-btn",
          title: "删除此条",
          onClick: () => {
            node.items.splice(idx, 1);
            paint();
            recordEdit(true);
          },
        }, "×");

        listBox.appendChild(el("div", { class: "pc-xhs-topic-row" + (it.enabled === false ? " is-disabled" : "") },
          chk,
          el("span", { class: "muted mono", style: { width: "22px", fontSize: "11px" } }, `#${idx + 1}`),
          topicIn,
          el("div", { class: "row", style: { gap: "5px", flexShrink: "0", alignItems: "center" } },
            cntIn,
            el("span", { class: "muted", style: { fontSize: "11px" } }, "张"),
            styleControl,
            upBtn,
            delBtn
          )
        ));
      });
    };

    paint();

    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
        summaryEl,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              (node.items || []).forEach((it) => { it.enabled = true; });
              paint();
              recordEdit(true);
            },
          }, "全选"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              (node.items || []).forEach((it) => { it.enabled = false; });
              paint();
              recordEdit(true);
            },
          }, "全不选"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              node.items = [...(node.items || []), {
                id: `tp_${Math.random().toString(36).slice(2, 8)}`,
                topic: "",
                angle: "",
                imageCount: clampInt(node.defaultImageCount, 1, 20, 6),
                styleOverride: "",
                enabled: true,
                status: "pending",
              }];
              paint();
              recordEdit(true);
            },
          }, "+ 添加一条"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => importTopicsFromFile(node, paint) }, "📂 导入 .txt"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => saveTopicsToFile(node, false) }, "💾 保存到 topics/"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => saveTopicsToFile(node, true) }, "📁 另存为…")
        )
      ),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "纯文本格式：每行一个主题，用 | 分隔张数与可选画风（例：秋季显瘦大衣避坑 | 6 | FA-002）。"),
      listBox
    );

    showModal("📋 审核与编辑批量选题（Gate 1）", body, [
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          closeModal();
          renderWorkspace();
        },
      }, "完成审校"),
    ]);
  }

  function renderTopicsNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body", style: { gap: "8px" } });
    const pNode = findPersonaFor(node);
    const items = node.items || [];
    const enabledItems = items.filter((it) => it.enabled !== false && String(it.topic || "").trim());
    const totalImgs = enabledItems.reduce((acc, it) => acc + clampInt(it.imageCount, 1, 12, node.defaultImageCount), 0);
    const isBusy = busyNodes.has(node.id);

    const cntSel = el("input", {
      class: "input",
      type: "number",
      min: "1",
      max: "30",
      value: String(clampInt(node.generateCount, 1, 30, 6)),
      style: { width: "54px", textAlign: "center" },
      title: "AI 一次生成多少个选题",
    });
    cntSel.addEventListener("input", () => { node.generateCount = clampInt(cntSel.value, 1, 30, 6); recordEdit(false); });

    const defImgIn = el("input", {
      class: "input",
      type: "number",
      min: "1",
      max: "20",
      value: String(clampInt(node.defaultImageCount, 1, 20, 6)),
      style: { width: "50px", textAlign: "center" },
      title: "每篇默认图片张数 (1~20)",
    });
    defImgIn.addEventListener("input", () => { node.defaultImageCount = clampInt(defImgIn.value, 1, 20, 6); recordEdit(false); });

    const dirIn = el("input", {
      class: "input",
      type: "text",
      value: node.direction || "",
      placeholder: "可选：本批主题方向/季节热点（留空按身份发散）",
    });
    dirIn.addEventListener("input", () => { node.direction = dirIn.value; recordEdit(false); });

    const previewList = el("div", { class: "col pc-xhs-topics-preview", style: { gap: "5px" } });
    previewList.addEventListener("wheel", (e) => {
      if (previewList.scrollHeight > previewList.clientHeight) {
        e.stopPropagation();
      }
    }, { passive: true });
    items.forEach((it, idx) => {
      const chk = el("input", {
        type: "checkbox",
        checked: it.enabled !== false,
        "aria-label": `启用第 ${idx + 1} 条选题`,
      });
      chk.addEventListener("change", () => { it.enabled = chk.checked; recordEdit(true); });
      const txt = el("input", { class: "input pc-xhs-inline-in", type: "text", value: it.topic || "", placeholder: `选题 #${idx + 1}` });
      txt.addEventListener("input", () => { it.topic = txt.value; recordEdit(false); });
      const nIn = el("input", {
        class: "input pc-xhs-inline-cnt",
        type: "number",
        min: "1",
        max: "20",
        value: String(clampInt(it.imageCount, 1, 20, node.defaultImageCount)),
        title: "本篇张数 (1~20)",
      });
      nIn.addEventListener("input", () => { it.imageCount = clampInt(nIn.value, 1, 20, node.defaultImageCount); recordEdit(true); });
      const stObj = it.styleOverride ? findStyleObj(it.styleOverride) : null;
      const stBadge = it.styleOverride
        ? el("span", { class: "pc-xhs-mini-style-pill", title: `本篇指定画风：${it.styleOverride}${stObj ? ` ${resourceName(stObj)}` : ""}` },
            stObj?.image ? el("img", { src: packImg(stObj.image, 96), alt: "" }) : null,
            el("span", null, it.styleOverride)
          )
        : null;
      previewList.appendChild(el("div", { class: "pc-xhs-topic-mini" + (it.enabled === false ? " is-disabled" : "") },
        chk,
        el("span", { class: "pc-xhs-topic-idx mono" }, `${idx + 1}`),
        txt,
        nIn,
        el("span", { class: "muted", style: { fontSize: "10.5px" } }, "张"),
        stBadge
      ));
    });

    const downstreamRunners = (state.graph.edges || [])
      .filter((e) => e.from === node.id)
      .map((e) => (state.graph.nodes || []).find((n) => n.id === e.to && n.type === "batch_runner"))
      .filter(Boolean);
    const hasRunningBatch = downstreamRunners.some((rn) => rn.batchId && batchDetails.get(rn.batchId)?.batch?.status === "running");

    const selectToolbar = items.length
      ? el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("span", { class: "muted", style: { fontSize: "11px" } }, `全部选题（共 ${items.length} 条，勾谁跑谁）`),
          el("div", { class: "row", style: { gap: "4px" } },
            el("button", {
              type: "button",
              class: "pc-xhs-mini-link",
              onClick: () => {
                items.forEach((it) => { it.enabled = true; });
                recordEdit(true);
              },
            }, "全选"),
            el("button", {
              type: "button",
              class: "pc-xhs-mini-link",
              onClick: () => {
                items.forEach((it) => { it.enabled = false; });
                recordEdit(true);
              },
            }, "全不选")
          )
        )
      : null;

    appendNodes(wrap,
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
        el("span", { class: "badge" + (pNode?.niche ? " badge-ok" : " badge-warn") }, pNode?.niche ? `身份：${(pNode.name || pNode.niche).slice(0, 14)}` : "待连博主身份"),
        el("span", { class: "badge badge-accent" }, `已选 ${enabledItems.length}/${items.length} 篇 · ${totalImgs} 图`)
      ),
      hasRunningBatch
        ? el("div", { class: "muted", style: { fontSize: "11px" } }, "提示：右侧批次正在运行，修改勾选/张数将在暂停续跑或下次启动时生效")
        : null,
      el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center", fontSize: "12px" } },
        el("span", { class: "muted" }, "出题"), cntSel, el("span", { class: "muted" }, "篇"),
        el("span", { class: "muted", style: { marginLeft: "4px" } }, "默认"), defImgIn, el("span", { class: "muted" }, "图/篇")
      ),
      dirIn,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: isBusy,
          onClick: () => generateTopicsForNode(node, false),
        }, isBusy ? "AI 构思中…" : "✨ AI 批量出题"),
        items.length
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: isBusy,
              onClick: () => generateTopicsForNode(node, true),
            }, "+ 追加")
          : null,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => openTopicsReviewModal(node) }, "📋 审校全部")
      ),
      selectToolbar,
      previewList,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => saveTopicsToFile(node, false) }, "💾 保存 .txt"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => importTopicsFromFile(node) }, "📂 导入 .txt"),
        node.topicFilePath
          ? el("span", { class: "muted mono", style: { fontSize: "10.5px", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "145px" }, title: node.topicFilePath }, node.topicFilePath.split(/[\\/]/).pop())
          : null
      )
    );
    return [wrap];
  }

  function buildTopicPermissionCheckItems(batch, topicItem, slideIdx = -1) {
    const out = [];
    const vc = batch?.visualConfig || {};
    const baseStyle = topicItem?.resolvedStyle || topicItem?.styleOverride || vc.style1 || "";
    const baseStyle2 = vc.style2 || "";
    const baseLayout = vc.layout || "";
    const slides = Array.isArray(topicItem?.planSlides) ? topicItem.planSlides : [];
    if (slideIdx >= 0 && slides[slideIdx]) {
      const sl = slides[slideIdx];
      out.push({
        style: sl.style || sl.style1 || baseStyle,
        style2: sl.style2 || baseStyle2,
        layout: sl.layout || baseLayout,
      });
      return out;
    }
    if (slides.length) {
      for (const sl of slides) {
        out.push({
          style: sl?.style || sl?.style1 || baseStyle,
          style2: sl?.style2 || baseStyle2,
          layout: sl?.layout || baseLayout,
        });
      }
    }
    if (baseStyle || baseStyle2 || baseLayout) {
      out.push({ style: baseStyle, style2: baseStyle2, layout: baseLayout });
    }
    return out;
  }

  function buildBatchPermissionCheckItems(payload) {
    const out = [];
    const lay = payload.visualConfig?.layout || "";
    const strat = payload.styleStrategy || "single";
    if (strat === "single") {
      out.push({ style: payload.visualConfig?.style1 || "", style2: payload.visualConfig?.style2 || "", layout: lay });
    } else if (strat === "pool_round_robin" || strat === "pool_ai") {
      for (const code of (payload.stylePool || [])) {
        out.push({ style: code, layout: lay });
      }
    } else if (lay) {
      out.push({ layout: lay });
    }
    for (const it of (payload.items || [])) {
      if (it.enabled !== false && it.styleOverride) {
        out.push({ style: it.styleOverride, layout: lay });
      }
    }
    return out;
  }

  // ==================== Node 3: Batch Runner (Single Source of Truth for Style) ====================
  async function planDirectorScripts(node) {
    if (busyNodes.has(node.id)) return;
    busyNodes.add(node.id);
    try {
      if (node.batchId) {
        const detail = await refreshBatchDetail(node.batchId, false);
        if (detail?.batch) openReplanAll(detail.batch, node);
        return;
      }
      // First-time planning: open the exact same 2-layer progressive storyboard modal
      // so beginners can click "开始规划" in 1 click while power users can adjust count/rules first (#835).
      const { payload } = buildBatchPayloadFromNode(node);
      if (!payload.items.some((it) => it.enabled !== false)) {
        toast(node?.type === "novel_director"
          ? "请先在「1. 小说原作与分集」节点拆解或添加至少 1 集推文大纲"
          : "请先在上游「批量选题」节点中启用至少 1 条选题");
        return;
      }
      openReplanAll(payload, node, null, false, { initialStart: true });
    } finally {
      busyNodes.delete(node.id);
    }
  }

  async function startOrSyncBatch(node, opts = {}) {
    // Explicit script planning must never trigger upstream casting jobs.
    if (node?.type === "novel_director") {
      const gate = node.gateMode || "plan_first";
      const castMode = opts.planOnly ? "plan_only" : gate === "plan_first" ? "parallel" : "await";
      if (typeof ensureNovelPipelineReady === "function") {
        const pipeRes = await ensureNovelPipelineReady(node, { mode: castMode });
        if (pipeRes && pipeRes.ready === false) return;
      } else if (!opts.planOnly && typeof ensureNovelBibleReady === "function") {
        if (gate === "plan_first") {
          void ensureNovelBibleReady(node, { mode: "parallel" });
        } else {
          const castRes = await ensureNovelBibleReady(node, { mode: "await" });
          if (castRes && castRes.ok === false) return;
        }
      }
    }
    // Coordinate upstream IP character casting reference node(s) before XHS batch starts (#632):
    // automatically generates unlocked upstream reference(generate) nodes instead of running without locked refs.
    if (node?.type === "batch_runner" && !opts.skipRefGate && typeof ensureUpstreamRefsReady === "function") {
      const gateRes = await ensureUpstreamRefsReady(node, {
        downstreamLabel: node.title || "轮询出图+文",
        continueFn: () => { void startOrSyncBatch(node, { ...opts, skipRefGate: true }); },
        skipFn: () => { void startOrSyncBatch(node, { ...opts, skipRefGate: true }); },
      });
      if (!gateRes?.ready) return;
    }
    const { payload } = buildBatchPayloadFromNode(node);
    if (opts.planOnly) payload.gateMode = "plan_first";
    if (!payload.items.some((it) => it.enabled)) {
      toast(node?.type === "novel_director"
        ? "请先在「1. 小说原作与分集」节点拆解或添加至少 1 集推文大纲"
        : "请先在上游「批量选题」节点中启用至少 1 条选题");
      return;
    }
    if ((payload.styleStrategy === "pool_round_robin" || payload.styleStrategy === "pool_ai") && !(payload.stylePool || []).length) {
      toast("已选择「风格池」模式，请先至少添加 1 个画风到风格池");
      return;
    }
    if (!opts.planOnly && preflightGeneratePermissions({
      modelRef: payload.visualConfig?.modelRef || "",
      items: buildBatchPermissionCheckItems(payload),
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      actionLabel: "解锁并启动批跑",
      onUnlocked: () => {
        renderWorkspace();
        startOrSyncBatch(node);
      },
    })) {
      return;
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      await autoSaveExecutedCanvas({ reason: "batch_start", triggerAIName: false });
    } else if (state.dirty) {
      await saveCanvas();
    }
    payload.canvasId = state.docId || payload.canvasId;
    try {
      const res = await api("POST", "/api/canvas/batch/start", payload);
      if (res?.batch?.id) {
        node.batchId = res.batch.id;
        batchDetails.set(res.batch.id, res);
        state.activeBatchId = res.batch.id;
        state.activePanel = "batch";
        hideRecoverBannerIfMatch(res.batch.id);
        recordEdit(true);
        if (typeof autoSaveExecutedCanvas === "function") {
          await autoSaveExecutedCanvas({ reason: "batch_started", triggerAIName: true });
        } else {
          await saveCanvas();
        }
        toast(opts.planOnly ? "正在规划分镜，完成后进入审片台" : node?.type === "novel_director" ? "小说推文工作流已启动" : "批量小红书任务已启动");
      }
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        resolution: payload.visualConfig?.resolution || "1k",
        actionLabel: "解锁并启动批跑",
        onRetry: () => {
          renderWorkspace();
          void startOrSyncBatch(node, opts);
        },
      })) {
        return;
      }
      toast(e.message || "启动批跑失败");
    }
  }

  function openAutopilotModal(nodeOrBatchId, { beforeStart = null, onStarted = null } = {}) {
    let rNode = null;
    let batchId = "";
    if (nodeOrBatchId && typeof nodeOrBatchId === "object") {
      rNode = nodeOrBatchId;
      batchId = String(rNode.batchId || "");
    } else if (typeof nodeOrBatchId === "string") {
      batchId = nodeOrBatchId;
      rNode = (state.graph?.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === batchId) || null;
    }
    if (!rNode) {
      toast("未找到当前画布上的批量运行器或漫画推文导演台节点");
      return;
    }

    const liveDetail = batchId ? batchDetails.get(batchId) : null;
    const liveBatch = liveDetail?.batch || null;
    if (liveBatch?.status === "running") {
      toast("批量任务正在运行中，请先暂停后再调整定额连做篇数");
      return;
    }

    const { payload } = buildBatchPayloadFromNode(rNode);
    const bookState = inspectNovelAutopilotBookState(rNode);
    const mergedItems = Array.isArray(liveBatch?.items) && liveBatch.items.length >= payload.items.length
      ? liveBatch.items
      : payload.items;
    const enabledItems = mergedItems.filter((it) => it.enabled !== false && String(it.topic || "").trim());
    const doneCount = enabledItems.filter((it) => it.status === "done").length;
    const pendingCount = enabledItems.filter((it) => it.status !== "done" && it.status !== "skipped").length;
    const avgImgsPerPost = clampInt(
      enabledItems[0]?.imageCount || payload.persona?.defaultImageCount || (bookState.isNovel ? 7 : 6),
      1,
      12,
      bookState.isNovel ? 7 : 6
    );

    const linkedVideoNode = bookState.isNovel
      ? (state.graph?.nodes || []).find((n) => n.type === "novel_video") || null
      : null;
    let curCount = clampInt(rNode.autopilotCount || liveBatch?.runQuotaTarget || 10, 1, 50, 10);
    let curWindowRunes = bookState.windowRunes || 12000;
    let curAutoCoreRefs = Boolean(rNode.autoCoreCharacterRefs);
    let curAutoRenderVideo = Boolean(
      bookState.isNovel && (rNode.autoRenderVideo ?? (linkedVideoNode ? linkedVideoNode.autoRenderOnBatch !== false : false))
    );
    let curOnError = rNode.onError === "skip" ? "skip" : "pause";
    let submitting = false;

    const countIn = el("input", {
      type: "number",
      class: "input mono",
      min: "1",
      max: "50",
      value: String(curCount),
      style: { width: "86px", fontWeight: "700", textAlign: "center" },
      "aria-label": "连续制作篇数",
    });

    const presetWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
    const summaryBanner = el("div", {
      class: "col",
      style: {
        gap: "5px",
        padding: "10px 12px",
        borderRadius: "9px",
        background: "var(--paper)",
        border: "1px solid var(--line)",
        fontSize: "12px",
        lineHeight: "1.55",
      },
    });
    const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, `🚀 立即连做 ${curCount} 篇`);

    const syncDynamicSummary = () => {
      presetWrap.querySelectorAll("button[data-ap-preset]").forEach((btn) => {
        const active = Number(btn.dataset.apPreset) === curCount;
        btn.className = "btn btn-sm" + (active ? " btn-primary" : "");
      });
      clear(summaryBanner);

      const canRun = pendingCount > 0 || bookState.hasMoreBook;
      submitBtn.disabled = submitting || !canRun;
      submitBtn.textContent = submitting ? "⚡ 正在启动巡航…" : `🚀 立即连做 ${curCount} 篇`;

      if (submitting) {
        summaryBanner.appendChild(reviewInkProgress("正在启动连续制作"));
        return;
      }
      if (!canRun) {
        summaryBanner.style.borderColor = "rgba(183, 66, 39, 0.35)";
        appendNodes(summaryBanner,
          el("strong", { style: { color: "#b74227" } }, "⚠ 当前没有剩余待做篇目"),
          el("span", { class: "muted" }, bookState.isNovel
            ? (bookState.hasBook
                ? "当前挂载的小说书源已读至全书末尾，且所有已拆解分集均已完成。可在「1. 小说导入与管理」切换新书或调回选段起点。"
                : `当前已拆解的 ${doneCount} 集均已完成，且未挂载全本小说文件。请先在「1. 小说导入与管理」导入全本 .txt/.md 小说（支持自动往后切段连做），或在「2. 本章原文与分集」补充新原文。`)
            : `当前列表中的 ${doneCount} 篇选题均已完成，请先在「📋 批量选题」节点生成或导入更多选题后再启动连做。`
          )
        );
        return;
      }

      summaryBanner.style.borderColor = "var(--line)";
      if (bookState.isNovel && bookState.hasMoreBook) {
        const estTotalImgs = curCount * avgImgsPerPost;
        const needAutoSlice = curCount > pendingCount;
        appendNodes(summaryBanner,
          el("strong", { style: { color: "var(--accent)" } },
            `📚 小说连载定额巡航：已完成 ${doneCount} 篇 · 本轮目标连做 ${curCount} 篇（预计约 ${estTotalImgs} 张分镜图）`
          ),
          el("span", { class: "muted" }, needAutoSlice
            ? `先跑完当前队列待做的 ${pendingCount} 集，随后自动从《${bookState.bookTitle || "当前小说"}》游标（剩余约 ${(bookState.remainingRunes / 10000).toFixed(2)} 万字）按每段 ${(curWindowRunes / 10000).toFixed(1)} 万字顺延切取原文、AI 拆解分集并增量合并设定（已锁定的 ${bookState.lockedCharRefs} 位角色定妆图全程自动复用），精确完成满 ${curCount} 篇立即自动暂停验收！`
            : `当前队列已有 ${pendingCount} 集待做，本次将连续制作接下来 ${curCount} 集并自动归档至独立子文件夹，跑满立即暂停，剩余 ${pendingCount - curCount} 集与后续 ${(bookState.remainingRunes / 10000).toFixed(2)} 万字书源留待下一轮。`
          )
        );
      } else {
        const effRun = Math.min(curCount, pendingCount);
        const estImgs = effRun * avgImgsPerPost;
        appendNodes(summaryBanner,
          el("strong", { style: { color: "var(--accent)" } },
            `📋 列表定量连跑：已完成 ${doneCount} 篇 · 待做 ${pendingCount} 篇 → 本轮将连跑 ${effRun} 篇（约 ${estImgs} 张图）`
          ),
          el("span", { class: "muted" },
            effRun < curCount
              ? `当前列表剩余 ${pendingCount} 篇少于设定的 ${curCount} 篇，跑完剩余 ${effRun} 篇后将自动结束任务。`
              : `将按前两篇调好的当前锁定参数连续自动完成接下来 ${effRun} 篇（分镜 → 套图 → 文案 → 独立子目录归档），完成第 ${doneCount + effRun} 篇后立即自动暂停供你抽检！`
          )
        );
      }
    };

    [3, 5, 10, 15, 20].forEach((n) => {
      presetWrap.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm" + (curCount === n ? " btn-primary" : ""),
        "data-ap-preset": String(n),
        onClick: () => {
          curCount = n;
          countIn.value = String(n);
          syncDynamicSummary();
        },
      }, `${n} 篇${n === 10 ? "（推荐）" : ""}`));
    });
    presetWrap.appendChild(el("span", { class: "muted", style: { fontSize: "12px", marginLeft: "4px" } }, "自定义："));
    presetWrap.appendChild(countIn);
    countIn.addEventListener("input", () => {
      curCount = clampInt(countIn.value, 1, 50, 10);
      syncDynamicSummary();
    });

    const vc = payload.visualConfig || {};
    const lockedRecipeBox = el("div", {
      class: "row",
      style: { gap: "6px", flexWrap: "wrap", padding: "8px 10px", borderRadius: "8px", background: "rgba(181, 83, 47, 0.05)", border: "1px dashed rgba(181, 83, 47, 0.28)" },
    },
      el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "🔒 沿用当前已调优参数："),
      el("span", { class: "badge" }, `画风 ${vc.style1 || "自动"}`),
      bookState.isNovel
        ? el("span", { class: "badge" }, payload.formatStrategy === "custom" ? `编排 自定义（${summarizeCustomLayoutStrategy(payload.customLayoutStrategy)}）` : `编排 ${payload.formatStrategy || "hybrid_promo"}`)
        : (vc.layout ? el("span", { class: "badge" }, `图型 ${vc.layout}`) : null),
      (bookState.isNovel || isComicStoryboardLayout(vc.layout, catalog?.layouts))
        ? el("span", { class: "badge" }, `漫画分镜：${(typeof vc.comicNarration === "boolean" ? vc.comicNarration : true) ? "讲解字✓" : "讲解字×"} ${vc.comicBubble !== false ? "对白音效✓" : "对白音效×"}`)
        : null,
      el("span", { class: "badge" }, `比例 ${vc.ratio || "3:4"} · ${(vc.resolution || "1k").toUpperCase()}`),
      vc.modelRef ? el("span", { class: "badge mono" }, vc.modelRef) : null
    );

    let novelExtraBox = null;
    if (bookState.isNovel) {
      const videoChk = el("input", { type: "checkbox", checked: curAutoRenderVideo });
      videoChk.addEventListener("change", () => {
        curAutoRenderVideo = videoChk.checked;
      });
      const autoVideoToggle = el("label", {
        class: "row",
        style: { gap: "7px", alignItems: "flex-start", fontSize: "12px", lineHeight: "1.5", cursor: "pointer", userSelect: "none" },
      },
        videoChk,
        el("span", null, "🎞️ 每集配图完成后自动合成 9:16 动态漫视频（调用火山引擎 Seed-TTS 2.0 多角色配音 + 分格导览运镜压制 MP4，需已配置火山密钥）")
      );

      if (bookState.hasMoreBook) {
        const winSel = el("select", { class: "select select-sm" },
          ...[
            [6000, "每次往后切约 0.6 万字（精简 1~2 集/轮）"],
            [12000, "每次往后切约 1.2 万字（标准 2~4 集/轮，推荐）"],
            [20000, "每次往后切约 2.0 万字（长跨度 3~6 集/轮）"],
            [32000, "每次往后切约 3.2 万字（大章节连切）"],
          ].map(([val, lbl]) => el("option", { value: String(val), selected: curWindowRunes === val }, lbl))
        );
        winSel.addEventListener("change", () => {
          curWindowRunes = Number(winSel.value) || 12000;
          syncDynamicSummary();
        });

        const coreRefChk = el("input", { type: "checkbox", checked: curAutoCoreRefs });
        coreRefChk.addEventListener("change", () => {
          curAutoCoreRefs = coreRefChk.checked;
        });

        novelExtraBox = el("div", { class: "col", style: { gap: "8px", padding: "10px 12px", borderRadius: "9px", background: "var(--paper)", border: "1px solid var(--line)" } },
          el("label", { class: "pc-xhs-field" },
            el("span", null, "📖 自动顺延切取原文跨度（列表跑完时自动触发，多拆出的待做集自动保留不吞字）"),
            winSel
          ),
          el("label", {
            class: "row",
            style: { gap: "7px", alignItems: "flex-start", fontSize: "12px", lineHeight: "1.5", cursor: "pointer", userSelect: "none" },
          },
            coreRefChk,
            el("span", null, "🎨 遇到新出场核心角色（主角 / 核心反派）时，自动先补 1 张三视图定妆卡再绘分镜（每段最多补 2 张；不勾选则老角色复用已锁定妆图、新角色用静态文字锚点省费直出）")
          ),
          autoVideoToggle
        );
      } else {
        novelExtraBox = el("div", { class: "col", style: { gap: "8px", padding: "10px 12px", borderRadius: "9px", background: "var(--paper)", border: "1px solid var(--line)" } },
          autoVideoToggle
        );
      }
    }

    const errSel = el("select", { class: "select select-sm" },
      el("option", { value: "pause", selected: curOnError === "pause" }, "🛡 遇错或余额不足立即暂停（防异常扣费，推荐）"),
      el("option", { value: "skip", selected: curOnError === "skip" }, "⏭ 单篇生图/文案偶发失败自动跳过，继续跑下一篇")
    );
    errSel.addEventListener("change", () => {
      curOnError = errSel.value;
    });

    const handleStart = async () => {
      if (submitting) return;
      submitting = true;
      syncDynamicSummary();
      try {
        if (typeof beforeStart === "function") {
          const ok = await beforeStart();
          if (ok === false) {
            submitting = false;
            syncDynamicSummary();
            return;
          }
        }
        rNode.autopilotCount = curCount;
        rNode.onError = curOnError;
        if (bookState.isNovel) {
          rNode.autoCoreCharacterRefs = curAutoCoreRefs;
          rNode.autoRenderVideo = curAutoRenderVideo;
          if (linkedVideoNode) linkedVideoNode.autoRenderOnBatch = curAutoRenderVideo;
          if (bookState.bkNode) bookState.bkNode.sliceWindowRunes = curWindowRunes;
          if (bookState.sNode) bookState.sNode.sliceWindowRunes = curWindowRunes;
        }

        const freshBuilt = buildBatchPayloadFromNode(rNode);
        const batchPayload = freshBuilt.payload;
        batchPayload.onError = curOnError;
        if (bookState.isNovel) {
          batchPayload.autoRenderVideo = curAutoRenderVideo;
          batchPayload.videoConfig = extractVideoConfigFromNode(linkedVideoNode);
        }

        if ((batchPayload.styleStrategy === "pool_round_robin" || batchPayload.styleStrategy === "pool_ai") && !(batchPayload.stylePool || []).length) {
          toast("已选择「风格池」模式，请先至少添加 1 个画风到风格池");
          submitting = false;
          syncDynamicSummary();
          return;
        }
        if (preflightGeneratePermissions({
          modelRef: batchPayload.visualConfig?.modelRef || "",
          items: buildBatchPermissionCheckItems(batchPayload),
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          actionLabel: `解锁并连做 ${curCount} 篇`,
          onUnlocked: () => {
            renderWorkspace();
            openAutopilotModal(rNode, { beforeStart, onStarted });
          },
        })) {
          submitting = false;
          syncDynamicSummary();
          return;
        }

        if (typeof autoSaveExecutedCanvas === "function") {
          await autoSaveExecutedCanvas({ reason: "autopilot_start", triggerAIName: false });
        } else if (state.dirty) {
          await saveCanvas();
        }
        batchPayload.canvasId = state.docId || batchPayload.canvasId;

        const novelAutopilot = bookState.isNovel
          ? buildNovelAutopilotConfig(rNode, {
              enabled: Boolean(bookState.bookId),
              windowRunes: curWindowRunes,
              autoCoreCharacterRefs: curAutoCoreRefs,
            })
          : null;

        const res = await api("POST", "/api/canvas/batch/autopilot", {
          count: curCount,
          batch: batchPayload,
          novelAutopilot,
        });
        if (res?.batch?.id) {
          rNode.batchId = res.batch.id;
          batchDetails.set(res.batch.id, { ...(batchDetails.get(res.batch.id) || {}), ...res });
          syncNovelGraphFromAutopilotBatch(res.batch);
          state.activeBatchId = res.batch.id;
          if (!activeReviewStudio) {
            state.activePanel = "batch";
          }
          hideRecoverBannerIfMatch(res.batch.id);
          recordEdit(true);
          if (typeof autoSaveExecutedCanvas === "function") {
            await autoSaveExecutedCanvas({ reason: "autopilot_started", triggerAIName: true });
          } else {
            await saveCanvas();
          }
          closeModal();
          toast(`🚀 已开启定额巡航：按当前参数连续制作 ${curCount} 篇，跑满将自动暂停`);
          if (typeof onStarted === "function") {
            await onStarted(res);
          }
        }
      } catch (e) {
        submitting = false;
        syncDynamicSummary();
        if (maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          actionLabel: `解锁并连做 ${curCount} 篇`,
          onRetry: () => {
            renderWorkspace();
            void handleStart();
          },
        })) {
          return;
        }
        toast(e?.message || "启动定额连做失败");
      }
    };

    submitBtn.addEventListener("click", () => { void handleStart(); });
    syncDynamicSummary();

    const body = el("div", { class: "col", style: { gap: "11px", minWidth: "min(560px, 90vw)" } },
      el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.55" } },
        "适合前 1~2 篇手动打样调好画风、人设定妆与版式后，一键锁定配方定量批量生产：每篇独立编号子文件夹归档，跑满设定篇数立即自动暂停验收。"
      ),
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🎯 本轮连续制作篇数（跑满自动暂停）"),
        presetWrap
      ),
      lockedRecipeBox,
      summaryBanner,
      novelExtraBox,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🛡 异常安全阀"),
        errSel
      )
    );

    showModal("🚀 定额巡航：按当前参数连做 N 篇", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ]);
  }

  async function pauseBatch(batchId) {
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/pause`, {});
      if (res?.batch) batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
      toast("已暂停批次，已完成篇目与在途图片均已保留");
      renderWorkspace();
    } catch (e) {
      toast(e.message || "暂停失败");
    }
  }

  async function resumeBatch(batchId, node = null) {
    try {
      const targetNode = node
        || (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === batchId)
        || null;
      if (targetNode) {
        if (targetNode.type === "novel_director") {
          if (typeof ensureNovelPipelineReady === "function") {
            const pipeRes = await ensureNovelPipelineReady(targetNode, { mode: "await" });
            if (pipeRes && pipeRes.ready === false) return;
          } else if (typeof ensureNovelBibleReady === "function") {
            const castRes = await ensureNovelBibleReady(targetNode, { mode: "await" });
            if (castRes && castRes.ok === false) return;
          }
        }
        const { payload } = buildBatchPayloadFromNode(targetNode);
        if ((payload.styleStrategy === "pool_round_robin" || payload.styleStrategy === "pool_ai") && !(payload.stylePool || []).length) {
          toast("风格池为空，请先至少添加 1 个画风再继续执行");
          return;
        }
        if (preflightGeneratePermissions({
          modelRef: payload.visualConfig?.modelRef || "",
          items: buildBatchPermissionCheckItems(payload),
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          actionLabel: "解锁并继续批跑",
          onUnlocked: () => {
            renderWorkspace();
            resumeBatch(batchId, targetNode);
          },
        })) {
          return;
        }
        await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, {
          items: payload.items,
          workflowKind: payload.workflowKind,
          formatStrategy: payload.formatStrategy,
          customLayoutStrategy: payload.customLayoutStrategy,
          novelBible: payload.novelBible,
          persona: payload.persona,
          gateMode: payload.gateMode,
          styleStrategy: payload.styleStrategy,
          stylePool: payload.stylePool,
          onError: payload.onError,
          visualConfig: payload.visualConfig,
          copyConfig: payload.copyConfig,
          planSkillIds: payload.planSkillIds,
          topicFilePath: payload.topicFilePath,
          applyToFailed: true,
        });
      }
      const prevStatus = batchDetails.get(batchId)?.batch?.status || "";
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/resume`, {});
      if (res?.batch) batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
      state.activeBatchId = batchId;
      state.activePanel = "batch";
      if (prevStatus === "paused_canary" || prevStatus === "paused_plan_review") {
        drawerSelectedTopicId = "";
      }
      hideRecoverBannerIfMatch(batchId);
      toast("已同步最新配置并从断点继续执行");
      renderWorkspace();
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        actionLabel: "解锁并继续批跑",
        onRetry: () => {
          renderWorkspace();
          void resumeBatch(batchId, node);
        },
      })) {
        return;
      }
      toast(e.message || "续跑失败");
    }
  }

  async function cancelBatch(batchId) {
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/cancel`, {});
      if (res?.batch) batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
      hideRecoverBannerIfMatch(batchId);
      toast("已取消批次（已完成笔记保留在 作品 → 笔记）");
      renderWorkspace();
    } catch (e) {
      toast(e.message || "取消失败");
    }
  }

  async function exportAllBatchPosts(batchId) {
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/export-all`, { reveal: true });
      toast(`已批量导出 ${res.count} 篇作品到：${res.dir}`);
    } catch (e) {
      toast(e.message || "批量导出失败");
    }
  }

  async function exportLongstripBatch(batchId, topicId = "") {
    try {
      const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/export-longstrip`, {
        topicId: topicId || "",
        reveal: true,
      });
      toast(`已拼接导出 ${res.files?.length || res.count || 1} 张竖版条漫长图到：${res.dir}`);
    } catch (e) {
      toast(e.message || "导出条漫长图失败");
    }
  }

  function renderBatchRunnerNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body", style: { gap: "10px" } });
    const { payload, tNode, pNode, visualConfig } = buildBatchPayloadFromNode(node);
    const live = node.batchId ? batchDetails.get(node.batchId) : null;
    if (node.batchId && !live) {
      refreshBatchDetail(node.batchId).then((r) => { if (r) renderWorkspace(); });
    }
    const batch = live?.batch || null;
    const stats = live?.stats || null;
    const bStatus = batch?.status || "idle";
    const statusMeta = BATCH_STATUS_META[bStatus] || BATCH_STATUS_META.idle;

    const enabledTopics = payload.items.filter((it) => it.enabled);
    const estImages = enabledTopics.reduce((acc, it) => acc + it.imageCount, 0);

    const curIpMode = visualConfig.ipRefMode || "auto";
    // 1. Input status pills (never shows misleading "主画风" when in pool/ai_auto mode!)
    const pendingIpRefs = upstreamNodesOf(node.id, "reference").filter((rn) => rn.sourceMode === "generate" && !(rn.refs || []).length);
    const curStage1Mode = typeof getStage1GateMode === "function" ? getStage1GateMode() : "confirm";
    const statusRow = el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center" } });
    appendNodes(statusRow,
      el("span", { class: "badge" + (pNode ? " badge-ok" : " badge-warn") }, pNode ? "身份 ✓" : "待连身份"),
      el("span", { class: "badge" + (tNode && enabledTopics.length ? " badge-ok" : " badge-warn") }, tNode ? `选题 ${enabledTopics.length}/${payload.items.length} 篇 · ${estImages} 图` : "待连选题"),
      visualConfig.refCount > 0
        ? el("span", { class: "badge badge-accent" }, `🪪 IP 参考图 ×${visualConfig.refCount} · ${IP_REF_MODE_SHORT[curIpMode] || "智能出镜"}`)
        : (pendingIpRefs.length
            ? el("button", {
                type: "button",
                class: "badge badge-warn",
                style: { cursor: "pointer", border: "1px solid currentColor" },
                title: curStage1Mode === "auto"
                  ? "启动批跑时将自动先生成角色定妆并直跑下游（点击切换为「定妆后确认」）"
                  : "启动批跑时将自动先生成角色定妆，确认选图后自动续跑（点击切换为「全自动直跑」）",
                onClick: () => {
                  if (typeof setStage1GateMode !== "function") return;
                  const next = curStage1Mode === "auto" ? "confirm" : "auto";
                  setStage1GateMode(next);
                  pulseAnchor();
                },
              }, curStage1Mode === "auto" ? `⚡ 自动先定妆再直跑` : `✨ 自动先定妆（确认后续跑）`)
            : null)
    );

    // 2. Unified Style Strategy (3-tab segmented switch: 单风格 | 风格池 | AI 决定)
    const curStrat = node.styleStrategy || "single";
    const activeTab = curStrat === "single" ? "single" : (curStrat === "ai_auto" ? "ai_auto" : "pool");
    const styleSeg = el("div", { class: "pc-xhs-seg", role: "tablist", "aria-label": "风格决策方式" },
      el("button", {
        type: "button",
        class: "pc-xhs-seg-btn" + (activeTab === "single" ? " is-active" : ""),
        onClick: () => { node.styleStrategy = "single"; recordEdit(true); },
      }, "单风格"),
      el("button", {
        type: "button",
        class: "pc-xhs-seg-btn" + (activeTab === "pool" ? " is-active" : ""),
        onClick: () => {
          if (node.styleStrategy !== "pool_round_robin" && node.styleStrategy !== "pool_ai") {
            node.styleStrategy = "pool_ai";
          }
          recordEdit(true);
        },
      }, "风格池"),
      el("button", {
        type: "button",
        class: "pc-xhs-seg-btn" + (activeTab === "ai_auto" ? " is-active" : ""),
        onClick: () => { node.styleStrategy = "ai_auto"; recordEdit(true); },
      }, "✨ AI 决定")
    );

    const stylePanel = el("div", { class: "pc-xhs-style-panel" });
    if (activeTab === "single") {
      const pickSingle = () => {
        openResourceDialog("选择整批统一画风", catalog?.styles || [], visualConfig.style1, (picked) => {
          if (!picked) return;
          node.style1 = picked;
          const warn = styleModelCompatibilityWarning(picked, visualConfig.modelRef);
          if (warn === "仅网站模型") {
            toast(`提示：${picked} 仅支持网站生图模型，当前非网站模型将无法直接生成`);
          }
          recordEdit(true);
        }, { empty: "", allowRandom: false, kind: "style" });
      };
      appendNodes(stylePanel,
        renderStyleChip(visualConfig.style1, { size: "md", reason: "点击更换整批画风", onClick: pickSingle, modelRef: visualConfig.modelRef })
      );
    } else if (activeTab === "pool") {
      const pool = Array.isArray(node.stylePool) ? node.stylePool : [];
      const subSwitch = el("div", { class: "row pc-xhs-pool-submode" },
        el("button", {
          type: "button",
          class: "btn btn-sm" + (curStrat === "pool_ai" ? " btn-primary" : ""),
          onClick: () => { node.styleStrategy = "pool_ai"; recordEdit(true); },
        }, "AI 按选题优选"),
        el("button", {
          type: "button",
          class: "btn btn-sm" + (curStrat === "pool_round_robin" ? " btn-primary" : ""),
          onClick: () => { node.styleStrategy = "pool_round_robin"; recordEdit(true); },
        }, "按顺序轮换")
      );
      const grid = el("div", { class: "pc-xhs-pool-grid" });
      pool.forEach((code) => {
        grid.appendChild(renderStyleChip(code, {
          size: "sm",
          modelRef: visualConfig.modelRef,
          onRemove: () => {
            node.stylePool = pool.filter((c) => c !== code);
            recordEdit(true);
          },
        }));
      });
      grid.appendChild(el("button", {
        type: "button",
        class: "pc-xhs-pool-add",
        onClick: () => {
          openResourceDialog("添加画风到风格池", catalog?.styles || [], "", (picked) => {
            if (!picked) return;
            const next = Array.isArray(node.stylePool) ? [...node.stylePool] : [];
            if (!next.includes(picked)) next.push(picked);
            node.stylePool = next;
            const warn = styleModelCompatibilityWarning(picked, visualConfig.modelRef);
            if (warn === "仅网站模型") {
              toast(`提示：${picked} 仅支持网站生图模型，当前非网站模型将无法直接生成`);
            }
            recordEdit(true);
          }, { empty: "", allowRandom: false, kind: "style" });
        },
      }, "＋ 添加画风"));
      appendNodes(stylePanel, subSwitch, grid);
    } else {
      appendNodes(stylePanel,
        el("div", { class: "pc-xhs-ai-style-hint" },
          el("strong", null, "✨ AI 自动匹配画风"),
          el("span", { class: "muted" }, "将按博主身份、选题内容与当前生图模型，自动仅从当前模型可用的免费/已解锁画风中挑选最契合的一款（不会选中未解锁或不支持的受保护画风）。")
        )
      );
    }

    // 3. Layout & Ratio compact row (with layout thumbnail!)
    const curLayout = visualConfig.layout || "";
    const layObj = findLayoutObj(curLayout);
    const layoutBtn = el("button", {
      type: "button",
      class: "pc-xhs-layout-btn",
      title: "点击选择图型版式（可选）",
      onClick: () => {
        openResourceDialog("选择默认图型版式", catalog?.layouts || [], curLayout, (picked) => {
          node.layout = picked || "";
          if (isComicStoryboardLayout(picked, catalog?.layouts)) {
            if (node.comicNarration === undefined) node.comicNarration = true;
            if (node.comicBubble === undefined) node.comicBubble = true;
          }
          recordEdit(true);
        }, { empty: "不限图型", allowRandom: false, kind: "layout" });
      },
    },
      layObj?.image ? el("img", { src: packImg(layObj.image, 96), alt: "" }) : el("span", { class: "pc-xhs-layout-ph" }, "⊞"),
      el("span", null, curLayout ? `${curLayout}${layObj ? ` ${resourceName(layObj)}` : ""}` : "图型：不限")
    );

    const ratioSel = el("select", { class: "select select-sm", style: { width: "106px" }, "aria-label": "画面比例" },
      ...RATIOS.map(([val, lbl]) => el("option", { value: val, selected: (visualConfig.ratio || "3:4") === val }, `${val} ${lbl}`))
    );
    ratioSel.addEventListener("change", () => { node.ratio = ratioSel.value; recordEdit(false); });

    let batchComicRow = null;
    if (isComicStoryboardLayout(curLayout, catalog?.layouts)) {
      const narrChk = el("input", { type: "checkbox", checked: node.comicNarration !== false });
      const bubChk = el("input", { type: "checkbox", checked: node.comicBubble !== false });
      narrChk.addEventListener("change", () => { node.comicNarration = narrChk.checked; recordEdit(false); });
      bubChk.addEventListener("change", () => { node.comicBubble = bubChk.checked; recordEdit(false); });
      batchComicRow = el("div", { class: "pc-comic-param-row" },
        el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600" } }, "💬 漫画分镜参数"),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
          el("label", {
            class: "pc-comic-param-chk",
            title: "勾选后拼接关键词：【在图片上方或底部有清晰的旁白陈述】",
          }, narrChk, el("span", null, "旁白")),
          el("label", {
            class: "pc-comic-param-chk",
            title: "勾选后拼接关键词：【气泡文字清晰】",
          }, bubChk, el("span", null, "气泡文字"))
        )
      );
    }

    // 4. Gate 2 (clear pause-after-storyboard vs non-stop switch, #304) & Model section
    const curGateMode = ["plan_first", "plan_each", "canary", "auto"].includes(node.gateMode) ? node.gateMode : "canary";
    const pauseAfterPlan = isPlanPauseGate(curGateMode);
    const curGateMeta = GATE_MODES.find((gm) => gm.id === curGateMode) || GATE_MODES[0];

    const gateSeg = el("div", { class: "pc-xhs-seg is-two", role: "tablist", "aria-label": "分镜到出图衔接方式" },
      el("button", {
        type: "button",
        class: "pc-xhs-seg-btn" + (pauseAfterPlan ? " is-active" : ""),
        role: "tab",
        "aria-selected": String(pauseAfterPlan),
        onClick: () => {
          if (!isPlanPauseGate(node.gateMode)) {
            node.gateMode = "plan_first";
            recordEdit(true);
          }
        },
      }, "⏸ 分镜后暂停审文案"),
      el("button", {
        type: "button",
        class: "pc-xhs-seg-btn" + (!pauseAfterPlan ? " is-active" : ""),
        role: "tab",
        "aria-selected": String(!pauseAfterPlan),
        onClick: () => {
          if (isPlanPauseGate(node.gateMode)) {
            node.gateMode = "canary";
            recordEdit(true);
          }
        },
      }, "▶ 不停，直接出图")
    );

    const gateSubOptions = GATE_MODES.filter((gm) => gm.group === (pauseAfterPlan ? "pause" : "direct"));
    const gatePanel = el("div", { class: "pc-xhs-gate-panel" },
      el("div", { class: "row pc-xhs-pool-submode" },
        ...gateSubOptions.map((gm) => el("button", {
          type: "button",
          class: "btn btn-sm" + (curGateMode === gm.id ? " btn-primary" : ""),
          onClick: () => {
            node.gateMode = gm.id;
            recordEdit(true);
          },
        }, gm.short))
      ),
      el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.45" } }, curGateMeta.desc)
    );

    const errSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "120px" }, "aria-label": "异常策略" },
      el("option", { value: "pause", selected: (node.onError || "pause") === "pause" }, "遇错暂停（防扣费）"),
      el("option", { value: "skip", selected: node.onError === "skip" }, "单篇失败自动跳过")
    );
    errSel.addEventListener("change", () => { node.onError = errSel.value; recordEdit(false); });

    const resRow = el("div", { class: "row", style: { gap: "4px", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "4px" } },
        ...["1k", "2k", "4k"].map((rv) => el("button", {
          type: "button",
          class: "btn btn-sm" + ((node.resolution || "1k") === rv ? " btn-primary" : ""),
          onClick: () => { node.resolution = rv; recordEdit(true); },
        }, rv.toUpperCase()))
      ),
      el("button", {
        type: "button",
        class: "btn btn-sm" + ((node.planSkillIds || []).length ? " pill-accent" : ""),
        title: "挂载分镜拆解与重规划 Skill（控制节奏、钩子与结构，不破坏严格 JSON 与自包含规则）",
        onClick: () => openSharedSkillPickerModal({
          selectedIds: node.planSkillIds || [],
          title: "挂载分镜规划 Skill（可选）",
          onChange: (ids) => { node.planSkillIds = ids; recordEdit(true); },
        }),
      }, (node.planSkillIds || []).length ? `🎬 分镜 (${node.planSkillIds.length})` : "🎬 分镜 Skill"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openSharedSkillPickerModal({
          selectedIds: node.skillIds || [],
          title: "挂载文案写作 Skill（可选）",
          onChange: (ids) => { node.skillIds = ids; recordEdit(true); },
        }),
      }, (node.skillIds || []).length ? `🧩 Skill (${node.skillIds.length})` : "🧩 写作 Skill")
    );

    // 5. Live progress (only appended when batch exists — never appends null!)
    let progressEl = null;
    if (batch && stats) {
      const pct = stats.enabled > 0 ? Math.round(((stats.done + stats.partial) / stats.enabled) * 100) : 0;
      const quotaActive = Number(batch.runQuotaRemaining || 0) > 0;
      const quotaTarget = Number(batch.runQuotaTarget || 0) || (Number(batch.runQuotaCompleted || 0) + Number(batch.runQuotaRemaining || 0));
      progressEl = el("div", { class: "col pc-xhs-progress-box", style: { gap: "5px" } });
      appendNodes(progressEl,
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", flexWrap: "wrap" } },
          el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
            el("span", { class: "badge " + statusMeta.cls }, statusMeta.label),
            quotaActive
              ? el("span", { class: "badge badge-accent mono" }, `🚀 连跑 ${batch.runQuotaCompleted || 0}/${quotaTarget} 篇`)
              : null
          ),
          el("span", { class: "muted mono", style: { fontSize: "11px" } }, `篇目 ${stats.done + stats.partial}/${stats.enabled} · 图 ${stats.doneImages}/${stats.totalImages}`)
        ),
        el("div", { class: "pc-xhs-progress-track" },
          el("div", { class: "pc-xhs-progress-fill", style: { width: `${pct}%` } })
        ),
        batch.autopilotStage ? el("div", { class: "muted", style: { fontSize: "11.5px", color: "var(--accent)" } }, batch.autopilotStage) : null,
        batch.pauseReason ? el("div", { class: "muted", style: { fontSize: "11.5px", color: bStatus === "paused_error" ? "#b74227" : "" } }, batch.pauseReason) : null
      );
    }

    // 6. Action bar (using appendNodes — zero null text!)
    const isRunning = bStatus === "running";
    const isPaused = ["paused", "paused_canary", "paused_plan_review", "paused_error", "paused_recovered"].includes(bStatus);
    const resumeLabel = bStatus === "paused_canary"
      ? "✅ 首篇满意，继续跑剩余"
      : bStatus === "paused_plan_review"
        ? "✅ 确认分镜，开始出图"
        : "▶ 从断点继续";

    const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    if (isRunning) {
      appendNodes(actions,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => pauseBatch(node.batchId) }, "⏸ 暂停"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openReviewStudio(node.batchId, "", node),
        }, "⛶ 全屏审稿台"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { state.activeBatchId = node.batchId; state.activePanel = "batch"; renderDrawer(); },
        }, "📊 进度")
      );
    } else if (isPaused && node.batchId) {
      appendNodes(actions,
        bStatus === "paused_plan_review"
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => openReviewStudio(node.batchId, "", node),
            }, "⛶ 进入全屏审稿台")
          : el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => resumeBatch(node.batchId, node) }, resumeLabel),
        bStatus === "paused_plan_review"
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => resumeBatch(node.batchId, node) }, "🚀 直接批量出图")
          : el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openReviewStudio(node.batchId, "", node),
            }, "⛶ 全屏审稿台"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => cancelBatch(node.batchId) }, "✕ 取消")
      );
    } else {
      const startLabel = bStatus === "completed"
        ? "▶ 新开一轮批跑"
        : (pauseAfterPlan
            ? `📝 先出分镜并暂停审稿 (${enabledTopics.length} 篇)`
            : `▶ 启动批跑直出 (${enabledTopics.length} 篇)`);
      appendNodes(actions,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: !enabledTopics.length,
          onClick: () => startOrSyncBatch(node),
        }, startLabel),
        node.batchId
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openReviewStudio(node.batchId, "", node),
            }, "⛶ 全屏审稿台")
          : null
      );
    }
    if (!isRunning && enabledTopics.length > 0) {
      const apCnt = clampInt(node.autopilotCount || batch?.runQuotaTarget || 10, 1, 50, 10);
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "按当前调好的参数定量连续自动制作 N 篇，跑满立即自动暂停验收",
        onClick: () => openAutopilotModal(node),
      }, `🚀 连做 ${apCnt} 篇`));
    }
    if (node.batchId && stats && (stats.done + stats.partial) > 0) {
      appendNodes(actions,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => exportAllBatchPosts(node.batchId) }, "📦 批量导出")
      );
    }

    const ipModeField = visualConfig.refCount > 0
      ? (() => {
          const sel = el("select", { class: "select select-sm", "aria-label": "IP 参考图出镜策略" },
            ...IP_REF_MODES.map((m) => el("option", { value: m.id, selected: curIpMode === m.id }, m.label))
          );
          sel.addEventListener("change", () => {
            node.ipRefMode = sel.value;
            recordEdit(true);
          });
          return el("label", { class: "pc-xhs-field" }, el("span", null, "🪪 IP 形象出镜策略（分镜级传参考图）"), sel);
        })()
      : null;

    appendNodes(wrap,
      statusRow,
      el("div", { class: "col", style: { gap: "6px" } },
        el("span", { class: "pc-xhs-sec-label" }, "画风决定方式（本节点唯一生效，选题单篇指定优先）"),
        styleSeg,
        stylePanel
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, layoutBtn, ratioSel),
      batchComicRow,
      ipModeField,
      el("div", { class: "col", style: { gap: "6px" } },
        el("span", { class: "pc-xhs-sec-label" }, "分镜 → 出图衔接（可停 / 不停）"),
        gateSeg,
        gatePanel
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, errSel),
      resRow,
      progressEl,
      actions
    );
    return [wrap];
  }

  async function updateBatchGateMode(batchId, nextGate, runnerNode = null) {
    try {
      const targetNode = runnerNode
        || (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === batchId)
        || null;
      if (targetNode) {
        targetNode.gateMode = nextGate;
        recordEdit(false);
      }
      const res = await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, {
        gateMode: nextGate,
      });
      if (res?.batch) {
        batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
      }
      const meta = GATE_MODES.find((g) => g.id === nextGate);
      pulseAnchor();
      renderWorkspace();
    } catch (e) {
      toast(e.message || "切换衔接模式失败");
    }
  }

  // ==================== Full-Screen Editorial Review Studio (#307) ====================
  function hasScriptText(item) {
    return /^\s*(?:[\[【](?:画面|旁白|VO|SFX|音效词?|拟声词|对白|台词)[\]】]|(?:画面|旁白|SFX|音效词?|拟声词|对白|台词)\s*[:：])/im.test(item?.sourceExcerpt || "");
  }

  // ==================== Progressive Storyboard Planning Controls (#835) ====================
  const STORYBOARD_TEMPLATES_KEY = "hw_storyboard_strategy_templates_v1";
  const STORYBOARD_ADV_OPEN_KEY = "hw_replan_adv_open_v1";

  // 3 plain-language primary layout cards (eliminates duplicate preset vs formatStrategy concepts)
  const PRIMARY_STYLE_CARDS = [
    {
      id: "hybrid_promo",
      icon: "🔥",
      label: "漫剧 + 金句卡",
      badge: "推荐",
      desc: "动作画漫画，金句穿插大字卡",
    },
    {
      id: "comic_storyboard",
      icon: "📖",
      label: "纯漫画分镜",
      badge: "追漫感",
      desc: "从头到尾连贯漫画，不插文字卡",
    },
    {
      id: "social_story_cards",
      icon: "🃏",
      label: "大图金句卡",
      badge: "好读",
      desc: "大图配醒目文字，适合言情治愈",
    },
  ];

  const EXTRA_FORMAT_OPTIONS = [
    ["infographic_decode", "悬疑解密图（漫画 + 线索/时间轴卡）"],
    ["single_layout", "整篇固定同一种版式"],
    ["custom", "高阶自定义编排…"],
  ];

  const FORMAT_STRATEGY_SHORT = {
    hybrid_promo: "漫剧 + 金句卡",
    comic_storyboard: "纯漫画分镜",
    social_story_cards: "大图金句卡",
    infographic_decode: "悬疑解密图",
    single_layout: "固定单版式",
    custom: "自定义编排",
  };

  function loadCustomStoryboardTemplates() {
    try {
      const raw = window.localStorage.getItem(STORYBOARD_TEMPLATES_KEY);
      const arr = raw ? JSON.parse(raw) : [];
      return Array.isArray(arr) ? arr.filter((x) => x && x.id && x.name) : [];
    } catch {
      return [];
    }
  }

  function saveCustomStoryboardTemplates(list) {
    try {
      window.localStorage.setItem(STORYBOARD_TEMPLATES_KEY, JSON.stringify((list || []).slice(0, 12)));
    } catch {}
  }

  function readAdvDrawerOpen() {
    try {
      return window.localStorage.getItem(STORYBOARD_ADV_OPEN_KEY) === "1";
    } catch {
      return false;
    }
  }

  function writeAdvDrawerOpen(open) {
    try {
      window.localStorage.setItem(STORYBOARD_ADV_OPEN_KEY, open ? "1" : "0");
    } catch {}
  }

  function openReplanAll(batch, node, onApplied = null, dirty = false, { initialStart = false } = {}) {
    const id = batch?.id || "";
    const isInitial = Boolean(initialStart || !id);
    if (!isInitial && (!id || replanning.has(id) || batch.status === "running")) return;
    const workflow = node?.type === "novel_director" ? buildBatchPayloadFromNode(node).payload : null;
    const enabled = (workflow || batch).items.filter(it => it.enabled !== false);
    if (!enabled.length) return toast("请先启用至少一篇内容");
    const planned = new Map((batch.items || []).filter(it => it.planSlides?.length).map(it => [it.id, it.planSlides.length]));
    const lockedCountByTopic = new Map(
      (batch.items || []).map(it => [it.id, (it.planSlides || []).filter(sl => sl?.locked).length])
    );
    const missing = enabled.filter(it => !planned.has(it.id));
    const chooseScope = !isInitial && !onApplied && missing.length < enabled.length;

    const initStrategy = {
      ...(batch.storyboardStrategy || {}),
      ...(node?.storyboardStrategy || {}),
    };
    const stCtrl = {
      formatStrategy: workflow?.formatStrategy || batch.formatStrategy || "hybrid_promo",
      customLayoutStrategy: workflow?.customLayoutStrategy || batch.customLayoutStrategy || null,
      countMode: initStrategy.targetImageCount > 0 ? "fixed" : "keep", // keep | scale | fixed
      densityScale: 1.0,
      targetImageCount: clampInt(initStrategy.targetImageCount || enabled[0]?.imageCount || 8, 1, 20, 8),
      episodeCounts: {},
      textDensity: initStrategy.textDensity || "",
      planSkillIds: Array.isArray(workflow?.planSkillIds)
        ? [...workflow.planSkillIds]
        : (Array.isArray(batch.planSkillIds) ? [...batch.planSkillIds] : []),
      advOpen: readAdvDrawerOpen(),
      customTemplates: loadCustomStoryboardTemplates(),
      strategyTouched: false,
    };

    const overwrite = el("input", { type: "checkbox" });
    const preserveLockedCb = el("input", { type: "checkbox", checked: true });
    const scopeLabel = el("strong");
    const scopeDescription = el("span");
    const fromScript = enabled.every(hasScriptText);
    const input = el("input", {
      type: "text",
      class: "input",
      maxlength: "300",
      value: isInitial ? (initStrategy.direction || "") : "",
      placeholder: fromScript
        ? "比如：多给人物特写、对话用双格、整体偏雨夜冷色调…"
        : "比如：开篇节奏紧凑、多人物特写、结尾留悬念、雨夜氛围…",
      "aria-label": "调整要求",
    });
    const note = el("div", { class: "muted", style: { fontSize: "12px" } });

    const adjust = el("label", { class: "col", style: { gap: "5px" } },
      el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "还有什么要求？ ", el("small", { class: "muted", style: { fontWeight: "400" } }, "选填，直接说人话就行")),
      input
    );

    const styleCardsHost = el("div", { class: "col", style: { gap: "6px" } });
    const lockOptionWrap = el("label", { class: "replan-overwrite sb-lock-preserve-row" },
      preserveLockedCb,
      el("span", { class: "sb-lock-preserve-txt" })
    );
    const advToggleBtn = el("button", { type: "button", class: "sb-adv-toggle" });
    const advBodyHost = el("div", { class: "sb-adv-body col" });

    const formatStrategySummary = () => stCtrl.formatStrategy === "custom"
      ? `自定义（${summarizeCustomLayoutStrategy(stCtrl.customLayoutStrategy)}）`
      : (FORMAT_STRATEGY_SHORT[stCtrl.formatStrategy] || stCtrl.formatStrategy);

    const effectiveCountForTopic = (it, reviewOnly) => {
      const baseCnt = it.imageCount || it.planSlides?.length || 0;
      if (reviewOnly || fromScript) return planned.get(it.id) || baseCnt;
      if (stCtrl.episodeCounts[it.id] >= 1) return stCtrl.episodeCounts[it.id];
      if (stCtrl.countMode === "fixed") return clampInt(stCtrl.targetImageCount, 1, 20, 8);
      if (stCtrl.countMode === "scale" && stCtrl.densityScale && stCtrl.densityScale !== 1.0 && baseCnt > 0) {
        const minScaled = Math.min(baseCnt, 3);
        return clampInt(Math.round(baseCnt * stCtrl.densityScale), minScaled, 20, baseCnt);
      }
      return baseCnt;
    };

    const paintStyleCards = () => {
      clear(styleCardsHost);
      const grid = el("div", { class: "sb-preset-grid is-3col" },
        ...PRIMARY_STYLE_CARDS.map((p) => el("button", {
          type: "button",
          class: "sb-preset-card" + (stCtrl.formatStrategy === p.id ? " is-active" : ""),
          onClick: () => {
            stCtrl.formatStrategy = p.id;
            stCtrl.strategyTouched = true;
            paintStyleCards();
            paintAdvBody();
            updateScope();
          },
        },
          el("div", { class: "sb-preset-head row" },
            el("span", { class: "sb-preset-title" }, `${p.icon} ${p.label}`),
            el("span", { class: "sb-preset-badge" }, p.badge)
          ),
          el("div", { class: "sb-preset-desc" }, p.desc)
        ))
      );
      styleCardsHost.append(
        el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "画面风格怎么排？"),
        grid
      );
      if (stCtrl.customTemplates.length > 0) {
        const tplRow = el("div", { class: "sb-custom-tpl-row row" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "我的常用："),
          ...stCtrl.customTemplates.map((tpl) => el("span", { class: "sb-tpl-chip" },
            el("button", {
              type: "button",
              class: "sb-tpl-chip-apply",
              onClick: () => {
                stCtrl.formatStrategy = tpl.formatStrategy || "hybrid_promo";
                stCtrl.customLayoutStrategy = tpl.customLayoutStrategy || null;
                if (!fromScript && tpl.densityScale && tpl.densityScale !== 1.0) {
                  stCtrl.countMode = "scale";
                  stCtrl.densityScale = tpl.densityScale;
                } else if (!fromScript && tpl.targetImageCount > 0) {
                  stCtrl.countMode = "fixed";
                  stCtrl.targetImageCount = tpl.targetImageCount;
                } else {
                  stCtrl.countMode = "keep";
                  stCtrl.densityScale = 1.0;
                }
                stCtrl.textDensity = tpl.textDensity || "";
                if (tpl.direction && !input.value.trim()) input.value = tpl.direction;
                stCtrl.strategyTouched = true;
                paintStyleCards();
                paintAdvBody();
                updateScope();
                pulseAnchor();
              },
            }, `★ ${tpl.name}`),
            el("button", {
              type: "button",
              class: "sb-tpl-chip-del",
              title: "删除模板",
              onClick: () => {
                stCtrl.customTemplates = stCtrl.customTemplates.filter((x) => x.id !== tpl.id);
                saveCustomStoryboardTemplates(stCtrl.customTemplates);
                paintStyleCards();
              },
            }, "×")
          ))
        );
        styleCardsHost.append(tplRow);
      }
    };

    const paintAdvToggle = () => {
      const bits = [];
      if (!fromScript) {
        if (stCtrl.countMode === "fixed") bits.push(`固定 ${stCtrl.targetImageCount} 张`);
        else if (stCtrl.countMode === "scale" && stCtrl.densityScale < 1) bits.push("张数少一点");
        else if (stCtrl.countMode === "scale" && stCtrl.densityScale > 1) bits.push("张数多一点");
      }
      if (stCtrl.textDensity === "none") bits.push("无字纯画");
      else if (stCtrl.textDensity === "minimal") bits.push("少字气泡");
      else if (stCtrl.textDensity === "full") bits.push("完整对白");
      if (!PRIMARY_STYLE_CARDS.some((c) => c.id === stCtrl.formatStrategy)) bits.push(formatStrategySummary());
      advToggleBtn.replaceChildren(
        ...[
          el("span", { style: { fontWeight: "600" } }, stCtrl.advOpen ? "⚙ 收起更多微调 ▴" : "⚙ 更多微调（张数 / 图上文字 / 其他排版）▾"),
          bits.length ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, bits.join(" · ")) : null,
        ].filter(Boolean)
      );
      advBodyHost.hidden = !stCtrl.advOpen;
    };

    const paintAdvBody = () => {
      paintAdvToggle();
      clear(advBodyHost);
      if (!stCtrl.advOpen) return;

      // 1) Compact single-line count control
      const cntInput = el("input", {
        type: "number",
        class: "input input-sm sb-count-num",
        min: "1",
        max: "20",
        value: String(stCtrl.targetImageCount),
      });
      cntInput.addEventListener("input", () => {
        stCtrl.targetImageCount = clampInt(cntInput.value, 1, 20, 8);
        stCtrl.countMode = "fixed";
        stCtrl.strategyTouched = true;
        updateScope();
        paintAdvToggle();
      });

      const countLine = fromScript
        ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", fontSize: "12px" } },
            el("span", { class: "sb-adv-label", style: { flexShrink: 0 } }, "出图张数"),
            el("span", { class: "muted" }, "已与改写稿逐页对齐（规划后可在审片台加减镜）")
          )
        : el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
            el("span", { class: "sb-adv-label", style: { flexShrink: 0, marginRight: "2px" } }, "出图张数"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (stCtrl.countMode === "keep" ? " is-active" : ""),
              onClick: () => { stCtrl.countMode = "keep"; stCtrl.densityScale = 1.0; stCtrl.strategyTouched = true; paintAdvBody(); updateScope(); },
            }, "按章节自动"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (stCtrl.countMode === "scale" && stCtrl.densityScale < 1 ? " is-active" : ""),
              onClick: () => { stCtrl.countMode = "scale"; stCtrl.densityScale = 0.7; stCtrl.strategyTouched = true; paintAdvBody(); updateScope(); },
            }, "少一点"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (stCtrl.countMode === "scale" && stCtrl.densityScale > 1 ? " is-active" : ""),
              onClick: () => { stCtrl.countMode = "scale"; stCtrl.densityScale = 1.3; stCtrl.strategyTouched = true; paintAdvBody(); updateScope(); },
            }, "多一点"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (stCtrl.countMode === "fixed" ? " is-active" : ""),
              onClick: () => { stCtrl.countMode = "fixed"; stCtrl.densityScale = 1.0; stCtrl.strategyTouched = true; paintAdvBody(); updateScope(); },
            }, "手填"),
            stCtrl.countMode === "fixed" ? el("span", { class: "row", style: { gap: "4px", alignItems: "center" } }, cntInput, el("span", { class: "muted", style: { fontSize: "12px" } }, "张")) : null
          );

      // 2) Compact single-line text density
      const textLine = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "sb-adv-label", style: { flexShrink: 0, marginRight: "2px" } }, "图上文字"),
        ...[
          ["", "自动"],
          ["none", "无字纯画"],
          ["minimal", "少字气泡"],
          ["full", "完整对白"],
        ].map(([k, lbl]) => el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (stCtrl.textDensity === k ? " is-active" : ""),
          onClick: () => { stCtrl.textDensity = k; stCtrl.strategyTouched = true; paintAdvBody(); },
        }, lbl))
      );

      // 3) Compact single-line extra options (extra formats + custom layout + skill + save template)
      const extraFmtSel = el("select", { class: "select select-sm", style: { maxWidth: "200px" }, "aria-label": "其他排版方式" },
        el("option", { value: "", selected: PRIMARY_STYLE_CARDS.some((c) => c.id === stCtrl.formatStrategy) }, "其他排版方式…"),
        ...EXTRA_FORMAT_OPTIONS.map(([k, lbl]) => el("option", { value: k, selected: stCtrl.formatStrategy === k }, lbl))
      );
      extraFmtSel.addEventListener("change", () => {
        const next = extraFmtSel.value;
        if (!next) return;
        if (next === "custom" && !stCtrl.customLayoutStrategy) {
          stCtrl.customLayoutStrategy = presetToCustomLayoutStrategy(stCtrl.formatStrategy === "custom" ? "hybrid_promo" : stCtrl.formatStrategy, batch.visualConfig?.layout || "SB-002");
        }
        stCtrl.formatStrategy = next;
        stCtrl.strategyTouched = true;
        paintStyleCards();
        paintAdvBody();
        updateScope();
      });

      const extraLine = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", justifyContent: "space-between", paddingTop: "4px", borderTop: "1px dashed var(--line)" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          extraFmtSel,
          stCtrl.formatStrategy === "custom" ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openCustomLayoutStrategyModal({
              layouts: catalog.layouts || [],
              value: stCtrl.customLayoutStrategy,
              onSave: (cs) => {
                stCtrl.customLayoutStrategy = cs;
                stCtrl.strategyTouched = true;
                paintAdvBody();
                updateScope();
              },
            }),
          }, "编排…") : null,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-ghost" + (stCtrl.planSkillIds.length ? " pill-accent" : ""),
            onClick: () => openSharedSkillPickerModal({
              selectedIds: stCtrl.planSkillIds,
              title: "挂载分镜规划 Skill（可选）",
              onChange: (ids) => { stCtrl.planSkillIds = ids; stCtrl.strategyTouched = true; paintAdvBody(); },
            }),
          }, stCtrl.planSkillIds.length ? `分镜技巧 (${stCtrl.planSkillIds.length})` : "分镜技巧")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          onClick: () => {
            const name = window.prompt("给这套设置起个名字，方便下次一键套用：", formatStrategySummary());
            const clean = String(name || "").trim();
            if (!clean) return;
            const tpl = {
              id: "tpl_" + Date.now().toString(36),
              name: clean.slice(0, 18),
              formatStrategy: stCtrl.formatStrategy,
              customLayoutStrategy: stCtrl.formatStrategy === "custom" ? stCtrl.customLayoutStrategy : null,
              densityScale: stCtrl.countMode === "scale" ? stCtrl.densityScale : 1.0,
              targetImageCount: stCtrl.countMode === "fixed" ? stCtrl.targetImageCount : 0,
              textDensity: stCtrl.textDensity,
              direction: input.value.trim(),
            };
            stCtrl.customTemplates = [tpl, ...stCtrl.customTemplates.filter((x) => x.name !== tpl.name)].slice(0, 10);
            saveCustomStoryboardTemplates(stCtrl.customTemplates);
            paintStyleCards();
            inkFeedback("已保存方案", { tone: "seal" });
          },
        }, "💾 存为常用")
      );

      advBodyHost.append(countLine, textLine, extraLine);
    };

    advToggleBtn.addEventListener("click", () => {
      stCtrl.advOpen = !stCtrl.advOpen;
      writeAdvDrawerOpen(stCtrl.advOpen);
      paintAdvBody();
    });

    const form = el("div", { class: "replan-all-form" },
      el("div", { class: "replan-all-scope", "aria-live": "polite" }, scopeLabel, scopeDescription),
      chooseScope ? el("label", { class: "replan-overwrite" }, overwrite, "覆盖已有分镜") : null,
      lockOptionWrap,
      styleCardsHost,
      adjust,
      el("div", { class: "sb-adv-box col" }, advToggleBtn, advBodyHost),
      note
    );
    const error = el("div", { role: "alert", class: "replan-all-error" });
    const body = el("div", null, form, error);
    const cancel = el("button", { type: "button", class: "btn" }, "取消");
    cancel.onclick = () => dlg._closeSelf();
    const start = el("button", { type: "button", class: "btn btn-primary" });
    const cost = el("small", { class: "muted", style: { marginRight: "auto" } });
    const dlg = showStackedModal(onApplied ? "重新规划全部分镜" : "规划分镜", body, [
      cost, cancel, start,
    ], { className: "modal-replan-all" });
    let scope = "";
    const updateScope = () => {
      const keep = chooseScope && !overwrite.checked;
      const reviewOnly = keep && !missing.length;
      const targets = keep && !reviewOnly ? missing : enabled;
      const count = targets.reduce((n, it) => n + effectiveCountForTopic(it, reviewOnly), 0);
      const lockedTotal = targets.reduce((n, it) => n + (lockedCountByTopic.get(it.id) || 0), 0);
      lockOptionWrap.hidden = reviewOnly || lockedTotal === 0;
      if (lockedTotal > 0) {
        const txtEl = lockOptionWrap.querySelector(".sb-lock-preserve-txt");
        if (txtEl) {
          txtEl.textContent = `🔒 保留已锁定的 ${lockedTotal} 镜（仅重做其余 ${Math.max(0, count - lockedTotal)} 镜）`;
        }
      }
      scope = `${targets.length} 篇 · ${count} 镜`;
      scopeLabel.textContent = scope;
      const modeHint = ` · ${formatStrategySummary()}`;
      scopeDescription.textContent = (reviewOnly ? "已有完整分镜" : keep ? `保留已规划的 ${enabled.length - missing.length} 篇`
        : fromScript ? "保留原稿配字，重选画面排版" : "仅规划脚本，完成后审稿") + modeHint;
      styleCardsHost.hidden = reviewOnly;
      adjust.hidden = reviewOnly;
      advToggleBtn.parentElement.hidden = reviewOnly;
      note.hidden = !onApplied && !chooseScope;
      const keepLockedNow = lockedTotal > 0 && preserveLockedCb.checked;
      note.textContent = keep
        ? (reviewOnly ? "已有分镜，点「进入审片台」可直接微调；想换风格重做请勾选上方「覆盖已有分镜」。" : "只补齐未规划的篇目，已有分镜和成图保持不变。")
        : (keepLockedNow
            ? `已锁定的 ${lockedTotal} 镜及其成图将原样保留。`
            : (dirty ? "将替换当前分镜、未保存的修改和手改提示词。" : "将替换已有分镜和手改提示词。") + "旧成图保留在作品里。");
      cost.textContent = reviewOnly ? "不调用模型" : "仅调用文字模型 · 不出图";
      start.textContent = reviewOnly ? "进入审片台" : keep ? "补齐分镜" : chooseScope ? "覆盖并规划" : "开始规划";
      error.replaceChildren();
    };
    overwrite.addEventListener("change", updateScope);
    preserveLockedCb.addEventListener("change", updateScope);
    paintStyleCards();
    paintAdvBody();
    updateScope();
    const closeBtn = dlg.querySelector(".modal-close");
    dlg.addEventListener("cancel", e => { if (replanning.has(id)) e.preventDefault(); });
    start.onclick = async () => {
      if (!isInitial && replanning.has(id)) return;

      const storyboardStrategyPayload = (stCtrl.strategyTouched || stCtrl.textDensity || stCtrl.countMode === "fixed" || (isInitial && input.value.trim()))
        ? {
            targetImageCount: stCtrl.countMode === "fixed" ? stCtrl.targetImageCount : 0,
            textDensity: stCtrl.textDensity || "",
            direction: isInitial ? input.value.trim() : "",
          }
        : undefined;

      const resolvedEpisodeCounts = {};
      if (!fromScript && (stCtrl.countMode === "scale" || Object.keys(stCtrl.episodeCounts).length > 0)) {
        for (const ep of enabled) {
          const eff = effectiveCountForTopic(ep, false);
          if (eff >= 1 && eff !== (ep.imageCount || ep.planSlides?.length || 0)) {
            resolvedEpisodeCounts[ep.id] = eff;
          }
        }
      }

      if (isInitial) {
        if (node) {
          if (stCtrl.strategyTouched || storyboardStrategyPayload) {
            node.formatStrategy = stCtrl.formatStrategy;
            if (stCtrl.formatStrategy === "custom" && stCtrl.customLayoutStrategy) {
              node.customLayoutStrategy = stCtrl.customLayoutStrategy;
            }
            if (storyboardStrategyPayload) node.storyboardStrategy = storyboardStrategyPayload;
            node.planSkillIds = [...stCtrl.planSkillIds];
          }
          if (!fromScript && node.type === "novel_director" && (stCtrl.countMode === "fixed" || Object.keys(resolvedEpisodeCounts).length > 0)) {
            const sNode = upstreamNodesOf(node.id, "novel_script")[0] || upstreamNodesOf(node.id, "novel_story")[0];
            if (sNode && Array.isArray(sNode.episodes)) {
              for (const ep of sNode.episodes) {
                if (resolvedEpisodeCounts[ep.id] >= 1) {
                  ep.imageCount = resolvedEpisodeCounts[ep.id];
                } else if (stCtrl.countMode === "fixed") {
                  ep.imageCount = stCtrl.targetImageCount;
                }
              }
              if (stCtrl.countMode === "fixed") {
                sNode.imageCountMode = "custom";
                sNode.defaultImageCount = stCtrl.targetImageCount;
              }
            }
          }
          recordEdit(false);
        }
        dlg._closeSelf();
        await startOrSyncBatch(node, { planOnly: true });
        return;
      }

      const onlyMissing = !onApplied && !overwrite.checked;
      if (onlyMissing && !missing.length) {
        dlg._closeSelf();
        await openReviewStudio(id, "", node);
        return;
      }
      const requestId = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
      const progress = reviewInkProgress(`正在规划 ${scope}`);
      replanning.set(id, { requestId, progress });
      dlg.setAttribute("closedby", "none");
      closeBtn.disabled = start.disabled = true;
      error.textContent = "";
      body.replaceChildren(progress);
      start.hidden = true;
      cancel.textContent = "停止规划";
      cancel.onclick = async () => {
        cancel.disabled = true;
        try {
          await api("POST", `/api/canvas/batch/${encodeURIComponent(id)}/replan`, { requestId, stop: true });
        } catch (e) {
          toast(e.message || "停止规划失败");
          cancel.disabled = false;
        }
      };

      const reqPayload = {
        requestId,
        updatedAt: batch.updatedAt,
        direction: input.value.trim(),
        workflow,
        onlyMissing,
        preserveLocked: Boolean(preserveLockedCb.checked && !lockOptionWrap.hidden),
      };
      if (reqPayload.preserveLocked) {
        const lockedSlides = {};
        for (const it of (batch.items || [])) {
          const idxs = (it.planSlides || []).map((sl, j) => (sl?.locked ? j : -1)).filter((j) => j >= 0);
          if (idxs.length) lockedSlides[it.id] = idxs;
        }
        if (Object.keys(lockedSlides).length) reqPayload.lockedSlides = lockedSlides;
      }
      if (stCtrl.strategyTouched || stCtrl.countMode === "fixed" || Object.keys(resolvedEpisodeCounts).length > 0) {
        reqPayload.formatStrategy = stCtrl.formatStrategy;
        if (stCtrl.formatStrategy === "custom" && stCtrl.customLayoutStrategy) {
          reqPayload.customLayoutStrategy = stCtrl.customLayoutStrategy;
        }
        if (!fromScript && stCtrl.countMode === "fixed") reqPayload.targetImageCount = stCtrl.targetImageCount;
        if (!fromScript && Object.keys(resolvedEpisodeCounts).length > 0) reqPayload.episodeCounts = resolvedEpisodeCounts;
        reqPayload.planSkillIds = stCtrl.planSkillIds;
      }
      if (storyboardStrategyPayload) {
        reqPayload.storyboardStrategy = storyboardStrategyPayload;
      }

      let res;
      try {
        res = await api("POST", `/api/canvas/batch/${encodeURIComponent(id)}/replan`, reqPayload);
        if (res?.stopped) {
          dlg._closeSelf();
          pulseAnchor(null, "muted");
          return;
        }
        if (!res?.batch) throw new Error("未收到完整分镜，请刷新审片台");
      } catch (e) {
        cancel.disabled = false;
        error.replaceChildren(
          el("strong", null, "脚本未更新，原分镜已保留"),
          el("div", null, e.message || "文字模型暂时没有返回结果，请稍后重试。"),
        );
        body.replaceChildren(form, error);
        start.hidden = start.disabled = closeBtn.disabled = false;
        dlg.removeAttribute("closedby");
        start.textContent = "重试规划";
        cancel.textContent = "返回审片台";
        cancel.onclick = () => {
          dlg._closeSelf();
          if (!onApplied) void openReviewStudio(id, "", node);
        };
        return;
      } finally {
        replanning.delete(id);
      }

      if (node && (stCtrl.strategyTouched || storyboardStrategyPayload)) {
        node.formatStrategy = stCtrl.formatStrategy;
        if (stCtrl.formatStrategy === "custom" && stCtrl.customLayoutStrategy) {
          node.customLayoutStrategy = stCtrl.customLayoutStrategy;
        }
        if (storyboardStrategyPayload) node.storyboardStrategy = storyboardStrategyPayload;
        node.planSkillIds = [...stCtrl.planSkillIds];
        if (node.type === "novel_director") {
          const sNode = upstreamNodesOf(node.id, "novel_script")[0] || upstreamNodesOf(node.id, "novel_story")[0];
          if (sNode && Array.isArray(sNode.episodes)) {
            for (const ep of sNode.episodes) {
              const updatedEp = (res.batch.items || []).find((x) => x.id === ep.id);
              if (updatedEp && updatedEp.imageCount) ep.imageCount = updatedEp.imageCount;
            }
          }
        }
        recordEdit(false);
      }

      dlg._closeSelf();
      batchDetails.set(id, res);
      if (onApplied) onApplied(res);
      else {
        renderWorkspace();
        await openReviewStudio(id, onlyMissing ? missing[0].id : "", node);
      }
      toast(`已规划 ${scope}，请审阅分镜`);
    };
  }

  function closeReviewStudio() {
    if (activeReviewStudio && typeof activeReviewStudio.close === "function") {
      activeReviewStudio.close();
    }
  }

  async function openReviewStudio(batchId, initialTopicId = "", runnerNode = null) {
    if (!batchId) return;
    if (activeReviewStudio) {
      if (activeReviewStudio.batchId === batchId) {
        if (initialTopicId && typeof activeReviewStudio.selectTopic === "function") {
          activeReviewStudio.selectTopic(initialTopicId);
        }
        if (typeof activeReviewStudio.refreshFromServer === "function") {
          void activeReviewStudio.refreshFromServer();
        }
        return;
      }
      activeReviewStudio.close();
    }

    const opening = reviewInkProgress("正在加载审稿台");
    opening.classList.add("review-ink-opening");
    const openingTimer = setTimeout(() => document.body.appendChild(opening), 250);
    const initialDetail = await refreshBatchDetail(batchId, false).finally(() => {
      clearTimeout(openingTimer);
      opening.remove();
    }) || batchDetails.get(batchId);
    if (!initialDetail?.batch) {
      toast("找不到该批次记录");
      return;
    }
    const enabledCount = (initialDetail.batch.items || []).filter((it) => it.enabled !== false).length;
    if (!enabledCount) {
      toast("当前批次没有已启用的选题");
      return;
    }

    let detail = initialDetail;
    let workingItems = [];
    const dirtyTopicIds = new Set();
    // The request owns its pending state until the new image is bound. A poll
    // can still report the previous (completed) image during a redraw.
    const generatingSlideKeys = new Set();
    const lastSlideImages = new Map(); // null reserves a failed/cancelled preview during retry
    const pendingActions = new Map();
    // A preview stays transient until the user types. Only edits pin a prompt.
    const promptDrafts = new Map();
    let editRevision = 0;
    const planningSlideKeys = new Set(); // `${topicId}:${slideIdx}` (#333)
    const previousSlideSnapshots = new Map(); // `${topicId}:${slideIdx}` -> slide snapshot before single-slide replan (#333)
    const planningTopicIds = new Set();
    let saving = false;
    let studioLayout = "grid"; // "grid" | "list"
    let topicFilter = "all"; // "all" | "review" | "done" | "issue"
    let topicSearch = "";
    let pollTimer = null;
    let closed = false;

    const cloneItemForStudio = (it) => ({
      ...it,
      planSlides: Array.isArray(it.planSlides)
        ? it.planSlides.map((sl, sIdx) => ({
            ...sl,
            index: sIdx,
            role: sl.role || (sIdx === 0 ? "cover" : "body"),
            theme: slideUnifiedThemeText(sl),
            text: "",
            characterLooks: sl.characterLooks && typeof sl.characterLooks === "object" ? { ...sl.characterLooks } : undefined,
            sceneVariantId: sl.sceneVariantId ? String(sl.sceneVariantId) : undefined,
          }))
        : [],
    });

    const syncWorkingItemsFromDetail = (freshDetail) => {
      detail = freshDetail;
      const freshItems = freshDetail?.batch?.items || [];
      if (!workingItems.length) {
        workingItems = freshItems.map(cloneItemForStudio);
        return;
      }
      const prevById = new Map(workingItems.map((x) => [x.id, x]));
      workingItems = freshItems.map((srvIt) => {
        const prev = prevById.get(srvIt.id);
        if (prev && dirtyTopicIds.has(srvIt.id)) {
          // Keep user's unsaved slide/style edits intact while absorbing live server statuses & image bindings.
          const mergedSlides = prev.planSlides.map((localSl, sIdx) => {
            const srvSl = Array.isArray(srvIt.planSlides) ? srvIt.planSlides[sIdx] : null;
            return {
              ...localSl,
              imageId: srvSl?.imageId || localSl.imageId || "",
              imageRunId: srvSl?.imageRunId || localSl.imageRunId || "",
            };
          });
          return {
            ...srvIt,
            styleOverride: prev.styleOverride,
            planSlides: mergedSlides,
            imageCount: mergedSlides.length || srvIt.imageCount,
          };
        }
        return cloneItemForStudio(srvIt);
      });
    };

    syncWorkingItemsFromDetail(initialDetail);

    const findInitialTopic = () => {
      if (initialTopicId) {
        const hit = workingItems.find((it) => it.id === initialTopicId);
        if (hit) return hit;
      }
      return workingItems.find((it) => it.enabled !== false && it.status === "plan_ready" && !it.planApproved)
        || workingItems.find((it) => it.enabled !== false && it.planSlides.length > 0)
        || workingItems.find((it) => it.enabled !== false)
        || workingItems[0];
    };
    let activeTopicId = findInitialTopic()?.id || "";

    const getBatch = () => detail?.batch || {};
    const isNovelPromo = () => getBatch()?.workflowKind === "novel_promo";
    const getRoleOptions = () => isNovelPromo()
      ? [
          ["cover", "📖 悬念封面"],
          ["body", "🎬 剧情分镜页"],
          ["summary", "🪝 断章悬念页"],
        ]
      : [
          ["cover", "📕 小红书封面图"],
          ["body", "📄 内容页"],
          ["summary", "🏁 结尾页"],
        ];
    const getStats = () => detail?.stats || { enabled: workingItems.filter((x) => x.enabled !== false).length, done: 0, partial: 0, doneImages: 0, totalImages: 0 };
    const getRuns = () => detail?.runs || {};
    const getImagesMap = () => detail?.images || {};
    const getPosts = () => detail?.posts || {};
    const getRunnerNode = () => runnerNode
      || (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === batchId)
      || null;

    const getIPConfig = () => {
      const b = getBatch();
      const cnt = (b.persona?.refSpecs?.length || 0) || (b.visualConfig?.refSpecs?.length || 0) || (b.visualConfig?.refs?.length || 0);
      const mode = b.visualConfig?.ipRefMode || b.persona?.ipRefMode || "auto";
      return { hasIP: cnt > 0 && mode !== "none", mode };
    };

    const slideUsesIp = (sl, sIdx, total) => {
      const { hasIP, mode } = getIPConfig();
      if (!hasIP) return false;
      if (typeof sl?.useRef === "boolean") return sl.useRef;
      if (mode === "all") return true;
      return isCoverSlide(sl, sIdx) || sl?.role === "summary" || (total >= 3 && sIdx === total - 1);
    };

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "小红书全屏审稿工作台",
    });

    const headerEl = el("header", { class: "xhs-studio-header" });
    const railSearchIn = el("input", {
      type: "search",
      class: "input xhs-studio-search",
      placeholder: "筛选选题标题或画风…",
    });
    const railFilterBar = el("div", { class: "xhs-studio-filters", role: "tablist" });
    const railListEl = el("div", { class: "xhs-studio-rail-list" });
    const railEl = el("aside", { class: "xhs-studio-rail" },
      el("div", { class: "xhs-studio-rail-top" }, railSearchIn, railFilterBar),
      railListEl
    );

    const mainHeadEl = el("div", { class: "xhs-studio-main-head" });
    const mainGridEl = el("div", { class: "xhs-studio-slides" });
    const mainFootEl = el("div", { class: "xhs-studio-main-foot" });
    const mainScrollEl = el("div", { class: "xhs-studio-main-scroll" }, mainGridEl, mainFootEl);
    const mainEl = el("main", { class: "xhs-studio-main" }, mainHeadEl, mainScrollEl);

    const shellEl = el("div", { class: "xhs-studio-body" }, railEl, mainEl);
    appendNodes(overlay, headerEl, shellEl);

    let activeProgress = null;
    const updateProgress = () => {
      const pendingVals = [...pendingActions.values()];
      const label = pendingVals[pendingVals.length - 1] || (saving ? "正在保存分镜" :
        getBatch().status === "running" ? (getBatch().autopilotStage || "正在批量制作") : "");
      if (closed || label === (activeProgress?.dataset.label || "")) return;
      activeProgress?.remove();
      activeProgress = null;
      if (label) {
        activeProgress = reviewInkProgress(label);
        activeProgress.dataset.label = label;
        overlay.appendChild(activeProgress);
      }
    };

    const withProgress = async (key, label, action) => {
      if (pendingActions.has(key)) return;
      pendingActions.set(key, label);
      updateProgress();
      try {
        return await action();
      } finally {
        pendingActions.delete(key);
        updateProgress();
      }
    };

    const markTopicDirty = (topicId) => {
      editRevision++;
      dirtyTopicIds.add(topicId);
      slideEditsDirty = true;
      paintHeader();
      paintRail();
    };

    const persistEdits = async ({ silent = false } = {}) => {
      if (saving) return false;
      for (const it of workingItems) {
        const blank = it.planSlides.findIndex(sl => sl.themeEdited && sl.promptOverride == null && !sl.theme?.trim());
        if (blank >= 0) {
          toast(`${it.topic} · P${blank + 1} 主题为空，请填写本镜主题`);
          return false;
        }
        const empty = it.planSlides.findIndex(sl => sl.promptOverride != null && !sl.promptOverride.trim());
        if (empty >= 0) {
          toast(`${it.topic} · P${empty + 1} 提示词为空，请填写或恢复自动拼接`);
          return false;
        }
      }
      const revision = editRevision;
      saving = true;
      paintHeader();
      try {
        workingItems.forEach((it) => {
          it.planSlides.forEach((sl, sIdx) => {
            sl.index = sIdx;
            sl.text = ""; // unified into Theme (#307)
          });
          if (it.planSlides.length > 0) it.imageCount = it.planSlides.length;
        });
        const res = await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, {
          items: workingItems,
        });
        if (res?.batch) {
          const merged = { ...(batchDetails.get(batchId) || detail || {}), ...res };
          batchDetails.set(batchId, merged);
          if (revision === editRevision) {
            dirtyTopicIds.clear();
            slideEditsDirty = false;
          }
          syncWorkingItemsFromDetail(merged);
        } else if (revision === editRevision) {
          dirtyTopicIds.clear();
          slideEditsDirty = false;
        }
        if (revision !== editRevision) {
          toast("保存期间有新修改，请再次保存或出图");
          return false;
        }
        if (!silent) inkFeedback("已保存分镜", { tone: "seal" });
        return true;
      } catch (e) {
        toast(e.message || "保存分镜修改失败");
        return false;
      } finally {
        saving = false;
        paintHeader();
        paintRail();
      }
    };

    const previewAssembledPrompt = async (cur, sl, sIdx) => {
      const b = getBatch();
      const effTheme = effectiveSlideThemeForPreview(
        sl,
        sIdx,
        Array.isArray(cur?.planSlides) ? cur.planSlides.length : 0,
        cur?.topic || "",
        b.workflowKind || "xhs_batch"
      );
      if (!effTheme) {
        toast("请先填写本页主题后再预览提示词");
        return;
      }
      const vc = b.visualConfig || {};
      const styleCode = cur.styleOverride || cur.resolvedStyle || vc.style1 || b.persona?.defaultStyle || "";
      const layoutCode = sl.layout || vc.layout || b.persona?.defaultLayout || "";
      const ratio = vc.ratio || b.persona?.defaultRatio || "3:4";
      const novel = isNovelPromo();
      const mode = novel ? (vc.comicGraphicText ? "graphic-text" : "pure-image") : (vc.mode || "graphic-text");
      const isComicLay = novel || (mode !== "pure-image" && isComicStoryboardLayout(layoutCode, catalog?.layouts));
      const defaultNarr = true;
      const buildSlideNovelBiblePayload = (nb, sl) => {
        if (!nb) return undefined;
        const cSet = new Set((Array.isArray(sl?.characterIds) ? sl.characterIds : []).map((x) => String(x || "").split(":")[0].trim().toLowerCase()).filter(Boolean));
        const pSet = new Set((Array.isArray(sl?.propIds) ? sl.propIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
        const sKey = String(sl?.sceneId || "").split(":")[0].trim().toLowerCase();
        const matchAny = (item, set) => set.has(String(item?.id || "").trim().toLowerCase()) || set.has(String(item?.name || "").trim().toLowerCase());
        return {
          eraSpec: nb.eraSpec || "",
          worldSummary: nb.worldSummary || "",
          narrativePov: nb.narrativePov || "",
          characters: (nb.characters || []).filter((c) => matchAny(c, cSet)),
          props: (nb.props || []).filter((p) => matchAny(p, pSet)),
          scenes: sKey ? (nb.scenes || []).filter((s) => String(s?.id || "").trim().toLowerCase() === sKey || String(s?.name || "").trim().toLowerCase() === sKey) : [],
        };
      };

      const payload = {
        style: styleCode,
        style2: vc.style2 || "",
        layout: layoutCode,
        comicNarration: isComicLay
          ? (typeof sl.comicNarration === "boolean"
              ? sl.comicNarration
              : (typeof vc.comicNarration === "boolean" ? vc.comicNarration : defaultNarr))
          : false,
        comicBubble: isComicLay
          ? (typeof sl.comicBubble === "boolean" ? sl.comicBubble : (vc.comicBubble !== false))
          : false,
        color: vc.color || "",
        tone: vc.tone || "",
        mood: vc.mood || "",
        theme: effTheme,
        novelPage: novel ? { source: cur.sourceExcerpt || "", count: cur.planSlides.length, slide: { ...sl, index: sIdx } } : undefined,
        novelBible: novel ? buildSlideNovelBiblePayload(b.novelBible, sl) : undefined,
        ipRefMode: novel ? (vc.ipRefMode || b.persona?.ipRefMode || "") : undefined,
        suppressGraphicTextSuffix: novel && !vc.comicGraphicText,
        ratio,
        mode,
        extra: vc.whitespace ? `留白程度：${vc.whitespace}` : "",
      };
      const requestedRevision = editRevision;
      try {
        const res = await api("POST", "/api/prompt", payload);
        const promptObj = res?.result || res || {};
        const assembled = promptObj.primary || promptObj.zh || promptObj.en || effTheme;
        if (novel) {
          if (closed || activeTopicId !== cur.id) return;
          if (requestedRevision !== editRevision) {
            toast("分镜刚刚有修改，请重新打开提示词");
            return;
          }
          const live = workingItems.find(it => it.id === cur.id)?.planSlides[sIdx];
          if (!live || live.theme !== sl.theme) return;
          promptDrafts.set(`${cur.id}:${sIdx}`, {
            value: res?.editablePrompt || assembled,
            theme: sl.theme,
            protected: Boolean(res?.siteModelOnly),
            sceneFallbackPrompt: res?.sceneFallbackPrompt || "",
            anchorBlockPrompt: res?.anchorBlockPrompt || "",
          });
          openNovelPromptEditorModal(cur, sIdx, {
            initialText: live.promptOverride != null ? live.promptOverride : (res?.editablePrompt || assembled),
            isProtected: Boolean(res?.siteModelOnly),
            sceneFallbackPrompt: res?.sceneFallbackPrompt || "",
            anchorBlockPrompt: res?.anchorBlockPrompt || "",
            styleCode,
            layoutCode,
            ratio,
          });
          return;
        }
        const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(720px, 86vw)" } },
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            isCoverSlide(sl, sIdx) ? el("span", { class: "badge badge-accent" }, "📕 小红书封面图") : el("span", { class: "badge" }, `P${sIdx + 1}`),
            styleCode ? el("span", { class: "badge" }, `画风 ${styleCode}`) : null,
            layoutCode ? el("span", { class: "badge" }, `图型 ${layoutCode}`) : null,
            el("span", { class: "badge" }, `比例 ${ratio}`),
            el("span", { class: "badge" }, mode === "pure-image" ? "纯图" : "图文一体")
          ),
          res?.siteModelOnlyNotice
            ? el("p", { class: "muted", style: { margin: 0, fontSize: "12px", color: "var(--accent)" } }, res.siteModelOnlyNotice)
            : el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "以下提示词与「生图」栏目使用完全相同的结构化字段拼接引擎，视觉构图由生图模型自动发挥："),
          el("pre", { class: "xhs-studio-prompt-pre" }, assembled)
        );
        let prevDlg = null;
        prevDlg = showStackedModal(`👁 P${sIdx + 1} 拼接提示词预览`, body, [
          el("button", {
            type: "button",
            class: "btn",
            onClick: async () => toast((await copyText(assembled)) ? "已复制完整生图提示词" : "复制失败"),
          }, "📋 复制提示词"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => prevDlg?._closeSelf?.() }, "关闭"),
        ]);
      } catch (e) {
        toast(e.message || "提示词预览失败");
      }
    };

    const fetchAssembledPromptForSlide = async (cur, sl, sIdx) => {
      const b = getBatch();
      const vc = b.visualConfig || {};
      const styleCode = cur.styleOverride || cur.resolvedStyle || vc.style1 || b.persona?.defaultStyle || "";
      const layoutCode = sl.layout || vc.layout || b.persona?.defaultLayout || "";
      const ratio = vc.ratio || b.persona?.defaultRatio || "3:4";
      const novel = isNovelPromo();
      const mode = novel ? (vc.comicGraphicText ? "graphic-text" : "pure-image") : (vc.mode || "graphic-text");
      const isComicLay = novel || (mode !== "pure-image" && isComicStoryboardLayout(layoutCode, catalog?.layouts));
      const buildMiniBible = (nb, slide) => {
        if (!nb) return undefined;
        const cSet = new Set((Array.isArray(slide?.characterIds) ? slide.characterIds : []).map((x) => String(x || "").split(":")[0].trim().toLowerCase()).filter(Boolean));
        const pSet = new Set((Array.isArray(slide?.propIds) ? slide.propIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
        const sKey = String(slide?.sceneId || "").split(":")[0].trim().toLowerCase();
        const matchAny = (item, set) => set.has(String(item?.id || "").trim().toLowerCase()) || set.has(String(item?.name || "").trim().toLowerCase());
        return {
          eraSpec: nb.eraSpec || "",
          worldSummary: nb.worldSummary || "",
          narrativePov: nb.narrativePov || "",
          characters: (nb.characters || []).filter((c) => matchAny(c, cSet)),
          props: (nb.props || []).filter((p) => matchAny(p, pSet)),
          scenes: sKey ? (nb.scenes || []).filter((s) => String(s?.id || "").trim().toLowerCase() === sKey || String(s?.name || "").trim().toLowerCase() === sKey) : [],
        };
      };
      const payload = {
        style: styleCode,
        style2: vc.style2 || "",
        layout: layoutCode,
        comicNarration: isComicLay
          ? (typeof sl.comicNarration === "boolean"
              ? sl.comicNarration
              : (typeof vc.comicNarration === "boolean" ? vc.comicNarration : true))
          : false,
        comicBubble: isComicLay
          ? (typeof sl.comicBubble === "boolean" ? sl.comicBubble : (vc.comicBubble !== false))
          : false,
        color: vc.color || "",
        tone: vc.tone || "",
        mood: vc.mood || "",
        theme: String(sl.theme || cur.topic || "").trim(),
        novelPage: novel ? { source: cur.sourceExcerpt || "", count: cur.planSlides.length, slide: { ...sl, index: sIdx } } : undefined,
        novelBible: novel ? buildMiniBible(b.novelBible, sl) : undefined,
        ipRefMode: novel ? (vc.ipRefMode || b.persona?.ipRefMode || "") : undefined,
        suppressGraphicTextSuffix: novel && !vc.comicGraphicText,
        ratio,
        mode,
        extra: vc.whitespace ? `留白程度：${vc.whitespace}` : "",
      };
      const res = await api("POST", "/api/prompt", payload);
      const promptObj = res?.result || res || {};
      return {
        text: res?.editablePrompt || promptObj.primary || promptObj.zh || promptObj.en || String(sl.theme || "").trim(),
        isProtected: Boolean(res?.siteModelOnly),
        sceneFallbackPrompt: res?.sceneFallbackPrompt || "",
        anchorBlockPrompt: res?.anchorBlockPrompt || "",
        styleCode,
        layoutCode,
        ratio,
      };
    };

    const openNovelPromptEditorModal = (cur, startIdx, seed = null) => {
      const b = getBatch();
      const isRunning = b.status === "running";
      const runs = getRuns();
      const imagesMap = getImagesMap();
      const initialSlide = workingItems.find(it => it.id === cur.id)?.planSlides[startIdx];
      let idx = startIdx;
      let baseline = "";
      let pendingSkipScene = Boolean(initialSlide?.skipAutoSceneAnchor);
      let pendingSkipAnchor = Boolean(initialSlide?.skipAutoAnchor);
      let baselineSkipScene = pendingSkipScene;
      let baselineSkipAnchor = pendingSkipAnchor;
      let isProtected = Boolean(seed?.isProtected);
      let sceneFallbackPrompt = String(seed?.sceneFallbackPrompt || "");
      let anchorBlockPrompt = String(seed?.anchorBlockPrompt || "");
      let meta = { styleCode: seed?.styleCode || "", layoutCode: seed?.layoutCode || "", ratio: seed?.ratio || "3:4" };
      let dlg = null;

      const stripAnchorSceneLine = (block) => {
        const text = String(block || "").trim();
        if (!text) return "";
        const lines = text.split(/\r?\n/);
        if (!lines.length) return "";
        const header = lines[0];
        let hasAssetLine = false;
        const kept = [];
        for (const ln of lines.slice(1)) {
          const t = ln.trim();
          if (!t || t.startsWith("- 场景（")) continue;
          if (!t.startsWith("- 画面文字视角提醒：")) hasAssetLine = true;
          kept.push(ln);
        }
        return hasAssetLine ? `${header}\n${kept.join("\n")}` : "";
      };

      const insertBeforeTheme = (raw, block) => {
        const bText = String(block || "").trim();
        const rText = String(raw || "");
        if (!bText || rText.includes(bText)) return rText;
        const marker = "\n\n主题：";
        const pos = rText.indexOf(marker);
        if (pos >= 0) {
          return `${rText.slice(0, pos).replace(/\n+$/, "")}\n\n${bText}${rText.slice(pos)}`;
        }
        if (rText.startsWith("主题：")) {
          return `${bText}\n\n${rText}`;
        }
        return [bText, rText.trim()].filter(Boolean).join("\n\n");
      };

      const metaBar = el("div", { class: "xhs-pe-meta" });
      const sideCol = el("aside", { class: "xhs-pe-side" });
      const autoAppendHost = el("div", { class: "xhs-pe-auto-append-host" });
      const hintEl = el("span", { class: "xhs-pe-hint" });
      const liveStatsEl = el("span", { class: "pc-xhs-copy-stat mono" });
      const ta = el("textarea", {
        class: "textarea xhs-pe-textarea",
        placeholder: "填写这一镜的完整出图提示词，或点击下方「恢复自动」",
        disabled: isRunning,
      });

      const prevBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { void switchSlide(idx - 1); } }, "‹ 上一镜");
      const nextBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { void switchSlide(idx + 1); } }, "下一镜 ›");
      const reloadBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "重新按当前主题、画风、图型与原稿拉取最新自动拼接提示词",
        disabled: isRunning,
        onClick: async () => {
          const live = workingItems.find(it => it.id === cur.id)?.planSlides[idx];
          if (!live) return;
          reloadBtn.disabled = true;
          try {
            const fresh = await fetchAssembledPromptForSlide(cur, { ...live, skipAutoSceneAnchor: false, skipAutoAnchor: false }, idx);
            ta.value = fresh.text;
            pendingSkipScene = false;
            pendingSkipAnchor = false;
            isProtected = fresh.isProtected;
            sceneFallbackPrompt = fresh.sceneFallbackPrompt || "";
            anchorBlockPrompt = fresh.anchorBlockPrompt || "";
            meta = { styleCode: fresh.styleCode, layoutCode: fresh.layoutCode, ratio: fresh.ratio };
            updateLiveHeader();
            pulseAnchor();
          } catch (e) {
            toast(e?.message || "重新读取失败", { type: "error" });
          } finally {
            reloadBtn.disabled = isRunning;
          }
        },
      }, "↺ 重读拼接");
      const restoreBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "移除本镜手动提示词，恢复根据主题、画风和原稿自动拼接",
        disabled: isRunning || saving,
        onClick: () => {
          const live = workingItems.find(it => it.id === cur.id)?.planSlides[idx];
          const k = `${cur.id}:${idx}`;
          promptDrafts.delete(k);
          if (live) {
            let changed = false;
            if (live.promptOverride != null) { delete live.promptOverride; changed = true; }
            if (live.skipAutoSceneAnchor) { delete live.skipAutoSceneAnchor; changed = true; }
            if (live.skipAutoAnchor) { delete live.skipAutoAnchor; changed = true; }
            if (changed) markTopicDirty(cur.id);
          }
          paintActiveTopic();
          dlg?._closeSelf?.();
          pulseAnchor();
        },
      }, "恢复自动");
      const copyBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => toast((await copyText(ta.value)) ? `已复制 P${idx + 1} 提示词` : "复制失败"),
      }, "📋 复制");
      const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消");
      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isRunning,
        onClick: () => {
          if (!commitCurrent()) return;
          dlg?._closeSelf?.();
          inkFeedback("已保存提示词", { tone: "seal" });
        },
      }, "保存提示词");
      const saveAndGenBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: isRunning,
        title: "保存提示词并仅重绘本镜（Ctrl / ⌘ + Enter）",
        onClick: () => {
          const live = currentSlide();
          if (live && (live.promptOverride != null || isDirty())) {
            if (!commitCurrent()) return;
          }
          const targetIdx = idx;
          dlg?._closeSelf?.();
          void triggerSingleSlideGenerate(cur, targetIdx);
        },
      }, "保存并出图");

      const currentSlide = () => workingItems.find(it => it.id === cur.id)?.planSlides[idx];
      const isDirty = () => ta.value !== baseline || pendingSkipScene !== baselineSkipScene || pendingSkipAnchor !== baselineSkipAnchor;

      const renderAutoAppendBlock = () => {
        clear(autoAppendHost);
        const sl = currentSlide();
        const hasOverride = sl?.promptOverride != null;
        if (pendingSkipAnchor) {
          autoAppendHost.hidden = false;
          autoAppendHost.appendChild(
            el("div", { class: "xhs-pe-auto-append is-taken-over" },
              el("div", { class: "xhs-pe-auto-append-hint" }, "✓ 本镜设定锚点已写入编辑框并由本镜自行接管，出图时不再重复追加。如需恢复自动同步，请点击左下角「恢复自动」。")
            )
          );
          return;
        }
        let appendText = "";
        let label = "";
        let subHint = "";
        let takeoverMode = "";
        if (pendingSkipScene) {
          const remaining = stripAnchorSceneLine(anchorBlockPrompt);
          if (!remaining) {
            autoAppendHost.hidden = false;
            autoAppendHost.appendChild(
              el("div", { class: "xhs-pe-auto-append is-taken-over" },
                el("div", { class: "xhs-pe-auto-append-hint" }, "✓ 场景文字设定已写入编辑框并由本镜自行接管，出图时不再重复追加。保存后生效；如需恢复自动同步，请点击左下角「恢复自动」。")
              )
            );
            return;
          }
          appendText = remaining;
          label = "已接管场景 · 出图时仍自动拼接以下设定锚点";
          subHint = "场景设定已写入上方编辑框；以下设定锚点仍会在出图时自动拼接，也可以一并写入接管。";
          takeoverMode = "anchor";
        } else {
          appendText = hasOverride ? anchorBlockPrompt : sceneFallbackPrompt;
          if (!appendText) {
            autoAppendHost.hidden = true;
            return;
          }
          label = hasOverride
            ? "出图时自动拼接 · 本镜设定锚点（角色 / 道具 / 场景）"
            : "出图时自动拼接 · 场景文字设定（当前无场景参考图）";
          subHint = hasOverride
            ? "已保留在独立区，避免手动覆盖时丢失或重复；如需修改文字设定请前往「资产盘点」，或点击右上角写入编辑框并自行接管。"
            : "修改场景描述请前往「资产盘点」；补齐场景参考图后会自动切换为参考图。如需单镜微调，可点击右上角写入编辑框并自行接管。";
          takeoverMode = hasOverride ? "anchor" : "scene";
        }
        autoAppendHost.hidden = false;
        autoAppendHost.appendChild(
          el("div", { class: "xhs-pe-auto-append" },
            el("div", { class: "xhs-pe-auto-append-head" },
              el("span", { class: "xhs-pe-auto-append-title" }, label),
              el("div", { class: "xhs-pe-auto-append-actions" },
                el("button", {
                  type: "button",
                  class: "btn btn-sm xhs-pe-auto-takeover",
                  disabled: isRunning,
                  title: takeoverMode === "scene"
                    ? "将场景文字设定插入编辑框，并标记本镜出图时不再重复追加该场景文字"
                    : "将以下设定锚点追加到编辑框末尾，并标记本镜出图时不再重复追加",
                  onClick: () => {
                    if (takeoverMode === "scene") {
                      ta.value = insertBeforeTheme(ta.value, appendText);
                      pendingSkipScene = true;
                      pulseAnchor();
                    } else {
                      const trimmed = appendText.trim();
                      if (!String(ta.value || "").includes(trimmed)) {
                        ta.value = [String(ta.value || "").trim(), trimmed].filter(Boolean).join("\n\n");
                      }
                      pendingSkipAnchor = true;
                      pulseAnchor();
                    }
                    paintSide();
                    updateLiveHeader();
                    ta.focus({ preventScroll: true });
                  },
                }, "写入编辑框并自行接管"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm xhs-pe-auto-copy",
                  title: "复制编辑框正文 + 自动拼接设定",
                  onClick: async () => {
                    const full = [String(ta.value || "").trim(), appendText.trim()].filter(Boolean).join("\n\n");
                    toast((await copyText(full)) ? `已复制 P${idx + 1} 完整提示词（含自动拼接）` : "复制失败");
                  },
                }, "📋 复制含拼接")
              )
            ),
            el("pre", { class: "xhs-pe-auto-append-body" }, appendText),
            el("div", { class: "xhs-pe-auto-append-hint" }, subHint)
          )
        );
      };

      const updateLiveHeader = () => {
        const sl = currentSlide();
        const text = ta.value || "";
        const chars = Array.from(text.trim()).length;
        const lines = text ? text.split(/\r?\n/).length : 0;
        liveStatsEl.textContent = `${chars} 字 · ${lines} 行`;
        const hasOverride = sl?.promptOverride != null;
        clear(metaBar);
        appendNodes(metaBar,
          el("span", { class: "badge mono" + (isCoverSlide(sl || {}, idx) ? " badge-accent" : "") }, `P${idx + 1} / ${cur.planSlides.length}`),
          hasOverride
            ? el("span", { class: "badge xhs-pe-badge-custom" }, "已自定义覆盖")
            : el("span", { class: "badge" }, "基于自动拼接"),
          isDirty() ? el("span", { class: "badge xhs-pe-badge-dirty" }, "未保存修改") : null,
          isProtected ? el("span", { class: "badge" }, "云端补充画风") : null,
          meta.styleCode ? el("span", { class: "badge" }, `画风 ${meta.styleCode}`) : null,
          meta.layoutCode ? el("span", { class: "badge" }, `图型 ${meta.layoutCode}`) : null,
          meta.ratio ? el("span", { class: "badge" }, meta.ratio) : null
        );
        hintEl.textContent = isProtected
          ? "云端受保护画风：仅编辑本镜提示词主体，角色参考图与配音保留"
          : "仅影响本镜出图，角色参考图与配音保留 · Ctrl / ⌘ + Enter 保存并出图";
        renderAutoAppendBlock();
        restoreBtn.disabled = isRunning || saving || !hasOverride;
        prevBtn.disabled = idx <= 0;
        nextBtn.disabled = idx >= cur.planSlides.length - 1;
        const titleEl = dlg?.querySelector(".modal-title");
        if (titleEl) titleEl.textContent = `P${idx + 1} 出图提示词`;
        ta.setAttribute("aria-label", `P${idx + 1} 出图提示词`);
        ta.dataset.promptEditor = String(idx);
      };

      const paintSide = () => {
        clear(sideCol);
        const sl = currentSlide();
        if (!sl) return;
        const im = resolveSlideImageFromDetail(cur, sl, idx, runs, imagesMap);
        const imgSrc = im && im.status === "done" && (im.thumb || im.path)
          ? localImg(im.thumb || im.path, 520)
          : "";
        const fullSrc = im && im.status === "done" ? (im.path || im.thumb || "") : "";
        const previewEl = imgSrc
          ? el("button", {
              type: "button",
              class: "xhs-pe-thumb-btn",
              title: "点击放大查看当前分镜图",
              onClick: () => openMediaLightbox({ items: [{ path: fullSrc, title: `P${idx + 1}` }], index: 0, title: `P${idx + 1}` }),
            }, el("img", { src: imgSrc, alt: `P${idx + 1}` }), el("span", { class: "xhs-pe-thumb-zoom" }, "⤢ 放大"))
          : el("div", { class: "xhs-pe-thumb-empty" }, el("span", null, "本镜尚未出图"));

        const nb = b.novelBible;
        const chips = [];
        if (nb) {
          (Array.isArray(sl.characterIds) ? sl.characterIds : []).forEach((cid) => {
            const ch = (nb.characters || []).find(c => c.id === cid);
            if (!ch) return;
            const lid = sl.characterLooks?.[cid] || ch.activeLookId || "";
            const lk = (ch.looks || []).find(l => l.id === lid);
            chips.push(el("span", { class: "xhs-pe-chip" }, `👤 ${ch.name}${lk?.label ? ` · ${lk.label}` : ""}`));
          });
          (Array.isArray(sl.propIds) ? sl.propIds : []).forEach((pid) => {
            const pr = (nb.props || []).find(p => p.id === pid);
            if (pr) chips.push(el("span", { class: "xhs-pe-chip" }, `🧰 ${pr.name}`));
          });
          if (sl.sceneId) {
            const sc = (nb.scenes || []).find(s => s.id === sl.sceneId);
            if (sc) {
              const vars = Array.isArray(sc.variants) ? sc.variants : [];
              const wantVar = String(sl.sceneVariantId || "").trim();
              const activeVar = vars.length ? ((wantVar && vars.find((x) => x.id === wantVar)) || vars.find((x) => x.id === sc.activeVariantId) || vars[0]) : null;
              const hasScImg = Boolean(activeVar?.refSpecs?.[0]?.path || activeVar?.refSpecs?.[0]?.localPath || sc.refSpecs?.[0]?.path || sc.refSpecs?.[0]?.localPath);
              const takenOver = Boolean(pendingSkipScene || pendingSkipAnchor);
              chips.push(el("span", {
                class: "xhs-pe-chip" + (hasScImg ? "" : " is-scene-text"),
                title: hasScImg
                  ? "将绑定场景参考图"
                  : (takenOver ? "场景文字设定已写入编辑框并由本镜自行接管" : "无场景参考图，出图时已自动拼接场景文字提示词（见编辑框下方）"),
              }, `🏯 ${sc.name}${hasScImg ? "" : (takenOver ? " · 文字已接管" : " · 文字兜底")}`));
            }
          }
        }

        appendNodes(sideCol,
          previewEl,
          el("div", { class: "xhs-pe-side-card" },
            el("div", { class: "xhs-pe-side-label" }, "原主题对照"),
            el("div", { class: "xhs-pe-side-text" }, sl.theme || "（未填写本镜主题）")
          ),
          chips.length ? el("div", { class: "xhs-pe-side-card" },
            el("div", { class: "xhs-pe-side-label" }, "本镜绑定资产"),
            el("div", { class: "xhs-pe-chips" }, ...chips)
          ) : null
        );
      };

      const commitCurrent = () => {
        const val = ta.value;
        if (!val.trim()) {
          toast("提示词不能为空，请填写或点击「恢复自动」", { type: "warn" });
          ta.focus();
          return false;
        }
        const live = currentSlide();
        if (!live) return false;
        live.promptOverride = val;
        if (pendingSkipScene) live.skipAutoSceneAnchor = true;
        else delete live.skipAutoSceneAnchor;
        if (pendingSkipAnchor) live.skipAutoAnchor = true;
        else delete live.skipAutoAnchor;
        baseline = val;
        baselineSkipScene = pendingSkipScene;
        baselineSkipAnchor = pendingSkipAnchor;
        promptDrafts.set(`${cur.id}:${idx}`, { value: val, theme: live.theme, protected: isProtected });
        markTopicDirty(cur.id);
        paintActiveTopic();
        updateLiveHeader();
        return true;
      };

      const loadSlideIntoModal = async (targetIdx, initialTextOverride = null) => {
        const live = workingItems.find(it => it.id === cur.id)?.planSlides[targetIdx];
        if (!live) return;
        idx = targetIdx;
        pendingSkipScene = Boolean(live.skipAutoSceneAnchor);
        pendingSkipAnchor = Boolean(live.skipAutoAnchor);
        baselineSkipScene = pendingSkipScene;
        baselineSkipAnchor = pendingSkipAnchor;
        if (initialTextOverride !== null) {
          ta.value = initialTextOverride;
          baseline = live.promptOverride != null ? live.promptOverride : initialTextOverride;
          paintSide();
          updateLiveHeader();
          return;
        }
        if (live.promptOverride != null) {
          const vc = b.visualConfig || {};
          meta = {
            styleCode: cur.styleOverride || cur.resolvedStyle || vc.style1 || b.persona?.defaultStyle || "",
            layoutCode: live.layout || vc.layout || b.persona?.defaultLayout || "",
            ratio: vc.ratio || b.persona?.defaultRatio || "3:4",
          };
          sceneFallbackPrompt = "";
          anchorBlockPrompt = "";
          ta.value = live.promptOverride;
          baseline = live.promptOverride;
          paintSide();
          updateLiveHeader();
          // Fetch fresh auto-appended anchor/scene metadata for display without overwriting user text.
          void fetchAssembledPromptForSlide(cur, live, targetIdx).then((fresh) => {
            if (idx !== targetIdx) return;
            sceneFallbackPrompt = fresh.sceneFallbackPrompt || "";
            anchorBlockPrompt = fresh.anchorBlockPrompt || "";
            renderAutoAppendBlock();
          }).catch(() => {});
          return;
        }
        ta.value = "正在拼接该镜提示词…";
        ta.disabled = true;
        sceneFallbackPrompt = "";
        anchorBlockPrompt = "";
        paintSide();
        updateLiveHeader();
        try {
          const fresh = await fetchAssembledPromptForSlide(cur, live, targetIdx);
          if (idx !== targetIdx) return;
          isProtected = fresh.isProtected;
          sceneFallbackPrompt = fresh.sceneFallbackPrompt || "";
          anchorBlockPrompt = fresh.anchorBlockPrompt || "";
          meta = { styleCode: fresh.styleCode, layoutCode: fresh.layoutCode, ratio: fresh.ratio };
          ta.value = fresh.text;
          baseline = fresh.text;
          promptDrafts.set(`${cur.id}:${targetIdx}`, {
            value: fresh.text,
            theme: live.theme,
            protected: fresh.isProtected,
            sceneFallbackPrompt,
            anchorBlockPrompt,
          });
        } catch (e) {
          ta.value = "";
          baseline = "";
          toast(e?.message || "读取提示词失败", { type: "error" });
        } finally {
          ta.disabled = isRunning;
          updateLiveHeader();
          ta.focus({ preventScroll: true });
        }
      };

      const switchSlide = async (nextIdx) => {
        if (nextIdx < 0 || nextIdx >= cur.planSlides.length || nextIdx === idx) return;
        if (isDirty()) {
          const saveFirst = await confirmModal({
            title: `P${idx + 1} 提示词有未保存修改`,
            message: `切换到 P${nextIdx + 1} 前，是否先保存当前修改？`,
            confirmText: "保存并切换",
            cancelText: "放弃修改并切换",
          });
          if (saveFirst && !commitCurrent()) return;
        }
        await loadSlideIntoModal(nextIdx);
      };

      ta.addEventListener("input", updateLiveHeader);
      ta.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229 || e.repeat) return;
        if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
          e.preventDefault();
          e.stopPropagation();
          const live = currentSlide();
          if (live && (live.promptOverride != null || isDirty())) {
            if (!commitCurrent()) return;
          }
          const targetIdx = idx;
          dlg?._closeSelf?.();
          void triggerSingleSlideGenerate(cur, targetIdx);
        }
      });

      const body = el("div", { class: "xhs-pe-body" },
        el("div", { class: "xhs-pe-topbar" }, metaBar, liveStatsEl),
        el("div", { class: "xhs-pe-layout" },
          sideCol,
          el("div", { class: "xhs-pe-main" },
            el("div", { class: "xhs-pe-hint-bar" }, hintEl),
            ta,
            autoAppendHost
          )
        )
      );

      const footLeft = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        prevBtn, nextBtn, copyBtn, reloadBtn, restoreBtn
      );
      const footRight = el("div", { class: "row", style: { gap: "6px", alignItems: "center", marginLeft: "auto" } },
        cancelBtn, saveBtn, saveAndGenBtn
      );

      dlg = showStackedModal(`P${idx + 1} 出图提示词`, body, [
        el("div", { class: "xhs-pe-foot" }, footLeft, footRight),
      ], { className: "xhs-prompt-editor-modal", flush: true });

      void loadSlideIntoModal(startIdx, seed?.initialText ?? null).then(() => {
        setTimeout(() => { ta.focus({ preventScroll: true }); }, 20);
      });
    };

    const cloneSlideSnapshot = (sl) => sl ? ({
      ...sl,
      characterIds: Array.isArray(sl.characterIds) ? [...sl.characterIds] : undefined,
      characterLooks: sl.characterLooks && typeof sl.characterLooks === "object" ? { ...sl.characterLooks } : undefined,
      propIds: Array.isArray(sl.propIds) ? [...sl.propIds] : undefined,
    }) : null;

    const clearTopicSlideSnapshots = (topicId) => {
      for (const k of promptDrafts.keys()) {
        if (k.startsWith(`${topicId}:`)) promptDrafts.delete(k);
      }
      for (const k of [...previousSlideSnapshots.keys()]) {
        if (k.startsWith(`${topicId}:`)) previousSlideSnapshots.delete(k);
      }
    };

    const triggerSingleSlideReplan = async (cur, sIdx, { instruction = "", keepLayout = false, autoGenerate = false } = {}) => {
      if (getBatch().status === "running") {
        toast("批量任务正在运行中，请先点击顶部「⏸ 暂停批跑」后再重规划单镜");
        return;
      }
      if (dirtyTopicIds.size > 0) {
        const ok = await persistEdits({ silent: true });
        if (!ok) return;
      }
      const liveTopic = workingItems.find((x) => x.id === cur.id) || cur;
      const prevSnap = cloneSlideSnapshot(liveTopic.planSlides?.[sIdx]);
      const key = `${cur.id}:${sIdx}`;
      if (generatingSlideKeys.has(key) || planningSlideKeys.has(key)) return;
      planningSlideKeys.add(key);
      paintActiveTopic();
      try {
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(cur.id)}/slides/${sIdx}/plan`,
          {
            instruction: String(instruction || "").trim(),
            keepLayout: Boolean(keepLayout),
            keepRole: true,
          }
        );
        if (prevSnap) {
          promptDrafts.delete(key);
          previousSlideSnapshots.set(key, prevSnap);
        }
        if (res?.batch) {
          const merged = { ...detail, batch: res.batch, stats: res.stats || detail.stats };
          batchDetails.set(batchId, merged);
          syncWorkingItemsFromDetail(merged);
        }
        planningSlideKeys.delete(key);
        paintAll();
        if (autoGenerate) {
          const freshCur = workingItems.find((x) => x.id === cur.id);
          if (freshCur) {
            await triggerSingleSlideGenerate(freshCur, sIdx);
            return;
          }
        }
        toast(`✨ P${sIdx + 1} 分镜已重新规划（不满意可点卡片底部「↩ 撤回」）`);
      } catch (e) {
        planningSlideKeys.delete(key);
        toast(e.message || `重新规划 P${sIdx + 1} 分镜失败`);
        paintActiveTopic();
      }
    };

    const openSingleSlideReplanModal = (cur, sl, sIdx) => {
      if (getBatch().status === "running") {
        toast("批量任务正在运行中，请先点击顶部「⏸ 暂停批跑」后再重规划单镜");
        return;
      }
      const b = getBatch();
      const slides = cur.planSlides || [];
      const total = slides.length;
      const isCover = isCoverSlide(sl, sIdx);
      const isLast = total >= 3 && (sIdx === total - 1 || sl?.role === "summary");
      const prevSl = sIdx > 0 ? slides[sIdx - 1] : null;
      const nextSl = sIdx + 1 < total ? slides[sIdx + 1] : null;
      const slideEffLayout = String(sl?.layout || b.visualConfig?.layout || "").trim();

      const fromScript = isNovelPromo() && hasScriptText(cur);
      const presets = fromScript
        ? ["▣ 单幅漫画", "◫ 双格漫画", "▦ 四格漫画", "◩ 对角切割"]
        : isNovelPromo()
        ? [
            ...(isCover ? ["🔥 强化首屏反差悬念与冲突钩子，主标题更抓人"] : []),
            "🎬 改为纯故事画面与人物动作推进，彻底去掉知识讲解/说教总结味",
            "⚡ 聚焦关键动作瞬间与物证细节特写，拉高戏剧张力",
            "💬 突出人物神态对手戏与精炼短台词，避免重复啰嗦",
            "🌫️ 改为情绪留白与主角内心独白卡，放慢叙事呼吸感",
            ...(isLast ? ["🪝 停在反转最高点戛然而止，强化断章追更钩子"] : []),
          ]
        : [
            ...(isCover ? ["🔥 换更有点击欲、痛点更具体的爆款封面主标题"] : []),
            "🎯 换一个更贴近日常真实场景的切入角度",
            "📋 提炼成更精炼好读、信息密度更高的干货要点",
            "💡 增加反常识对比或具体实操避坑细节",
          ];

      const dirTa = el("textarea", {
        class: "textarea",
        rows: "3",
        placeholder: fromScript
          ? "选填，例如用双格漫画，沿用本章角色造型"
          : isNovelPromo()
          ? "可选：输入你对这一镜的修改想法（例如：不要讲背景设定，改成我在悬崖半空手滑抓紧竹竿、崖顶舞岩冷笑往下看的四格分镜）… 留空则由 AI 结合前后镜自动换新切法"
          : "可选：输入你对这一页的修改方向（例如：改成新手最容易踩的 3 个水温误区对比）… 留空则结合上下文自动换新切法",
      });

      const chipRow = el("div", { class: "xhs-replan-chips" },
        ...presets.map((txt) => {
          const cleanTxt = txt.replace(/^[^\s]+\s*/, "");
          return el("button", {
            type: "button",
            class: "xhs-replan-chip",
            onClick: () => {
              const curVal = dirTa.value.trim();
              dirTa.value = curVal ? `${curVal}；${cleanTxt}` : cleanTxt;
              dirTa.focus();
            },
          }, txt);
        })
      );

      let keepLayoutChk = null;
      if (slideEffLayout) {
        keepLayoutChk = el("input", { type: "checkbox" });
      }

      const snippet = (text, max = 56) => {
        const clean = String(text || "").replace(/\s+/g, " ").trim();
        if (!clean) return "（空）";
        return clean.length > max ? clean.slice(0, max) + "…" : clean;
      };

      const ctxBox = el("div", { class: "xhs-replan-ctx" },
        prevSl
          ? el("div", { class: "xhs-replan-ctx-row is-neighbor" },
              el("span", { class: "xhs-replan-ctx-tag mono" }, `上一镜 P${sIdx}`),
              el("span", { class: "muted" }, snippet(prevSl.theme))
            )
          : null,
        el("div", { class: "xhs-replan-ctx-row is-target" },
          el("span", { class: "xhs-replan-ctx-tag mono is-target" }, `当前 P${sIdx + 1}`),
          el("span", null, snippet(sl?.theme, 72))
        ),
        nextSl
          ? el("div", { class: "xhs-replan-ctx-row is-neighbor" },
              el("span", { class: "xhs-replan-ctx-tag mono" }, `下一镜 P${sIdx + 2}`),
              el("span", { class: "muted" }, snippet(nextSl.theme))
            )
          : null
      );

      const submit = (autoGen) => {
        const instruction = dirTa.value.trim();
        const keepLayout = Boolean(keepLayoutChk?.checked);
        closeModal();
        void triggerSingleSlideReplan(cur, sIdx, { instruction, keepLayout, autoGenerate: autoGen });
      };

      dirTa.addEventListener("keydown", (ev) => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if ((ev.ctrlKey || ev.metaKey) && ev.key === "Enter") {
          ev.preventDefault();
          submit(false);
        }
      });

      const body = el("div", { class: "col", style: { gap: "12px" } },
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.55" } },
          fromScript ? "保留本镜的旁白、对白和音效词。AI 只调整图型和资产关联，画面由生图模型决定。" : `AI 将读取前后分镜脉络与${isNovelPromo() ? "当前章节设定圣经" : "本篇选题定位"}，只重新规划 P${sIdx + 1} 这一页，其余 ${Math.max(0, total - 1)} 页及已生成的图片完全保持不变。`
        ),
        ctxBox,
        el("div", { class: "pc-xhs-field" },
          el("span", null, "快捷微调方向（点击可叠加填入）"),
          chipRow
        ),
        el("label", { class: "pc-xhs-field" },
          el("span", null, "导演指令 / 重规划想法（可留空，Ctrl/Cmd+Enter 立即重规划）"),
          dirTa
        ),
        keepLayoutChk
          ? el("label", { class: "row", style: { gap: "7px", alignItems: "center", fontSize: "12.5px", cursor: "pointer", userSelect: "none" } },
              keepLayoutChk,
              el("span", null, `锁定当前图型版式（${slideEffLayout}），不让 AI 更换版式`)
            )
          : null
      );

      showModal(`✨ 单独重新规划 P${sIdx + 1} 分镜`, body, [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn",
          title: "重新规划此页分镜后，自动立即提交单张出图",
          onClick: () => submit(true),
        }, "⚡ 重规划并直接出图"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => submit(false),
        }, "✨ 仅重规划此镜"),
      ]);
      setTimeout(() => dirTa.focus(), 30);
    };

    const triggerSingleSlideGenerate = async (cur, sIdx) => {
      cur = workingItems.find(it => it.id === cur.id);
      if (saving || !cur?.planSlides[sIdx]) return;
      const image = resolveSlideImageFromDetail(cur, cur.planSlides[sIdx], sIdx, getRuns(), getImagesMap());
      if (image?.status === "queued" || image?.status === "running") return;
      if (getBatch().status === "running") {
        toast("批量任务正在运行中，请先点击顶部「⏸ 暂停批跑」后再单张出图");
        return;
      }
      const sl = cur.planSlides[sIdx];
      if (!slideUnifiedThemeText(sl)) {
        toast(`请先填写 P${sIdx + 1} 的本页主题`);
        return;
      }
      const b = getBatch();
      if (preflightGeneratePermissions({
        model: b.visualConfig?.modelRef || "",
        modelRef: b.visualConfig?.modelRef || "",
        items: buildTopicPermissionCheckItems(b, cur, sIdx),
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        stacked: true,
        imageCount: 1,
        actionLabel: `解锁并生成 P${sIdx + 1}`,
        onUnlocked: () => {
          renderWorkspace();
          void triggerSingleSlideGenerate(cur, sIdx);
        },
      })) {
        return;
      }
      const key = `${cur.id}:${sIdx}`;
      if (generatingSlideKeys.has(key) || planningSlideKeys.has(key)) return;
      generatingSlideKeys.add(key);
      paintActiveTopic();
      try {
        if (dirtyTopicIds.size && !await persistEdits({ silent: true })) return;
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(cur.id)}/slides/${sIdx}/generate`,
          {}
        );
        if (res?.batch) {
          const nextRuns = { ...getRuns(), ...(res.run?.id ? { [res.run.id]: res.run } : {}) };
          const nextImages = { ...getImagesMap(), ...(res.image?.id ? { [res.image.id]: res.image } : {}) };
          const merged = {
            ...detail,
            batch: res.batch,
            stats: res.stats || detail.stats,
            runs: nextRuns,
            images: nextImages,
          };
          batchDetails.set(batchId, merged);
          syncWorkingItemsFromDetail(merged);
        }
        toast(`已提交 P${sIdx + 1} 单张出图`);
      } catch (e) {
        if (!maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          resolution: b.visualConfig?.resolution || "1k",
          actionLabel: `解锁并生成 P${sIdx + 1}`,
          onRetry: () => { void triggerSingleSlideGenerate(cur, sIdx); },
        })) {
          toast(e.message || "提交单张出图失败");
        }
      } finally {
        generatingSlideKeys.delete(key);
        if (!closed) {
          paintAll();
          scheduleStudioPoll();
        }
      }
    };

    const triggerSingleTopicPlan = async (cur) => {
      if (getBatch().status === "running") {
        toast("请先暂停当前批跑任务");
        return;
      }
      planningTopicIds.add(cur.id);
      paintActiveTopic();
      paintRail();
      try {
        const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(cur.id)}/plan`, {});
        if (res?.batch) {
          const merged = { ...detail, batch: res.batch, stats: res.stats || detail.stats };
          batchDetails.set(batchId, merged);
          syncWorkingItemsFromDetail(merged);
        }
        toast(`第 ${(cur.index ?? 0) + 1} 篇分镜规划完成`);
        paintAll();
      } catch (e) {
        toast(e.message || "规划本篇分镜失败");
      } finally {
        planningTopicIds.delete(cur.id);
        paintActiveTopic();
        paintRail();
      }
    };

    const triggerSingleTopicRun = async (cur, { redraw = false } = {}) => {
      const b = getBatch();
      if (b.status === "running") {
        toast("批量任务正在运行中，请先暂停后再执行单篇出图");
        return;
      }
      if (preflightGeneratePermissions({
        model: b.visualConfig?.modelRef || "",
        modelRef: b.visualConfig?.modelRef || "",
        items: buildTopicPermissionCheckItems(b, cur),
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        stacked: true,
        imageCount: Math.max(1, Number(cur.imageCount || cur.planSlides?.length || 1)),
        actionLabel: `解锁并出图第 ${(cur.index ?? 0) + 1} 篇`,
        onUnlocked: () => {
          renderWorkspace();
          void triggerSingleTopicRun(cur, { redraw });
        },
      })) {
        return;
      }
      if (dirtyTopicIds.size > 0) {
        const ok = await persistEdits({ silent: true });
        if (!ok) return;
      }
      try {
        const res = await api(
          "POST",
          `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(cur.id)}/run`,
          { redraw }
        );
        if (res?.batch) {
          const merged = { ...detail, batch: res.batch, stats: res.stats || detail.stats };
          batchDetails.set(batchId, merged);
          syncWorkingItemsFromDetail(merged);
        }
        toast(redraw ? `已开始重出第 ${(cur.index ?? 0) + 1} 篇全部图片` : `已开始出图第 ${(cur.index ?? 0) + 1} 篇（已完成单张自动跳过）`);
        paintAll();
        scheduleStudioPoll();
      } catch (e) {
        if (!maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          resolution: b.visualConfig?.resolution || "1k",
          actionLabel: `解锁并出图第 ${(cur.index ?? 0) + 1} 篇`,
          onRetry: () => { void triggerSingleTopicRun(cur, { redraw }); },
        })) {
          toast(e.message || "启动单篇出图失败");
        }
      }
    };

    const triggerBatchRunAll = async () => {
      const b = getBatch();
      if (b.status === "running") return;
      if (dirtyTopicIds.size > 0) {
        const ok = await persistEdits({ silent: true });
        if (!ok) return;
      }
      const rNode = getRunnerNode();
      // When user explicitly clicks "批量出图" from per-topic pause, switch gate to auto
      // so all remaining topics run through without stopping again unexpectedly.
      if (b.gateMode === "plan_each") {
        try {
          if (rNode) {
            rNode.gateMode = "auto";
            recordEdit(false);
          }
          await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, { gateMode: "auto" });
        } catch (e) {
          toast(e.message || "切换批量直出失败");
          return;
        }
      }
      await resumeBatch(batchId, rNode);
      await refreshFromServer({ forcePaint: true });
      scheduleStudioPoll();
    };

    const hasAnyActiveWork = () => {
      if (getBatch().status === "running") return true;
      if (generatingSlideKeys.size > 0) return true;
      const runs = getRuns();
      const imagesMap = getImagesMap();
      for (const it of workingItems) {
        const imgs = resolveTopicImagesFromDetail(it, runs, imagesMap);
        if (imgs.some((im) => im && (im.status === "queued" || im.status === "running"))) return true;
      }
      return false;
    };

    const scheduleStudioPoll = () => {
      clearTimeout(pollTimer);
      if (closed) return;
      if (!hasAnyActiveWork()) return;
      pollTimer = setTimeout(async () => {
        if (closed) return;
        await refreshFromServer({ forcePaint: false });
        scheduleStudioPoll();
      }, 1500);
    };

    const refreshFromServer = async ({ forcePaint = false } = {}) => {
      if (closed) return;
      const requestedDetail = detail;
      const fresh = await refreshBatchDetail(batchId, true);
      // A command or newer refresh may have installed a newer image meanwhile.
      if (closed || !fresh?.batch || requestedDetail !== detail) return;
      syncWorkingItemsFromDetail(fresh);

      const typingInStudio = overlay.contains(document.activeElement)
        && (document.activeElement?.tagName === "TEXTAREA" || document.activeElement?.tagName === "INPUT");
      paintHeader();
      paintRail();
      if (forcePaint || !typingInStudio) {
        paintActiveTopic();
      } else {
        // Update only image preview slots & badges in place while user is typing.
        refreshActiveSlidePreviewsInPlace();
      }
      scheduleStudioPoll();
    };

    const paintHeader = () => {
      updateProgress();
      clear(headerEl);
      const b = getBatch();
      const stats = getStats();
      const statusMeta = BATCH_STATUS_META[b.status] || BATCH_STATUS_META.idle;
      const isRunning = b.status === "running";
      const remainingTopics = workingItems.filter((it) => it.enabled !== false && it.status !== "done" && it.status !== "skipped").length;
      const batchPauseAfterPlan = isPlanPauseGate(b.gateMode);
      const hasDirty = dirtyTopicIds.size > 0;

      const rNodeForHeader = getRunnerNode();
      const headerBookState = inspectNovelAutopilotBookState(rNodeForHeader);
      const canAutopilotHere = remainingTopics > 0 || headerBookState.hasMoreBook;
      const apTargetCnt = clampInt(rNodeForHeader?.autopilotCount || b.runQuotaTarget || 10, 1, 50, 10);
      const quotaActive = Number(b.runQuotaRemaining || 0) > 0;
      const quotaTotal = Number(b.runQuotaTarget || 0) || (Number(b.runQuotaCompleted || 0) + Number(b.runQuotaRemaining || 0));

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => close(),
        }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title", title: b.title || "小红书批量审稿台" }, b.title || "小红书批量审稿台"),
        el("span", { class: "badge " + statusMeta.cls }, statusMeta.label),
        quotaActive
          ? el("span", { class: "badge badge-accent mono" }, `🚀 连跑 ${b.runQuotaCompleted || 0}/${quotaTotal} 篇`)
          : null,
        el("span", { class: "muted mono xhs-studio-stat-pill" }, `篇目 ${stats.done + stats.partial}/${stats.enabled} · 配图 ${stats.doneImages}/${stats.totalImages}`),
        b.autopilotStage
          ? el("span", { class: "muted", style: { fontSize: "11.5px", color: "var(--accent)" } }, b.autopilotStage)
          : null
      );

      const gateToggle = el("div", { class: "xhs-studio-gate-seg", title: "随时切换分镜后暂停审稿或不停直出" },
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (batchPauseAfterPlan ? " is-active" : ""),
          onClick: async () => {
            if (!batchPauseAfterPlan) {
              await withProgress("gate", "正在保存审稿设置", async () => {
                await updateBatchGateMode(batchId, "plan_first", getRunnerNode());
                await refreshFromServer({ forcePaint: false });
              });
            }
          },
        }, "⏸ 分镜后暂停审"),
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (!batchPauseAfterPlan ? " is-active" : ""),
          onClick: async () => {
            if (batchPauseAfterPlan) {
              await withProgress("gate", "正在保存审稿设置", async () => {
                await updateBatchGateMode(batchId, "auto", getRunnerNode());
                await refreshFromServer({ forcePaint: false });
              });
            }
          },
        }, "▶ 不停直出")
      );

      const chapterBible = rNodeForHeader?.type === "novel_director"
        ? upstreamNodesOf(rNodeForHeader.id, "novel_bible")[0] : null;
      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        gateToggle,
        isNovelPromo() ? el("button", {
          type: "button", class: "btn btn-sm",
          disabled: isRunning || saving,
          onClick: () => {
            if (hasAnyActiveWork() || planningSlideKeys.size || planningTopicIds.size || pendingActions.size) {
              return toast("请等当前任务结束后再重新规划");
            }
            const liveBatch = {
              ...getBatch(),
              items: workingItems.map((wit) => {
                const baseIt = (getBatch().items || []).find((x) => x.id === wit.id) || wit;
                return { ...baseIt, planSlides: wit.planSlides, imageCount: wit.planSlides?.length || wit.imageCount };
              }),
            };
            openReplanAll(liveBatch, getRunnerNode(), res => {
              dirtyTopicIds.clear();
              slideEditsDirty = false;
              promptDrafts.clear();
              previousSlideSnapshots.clear();
              lastSlideImages.clear();
              syncWorkingItemsFromDetail(res);
              if (!workingItems.some(it => it.id === activeTopicId && it.enabled !== false)) {
                activeTopicId = workingItems.find(it => it.enabled !== false)?.id;
              }
              paintAll();
            }, dirtyTopicIds.size > 0);
          },
        }, "↻ 重新规划全部分镜") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (hasDirty ? " is-dirty-btn" : ""),
          disabled: saving || isRunning,
          title: "保存全部分镜主题修改 (Ctrl/Cmd+S)",
          onClick: () => { void persistEdits({ silent: false }); },
        }, saving ? "保存中…" : (hasDirty ? `💾 保存修改 (${dirtyTopicIds.size}) ●` : "💾 保存修改")),
        isRunning
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => withProgress("pause", "正在暂停批跑", async () => {
                await pauseBatch(batchId);
                await refreshFromServer({ forcePaint: true });
              }),
            }, "⏸ 暂停批跑")
          : (remainingTopics > 0
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  disabled: saving,
                  title: "保存修改后，批量跑完本批剩余全部选题",
                  onClick: () => withProgress("run", "正在启动批量出图", triggerBatchRunAll),
                }, `🚀 批量出图（${remainingTopics} 篇）`)
              : null),
        !isRunning && canAutopilotHere && rNodeForHeader
          ? el("button", {
              type: "button",
              class: "btn btn-sm" + (remainingTopics === 0 ? " btn-primary" : ""),
              disabled: saving,
              title: "按前两篇调好的当前参数连续自动制作 N 篇（小说全本支持自动往后切段续做），跑满立即自动暂停",
              onClick: () => openAutopilotModal(rNodeForHeader, {
                beforeStart: async () => (dirtyTopicIds.size > 0 ? persistEdits({ silent: true }) : true),
                onStarted: async () => {
                  await refreshFromServer({ forcePaint: true });
                  scheduleStudioPoll();
                },
              }),
            }, `🚀 连做 ${apTargetCnt} 篇`)
          : null,
        (stats.done + stats.partial > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => withProgress("export", "正在打包作品", () => exportAllBatchPosts(batchId)),
            }, "📦 导出全部")
          : null
      );

      appendNodes(headerEl, leftGroup, rightGroup);
    };

    const paintRail = () => {
      const enabledItems = workingItems.filter((it) => it.enabled !== false);
      const reviewCnt = enabledItems.filter((it) => it.status === "plan_ready" || it.status === "pending").length;
      const doneCnt = enabledItems.filter((it) => it.status === "done").length;
      const issueCnt = enabledItems.filter((it) => ["failed", "partial", "copy_failed"].includes(it.status)).length;

      clear(railFilterBar);
      [
        ["all", `全部 ${enabledItems.length}`],
        ["review", `待审 ${reviewCnt}`],
        ["done", `已完成 ${doneCnt}`],
        ...(issueCnt > 0 ? [["issue", `异常 ${issueCnt}`]] : []),
      ].forEach(([fid, label]) => {
        railFilterBar.appendChild(el("button", {
          type: "button",
          class: "pc-xhs-filter-pill" + (topicFilter === fid ? " is-active" : ""),
          onClick: () => {
            topicFilter = fid;
            paintRail();
          },
        }, label));
      });

      const railTop = railListEl.scrollTop;
      clear(railListEl);
      const q = topicSearch.trim().toLowerCase();
      const runs = getRuns();
      const imagesMap = getImagesMap();
      const filtered = enabledItems.filter((it) => {
        if (topicFilter === "review" && !["plan_ready", "pending", "planning"].includes(it.status)) return false;
        if (topicFilter === "done" && it.status !== "done") return false;
        if (topicFilter === "issue" && !["failed", "partial", "copy_failed"].includes(it.status)) return false;
        if (q) {
          const hay = `${it.topic || ""} ${it.resolvedStyle || ""} ${it.styleOverride || ""}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      });

      if (!filtered.length) {
        railListEl.appendChild(el("div", { class: "muted", style: { padding: "20px 10px", textAlign: "center", fontSize: "12px" } }, "暂无匹配篇目"));
        return;
      }

      filtered.forEach((it) => {
        const isActive = it.id === activeTopicId;
        const isDirty = dirtyTopicIds.has(it.id);
        const tm = planningTopicIds.has(it.id)
          ? { label: "规划分镜中…", cls: "badge-accent" }
          : (TOPIC_STATUS_META[it.status] || { label: it.status, cls: "" });
        const imgs = resolveTopicImagesFromDetail(it, runs, imagesMap);
        const doneImgs = imgs.filter((im) => im && im.status === "done" && (im.thumb || im.path));
        const coverIm = doneImgs[0] || null;
        const styleCode = it.styleOverride || it.resolvedStyle || "";

        const thumb = coverIm
          ? el("img", { class: "xhs-studio-rail-thumb", src: localImg(coverIm.thumb || coverIm.path, 140, imgCacheKey(coverIm)), alt: "", loading: "lazy" })
          : el("div", { class: "xhs-studio-rail-thumb is-ph" }, `${(it.index ?? 0) + 1}`);

        railListEl.appendChild(el("button", {
          type: "button",
          class: "xhs-studio-rail-item" + (isActive ? " is-active" : ""),
          onClick: () => {
            if (activeTopicId === it.id) return;
            activeTopicId = it.id;
            paintRail();
            paintActiveTopic();
          },
        },
          thumb,
          el("div", { class: "xhs-studio-rail-info" },
            el("div", { class: "xhs-studio-rail-title" },
              el("span", { class: "mono muted", style: { marginRight: "4px" } }, `#${(it.index ?? 0) + 1}`),
              it.topic || "未命名选题",
              isDirty ? el("span", { class: "pc-xhs-dirty-dot", title: "有未保存修改" }, " ●") : null
            ),
            el("div", { class: "xhs-studio-rail-meta" },
              el("span", { class: "badge " + tm.cls, style: { fontSize: "10px", padding: "0 5px" } }, tm.label),
              el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, `${doneImgs.length}/${it.planSlides.length || it.imageCount}图`),
              styleCode ? el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, resourceDisplayCode(findStyleObj(styleCode)) || styleCode) : null
            )
          )
        ));
      });
      railListEl.scrollTop = railTop;
    };

    railSearchIn.addEventListener("input", () => {
      topicSearch = railSearchIn.value;
      paintRail();
    });

    const buildSlidePreviewContent = (cur, sl, sIdx) => {
      const runs = getRuns();
      const imagesMap = getImagesMap();
      const im = resolveSlideImageFromDetail(cur, sl, sIdx, runs, imagesMap);
      const key = `${cur.id}:${sIdx}`;
      const isGen = generatingSlideKeys.has(key) || (im && (im.status === "queued" || im.status === "running"));

      const isPlanning = planningSlideKeys.has(key);
      if (im?.status === "done" && (im.thumb || im.path)) lastSlideImages.set(key, im);
      if (isGen || isPlanning) {
        const previous = lastSlideImages.get(key);
        const label = isPlanning ? "正在重新规划分镜" : im?.status === "queued" ? "排队等待绘制"
          : previous ? "正在重新绘制" : "正在绘制画面";
        return el("div", { class: "xhs-studio-card-preview is-loading" + (lastSlideImages.has(key) ? "" : " is-inline") },
          previous ? el("img", { class: "review-ink-draft", src: localImg(previous.thumb || previous.path, 480, imgCacheKey(previous)), alt: "" }) : null,
          reviewInkProgress(label)
        );
      }
      if (im?.status === "failed" || im?.status === "canceled") lastSlideImages.set(key, null);
      else if (!im?.thumb && !im?.path) lastSlideImages.delete(key);
      if (im && im.status === "done" && (im.thumb || im.path)) {
        const allDone = resolveTopicImagesFromDetail(cur, runs, imagesMap)
          .map((x, k) => ({ im: x, idx: k }))
          .filter((x) => x.im && x.im.status === "done" && (x.im.path || x.im.thumb));
        const startPos = Math.max(0, allDone.findIndex((x) => x.idx === sIdx));
        return el("div", {
          class: "xhs-studio-card-preview has-image",
          title: "点击放大查看高清原图",
          onClick: () => openMediaLightbox({
            items: allDone.map((x) => ({
              path: x.im.path || x.im.thumb,
              thumb: x.im.thumb || x.im.path,
              title: `${cur.topic} · P${x.idx + 1}${isCoverSlide(cur.planSlides[x.idx], x.idx) ? "（小红书封面图）" : ""}`,
              width: x.im.width || 0,
              height: x.im.height || 0,
              imageId: x.im.id || "",
              runId: x.im.runId || cur.runId || "",
              raw: x.im,
            })),
            index: startPos,
            title: cur.topic,
          }),
        },
          el("img", { src: localImg(im.thumb || im.path, 480, imgCacheKey(im)), alt: `P${sIdx + 1}`, loading: "lazy" }),
          el("span", { class: "xhs-studio-preview-badge" }, "✓ 已出图 · 点击放大")
        );
      }
      if (im && (im.status === "failed" || im.status === "canceled")) {
        return el("div", { class: "xhs-studio-card-preview is-failed" },
          el("span", { style: { fontWeight: "600" } }, im.status === "canceled" ? "已取消绘制" : "✕ 生成失败"),
          im.error ? el("span", { class: "muted", style: { fontSize: "11px" } }, im.error) : null
        );
      }
      return null;
    };

    const refreshActiveSlidePreviewsInPlace = () => {
      const cur = workingItems.find((it) => it.id === activeTopicId);
      if (!cur) return;
      mainGridEl.querySelectorAll("[data-studio-slide-preview]").forEach((host) => {
        const sIdx = Number(host.dataset.studioSlidePreview);
        const sl = cur.planSlides[sIdx];
        if (!sl) return;
        const preview = buildSlidePreviewContent(cur, sl, sIdx);
        host.replaceChildren(...(preview ? [preview] : []));
        const card = host.closest(".xhs-studio-slide-card");
        const busy = Boolean(preview?.classList.contains("is-loading"));
        const gen = card.querySelector("[data-generate-slide]");
        const replan = card.querySelector(".xhs-studio-replan-btn");
        gen.disabled = replan.disabled = busy || getBatch().status === "running" || saving;
        gen.textContent = busy && !planningSlideKeys.has(`${cur.id}:${sIdx}`) ? "绘制中…"
          : preview?.classList.contains("has-image") ? "↻ 重出这张" : "🎨 单张出图";
      });
    };

    let paintedTopicId = "";
    const paintActiveTopic = () => {
      // Read the live position immediately before each repaint (including SSE),
      // never the position at click time: the user may have moved on already.
      const sameTopic = paintedTopicId === activeTopicId;
      const top = sameTopic ? mainScrollEl.scrollTop : 0;
      const editors = sameTopic ? [...mainGridEl.querySelectorAll(".xhs-studio-theme-ta")]
        .map(ta => ({
          top: ta.scrollTop, value: ta.value, height: ta.style.height,
          selection: ta === document.activeElement ? [ta.selectionStart, ta.selectionEnd] : null,
        })) : [];
      const layoutChanged = mainGridEl.dataset.layout !== studioLayout;
      mainGridEl.dataset.layout = studioLayout;
      clear(mainHeadEl);
      clear(mainGridEl);
      clear(mainFootEl);

      const cur = workingItems.find((it) => it.id === activeTopicId) || workingItems.find((it) => it.enabled !== false) || workingItems[0];
      if (!cur) return;
      paintedTopicId = activeTopicId = cur.id;

      const b = getBatch();
      const isRunning = b.status === "running";
      const isPlanningThis = planningTopicIds.has(cur.id) || cur.status === "planning";
      const runs = getRuns();
      const imagesMap = getImagesMap();
      const posts = getPosts();
      const postObj = cur.postId ? posts[cur.postId] : null;
      const slides = cur.planSlides;
      const imgs = resolveTopicImagesFromDetail(cur, runs, imagesMap);
      const doneImgs = imgs.filter((im) => im && im.status === "done" && (im.thumb || im.path));
      const { hasIP } = getIPConfig();
      const ipCount = hasIP ? slides.filter((sl, k) => slideUsesIp(sl, k, slides.length)).length : 0;
      const styleCode = cur.styleOverride || cur.resolvedStyle || b.visualConfig?.style1 || "";
      const layoutCode = b.visualConfig?.layout || b.persona?.defaultLayout || "";
      const layoutObj = findLayoutObj(layoutCode);
      const ratio = b.visualConfig?.ratio || b.persona?.defaultRatio || "3:4";
      const calcTotalChars = () => slides.reduce((sum, sl) => sum + [...String(sl.theme || "")].length, 0);
      const totalCharsEl = el("span", { class: "muted mono", style: { fontSize: "12px" } }, `${slides.length} 页分镜 · 已出 ${doneImgs.length}/${slides.length} 图 · 共 ${calcTotalChars()} 字`);

      const styleChip = isNovelPromo() ? null : renderStyleChip(styleCode || "未指定", {
        size: "xs",
        reason: cur.styleOverride ? "本篇指定" : (cur.styleReason || "点击可为本篇换画风"),
        onClick: isRunning ? null : () => {
          openResourceDialog({
            title: `为第 ${(cur.index ?? 0) + 1} 篇选择画风`,
            items: catalog.styles || [],
            selected: styleCode,
            onPick: (id) => {
              cur.styleOverride = id;
              cur.resolvedStyle = id;
              cur.styleReason = "审稿台指定画风";
              markTopicDirty(cur.id);
              paintActiveTopic();
            },
          });
        },
      });

      const layoutToggle = el("div", { class: "xhs-studio-layout-seg", role: "group", "aria-label": "分镜排版视图" },
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "grid" ? " is-active" : ""),
          title: "多列网格同屏俯瞰整篇分镜",
          onClick: () => {
            studioLayout = "grid";
            paintActiveTopic();
          },
        }, "⊞ 并排同屏审"),
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "list" ? " is-active" : ""),
          title: "单列宽栏适合精修长内容",
          onClick: () => {
            studioLayout = "list";
            paintActiveTopic();
          },
        }, "☰ 宽栏长文审")
      );

      // ==================== Phase 2 Director Slide Ops (#835) ====================
      const openInsertSlideModal = (topicItem, afterIndex) => {
        if (!topicItem || getBatch().status === "running") return;
        if ((topicItem.planSlides || []).length >= 20) return toast("单篇最多支持 20 镜");
        let mode = "ai";
        let busy = false;
        const posText = afterIndex < 0 ? "第 1 镜之前" : `P${afterIndex + 1} 之后`;
        const instrTa = el("textarea", {
          class: "textarea",
          rows: "3",
          placeholder: "选填：告诉 AI 这镜要补什么过渡画面（如：插入 1 镜韩立低头凝视小绿瓶的手部特写）；空白模式将直接作为新镜主题",
        });
        const modeRow = el("div", { class: "row", style: { gap: "6px" } });
        const paintModes = () => {
          clear(modeRow);
          [
            ["ai", "✨ AI 按上下文智能补镜"],
            ["blank", "📝 新建空白镜手写"],
          ].forEach(([m, lbl]) => {
            modeRow.appendChild(el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (mode === m ? " is-active" : ""),
              onClick: () => { mode = m; paintModes(); },
            }, lbl));
          });
        };
        paintModes();
        const errEl = el("div", { class: "replan-all-error" });
        const bodyEl = el("div", { class: "col", style: { gap: "10px" } },
          el("div", { class: "muted", style: { fontSize: "12.5px" } }, `将在 ${posText} 插入 1 镜，总镜数变为 ${(topicItem.planSlides || []).length + 1} 镜。`),
          modeRow,
          el("label", { class: "col", style: { gap: "4px" } },
            el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "插入画面说明（选填）"),
            instrTa
          ),
          errEl
        );
        const cancelBtn = el("button", { type: "button", class: "btn" }, "取消");
        const okBtn = el("button", { type: "button", class: "btn btn-primary" }, "确认插入");
        const dlg = showStackedModal(`＋ 在 ${posText} 插入分镜`, bodyEl, [cancelBtn, okBtn], { className: "modal-replan-all" });
        cancelBtn.onclick = () => { if (!busy) dlg._closeSelf(); };
        okBtn.onclick = async () => {
          if (busy) return;
          busy = true;
          okBtn.disabled = cancelBtn.disabled = true;
          okBtn.textContent = mode === "ai" ? "✨ AI 正在补镜…" : "正在插入…";
          errEl.textContent = "";
          try {
            if (dirtyTopicIds.size > 0) await persistEdits({ silent: true });
            const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(topicItem.id)}/slides/insert`, {
              afterIndex,
              mode,
              instruction: instrTa.value.trim(),
            });
            if (res?.batch) {
              batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
              syncWorkingItemsFromDetail(res);
            }
            dlg._closeSelf();
            paintAll();
            inkFeedback("已插入分镜");
          } catch (e) {
            busy = false;
            okBtn.disabled = cancelBtn.disabled = false;
            okBtn.textContent = "确认插入";
            errEl.textContent = e?.message || "插入分镜失败";
          }
        };
      };

      const openSplitSlideModal = (topicItem, slideIdx) => {
        const targetSlide = topicItem?.planSlides?.[slideIdx];
        if (!targetSlide || getBatch().status === "running") return;
        if (targetSlide.locked) return toast("该镜已锁定，请先解锁后再拆分");
        if ((topicItem.planSlides || []).length >= 20) return toast("单篇最多支持 20 镜");
        let busy = false;
        const instrIn = el("input", {
          type: "text",
          class: "input",
          placeholder: "选填：例如「前半镜写推门动作，后半镜写众人震惊特写」",
        });
        const errEl = el("div", { class: "replan-all-error" });
        const bodyEl = el("div", { class: "col", style: { gap: "10px" } },
          el("div", { class: "muted", style: { fontSize: "12.5px" } }, `将 P${slideIdx + 1} 拆分为前后连贯的 2 镜，自动保留角色与场景资产设定。`),
          el("div", { class: "sb-split-preview" }, String(targetSlide.theme || "").slice(0, 180)),
          el("label", { class: "col", style: { gap: "4px" } },
            el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "拆分侧重点（选填）"),
            instrIn
          ),
          errEl
        );
        const cancelBtn = el("button", { type: "button", class: "btn" }, "取消");
        const okBtn = el("button", { type: "button", class: "btn btn-primary" }, "✂ AI 拆成两镜");
        const dlg = showStackedModal(`✂ 拆分 P${slideIdx + 1} 为两镜`, bodyEl, [cancelBtn, okBtn], { className: "modal-replan-all" });
        cancelBtn.onclick = () => { if (!busy) dlg._closeSelf(); };
        okBtn.onclick = async () => {
          if (busy) return;
          busy = true;
          okBtn.disabled = cancelBtn.disabled = true;
          okBtn.textContent = "✨ 正在拆分…";
          errEl.textContent = "";
          try {
            if (dirtyTopicIds.size > 0) await persistEdits({ silent: true });
            const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(topicItem.id)}/slides/${slideIdx}/split`, {
              instruction: instrIn.value.trim(),
            });
            if (res?.batch) {
              batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
              syncWorkingItemsFromDetail(res);
            }
            dlg._closeSelf();
            paintAll();
            inkFeedback("已拆分为 2 镜");
          } catch (e) {
            busy = false;
            okBtn.disabled = cancelBtn.disabled = false;
            okBtn.textContent = "✂ AI 拆成两镜";
            errEl.textContent = e?.message || "拆分分镜失败";
          }
        };
      };

      const mergeSlideWithNext = (topicItem, slideIdx) => {
        const list = topicItem?.planSlides;
        if (!Array.isArray(list) || slideIdx < 0 || slideIdx >= list.length - 1) return;
        const a = list[slideIdx];
        const bSl = list[slideIdx + 1];
        if (a.locked || bSl.locked) return toast("涉及已锁定分镜，请先解锁后再合并");
        const mergedTheme = [String(a.theme || "").trim(), String(bSl.theme || "").trim()].filter(Boolean).join("\n");
        const uniq = (arr) => [...new Set((arr || []).filter(Boolean))];
        a.theme = mergedTheme;
        a.themeEdited = true;
        a.characterIds = uniq([...(a.characterIds || []), ...(bSl.characterIds || [])]);
        a.propIds = uniq([...(a.propIds || []), ...(bSl.propIds || [])]);
        if (Array.isArray(bSl.onScreenDialogues) && bSl.onScreenDialogues.length) {
          a.onScreenDialogues = [...(a.onScreenDialogues || []), ...bSl.onScreenDialogues];
        }
        list.splice(slideIdx + 1, 1);
        list.forEach((s, i) => { s.index = i; });
        topicItem.imageCount = list.length;
        clearTopicSlideSnapshots(topicItem.id);
        markTopicDirty(topicItem.id);
        paintActiveTopic();
        inkFeedback("已合并分镜");
      };

      const openBatchPromptPatchModal = (topicItem) => {
        const list = topicItem?.planSlides || [];
        if (!list.length || getBatch().status === "running") return;
        let scopeMode = "unlocked"; // unlocked | all | custom
        const pickedIndices = new Set(list.map((sl, i) => (sl.locked ? -1 : i)).filter((i) => i >= 0));
        let busy = false;

        const instrTa = el("textarea", {
          class: "textarea",
          rows: "3",
          placeholder: "例如：把所选镜头的氛围统一改成黄昏逆光雨夜、或把所有对话气泡精简到 12 字以内",
        });
        const patchChips = el("div", { class: "sb-quick-chips row" },
          ...[
            "统一改为黄昏逆光电影光影",
            "精简台词气泡至 12 字以内",
            "强化人物眼神与手部微动作",
            "加强前后镜头画面连贯性",
          ].map((txt) => el("button", {
            type: "button",
            class: "sb-quick-chip",
            onClick: () => {
              const curV = instrTa.value.trim();
              if (!curV.includes(txt)) instrTa.value = curV ? `${curV}；${txt}` : txt;
              instrTa.focus();
            },
          }, `+ ${txt}`))
        );

        const scopeSeg = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
        const customPickerHost = el("div", { class: "sb-patch-slide-picker row" });
        const paintScope = () => {
          clear(scopeSeg);
          const unlockedCnt = list.filter((s) => !s.locked).length;
          [
            ["unlocked", `仅未锁定 (${unlockedCnt} 镜)`],
            ["all", `全部镜头 (${list.length} 镜)`],
            ["custom", "手动勾选镜头"],
          ].forEach(([m, lbl]) => {
            scopeSeg.appendChild(el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (scopeMode === m ? " is-active" : ""),
              onClick: () => {
                scopeMode = m;
                if (m === "unlocked") {
                  pickedIndices.clear();
                  list.forEach((s, i) => { if (!s.locked) pickedIndices.add(i); });
                } else if (m === "all") {
                  list.forEach((_, i) => pickedIndices.add(i));
                }
                paintScope();
              },
            }, lbl));
          });
          clear(customPickerHost);
          customPickerHost.hidden = scopeMode !== "custom";
          if (scopeMode === "custom") {
            list.forEach((sl, i) => {
              customPickerHost.appendChild(el("button", {
                type: "button",
                class: "sb-quick-chip" + (pickedIndices.has(i) ? " is-active" : ""),
                title: sl.locked ? "已锁定镜头" : "",
                onClick: () => {
                  if (pickedIndices.has(i)) pickedIndices.delete(i);
                  else pickedIndices.add(i);
                  paintScope();
                },
              }, `${sl.locked ? "🔒 " : ""}P${i + 1}`));
            });
          }
        };
        paintScope();

        const errEl = el("div", { class: "replan-all-error" });
        const bodyEl = el("div", { class: "col", style: { gap: "10px" } },
          el("div", { class: "muted", style: { fontSize: "12.5px" } }, "只批量精修所选镜头的文案/提示词，不改动总镜数、图型和已生成的图片绑定。"),
          scopeSeg,
          customPickerHost,
          el("label", { class: "col", style: { gap: "4px" } },
            el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "批量微调指令"),
            instrTa
          ),
          patchChips,
          errEl
        );
        const cancelBtn = el("button", { type: "button", class: "btn" }, "取消");
        const okBtn = el("button", { type: "button", class: "btn btn-primary" }, "✨ 开始批量微调");
        const dlg = showStackedModal("✨ 批量微调分镜提示词", bodyEl, [cancelBtn, okBtn], { className: "modal-replan-all" });
        cancelBtn.onclick = () => { if (!busy) dlg._closeSelf(); };
        okBtn.onclick = async () => {
          if (busy) return;
          const instr = instrTa.value.trim();
          if (!instr) { errEl.textContent = "请输入批量微调指令"; return; }
          const targetIdxs = scopeMode === "all"
            ? list.map((_, i) => i)
            : (scopeMode === "unlocked"
                ? list.map((s, i) => (s.locked ? -1 : i)).filter((i) => i >= 0)
                : [...pickedIndices].sort((a, b) => a - b));
          if (!targetIdxs.length) { errEl.textContent = "请至少选择 1 个镜头"; return; }
          busy = true;
          okBtn.disabled = cancelBtn.disabled = true;
          okBtn.textContent = `✨ 正在微调 ${targetIdxs.length} 镜…`;
          errEl.textContent = "";
          try {
            if (dirtyTopicIds.size > 0) await persistEdits({ silent: true });
            const res = await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(topicItem.id)}/slides/batch-patch`, {
              slideIndices: targetIdxs,
              instruction: instr,
              target: "auto",
              skipLocked: scopeMode === "unlocked",
            });
            if (res?.batch) {
              batchDetails.set(batchId, { ...(batchDetails.get(batchId) || {}), ...res });
              syncWorkingItemsFromDetail(res);
            }
            dlg._closeSelf();
            paintAll();
            inkFeedback(`已微调 ${res?.updatedCount || targetIdxs.length} 镜`, { icon: "spark", tone: "seal" });
          } catch (e) {
            busy = false;
            okBtn.disabled = cancelBtn.disabled = false;
            okBtn.textContent = "✨ 开始批量微调";
            errEl.textContent = e?.message || "批量微调失败";
          }
        };
      };

      const lockedCount = slides.filter((sl) => sl?.locked).length;
      const doneIndices = imgs.map((im, i) => (im && im.status === "done" && (im.thumb || im.path) ? i : -1)).filter((i) => i >= 0);
      const unlockedDoneCount = doneIndices.filter((i) => !slides[i]?.locked).length;

      const topicActions = el("div", { class: "row xhs-studio-topic-acts", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
      appendNodes(topicActions,
        layoutToggle,
        !isRunning && slides.length > 0 && unlockedDoneCount > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "锁定全部已出图镜头，后续重新规划时自动保留它们不被覆盖",
          onClick: () => {
            doneIndices.forEach((i) => { if (slides[i]) slides[i].locked = true; });
            markTopicDirty(cur.id);
            paintActiveTopic();
            inkFeedback(`已锁 ${doneIndices.length} 镜`, { icon: "lock", tone: "seal" });
          },
        }, `🔒 锁已出图 (${doneIndices.length})`) : null,
        !isRunning && lockedCount > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          title: "取消本篇全部分镜锁定",
          onClick: () => {
            slides.forEach((sl) => { if (sl) delete sl.locked; });
            markTopicDirty(cur.id);
            paintActiveTopic();
            pulseAnchor(null, "muted");
          },
        }, `🔓 解锁全部 (${lockedCount})`) : null,
        !isRunning && slides.length > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "用一句话批量精修多镜提示词（自动保护已锁定镜头）",
          onClick: () => openBatchPromptPatchModal(cur),
        }, "✨ 批量改提示词") : null,
        !isRunning && slides.length < 20 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "在末尾或指定位置插入 1 镜（支持 AI 智能补镜或空白新建）",
          onClick: () => openInsertSlideModal(cur, slides.length - 1),
        }, "＋ 插入分镜") : null,
        !isRunning && !slides.length ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: isPlanningThis,
          onClick: () => { void triggerSingleTopicPlan(cur); },
        }, isPlanningThis ? "✨ 规划中…" : "✨ 规划本篇分镜") : null,
        !isRunning && slides.length > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: saving,
          title: "只生成当前这一篇的配图、文案与笔记（已单张出图成功的页面自动跳过），跑完即停",
          onClick: () => withProgress("run", "正在启动本篇出图", () => triggerSingleTopicRun(cur)),
        }, doneImgs.length > 0 && doneImgs.length < slides.length ? `▶ 补出本篇剩余 (${slides.length - doneImgs.length} 张)` : "▶ 仅出本篇") : null,
        !isRunning && slides.length > 0 && doneImgs.length > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: saving,
          title: "按当前修改后的分镜主题，重新绘制本篇全部图片",
          onClick: () => withProgress("run", "正在准备重绘本篇", () => triggerSingleTopicRun(cur, { redraw: true })),
        }, "↻ 重出本篇全图") : null
      );

      appendNodes(mainHeadEl,
        el("div", { class: "col", style: { gap: "6px", minWidth: "0", flex: "1" } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("h2", { class: "xhs-studio-topic-heading" }, `${(cur.index ?? 0) + 1}. ${cur.topic}`),
            cur.angle ? el("span", { class: "muted", style: { fontSize: "12px" } }, `· ${cur.angle}`) : null
          ),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            styleChip,
            layoutCode ? el("span", { class: "badge" }, `图型 ${layoutCode}${layoutObj ? " " + resourceName(layoutObj) : ""}`) : null,
            el("span", { class: "badge" }, `比例 ${ratio}`),
            hasIP && slides.length ? el("span", { class: "badge badge-accent" }, `🪪 IP ${ipCount}/${slides.length} 页`) : null,
            totalCharsEl
          )
        ),
        topicActions
      );

      if (cur.error) {
        mainHeadEl.appendChild(el("div", { class: "xhs-studio-error-bar" }, `⚠ ${cur.error}`));
      }

      mainGridEl.className = "xhs-studio-slides " + (studioLayout === "list" ? "is-list" : "is-grid");

      if (!slides.length) {
        mainGridEl.appendChild(el("div", { class: "xhs-studio-empty" },
          isPlanningThis ? reviewInkProgress("正在规划本篇分镜") : el("strong", { style: { fontSize: "15px" } }, "本篇尚未生成分镜"),
          el("p", { class: "muted", style: { margin: "6px 0 14px", maxWidth: "480px", lineHeight: "1.6" } },
            "点击下方按钮即可只为本篇规划多页内容分镜（每页只保留统一主题，视觉构图交由生图模型自动设计，封面自动标注小红书封面图），或者直接手动添加分镜页。"
          ),
          el("div", { class: "row", style: { gap: "8px", justifyContent: "center" } },
            !isRunning ? el("button", {
              type: "button",
              class: "btn btn-primary",
              disabled: isPlanningThis,
              onClick: () => { void triggerSingleTopicPlan(cur); },
            }, isPlanningThis ? "规划中…" : "✨ 立即规划本篇分镜") : null,
            !isRunning ? el("button", {
              type: "button",
              class: "btn",
              onClick: () => {
                slides.push({ index: 0, role: "cover", theme: "", text: "" });
                markTopicDirty(cur.id);
                paintActiveTopic();
              },
            }, "＋ 手动添加封面页") : null
          )
        ));
      } else {
        slides.forEach((sl, sIdx) => {
          const isCover = isCoverSlide(sl, sIdx);
          const im = resolveSlideImageFromDetail(cur, sl, sIdx, runs, imagesMap);
          const key = `${cur.id}:${sIdx}`;
          const isSlideGen = generatingSlideKeys.has(key) || (im && (im.status === "queued" || im.status === "running"));
          const isSlidePlanning = planningSlideKeys.has(key);
          const prevSlideSnap = previousSlideSnapshots.get(key) || null;
          const hasDoneImg = Boolean(im && im.status === "done" && (im.thumb || im.path));
          const editingPrompt = isNovelPromo() && sl.promptOverride != null;
          const manualHint = "已启用手动出图提示词，点击「恢复自动」后可调整此项";
          const editorValue = sl.theme;
          const statsEl = el("span", { class: "pc-xhs-copy-stat mono" }, formatCopyStats(editingPrompt ? sl.promptOverride : editorValue));

          const roleSel = el("select", {
            class: "select select-sm pc-xhs-role-sel" + (isCover ? " is-cover" : ""),
            disabled: isRunning,
            "aria-label": `第 ${sIdx + 1} 页类型`,
          },
            ...getRoleOptions().map(([val, lbl]) => el("option", { value: val, selected: (sl.role || (sIdx === 0 ? "cover" : "body")) === val }, lbl))
          );
          roleSel.addEventListener("change", () => {
            sl.role = roleSel.value;
            markTopicDirty(cur.id);
            paintActiveTopic();
          });

          const slideEffLayout = String(sl.layout || b.visualConfig?.layout || "").trim();
          const slideLayObj = slideEffLayout ? findLayoutObj(slideEffLayout) : null;
          const slideLayPill = el("button", {
            type: "button",
            class: "pc-novel-slide-layout-pill",
            disabled: isRunning || editingPrompt,
            title: editingPrompt ? manualHint : "点击切换本页图型（可自由选 漫画分镜 SB-* / 社媒卡 SC-* / 信息图 IG-* / IP卡 IP-*）",
            onClick: () => {
              openResourceDialog({
                title: `切换 P${sIdx + 1} 图型版式（漫画分镜 / 社媒卡 / 信息图）`,
                items: catalog?.layouts || [],
                selected: slideEffLayout,
                onPick: (picked) => {
                  sl.layout = picked || "";
                  if (!isNovelPromo() && isComicStoryboardLayout(picked, catalog?.layouts)) {
                    if (typeof sl.comicNarration !== "boolean") sl.comicNarration = true;
                    if (typeof sl.comicBubble !== "boolean") sl.comicBubble = true;
                  }
                  markTopicDirty(cur.id);
                  paintActiveTopic();
                },
              });
            },
          }, slideEffLayout ? `📐 ${slideEffLayout}${slideLayObj ? " " + resourceName(slideLayObj) : ""}` : "📐 自动图型");

          let slideComicBar = null;
          if (isNovelPromo() || isComicStoryboardLayout(slideEffLayout, catalog?.layouts)) {
            const defNarr = true;
            const effNarr = typeof sl.comicNarration === "boolean"
              ? sl.comicNarration
              : (typeof b.visualConfig?.comicNarration === "boolean" ? b.visualConfig.comicNarration : defNarr);
            const effBub = typeof sl.comicBubble === "boolean"
              ? sl.comicBubble
              : (b.visualConfig?.comicBubble !== false);
            const narrChk = el("input", {
              type: "checkbox",
              checked: effNarr,
              disabled: isRunning || editingPrompt,
            });
            const bubChk = el("input", {
              type: "checkbox",
              checked: effBub,
              disabled: isRunning || editingPrompt,
            });
            narrChk.addEventListener("change", () => {
              sl.comicNarration = narrChk.checked;
              markTopicDirty(cur.id);
            });
            bubChk.addEventListener("change", () => {
              sl.comicBubble = bubChk.checked;
              markTopicDirty(cur.id);
            });
            const syncCues = [];
            if (Array.isArray(sl.onScreenDialogues) && sl.onScreenDialogues.length) {
              syncCues.push(`🎙️ 对白×${sl.onScreenDialogues.length}`);
            }
            if (Array.isArray(sl.onScreenSfx) && sl.onScreenSfx.length) {
              syncCues.push(`🔊 音效：${sl.onScreenSfx.slice(0, 3).join(" / ")}`);
            }
            slideComicBar = el("div", { class: "pc-comic-param-row is-slide" },
              el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "漫画分镜："),
              el("label", {
                class: "pc-comic-param-chk",
                title: editingPrompt ? manualHint : "控制本页的旁白，改写稿中的旁白按原文绘制",
              }, narrChk, el("span", null, "讲解/旁白文字")),
              el("label", {
                class: "pc-comic-param-chk",
                title: editingPrompt ? manualHint : "保留简短角色对白气泡、音效拟声词（轰/铛/咔嚓）与重点冲击词，视频自动对齐配音和音效",
              }, bubChk, el("span", null, "对白·音效·重点词")),
              syncCues.length ? el("span", { class: "badge mono", style: { fontSize: "10.5px" }, title: "画面中登记的对白与音效词，视频合成时自动配齐配音与真实音效" }, syncCues.join(" · ")) : null
            );
          }

          let novelAssetsBar = null;
          if (isNovelPromo() && b.novelBible) {
            const nb = b.novelBible;
            const cIds = Array.isArray(sl.characterIds) ? sl.characterIds : [];
            const pIds = Array.isArray(sl.propIds) ? sl.propIds : [];
            const sId = String(sl.sceneId || "");
            const pills = [];
            (nb.characters || []).forEach((ch) => {
              const active = cIds.includes(ch.id);
              const looks = Array.isArray(ch.looks) ? ch.looks : [];
              const toggleBtn = el("button", {
                type: "button",
                class: "pc-novel-cast-pill" + (active ? " is-active" : ""),
                disabled: isRunning,
                title: `${active ? "已在本镜出场（点击移出）" : "未出场（点击加入本镜）"}：${ch.name}｜${ch.appearance || ""}`,
                onClick: () => {
                  const next = new Set(Array.isArray(sl.characterIds) ? sl.characterIds : []);
                  if (next.has(ch.id)) {
                    next.delete(ch.id);
                    if (sl.characterLooks && sl.characterLooks[ch.id]) {
                      const nextMap = { ...sl.characterLooks };
                      delete nextMap[ch.id];
                      sl.characterLooks = Object.keys(nextMap).length ? nextMap : undefined;
                    }
                  } else {
                    next.add(ch.id);
                  }
                  sl.characterIds = [...next];
                  markTopicDirty(cur.id);
                  paintActiveTopic();
                },
              }, `👤 ${ch.name}`);

              if (active && looks.length > 1) {
                const curLookId = String(sl.characterLooks?.[ch.id] || "");
                const defLook = looks.find((lk) => lk.id === ch.activeLookId) || looks[0];
                const lookSel = el("select", {
                  class: "pc-novel-look-sel",
                  disabled: isRunning,
                  title: `为本镜单独指定「${ch.name}」的时期/场景造型（换装不换脸）`,
                },
                  el("option", { value: "", selected: !curLookId }, `默认(${defLook?.label || "常态"})`),
                  ...looks.map((lk) => el("option", { value: lk.id, selected: curLookId === lk.id }, `🎭 ${lk.label || lk.id}`))
                );
                lookSel.addEventListener("change", () => {
                  const v = lookSel.value;
                  const nextMap = { ...(sl.characterLooks || {}) };
                  if (v) nextMap[ch.id] = v;
                  else delete nextMap[ch.id];
                  sl.characterLooks = Object.keys(nextMap).length ? nextMap : undefined;
                  markTopicDirty(cur.id);
                });
                pills.push(el("span", { class: "pc-novel-cast-combo" }, toggleBtn, lookSel));
              } else {
                pills.push(toggleBtn);
              }
            });
            (nb.props || []).forEach((pr) => {
              const active = pIds.includes(pr.id);
              pills.push(el("button", {
                type: "button",
                class: "pc-novel-cast-pill is-prop" + (active ? " is-active" : ""),
                disabled: isRunning,
                title: `${active ? "本镜携带该道具（点击移出）" : "点击将道具加入本镜"}：${pr.name}｜${pr.description || ""}`,
                onClick: () => {
                  const next = new Set(Array.isArray(sl.propIds) ? sl.propIds : []);
                  if (next.has(pr.id)) next.delete(pr.id);
                  else next.add(pr.id);
                  sl.propIds = [...next];
                  markTopicDirty(cur.id);
                  paintActiveTopic();
                },
              }, `🗡️ ${pr.name}`));
            });
            (nb.scenes || []).forEach((sc) => {
              const active = sId === sc.id;
              const vars = Array.isArray(sc.variants) ? sc.variants : [];
              const scBtn = el("button", {
                type: "button",
                class: "pc-novel-cast-pill is-scene" + (active ? " is-active" : ""),
                disabled: isRunning,
                title: `${active ? "当前所在场景（点击取消）" : "点击设为本镜场景"}：${sc.name}｜${sc.description || ""}`,
                onClick: () => {
                  sl.sceneId = active ? "" : sc.id;
                  if (active) sl.sceneVariantId = undefined;
                  markTopicDirty(cur.id);
                  paintActiveTopic();
                },
              }, `🏯 ${sc.name}`);
              if (active && vars.length > 0) {
                const curVar = String(sl.sceneVariantId || "");
                const varSel = el("select", {
                  class: "pc-novel-look-sel",
                  disabled: isRunning,
                  title: `切换本镜「${sc.name}」的状态变体`,
                },
                  el("option", { value: "", selected: !curVar }, "默认态"),
                  ...vars.map((v) => el("option", { value: v.id, selected: curVar === v.id }, `🏮 ${v.label || v.id}`))
                );
                varSel.addEventListener("change", () => {
                  sl.sceneVariantId = varSel.value || undefined;
                  markTopicDirty(cur.id);
                });
                pills.push(el("span", { class: "pc-novel-cast-combo" }, scBtn, varSel));
              } else {
                pills.push(scBtn);
              }
            });
            if (pills.length) {
              novelAssetsBar = el("div", { class: "pc-novel-cast-bar" },
                el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "本镜绑定："),
                ...pills
              );
            }
          }

          const themeTa = el("textarea", {
            class: "textarea xhs-studio-theme-ta",
            rows: studioLayout === "list" ? "5" : "6",
            disabled: isRunning || editingPrompt,
            title: editingPrompt ? manualHint : undefined,
            placeholder: isCover
              ? "输入小红书封面图主题（例如：手冲咖啡新手 5 大避坑指南｜照着做不再又苦又涩）。生图时会自动标注为「小红书封面图」，画面设计由生图模型结合画风/图型自动发挥…"
              : "输入本页主题与核心内容要点（支持多行与长文案）。视觉构图与排版将由生图模型结合画风与图型自动设计…",
          });
          themeTa.value = editorValue || "";
          if (isNovelPromo()) {
            themeTa.placeholder = "输入本镜主题，修改后将用于出图，不改动原稿";
          }
          themeTa.addEventListener("input", () => {
            // Polling may have merged new image bindings since this editor was mounted.
            const latest = workingItems.find(it => it.id === cur.id)?.planSlides[sIdx];
            if (isNovelPromo()) {
              promptDrafts.delete(key);
              sl.themeEdited = true;
              if (latest) latest.themeEdited = true;
            }
            if (latest && latest !== sl) {
              latest.theme = themeTa.value;
              latest.text = "";
            }
            sl.theme = themeTa.value;
            sl.text = "";
            statsEl.textContent = formatCopyStats(sl.theme);
            totalCharsEl.textContent = `${slides.length} 页分镜 · 已出 ${doneImgs.length}/${slides.length} 图 · 共 ${calcTotalChars()} 字`;
            markTopicDirty(cur.id);
          });
          bindAutoGrowTextarea(themeTa, studioLayout === "list" ? 132 : 148, 420);

          let ipToggleBtn = null;
          if (hasIP) {
            const paintToggle = () => {
              const on = slideUsesIp(sl, sIdx, slides.length);
              ipToggleBtn.className = "pc-xhs-slide-ip-btn" + (on ? " is-on" : "");
              ipToggleBtn.textContent = on ? "🪪 带 IP" : "📄 纯画面";
            };
            ipToggleBtn = el("button", {
              type: "button",
              class: "pc-xhs-slide-ip-btn",
              disabled: isRunning,
              onClick: () => {
                const next = !slideUsesIp(sl, sIdx, slides.length);
                sl.useRef = next;
                sl.refReason = next ? "手动设为带 IP" : "手动设为纯画面";
                markTopicDirty(cur.id);
                paintToggle();
              },
            });
            paintToggle();
          }

          const previewHost = el("div", { "data-studio-slide-preview": String(sIdx) });
          const previewContent = buildSlidePreviewContent(cur, sl, sIdx);
          if (previewContent) previewHost.appendChild(previewContent);

          const singleGenBtn = el("button", {
            type: "button",
            "data-generate-slide": String(sIdx),
            class: "btn btn-sm" + (hasDoneImg && !editingPrompt ? "" : " btn-primary"),
            disabled: isRunning || isSlideGen || isSlidePlanning || saving,
            title: editingPrompt ? "保存提示词并仅重绘本镜（Ctrl / ⌘ + Enter）" : hasDoneImg ? `按当前主题单独重出 P${sIdx + 1}` : `只生成 P${sIdx + 1} 这一张图（测试效果或单独出图）`,
            onClick: () => { void triggerSingleSlideGenerate(cur, sIdx); },
          }, isSlideGen ? "绘制中…" : (hasDoneImg ? "↻ 重出这张" : "🎨 单张出图"));

          const singleReplanBtn = el("button", {
            type: "button",
            class: "btn btn-sm xhs-studio-replan-btn" + (isSlidePlanning ? " is-busy" : ""),
            disabled: isRunning || isSlidePlanning || isSlideGen || saving,
            title: `仅重新规划 P${sIdx + 1}，不影响其他分镜`,
            onClick: () => openSingleSlideReplanModal(cur, sl, sIdx),
          }, isSlidePlanning ? "规划中…" : "✨ 重规划");

          const undoReplanBtn = prevSlideSnap ? el("button", {
            type: "button",
            disabled: isRunning || isSlidePlanning || isSlideGen || saving,
            class: "btn btn-sm",
            title: `撤回本次单镜重规划，恢复 P${sIdx + 1} 上一版分镜文案与绑定`,
            onClick: () => {
              const curSlide = slides[sIdx] || {};
              slides[sIdx] = {
                ...cloneSlideSnapshot(prevSlideSnap),
                index: sIdx,
                imageId: curSlide.imageId || prevSlideSnap.imageId || "",
                imageRunId: curSlide.imageRunId || prevSlideSnap.imageRunId || "",
              };
              previousSlideSnapshots.delete(key);
              markTopicDirty(cur.id);
              paintActiveTopic();
              void persistEdits({ silent: true });
              inkFeedback("已撤回上一版", { tone: "muted", icon: "none" });
            },
          }, "↩ 撤回") : null;

          const moveLeftBtn = sIdx > 0 ? el("button", {
            disabled: isRunning,
            type: "button",
            class: "icon-btn",
            title: "前移一页",
            onClick: () => {
              clearTopicSlideSnapshots(cur.id);
              [slides[sIdx - 1], slides[sIdx]] = [slides[sIdx], slides[sIdx - 1]];
              markTopicDirty(cur.id);
              paintActiveTopic();
            },
          }, "‹") : null;

          const moveRightBtn = sIdx < slides.length - 1 ? el("button", {
            disabled: isRunning,
            type: "button",
            class: "icon-btn",
            title: "后移一页",
            onClick: () => {
              clearTopicSlideSnapshots(cur.id);
              [slides[sIdx], slides[sIdx + 1]] = [slides[sIdx + 1], slides[sIdx]];
              markTopicDirty(cur.id);
              paintActiveTopic();
            },
          }, "›") : null;

          const isSlideLocked = Boolean(sl.locked);
          const lockBtn = el("button", {
            disabled: isRunning,
            type: "button",
            class: "xhs-slide-mini-btn xhs-slide-lock-btn" + (isSlideLocked ? " is-locked" : ""),
            "aria-pressed": String(isSlideLocked),
            title: isSlideLocked ? `P${sIdx + 1} 已锁定（重规划时自动保留；点击解锁）` : `锁定 P${sIdx + 1}（重规划时不被覆盖）`,
            onClick: () => {
              sl.locked = !sl.locked;
              markTopicDirty(cur.id);
              paintActiveTopic();
              if (sl.locked) inkFeedback(`已锁定 P${sIdx + 1}`, { icon: "lock", tone: "seal" });
              else pulseAnchor(null, "muted");
            },
          }, isSlideLocked ? "🔒 已锁" : "🔓 锁镜");

          const moreMenuEl = el("div", { class: "xhs-slide-more-menu", hidden: true });
          const closeMoreMenu = () => { moreMenuEl.hidden = true; };
          const mkMenuItem = (label, onClick, disabled = false, danger = false) => el("button", {
            type: "button",
            class: "xhs-slide-more-item" + (danger ? " is-danger" : ""),
            disabled,
            onClick: (e) => {
              e.stopPropagation();
              closeMoreMenu();
              onClick();
            },
          }, label);
          const moreWrap = el("div", { class: "xhs-slide-more-wrap" },
            el("button", {
              type: "button",
              disabled: isRunning,
              class: "xhs-slide-mini-btn",
              title: "插镜、拆镜、合并或调序",
              onClick: (e) => {
                e.stopPropagation();
                const willOpen = moreMenuEl.hidden;
                mainGridEl.querySelectorAll(".xhs-slide-more-menu").forEach((m) => { m.hidden = true; });
                if (willOpen) {
                  clear(moreMenuEl);
                  appendNodes(moreMenuEl,
                    slides.length < 20 ? mkMenuItem("＋ 在后面插入一镜", () => openInsertSlideModal(cur, sIdx)) : null,
                    slides.length < 20 ? mkMenuItem("✂ 拆成两镜", () => openSplitSlideModal(cur, sIdx), isSlideLocked) : null,
                    sIdx < slides.length - 1 ? mkMenuItem("🔗 与下一镜合并", () => mergeSlideWithNext(cur, sIdx), isSlideLocked || Boolean(slides[sIdx + 1]?.locked)) : null,
                    sIdx > 0 ? mkMenuItem("‹ 往前移一页", () => {
                      clearTopicSlideSnapshots(cur.id);
                      [slides[sIdx - 1], slides[sIdx]] = [slides[sIdx], slides[sIdx - 1]];
                      markTopicDirty(cur.id);
                      paintActiveTopic();
                    }) : null,
                    sIdx < slides.length - 1 ? mkMenuItem("› 往后移一页", () => {
                      clearTopicSlideSnapshots(cur.id);
                      [slides[sIdx], slides[sIdx + 1]] = [slides[sIdx + 1], slides[sIdx]];
                      markTopicDirty(cur.id);
                      paintActiveTopic();
                    }) : null,
                    slides.length > 1 ? mkMenuItem("🗑 删除这镜", () => {
                      if (sl.locked) return toast("该镜已锁定，请先解锁再删除");
                      clearTopicSlideSnapshots(cur.id);
                      slides.splice(sIdx, 1);
                      slides.forEach((s, idx2) => { s.index = idx2; });
                      cur.imageCount = slides.length;
                      markTopicDirty(cur.id);
                      paintActiveTopic();
                    }, isSlideLocked, true) : null
                  );
                  moreMenuEl.hidden = false;
                  const onDocClick = () => {
                    closeMoreMenu();
                    document.removeEventListener("click", onDocClick);
                  };
                  setTimeout(() => document.addEventListener("click", onDocClick), 0);
                }
              },
            }, "⋯"),
            moreMenuEl
          );

          const card = el("article", {
            class: "xhs-studio-slide-card" + (isCover ? " is-cover" : "") + (hasDoneImg ? " has-done-img" : "") + (isSlidePlanning ? " is-replanning" : "") + (isSlideLocked ? " is-locked" : ""),
          },
            el("div", { class: "xhs-studio-card-head" },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
                el("span", { class: "pc-xhs-slide-num mono" + (isCover ? " is-cover" : "") }, `P${sIdx + 1}`),
                isSlideLocked ? el("span", { class: "xhs-slide-locked-pill" }, "已锁定") : null,
                roleSel,
                slideLayPill,
                statsEl
              ),
              el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
                lockBtn,
                ipToggleBtn,
                moreWrap
              )
            ),
            isCover
              ? el("div", { class: "xhs-studio-cover-hint" }, isNovelPromo()
                  ? "📌 悬念封面页：自动注入本镜出场人物/场景一致性锚点与选定图型提示词"
                  : "📌 封面页：生图时将自动按「小红书封面图」+ 选定画风/图型拼接提示词")
              : (!isNovelPromo()
                  ? el("div", {
                      class: "xhs-studio-cover-hint",
                      style: { background: "var(--surface-2, rgba(0,0,0,0.035))", color: "var(--ink-soft, var(--muted))" },
                    }, `📌 第 ${sIdx + 1}/${slides.length} 张${sl.role === "summary" ? "结尾总结卡" : "内页卡"}：生图时自动附带卡片位置与本篇总主题作为隐藏背景（不显示在图上）`)
                  : null),
            novelAssetsBar,
            slideComicBar,
            previewHost,
            el("label", { class: "pc-xhs-field xhs-studio-theme-field" },
              el("span", null, isNovelPromo() ? (editingPrompt ? "本页主题（已启用自定义提示词，恢复自动后可改）" : "本页主题") : (isCover ? "封面主题（视觉与版式由生图模型自动设计）" : "本页主题（视觉与版式由生图模型自动设计）")),
              themeTa
            ),
            editingPrompt ? el("div", {
              class: "xhs-studio-override-bar",
              title: "点击「编辑提示词」在宽敞双栏窗口中修改完整出图提示词",
            },
              el("div", { class: "xhs-studio-override-head" },
                el("span", { class: "xhs-studio-override-label" }, `已自定义出图提示词 · ${Array.from(String(sl.promptOverride || "").trim()).length} 字`),
                el("button", {
                  type: "button",
                  class: "pc-link-btn",
                  onClick: () => openNovelPromptEditorModal(cur, sIdx),
                }, "⤢ 放大编辑")
              ),
              el("div", { class: "xhs-studio-override-snippet" }, String(sl.promptOverride || "").trim() || "（空）")
            ) : null,
            el("div", { class: "xhs-studio-card-foot" },
              el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexWrap: "wrap" } },
                singleReplanBtn,
                undoReplanBtn,
                editingPrompt ? el("button", {
                  type: "button", class: "btn btn-sm",
                  title: "在宽敞双栏窗口中编辑本镜手动提示词",
                  onClick: () => openNovelPromptEditorModal(cur, sIdx),
                }, "编辑提示词") : el("button", {
                  type: "button", class: "btn btn-sm",
                  title: isNovelPromo() ? "在宽敞双栏窗口中编辑拼接后的出图提示词" : "查看按生图栏目规则字段拼接后的完整提示词",
                  onClick: () => withProgress("prompt:" + key, "正在拼接提示词", () => previewAssembledPrompt(cur, sl, sIdx)),
                }, isNovelPromo() ? "编辑提示词" : "👁 提示词"),
                editingPrompt ? el("button", {
                  type: "button", class: "btn btn-sm", disabled: isRunning || saving,
                  title: "移除本镜手动提示词，恢复根据主题、画风和原稿自动拼接",
                  onClick: () => {
                    promptDrafts.delete(key);
                    const live = workingItems.find(it => it.id === cur.id)?.planSlides[sIdx];
                    if (live) {
                      let changed = false;
                      if (live.promptOverride != null) { delete live.promptOverride; changed = true; }
                      if (live.skipAutoSceneAnchor) { delete live.skipAutoSceneAnchor; changed = true; }
                      if (live.skipAutoAnchor) { delete live.skipAutoAnchor; changed = true; }
                      if (changed) markTopicDirty(cur.id);
                    }
                    paintActiveTopic();
                  },
                }, "恢复自动") : null,
                el("button", {
                  type: "button", class: "btn btn-sm",
                  title: editingPrompt ? "复制出图提示词" : "复制本页主题内容",
                  onClick: async () => toast((await copyText(editingPrompt ? String(sl.promptOverride || "") : themeTa.value)) ? `已复制 P${sIdx + 1} ${editingPrompt ? "提示词" : "主题"}` : "复制失败"),
                }, isNovelPromo() ? "复制" : "📋 复制")
              ),
              singleGenBtn
            )
          );
          mainGridEl.appendChild(card);
        });
      }

      // Topic footer: generated note copy & publish/export shortcuts
      const copyTitle = postObj?.title || cur.copyResult?.activeTitle || "";
      const copyBody = postObj?.body || cur.copyResult?.content || "";
      if (copyTitle || copyBody || postObj?.id || doneImgs.length > 0) {
        const footActs = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
        appendNodes(footActs,
          postObj?.id ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => {
              close();
              ctx.go("works", { tab: "posts", openPost: postObj.id });
            },
          }, "📱 预览/编辑完整笔记") : null,
          doneImgs.length > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "推送本篇套图与文案到小红书、抖音图文、微信公众号贴图（小绿书）、X 推文或手绘风社区",
            onClick: () => {
              const media = doneImgs.map((im, i) => ({
                path: im.path,
                role: i === 0 ? "cover" : "slide",
                filename: String(im.path || "").split(/[\\/]/).pop() || `slide_${i + 1}.png`,
                placeholder: `local://${i}`,
              }));
              const pTitle = String(copyTitle || cur.topic || "").trim();
              const pBody = String(copyBody || "").trim();
              const pTags = (Array.isArray(postObj?.tags) ? postObj.tags : (Array.isArray(cur.copyResult?.tags) ? cur.copyResult.tags : [])).filter(Boolean);
              openPublishModal({
                source: "canvas_xhs",
                draftKey: `canvas_xhs:${batchId}:${cur.id}`,
                title: pTitle,
                plainText: pBody,
                markdown: pBody,
                tags: pTags,
                media,
                defaultTargets: ["xiaohongshu"],
              });
            },
          }, "🚀 发布到平台") : null,
          doneImgs.length > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "将本集所有已完成分镜无损纵向拼接为一张高清竖版条漫长图",
            onClick: () => withProgress("export", "正在拼接条漫长图", () => exportLongstripBatch(batchId, cur.id)),
          }, "📜 导出本集条漫长图") : null,
          cur.runId && doneImgs.length > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => revealWorkPath({ runId: cur.runId }),
          }, "📂 打开图片目录") : null,
          copyBody ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast((await copyText([copyTitle, copyBody].filter(Boolean).join("\n\n"))) ? "已复制笔记配文" : "复制失败"),
          }, "📋 复制笔记配文") : null
        );

        mainFootEl.appendChild(el("section", { class: "xhs-studio-note-bar" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
            el("strong", { style: { fontSize: "13.5px" } }, copyTitle ? `📝 笔记配文：${copyTitle}` : "📝 本篇产出与发布"),
            footActs
          ),
          copyBody ? el("div", { class: "xhs-studio-note-body muted" }, copyBody) : null
        ));
      }
      const fields = [...mainGridEl.querySelectorAll(".xhs-studio-theme-ta")];
      const heights = fields.map(ta => Math.min(420, Math.max(studioLayout === "list" ? 132 : 148, ta.scrollHeight + 2)));
      fields.forEach((ta, i) => {
        const prev = editors[i];
        const promptEditor = ta.hasAttribute("data-prompt-editor");
        const reuse = !layoutChanged && prev && (promptEditor || prev.value === ta.value);
        ta.style.height = reuse ? prev.height : (promptEditor ? 196 : heights[i]) + "px";
      });
      fields.forEach((ta, i) => {
        const prev = editors[i];
        if (!prev || prev.value !== ta.value) return;
        if (prev.selection) {
          ta.focus({ preventScroll: true });
          ta.setSelectionRange(...prev.selection);
        }
        if (prev.top) ta.scrollTop = prev.top;
      });
      mainScrollEl.scrollTop = top;
    };

    const paintAll = () => {
      paintHeader();
      paintRail();
      paintActiveTopic();
    };

    const unregXhsReviewSave = registerSaveShortcut({
      id: "canvas-xhs-review",
      element: overlay,
      priority: 30,
      when: () => !document.querySelector("dialog.modal-replan-all[open]"),
      onSave: () => persistEdits({ silent: false }),
    });

    const onKeyDown = (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (document.querySelector("dialog.modal-replan-all[open]")) return;
      if (e.key === "Escape") {
        // Don't close full-screen studio if a sub-modal (prompt preview / style picker / lightbox) is open on top.
        if (document.querySelector(".modal-backdrop:not([hidden]), .lightbox-backdrop, .media-lightbox")) return;
        e.preventDefault();
        close();
      }
    };

    const close = () => {
      if (closed) return;
      closed = true;
      clearTimeout(pollTimer);
      unregXhsReviewSave();
      document.removeEventListener("keydown", onKeyDown);
      overlay.remove();
      slideReviewModalOpen = false;
      activeReviewStudio = null;
      renderWorkspace();
    };

    activeReviewStudio = {
      batchId,
      refreshFromServer,
      selectTopic: (tid) => {
        if (workingItems.some((x) => x.id === tid)) {
          activeTopicId = tid;
          paintRail();
          paintActiveTopic();
        }
      },
      close,
    };
    slideReviewModalOpen = true;
    document.body.appendChild(overlay);
    document.addEventListener("keydown", onKeyDown);
    paintAll();
    scheduleStudioPoll();
  }

  // Backward-compatible alias for any internal callers.
  const openSlideReviewModal = openReviewStudio;

  // ==================== Batch Drawer (L0 Sticky + L1 Master Directory + L2 Focused Detail) ====================
  async function renderBatchDrawer(drawerBody, drawerTitle) {
    const mySeq = ++drawerRenderSeq;
    drawerTitle.textContent = "📊 批量进度与笔记合集";
    const boundBatchIds = (state.graph.nodes || [])
      .filter((n) => isBatchRunnerNode(n) && n.batchId)
      .map((n) => n.batchId);
    const batchId = (state.activeBatchId && boundBatchIds.includes(state.activeBatchId))
      ? state.activeBatchId
      : (boundIdsFirst(boundBatchIds));
    if (!batchId) {
      clear(drawerBody);
      drawerBody.appendChild(el("div", { class: "muted", style: { padding: "14px", lineHeight: "1.6" } }, "当前画布尚未启动批量任务。请先在批量运行器节点点击「启动批跑」。"));
      return;
    }

    const detail = await refreshBatchDetail(batchId, true) || batchDetails.get(batchId);
    // Abort stale async renders to guarantee zero duplicate DOM blocks!
    if (mySeq !== drawerRenderSeq || state.activePanel !== "batch") return;

    // Never clobber an active slide textarea while the user is typing (#304).
    if (drawerBody.contains(document.activeElement) && document.activeElement?.dataset?.xhsSlideField === "1") {
      return;
    }

    const wasSearchFocused = Boolean(
      drawerBody.contains(document.activeElement)
      && document.activeElement?.dataset?.xhsDrawerSearch === "1"
    );
    const prevSearchSelStart = wasSearchFocused ? (document.activeElement.selectionStart ?? drawerSearch.length) : 0;

    clear(drawerBody);
    if (!detail?.batch) {
      drawerBody.appendChild(el("div", { class: "muted", style: { padding: "14px" } }, "找不到该批次记录。"));
      return;
    }

    const { batch, stats, runs = {}, images: imagesMap = {}, posts = {} } = detail;
    const allItems = batch.items || [];
    const runnerNode = (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === batchId) || null;
    const statusMeta = BATCH_STATUS_META[batch.status] || BATCH_STATUS_META.idle;
    const isRunning = batch.status === "running";
    const isPaused = ["paused", "paused_canary", "paused_plan_review", "paused_error", "paused_recovered"].includes(batch.status);
    const pct = stats.enabled > 0 ? Math.round(((stats.done + stats.partial) / stats.enabled) * 100) : 0;
    const batchIpRefCount = (batch.persona?.refSpecs?.length || 0) || (batch.visualConfig?.refSpecs?.length || 0) || (batch.visualConfig?.refs?.length || 0);
    const batchIpMode = batch.visualConfig?.ipRefMode || batch.persona?.ipRefMode || "auto";
    const hasBatchIPRefs = batchIpRefCount > 0 && batchIpMode !== "none";

    // Auto-focus Topic #1 in L2 once when entering canary pause so user can immediately inspect & approve (#274)
    if (batch.status === "paused_canary" && drawerLastAutoCanaryBatchId !== `${batch.id}:${batch.updatedAt || ""}`) {
      const firstDone = allItems.find((it) => it.enabled && ["done", "partial"].includes(it.status)) || allItems[0];
      if (firstDone?.id) drawerSelectedTopicId = firstDone.id;
      drawerLastAutoCanaryBatchId = `${batch.id}:${batch.updatedAt || ""}`;
    }
    // Auto-focus the pending review topic in L2 once when entering paused_plan_review (#304)
    if (batch.status === "paused_plan_review" && drawerLastAutoPlanReviewBatchId !== `${batch.id}:${batch.updatedAt || ""}:${batch.currentIndex ?? 0}`) {
      const targetPlan = allItems.find((it) => it.enabled && it.status === "plan_ready" && !it.planApproved)
        || allItems.find((it) => it.enabled && it.status === "plan_ready")
        || allItems[0];
      if (targetPlan?.id) drawerSelectedTopicId = targetPlan.id;
      drawerLastAutoPlanReviewBatchId = `${batch.id}:${batch.updatedAt || ""}:${batch.currentIndex ?? 0}`;
    }
    if (drawerSelectedTopicId && !allItems.some((it) => it.id === drawerSelectedTopicId)) {
      drawerSelectedTopicId = "";
    }

    const slideUsesIp = (sl, sIdx, total) => {
      if (!hasBatchIPRefs) return false;
      if (typeof sl?.useRef === "boolean") return sl.useRef;
      if (batchIpMode === "all") return true;
      return sIdx === 0 || sl?.role === "cover" || sl?.role === "summary" || (total >= 3 && sIdx === total - 1);
    };

    const syncCanvasConfigToBatch = async () => {
      if (!runnerNode) return;
      const { payload } = buildBatchPayloadFromNode(runnerNode);
      await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, {
        items: payload.items,
        persona: payload.persona,
        gateMode: payload.gateMode,
        styleStrategy: payload.styleStrategy,
        stylePool: payload.stylePool,
        onError: payload.onError,
        visualConfig: payload.visualConfig,
        copyConfig: payload.copyConfig,
        planSkillIds: payload.planSkillIds,
        topicFilePath: payload.topicFilePath,
        applyToFailed: true,
      });
    };

    // ---------- L0: Sticky Control Header ----------
    const headerCard = el("div", { class: "card col pc-xhs-drawer-head pc-xhs-drawer-sticky", style: { padding: "11px 12px", gap: "7px" } });
    const headerActions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    const batchPauseAfterPlan = isPlanPauseGate(batch.gateMode);
    const hasPlannedSlides = allItems.some((it) => Array.isArray(it.planSlides) && it.planSlides.length > 0);
    const hasMorePendingForEach = batch.gateMode === "plan_each" && allItems.filter((it) => it.enabled && ["pending", "plan_ready"].includes(it.status)).length > 1;
    appendNodes(headerActions,
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        title: "进入全屏审稿工作台，同屏并排审校多个分镜并支持单张/本篇/批量出图",
        onClick: () => openReviewStudio(batchId, drawerSelectedTopicId, runnerNode),
      }, "⛶ 全屏审稿台"),
      isRunning ? el("button", { type: "button", class: "btn btn-sm", onClick: () => pauseBatch(batchId) }, "⏸ 暂停批跑") : null,
      isPaused ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          await resumeBatch(batchId, runnerNode);
        },
      }, batch.status === "paused_canary" ? "✅ 首篇满意，继续跑剩余" : batch.status === "paused_plan_review" ? "🚀 直接批量出图" : "▶ 继续执行") : null,
      (!isRunning && runnerNode) ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "按当前参数连续自动制作指定篇数，跑满自动暂停验收",
        onClick: () => openAutopilotModal(runnerNode, {
          onStarted: async () => { renderDrawer(); },
        }),
      }, `🚀 连做 ${clampInt(runnerNode.autopilotCount || batch.runQuotaTarget || 10, 1, 50, 10)} 篇`) : null,
      (batch.status === "paused_plan_review" && hasMorePendingForEach) ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "确认当前篇目后，将后续篇目切换为不停直出",
        onClick: async () => {
          await updateBatchGateMode(batchId, "auto", runnerNode);
          await resumeBatch(batchId, runnerNode);
        },
      }, "⚡ 改为不停跑完") : null,
      (stats.done + stats.partial > 0) ? el("button", { type: "button", class: "btn btn-sm", onClick: () => exportAllBatchPosts(batchId) }, "📦 导出") : null,
      (stats.doneImages > 0) ? el("button", { type: "button", class: "btn btn-sm", title: "拼接导出高清竖版条漫长图", onClick: () => exportLongstripBatch(batchId) }, "📜 条漫长图") : null,
      (detail.outputRelDir || detail.outputDir) ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "在文件管理器中打开本批次图片根目录",
        onClick: () => revealWorkPath({ relDir: detail.outputRelDir || "", path: detail.outputDir || "", create: true }),
      }, "📂 目录") : null,
      (isPaused && runnerNode) ? el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "将当前画布上修改后的风格/参数/IP策略同步到本批未开始与失败篇目",
        onClick: async () => {
          const { payload } = buildBatchPayloadFromNode(runnerNode);
          await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, {
            items: payload.items,
            workflowKind: payload.workflowKind,
            formatStrategy: payload.formatStrategy,
            customLayoutStrategy: payload.customLayoutStrategy,
            novelBible: payload.novelBible,
            persona: payload.persona,
            gateMode: payload.gateMode,
            styleStrategy: payload.styleStrategy,
            stylePool: payload.stylePool,
            visualConfig: payload.visualConfig,
            copyConfig: payload.copyConfig,
            planSkillIds: payload.planSkillIds,
            applyToFailed: true,
          });
          toast("已将最新配置同步至后续及失败篇目");
          renderDrawer();
        },
      }, "↻ 同步配置") : null
    );

    const liveGateBar = (isRunning || isPaused) ? el("div", { class: "row pc-xhs-live-gate-row" },
      el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "分镜→出图："),
      el("button", {
        type: "button",
        class: "pc-xhs-gate-chip" + (batchPauseAfterPlan ? " is-active" : ""),
        title: "规划完分镜与画面文案后暂停，等你审核修改后再出图",
        onClick: () => {
          if (!batchPauseAfterPlan) updateBatchGateMode(batchId, "plan_each", runnerNode);
        },
      }, batch.gateMode === "plan_first" ? "⏸ 全部先审文案" : "⏸ 分镜后暂停审"),
      el("button", {
        type: "button",
        class: "pc-xhs-gate-chip" + (!batchPauseAfterPlan ? " is-active" : ""),
        title: "分镜完成后不暂停，直接连续出图",
        onClick: () => {
          if (batchPauseAfterPlan) updateBatchGateMode(batchId, "auto", runnerNode);
        },
      }, batch.gateMode === "canary" ? "▶ 首篇验收直出" : "▶ 不停直出"),
      hasPlannedSlides ? el("button", {
        type: "button",
        class: "pc-xhs-mini-link",
        style: { marginLeft: "auto" },
        onClick: () => openSlideReviewModal(batchId, drawerSelectedTopicId, runnerNode),
      }, "⤢ 审校台") : null
    ) : null;

    appendNodes(headerCard,
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
        el("strong", { style: { fontSize: "13.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, batch.title || "批量小红书任务"),
        el("span", { class: "badge " + statusMeta.cls, style: { flexShrink: "0" } }, statusMeta.label)
      ),
      el("div", { class: "pc-xhs-progress-track" },
        el("div", { class: "pc-xhs-progress-fill", style: { width: `${pct}%` } })
      ),
      el("div", { class: "row", style: { justifyContent: "space-between", fontSize: "11.5px", gap: "6px", flexWrap: "wrap" } },
        el("span", { class: "muted" },
          `${STYLE_STRATEGY_LABELS[batch.styleStrategy] || batch.styleStrategy} · 篇目 ${stats.done + stats.partial}/${stats.enabled}${hasBatchIPRefs ? ` · 🪪 IP(${IP_REF_MODE_SHORT[batchIpMode] || "智能"})` : ""}`
        ),
        el("span", { class: "muted mono" }, `配图 ${stats.doneImages}/${stats.totalImages}`)
      ),
      liveGateBar,
      Number(batch.runQuotaRemaining || 0) > 0
        ? el("div", { class: "pc-xhs-pause-note", style: { color: "var(--accent)", fontWeight: "600" } },
            `🚀 定额巡航连跑中：已完成 ${batch.runQuotaCompleted || 0}/${batch.runQuotaTarget || ((batch.runQuotaCompleted || 0) + (batch.runQuotaRemaining || 0))} 篇${batch.autopilotStage ? ` · ${batch.autopilotStage}` : ""}`
          )
        : (batch.autopilotStage ? el("div", { class: "pc-xhs-pause-note" }, batch.autopilotStage) : null),
      batch.pauseReason ? el("div", { class: "pc-xhs-pause-note" }, batch.pauseReason) : null,
      detail.outputDir ? el("div", { class: "pc-dir-bar", style: { marginTop: "0" } },
        el("span", { class: "pc-dir-bar-path mono", title: detail.outputDir }, `📁 ${detail.outputDir}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { padding: "1px 6px", fontSize: "10.5px" },
          onClick: async () => toast((await copyText(detail.outputDir)) ? "已复制批次目录路径" : "复制失败"),
        }, "复制")
      ) : null,
      headerActions
    );

    const contentHost = el("div", { class: "col", style: { gap: "8px", marginTop: "8px" } });

    const matchesFilter = (it, flt, q) => {
      if (flt === "done" && it.status !== "done") return false;
      if (flt === "active" && !["planning", "plan_ready", "generating", "copywriting", "assembling"].includes(it.status)) return false;
      if (flt === "issue" && !["failed", "partial", "copy_failed"].includes(it.status)) return false;
      if (flt === "pending" && it.status !== "pending") return false;
      if (q) {
        const needle = q.toLowerCase();
        const hay = `${it.topic || ""} ${it.resolvedStyle || ""} ${it.styleOverride || ""} ${posts[it.postId]?.title || ""}`.toLowerCase();
        if (!hay.includes(needle)) return false;
      }
      return true;
    };

    // ---------- L2: Focused Single-Topic Detail View ----------
    const renderDetailLevel = (selectedItem) => {
      clear(contentHost);
      const navList = allItems.filter((it) => matchesFilter(it, drawerFilter, drawerSearch.trim()));
      const effectiveNav = navList.some((it) => it.id === selectedItem.id) ? navList : allItems;
      const navPos = Math.max(0, effectiveNav.findIndex((it) => it.id === selectedItem.id));
      const prevItem = navPos > 0 ? effectiveNav[navPos - 1] : null;
      const nextItem = navPos < effectiveNav.length - 1 ? effectiveNav[navPos + 1] : null;

      const idx = selectedItem.index ?? 0;
      const tm = TOPIC_STATUS_META[selectedItem.status] || { label: selectedItem.status, cls: "" };
      const postObj = selectedItem.postId ? posts[selectedItem.postId] : null;
      const imgs = resolveTopicImagesFromDetail(selectedItem, runs, imagesMap);
      const doneImgs = imgs.filter((im) => im && im.status === "done" && (im.path || im.thumb));
      const slides = Array.isArray(selectedItem.planSlides) ? selectedItem.planSlides : [];
      const ipSlideCount = slides.filter((sl, sIdx) => slideUsesIp(sl, sIdx, slides.length)).length;

      const navBar = el("div", { class: "pc-xhs-detail-nav" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            drawerSelectedTopicId = "";
            renderMasterLevel();
          },
        }, `← 全部 (${allItems.length})`),
        el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, `第 ${navPos + 1} / ${effectiveNav.length} 篇`),
        el("div", { class: "row", style: { gap: "4px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: !prevItem,
            title: prevItem ? `上一篇：${prevItem.topic}` : "已是第一篇",
            onClick: () => {
              if (!prevItem) return;
              drawerSelectedTopicId = prevItem.id;
              renderDetailLevel(prevItem);
            },
          }, "‹"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: !nextItem,
            title: nextItem ? `下一篇：${nextItem.topic}` : "已是最后一篇",
            onClick: () => {
              if (!nextItem) return;
              drawerSelectedTopicId = nextItem.id;
              renderDetailLevel(nextItem);
            },
          }, "›")
        )
      );

      const openTopicLightbox = (clickedIm) => {
        const list = doneImgs.length ? doneImgs : [clickedIm].filter(Boolean);
        const startIdx = Math.max(0, list.findIndex((x) => (clickedIm?.id && x.id === clickedIm.id) || (clickedIm?.path && x.path === clickedIm.path)));
        openMediaLightbox({
          items: list.map((x, k) => ({
            path: x.path || x.thumb,
            thumb: x.thumb || x.path,
            title: x.theme || `${selectedItem.topic || `第 ${idx + 1} 篇`} · 图 ${k + 1}`,
            width: x.width || 0,
            height: x.height || 0,
            imageId: x.id || "",
            runId: selectedItem.runId || "",
            raw: x,
          })),
          index: startIdx,
          title: selectedItem.topic || `第 ${idx + 1} 篇`,
        });
      };

      // 3-column image grid with P# & IP corner tag
      const hasAnySlot = imgs.some(Boolean);
      const imgGrid = hasAnySlot
        ? el("div", { class: "pc-xhs-detail-grid" },
            ...imgs.map((im, iIdx) => {
              const sl = slides[iIdx];
              const usedIp = slideUsesIp(sl, iIdx, slides.length || imgs.length);
              const tagEl = el("span", { class: "pc-xhs-grid-tag" + (usedIp ? " is-ip" : "") }, usedIp ? `P${iIdx + 1} · IP` : `P${iIdx + 1}`);
              if (im && im.status === "done" && (im.thumb || im.path)) {
                return el("div", { class: "pc-xhs-detail-cell", onClick: () => openTopicLightbox(im) },
                  el("img", {
                    src: localImg(im.thumb || im.path, 360, imgCacheKey(im)),
                    alt: `图 ${iIdx + 1}`,
                    loading: "lazy",
                    title: `${im.theme || `图 ${iIdx + 1}`}（点击放大查看）`,
                  }),
                  tagEl
                );
              }
              return el("div", { class: "pc-xhs-detail-cell is-slot " + (im?.status === "failed" ? "is-failed" : "") },
                el("span", null, !im ? "未出图" : (im.status === "failed" ? "生成失败" : (im.status === "running" ? "绘制中…" : "排队中"))),
                tagEl
              );
            })
          )
        : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "8px 10px", background: "var(--paper)", borderRadius: "8px", border: "1px dashed var(--line)" } },
            slides.length ? "已完成分镜规划，请点下方「⛶ 进入全屏审稿台」同屏审校与单张/批量出图。" : "等待规划分镜与出图…"
          );

      // Copy summary card (expandable for long note copy, #304)
      const copyTitle = postObj?.title || selectedItem.copyResult?.activeTitle || "";
      const copyContent = selectedItem.copyResult?.content || "";
      let copyCard = null;
      if (copyTitle || copyContent) {
        let expandedCopy = false;
        const excerptEl = copyContent ? el("div", { class: "pc-xhs-copy-excerpt muted" }, copyContent) : null;
        const isLongNote = copyContent.length > 80 || copyContent.includes("\n");
        const toggleCopyBtn = isLongNote
          ? el("button", {
              type: "button",
              class: "pc-xhs-mini-link",
              onClick: () => {
                expandedCopy = !expandedCopy;
                excerptEl.classList.toggle("is-expanded", expandedCopy);
                toggleCopyBtn.textContent = expandedCopy ? "收起" : "展开全文";
              },
            }, "展开全文")
          : null;
        copyCard = el("div", { class: "col pc-xhs-copy-preview", style: { gap: "5px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            copyTitle ? el("strong", { style: { fontSize: "12.5px" } }, `📝 ${copyTitle}`) : el("span", { class: "muted", style: { fontSize: "11.5px" } }, "📝 笔记配文"),
            el("div", { class: "row", style: { gap: "4px", flexShrink: "0" } },
              toggleCopyBtn,
              copyContent ? el("button", {
                type: "button",
                class: "pc-xhs-mini-link",
                onClick: async () => toast((await copyText([copyTitle, copyContent].filter(Boolean).join("\n\n"))) ? "已复制笔记文案" : "复制失败"),
              }, "复制") : null
            )
          ),
          excerptEl
        );
      }

      // Compact read-only storyboard summary in sidebar; all editing happens in the Full-Screen Review Studio (#307).
      let slidesBox = null;
      if (slides.length) {
        const previewLines = slides.map((sl, sIdx) => {
          const isCover = isCoverSlide(sl, sIdx);
          const themeTxt = slideUnifiedThemeText(sl);
          return el("div", { class: "pc-xhs-slide-preview-row" },
            el("span", { class: "pc-xhs-slide-num mono" + (isCover ? " is-cover" : "") }, isCover ? `P${sIdx + 1} 封面` : `P${sIdx + 1}`),
            el("span", { class: "pc-xhs-slide-preview-text" }, themeTxt || "（未填写主题）")
          );
        });
        slidesBox = el("div", { class: "col pc-xhs-slide-summary-box", style: { gap: "6px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } },
              `📑 分镜主题（${slides.length} 页${hasBatchIPRefs ? ` · 🪪 ${ipSlideCount} 页带 IP` : ""}）`
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => openReviewStudio(batchId, selectedItem.id, runnerNode),
            }, "⛶ 全屏审稿与出图")
          ),
          el("div", { class: "col", style: { gap: "4px" } }, ...previewLines)
        );
      } else {
        slidesBox = el("div", { class: "row", style: { justifyContent: "flex-end" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openReviewStudio(batchId, selectedItem.id, runnerNode),
          }, "⛶ 进入全屏审稿台")
        );
      }

      const itemActs = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
      appendNodes(itemActs,
        postObj?.id ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => ctx.go("works", { tab: "posts", openPost: postObj.id }),
        }, "📱 预览/编辑笔记") : null,
        doneImgs.length > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "推送本篇套图与文案到小红书、抖音图文、微信公众号贴图（小绿书）、X 草稿箱或手绘风社区",
          onClick: () => {
            const media = doneImgs.map((im, i) => ({
              path: im.path,
              role: i === 0 ? "cover" : "slide",
              filename: String(im.path || "").split(/[\\/]/).pop() || `slide_${i + 1}.png`,
              placeholder: `local://${i}`,
            }));
            const pTitle = String(postObj?.title || selectedItem.copyTitle || selectedItem.topic || "").trim();
            const pBody = String(postObj?.body || selectedItem.copyBody || "").trim();
            const pTags = (Array.isArray(postObj?.tags) ? postObj.tags : (Array.isArray(selectedItem.copyTags) ? selectedItem.copyTags : [])).filter(Boolean);
            openPublishModal({
              source: "canvas_xhs",
              draftKey: `canvas_xhs:${batchId}:${selectedItem.id}`,
              title: pTitle,
              plainText: pBody,
              markdown: pBody,
              tags: pTags,
              media,
              defaultTargets: ["xiaohongshu"],
            });
          },
        }, "🚀 发布到平台") : null,
        (selectedItem.runId && doneImgs.length > 0) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "打开本篇图片存放目录",
          onClick: () => revealWorkPath({ runId: selectedItem.runId }),
        }, "📂 打开目录") : null,
        (!isRunning && (selectedItem.status === "partial" || selectedItem.status === "failed")) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            const retryImages = async () => {
              if (preflightGeneratePermissions({
                model: batch.visualConfig?.modelRef || "",
                modelRef: batch.visualConfig?.modelRef || "",
                items: buildTopicPermissionCheckItems(batch, selectedItem),
                styles: catalog?.styles || [],
                layouts: catalog?.layouts || [],
                stacked: true,
                actionLabel: `解锁并补跑第 ${idx + 1} 篇失败图片`,
                onUnlocked: () => { void retryImages(); },
              })) {
                return;
              }
              try {
                await syncCanvasConfigToBatch();
                await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(selectedItem.id)}/retry`, { stage: "images" });
                toast(`已同步最新配置并补跑第 ${idx + 1} 篇失败图片`);
                renderDrawer();
              } catch (e) {
                if (!maybeHandleGenerationPermissionError(e, {
                  stacked: true,
                  styles: catalog?.styles || [],
                  layouts: catalog?.layouts || [],
                  resolution: batch.visualConfig?.resolution || "1k",
                  actionLabel: `解锁并补跑第 ${idx + 1} 篇失败图片`,
                  onRetry: () => { void retryImages(); },
                })) {
                  toast(e.message);
                }
              }
            };
            await retryImages();
          },
        }, "↻ 重跑失败图") : null,
        (!isRunning && selectedItem.runId && ["done", "partial", "copy_failed"].includes(selectedItem.status)) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              await syncCanvasConfigToBatch();
              await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(selectedItem.id)}/retry`, { stage: "copy" });
              toast(`正在重写第 ${idx + 1} 篇文案`);
              renderDrawer();
            } catch (e) { toast(e.message); }
          },
        }, "✍️ 重写文案") : null,
        (!isRunning && selectedItem.status !== "pending") ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            const retryAll = async () => {
              if (preflightGeneratePermissions({
                model: batch.visualConfig?.modelRef || "",
                modelRef: batch.visualConfig?.modelRef || "",
                items: buildTopicPermissionCheckItems(batch, selectedItem),
                styles: catalog?.styles || [],
                layouts: catalog?.layouts || [],
                stacked: true,
                actionLabel: `解锁并重做第 ${idx + 1} 篇`,
                onUnlocked: () => { void retryAll(); },
              })) {
                return;
              }
              try {
                await syncCanvasConfigToBatch();
                await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(selectedItem.id)}/retry`, { stage: "all" });
                toast(`已同步最新配置并重置第 ${idx + 1} 篇`);
                renderDrawer();
              } catch (e) {
                if (!maybeHandleGenerationPermissionError(e, {
                  stacked: true,
                  styles: catalog?.styles || [],
                  layouts: catalog?.layouts || [],
                  resolution: batch.visualConfig?.resolution || "1k",
                  actionLabel: `解锁并重做第 ${idx + 1} 篇`,
                  onRetry: () => { void retryAll(); },
                })) {
                  toast(e.message);
                }
              }
            };
            await retryAll();
          },
        }, "🔄 整篇重做") : null
      );

      const styleCode = selectedItem.resolvedStyle || selectedItem.styleOverride || "";
      const detailCard = el("div", { class: "card col pc-xhs-detail-card", style: { padding: "12px", gap: "10px" } });
      appendNodes(detailCard,
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
          el("strong", { style: { fontSize: "13px", lineHeight: "1.45" } }, `${idx + 1}. ${selectedItem.topic}`),
          el("span", { class: "badge " + tm.cls, style: { flexShrink: "0" } }, tm.label)
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          styleCode ? renderStyleChip(styleCode, { size: "xs", reason: selectedItem.styleReason || "" }) : el("span", { class: "muted", style: { fontSize: "11px" } }, "画风待分配"),
          el("span", { class: "muted mono", style: { fontSize: "11px" } }, `${doneImgs.length}/${selectedItem.imageCount} 图`),
          hasBatchIPRefs && slides.length ? el("span", { class: "badge badge-accent", style: { fontSize: "10.5px" } }, `🪪 IP ${ipSlideCount}/${slides.length} 页`) : null
        ),
        selectedItem.error ? el("div", { style: { fontSize: "11.5px", color: "#b74227", lineHeight: "1.45" } }, selectedItem.error) : null,
        imgGrid,
        copyCard,
        itemActs.childNodes.length ? itemActs : null,
        slidesBox
      );

      appendNodes(contentHost, navBar, detailCard);
    };

    // ---------- L1: Compact Master Directory ----------
    const renderMasterLevel = () => {
      clear(contentHost);
      const activeCount = allItems.filter((it) => ["planning", "plan_ready", "generating", "copywriting", "assembling"].includes(it.status)).length;
      const doneCount = allItems.filter((it) => it.status === "done").length;
      const issueCount = allItems.filter((it) => ["failed", "partial", "copy_failed"].includes(it.status)).length;
      const pendingCount = allItems.filter((it) => it.status === "pending").length;

      const filterBar = el("div", { class: "pc-xhs-filter-bar", role: "tablist" },
        ...[
          ["all", `全部 (${allItems.length})`],
          ["active", `进行中 (${activeCount})`],
          ["done", `已完成 (${doneCount})`],
          ...(issueCount > 0 ? [["issue", `异常 (${issueCount})`]] : []),
          ...(pendingCount > 0 ? [["pending", `待跑 (${pendingCount})`]] : []),
        ].map(([fid, flabel]) => el("button", {
          type: "button",
          class: "pc-xhs-filter-pill" + (drawerFilter === fid ? " is-active" : ""),
          onClick: () => {
            drawerFilter = fid;
            drawerPageLimit = 15;
            renderMasterLevel();
          },
        }, flabel))
      );

      const listWrap = el("div", { class: "col", style: { gap: "6px" } });

      const paintDirectoryRows = () => {
        clear(listWrap);
        const q = drawerSearch.trim();
        const visibleItems = allItems.filter((it) => matchesFilter(it, drawerFilter, q));
        if (!visibleItems.length) {
          listWrap.appendChild(el("div", { class: "muted", style: { padding: "16px", textAlign: "center", fontSize: "12px" } }, "当前筛选下暂无篇目"));
          return;
        }

        // Quick-jump callout when list is large and there is an active or failed topic
        if (!q && drawerFilter === "all" && allItems.length >= 6) {
          const focusIssue = allItems.find((it) => ["failed", "partial", "copy_failed"].includes(it.status));
          const focusActive = allItems.find((it) => ["planning", "generating", "copywriting", "assembling"].includes(it.status));
          const spotlight = focusIssue || focusActive;
          if (spotlight) {
            listWrap.appendChild(el("button", {
              type: "button",
              class: "pc-xhs-spotlight-bar" + (focusIssue ? " is-issue" : ""),
              onClick: () => {
                drawerSelectedTopicId = spotlight.id;
                renderDetailLevel(spotlight);
              },
            },
              el("span", null, focusIssue ? `⚠ 第 ${(spotlight.index ?? 0) + 1} 篇存在异常：${spotlight.topic}` : `⚡ 正在处理第 ${(spotlight.index ?? 0) + 1} 篇：${spotlight.topic}`),
              el("span", { style: { flexShrink: "0", fontWeight: "600" } }, "查看 ›")
            ));
          }
        }

        const shown = visibleItems.slice(0, drawerPageLimit);
        shown.forEach((it) => {
          const idx = it.index ?? 0;
          const tm = TOPIC_STATUS_META[it.status] || { label: it.status, cls: "" };
          const postObj = it.postId ? posts[it.postId] : null;
          const imgs = resolveTopicImagesFromDetail(it, runs, imagesMap);
          const doneImgs = imgs.filter((im) => im && im.status === "done" && (im.thumb || im.path));
          const firstImg = doneImgs[0] || null;
          const slides = Array.isArray(it.planSlides) ? it.planSlides : [];
          const ipCnt = hasBatchIPRefs && slides.length ? slides.filter((s, k) => slideUsesIp(s, k, slides.length)).length : 0;
          const styleCode = it.resolvedStyle || it.styleOverride || "";

          const coverEl = firstImg
            ? el("img", { class: "pc-xhs-dir-cover", src: localImg(firstImg.thumb || firstImg.path, 160, imgCacheKey(firstImg)), alt: "", loading: "lazy" })
            : el("div", { class: "pc-xhs-dir-cover is-ph" + (["failed", "copy_failed"].includes(it.status) ? " is-failed" : "") },
                ["generating", "planning", "copywriting", "assembling"].includes(it.status) ? "⚡"
                  : ["failed", "copy_failed"].includes(it.status) ? "!"
                  : it.status === "skipped" ? "—"
                  : `${idx + 1}`
              );

          const metaParts = [
            styleCode || "画风待定",
            `图 ${doneImgs.length}/${it.imageCount}`,
          ];
          if (hasBatchIPRefs && slides.length) metaParts.push(`🪪 IP×${ipCnt}`);
          if (postObj?.id) metaParts.push("笔记✓");

          const quickBtn = postObj?.id
            ? el("button", {
                type: "button",
                class: "icon-btn pc-xhs-dir-quick",
                title: "预览/编辑笔记",
                onClick: (e) => {
                  e.stopPropagation();
                  ctx.go("works", { tab: "posts", openPost: postObj.id });
                },
              }, "📱")
            : (!isRunning && it.status === "plan_ready" && slides.length > 0)
              ? el("button", {
                  type: "button",
                  class: "icon-btn pc-xhs-dir-quick",
                  title: "进入全屏审稿台审校与出图",
                  onClick: (e) => {
                    e.stopPropagation();
                    openReviewStudio(batchId, it.id, runnerNode);
                  },
                }, "⛶")
            : (!isRunning && (it.status === "partial" || it.status === "failed"))
              ? el("button", {
                  type: "button",
                  class: "icon-btn pc-xhs-dir-quick",
                  title: "补跑失败图片",
                  onClick: async (e) => {
                    e.stopPropagation();
                    const quickRetry = async () => {
                      if (preflightGeneratePermissions({
                        model: batch.visualConfig?.modelRef || "",
                        modelRef: batch.visualConfig?.modelRef || "",
                        items: buildTopicPermissionCheckItems(batch, it),
                        styles: catalog?.styles || [],
                        layouts: catalog?.layouts || [],
                        stacked: true,
                        actionLabel: `解锁并补跑第 ${idx + 1} 篇失败图片`,
                        onUnlocked: () => { void quickRetry(); },
                      })) {
                        return;
                      }
                      try {
                        await syncCanvasConfigToBatch();
                        await api("POST", `/api/canvas/batch/${encodeURIComponent(batchId)}/items/${encodeURIComponent(it.id)}/retry`, { stage: "images" });
                        toast(`已同步最新配置并补跑第 ${idx + 1} 篇失败图片`);
                        renderDrawer();
                      } catch (err) {
                        if (!maybeHandleGenerationPermissionError(err, {
                          stacked: true,
                          styles: catalog?.styles || [],
                          layouts: catalog?.layouts || [],
                          resolution: batch.visualConfig?.resolution || "1k",
                          actionLabel: `解锁并补跑第 ${idx + 1} 篇失败图片`,
                          onRetry: () => { void quickRetry(); },
                        })) {
                          toast(err.message);
                        }
                      }
                    };
                    await quickRetry();
                  },
                }, "↻")
              : null;

          const row = el("div", {
            class: "pc-xhs-dir-row" + (!it.enabled ? " is-disabled" : "") + (["failed", "partial", "copy_failed"].includes(it.status) ? " is-issue" : ""),
            role: "button",
            tabIndex: "0",
            title: it.status === "plan_ready" ? "点击直接进入全屏审稿台" : "点击查看本篇进度与配图",
            onClick: () => {
              if (it.status === "plan_ready" && slides.length > 0) {
                openReviewStudio(batchId, it.id, runnerNode);
                return;
              }
              drawerSelectedTopicId = it.id;
              renderDetailLevel(it);
            },
          },
            coverEl,
            el("div", { class: "pc-xhs-dir-main" },
              el("div", { class: "pc-xhs-dir-title" }, `${idx + 1}. ${it.topic}`),
              el("div", { class: "pc-xhs-dir-sub muted" }, metaParts.join(" · "))
            ),
            el("div", { class: "pc-xhs-dir-right" },
              el("span", { class: "badge " + tm.cls }, tm.label),
              quickBtn,
              el("span", { class: "pc-xhs-dir-chev muted" }, "›")
            )
          );
          row.addEventListener("keydown", (e) => {
            if (e.isComposing || e.keyCode === 229) return;
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              drawerSelectedTopicId = it.id;
              renderDetailLevel(it);
            }
          });
          listWrap.appendChild(row);
        });

        if (visibleItems.length > shown.length) {
          const rem = visibleItems.length - shown.length;
          listWrap.appendChild(el("div", { class: "row", style: { justifyContent: "center", gap: "8px", padding: "6px 0" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                drawerPageLimit += 15;
                paintDirectoryRows();
              },
            }, `展开更多（还有 ${rem} 篇）`),
            rem > 15 ? el("button", {
              type: "button",
              class: "pc-xhs-mini-link",
              onClick: () => {
                drawerPageLimit = visibleItems.length;
                paintDirectoryRows();
              },
            }, "全部展开") : null
          ));
        }
      };

      let searchBox = null;
      if (allItems.length >= 6) {
        const sIn = el("input", {
          class: "input",
          type: "search",
          "data-xhs-drawer-search": "1",
          value: drawerSearch,
          placeholder: `搜索 ${allItems.length} 篇选题标题或画风…`,
          style: { fontSize: "12px", padding: "5px 9px" },
        });
        sIn.addEventListener("input", () => {
          drawerSearch = sIn.value;
          drawerPageLimit = 15;
          paintDirectoryRows();
        });
        searchBox = sIn;
      }

      paintDirectoryRows();
      appendNodes(contentHost, filterBar, searchBox, listWrap);
      if (wasSearchFocused && searchBox) {
        searchBox.focus();
        try { searchBox.setSelectionRange(prevSearchSelStart, prevSearchSelStart); } catch {}
      }
    };

    const selectedItem = drawerSelectedTopicId ? allItems.find((it) => it.id === drawerSelectedTopicId) : null;
    if (selectedItem) {
      renderDetailLevel(selectedItem);
    } else {
      renderMasterLevel();
    }

    appendNodes(drawerBody, headerCard, contentHost);
  }

  // ==================== Recoverable Batch Banner ====================
  const DISMISSED_BANNERS_KEY = "handraw_xhs_dismissed_banners";
  function readDismissedBanners() {
    try {
      const raw = localStorage.getItem(DISMISSED_BANNERS_KEY);
      const parsed = raw ? JSON.parse(raw) : {};
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch {
      return {};
    }
  }
  function dismissBatchBanner(batch) {
    if (!batch?.id) return;
    try {
      const map = readDismissedBanners();
      map[batch.id] = `${batch.status || ""}:${batch.updatedAt || ""}`;
      const keys = Object.keys(map);
      if (keys.length > 40) {
        keys.slice(0, keys.length - 40).forEach((k) => delete map[k]);
      }
      localStorage.setItem(DISMISSED_BANNERS_KEY, JSON.stringify(map));
    } catch {}
  }
  function isBatchBannerDismissed(batch) {
    if (!batch?.id) return false;
    const map = readDismissedBanners();
    return map[batch.id] === `${batch.status || ""}:${batch.updatedAt || ""}`;
  }

  function boundIdsFirst(ids) {
    return Array.isArray(ids) && ids.length ? ids[0] : "";
  }

  function paintRecoverableBannerFromCache(bannerEl = activeBannerEl) {
    if (!bannerEl) return;
    const flavor = currentCanvasBatchFlavor();
    if (!flavor || !state.docId || !Array.isArray(cachedRecoverableItems) || !cachedRecoverableItems.length) {
      bannerEl.hidden = true;
      clear(bannerEl);
      activeBannerBatchId = "";
      return;
    }
    const items = cachedRecoverableItems.filter((it) => {
      const b = it?.batch;
      if (!b || !RECOVERABLE_PAUSED_STATUSES.has(b.status)) return false;
      if (!b.canvasId || b.canvasId !== state.docId) return false;
      const bFlavor = String(b.workflowKind || "").trim().toLowerCase() === "novel_promo" ? "novel_promo" : "xhs_batch";
      if (bFlavor !== flavor) return false;
      if (isBatchOnCurrentCanvas(b.id)) return false;
      if (isBatchBannerDismissed(b)) return false;
      return true;
    });
    if (!items.length) {
      bannerEl.hidden = true;
      clear(bannerEl);
      activeBannerBatchId = "";
      return;
    }
    // Strict single-canvas isolation: only render a batch belonging to state.docId (#986).
    const top = items[0];
    const b = top.batch;
    const st = top.stats || {};
    batchDetails.set(b.id, top);
    clear(bannerEl);
    const meta = BATCH_STATUS_META[b.status] || { label: b.status };
    activeBannerBatchId = b.id;
    bannerEl.hidden = false;
    const hideBanner = () => {
      bannerEl.hidden = true;
      clear(bannerEl);
      activeBannerBatchId = "";
    };
    const ensureBoundRunnerForCurrentCanvas = () => {
      const existing = (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === b.id);
      if (existing) return existing;
      const unbound = (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && !n.batchId);
      if (unbound) unbound.batchId = b.id;
      return unbound || null;
    };
    const isPlanReview = b.status === "paused_plan_review";
    const rightActs = el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } });
    appendNodes(rightActs,
      b.status !== "running"
        ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              const runnerNode = ensureBoundRunnerForCurrentCanvas();
              if (isPlanReview) {
                const targetItem = (b.items || []).find((it) => it.enabled !== false && it.status === "plan_ready" && !it.planApproved)
                  || (b.items || []).find((it) => it.enabled !== false && it.status === "plan_ready")
                  || null;
                await openReviewStudio(b.id, targetItem?.id || "", runnerNode);
                hideBanner();
                return;
              }
              await resumeBatch(b.id, runnerNode);
              hideBanner();
            },
          }, isPlanReview ? "👁 前往审校分镜" : "▶ 一键续跑")
        : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          ensureBoundRunnerForCurrentCanvas();
          state.activeBatchId = b.id;
          state.activePanel = "batch";
          renderDrawer();
        },
      }, "查看详情"),
      b.status !== "running"
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "永久结束该暂停批次，不再提醒续跑（已完成作品不受影响）",
            onClick: async () => {
              try {
                await api("POST", `/api/canvas/batch/${encodeURIComponent(b.id)}/cancel`);
                dismissBatchBanner(b);
                hideBanner();
                toast("已结束该批量任务");
                await checkRecoverableBatches(bannerEl);
              } catch (e) {
                toast(e?.message || "结束任务失败");
              }
            },
          }, "结束任务")
        : null,
      el("button", {
        type: "button",
        class: "icon-btn",
        "aria-label": "关闭提醒",
        title: "关闭此提醒",
        onClick: () => {
          dismissBatchBanner(b);
          hideBanner();
        },
      }, "×")
    );
    appendNodes(bannerEl,
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "badge badge-warn" }, meta.label),
        el("span", null, `「${b.title}」已完成 ${st.done || 0}/${st.enabled || 0} 篇（${st.doneImages || 0}/${st.totalImages || 0} 图）${b.pauseReason ? ` · ${b.pauseReason}` : ""}`)
      ),
      rightActs
    );
  }

  async function checkRecoverableBatches(bannerEl) {
    if (!bannerEl) return;
    activeBannerEl = bannerEl;
    try {
      const res = await api("GET", "/api/canvas/batches?recoverable=1");
      cachedRecoverableItems = Array.isArray(res?.items) ? res.items : [];
      paintRecoverableBannerFromCache(bannerEl);
    } catch {
      cachedRecoverableItems = [];
      bannerEl.hidden = true;
      clear(bannerEl);
      activeBannerBatchId = "";
    }
  }

  function handleBatchSSE(data) {
    if (data?.replan) {
      const { id, requestId, current, total } = data.replan;
      const pending = replanning.get(id);
      if (pending && pending.requestId === requestId) {
        pending.progress.lastElementChild.textContent = `正在规划第 ${current} 篇，共 ${total} 篇`;
      }
      return;
    }
    if (!data?.batch?.id) return;
    const prev = batchDetails.get(data.batch.id) || {};
    const prevDoneImgs = Number(prev.stats?.doneImages || 0);
    const nextDoneImgs = Number(data.stats?.doneImages || 0);
    const needFreshImages = nextDoneImgs > prevDoneImgs || (nextDoneImgs > 0 && !prev.images);
    batchDetails.set(data.batch.id, { ...prev, batch: data.batch, stats: data.stats });
    syncNovelGraphFromAutopilotBatch(data.batch);
    if (Array.isArray(cachedRecoverableItems)) {
      const idx = cachedRecoverableItems.findIndex((it) => it?.batch?.id === data.batch.id);
      if (RECOVERABLE_PAUSED_STATUSES.has(data.batch.status)) {
        const entry = { batch: data.batch, stats: data.stats };
        if (idx >= 0) cachedRecoverableItems[idx] = entry;
        else cachedRecoverableItems.unshift(entry);
      } else if (idx >= 0) {
        cachedRecoverableItems.splice(idx, 1);
      }
      paintRecoverableBannerFromCache();
    }
    const runnerNode = (state.graph.nodes || []).find((n) => isBatchRunnerNode(n) && n.batchId === data.batch.id) || null;
    if (!runnerNode) return;

    // Intercept circuit-breaker paused_error caused by locked asset / insufficient credits / cash (#982).
    if (data.batch.status === "paused_error" && (data.batch.pauseErrorCode || data.batch.lastErrorCode || data.batch.pauseReason)) {
      const pauseKey = `${data.batch.id}:${data.batch.updatedAt || ""}:${data.batch.pauseErrorCode || data.batch.pauseReason || ""}`;
      if (!handledPauseErrorKeys.has(pauseKey)) {
        if (maybeHandleGenerationPermissionError(data.batch, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          resolution: data.batch.visualConfig?.resolution || "1k",
          actionLabel: "解锁并恢复批跑",
          onRetry: () => { void resumeBatch(data.batch.id, runnerNode); },
        })) {
          handledPauseErrorKeys.add(pauseKey);
        }
      }
    }

    // Auto-open the Full-Screen Review Studio once when entering paused_plan_review (#307).
    if (data.batch.status === "paused_plan_review" && !activeReviewStudio && !replanning.has(data.batch.id)) {
      const autoKey = `${data.batch.id}:${data.batch.updatedAt || ""}:${data.batch.currentIndex ?? 0}`;
      if (lastAutoStudioKey !== autoKey) {
        lastAutoStudioKey = autoKey;
        const target = (data.batch.items || []).find((it) => it.enabled !== false && it.status === "plan_ready" && !it.planApproved)
          || (data.batch.items || []).find((it) => it.enabled !== false && it.status === "plan_ready");
        setTimeout(() => {
          if (!activeReviewStudio) {
            void openReviewStudio(data.batch.id, target?.id || "", runnerNode);
          }
        }, 120);
      }
    }

    clearTimeout(sseRefreshTimer);
    sseRefreshTimer = setTimeout(async () => {
      if (activeReviewStudio && activeReviewStudio.batchId === data.batch.id) {
        void activeReviewStudio.refreshFromServer({ forcePaint: false });
        return;
      }
      if (needFreshImages) {
        await refreshBatchDetail(data.batch.id, true);
      }
      if (slideReviewModalOpen) return;
      if (document.activeElement?.dataset?.xhsSlideField === "1") return;
      // renderWorkspace already updates the active drawer once cleanly (no double render!).
      renderWorkspace();
    }, 150);
  }

  return {
    renderPersonaNodeBody,
    renderTopicsNodeBody,
    renderBatchRunnerNodeBody,
    renderBatchDrawer,
    openReviewStudio,
    planDirectorScripts,
    closeReviewStudio,
    checkRecoverableBatches,
    syncRecoverBannerVisibility: () => paintRecoverableBannerFromCache(),
    handleBatchSSE,
    startOrSyncBatch,
    openAutopilotModal,
    pauseBatch,
    resumeBatch,
    cancelBatch,
    exportAllBatchPosts,
    exportLongstripBatch,
    getBatchDetail: (batchId) => batchDetails.get(batchId),
    async switchNovelStyle(batchId, novelStyle) {
      const result = await api("PATCH", `/api/canvas/batch/${encodeURIComponent(batchId)}/items`, { novelStyle });
      if (result?.batch?.id !== batchId) throw new Error("分镜画风未能同步，请重新选择");
      batchDetails.set(batchId, { ...batchDetails.get(batchId), ...result });
    },
    async refreshChapter(batchId, patch, detail) {
      const result = await api("PATCH", "/api/canvas/batch/" + encodeURIComponent(batchId) + "/chapter", patch);
      if (result?.batch?.id !== batchId) throw new Error("分镜同步未完成，请重新刷新");
      batchDetails.set(batchId, { ...detail, ...result });
      return result;
    },
    resolveTopicImages: (batchId, item) => {
      const d = batchDetails.get(batchId);
      if (!d || !item) return [];
      return resolveTopicImagesFromDetail(item, d.runs || {}, d.images || {});
    },
    refreshBatchDetail,
    renderStyleChip,
  };
}
