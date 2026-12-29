// 选题主编（选题拍板决策台 + 模拟封面 + 四维选题体检 + 封面试水 PK）(#822, #922)
import { api, clear, confirmModal, copyText, el, localImg, openURL, showStackedModal, toast } from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "../economy.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { createTextModelPicker } from "../skills-ui.js";
import { createVaultRecallController } from "../vault-recall.js";
import { NEG_REASON_TAGS, POS_REASON_TAGS } from "./topic-editor-samples.js";

const TE_TEXT_MODEL_KEY = "handraw.topicEditor.textModelRef.v1";
const TE_ACTIVE_EDITOR_KEY = "handraw.topicEditor.activeEditorId.v1";
const TE_FILTER_QUEUE_KEY = "handraw.topicEditor.filterQueue.v1";

const PLATFORM_OPTIONS = [
  { id: "xiaohongshu", label: "小红书", ratio: "3:4" },
  { id: "wechat_article", label: "公众号", ratio: "2.35:1" },
  { id: "x", label: "X / 长文", ratio: "16:9" },
  { id: "douyin", label: "抖音 / 短视频", ratio: "3:4" },
];

const TARGET_PLATFORM_SWITCH = [
  { platform: "xiaohongshu", ratio: "3:4", label: "3:4 小红书" },
  { platform: "wechat_article", ratio: "2.35:1", label: "2.35:1 公众号" },
  { platform: "x", ratio: "16:9", label: "16:9 X" },
  { platform: "douyin", ratio: "3:4", label: "3:4 抖音" },
];

const RATIO_PREVIEW_OPTIONS = [
  { id: "3:4", label: "3:4 小红书", cls: "ratio-3x4", platform: "xiaohongshu" },
  { id: "2.35:1", label: "2.35:1 公众号", cls: "ratio-235", platform: "wechat_article" },
  { id: "16:9", label: "16:9 X", cls: "ratio-16x9", platform: "x" },
];

const EXTRA_PLATFORM_LABELS = {
  wechat_gallery: "小绿书",
  wechat_channels: "视频号",
  bilibili: "B站",
  x_article: "X 长文",
  youtube: "YouTube",
  rss: "RSS",
  windvane: "每日风向标",
  video_script: "短视频口播",
  general: "通用写作",
  other: "其他",
};

const SCOPE_PLATFORM_LABELS = {
  xiaohongshu: "小红书",
  douyin: "抖音",
  wechat_article: "公众号",
  wechat_channels: "视频号",
  wechat_gallery: "小绿书",
  x_article: "X",
  x: "X",
  bilibili: "B站",
  youtube: "YouTube",
  rss: "RSS",
  windvane: "风向标",
  other: "其他",
};

const TIME_RANGE_OPTIONS = [
  { id: "", label: "不限" },
  { id: "24h", label: "近 24h" },
  { id: "3d", label: "近 3 天" },
  { id: "7d", label: "近 7 天" },
  { id: "30d", label: "近 30 天" },
];

const FILTER_SOURCE_DEFS = [
  { id: "radar", icon: "📡", label: "对标雷达", shortLabel: "对标雷达", countKey: "radar" },
  { id: "vault", icon: "🔥", label: "我的爆款库", shortLabel: "爆款库", countKey: "vault" },
  { id: "windvane", icon: "🧭", label: "每日风向标", shortLabel: "风向标", countKey: "windvane" },
  { id: "archive", icon: "🗂", label: "已购档案", shortLabel: "已购档案", countKey: "archive" },
  { id: "article", icon: "📝", label: "本地文章", shortLabel: "本地文章", countKey: "articles" },
  { id: "works", icon: "🖼️", label: "历史作品", shortLabel: "历史作品", countKey: "works" },
];

const DEFAULT_AUTO_SOURCE_IDS = ["radar", "vault", "windvane", "archive"];

const ALL_FILTER_SOURCE_IDS = FILTER_SOURCE_DEFS.map((s) => s.id);
const MAX_MULTI_PICK_ITEMS = 30;

const LIGHT_DEFS = [
  { key: "visualizable", label: "一眼可画" },
  { key: "hook3s", label: "3 秒钩子" },
  { key: "saveWorthy", label: "干货收藏欲" },
  { key: "infoGap", label: "反常识信息差" },
];

const REJECT_FEEDBACK_REASONS = [
  "太大太虚",
  "太像营销号",
  "画出来太乱",
  "和我人设不符",
];

const MODE_LABELS = {
  filter: "筛题",
  generate: "出题",
  rewrite: "整容",
};

function loadSaved(key, fallback = "") {
  try {
    return window.localStorage.getItem(key) || fallback;
  } catch {
    return fallback;
  }
}

function saveLocal(key, val) {
  try {
    if (val) window.localStorage.setItem(key, String(val));
    else window.localStorage.removeItem(key);
  } catch {}
}

function loadSessionQueue() {
  try {
    const raw = window.sessionStorage.getItem(TE_FILTER_QUEUE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((x) => x && String(x.title || "").trim()) : [];
  } catch {
    return [];
  }
}

function saveSessionQueue(queue) {
  try {
    if (Array.isArray(queue) && queue.length) {
      window.sessionStorage.setItem(TE_FILTER_QUEUE_KEY, JSON.stringify(queue.slice(0, 60)));
    } else {
      window.sessionStorage.removeItem(TE_FILTER_QUEUE_KEY);
    }
  } catch {}
}

function platformLabel(id) {
  const key = String(id || "").toLowerCase().trim();
  const hit = PLATFORM_OPTIONS.find((p) => p.id === key);
  if (hit) return hit.label;
  if (EXTRA_PLATFORM_LABELS[key]) return EXTRA_PLATFORM_LABELS[key];
  return id ? String(id) : "小红书";
}

function scopePlatformLabel(id) {
  const key = String(id || "").toLowerCase().trim();
  if (!key) return "其他";
  if (SCOPE_PLATFORM_LABELS[key]) return SCOPE_PLATFORM_LABELS[key];
  return platformLabel(key);
}

function normalizePlatformsFacet(raw) {
  const out = [];
  if (Array.isArray(raw)) {
    for (let i = 0; i < raw.length; i++) {
      const p = raw[i];
      if (!p) continue;
      const id = String(p.id || p.platform || p.name || "").trim().toLowerCase();
      if (!id) continue;
      const count = Number(p.count || 0) || 0;
      const label = p.label ? String(p.label) : scopePlatformLabel(id);
      out.push({ id, label, count });
    }
  } else if (raw && typeof raw === "object") {
    const keys = Object.keys(raw);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const id = String(k || "").trim().toLowerCase();
      if (!id) continue;
      const count = Number(raw[k] || 0) || 0;
      if (count > 0) out.push({ id, label: scopePlatformLabel(id), count });
    }
  }
  out.sort((a, b) => (b.count - a.count) || a.label.localeCompare(b.label));
  return out;
}

function normalizeNamedCountList(raw) {
  if (!Array.isArray(raw)) return [];
  const out = [];
  for (let i = 0; i < raw.length; i++) {
    const item = raw[i];
    if (typeof item === "string") {
      const name = item.trim();
      if (name) out.push({ name, count: 0 });
    } else if (item && typeof item === "object") {
      const name = String(item.name || item.label || item.id || "").trim();
      if (name) out.push({ name, count: Number(item.count || 0) || 0 });
    }
  }
  return out;
}

function normalizeRadarAccountsFacet(raw) {
  if (!Array.isArray(raw)) return [];
  const out = [];
  for (let i = 0; i < raw.length; i++) {
    const a = raw[i];
    if (!a || typeof a !== "object") continue;
    const id = String(a.id || "").trim();
    const name = String(a.name || id).trim();
    if (!id && !name) continue;
    out.push({
      id: id || name,
      name,
      platform: String(a.platform || "").trim().toLowerCase(),
      count: Number(a.count || 0) || 0,
    });
  }
  return out;
}

function itemCandidateKey(it) {
  const id = String(it?.id || "").trim();
  if (id) return `id:${id}`;
  return `t:${String(it?.title || "").trim().toLowerCase()}`;
}

function bindIMESafeSubmitShortcut(textarea, onSubmit) {
  let composing = false;
  textarea.addEventListener("compositionstart", () => { composing = true; });
  textarea.addEventListener("compositionend", () => { composing = false; });
  textarea.addEventListener("keydown", (e) => {
    if (composing || e.isComposing || e.keyCode === 229) return;
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      onSubmit();
    }
  });
}

function buildLocalPoolQuery(opts = {}) {
  const qs = new URLSearchParams();
  if (Array.isArray(opts.sources) && opts.sources.length) {
    qs.set("source", opts.sources.join(","));
  } else {
    qs.set("source", opts.source || "all");
  }
  if (Array.isArray(opts.platforms) && opts.platforms.length) {
    qs.set("platforms", opts.platforms.join(","));
  }
  if (opts.timeRange) qs.set("timeRange", String(opts.timeRange));
  if (opts.q) qs.set("q", String(opts.q).trim());
  if (opts.radarGroup) qs.set("radarGroup", String(opts.radarGroup));
  if (opts.accountId) qs.set("accountId", String(opts.accountId));
  if (opts.vaultFolder) qs.set("vaultFolder", String(opts.vaultFolder));
  if (opts.articleFolder) qs.set("articleFolder", String(opts.articleFolder));
  if (opts.onlyHot) qs.set("onlyHot", "1");
  if (opts.onlyUnread) qs.set("onlyUnread", "1");
  if (opts.preferComments) qs.set("preferComments", "1");
  if (Number(opts.minLikes || 0) > 0) qs.set("minLikes", String(Number(opts.minLikes)));
  qs.set("limit", String(opts.limit || 25));
  return qs;
}

function defaultRatioForPlatform(platform) {
  const p = String(platform || "").toLowerCase().trim();
  if (p === "wechat_article") return "2.35:1";
  if (p === "x" || p === "x_article") return "16:9";
  return "3:4";
}

function ratioClassFor(ratio) {
  if (ratio === "2.35:1") return "ratio-235";
  if (ratio === "16:9") return "ratio-16x9";
  return "ratio-3x4";
}

function formatBadgeWithIcon(icon, raw, fallback) {
  const clean = String(raw || "")
    .trim()
    .replace(/^(?:(?:[\uD83C-\uD83E][\uDC00-\uDFFF]|[\u2600-\u27BF])\uFE0F?(?:\u200D(?:[\uD83C-\uD83E][\uDC00-\uDFFF]|[\u2600-\u27BF])\uFE0F?)*)+\s*/g, "")
    .trim();
  return `${icon} ${clean || fallback}`;
}

function normalizeOutcome(raw) {
  const oc = raw?.outcome || raw?.Outcome || {};
  const rating = String(oc.rating || oc.Rating || raw?.rating || "").toLowerCase().trim();
  return {
    runId: String(raw?.runId || raw?.RunID || ""),
    title: String(raw?.title || raw?.Title || "未命名作品"),
    rating,
    patternName: String(oc.patternName || oc.PatternName || ""),
    likes: Number(oc.likes || oc.Likes || 0) || 0,
    collects: Number(oc.collects || oc.Collects || 0) || 0,
    createdAt: String(raw?.createdAt || raw?.CreatedAt || ""),
  };
}

function resolveImageModelInfo(models) {
  const defaultRef = String(models?.defaultModel || "").trim() || "site:gpt-image-2.6";
  const label = defaultRef.startsWith("site:")
    ? `网站模型 (${defaultRef.slice(5)})`
    : defaultRef;
  return { ref: defaultRef, label };
}

function createWireframeSVG(layoutKind) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 64 52");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.6");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");

  const add = (tag, attrs) => {
    const node = document.createElementNS(ns, tag);
    Object.keys(attrs).forEach((k) => node.setAttribute(k, String(attrs[k])));
    svg.appendChild(node);
  };

  const kind = String(layoutKind || "SC").toUpperCase();
  if (kind === "SB") {
    add("rect", { x: 4, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 4, width: 25, height: 20, rx: 3 });
    add("rect", { x: 4, y: 28, width: 25, height: 20, rx: 3 });
    add("rect", { x: 35, y: 28, width: 25, height: 20, rx: 3 });
    add("circle", { cx: 14, cy: 14, r: 4 });
    add("path", { d: "M42 15 L52 15 M42 11 L49 11" });
    add("path", { d: "M10 38 L22 38 M12 34 L20 34" });
    add("path", { d: "M44 35 L50 41 L55 34" });
  } else if (kind === "IG") {
    add("rect", { x: 4, y: 4, width: 56, height: 10, rx: 2.5 });
    add("rect", { x: 4, y: 18, width: 26, height: 30, rx: 3 });
    add("rect", { x: 34, y: 18, width: 26, height: 30, rx: 3 });
    add("path", { d: "M9 26 L24 26 M9 33 L21 33 M9 40 L25 40" });
    add("path", { d: "M39 26 L54 26 M39 33 L51 33 M39 40 L55 40" });
  } else {
    add("rect", { x: 4, y: 4, width: 56, height: 44, rx: 4 });
    add("circle", { cx: 22, cy: 23, r: 9 });
    add("path", { d: "M12 40 C15 33 29 33 32 40" });
    add("path", { d: "M37 16 L54 16 M37 23 L51 23 M37 30 L48 30" });
  }
  return svg;
}

function buildFallbackOutline(pick, targetPages, isComic) {
  const title = String(pick.coverTitle || "精选选题").trim();
  const angle = String(pick.angleSummary || pick.hardReason || title).trim();
  const scene = String(pick.visualScene || "").trim();
  const comments = Array.isArray(pick.commentSignals) ? pick.commentSignals.filter(Boolean) : [];
  const firstSignal = comments[0] ? `回应读者高频疑问「${comments[0]}」` : `点破与「${title}」相关的常见误区`;

  const templates = isComic
    ? [
        scene ? `${scene}，用具体冲突镜头直接抛出现实痛点` : `主角在真实日常场景中遭遇「${title}」的核心困扰，表情紧绷、道具细节明确`,
        `展示大家最常踩的错误做法，用夸张对比画面呈现「${firstSignal}」的翻车瞬间`,
        `转折切入关键解法：围绕「${angle}」呈现可立刻照做的具体动作与前后反差`,
        `收尾定格主角轻松落地的状态，画面留出清晰记忆点，呼应标题结论`,
      ]
    : [
        scene ? `${scene}；主视觉突出「${title}」的核心反差与情绪钩子` : `封面/开篇直接亮出「${title}」与核心反差结果，3 秒建立阅读动机`,
        `拆解误区：${firstSignal}，用具体对比说明为什么常规做法行不通`,
        `给出实操：围绕「${angle}」拆成 2–3 个可直接照搬的具体步骤与场景案例`,
        `行动清单：提炼成一页可收藏的避坑自检表，并抛出评论区互动问题`,
      ];

  const out = [];
  for (let i = 0; i < targetPages; i++) {
    if (i < templates.length) {
      out.push(templates[i]);
    } else {
      const extraComment = comments[i - templates.length + 1];
      out.push(
        extraComment
          ? `补充案例：围绕读者关心的「${extraComment}」展开对比说明与可复用细节`
          : `延伸拆解第 ${i + 1} 步：结合「${angle}」补充具体场景、数据或操作前后对比`
      );
    }
  }
  return out;
}

function buildArticleDraft(pick) {
  const spec = pick.recommendedSpec || {};
  const title = String(pick.coverTitle || "精选选题").trim();
  const subtitle = String(pick.coverSubtitle || "").trim();
  const outline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
  const lines = [`# ${title}`];
  if (subtitle) {
    lines.push("", `> ${subtitle}`);
  }
  lines.push("");
  if (pick.angleSummary) {
    lines.push(`**核心切入角度**：${pick.angleSummary}`, "");
  }
  if (pick.hardReason) {
    lines.push(`**选题判断依据**：${pick.hardReason}`, "");
  }
  if (Array.isArray(pick.commentSignals) && pick.commentSignals.length) {
    lines.push(`**读者高频痛点**：${pick.commentSignals.join("；")}`, "");
  }
  if (pick.visualScene) {
    lines.push(`**建议封面与配图画面**：${pick.visualScene}`, "");
  }
  const sections = outline.length ? outline : buildFallbackOutline(pick, 4, false);
  lines.push("## 建议文章结构", "");
  sections.forEach((sec, idx) => {
    lines.push(`### ${idx + 1}. ${sec}`, "", "（在此展开具体案例、数据或个人经历……）", "");
  });
  const sourceUrl = String(pick.sourceUrl || "").trim();
  if (/^https?:\/\//i.test(sourceUrl)) {
    const cleanSourceTitle = String(pick.sourceTitle || "").replace(/[\r\n\[\]]+/g, " ").replace(/\s+/g, " ").trim();
    const sourceTitle = cleanSourceTitle || "查看原文";
    lines.push(`> 参考素材：[${sourceTitle}](${sourceUrl})`, "");
  }
  return lines.join("\n").trim() + "\n";
}

function buildPreparedTopic(pick, editor, session, pkEntry, fallbackRatio) {
  const spec = pick.recommendedSpec || {};
  const layoutId = String(spec.layout || "").trim();
  const isComic = /^SB-/i.test(layoutId) || String(spec.layoutKind || "").toUpperCase() === "SB";
  const ratio = String(spec.ratio || fallbackRatio || defaultRatioForPlatform(editor?.platform) || "3:4").trim();
  const rawOutline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
  const targetPages = Math.max(1, Math.min(9, Number(spec.pageCount || rawOutline.length || (isComic ? 4 : 1))));
  const effectiveOutline = rawOutline.length > 0 ? rawOutline.slice(0, 9) : buildFallbackOutline(pick, targetPages, isComic);

  const pages = effectiveOutline.map((line, idx) => {
    const isP1 = idx === 0;
    const p1Subject = isP1 && pick.visualScene && !line.includes(pick.visualScene)
      ? `${pick.visualScene}。${line}`
      : line;
    return {
      title: isP1 ? (isComic ? `第 1 格 · ${pick.coverTitle}` : pick.coverTitle) : `第 ${idx + 1} 页`,
      subject: isP1 ? p1Subject : line,
      displayCopy: isP1 && !isComic ? [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n") : "",
      layout: layoutId,
      ratio,
    };
  });

  return {
    title: pick.coverTitle || "精选选题",
    subtitle: pick.coverSubtitle || "",
    summary: pick.angleSummary || pick.hardReason || "",
    style: String(spec.style || "").trim(),
    layout: layoutId,
    ratio,
    isComic,
    pages,
    pkCoverPath: pkEntry?.imagePath || "",
    pkThumbPath: pkEntry?.thumbPath || "",
    pkRunId: pkEntry?.runId || "",
    topicMeta: {
      editorId: editor?.id || "",
      editorName: editor?.name || "",
      editorVersion: session?.editorVersion || editor?.version || 1,
      sessionId: session?.id || "",
      pickId: pick.id || "",
      patternName: pick.matchedPattern || "",
      coverTitle: pick.coverTitle || "",
    },
  };
}

function fmtShortTime(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}-${dd} ${hh}:${mi}`;
  } catch {
    return "";
  }
}

function formatEditorVersionText(ed) {
  const v = Number(ed?.version || 1) || 1;
  const verSet = new Set([v]);
  for (const it of (Array.isArray(ed?.versions) ? ed.versions : [])) {
    const vn = Number(it?.version || 0);
    if (vn > 0) verSet.add(vn);
  }
  return verSet.size > 1 ? `正在使用 v${v} · 共 ${verSet.size} 版` : `v${v}`;
}

export function createTopicEditorController({ ctx, ensureModels, onQueueChanged, onOpenDistill } = {}) {
  const initialQueue = loadSessionQueue();
  const state = {
    initialLoading: true,
    loaded: false,
    loading: false,
    editors: [],
    templates: [],
    activeEditorId: loadSaved(TE_ACTIVE_EDITOR_KEY, ""),
    activeSamples: [],
    sessions: [],
    outcomes: [],
    currentSession: null,
    mode: initialQueue.length ? "filter" : "filter", // filter | generate | rewrite
    modeInitialized: initialQueue.length > 0,
    targetPlatform: "xiaohongshu",
    targetRatio: "3:4",
    previewRatio: "3:4",
    promptText: "",
    filterQueue: initialQueue,
    filterPasteText: "",
    filterFoldOpen: false,
    pasteOpen: false,
    autoSources: new Set(DEFAULT_AUTO_SOURCE_IDS),
    scopePlatforms: new Set(),
    scopeTimeRange: "",
    scopeRadarGroup: "",
    scopeAccountId: "",
    scopeAccountSearch: "",
    scopeVaultFolder: "",
    scopeArticleFolder: "",
    scopeOnlyHot: false,
    scopeOnlyUnread: false,
    scopeMinLikes: 0,
    scopeQuery: "",
    scopeLiveCount: null,
    scopeLiveLoading: false,
    scopeFacets: {
      platforms: [],
      radarGroups: [],
      radarAccounts: [],
      vaultFolders: [],
      articleFolders: [],
    },
    selectedVersion: 0,
    useLocalContext: true,
    preferComments: false,
    localPool: { items: [], counts: { radar: 0, vault: 0, windvane: 0, archive: 0, works: 0, articles: 0, withComments: 0 } },
    localPoolLoaded: false,
    bootstrapping: false,
    activatingTpl: "",
    bootstrapHint: "",
    bootstrapSources: new Set(["radar", "vault", "windvane", "works", "archive", "article"]),
    deciding: false,
    fixingKey: "",
    pkSelectedIds: new Set(),
    pkRunning: false,
    openOutlineIds: new Set(),
    editingPickIds: new Set(),
    historyOpen: false,
    models: null,
    textModelRef: loadSaved(TE_TEXT_MODEL_KEY, ""),
  };

  let mountHost = null;
  let scopePreviewSeq = 0;
  let scopePreviewTimer = null;
  let liveScopeEls = null;
  let activeVersionPopoverCleanup = null;

  function closeVersionPopover() {
    if (typeof activeVersionPopoverCleanup === "function") {
      const fn = activeVersionPopoverCleanup;
      activeVersionPopoverCleanup = null;
      fn();
    }
  }

  function activeEditor() {
    if (!state.editors.length) return null;
    const hit = state.editors.find((e) => e.id === state.activeEditorId);
    return hit || state.editors[0];
  }

  function getScrollHost() {
    if (!mountHost) return null;
    return mountHost.closest("main") || document.querySelector("main") || document.scrollingElement;
  }

  function buildActiveScopePayload() {
    const hasRadar = state.autoSources.has("radar");
    const hasVault = state.autoSources.has("vault");
    const hasArticle = state.autoSources.has("article");
    return {
      platforms: Array.from(state.scopePlatforms),
      timeRange: state.scopeTimeRange || "",
      query: String(state.scopeQuery || "").trim(),
      radarGroup: hasRadar ? (state.scopeRadarGroup || "") : "",
      accountId: hasRadar ? (state.scopeAccountId || "") : "",
      vaultFolder: hasVault ? (state.scopeVaultFolder || "") : "",
      articleFolder: hasArticle ? (state.scopeArticleFolder || "") : "",
      onlyHot: Boolean(state.scopeOnlyHot),
      onlyUnread: hasRadar ? Boolean(state.scopeOnlyUnread) : false,
      minLikes: Number(state.scopeMinLikes || 0) || 0,
    };
  }

  function hasNarrowingScopeFilters() {
    return (
      state.scopePlatforms.size > 0 ||
      Boolean(state.scopeTimeRange) ||
      Boolean(state.scopeRadarGroup) ||
      Boolean(state.scopeAccountId) ||
      Boolean(state.scopeVaultFolder) ||
      Boolean(state.scopeArticleFolder) ||
      Boolean(state.scopeOnlyHot) ||
      Boolean(state.scopeOnlyUnread) ||
      Boolean(state.preferComments) ||
      Boolean(String(state.scopeQuery || "").trim()) ||
      Number(state.scopeMinLikes || 0) > 0
    );
  }

  function countActiveNarrowingFilters() {
    let n = 0;
    if (state.scopePlatforms.size > 0) n++;
    if (state.scopeTimeRange) n++;
    if (state.scopeRadarGroup) n++;
    if (state.scopeAccountId) n++;
    if (state.scopeVaultFolder) n++;
    if (state.scopeArticleFolder) n++;
    if (state.scopeOnlyHot) n++;
    if (state.scopeOnlyUnread) n++;
    if (state.preferComments) n++;
    if (String(state.scopeQuery || "").trim()) n++;
    if (Number(state.scopeMinLikes || 0) > 0) n++;
    return n;
  }

  function buildScopeSummaryText() {
    const parts = [];
    const activeSrcs = FILTER_SOURCE_DEFS.filter((d) => state.autoSources.has(d.id));
    if (activeSrcs.length === FILTER_SOURCE_DEFS.length) {
      parts.push("全部来源");
    } else if (activeSrcs.length > 0) {
      parts.push(activeSrcs.map((d) => d.shortLabel).join(" + "));
    }
    if (state.scopeTimeRange) {
      const tr = TIME_RANGE_OPTIONS.find((t) => t.id === state.scopeTimeRange);
      if (tr) parts.push(tr.label);
    }
    if (state.scopePlatforms.size > 0) {
      const pList = Array.from(state.scopePlatforms).map((p) => scopePlatformLabel(p));
      if (pList.length <= 2) parts.push(pList.join(" / "));
      else parts.push(`${pList[0]} 等 ${pList.length} 平台`);
    }
    if (state.autoSources.has("radar") && state.scopeRadarGroup) {
      parts.push(`分组：${state.scopeRadarGroup}`);
    }
    if (state.autoSources.has("radar") && state.scopeAccountId) {
      const acc = state.scopeFacets.radarAccounts.find((a) => a.id === state.scopeAccountId);
      parts.push(`账号：${acc ? acc.name : state.scopeAccountId}`);
    }
    if (state.autoSources.has("vault") && state.scopeVaultFolder) {
      parts.push(`爆款夹：${state.scopeVaultFolder}`);
    }
    if (state.autoSources.has("article") && state.scopeArticleFolder) {
      parts.push(`文章夹：${state.scopeArticleFolder}`);
    }
    if (state.scopeOnlyHot) parts.push("仅高热");
    if (state.autoSources.has("radar") && state.scopeOnlyUnread) parts.push("仅未读");
    if (state.preferComments) parts.push("优先热评");
    const kw = String(state.scopeQuery || "").trim();
    if (kw) parts.push(`关键词「${kw.length > 10 ? `${kw.slice(0, 10)}…` : kw}」`);
    return parts.join(" · ");
  }

  function syncLiveScopeDOM() {
    if (!liveScopeEls) return;
    const { summaryEl, countEl, relaxBtn, filterBtn, resetBtn } = liveScopeEls;
    if (summaryEl) {
      summaryEl.textContent = buildScopeSummaryText();
    }
    if (countEl) {
      if (state.scopeLiveLoading) {
        countEl.textContent = "统计命中…";
        countEl.className = "te-scope-count-badge is-loading";
      } else if (state.scopeLiveCount === null) {
        const c = state.localPool.counts || {};
        const approx = FILTER_SOURCE_DEFS.reduce((acc, d) => acc + (state.autoSources.has(d.id) ? (c[d.countKey] || 0) : 0), 0);
        countEl.textContent = `命中 ${approx} 条`;
        countEl.className = "te-scope-count-badge" + (approx === 0 ? " is-zero" : "");
      } else if (state.scopeLiveCount === 0) {
        countEl.textContent = "当前条件命中 0 条";
        countEl.className = "te-scope-count-badge is-zero";
      } else {
        countEl.textContent = `命中 ${state.scopeLiveCount} 条`;
        countEl.className = "te-scope-count-badge";
      }
    }
    if (relaxBtn) {
      relaxBtn.hidden = !(state.scopeLiveCount === 0 && !state.scopeLiveLoading);
    }
    if (filterBtn) {
      const cnt = countActiveNarrowingFilters();
      filterBtn.textContent = cnt > 0 ? `🎛 精确筛选 (${cnt})` : "🎛 精确筛选";
      filterBtn.classList.toggle("is-active", Boolean(state.filterFoldOpen));
    }
    if (resetBtn) {
      const isDefaultSrcs =
        state.autoSources.size === DEFAULT_AUTO_SOURCE_IDS.length &&
        DEFAULT_AUTO_SOURCE_IDS.every((id) => state.autoSources.has(id));
      resetBtn.hidden = !hasNarrowingScopeFilters() && isDefaultSrcs;
    }
  }

  function resetScopeFilters({ expandAllSources = false } = {}) {
    state.autoSources = expandAllSources
      ? new Set(ALL_FILTER_SOURCE_IDS)
      : new Set(DEFAULT_AUTO_SOURCE_IDS);
    state.scopePlatforms = new Set();
    state.scopeTimeRange = "";
    state.scopeRadarGroup = "";
    state.scopeAccountId = "";
    state.scopeAccountSearch = "";
    state.scopeVaultFolder = "";
    state.scopeArticleFolder = "";
    state.scopeOnlyHot = false;
    state.scopeOnlyUnread = false;
    state.scopeMinLikes = 0;
    state.preferComments = false;
    state.scopeQuery = "";
  }

  function scheduleScopePreview(delayMs = 120) {
    clearTimeout(scopePreviewTimer);
    scopePreviewTimer = setTimeout(() => {
      void refreshScopePreview();
    }, delayMs);
  }

  async function refreshScopePreview() {
    const seq = ++scopePreviewSeq;
    state.scopeLiveLoading = true;
    syncLiveScopeDOM();
    try {
      const scope = buildActiveScopePayload();
      const res = await loadLocalPool({
        sources: Array.from(state.autoSources),
        platforms: scope.platforms,
        timeRange: scope.timeRange,
        q: scope.query,
        radarGroup: scope.radarGroup,
        accountId: scope.accountId,
        vaultFolder: scope.vaultFolder,
        articleFolder: scope.articleFolder,
        onlyHot: scope.onlyHot,
        onlyUnread: scope.onlyUnread,
        preferComments: state.preferComments,
        minLikes: scope.minLikes,
        limit: 1,
      });
      if (seq !== scopePreviewSeq) return;
      if (typeof res?.filteredTotal === "number") {
        state.scopeLiveCount = res.filteredTotal;
      } else if (Array.isArray(res?.items)) {
        state.scopeLiveCount = res.items.length;
      } else {
        state.scopeLiveCount = 0;
      }
    } catch {
      if (seq !== scopePreviewSeq) return;
    } finally {
      if (seq === scopePreviewSeq) {
        state.scopeLiveLoading = false;
        syncLiveScopeDOM();
      }
    }
  }

  async function loadLocalPool(opts = {}) {
    try {
      const qs = buildLocalPoolQuery(opts);
      const res = await api("GET", `/api/topic-editors/local-pool?${qs.toString()}`);
      const isBaselineUnfiltered =
        (!opts.source || opts.source === "all") &&
        !opts.sources &&
        !opts.q &&
        !opts.platforms?.length &&
        !opts.timeRange &&
        !opts.radarGroup &&
        !opts.accountId &&
        !opts.vaultFolder &&
        !opts.articleFolder &&
        !opts.onlyHot &&
        !opts.onlyUnread &&
        !opts.minLikes;
      if (res?.counts) {
        const prevCounts = state.localPool.counts || {};
        const nextCounts = { ...prevCounts, ...res.counts };
        const grewFromZero = Object.keys(res.counts).some(
          (k) => Number(prevCounts[k] || 0) === 0 && Number(res.counts[k] || 0) > 0
        );
        if (isBaselineUnfiltered) {
          state.localPool = {
            items: Array.isArray(res.items) ? res.items : [],
            counts: nextCounts,
          };
          state.scopeFacets = {
            platforms: normalizePlatformsFacet(res.platforms),
            radarGroups: normalizeNamedCountList(res.radarGroups),
            radarAccounts: normalizeRadarAccountsFacet(res.radarAccounts),
            vaultFolders: normalizeNamedCountList(res.vaultFolders),
            articleFolders: normalizeNamedCountList(res.articleFolders),
          };
          state.localPoolLoaded = true;
          if (!state.modeInitialized) {
            state.modeInitialized = true;
            const totalCands =
              (nextCounts.radar || 0) +
              (nextCounts.vault || 0) +
              (nextCounts.windvane || 0) +
              (nextCounts.archive || 0) +
              (nextCounts.articles || 0) +
              (nextCounts.works || 0);
            state.mode = (totalCands > 0 || state.filterQueue.length > 0) ? "filter" : "generate";
          }
        } else {
          state.localPool.counts = nextCounts;
          if (grewFromZero && mountHost && mountHost.isConnected && !state.deciding) {
            render();
          }
        }
      }
      return res;
    } catch {
      return state.localPool;
    }
  }

  async function runAutoBootstrap({ sources, hint, platform, onDone } = {}) {
    if (state.bootstrapping) return;
    state.bootstrapping = true;
    if (mountHost && mountHost.isConnected) render();
    try {
      const res = await api("POST", "/api/topic-editors/auto-bootstrap", {
        sources: Array.isArray(sources) ? sources : Array.from(state.bootstrapSources),
        hint: String(hint ?? state.bootstrapHint ?? "").trim(),
        platform: String(platform || ""),
        modelRef: state.textModelRef || "",
      });
      if (res?.editor) {
        toast(`✨ AI 已读取 ${res.scannedCount || 0} 条本地数据，生成「${res.editor.name}」并自动装入 ${(res.samples || []).length} 条样本`);
        await refreshEditorsList(res.editor.id);
        state.bootstrapHint = "";
        if (typeof onDone === "function") onDone(res.editor);
        render();
      }
    } catch (err) {
      toast(err?.message || "AI 自动生成主编失败，请重试", { type: "error" });
    } finally {
      state.bootstrapping = false;
      if (mountHost && mountHost.isConnected) render();
    }
  }

  function buildLocalDataBadges(counts) {
    const c = counts || state.localPool.counts || {};
    const badges = [
      ["radar", "📡 雷达", c.radar || 0],
      ["vault", "🔥 爆款库", c.vault || 0],
    ];
    if ((c.windvane || 0) > 0) {
      badges.push(["windvane", "🧭 每日风向标", c.windvane || 0]);
    }
    badges.push(
      ["archive", "🗂 已购档案", c.archive || 0],
      ["works", "🖼️ 作品", c.works || 0],
      ["article", "📰 本地文章", c.articles || 0]
    );
    return badges;
  }

  function buildAutoBootstrapCard({ compact = false, onDone = null } = {}) {
    const c = state.localPool.counts || {};
    const totalData =
      (c.radar || 0) +
      (c.vault || 0) +
      (c.windvane || 0) +
      (c.archive || 0) +
      (c.works || 0) +
      (c.articles || 0);

    const syncGoBtn = () => {
      const hasHint = Boolean(hintIn.value.trim());
      goBtn.disabled = state.bootstrapping || (totalData === 0 && !hasHint);
      if (state.bootstrapping) {
        goBtn.textContent = "⏳ AI 正在通读本地数据…";
      } else if (totalData > 0) {
        goBtn.textContent = "✨ AI 读取现有数据一键生成专属主编";
      } else if (hasHint) {
        goBtn.textContent = "✨ 按上方方向一键生成专属主编";
      } else {
        goBtn.textContent = "✨ 输入一句话方向即可一键生成";
      }
    };

    const hintIn = el("input", {
      class: "input",
      value: state.bootstrapHint || "",
      placeholder: totalData > 0
        ? "可选：补一句方向（留空也行，AI 会自动从你的数据里归纳赛道与口味）"
        : "输入一句话内容方向（如：小红书职场干货手绘图文），即可直接一键建档",
      onInput: () => {
        state.bootstrapHint = hintIn.value;
        syncGoBtn();
      },
    });

    const badges = buildLocalDataBadges(c);
    const srcChips = el("div", { class: "te-src-chips" },
      ...badges.map(([k, lbl, cnt]) => {
        const active = state.bootstrapSources.has(k);
        return el("button", {
          type: "button",
          class: "te-src-chip" + (active ? " is-active" : ""),
          disabled: cnt === 0,
          onClick: () => {
            if (state.bootstrapSources.has(k)) {
              if (state.bootstrapSources.size > 1) state.bootstrapSources.delete(k);
            } else {
              state.bootstrapSources.add(k);
            }
            if (mountHost && mountHost.isConnected && !compact) render();
            else {
              srcChips.querySelectorAll("button").forEach((b, idx) => {
                const key = badges[idx][0];
                b.classList.toggle("is-active", state.bootstrapSources.has(key));
              });
            }
          },
        }, `${lbl} ${cnt}`);
      })
    );

    const goBtn = el("button", {
      type: "button",
      class: "btn btn-primary" + (compact ? " btn-sm" : ""),
      onClick: async () => {
        if (state.bootstrapping) return;
        let modalLoader = null;
        if (compact) {
          goBtn.disabled = true;
          goBtn.textContent = "⏳ AI 正在通读本地数据…";
          modalLoader = createHandrawLoaderOverlay(bootCard, {
            title: "AI 正在通读你的本地素材库",
            subtitle: "自动归纳垂直赛道、挑出首批正反例，并为你生成专属主编规则",
            sealText: "生",
            inline: true,
            compact: true,
            steps: [
              { label: "扫描雷达、爆款收藏、文章与近期作品原文", durationMs: 2200 },
              { label: "提炼高频爆款母题与绝对避雷红线", durationMs: 3600 },
              { label: "装入首批正反例并生成专属主编规则卡", durationMs: 4200 },
            ],
          });
        }
        try {
          await runAutoBootstrap({ hint: hintIn.value, onDone });
        } finally {
          modalLoader?.destroy?.();
          syncGoBtn();
        }
      },
    }, "");
    syncGoBtn();

    const bootCard = el("div", { class: "te-auto-boot-card" + (compact ? " is-compact" : "") },
      el("div", { class: "te-auto-boot-head" },
        el("strong", null, "✨ 一键读取本地数据建档：让 AI 从现有素材中归纳你的专属主编"),
        el("span", { class: "te-tpl-tag" }, "推荐")
      ),
      el("p", { class: "te-auto-boot-desc" },
        totalData > 0
          ? `检测到你本地已有 ${totalData} 条真实数据（自动读取高爆发动态、爆款收藏、本地文章与近期作品），无需手写表单，一键生成主编定位、首批正反例与专属规则卡。`
          : "当前本地还没有雷达/爆款/文章/作品数据。你可以直接输入一句话内容方向让 AI 一键建档，或先启用下方官方模板。"
      ),
      srcChips,
      el("div", { class: "te-auto-boot-row" }, hintIn, goBtn)
    );
    if (state.bootstrapping) {
      createHandrawLoaderOverlay(bootCard, {
        title: "AI 正在通读你的本地素材库",
        subtitle: "自动归纳垂直赛道、挑出首批正反例，并为你生成专属主编规则",
        sealText: "生",
        inline: true,
        compact: compact,
        steps: [
          { label: "扫描雷达、爆款收藏、文章与近期作品原文", durationMs: 2200 },
          { label: "提炼高频爆款母题与绝对避雷红线", durationMs: 3600 },
          { label: "装入首批正反例并生成专属主编规则卡", durationMs: 4200 },
        ],
      });
    }
    return bootCard;
  }

  function openLocalPickerModal({ title = "从现有本地库选择一条素材", onPickSingle = null } = {}) {
    let curSrc = "all";
    let kw = "";
    let items = [];
    let latestCounts = state.localPool.counts || {};
    let loading = true;
    let isComposing = false;
    const listHost = el("div", { class: "te-picker-list" });
    const countLabel = el("span", { class: "muted", style: { fontSize: "12px" } }, "");

    let dlg = null;

    const srcLabels = {
      radar: "📡 雷达",
      vault: "🔥 爆款库",
      windvane: "🧭 每日风向标",
      archive: "🗂 档案",
      works: "🖼️ 作品",
      article: "📰 文章",
    };

    const totalInSelectedPool = () => {
      const c = latestCounts || {};
      if (curSrc === "all") {
        return (c.radar || 0) + (c.vault || 0) + (c.windvane || 0) + (c.archive || 0) + (c.works || 0) + (c.articles || 0);
      }
      if (curSrc === "article") return c.articles || 0;
      if (curSrc === "windvane") return c.windvane || 0;
      return c[curSrc] || 0;
    };

    const renderList = () => {
      clear(listHost);
      if (loading) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "正在读取本地数据…"));
        return;
      }
      if (!items.length) {
        listHost.append(el("div", { class: "muted", style: { padding: "20px", textAlign: "center" } }, "没有匹配的本地条目"));
        countLabel.textContent = "共 0 条匹配素材";
        return;
      }
      items.forEach((it) => {
        const badges = [
          el("span", { class: "te-spec-pill" }, srcLabels[it.sourceType] || it.sourceType),
          it.platform && !(it.sourceType === "windvane" && it.platform === "windvane")
            ? el("span", { class: "te-spec-pill" }, platformLabel(it.platform))
            : null,
          it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null,
          it.collects > 0 ? el("span", { class: "te-spec-pill" }, `⭐ ${it.collects}`) : null,
          it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
          it.growth24h > 0 ? el("span", { class: "te-spec-pill is-rise" }, `📈 +${it.growth24h}/24h`) : null,
          it.topComments?.length ? el("span", { class: "te-spec-pill" }, `💬 ${it.topComments.length}热评`) : null,
          it.rating === "hot" ? el("span", { class: "te-spec-pill is-hot" }, "小爆") : null,
          it.rating === "cold" ? el("span", { class: "te-spec-pill" }, "偏凉") : null,
        ].filter(Boolean);

        const pickBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            dlg?._closeSelf?.();
            onPickSingle?.(it);
          },
        }, "选用");

        listHost.append(el("div", { class: "te-picker-row" },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } }, ...badges),
            el("strong", { style: { fontSize: "12.5px", lineHeight: "1.35" } }, it.title),
            it.summary ? el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, it.summary) : null
          ),
          pickBtn
        ));
      });
      const poolTotal = totalInSelectedPool();
      if (!kw && poolTotal > items.length) {
        countLabel.textContent = `精选前 ${items.length} 条 · 可搜索全部 ${poolTotal} 条`;
      } else {
        countLabel.textContent = `共找到 ${items.length} 条可用素材`;
      }
    };

    const reload = async () => {
      loading = true;
      renderList();
      const res = await loadLocalPool({ source: curSrc, q: kw, limit: 30 });
      items = Array.isArray(res?.items) ? res.items : [];
      if (res?.counts) latestCounts = res.counts;
      loading = false;
      renderList();
    };

    const searchIn = el("input", { class: "input", placeholder: "搜索标题、作者或关键词…" });
    let tmr = null;
    const scheduleSearch = () => {
      kw = searchIn.value.trim();
      clearTimeout(tmr);
      tmr = setTimeout(() => void reload(), 200);
    };
    searchIn.addEventListener("compositionstart", () => { isComposing = true; });
    searchIn.addEventListener("compositionend", () => {
      isComposing = false;
      scheduleSearch();
    });
    searchIn.addEventListener("input", (e) => {
      if (isComposing || e.isComposing) return;
      scheduleSearch();
    });

    const tabBar = el("div", { class: "te-mode-tabs" },
      ...[
        ["all", "全部"],
        ["radar", "📡 雷达"],
        ["vault", "🔥 爆款库"],
        ["windvane", "🧭 每日风向标"],
        ["archive", "🗂 已购档案"],
        ["works", "🖼️ 作品"],
        ["article", "📰 文章"],
      ].map(([k, lbl]) => {
        const b = el("button", {
          type: "button",
          class: "te-mode-tab" + (curSrc === k ? " is-active" : ""),
          onClick: () => {
            curSrc = k;
            tabBar.querySelectorAll("button").forEach((x) => x.classList.remove("is-active"));
            b.classList.add("is-active");
            void reload();
          },
        }, lbl);
        return b;
      })
    );

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(680px, 90vw)" } },
      el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        tabBar,
        countLabel
      ),
      searchIn,
      listHost
    );

    dlg = showStackedModal(title, body, [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "关闭"),
    ]);
    void reload();
  }

  function openMultiSelectPickerModal() {
    const validModalSrcs = new Set(["radar", "vault", "windvane", "archive", "article", "works"]);
    let curSrc = "all";
    if (state.autoSources.size === 1) {
      const onlySrc = Array.from(state.autoSources)[0];
      if (validModalSrcs.has(onlySrc)) curSrc = onlySrc;
    }
    const modalPlatforms = new Set(state.scopePlatforms);
    let curTimeRange = state.scopeTimeRange || "";
    let kw = "";
    let items = [];
    let filteredTotal = 0;
    let modalPlatformFacets = state.scopeFacets.platforms.slice();
    let loading = true;
    let isComposing = false;
    let loadSeq = 0;

    // Seed selectedMap from current filterQueue
    const selectedMap = new Map();
    const titleToKey = new Map();
    for (let i = 0; i < state.filterQueue.length; i++) {
      const q = state.filterQueue[i];
      const key = itemCandidateKey(q);
      selectedMap.set(key, q);
      const nt = String(q.title || "").trim().toLowerCase();
      if (nt) titleToKey.set(nt, key);
    }

    const findSelectedKey = (it) => {
      const k = itemCandidateKey(it);
      if (selectedMap.has(k)) return k;
      const nt = String(it?.title || "").trim().toLowerCase();
      if (nt && titleToKey.has(nt) && selectedMap.has(titleToKey.get(nt))) {
        return titleToKey.get(nt);
      }
      return "";
    };

    const listHost = el("div", { class: "te-mpicker-list" });
    const platHost = el("div", { class: "te-mpicker-plat-row" });
    const statusLabel = el("span", { class: "muted", style: { fontSize: "12px" } }, "");
    let dlg = null;

    const srcLabels = {
      radar: "📡 雷达",
      self: "📡 主号",
      vault: "🔥 爆款库",
      windvane: "🧭 每日风向标",
      archive: "🗂 档案",
      works: "🖼️ 作品",
      article: "📝 文章",
    };

    const confirmBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        if (selectedMap.size === 0 && state.filterQueue.length === 0) {
          toast("请先勾选至少 1 条候选素材");
          return;
        }
        const picked = Array.from(selectedMap.values()).slice(0, MAX_MULTI_PICK_ITEMS);
        dlg?._closeSelf?.();
        if (picked.length === 0) {
          state.filterQueue = [];
          saveSessionQueue(state.filterQueue);
          if (typeof onQueueChanged === "function") onQueueChanged(0);
          toast("已清空待筛队列");
          render();
          return;
        }
        enqueueFilterCandidates(picked, { replace: true });
        toast(`已选定 ${picked.length} 条素材进入筛题队列`);
      },
    }, "");

    const syncSelectionUI = () => {
      const n = selectedMap.size;
      confirmBtn.textContent = `✓ 加入筛题队列 (已选 ${n} 条)`;
      if (loading) {
        statusLabel.textContent = `读取素材中… · 已选 ${n} / ${MAX_MULTI_PICK_ITEMS}`;
      } else {
        const totalShow = filteredTotal > items.length ? `命中 ${filteredTotal} 条（显示前 ${items.length} 条）` : `命中 ${items.length} 条`;
        statusLabel.textContent = `${totalShow} · 已选 ${n} / ${MAX_MULTI_PICK_ITEMS}`;
      }
    };

    const toggleItem = (it, rowEl, cbEl) => {
      const existingKey = findSelectedKey(it);
      if (existingKey) {
        selectedMap.delete(existingKey);
        const nt = String(it?.title || "").trim().toLowerCase();
        if (nt && titleToKey.get(nt) === existingKey) titleToKey.delete(nt);
        if (rowEl) rowEl.classList.remove("is-picked");
        if (cbEl) cbEl.checked = false;
      } else {
        if (selectedMap.size >= MAX_MULTI_PICK_ITEMS) {
          toast(`单次自选最多支持 ${MAX_MULTI_PICK_ITEMS} 条素材`);
          if (cbEl) cbEl.checked = false;
          return;
        }
        const k = itemCandidateKey(it);
        selectedMap.set(k, it);
        const nt = String(it?.title || "").trim().toLowerCase();
        if (nt) titleToKey.set(nt, k);
        if (rowEl) rowEl.classList.add("is-picked");
        if (cbEl) cbEl.checked = true;
      }
      syncSelectionUI();
    };

    const renderPlatforms = () => {
      clear(platHost);
      if (!modalPlatformFacets.length || curSrc === "windvane" || curSrc === "article" || curSrc === "works") {
        platHost.style.display = "none";
        return;
      }
      platHost.style.display = "";
      platHost.append(
        el("span", { class: "te-mpicker-mini-lbl" }, "平台："),
        el("button", {
          type: "button",
          class: "te-scope-pill" + (modalPlatforms.size === 0 ? " is-active" : ""),
          onClick: () => {
            if (modalPlatforms.size === 0) return;
            modalPlatforms.clear();
            renderPlatforms();
            void reload();
          },
        }, "不限")
      );
      modalPlatformFacets.forEach((pf) => {
        const on = modalPlatforms.has(pf.id);
        platHost.append(el("button", {
          type: "button",
          class: "te-scope-pill" + (on ? " is-active" : ""),
          onClick: () => {
            if (modalPlatforms.has(pf.id)) modalPlatforms.delete(pf.id);
            else modalPlatforms.add(pf.id);
            renderPlatforms();
            void reload();
          },
        }, pf.count > 0 ? `${pf.label} (${pf.count})` : pf.label));
      });
    };

    const rowRefs = [];

    const renderList = () => {
      const prevTop = listHost.scrollTop;
      rowRefs.length = 0;
      clear(listHost);
      if (loading) {
        listHost.append(el("div", { class: "muted", style: { padding: "24px", textAlign: "center" } }, "正在读取本地素材库…"));
        syncSelectionUI();
        return;
      }
      if (!items.length) {
        listHost.append(el("div", { class: "muted", style: { padding: "24px", textAlign: "center" } }, "当前条件下没有匹配的本地素材，可放宽平台、时间或关键词。"));
        syncSelectionUI();
        return;
      }
      items.forEach((it) => {
        const picked = Boolean(findSelectedKey(it));
        const cb = el("input", {
          type: "checkbox",
          class: "te-mpicker-cb",
          checked: picked,
          "aria-label": `选择 ${it.title || "素材"}`,
        });
        const badges = [
          el("span", { class: "te-spec-pill" }, srcLabels[it.sourceType] || it.sourceType || "素材"),
          it.platform && !(it.sourceType === "windvane" && it.platform === "windvane")
            ? el("span", { class: "te-spec-pill" }, scopePlatformLabel(it.platform))
            : null,
          it.authorName ? el("span", { class: "te-mpicker-author" }, it.authorName) : null,
          it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null,
          it.collects > 0 ? el("span", { class: "te-spec-pill" }, `⭐ ${it.collects}`) : null,
          it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
          it.growth24h > 0 ? el("span", { class: "te-spec-pill is-rise" }, `📈 +${it.growth24h}/24h`) : null,
          it.topComments?.length ? el("span", { class: "te-spec-pill" }, `💬 ${it.topComments.length}热评`) : null,
          it.rating === "hot" ? el("span", { class: "te-spec-pill is-hot" }, "小爆") : null,
          it.rating === "cold" ? el("span", { class: "te-spec-pill" }, "偏凉") : null,
        ].filter(Boolean);

        const row = el("div", {
          class: "te-mpicker-row" + (picked ? " is-picked" : ""),
          onClick: (e) => {
            if (e.target === cb) return;
            toggleItem(it, row, cb);
          },
        },
          cb,
          el("div", { class: "te-mpicker-main" },
            el("div", { class: "te-mpicker-badges" }, ...badges),
            el("div", { class: "te-mpicker-title" }, it.title || "未命名素材"),
            it.summary ? el("div", { class: "te-mpicker-snippet" }, it.summary) : null
          )
        );
        cb.addEventListener("change", () => {
          toggleItem(it, row, cb);
        });
        rowRefs.push({ it, row, cb });
        listHost.append(row);
      });
      listHost.scrollTop = prevTop;
      syncSelectionUI();
    };

    const reload = async () => {
      const seq = ++loadSeq;
      loading = true;
      renderList();
      const res = await loadLocalPool({
        source: curSrc,
        platforms: (curSrc === "windvane" || curSrc === "article" || curSrc === "works") ? [] : Array.from(modalPlatforms),
        timeRange: curTimeRange,
        q: kw,
        limit: 40,
      });
      if (seq !== loadSeq) return;
      items = Array.isArray(res?.items) ? res.items : [];
      filteredTotal = typeof res?.filteredTotal === "number" ? res.filteredTotal : items.length;
      if (!modalPlatformFacets.length && res?.platforms) {
        modalPlatformFacets = normalizePlatformsFacet(res.platforms);
        renderPlatforms();
      }
      loading = false;
      renderList();
    };

    const tabBar = el("div", { class: "te-mode-tabs" },
      ...[
        ["all", "全部"],
        ["radar", "📡 雷达"],
        ["vault", "🔥 爆款库"],
        ["windvane", "🧭 每日风向标"],
        ["archive", "🗂 档案"],
        ["article", "📝 文章"],
        ["works", "🖼️ 作品"],
      ].map(([k, lbl]) => {
        const b = el("button", {
          type: "button",
          class: "te-mode-tab" + (curSrc === k ? " is-active" : ""),
          onClick: () => {
            curSrc = k;
            tabBar.querySelectorAll("button").forEach((x) => x.classList.remove("is-active"));
            b.classList.add("is-active");
            renderPlatforms();
            void reload();
          },
        }, lbl);
        return b;
      })
    );

    const timeSeg = el("div", { class: "te-seg-group" },
      ...TIME_RANGE_OPTIONS.map((t) => {
        const b = el("button", {
          type: "button",
          class: "te-seg-btn" + (curTimeRange === t.id ? " is-active" : ""),
          onClick: () => {
            curTimeRange = t.id;
            timeSeg.querySelectorAll("button").forEach((x) => x.classList.remove("is-active"));
            b.classList.add("is-active");
            void reload();
          },
        }, t.label);
        return b;
      })
    );

    const searchIn = el("input", {
      type: "search",
      class: "input te-mpicker-search",
      placeholder: "搜索标题、摘要、作者或关键词…",
    });
    let searchTmr = null;
    const scheduleSearch = () => {
      kw = searchIn.value.trim();
      clearTimeout(searchTmr);
      searchTmr = setTimeout(() => void reload(), 220);
    };
    searchIn.addEventListener("compositionstart", () => { isComposing = true; });
    searchIn.addEventListener("compositionend", () => {
      isComposing = false;
      scheduleSearch();
    });
    searchIn.addEventListener("input", (e) => {
      if (isComposing || e.isComposing) return;
      scheduleSearch();
    });

    const selectAllPageBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        let hitLimit = false;
        for (let i = 0; i < rowRefs.length; i++) {
          const { it, row, cb } = rowRefs[i];
          if (findSelectedKey(it)) continue;
          if (selectedMap.size >= MAX_MULTI_PICK_ITEMS) {
            hitLimit = true;
            break;
          }
          const k = itemCandidateKey(it);
          selectedMap.set(k, it);
          const nt = String(it?.title || "").trim().toLowerCase();
          if (nt) titleToKey.set(nt, k);
          row.classList.add("is-picked");
          cb.checked = true;
        }
        if (hitLimit) toast(`已选满上限 ${MAX_MULTI_PICK_ITEMS} 条`);
        syncSelectionUI();
      },
    }, "全选当前页");

    const clearAllBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        selectedMap.clear();
        titleToKey.clear();
        for (let i = 0; i < rowRefs.length; i++) {
          rowRefs[i].row.classList.remove("is-picked");
          rowRefs[i].cb.checked = false;
        }
        syncSelectionUI();
      },
    }, "清空");

    renderPlatforms();

    const body = el("div", { class: "col te-mpicker-body" },
      el("div", { class: "te-mpicker-top-row" }, tabBar, timeSeg),
      platHost,
      el("div", { class: "te-mpicker-search-row" },
        searchIn,
        selectAllPageBtn,
        clearAllBtn
      ),
      el("div", { class: "te-mpicker-status-row" }, statusLabel),
      listHost
    );

    dlg = showStackedModal("📋 自选候选素材进入筛题队列", body, [
      el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "取消"),
      confirmBtn,
    ], { className: "modal-wide" });

    syncSelectionUI();
    void reload();
  }

  async function loadModels() {
    if (state.models) return state.models;
    if (typeof ensureModels === "function") {
      state.models = await ensureModels();
    } else {
      try {
        state.models = await api("GET", "/api/models");
      } catch {
        state.models = {};
      }
    }
    return state.models;
  }

  async function loadCatalogResources() {
    const tasks = [];
    if (!Array.isArray(state.styles) || !state.styles.length) {
      tasks.push(
        api("GET", "/api/resources/styles")
          .then((r) => { state.styles = Array.isArray(r?.items) ? r.items : []; })
          .catch(() => { state.styles = []; })
      );
    }
    if (!Array.isArray(state.layouts) || !state.layouts.length) {
      tasks.push(
        api("GET", "/api/resources/layouts")
          .then((r) => { state.layouts = Array.isArray(r?.items) ? r.items : []; })
          .catch(() => { state.layouts = []; })
      );
    }
    if (tasks.length) await Promise.all(tasks);
    return {
      styles: Array.isArray(state.styles) ? state.styles : [],
      layouts: Array.isArray(state.layouts) ? state.layouts : [],
    };
  }

  async function refreshEditorsList(selectId = "") {
    state.loading = true;
    try {
      const res = await api("GET", "/api/topic-editors");
      state.editors = Array.isArray(res?.editors) ? res.editors : [];
      state.templates = Array.isArray(res?.templates) ? res.templates : [];
      if (selectId && state.editors.some((e) => e.id === selectId)) {
        state.activeEditorId = selectId;
      } else if (!state.editors.some((e) => e.id === state.activeEditorId)) {
        state.activeEditorId = state.editors[0]?.id || "";
      }
      saveLocal(TE_ACTIVE_EDITOR_KEY, state.activeEditorId);
      state.loaded = true;
      if (state.activeEditorId) {
        await loadActiveEditorDetail(state.activeEditorId);
      } else {
        state.activeSamples = [];
        state.sessions = [];
        state.outcomes = [];
        state.currentSession = null;
      }
    } catch (err) {
      toast(err?.message || "加载选题主编失败");
    } finally {
      state.loading = false;
    }
  }

  async function loadActiveEditorDetail(editorId) {
    if (!editorId) return;
    try {
      const res = await api("GET", `/api/topic-editors/${encodeURIComponent(editorId)}`);
      if (res?.editor) {
        const idx = state.editors.findIndex((e) => e.id === res.editor.id);
        if (idx >= 0) state.editors[idx] = res.editor;
        else state.editors.unshift(res.editor);
        const defRatio = defaultRatioForPlatform(res.editor.platform);
        state.targetPlatform = res.editor.platform || "xiaohongshu";
        state.targetRatio = defRatio;
        state.previewRatio = defRatio;
      }
      state.activeSamples = Array.isArray(res?.samples) ? res.samples : [];
      state.sessions = Array.isArray(res?.sessions) ? res.sessions : [];
      state.outcomes = Array.isArray(res?.outcomes) ? res.outcomes : [];
      state.currentSession = state.sessions[0] || null;
      state.pkSelectedIds = new Set();
      state.editingPickIds = new Set();
      state.historyOpen = false;
      state.selectedVersion = 0;
    } catch (err) {
      toast(err?.message || "加载主编详情失败");
    }
  }

  function updateEditorInState(updated) {
    if (!updated?.id) return;
    const idx = state.editors.findIndex((e) => e.id === updated.id);
    if (idx >= 0) state.editors[idx] = updated;
    else state.editors.unshift(updated);
  }

  function enqueueFilterCandidates(items, { replace = false } = {}) {
    const arr = Array.isArray(items) ? items : [];
    const seen = new Set(replace ? [] : state.filterQueue.map((c) => String(c.title || "").trim()));
    if (replace) state.filterQueue = [];
    let added = 0;
    for (const raw of arr) {
      const title = String(raw?.title || "").trim();
      if (!title || seen.has(title)) continue;
      seen.add(title);
      state.filterQueue.push({
        id: String(raw?.id || ""),
        sourceType: String(raw?.sourceType || ""),
        title,
        summary: String(raw?.summary || "").slice(0, 260),
        fullText: String(raw?.fullText || "").slice(0, 800),
        platform: String(raw?.platform || ""),
        sourceUrl: String(raw?.sourceUrl || raw?.url || ""),
        coverUrl: String(raw?.coverUrl || raw?.image || ""),
        authorName: String(raw?.authorName || ""),
        publishedAt: String(raw?.publishedAt || ""),
        likes: Number(raw?.likes || 0) || 0,
        collects: Number(raw?.collects || 0) || 0,
        views: Number(raw?.views || 0) || 0,
        comments: Number(raw?.comments || 0) || 0,
        outlier: Number(raw?.outlier || raw?.outlierRatio || 0) || 0,
      });
      added++;
    }
    state.mode = "filter";
    state.modeInitialized = true;
    saveSessionQueue(state.filterQueue);
    if (typeof onQueueChanged === "function") onQueueChanged(state.filterQueue.length);
    if (mountHost && mountHost.isConnected) render();
    return added;
  }

  function getQueueCount() {
    return state.filterQueue.length;
  }

  // ==================== Modal: 新建 / 模板启用 ====================
  function openCreateEditorModal() {
    let createDlg = null;

    const nameIn = el("input", { class: "input", placeholder: "例如：我的小红书手绘干货主编", maxlength: 40 });
    const nicheIn = el("input", { class: "input", placeholder: "例如：职场效率 / 心理成长 / AI 工具 / 情感生活", maxlength: 60 });
    const audienceIn = el("input", { class: "input", placeholder: "例如：25-35岁想副业提效的打工人", maxlength: 60 });
    const platSel = el(
      "select",
      { class: "input" },
      ...PLATFORM_OPTIONS.map((p) => el("option", { value: p.id }, p.label))
    );
    const goalSel = el(
      "select",
      { class: "input" },
      el("option", { value: "followers" }, "涨精准粉 · 立人设"),
      el("option", { value: "traffic" }, "拉自然流量 · 引评论"),
      el("option", { value: "authority" }, "专业背书 · 收藏干货"),
      el("option", { value: "conversion" }, "高意向转化 · 咨询/成交")
    );
    const tasteIn = el("textarea", {
      class: "input",
      rows: 3,
      placeholder: "一句话写下你的选题直觉：你喜欢什么样的角度，最烦哪种套路？（可留空，稍后喂 3-5 条样本让 AI 自动提炼）",
    });

    const tplGrid = state.templates.length
      ? el(
          "div",
          { class: "col", style: { gap: "8px", marginBottom: "14px" } },
          el("strong", { style: { fontSize: "13px" } }, "⚡ 一键启用官方开箱主编模板"),
          el(
            "div",
            { class: "te-tpl-grid" },
            ...state.templates.map((tpl) => {
              const tplBtn = el(
                "button",
                {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: async () => {
                    const ok = await activateTemplate(tpl.id, tplBtn);
                    if (ok) createDlg?._closeSelf?.();
                  },
                },
                "选用此模板"
              );
              return el(
                "div",
                { class: "te-tpl-card", style: { padding: "12px" } },
                el(
                  "div",
                  { class: "te-tpl-title" },
                  el("strong", { style: { fontSize: "13.5px" } }, tpl.name),
                  el("span", { class: "te-tpl-tag" }, tpl.badge || platformLabel(tpl.platform))
                ),
                el("p", { class: "te-tpl-tagline" }, tpl.description),
                tplBtn
              );
            })
          )
        )
      : null;

    const createBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          const name = nameIn.value.trim();
          if (!name) return toast("请先给这位主编起个名字");
          createBtn.disabled = true;
          createBtn.textContent = "创建中…";
          try {
            const res = await api("POST", "/api/topic-editors", {
              name,
              platform: platSel.value,
              niche: nicheIn.value.trim(),
              audience: audienceIn.value.trim(),
              goal: goalSel.value,
              tasteProfile: tasteIn.value.trim(),
            });
            if (res?.editor) {
              createDlg?._closeSelf?.();
              toast(`已创建主编「${res.editor.name}」并同步为专属规则卡`);
              await refreshEditorsList(res.editor.id);
              render();
            }
          } catch (err) {
            toast(err?.message || "创建主编失败");
          } finally {
            createBtn.disabled = false;
            createBtn.textContent = "✓ 创建并启用";
          }
        },
      },
      "✓ 创建并启用"
    );

    const body = el(
      "div",
      { class: "col", style: { gap: "12px", maxHeight: "72vh", overflowY: "auto" } },
      buildAutoBootstrapCard({ compact: true, onDone: () => createDlg?._closeSelf?.() }),
      tplGrid,
      el("details", { class: "te-manual-fold" },
        el("summary", null, "＋ 或展开手动填写定位（仅高级自定义时使用）"),
        el("div", { class: "col", style: { gap: "10px", paddingTop: "10px" } },
          el(
            "div",
            { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "主编名称 *"), nameIn),
            el("label", { class: "col", style: { flex: "0 0 150px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "主战场平台"), platSel),
            el("label", { class: "col", style: { flex: "0 0 170px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "核心目标"), goalSel)
          ),
          el(
            "div",
            { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "垂直赛道"), nicheIn),
            el("label", { class: "col", style: { flex: "1 1 200px", gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "目标受众"), audienceIn)
          ),
          el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "我的网感与口味偏好"), tasteIn),
          el("div", { class: "te-manual-foot" }, createBtn)
        )
      )
    );

    createDlg = showStackedModal("新建 / 选用选题主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => createDlg?._closeSelf?.() }, "关闭"),
    ], { className: "modal-wide" });
  }

  async function activateTemplate(templateId, triggerBtn = null) {
    if (state.activatingTpl) return false;
    state.activatingTpl = String(templateId || "");
    const origText = triggerBtn ? triggerBtn.textContent : "";
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.textContent = "启用中…";
    }
    try {
      const res = await api("POST", "/api/topic-editors", { templateId });
      if (res?.editor) {
        toast(`已启用「${res.editor.name}」并同步为可复用的专属规则卡`);
        await refreshEditorsList(res.editor.id);
        render();
        return true;
      }
      return false;
    } catch (err) {
      toast(err?.message || "启用模板失败");
      return false;
    } finally {
      state.activatingTpl = "";
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.textContent = origText;
      }
    }
  }

  // ==================== Modal: ＋ 喂给选题主编（供雷达/爆款库/云端榜单/作品库一键调用） ====================
  async function openFeedSampleModal(prefill = {}) {
    if (!state.loaded) await refreshEditorsList();
    await loadModels();

    if (!state.editors.length) {
      const ok = await confirmModal({
        title: "还没有选题主编",
        message: "需要先启用一位官方模板主编（1 秒完成），才能把这条内容喂进样本库。现在启用「小红书避坑测评主编」吗？",
        confirmText: "立即启用并喂样本",
      });
      if (!ok) return;
      await activateTemplate("tpl_xhs_pitfall");
      if (!state.editors.length) return;
    }

    let selectedEditorId = activeEditor()?.id || state.editors[0].id;
    let isPositive = prefill.isPositive !== false;
    const selectedTags = new Set(Array.isArray(prefill.reasonTags) ? prefill.reasonTags : []);

    const edSel = el(
      "select",
      {
        class: "input",
        onChange: () => {
          selectedEditorId = edSel.value;
        },
      },
      ...state.editors.map((ed) =>
        el("option", { value: ed.id, selected: ed.id === selectedEditorId }, `${ed.name} (v${ed.version || 1})`)
      )
    );

    const titleIn = el("input", {
      class: "input",
      value: String(prefill.title || "").trim(),
      placeholder: "爆款标题或反面踩雷标题",
      maxlength: 120,
    });

    const contentIn = el("textarea", {
      class: "input",
      rows: 3,
      placeholder: "正文摘要、钩子句子或核心内容（可选）",
    }, String(prefill.content || "").trim());

    const noteIn = el("input", {
      class: "input",
      value: String(prefill.userNote || "").trim(),
      placeholder: "一句话写下你的直觉：为什么觉得它极好 / 为什么反感它？（可选）",
      maxlength: 180,
    });

    const tagsHost = el("div", { class: "te-chip-list" });
    const posBtn = el("button", { type: "button", class: "btn btn-sm" }, "👍 这是正例（我想多做这种）");
    const negBtn = el("button", { type: "button", class: "btn btn-sm" }, "👎 这是反例（帮我永久避开）");

    function renderPolarUI() {
      posBtn.className = "btn btn-sm" + (isPositive ? " btn-primary" : "");
      negBtn.className = "btn btn-sm" + (!isPositive ? " btn-primary" : "");
      clear(tagsHost);
      const pool = isPositive ? POS_REASON_TAGS : NEG_REASON_TAGS;
      pool.forEach((tag) => {
        const active = selectedTags.has(tag);
        tagsHost.append(
          el(
            "button",
            {
              type: "button",
              class: "te-quick-chip",
              style: active ? { background: "#b74227", color: "#fff", borderColor: "#b74227" } : {},
              onClick: () => {
                if (selectedTags.has(tag)) selectedTags.delete(tag);
                else selectedTags.add(tag);
                renderPolarUI();
              },
            },
            tag
          )
        );
      });
    }
    posBtn.addEventListener("click", () => {
      isPositive = true;
      selectedTags.clear();
      renderPolarUI();
    });
    negBtn.addEventListener("click", () => {
      isPositive = false;
      selectedTags.clear();
      renderPolarUI();
    });
    renderPolarUI();

    const body = el(
      "div",
      { class: "col", style: { gap: "12px", position: "relative" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "喂给哪位主编"), edSel),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        posBtn,
        negBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { marginLeft: "auto" },
          onClick: async (e) => {
            const btn = e.currentTarget;
            const t = titleIn.value.trim();
            const c = contentIn.value.trim();
            if (!t && !c) return toast("先填写标题或正文再让 AI 判断");
            btn.disabled = true;
            btn.textContent = "AI 分析中…";
            try {
              const res = await api("POST", `/api/topic-editors/${encodeURIComponent(selectedEditorId)}/samples/ai-recommend`, {
                items: [{ id: prefill.sourceId || "feed_1", sourceType: prefill.sourceType || "manual", platform: prefill.platform || "", title: t || c.slice(0, 36), summary: c.slice(0, 200), fullText: c.slice(0, 2000), likes: Number(prefill.likes || 0) || 0, collects: Number(prefill.collects || 0) || 0 }],
                maxPositive: 1,
                maxNegative: 1,
                modelRef: state.textModelRef || "",
              });
              const rec = Array.isArray(res?.recommendations) ? res.recommendations[0] : null;
              if (rec) {
                isPositive = rec.polarity !== "negative";
                selectedTags.clear();
                (rec.reasonTags || []).forEach((tg) => selectedTags.add(tg));
                if (!noteIn.value.trim() && rec.reason) noteIn.value = rec.reason;
                renderPolarUI();
                toast(isPositive ? `✨ AI 建议正例：${rec.reason}` : `⚠ AI 建议反例：${rec.reason}`);
              }
            } catch (err) {
              toast(err?.message || "AI 建议失败");
            } finally {
              btn.disabled = false;
              btn.textContent = "✨ AI 帮我判断";
            }
          },
        }, "✨ AI 帮我判断")
      ),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "样本标题 *"), titleIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "正文 / 摘要 / 钩子"), contentIn),
      el("div", { class: "col", style: { gap: "5px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "点选直觉标签（可选，AI 会自动补充基因拆解）"), tagsHost),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "补充直觉备注（可选）"), noteIn)
    );

    let feedDlg = null;
    const saveBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const title = titleIn.value.trim();
          if (!title && !prefill.viralItemId && !prefill.radarPostId && !prefill.workRunId) {
            return toast("请填写样本标题");
          }
          saveBtn.disabled = true;
          saveBtn.textContent = "正在提炼基因…";
          const loader = createHandrawLoaderOverlay(body, {
            title: "正在提炼爆款基因",
            subtitle: "拆解标题钩子、人性触发点与视觉画面潜力",
            sealText: "炼",
            compact: true,
            steps: [
              { label: "阅读样本标题与原文内容", durationMs: 1200 },
              { label: "提炼结构化基因卡并写入样本库", durationMs: 2600 },
            ],
          });
          try {
            const res = await api("POST", `/api/topic-editors/${encodeURIComponent(selectedEditorId)}/samples`, {
              isPositive,
              sourceType: prefill.sourceType || "manual",
              sourceId: prefill.sourceId || "",
              viralItemId: prefill.viralItemId || "",
              radarPostId: prefill.radarPostId || "",
              workRunId: prefill.workRunId || "",
              platform: prefill.platform || "",
              title,
              content: contentIn.value.trim(),
              sourceUrl: prefill.sourceUrl || "",
              coverPath: prefill.coverPath || "",
              coverUrl: prefill.coverUrl || "",
              reasonTags: Array.from(selectedTags),
              userNote: noteIn.value.trim(),
              modelRef: state.textModelRef || "",
            });
            loader.destroy();
            feedDlg?._closeSelf?.();
            if (res?.editor) updateEditorInState(res.editor);
            if (selectedEditorId === state.activeEditorId && res?.sample) {
              state.activeSamples = [res.sample, ...state.activeSamples];
            }
            if (res?.driftWarning) {
              toast(`已喂入样本 · ⚠️ ${res.driftWarning}`);
            } else {
              toast(isPositive ? "已喂入正例样本并提炼爆款基因卡片" : "已喂入反例样本并写入避雷库");
            }
            if (mountHost && mountHost.isConnected) render();
          } catch (err) {
            loader.destroy();
            toast(err?.message || "添加样本失败");
          } finally {
            saveBtn.disabled = false;
            saveBtn.textContent = "✓ 喂给主编并提炼基因";
          }
        },
      },
      "✓ 喂给主编并提炼基因"
    );

    feedDlg = showStackedModal("🧪 喂给选题主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => feedDlg?._closeSelf?.() }, "取消"),
      saveBtn,
    ]);
  }

  // ==================== Actions: Version Rollback / Popover ====================
  async function rollbackEditorVersion(ed, targetVer) {
    if (!ed || !targetVer || targetVer === ed.version) return;
    const ok = await confirmModal({
      title: `将 v${targetVer} 设为当前默认版本？`,
      message: `确认把「${ed.name}」的默认生效版本从 v${ed.version} 切换为历史版本 v${targetVer}？当前 v${ed.version} 快照会自动保留，随时可以再切回来。`,
      confirmText: `设为默认 (v${targetVer})`,
    });
    if (!ok) return;
    try {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/rollback`, {
        version: Number(targetVer),
      });
      if (res?.editor) {
        updateEditorInState(res.editor);
      } else {
        await loadActiveEditorDetail(ed.id);
      }
      state.selectedVersion = 0;
      toast(`已将「${ed.name}」默认版本切换为 v${targetVer}`);
      render();
    } catch (err) {
      toast(err?.message || "切换默认版本失败", { type: "error" });
    }
  }

  function openVersionPopover(triggerBtn, ed) {
    if (!triggerBtn || !ed) return;
    if (activeVersionPopoverCleanup) {
      closeVersionPopover();
      return;
    }

    const liveVer = Number(ed.version || 1) || 1;
    const activeVer = state.selectedVersion > 0 ? state.selectedVersion : liveVer;

    // Collect historical versions sorted descending, excluding liveVer
    const histMap = new Map();
    const rawVers = Array.isArray(ed.versions) ? ed.versions : [];
    for (let i = 0; i < rawVers.length; i++) {
      const v = rawVers[i];
      const vn = Number(v?.version || 0);
      if (vn > 0 && vn !== liveVer && !histMap.has(vn)) {
        histMap.set(vn, v);
      }
    }
    const histVersions = Array.from(histMap.values()).sort((a, b) => Number(b.version || 0) - Number(a.version || 0));

    const pop = el("div", { class: "te-ver-popover", role: "dialog", "aria-label": "切换主编版本" });

    const cleanup = () => {
      document.removeEventListener("pointerdown", onDocPointerDown, true);
      document.removeEventListener("keydown", onDocKeyDown);
      window.removeEventListener("resize", onViewportChange);
      window.removeEventListener("scroll", onViewportScroll, true);
      if (pop.parentNode) pop.parentNode.removeChild(pop);
      triggerBtn.setAttribute("aria-expanded", "false");
    };

    const closeSelf = () => {
      if (activeVersionPopoverCleanup === cleanup) activeVersionPopoverCleanup = null;
      cleanup();
    };

    const onDocPointerDown = (e) => {
      if (pop.contains(e.target) || triggerBtn.contains(e.target)) return;
      closeSelf();
    };
    const onDocKeyDown = (e) => {
      if (e.key === "Escape") {
        e.preventDefault();
        closeSelf();
      }
    };
    const onViewportChange = () => closeSelf();
    const onViewportScroll = (e) => {
      if (e.target && pop.contains(e.target)) return;
      closeSelf();
    };

    const livePatCount = Array.isArray(ed.patterns) ? ed.patterns.length : 0;
    const liveAntiCount = Array.isArray(ed.antiPatterns) ? ed.antiPatterns.length : 0;
    const liveNote = String(ed.lastChangelog || ed.tasteProfile || "").trim();

    const liveRow = el("button", {
      type: "button",
      class: "te-ver-row is-live" + (activeVer === liveVer ? " is-selected" : ""),
      onClick: () => {
        state.selectedVersion = 0;
        closeSelf();
        render();
      },
    },
      el("div", { class: "te-ver-row-head" },
        el("strong", null, `🟢 v${liveVer} · 当前生效`),
        el("span", { class: "te-ver-row-counts" }, `母题 ${livePatCount} · 避雷 ${liveAntiCount}`),
        activeVer === liveVer ? el("span", { class: "te-ver-using-tag" }, "✓ 使用中") : null
      ),
      liveNote ? el("div", { class: "te-ver-row-desc" }, liveNote) : null
    );

    const listEl = el("div", { class: "te-ver-popover-list" }, liveRow);

    if (histVersions.length) {
      listEl.append(el("div", { class: "te-ver-sep-label" }, `历史快照（共 ${histVersions.length} 版 · 点击无损试跑）`));
      histVersions.forEach((v) => {
        const vn = Number(v.version || 0);
        const isSelected = activeVer === vn;
        const patCnt = Array.isArray(v.patterns) ? v.patterns.length : 0;
        const antiCnt = Array.isArray(v.antiPatterns) ? v.antiPatterns.length : 0;
        const desc = String(v.changelog || v.tasteProfile || "").trim();
        const ts = fmtShortTime(v.compiledAt);

        const promoteBtn = el("button", {
          type: "button",
          class: "btn btn-sm te-ver-promote-btn",
          title: `把 v${vn} 设为默认生效版本`,
          onClick: (e) => {
            e.stopPropagation();
            closeSelf();
            void rollbackEditorVersion(ed, vn);
          },
        }, "设为默认");

        const rowWrap = el("div", {
          class: "te-ver-hist-item" + (isSelected ? " is-selected" : ""),
        },
          el("button", {
            type: "button",
            class: "te-ver-hist-main",
            onClick: () => {
              state.selectedVersion = vn;
              closeSelf();
              toast(`已切换至历史版本 v${vn} 试跑拍板（不修改当前默认版）`);
              render();
            },
          },
            el("div", { class: "te-ver-row-head" },
              el("strong", null, `v${vn}`),
              ts ? el("span", { class: "te-ver-row-time" }, ts) : null,
              el("span", { class: "te-ver-row-counts" }, `母题 ${patCnt} · 避雷 ${antiCnt}`),
              isSelected ? el("span", { class: "te-ver-using-tag is-trial" }, "试跑中") : null
            ),
            desc ? el("div", { class: "te-ver-row-desc" }, desc) : null
          ),
          promoteBtn
        );
        listEl.append(rowWrap);
      });
    } else {
      listEl.append(el("div", { class: "te-ver-empty-note" }, "暂无历史快照；在蒸馏工坊升级新版本后，旧版本会自动保留在这里供随时试跑与回滚。"));
    }

    pop.append(
      el("div", { class: "te-ver-popover-head" },
        el("strong", null, "切换主编版本"),
        el("span", { class: "muted" }, "点击历史版本可试跑对比")
      ),
      listEl
    );

    pop.style.visibility = "hidden";
    document.body.appendChild(pop);

    const rect = triggerBtn.getBoundingClientRect();
    const popRect = pop.getBoundingClientRect();
    const pad = 12;
    const left = Math.max(pad, Math.min(rect.left, window.innerWidth - popRect.width - pad));
    let top = rect.bottom + 6;
    if (top + popRect.height > window.innerHeight - pad) {
      const aboveTop = rect.top - popRect.height - 6;
      top = aboveTop >= pad ? aboveTop : Math.max(pad, window.innerHeight - popRect.height - pad);
    }
    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
    pop.style.visibility = "visible";

    triggerBtn.setAttribute("aria-expanded", "true");
    activeVersionPopoverCleanup = cleanup;
    document.addEventListener("pointerdown", onDocPointerDown, true);
    document.addEventListener("keydown", onDocKeyDown);
    window.addEventListener("resize", onViewportChange);
    window.addEventListener("scroll", onViewportScroll, true);
  }

  // ==================== Actions: Decide / FixLight / Feedback / Cover PK ====================
  async function runDecide(opts = {}) {
    const ed = activeEditor();
    if (!ed) return toast("请先启用或新建一位选题主编");

    let candidates = state.filterQueue.slice();
    if (state.mode === "filter") {
      const extraLines = String(state.filterPasteText || "")
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean);
      extraLines.forEach((line) => {
        if (!candidates.some((c) => c.title === line)) {
          candidates.push({ title: line, platform: state.targetPlatform || ed.platform });
        }
      });
      const c = state.localPool.counts || {};
      const hasAnyLocal =
        (c.radar || 0) +
        (c.vault || 0) +
        (c.windvane || 0) +
        (c.archive || 0) +
        (c.articles || 0) +
        (c.works || 0) > 0 || (state.scopeLiveCount || 0) > 0;
      if (!candidates.length && !hasAnyLocal) {
        return toast("当前本地库暂无数据，请先收藏几条爆款或点「手动贴题」粘贴候选标题");
      }
      if (!candidates.length && state.scopeLiveCount === 0 && !state.scopeLiveLoading) {
        return toast("当前筛选条件命中 0 条素材，请先点「放宽筛选」或调整筛选条件");
      }
    } else if (state.mode === "rewrite" && !state.promptText.trim()) {
      return toast("请先从本地库直接选一条，或输入一个需要整容的旧选题");
    }

    const edVer = Number(ed.version || 1) || 1;
    const wantVersion = (state.selectedVersion > 0 && state.selectedVersion !== edVer) ? state.selectedVersion : 0;
    const excludeTitles = Array.isArray(opts.excludeTitles)
      ? opts.excludeTitles.map((t) => String(t || "").trim()).filter(Boolean).slice(0, 12)
      : [];

    state.deciding = true;
    render();
    try {
      const payload = {
        mode: state.mode,
        prompt: state.promptText.trim(),
        candidates,
        autoSources: state.mode === "filter" ? Array.from(state.autoSources) : undefined,
        scope: state.mode === "filter" ? buildActiveScopePayload() : undefined,
        useLocalContext: state.mode === "generate" ? state.useLocalContext : undefined,
        preferComments: state.preferComments,
        platform: state.targetPlatform || ed.platform,
        modelRef: state.textModelRef || "",
      };
      if (wantVersion > 0) {
        payload.version = wantVersion;
      }
      if (excludeTitles.length) {
        payload.excludeTitles = excludeTitles;
      }
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/decide`, payload);
      if (res?.editor) updateEditorInState(res.editor);
      if (res?.session) {
        state.currentSession = res.session;
        state.sessions = [res.session, ...state.sessions.filter((s) => s.id !== res.session.id)].slice(0, 20);
        state.previewRatio = state.targetRatio || defaultRatioForPlatform(state.targetPlatform || ed.platform);
        state.pkSelectedIds = new Set();
        state.editingPickIds = new Set();
        state.historyOpen = false;
        if (excludeTitles.length) {
          toast("主编已避开上一批角度，重新挑出 1 主推 + 2 备选");
        } else if (wantVersion > 0) {
          toast(`已用历史版本 v${wantVersion} 完成试跑拍板`);
        } else {
          toast("主编已完成筛选与四维选题体检");
        }
      }
    } catch (err) {
      toast(err?.message || "主编决策失败");
    } finally {
      state.deciding = false;
      render();
    }
  }

  async function runFixLight(pick, lightKey) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess || !pick) return;
    const fk = `${pick.id}:${lightKey}`;
    state.fixingKey = fk;
    render();
    try {
      const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/fix-light`, {
        sessionId: sess.id,
        pickId: pick.id,
        lightKey,
        pick,
        modelRef: state.textModelRef || "",
      });
      if (res?.session) {
        state.currentSession = res.session;
        const idx = state.sessions.findIndex((s) => s.id === res.session.id);
        if (idx >= 0) state.sessions[idx] = res.session;
      }
      toast(res?.changeSummary ? `✨ 已优化达标：${res.changeSummary}` : "✨ 已针对该风险项完成一键优化");
    } catch (err) {
      toast(err?.message || "一键优化失败");
    } finally {
      state.fixingKey = "";
      render();
    }
  }

  function openRejectFeedbackModal(pick) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess || !pick) return;

    let chosenReason = REJECT_FEEDBACK_REASONS[0];
    const customIn = el("input", { class: "input", placeholder: "也可以补一句你的真实反感点（可选）", maxlength: 120 });
    const chipHost = el("div", { class: "te-chip-list" });
    const renderChips = () => {
      clear(chipHost);
      REJECT_FEEDBACK_REASONS.forEach((r) => {
        chipHost.append(
          el(
            "button",
            {
              type: "button",
              class: "te-quick-chip",
              style: chosenReason === r ? { background: "#b74227", color: "#fff", borderColor: "#b74227" } : {},
              onClick: () => {
                chosenReason = r;
                renderChips();
              },
            },
            r
          )
        );
      });
    };
    renderChips();

    const body = el(
      "div",
      { class: "col", style: { gap: "10px" } },
      el("div", { style: { fontSize: "13px", fontWeight: 600 } }, `告诉主编为什么对「${pick.coverTitle}」没感觉：`),
      chipHost,
      customIn,
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "这条否决会立刻写入你的避雷偏好记忆，下次同类选题自动靠边站。")
    );

    let rejectDlg = null;
    const submitBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const reason = [chosenReason, customIn.value.trim()].filter(Boolean).join(" · ");
          submitBtn.disabled = true;
          submitBtn.textContent = "提交中…";
          try {
            const res = await api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
              sessionId: sess.id,
              pickId: pick.id,
              action: "reject",
              title: pick.coverTitle,
              reason,
            });
            rejectDlg?._closeSelf?.();
            if (res?.editor) updateEditorInState(res.editor);
            if (res?.session) {
              state.currentSession = res.session;
              const idx = state.sessions.findIndex((s) => s.id === res.session.id);
              if (idx >= 0) state.sessions[idx] = res.session;
            }
            // Optimistically ensure the rejected pick is marked even if backend response omitted session merge
            const activePicks = allSessionPicks(state.currentSession);
            const matched = activePicks.find((x) => x.pick.id === pick.id)?.pick;
            if (matched) matched.feedback = "rejected";
            pick.feedback = "rejected";
            toast("已记入避雷偏好库，主编越来越懂你");
            render();
          } catch (err) {
            toast(err?.message || "提交反馈失败");
            submitBtn.disabled = false;
            submitBtn.textContent = "确认否决";
          }
        },
      },
      "确认否决"
    );

    rejectDlg = showStackedModal("👎 否决并教会主编", body, [
      el("button", { type: "button", class: "btn", onClick: () => rejectDlg?._closeSelf?.() }, "取消"),
      submitBtn,
    ]);
  }

  function allSessionPicks(sess) {
    if (!sess) return [];
    const out = [];
    if (sess.primaryPick) out.push({ pick: sess.primaryPick, isPrimary: true });
    if (Array.isArray(sess.alternatives)) {
      sess.alternatives.forEach((a) => out.push({ pick: a, isPrimary: false }));
    }
    return out;
  }

  async function pollRunFirstDoneImage(runId, timeoutMs = 120000) {
    const started = Date.now();
    while (Date.now() - started < timeoutMs) {
      if (!mountHost || !mountHost.isConnected) return null;
      await new Promise((r) => setTimeout(r, 2000));
      if (!mountHost || !mountHost.isConnected) return null;
      try {
        const res = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
        const run = res?.run || res;
        const imgs = Array.isArray(run?.images) ? run.images : [];
        const im = imgs[0];
        if (im && im.status === "done" && im.path) {
          return { path: im.path, thumb: im.thumb || im.path };
        }
        if (im && (im.status === "error" || im.status === "failed")) {
          throw new Error(im.error || "封面试水生图失败");
        }
      } catch (err) {
        if (String(err?.message || "").includes("失败")) throw err;
      }
    }
    throw new Error("封面试水等待超时，可稍后在「我的作品」中查看成片");
  }

  async function runCoverPK() {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!ed || !sess) return;
    const picks = allSessionPicks(sess)
      .map((x) => x.pick)
      .filter((p) => state.pkSelectedIds.has(p.id))
      .slice(0, 2);
    if (!picks.length) return toast("请先在卡片右上角勾选 1–2 个选题参与封面试水");

    await loadModels();
    const { styles: catalogStyles, layouts: catalogLayouts } = await loadCatalogResources();
    const imgModel = resolveImageModelInfo(state.models);
    const previewItems = picks.map((pick) => {
      const spec = pick.recommendedSpec || {};
      return {
        style: spec.style || "FA-002",
        layout: spec.layout || "",
      };
    });

    if (preflightGeneratePermissions({
      model: imgModel.ref,
      modelRef: imgModel.ref,
      items: previewItems,
      styles: catalogStyles,
      layouts: catalogLayouts,
      stacked: true,
      imageCount: picks.length,
      actionLabel: `生成 ${picks.length} 张 1K 试水封面`,
      onUnlocked: () => void runCoverPK(),
    })) {
      return;
    }

    state.pkRunning = true;
    render();
    let okCount = 0;
    const errors = [];
    const rawErrors = [];

    try {
      toast(`🎨 已并行提交 ${picks.length} 张 1K 封面试水（${imgModel.label}），等待显影…`);
      await Promise.all(picks.map(async (pick) => {
        try {
          const spec = pick.recommendedSpec || {};
          const ratio = spec.ratio || state.previewRatio || defaultRatioForPlatform(ed.platform);
          const layoutId = spec.layout || "";
          const isComic = /^SB-/i.test(layoutId) || String(spec.layoutKind || "").toUpperCase() === "SB";
          const themeText = pick.visualScene
            ? `${pick.coverTitle}。画面：${pick.visualScene}`
            : pick.coverTitle;
          const res = await api("POST", "/api/generate", {
            mode: "single",
            title: `封面试水 · ${pick.coverTitle}`.slice(0, 28),
            originalRequest: themeText,
            resolution: "1k",
            confirmed: true,
            items: [
              {
                theme: themeText,
                style: spec.style || "FA-002",
                layout: layoutId,
                ratio,
                text: isComic ? "" : [pick.coverTitle, pick.coverSubtitle].filter(Boolean).join("\n"),
                mode: "graphic-text",
              },
            ],
            recipe: {
              styleIds: [spec.style || "FA-002"],
              layoutId,
              ratio,
              mode: "graphic-text",
              resolution: "1k",
            },
            topicMeta: {
              editorId: ed.id,
              editorName: ed.name,
              editorVersion: sess.editorVersion || ed.version || 1,
              sessionId: sess.id,
              pickId: pick.id,
              patternName: pick.matchedPattern || "",
              isCoverPK: true,
            },
          });
          const runId = res?.run?.id || "";
          if (!runId) return;
          const imgRes = await pollRunFirstDoneImage(runId);
          if (!imgRes) return; // unmounted while polling
          const patchRes = await api(
            "PATCH",
            `/api/topic-editors/${encodeURIComponent(ed.id)}/sessions/${encodeURIComponent(sess.id)}`,
            {
              pkEntry: {
                pickId: pick.id,
                runId,
                imagePath: imgRes.path,
                thumbPath: imgRes.thumb,
                style: spec.style || "FA-002",
                layout: layoutId,
                ratio,
              },
            }
          );
          if (patchRes?.session) {
            state.currentSession = patchRes.session;
            const idx = state.sessions.findIndex((s) => s.id === patchRes.session.id);
            if (idx >= 0) state.sessions[idx] = patchRes.session;
          }
          okCount++;
          if (mountHost && mountHost.isConnected) render();
        } catch (err) {
          rawErrors.push(err);
          errors.push(err?.message || `「${pick.coverTitle}」生成失败`);
        }
      }));

      if (okCount > 0 && mountHost && mountHost.isConnected) {
        toast(`✨ 已完成 ${okCount} 张手绘封面试水，选最顺眼的一张展开整套图文吧`);
      } else if (errors.length && mountHost && mountHost.isConnected) {
        const permHandled = rawErrors.some((err) => maybeHandleGenerationPermissionError(err, {
          stacked: true,
          styles: catalogStyles,
          layouts: catalogLayouts,
          resolution: "1k",
          actionLabel: `重新生成 ${picks.length} 张试水封面`,
          onRetry: () => { void runCoverPK(); },
        }));
        if (!permHandled) {
          toast(errors[0], { type: "error" });
        }
      }
    } finally {
      state.pkRunning = false;
      if (mountHost && mountHost.isConnected) render();
    }
  }

  function fireAcceptFeedback(pick) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (ed && sess && pick) {
      api("POST", `/api/topic-editors/${encodeURIComponent(ed.id)}/feedback`, {
        sessionId: sess.id,
        pickId: pick.id,
        action: "accept",
        title: pick.coverTitle,
      }).catch(() => {});
    }
  }

  function handoffToCreate(pick, pkEntry = null) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!pick) return;
    fireAcceptFeedback(pick);
    const preparedTopic = buildPreparedTopic(pick, ed, sess, pkEntry, state.previewRatio);
    ctx?.go?.("create", { preparedTopic });
  }

  function handoffToArticle(pick) {
    const ed = activeEditor();
    if (!pick) return;
    fireAcceptFeedback(pick);
    ctx?.go?.("article", {
      mode: "notes",
      draftTitle: pick.coverTitle || "精选选题草稿",
      draftContent: buildArticleDraft(pick),
      activateDistillSkill: ed?.skillId ? { skillId: ed.skillId, role: "topic-editor", name: ed.name } : undefined,
      openAiAssistant: true,
    });
  }

  function handoffToCanvas(pick, pkEntry = null) {
    const ed = activeEditor();
    const sess = state.currentSession;
    if (!pick) return;
    fireAcceptFeedback(pick);
    const preparedTopic = buildPreparedTopic(pick, ed, sess, pkEntry, state.previewRatio);
    ctx?.go?.("canvas", { fromTopicEditor: preparedTopic });
  }

  // ==================== Renderers ====================
  function renderOutcomesStrip() {
    const list = (Array.isArray(state.outcomes) ? state.outcomes : []).map(normalizeOutcome).filter((o) => o.rating);
    if (!list.length) return null;
    const hot = list.filter((o) => o.rating === "hot").length;
    const normal = list.filter((o) => o.rating === "normal").length;
    const cold = list.filter((o) => o.rating === "cold").length;
    const winRate = Math.round(((hot + normal) / list.length) * 100);
    const ratingIcon = { hot: "🔥", normal: "👍", cold: "❄️" };

    return el(
      "div",
      { class: "te-outcomes-strip" },
      el("span", { class: "te-outcome-stat" }, `📊 实战战绩（${list.length} 篇）· 达标率 ${winRate}%`),
      el("span", null, `🔥 ${hot} 小爆 · 👍 ${normal} 正常 · ❄️ ${cold} 偏凉`),
      el(
        "div",
        { class: "te-outcome-pills" },
        ...list.slice(0, 3).map((oc) =>
          el("span", { class: "te-outcome-pill", title: `${oc.title}${oc.patternName ? ` · 母题：${oc.patternName}` : ""}` },
            `${ratingIcon[oc.rating] || "•"} ${oc.title}`
          )
        )
      )
    );
  }

  function renderSimulatedCover(pick, { isEditing = false, onToggleEdit = null } = {}) {
    const spec = pick.recommendedSpec || {};
    const ratioCls = ratioClassFor(state.previewRatio);
    const kind = String(spec.layoutKind || (/^IG-/i.test(spec.layout || "") ? "IG" : /^SB-/i.test(spec.layout || "") ? "SB" : "SC")).toUpperCase();
    const pageCnt = Number(spec.pageCount || (Array.isArray(spec.outline) ? spec.outline.length : 1) || 1);

    const titleEl = el("h4", { class: "te-sim-cover-title" }, pick.coverTitle || "未命名选题");
    const subEl = el("p", {
      class: "te-sim-cover-sub",
      style: pick.coverSubtitle ? {} : { display: "none" },
    }, pick.coverSubtitle || "");
    const sceneEl = el("div", { class: "te-sim-scene-text" }, pick.visualScene || pick.angleSummary || "手绘主视觉场景构图占位");

    const editToggleBtn = el("button", {
      type: "button",
      class: "te-inline-edit-btn" + (isEditing ? " is-active" : ""),
      title: "直接微调封面标题、副标题和主视觉画面描述",
      onClick: () => onToggleEdit?.(),
    }, isEditing ? "✓ 完成微调" : "✎ 微调文案");

    const wrapEl = el(
      "div",
      { class: "te-sim-cover-wrap" },
      el(
        "div",
        { class: `te-sim-cover ${ratioCls}` },
        el(
          "div",
          { class: "te-sim-cover-top" },
          el(
            "div",
            { class: "te-sim-cover-kicker" },
            el("span", null, kind === "SB" ? "🎬 故事首格草图" : kind === "IG" ? "📊 信息图结构草图" : "🖍️ 手绘封面预演"),
            el("span", null, state.previewRatio)
          ),
          titleEl,
          subEl
        ),
        el(
          "div",
          { class: "te-sim-sketch" },
          createWireframeSVG(kind),
          sceneEl
        )
      ),
      el(
        "div",
        { class: "te-sim-cover-foot" },
        el(
          "div",
          { class: "te-sim-spec-pills" },
          spec.layout ? el("span", { class: "te-spec-pill" }, `图型 ${spec.layout}`) : null,
          spec.style ? el("span", { class: "te-spec-pill" }, `画风 ${spec.style}`) : null,
          el("span", { class: "te-spec-pill" }, `${pageCnt} 页`)
        ),
        editToggleBtn
      )
    );

    return { wrapEl, titleEl, subEl, sceneEl, editToggleBtn };
  }

  async function openExternalSourceURL(rawUrl) {
    const u = String(rawUrl || "").trim();
    if (!/^https?:\/\//i.test(u)) return;
    try {
      await openURL(u);
    } catch {
      window.open(u, "_blank", "noopener,noreferrer");
    }
  }

  function formatSourceTypeLabel(sourceType, platform) {
    const st = String(sourceType || "").trim().toLowerCase();
    const map = {
      windvane: "🧭 每日风向标",
      radar: "📡 对标雷达",
      self: "⭐ 我的账号",
      vault: "🔥 我的爆款库",
      archive: "🗂 已购档案",
      article: "📝 本地文章",
      works: "🖼️ 历史作品",
    };
    const base = map[st] || "";
    const pKey = String(platform || "").trim().toLowerCase();
    const pLabel = pKey && !(st === "windvane" && pKey === "windvane")
      ? (SCOPE_PLATFORM_LABELS[pKey] || EXTRA_PLATFORM_LABELS[pKey] || "")
      : "";
    if (base && pLabel) return `${base} · ${pLabel}`;
    return base || pLabel || "📌 来源原帖";
  }

  function openSourcePreviewModal(item) {
    if (!item) return;
    const title = String(item.sourceTitle || item.title || item.coverTitle || "来源原帖").trim();
    const url = String(item.sourceUrl || "").trim();
    const hasHttpUrl = /^https?:\/\//i.test(url);
    const bodyText = String(item.sourceExcerpt || item.sourceSummary || "").trim();
    const author = String(item.sourceAuthor || "").trim();
    const pubAt = String(item.sourcePublishedAt || "").trim();
    const likes = Number(item.sourceLikes || 0);
    const views = Number(item.sourceViews || 0);
    const coverUrl = String(item.sourceCoverUrl || "").trim();

    const metaParts = [formatSourceTypeLabel(item.sourceType, item.sourcePlatform)];
    if (author) metaParts.push(`作者：${author}`);
    if (pubAt) {
      const shortDate = pubAt.length >= 10 ? pubAt.slice(0, 10) : pubAt;
      metaParts.push(shortDate);
    }
    if (views > 0) metaParts.push(`${views} 浏览`);
    if (likes > 0) metaParts.push(`${likes} 赞`);

    const contentNodes = [
      el("div", { class: "te-src-modal-meta" }, metaParts.join(" · ")),
      el("div", { class: "te-src-modal-title" }, title),
    ];
    if (coverUrl && (/^https?:\/\//i.test(coverUrl) || coverUrl.startsWith("/files/"))) {
      contentNodes.push(
        el("div", { class: "te-src-modal-cover" },
          el("img", { src: coverUrl, alt: title, loading: "lazy" })
        )
      );
    }
    if (bodyText) {
      contentNodes.push(el("div", { class: "te-src-modal-excerpt" }, bodyText));
    } else {
      contentNodes.push(
        el("div", { class: "te-src-modal-empty" },
          hasHttpUrl
            ? "该历史记录暂未缓存原帖正文摘录，点击下方「打开原帖」可直接查看完整内容。"
            : "该条目仅记录了原帖标题，暂无正文摘录或外部链接。"
        )
      );
    }
    if (hasHttpUrl) {
      contentNodes.push(
        el("div", { class: "te-src-modal-url" },
          el("span", { class: "muted" }, "原链接："),
          el("a", {
            href: url,
            target: "_blank",
            rel: "noopener noreferrer",
            onClick: (e) => {
              e.preventDefault();
              openExternalSourceURL(url);
            },
          }, url)
        )
      );
    }

    let dlg = null;
    const footerBtns = [];
    const copyPayload = [title, bodyText, hasHttpUrl ? url : ""].filter(Boolean).join("\n\n");
    if (copyPayload) {
      footerBtns.push(
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              await copyText(copyPayload);
              toast("已复制原帖内容");
            } catch {
              toast("复制失败");
            }
          },
        }, "📋 复制原帖")
      );
    }
    if (hasHttpUrl) {
      footerBtns.push(
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openExternalSourceURL(url),
        }, "↗ 浏览器打开原帖")
      );
    }
    footerBtns.push(
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => dlg?.close?.(),
      }, "关闭")
    );
    dlg = showStackedModal("📄 来源原帖详情", el("div", { class: "te-src-modal-body" }, ...contentNodes), footerBtns);
  }

  function buildPickSourceStrip(pick) {
    const srcTitle = String(pick?.sourceTitle || "").trim();
    const srcUrl = String(pick?.sourceUrl || "").trim();
    const hasHttpUrl = /^https?:\/\//i.test(srcUrl);
    const hasDetail = Boolean(srcTitle || hasHttpUrl || pick?.sourceExcerpt || pick?.sourceSummary);
    if (!hasDetail) return null;

    const badgeText = formatSourceTypeLabel(pick.sourceType, pick.sourcePlatform);
    const displayTitle = srcTitle || (hasHttpUrl ? srcUrl : "查看原帖摘录");
    const subBits = [];
    if (pick.sourceAuthor) subBits.push(pick.sourceAuthor);
    if (Number(pick.sourceViews || 0) > 0) subBits.push(`${pick.sourceViews} 浏览`);
    if (Number(pick.sourceLikes || 0) > 0) subBits.push(`${pick.sourceLikes} 赞`);

    const btns = [
      el("button", {
        type: "button",
        class: "te-source-btn",
        title: "在应用内查看原帖完整摘录、作者与链接",
        onClick: () => openSourcePreviewModal(pick),
      }, "📄 查看原帖"),
    ];
    if (hasHttpUrl) {
      btns.push(
        el("button", {
          type: "button",
          class: "te-source-btn is-link",
          title: `在浏览器打开原帖：${srcUrl}`,
          onClick: () => openExternalSourceURL(srcUrl),
        }, "↗ 原文")
      );
    }

    return el(
      "div",
      { class: "te-source-strip" },
      el(
        "div",
        { class: "te-source-main" },
        el("span", { class: "te-source-badge" }, badgeText),
        el("button", {
          type: "button",
          class: "te-source-title-btn",
          title: `点击查看原帖：${displayTitle}`,
          onClick: () => openSourcePreviewModal(pick),
        }, displayTitle),
        subBits.length ? el("span", { class: "te-source-meta" }, subBits.join(" · ")) : null
      ),
      el("div", { class: "te-source-acts" }, ...btns)
    );
  }

  function renderPickCard(pick, isPrimary) {
    const ed = activeEditor();
    const sess = state.currentSession;
    const pkSelected = state.pkSelectedIds.has(pick.id);
    const pkHit = (sess?.pkEntries || []).find((p) => p.pickId === pick.id && p.imagePath);
    const lights = pick.lights || {};
    const spec = pick.recommendedSpec || {};
    const outline = Array.isArray(spec.outline) ? spec.outline.map((s) => String(s || "").trim()).filter(Boolean) : [];
    const isEditing = state.editingPickIds.has(pick.id);

    const inlineEditHost = el("div", {
      class: "te-inline-edit-box",
      style: isEditing ? {} : { display: "none" },
    });

    const sim = renderSimulatedCover(pick, {
      isEditing,
      onToggleEdit: () => {
        const nowOpen = !state.editingPickIds.has(pick.id);
        if (nowOpen) state.editingPickIds.add(pick.id);
        else state.editingPickIds.delete(pick.id);
        inlineEditHost.style.display = nowOpen ? "" : "none";
        sim.editToggleBtn.classList.toggle("is-active", nowOpen);
        sim.editToggleBtn.textContent = nowOpen ? "✓ 完成微调" : "✎ 微调文案";
      },
    });

    const editTitleIn = el("input", {
      class: "input",
      value: pick.coverTitle || "",
      maxlength: 80,
      placeholder: "封面主标题",
      onInput: () => {
        pick.coverTitle = editTitleIn.value;
        sim.titleEl.textContent = pick.coverTitle.trim() || "未命名选题";
      },
    });
    const editSubIn = el("input", {
      class: "input",
      value: pick.coverSubtitle || "",
      maxlength: 120,
      placeholder: "封面副标题（可选）",
      onInput: () => {
        pick.coverSubtitle = editSubIn.value;
        sim.subEl.textContent = pick.coverSubtitle;
        sim.subEl.style.display = pick.coverSubtitle.trim() ? "" : "none";
      },
    });
    const editSceneIn = el("textarea", {
      class: "input",
      rows: 2,
      placeholder: "主视觉画面描述（越具体越容易画准）",
      onInput: () => {
        pick.visualScene = editSceneIn.value;
        sim.sceneEl.textContent = pick.visualScene.trim() || pick.angleSummary || "手绘主视觉场景构图占位";
      },
    }, pick.visualScene || "");

    inlineEditHost.append(
      el("label", null, "封面主标题", editTitleIn),
      el("label", null, "封面副标题", editSubIn),
      el("label", null, "主视觉画面", editSceneIn)
    );

    let outlineEl = null;
    if (outline.length) {
      outlineEl = el(
        "details",
        { class: "te-pick-outline", open: state.openOutlineIds.has(pick.id) },
        el("summary", null, `📑 P1–P${outline.length} 分镜大纲（展开预览）`),
        el(
          "div",
          { class: "te-pick-outline-list" },
          ...outline.map((line, i) =>
            el("div", { class: "te-pick-outline-item" },
              el("span", { class: "te-pick-outline-idx" }, `P${i + 1}`),
              el("span", null, line)
            )
          )
        )
      );
      outlineEl.addEventListener("toggle", () => {
        if (outlineEl.open) state.openOutlineIds.add(pick.id);
        else state.openOutlineIds.delete(pick.id);
      });
    }

    const effPlatform = String(sess?.platform || state.targetPlatform || ed?.platform || "xiaohongshu").toLowerCase();
    const isLongform = effPlatform === "wechat_article" || effPlatform === "x" || effPlatform === "x_article";

    const rejectBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-sm",
        title: "否决这条选题并告诉主编你的雷区",
        onClick: () => openRejectFeedbackModal(pick),
      },
      pick.feedback === "rejected" ? "已否决" : "👎 没感觉"
    );

    const actionsEl = isLongform
      ? el(
          "div",
          { class: "te-pick-actions" },
          el(
            "div",
            { class: "te-pick-actions-primary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm " + (isPrimary ? "btn-primary" : ""),
                style: { flex: 1 },
                onClick: () => handoffToArticle(pick),
              },
              "📝 送入文章工作台"
            ),
            rejectBtn
          ),
          el(
            "div",
            { class: "te-pick-actions-secondary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToCreate(pick, pkHit || null),
              },
              "🚀 先生封面图"
            )
          )
        )
      : el(
          "div",
          { class: "te-pick-actions" },
          el(
            "div",
            { class: "te-pick-actions-primary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm " + (isPrimary ? "btn-primary" : ""),
                style: { flex: 1 },
                onClick: () => handoffToCreate(pick, pkHit || null),
              },
              pkHit ? "🚀 用试水封面展开整套" : "🚀 送入生图工作台"
            ),
            rejectBtn
          ),
          el(
            "div",
            { class: "te-pick-actions-secondary" },
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToCanvas(pick, pkHit || null),
              },
              "🧩 送画布"
            ),
            el(
              "button",
              {
                type: "button",
                class: "btn btn-sm",
                style: { flex: 1 },
                onClick: () => handoffToArticle(pick),
              },
              "📝 转文章"
            )
          )
        );

    const card = el(
      "div",
      {
        class: "te-pick-card" + (isPrimary ? " is-primary" : "") + (pkSelected ? " is-pk-selected" : ""),
        style: pick.feedback === "rejected" ? { opacity: "0.52" } : {},
      },
      el(
        "div",
        { class: "te-pick-head" },
        el(
          "span",
          { class: "te-role-badge " + (isPrimary ? "is-primary" : "is-alt") },
          isPrimary
            ? formatBadgeWithIcon("🏆", pick.goalBadge, "今日唯一主推")
            : formatBadgeWithIcon("🎯", pick.goalBadge, "差异化备选")
        ),
        el(
          "button",
          {
            type: "button",
            class: "te-pk-toggle" + (pkSelected ? " is-on" : ""),
            title: "勾选 1–2 个方案，用 1K 单图低成本试水封面效果",
            onClick: () => {
              if (state.pkSelectedIds.has(pick.id)) {
                state.pkSelectedIds.delete(pick.id);
              } else {
                if (state.pkSelectedIds.size >= 2) {
                  toast("封面试水 PK 最多同时勾选 2 张，先取消一张再选");
                  return;
                }
                state.pkSelectedIds.add(pick.id);
              }
              render();
            },
          },
          pkSelected ? "✓ 已选封面试水" : "🎨 选入试水 PK"
        )
      ),
      sim.wrapEl,
      inlineEditHost,
      el(
        "div",
        { class: "te-verdict-box" },
        el("div", null, el("strong", null, "毒舌判词："), pick.hardReason || "高可视化、有明确情绪或信息落差。"),
        Array.isArray(pick.commentSignals) && pick.commentSignals.length
          ? el("div", { class: "te-comment-signals" }, `💬 热评痛点：${pick.commentSignals.join(" · ")}`)
          : null,
        pick.matchedPattern || pick.evidenceSource
          ? el(
              "div",
              { class: "te-evidence-line" },
              [pick.matchedPattern ? `命中母题：${pick.matchedPattern}` : "", pick.evidenceSource ? `依据：${pick.evidenceSource}` : ""].filter(Boolean).join(" · ")
            )
          : null,
        buildPickSourceStrip(pick)
      ),
      outlineEl,
      el(
        "div",
        { class: "te-lights-box" },
        ...LIGHT_DEFS.map((ld) => {
          const item = lights[ld.key] || { status: "green", reason: "通过" };
          const st = String(item.status || "green").toLowerCase();
          const needFix = st === "yellow" || st === "red";
          const isFixing = state.fixingKey === `${pick.id}:${ld.key}`;
          return el(
            "div",
            { class: `te-light-row is-${st}` },
            el(
              "div",
              { class: "te-light-main" },
              el("span", { class: `te-light-dot is-${st}`, title: st }),
              el("div", null,
                el("span", { class: "te-light-label" }, ld.label),
                el("span", { class: "te-light-reason" }, item.reason || (st === "green" ? "通过" : "存在风险"))
              )
            ),
            needFix
              ? el(
                  "button",
                  {
                    type: "button",
                    class: "te-fix-light-btn",
                    disabled: Boolean(state.fixingKey),
                    onClick: () => runFixLight(pick, ld.key),
                  },
                  isFixing ? "优化中…" : "✨ 一键改绿"
                )
              : null
          );
        })
      ),
      actionsEl
    );
    return card;
  }

  function renderEmptyBrief(ed) {
    const patterns = Array.isArray(ed.patterns) ? ed.patterns.slice(0, 3) : [];
    const antiPatterns = Array.isArray(ed.antiPatterns) ? ed.antiPatterns : [];
    const hotCands = (Array.isArray(state.localPool.items) ? state.localPool.items : [])
      .slice()
      .sort((a, b) => ((Number(b.outlier || 0) * 1000 + Number(b.likes || 0)) - (Number(a.outlier || 0) * 1000 + Number(a.likes || 0))))
      .slice(0, 3);

    const openDistill = () => {
      if (typeof onOpenDistill === "function") onOpenDistill(ed.id, "debug");
      else ctx?.go?.("distill", { role: "editor", id: ed.id, step: "debug" });
    };

    const outcomesStrip = renderOutcomesStrip();

    return el(
      "div",
      { class: "te-brief-card" },
      el(
        "div",
        { class: "te-brief-head" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("strong", null, "📋 主编出题底牌摘要"),
          el("span", { class: "te-ver-pill" }, formatEditorVersionText(ed))
        ),
        el("button", { type: "button", class: "btn btn-sm", onClick: openDistill }, "去蒸馏工坊调整底牌 →")
      ),
      ed.tasteProfile
        ? el("p", { class: "te-brief-taste" }, ed.tasteProfile)
        : el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "尚未填写主编品味描述，可在「蒸馏工坊」喂入 3–5 篇代表作自动提炼。"),
      outcomesStrip,
      el(
        "div",
        { class: "te-brief-grid" },
        el(
          "div",
          { class: "te-brief-section" },
          el("span", { class: "te-brief-section-title" }, `🎯 常胜母题公式 (${patterns.length})`),
          patterns.length
            ? el("div", { class: "col", style: { gap: "7px" } },
                ...patterns.map((p) =>
                  el("div", { class: "te-brief-pattern" },
                    el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", marginBottom: "3px" } },
                      el("strong", null, p.name || "未命名母题"),
                      p.preferredLayout || p.pageRange
                        ? el("span", { class: "te-spec-pill" }, [p.preferredLayout, p.pageRange].filter(Boolean).join(" · "))
                        : null
                    ),
                    p.formula ? el("div", null, p.formula) : null
                  )
                )
              )
            : el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无沉淀母题，点击上方「让主编拍板」或喂入样本后自动生成。")
        ),
        el(
          "div",
          { class: "te-brief-section" },
          el("span", { class: "te-brief-section-title" }, `🚫 避雷红线 (${antiPatterns.length})`),
          antiPatterns.length
            ? el("div", { class: "te-chip-list" },
                ...antiPatterns.map((ap) => el("span", { class: "te-brief-anti-chip" }, `✕ ${ap}`))
              )
            : el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无避雷红线；拍板后点「👎 没感觉」会自动沉淀你的专属雷区。")
        )
      ),
      hotCands.length
        ? el(
            "div",
            { class: "te-brief-section" },
            el("span", { class: "te-brief-section-title" }, "🔥 本地素材库热度前 3（一键送入筛题或整容）"),
            el(
              "div",
              { class: "te-hot-list" },
              ...hotCands.map((it) =>
                el("div", { class: "te-hot-row" },
                  el("div", { class: "te-hot-row-info" },
                    el("span", { class: "te-hot-row-title", title: it.title }, it.title),
                    el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                      it.platform ? el("span", { class: "te-spec-pill" }, platformLabel(it.platform)) : null,
                      it.outlier >= 1.8 ? el("span", { class: "te-spec-pill is-hot" }, `🔥 ${it.outlier}×`) : null,
                      it.likes > 0 ? el("span", { class: "te-spec-pill" }, `👍 ${it.likes}`) : null
                    )
                  ),
                  el("div", { class: "row", style: { gap: "5px", flexShrink: 0 } },
                    el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: () => {
                        enqueueFilterCandidates([it]);
                        toast("已加入待筛队列，点击「让主编拍板」即可筛选");
                      },
                    }, "加入筛题"),
                    el("button", {
                      type: "button",
                      class: "btn btn-sm",
                      onClick: () => {
                        state.mode = "rewrite";
                        state.modeInitialized = true;
                        state.promptText = it.summary ? `${it.title}\n（背景：${it.summary}）` : it.title;
                        render();
                      },
                    }, "旧题整容")
                  )
                )
              )
            )
          )
        : null
    );
  }

  function renderResultsStage() {
    const sess = state.currentSession;
    if (!sess) return null;

    const picks = allSessionPicks(sess);
    const pkEntries = Array.isArray(sess.pkEntries) ? sess.pkEntries : [];
    const rejected = Array.isArray(sess.rejected) ? sess.rejected : [];
    const imgModel = resolveImageModelInfo(state.models);

    const historyToggleBtn = state.sessions.length > 1
      ? el(
          "button",
          {
            type: "button",
            class: "btn btn-sm" + (state.historyOpen ? " is-active" : ""),
            onClick: () => {
              state.historyOpen = !state.historyOpen;
              render();
            },
          },
          state.historyOpen ? `收起历史拍板 (${state.sessions.length})` : `🕘 历史拍板 (${state.sessions.length})`
        )
      : null;

    const historyDrawer = state.historyOpen && state.sessions.length > 1
      ? el(
          "div",
          { class: "te-history-drawer" },
          ...state.sessions.map((s) => {
            const hasPk = Array.isArray(s.pkEntries) && s.pkEntries.some((p) => p.imagePath);
            const active = s.id === sess.id;
            return el(
              "button",
              {
                type: "button",
                class: "te-history-item" + (active ? " is-active" : ""),
                onClick: () => {
                  state.currentSession = s;
                  const sessRatio = s.primaryPick?.recommendedSpec?.ratio || defaultRatioForPlatform(s.platform || activeEditor()?.platform);
                  if (sessRatio) state.previewRatio = sessRatio;
                  state.pkSelectedIds = new Set();
                  state.editingPickIds = new Set();
                  state.historyOpen = false;
                  render();
                },
              },
              el(
                "div",
                { class: "te-history-item-main" },
                el("span", { class: "te-spec-pill" }, MODE_LABELS[s.mode] || s.mode || "拍板"),
                s.editorVersion > 0 ? el("span", { class: "te-spec-pill te-hist-ver-pill" }, `v${s.editorVersion}`) : null,
                el("span", { class: "te-history-title" }, s.primaryPick?.coverTitle || s.inputSummary || "未命名拍板")
              ),
              el(
                "div",
                { class: "te-history-meta" },
                hasPk ? el("span", { class: "te-spec-pill is-hot" }, "🎨 含试水图") : null,
                el("span", null, fmtShortTime(s.createdAt))
              )
            );
          })
        )
      : null;

    const pkBar =
      state.pkSelectedIds.size > 0
        ? el(
            "div",
            { class: "te-pk-bar" },
            el(
              "div",
              { class: "col", style: { gap: "3px" } },
              el("strong", { style: { fontSize: "13.5px", color: "#92400e" } }, `🎨 封面试水 PK：已勾选 ${state.pkSelectedIds.size} 张候选封面`),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "并行生成 1K 单图封面（不展开全套），先看哪张手绘封面最想点开，再一键展开全套。"),
              el("span", { class: "te-pk-cost-note" }, `当前出图模型：${imgModel.label} · 预计消耗 ${state.pkSelectedIds.size} 张 1K 单图额度`)
            ),
            el(
              "button",
              {
                type: "button",
                class: "btn btn-primary btn-sm",
                disabled: state.pkRunning,
                onClick: runCoverPK,
              },
              state.pkRunning ? "正在并行渲染 1K 试水封面…" : `🎨 并行画封面试水 (${state.pkSelectedIds.size} 张 1K)`
            )
          )
        : null;

    let pkLoaderHost = null;
    if (state.pkRunning) {
      pkLoaderHost = el("div", { class: "te-pk-loader-host" });
      createHandrawLoaderOverlay(pkLoaderHost, {
        title: `正在并行绘制 ${Math.max(1, state.pkSelectedIds.size)} 张 1K 试水封面`,
        subtitle: `使用 ${imgModel.label} 低成本试水封面视觉，完成后自动并排对比`,
        sealText: "画",
        inline: true,
        compact: true,
        steps: [
          { label: "并行提交 1K 单图封面生图任务", durationMs: 1600 },
          { label: "等待封面渲染显影并保存对比记录", durationMs: 6000 },
        ],
      });
    }

    const pkStage = pkEntries.length
      ? el(
          "div",
          { class: "col", style: { gap: "8px" } },
          el("strong", { style: { fontSize: "14px" } }, "🖼️ 真实手绘封面 PK 对比（点击胜出封面一键展开整套图文）"),
          el(
            "div",
            { class: "te-pk-grid" },
            ...pkEntries.map((entry) => {
              const matchedPick = picks.find((x) => x.pick.id === entry.pickId)?.pick;
              return el(
                "div",
                { class: "te-pk-card" },
                el(
                  "div",
                  { class: "te-pk-img-box" },
                  entry.imagePath
                    ? el("img", { src: localImg(entry.imagePath), alt: matchedPick?.coverTitle || "封面试水成片" })
                    : "等待图片显影…"
                ),
                el("strong", { style: { fontSize: "13px" } }, matchedPick?.coverTitle || entry.pickId),
                matchedPick
                  ? el(
                      "button",
                      {
                        type: "button",
                        class: "btn btn-primary btn-sm",
                        onClick: () => handoffToCreate(matchedPick, entry),
                      },
                      "🚀 以这张封面展开整套图文"
                    )
                  : null
              );
            })
          )
        )
      : null;

    const rejectedDrawer = rejected.length
      ? el(
          "details",
          { class: "te-rejected-box" },
          el("summary", null, `❌ 主编已帮你毙掉 ${rejected.length} 条踩雷选题（展开查看避坑原因）`),
          el(
            "div",
            { class: "te-rejected-list" },
            ...rejected.map((rej) => {
              const rejUrl = String(rej.sourceUrl || "").trim();
              const hasRejUrl = /^https?:\/\//i.test(rejUrl);
              const hasRejDetail = Boolean(hasRejUrl || rej.sourceExcerpt || rej.sourceSummary);
              return el(
                "div",
                { class: "te-rejected-item" },
                el(
                  "div",
                  { class: "te-rejected-head" },
                  el("strong", { style: { color: "#8f3122" } }, `✕ ${rej.title}`),
                  hasRejDetail
                    ? el(
                        "div",
                        { class: "te-source-acts" },
                        el("button", {
                          type: "button",
                          class: "te-source-btn",
                          title: "查看被淘汰的原帖摘录",
                          onClick: () => openSourcePreviewModal(rej),
                        }, "📄 原帖"),
                        hasRejUrl
                          ? el("button", {
                              type: "button",
                              class: "te-source-btn is-link",
                              title: `在浏览器打开原帖：${rejUrl}`,
                              onClick: () => openExternalSourceURL(rejUrl),
                            }, "↗ 原文")
                          : null
                      )
                    : null
                ),
                el("div", null, rej.reason),
                rej.hitRule ? el("div", { class: "muted", style: { fontSize: "11.5px" } }, `命中避雷：${rej.hitRule}`) : null
              );
            })
          )
        )
      : null;

    const ed = activeEditor();
    const sessVer = Number(sess.editorVersion || 0);
    const liveVer = Number(ed?.version || 1) || 1;
    const isHistSess = sessVer > 0 && sessVer !== liveVer;

    const ratioSeg = el(
      "div",
      { class: "te-seg-group te-preview-ratio-seg", role: "group", "aria-label": "模拟封面预览画幅" },
      ...RATIO_PREVIEW_OPTIONS.map((r) =>
        el(
          "button",
          {
            type: "button",
            class: "te-seg-btn" + (r.id === state.previewRatio ? " is-active" : ""),
            title: `预览画幅：${r.label}`,
            onClick: () => {
              if (state.previewRatio === r.id) return;
              state.previewRatio = r.id;
              render();
            },
          },
          r.id
        )
      )
    );

    const rerollBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-sm te-reroll-btn",
        disabled: state.deciding,
        title: "避开当前这批标题，直接让主编换一批新角度",
        onClick: () => {
          const excludeTitles = picks
            .map((x) => String(x?.pick?.coverTitle || "").trim())
            .filter(Boolean);
          void runDecide({ excludeTitles });
        },
      },
      state.deciding ? "换批中…" : "↻ 换一批角度"
    );

    return el(
      "div",
      { class: "te-results-stage" },
      renderOutcomesStrip(),
      el(
        "div",
        { class: "te-results-head" },
        el(
          "div",
          { class: "te-gut-prompt" },
          "👀「如果你现在刷手机，你会点开哪张？」",
          sessVer > 0
            ? el("span", {
                class: "te-sess-ver-badge" + (isHistSess ? " is-hist" : ""),
                title: isHistSess ? `本次拍板使用历史版本 v${sessVer} 试跑` : `本次拍板使用主编版本 v${sessVer}`,
              }, `v${sessVer}`)
            : null
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          rerollBtn,
          ratioSeg,
          historyToggleBtn
        )
      ),
      historyDrawer,
      pkBar,
      pkLoaderHost,
      el("div", { class: "te-picks-grid" }, ...picks.map((x) => renderPickCard(x.pick, x.isPrimary))),
      pkStage,
      rejectedDrawer
    );
  }

  function renderOnboarding() {
    return el(
      "div",
      { class: "te-onboarding" },
      el(
        "div",
        { class: "te-onboarding-head" },
        el(
          "div",
          null,
          el("h2", null, "🎯 你的私人选题主编"),
          el("p", null, "不再手写一堆表单。直接让 AI 读取你现有的雷达、爆款库、本地文章、已购档案和作品，一键生成专属主编与可编辑规则卡 —— 每次只给你 1 个主推 + 2 个差异化备选，自带模拟手绘封面和四维选题体检。")
        ),
        el(
          "button",
          { type: "button", class: "btn btn-sm", onClick: openCreateEditorModal },
          "手动创建"
        )
      ),
      buildAutoBootstrapCard({ compact: false }),
      el("div", { class: "te-tpl-section-title" }, "或直接启用开箱官方主编模板"),
      el(
        "div",
        { class: "te-tpl-grid" },
        ...state.templates.map((tpl) => {
          const btn = el(
            "button",
            {
              type: "button",
              class: "btn btn-sm",
              style: { marginTop: "auto" },
              onClick: () => void activateTemplate(tpl.id, btn),
            },
            "选用这位主编"
          );
          return el(
            "div",
            { class: "te-tpl-card" },
            el(
              "div",
              { class: "te-tpl-title" },
              el("strong", null, tpl.name),
              el("span", { class: "te-tpl-tag" }, tpl.badge || platformLabel(tpl.platform))
            ),
            el("p", { class: "te-tpl-tagline" }, tpl.description),
            el(
              "div",
              { class: "te-tpl-rules" },
              ...(tpl.patterns || []).slice(0, 2).map((p) => el("div", null, `• ${p.name}：${p.formula}`)),
              tpl.antiPatterns && tpl.antiPatterns[0]
                ? el("div", { class: "te-tpl-anti" }, `✕ 避雷：${tpl.antiPatterns[0]}`)
                : null
            ),
            btn
          );
        })
      )
    );
  }

  function render() {
    if (!mountHost || !mountHost.isConnected) return;
    closeVersionPopover();
    liveScopeEls = null;
    const scrollHost = getScrollHost();
    const prevScrollTop = scrollHost ? scrollHost.scrollTop : 0;

    clear(mountHost);

    const wrap = el("div", { class: "te-root" });
    if (state.initialLoading || (state.loading && !state.loaded)) {
      wrap.append(
        el("div", {
          class: "card col",
          style: { padding: "36px 24px", alignItems: "center", justifyContent: "center", gap: "8px", textAlign: "center" },
          role: "status",
          "aria-live": "polite",
        },
          el("span", { class: "dot-pulse", "aria-hidden": "true" }),
          el("strong", { style: { fontSize: "14px" } }, "正在唤醒你的选题主编与本地素材池…"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "正在同步主编画像、爆款雷达与旧藏样本")
        )
      );
      mountHost.append(wrap);
      return;
    }

    if (!state.editors.length) {
      wrap.append(renderOnboarding());
      mountHost.append(wrap);
      if (scrollHost && prevScrollTop > 0) scrollHost.scrollTop = prevScrollTop;
      return;
    }

    const ed = activeEditor();
    const liveVer = Number(ed.version || 1) || 1;
    const isTrialVersion = state.selectedVersion > 0 && state.selectedVersion !== liveVer;

    const editorSel = el(
      "select",
      {
        class: "input te-editor-select",
        onChange: async () => {
          state.activeEditorId = editorSel.value;
          state.selectedVersion = 0;
          saveLocal(TE_ACTIVE_EDITOR_KEY, state.activeEditorId);
          await loadActiveEditorDetail(state.activeEditorId);
          render();
        },
      },
      ...state.editors.map((item) =>
        el("option", { value: item.id, selected: item.id === ed.id }, `${item.name} · ${platformLabel(item.platform)}`)
      )
    );

    const verTriggerBtn = el("button", {
      type: "button",
      class: "te-ver-trigger" + (isTrialVersion ? " is-trial" : ""),
      "aria-haspopup": "dialog",
      "aria-expanded": "false",
      title: isTrialVersion
        ? `当前正在试跑历史版本 v${state.selectedVersion}，点击切换或设为默认`
        : (ed.skillId ? `已同步专属规则：${ed.skillId}（点击切换或试跑历史版本）` : "点击切换或试跑历史版本"),
      onClick: () => openVersionPopover(verTriggerBtn, ed),
    }, isTrialVersion ? `v${state.selectedVersion} · 历史试跑 ▾` : `v${liveVer} · 当前生效 ▾`);

    const trialBannerPill = isTrialVersion
      ? el("span", { class: "te-ver-trial-pill" },
          el("span", null, `正用历史版本 v${state.selectedVersion} 拍板`),
          el("button", {
            type: "button",
            class: "te-ver-trial-back",
            onClick: () => {
              state.selectedVersion = 0;
              render();
            },
          }, `切回最新 v${liveVer}`)
        )
      : null;

    const modelPicker = state.models
      ? createTextModelPicker(state.models, state.textModelRef, "text", (v) => {
          state.textModelRef = v || "";
          saveLocal(TE_TEXT_MODEL_KEY, state.textModelRef);
        }, { allowEmpty: true, compact: true })
      : null;

    const totalSamples = (ed.positiveCount || 0) + (ed.negativeCount || 0) || state.activeSamples.length;
    const needUpgrade = (ed.feedbackSinceCompile || 0) >= 3;
    const topBar = el(
      "div",
      { class: "te-topbar" },
      el(
        "div",
        { class: "te-topbar-left" },
        editorSel,
        verTriggerBtn,
        trialBannerPill,
        el("button", { type: "button", class: "btn btn-sm", onClick: openCreateEditorModal }, "＋ 新建主编")
      ),
      el(
        "div",
        { class: "te-topbar-right" },
        modelPicker ? modelPicker.el : null,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (needUpgrade ? " te-upgrade-btn" : ""),
          title: "前往独立「⚗️ 蒸馏工坊」调教该主编：喂正反例、对比历史版本、查看规则变化",
          onClick: () => {
            if (typeof onOpenDistill === "function") {
              onOpenDistill(ed.id, "debug");
            } else if (ctx?.go) {
              ctx.go("distill", { role: "editor", id: ed.id, step: "debug" });
            }
          },
        }, needUpgrade
          ? `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条 · 可升级）`
          : `⚗️ 去蒸馏工坊调教（已学 ${totalSamples} 条）`)
      )
    );

    // Decision Panel
    const modeTabs = el(
      "div",
      { class: "te-mode-tabs", role: "tablist" },
      ...[
        { id: "filter", label: `🔍 从素材库筛题${state.filterQueue.length ? ` (${state.filterQueue.length})` : ""}` },
        { id: "generate", label: "💡 直接帮我出题" },
        { id: "rewrite", label: "🩺 旧题整容" },
      ].map((m) =>
        el(
          "button",
          {
            type: "button",
            role: "tab",
            class: "te-mode-tab" + (state.mode === m.id ? " is-active" : ""),
            "aria-selected": String(state.mode === m.id),
            onClick: () => {
              state.mode = m.id;
              state.modeInitialized = true;
              render();
              if (m.id === "filter" && state.scopeLiveCount === null) {
                scheduleScopePreview(0);
              }
            },
          },
          m.label
        )
      )
    );

    const targetRatioSwitch = el(
      "div",
      { class: "te-ratio-switch", role: "group", "aria-label": "目标平台与画幅" },
      el("span", null, "目标平台："),
      ...TARGET_PLATFORM_SWITCH.map((opt) =>
        el(
          "button",
          {
            type: "button",
            class: "te-ratio-btn" + (state.targetPlatform === opt.platform ? " is-active" : ""),
            onClick: () => {
              state.targetPlatform = opt.platform;
              state.targetRatio = opt.ratio;
              if (!state.currentSession) state.previewRatio = opt.ratio;
              render();
            },
          },
          opt.label
        )
      )
    );

    const inputArea = el("div", { class: "col", style: { gap: "8px" } });
    if (state.mode === "filter") {
      const c = state.localPool.counts || {};
      const facets = state.scopeFacets || {};

      if (state.filterQueue.length) {
        inputArea.append(
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontSize: "12.5px", fontWeight: 600 } }, `已选定 ${state.filterQueue.length} 条具体素材进入筛题队列：`),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                state.filterQueue = [];
                saveSessionQueue(state.filterQueue);
                if (typeof onQueueChanged === "function") onQueueChanged(0);
                render();
              },
            }, "清空队列")
          ),
          el("div", { class: "te-queue-chips" },
            ...state.filterQueue.map((item, idx) =>
              el("span", { class: "te-queue-chip", title: item.title },
                el("span", null, item.title),
                el("button", {
                  type: "button",
                  title: "移出",
                  onClick: () => {
                    state.filterQueue.splice(idx, 1);
                    saveSessionQueue(state.filterQueue);
                    if (typeof onQueueChanged === "function") onQueueChanged(state.filterQueue.length);
                    render();
                  },
                }, "×")
              )
            )
          )
        );
      }

      // 1-Line Scope Summary Strip
      const summaryEl = el("span", { class: "te-scope-tags" }, buildScopeSummaryText());
      const countEl = el("span", { class: "te-scope-count-badge" }, "");
      const relaxBtn = el("button", {
        type: "button",
        class: "te-scope-relax-btn",
        hidden: true,
        onClick: () => {
          resetScopeFilters({ expandAllSources: true });
          render();
          scheduleScopePreview(0);
        },
      }, "放宽筛选");

      const activeNarrowCnt = countActiveNarrowingFilters();
      const filterBtn = el("button", {
        type: "button",
        class: "btn btn-sm te-scope-act-btn" + (state.filterFoldOpen ? " is-active" : ""),
        onClick: () => {
          state.filterFoldOpen = !state.filterFoldOpen;
          render();
        },
      }, activeNarrowCnt > 0 ? `🎛 精确筛选 (${activeNarrowCnt})` : "🎛 精确筛选");

      const pickItemsBtn = el("button", {
        type: "button",
        class: "btn btn-sm te-scope-act-btn",
        onClick: () => openMultiSelectPickerModal(),
      }, "📋 自选具体条目");

      const pasteToggleBtn = el("button", {
        type: "button",
        class: "btn btn-sm te-scope-act-btn" + (state.pasteOpen ? " is-active" : ""),
        onClick: () => {
          state.pasteOpen = !state.pasteOpen;
          render();
        },
      }, state.filterPasteText.trim() ? "✍️ 手动贴题 (已填)" : "✍️ 手动贴题");

      liveScopeEls = { summaryEl, countEl, relaxBtn, filterBtn };
      syncLiveScopeDOM();

      const scopeStrip = el(
        "div",
        { class: "te-scope-strip" + (state.filterQueue.length ? " is-subtle" : "") },
        el("div", { class: "te-scope-summary-main" }, summaryEl, countEl, relaxBtn),
        el("div", { class: "te-scope-actions" }, filterBtn, pickItemsBtn, pasteToggleBtn)
      );
      inputArea.append(scopeStrip);

      // Expandable Precision Filter Panel
      if (state.filterFoldOpen) {
        const panel = el("div", { class: "te-scope-panel" });

        // Row 1: Data Sources (all 6)
        const allSourcesSelected = ALL_FILTER_SOURCE_IDS.every((id) => state.autoSources.has(id));
        panel.append(
          el("div", { class: "te-filter-row" },
            el("span", { class: "te-filter-label" }, "数据来源"),
            el("div", { class: "te-filter-chips" },
              ...FILTER_SOURCE_DEFS.map((src) => {
                const cnt = c[src.countKey] || 0;
                const on = state.autoSources.has(src.id);
                return el("button", {
                  type: "button",
                  class: "te-scope-pill" + (on ? " is-active" : ""),
                  onClick: () => {
                    if (state.autoSources.has(src.id)) {
                      if (state.autoSources.size <= 1) {
                        toast("至少保留 1 个素材来源");
                        return;
                      }
                      state.autoSources.delete(src.id);
                      if (src.id === "radar") {
                        state.scopeRadarGroup = "";
                        state.scopeAccountId = "";
                        state.scopeAccountSearch = "";
                        state.scopeOnlyUnread = false;
                      } else if (src.id === "vault") {
                        state.scopeVaultFolder = "";
                      } else if (src.id === "article") {
                        state.scopeArticleFolder = "";
                      }
                    } else {
                      state.autoSources.add(src.id);
                    }
                    render();
                    scheduleScopePreview(60);
                  },
                }, `${src.icon} ${src.label} (${cnt})`);
              }),
              el("button", {
                type: "button",
                class: "te-scope-pill is-ghost" + (allSourcesSelected ? " is-active" : ""),
                onClick: () => {
                  state.autoSources = new Set(ALL_FILTER_SOURCE_IDS);
                  render();
                  scheduleScopePreview(60);
                },
              }, "全部来源")
            )
          )
        );

        // Row 2: Platforms
        const platList = Array.isArray(facets.platforms) ? facets.platforms : [];
        if (platList.length > 0) {
          panel.append(
            el("div", { class: "te-filter-row" },
              el("span", { class: "te-filter-label" }, "内容平台"),
              el("div", { class: "te-filter-chips" },
                el("button", {
                  type: "button",
                  class: "te-scope-pill" + (state.scopePlatforms.size === 0 ? " is-active" : ""),
                  onClick: () => {
                    if (state.scopePlatforms.size === 0) return;
                    state.scopePlatforms.clear();
                    render();
                    scheduleScopePreview(60);
                  },
                }, "不限平台"),
                ...platList.map((pf) => {
                  const on = state.scopePlatforms.has(pf.id);
                  return el("button", {
                    type: "button",
                    class: "te-scope-pill" + (on ? " is-active" : ""),
                    onClick: () => {
                      if (state.scopePlatforms.has(pf.id)) state.scopePlatforms.delete(pf.id);
                      else state.scopePlatforms.add(pf.id);
                      render();
                      scheduleScopePreview(60);
                    },
                  }, pf.count > 0 ? `${pf.label} (${pf.count})` : pf.label);
                })
              )
            )
          );
        }

        // Row 3: Time Range
        panel.append(
          el("div", { class: "te-filter-row" },
            el("span", { class: "te-filter-label" }, "时间范围"),
            el("div", { class: "te-seg-group" },
              ...TIME_RANGE_OPTIONS.map((tr) =>
                el("button", {
                  type: "button",
                  class: "te-seg-btn" + (state.scopeTimeRange === tr.id ? " is-active" : ""),
                  onClick: () => {
                    if (state.scopeTimeRange === tr.id) return;
                    state.scopeTimeRange = tr.id;
                    render();
                    scheduleScopePreview(60);
                  },
                }, tr.label)
              )
            )
          )
        );

        // Row 4a: Radar Groups (dynamic)
        const rGroups = Array.isArray(facets.radarGroups) ? facets.radarGroups : [];
        if (state.autoSources.has("radar") && rGroups.length > 0) {
          panel.append(
            el("div", { class: "te-filter-row" },
              el("span", { class: "te-filter-label" }, "雷达分组"),
              el("div", { class: "te-filter-chips" },
                el("button", {
                  type: "button",
                  class: "te-scope-pill" + (!state.scopeRadarGroup ? " is-active" : ""),
                  onClick: () => {
                    state.scopeRadarGroup = "";
                    render();
                    scheduleScopePreview(60);
                  },
                }, "全部分组"),
                ...rGroups.map((g) =>
                  el("button", {
                    type: "button",
                    class: "te-scope-pill" + (state.scopeRadarGroup === g.name ? " is-active" : ""),
                    onClick: () => {
                      state.scopeRadarGroup = state.scopeRadarGroup === g.name ? "" : g.name;
                      render();
                      scheduleScopePreview(60);
                    },
                  }, g.count > 0 ? `${g.name} (${g.count})` : g.name)
                )
              )
            )
          );
        }

        // Row 4b: Radar Benchmark Accounts (dynamic; pills if <=8, searchable chip strip if >8)
        const rAccounts = Array.isArray(facets.radarAccounts) ? facets.radarAccounts : [];
        if (state.autoSources.has("radar") && rAccounts.length > 0) {
          const accChipsHost = el("div", { class: "te-filter-chips te-account-chips" });
          const renderAccountChips = () => {
            clear(accChipsHost);
            const q = String(state.scopeAccountSearch || "").trim().toLowerCase();
            let list = rAccounts;
            if (q) {
              list = rAccounts.filter((a) =>
                a.name.toLowerCase().includes(q) || scopePlatformLabel(a.platform).toLowerCase().includes(q)
              );
            }
            // Pin active account first if selected
            if (state.scopeAccountId) {
              const activeAcc = rAccounts.find((a) => a.id === state.scopeAccountId);
              if (activeAcc && !list.some((a) => a.id === activeAcc.id)) {
                list = [activeAcc, ...list];
              }
            }
            accChipsHost.append(
              el("button", {
                type: "button",
                class: "te-scope-pill" + (!state.scopeAccountId ? " is-active" : ""),
                onClick: () => {
                  state.scopeAccountId = "";
                  render();
                  scheduleScopePreview(60);
                },
              }, "全部账号")
            );
            list.slice(0, 16).forEach((acc) => {
              const on = state.scopeAccountId === acc.id;
              accChipsHost.append(
                el("button", {
                  type: "button",
                  class: "te-scope-pill" + (on ? " is-active" : ""),
                  title: acc.platform ? `${acc.name} · ${scopePlatformLabel(acc.platform)}` : acc.name,
                  onClick: () => {
                    state.scopeAccountId = on ? "" : acc.id;
                    render();
                    scheduleScopePreview(60);
                  },
                }, acc.count > 0 ? `${acc.name} (${acc.count})` : acc.name)
              );
            });
            if (list.length > 16) {
              accChipsHost.append(el("span", { class: "muted", style: { fontSize: "11.5px", alignSelf: "center" } }, `还有 ${list.length - 16} 个，可输入筛选`));
            }
          };
          renderAccountChips();

          const accCol = el("div", { class: "col", style: { gap: "6px", flex: 1, minWidth: 0 } });
          if (rAccounts.length > 8) {
            const accSearchIn = el("input", {
              type: "search",
              class: "input te-account-search",
              value: state.scopeAccountSearch || "",
              placeholder: `筛选对标账号（共 ${rAccounts.length} 个）…`,
            });
            let accComposing = false;
            accSearchIn.addEventListener("compositionstart", () => { accComposing = true; });
            accSearchIn.addEventListener("compositionend", () => {
              accComposing = false;
              state.scopeAccountSearch = accSearchIn.value;
              renderAccountChips();
            });
            accSearchIn.addEventListener("input", (e) => {
              if (accComposing || e.isComposing) return;
              state.scopeAccountSearch = accSearchIn.value;
              renderAccountChips();
            });
            accCol.append(accSearchIn);
          }
          accCol.append(accChipsHost);

          panel.append(
            el("div", { class: "te-filter-row" },
              el("span", { class: "te-filter-label" }, "对标账号"),
              accCol
            )
          );
        }

        // Row 4c: Vault Folders (dynamic)
        const vFolders = Array.isArray(facets.vaultFolders) ? facets.vaultFolders : [];
        if (state.autoSources.has("vault") && vFolders.length > 0) {
          panel.append(
            el("div", { class: "te-filter-row" },
              el("span", { class: "te-filter-label" }, "爆款分组"),
              el("div", { class: "te-filter-chips" },
                el("button", {
                  type: "button",
                  class: "te-scope-pill" + (!state.scopeVaultFolder ? " is-active" : ""),
                  onClick: () => {
                    state.scopeVaultFolder = "";
                    render();
                    scheduleScopePreview(60);
                  },
                }, "全部分组"),
                ...vFolders.map((f) =>
                  el("button", {
                    type: "button",
                    class: "te-scope-pill" + (state.scopeVaultFolder === f.name ? " is-active" : ""),
                    onClick: () => {
                      state.scopeVaultFolder = state.scopeVaultFolder === f.name ? "" : f.name;
                      render();
                      scheduleScopePreview(60);
                    },
                  }, f.count > 0 ? `${f.name} (${f.count})` : f.name)
                )
              )
            )
          );
        }

        // Row 4d: Article Folders (dynamic)
        const aFolders = Array.isArray(facets.articleFolders) ? facets.articleFolders : [];
        if (state.autoSources.has("article") && aFolders.length > 0) {
          panel.append(
            el("div", { class: "te-filter-row" },
              el("span", { class: "te-filter-label" }, "文章目录"),
              el("div", { class: "te-filter-chips" },
                el("button", {
                  type: "button",
                  class: "te-scope-pill" + (!state.scopeArticleFolder ? " is-active" : ""),
                  onClick: () => {
                    state.scopeArticleFolder = "";
                    render();
                    scheduleScopePreview(60);
                  },
                }, "全部目录"),
                ...aFolders.map((f) =>
                  el("button", {
                    type: "button",
                    class: "te-scope-pill" + (state.scopeArticleFolder === f.name ? " is-active" : ""),
                    onClick: () => {
                      state.scopeArticleFolder = state.scopeArticleFolder === f.name ? "" : f.name;
                      render();
                      scheduleScopePreview(60);
                    },
                  }, f.count > 0 ? `${f.name} (${f.count})` : f.name)
                )
              )
            )
          );
        }

        // Row 5: Quality Thresholds & Keyword Filter
        const kwInput = el("input", {
          type: "search",
          class: "input te-scope-kw-input",
          value: state.scopeQuery || "",
          placeholder: "按标题或摘要关键词过滤素材…",
        });
        let kwComposing = false;
        const onKwUpdate = () => {
          state.scopeQuery = kwInput.value;
          syncLiveScopeDOM();
          scheduleScopePreview(260);
        };
        kwInput.addEventListener("compositionstart", () => { kwComposing = true; });
        kwInput.addEventListener("compositionend", () => {
          kwComposing = false;
          onKwUpdate();
        });
        kwInput.addEventListener("input", (e) => {
          if (kwComposing || e.isComposing) return;
          onKwUpdate();
        });
        kwInput.addEventListener("keydown", (e) => {
          if (kwComposing || e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") {
            e.preventDefault();
            scheduleScopePreview(0);
          }
        });

        const resetBtn = el("button", {
          type: "button",
          class: "btn btn-sm te-scope-reset-btn",
          hidden: !hasNarrowingScopeFilters(),
          onClick: () => {
            resetScopeFilters();
            render();
            scheduleScopePreview(0);
          },
        }, "↺ 重置全部筛选");
        if (liveScopeEls) liveScopeEls.resetBtn = resetBtn;

        const qualityChips = el("div", { class: "te-filter-chips" },
          el("button", {
            type: "button",
            class: "te-scope-pill" + (state.scopeOnlyHot ? " is-active" : ""),
            onClick: () => {
              state.scopeOnlyHot = !state.scopeOnlyHot;
              render();
              scheduleScopePreview(60);
            },
          }, "🔥 仅高热/超常"),
          state.autoSources.has("radar")
            ? el("button", {
                type: "button",
                class: "te-scope-pill" + (state.scopeOnlyUnread ? " is-active" : ""),
                onClick: () => {
                  state.scopeOnlyUnread = !state.scopeOnlyUnread;
                  render();
                  scheduleScopePreview(60);
                },
              }, "📬 仅未读")
            : null,
          el("button", {
            type: "button",
            class: "te-scope-pill" + (state.preferComments ? " is-active" : ""),
            onClick: () => {
              state.preferComments = !state.preferComments;
              render();
              scheduleScopePreview(60);
            },
          }, `💬 优先含热评${c.withComments ? ` (${c.withComments})` : ""}`),
          kwInput,
          resetBtn
        );

        panel.append(
          el("div", { class: "te-filter-row" },
            el("span", { class: "te-filter-label" }, "质量与词"),
            qualityChips
          )
        );

        inputArea.append(panel);
      }

      // Compact Manual-Paste Area (toggled by "✍️ 手动贴题")
      if (state.pasteOpen) {
        const pasteArea = el("textarea", {
          class: "input te-input-textarea",
          placeholder: "每行粘贴一条你想对比的候选标题…（Ctrl/⌘ + Enter 立即拍板）",
          onInput: () => { state.filterPasteText = pasteArea.value; },
        }, state.filterPasteText);
        bindIMESafeSubmitShortcut(pasteArea, () => {
          if (!state.deciding) void runDecide();
        });
        inputArea.append(pasteArea);
      }
    } else if (state.mode === "generate") {
      const quickPrompts = [
        "帮我挑今天最值得发的一篇",
        "做一个让人忍不住收藏的反常识干货",
        "做一个容易引评论的争议痛点角度",
      ];
      const genArea = el("textarea", {
        class: "input te-input-textarea",
        placeholder: "输入今天想聊的方向（留空也行，主编会直接按你的口味和近期热点出题 · Ctrl/⌘ + Enter 立即拍板）…",
        onInput: () => {
          state.promptText = genArea.value;
          genRecall.update(genArea.value);
        },
      }, state.promptText);
      bindIMESafeSubmitShortcut(genArea, () => {
        if (!state.deciding) void runDecide();
      });
      const genRecall = createVaultRecallController({
        label: "相关旧藏可一并参考",
        onPick: (h) => {
          const line = h.reuseSummary || h.hookFormula || h.transcriptSnippet || h.title;
          state.promptText = state.promptText ? `${state.promptText.trim()}\n参考旧藏：${line}` : `参考旧藏：${line}`;
          genArea.value = state.promptText;
        },
      });
      if (state.promptText) genRecall.update(state.promptText);
      inputArea.append(
        el("div", { class: "te-quick-prompts" },
          ...quickPrompts.map((q) => el("button", {
            type: "button",
            class: "te-quick-chip",
            onClick: () => {
              state.promptText = q;
              genArea.value = state.promptText;
              genRecall.update(state.promptText);
            },
          }, q))
        ),
        genRecall.el,
        genArea
      );
    } else {
      const rwArea = el("textarea", {
        class: "input te-input-textarea",
        placeholder: "输入一个觉得平淡的旧标题/想法，或点上方从本地库选一条，主编会帮你重塑成 1 主推 + 2 备选（Ctrl/⌘ + Enter 立即拍板）…",
        onInput: () => { state.promptText = rwArea.value; },
      }, state.promptText);
      bindIMESafeSubmitShortcut(rwArea, () => {
        if (!state.deciding) void runDecide();
      });
      inputArea.append(
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openLocalPickerModal({
              title: "选择一条本地素材进行选题整容",
              onPickSingle: (it) => {
                state.promptText = it.summary ? `${it.title}\n（背景：${it.summary}）` : it.title;
                rwArea.value = state.promptText;
              },
            }),
          }, "📂 从本地库选一条旧题")
        ),
        rwArea
      );
    }

    const decideBtn = el(
      "button",
      {
        type: "button",
        class: "btn btn-primary",
        disabled: state.deciding,
        onClick: () => void runDecide(),
      },
      state.deciding
        ? "主编审稿拍板中…"
        : (isTrialVersion ? `✨ 用 v${state.selectedVersion} 试跑拍板` : "✨ 让主编拍板")
    );

    const decisionPanel = el(
      "div",
      { class: "te-decision-panel" },
      el("div", { class: "te-mode-row" }, modeTabs, targetRatioSwitch),
      inputArea,
      el("div", { class: "te-decision-foot" },
        el("span", { class: "muted", style: { fontSize: "12px" } },
          ed.tasteProfile ? `当前口味：${ed.tasteProfile.slice(0, 52)}${ed.tasteProfile.length > 52 ? "…" : ""}` : ""
        ),
        decideBtn
      )
    );

    wrap.append(topBar, decisionPanel);
    if (state.deciding) {
      const stageLoaderHost = el("div", { class: "te-decide-loader-host" });
      createHandrawLoaderOverlay(stageLoaderHost, {
        title: "主编正在审稿拍板",
        subtitle: "对照你的主编规则、社媒数据与四维选题体检，帮你挑出今日最值得做的一篇",
        sealText: "审",
        inline: true,
        steps: [
          { label: "读取候选素材原文、热评与社媒表现", durationMs: 2200 },
          { label: "剔除踩雷与正确废话，筛选 1 主推 + 2 备选", durationMs: 3800 },
          { label: "绘制模拟封面构图并完成四维选题体检", durationMs: 4200 },
        ],
      });
      wrap.append(stageLoaderHost);
    }
    const stage = renderResultsStage();
    if (stage) {
      wrap.append(stage);
    } else if (!state.deciding && ed) {
      wrap.append(renderEmptyBrief(ed));
    }
    mountHost.append(wrap);
    if (scrollHost && prevScrollTop > 0) {
      scrollHost.scrollTop = prevScrollTop;
    }
  }

  async function mount(container, opts = {}) {
    mountHost = container;
    const hasExplicitAutoSources = Array.isArray(opts.autoSources) && opts.autoSources.length > 0;
    const hasExplicitCandidates = Array.isArray(opts.candidates) && opts.candidates.length > 0;

    if (opts.seedPrompt) {
      state.promptText = String(opts.seedPrompt);
      state.mode = "generate";
      state.modeInitialized = true;
    }
    if (opts.mode === "filter" || opts.mode === "generate" || opts.mode === "rewrite") {
      state.mode = opts.mode;
      state.modeInitialized = true;
    }
    if (hasExplicitAutoSources) {
      const normalized = opts.autoSources
        .map((s) => String(s || "").trim())
        .filter(Boolean);
      if (normalized.length) {
        state.scopePlatforms = new Set();
        state.scopeTimeRange = "";
        state.scopeRadarGroup = "";
        state.scopeAccountId = "";
        state.scopeAccountSearch = "";
        state.scopeVaultFolder = "";
        state.scopeArticleFolder = "";
        state.scopeQuery = "";
        state.scopeOnlyHot = false;
        state.scopeOnlyUnread = false;
        state.scopeMinLikes = 0;
        state.preferComments = false;
        state.scopeLiveCount = null;
        state.autoSources = new Set(normalized);
      }
    }
    if (typeof opts.openFilterFold === "boolean") {
      state.filterFoldOpen = opts.openFilterFold;
    }
    if (hasExplicitCandidates) {
      state.mode = "filter";
      state.modeInitialized = true;
      enqueueFilterCandidates(opts.candidates, { replace: Boolean(opts.replaceQueue) });
    } else if (opts.replaceQueue && state.filterQueue.length) {
      state.filterQueue = [];
      saveSessionQueue(state.filterQueue);
      if (typeof onQueueChanged === "function") onQueueChanged(0);
    }

    const wantEditorId = String(opts.editorId || "").trim();
    if (!state.loaded) {
      state.initialLoading = true;
      render();
      try {
        await Promise.all([refreshEditorsList(wantEditorId), loadModels(), loadLocalPool()]);
      } finally {
        state.initialLoading = false;
      }
    } else {
      state.initialLoading = false;
      const tasks = [];
      if (!state.models) tasks.push(loadModels());
      if (wantEditorId && wantEditorId !== state.activeEditorId) {
        tasks.push(refreshEditorsList(wantEditorId));
      }
      tasks.push(loadLocalPool());
      await Promise.all(tasks);
    }
    render();
    if (state.mode === "filter") {
      void refreshScopePreview();
    }
    if (opts.autoDecide && activeEditor()) {
      state.mode = "filter";
      state.modeInitialized = true;
      if (!hasExplicitAutoSources && !hasExplicitCandidates) {
        state.autoSources = new Set(DEFAULT_AUTO_SOURCE_IDS);
      }
      void runDecide();
    }
  }

  return {
    mount,
    enqueueFilterCandidates,
    getQueueCount,
    openFeedSampleModal,
    refresh: async () => {
      await Promise.all([refreshEditorsList(state.activeEditorId), loadLocalPool()]);
      render();
      if (state.mode === "filter") void refreshScopePreview();
    },
  };
}
