import { api, clear, closeModal, copyText, el, localImg, remoteThumb, showModal, toast } from "../api.js";
import { preflightGeneratePermissions } from "../economy.js";
import { openMediaLightbox, revealWorkPath } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openResourceDialog, randomFreeStyleCode, resourceId, resourceName } from "./studio-controls.js";

const LARGE_NOVEL_THRESHOLD_RUNES = 18000;

export const NOVEL_PROMO_NODE_ENTRIES = [
  {
    type: "novel_source",
    name: "📖 小说原作与分集",
    group: "小说推文",
    detail: "支持百万字级非结构化/长篇 .txt/.md 书源挂载、进度滑块、关键词搜名场面、连载接力与自选拆解模型",
    out: true,
  },
  {
    type: "novel_bible",
    name: "🎭 设定圣经（人物·道具·场景）",
    group: "小说推文",
    detail: "统一锁定人物外貌、关键道具与场景空镜锚点，支持自选定妆生图模型生成 IP-002 三视图/空镜图并跨画布复用",
    in: true,
    out: true,
  },
  {
    type: "novel_director",
    name: "🎬 漫画推文导演台",
    group: "小说推文",
    detail: "支持漫画分镜、社媒卡、信息图混合编排，独立选择分镜文字模型与生图厂商模型，导出套图或竖版条漫长图",
    in: true,
  },
];

export const NOVEL_FORMAT_STRATEGIES = [
  {
    id: "hybrid_promo",
    label: "🔥 沉浸漫剧混排（漫画分镜 + 情绪故事卡，推荐）",
    short: "沉浸漫剧混排",
    desc: "全篇故事沉浸不跳戏：封面钩子 + 多格漫画名场面 + 情绪独白/名台词故事卡 + 留白断章悬念卡（不含知识讲解类信息图）",
  },
  {
    id: "comic_storyboard",
    label: "🎞️ 纯漫剧分镜流（全篇 SB-* 多格漫画）",
    short: "纯漫画分镜",
    desc: "全篇采用顶部开场、四格起承转合、对角切割、中央爆发与底部收尾漫画分镜版式",
  },
  {
    id: "social_story_cards",
    label: "🃏 金句社媒故事卡（SC-* 图文卡为主）",
    short: "社媒故事卡",
    desc: "适合言情/治愈/现实推文，突出高共鸣原文摘录、气泡独白与角色情境插画",
  },
  {
    id: "infographic_decode",
    label: "🧩 设定解密信息图（IG-* 线索/关系混排）",
    short: "解密信息图",
    desc: "适合悬疑推理/无限流/规则怪谈，高频穿插时间轴复盘、双列对比、证物图鉴与关键现场漫画格",
  },
  {
    id: "single_layout",
    label: "🎯 锁定单一图型（整篇固定同一版式）",
    short: "单版式锁定",
    desc: "整篇所有分镜固定使用下方选定的单一版式（仍可在审片台逐页微调）",
  },
];

const NOVEL_POV_OPTIONS = [
  ["first_person", "第一人称沉浸（「我」）"],
  ["third_person", "第三人称电影感叙事"],
  ["dialogue", "原著对话冲突驱动"],
];

const NOVEL_ADAPT_STYLE_OPTIONS = [
  ["viral_hook", "🔥 爆款强钩子推文（信息差 + 强悬念）"],
  ["faithful_immersive", "📖 忠实原著沉浸流（顺叙保韵味）"],
];

const NOVEL_GATE_OPTIONS = [
  ["plan_first", "先出分镜审改再出图（推荐）"],
  ["canary", "首集出完暂停验收"],
  ["auto", "全程自动直出"],
];

const SLICE_WINDOW_PRESETS = [
  [6000, "约 0.6 万字（精简 1~2 集）"],
  [12000, "约 1.2 万字（标准 1~4 集）"],
  [20000, "约 2.0 万字（中段 3~6 集）"],
  [32000, "约 3.2 万字（长跨度多集）"],
];

const CUSTOM_BIBLE_ID = "__custom__";

function clampInt(val, min, max, fallback) {
  const n = Number(val);
  if (!Number.isFinite(n)) return fallback;
  return Math.max(min, Math.min(max, Math.round(n)));
}

function shortId(prefix) {
  return `${prefix}_${Math.random().toString(36).slice(2, 8)}`;
}

function appendNodes(parent, ...items) {
  for (const item of items) {
    if (item === null || item === undefined || item === false) continue;
    if (Array.isArray(item)) appendNodes(parent, ...item);
    else parent.append(item);
  }
  return parent;
}

export function decodeNovelFileBytes(buffer) {
  const bytes = buffer instanceof Uint8Array ? buffer : new Uint8Array(buffer);
  let text = "";
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    try {
      text = new TextDecoder("gb18030").decode(bytes);
    } catch {
      text = new TextDecoder("utf-8").decode(bytes);
    }
  }
  return text.replace(/^\uFEFF/, "");
}

function formatRuneCount(count) {
  const n = Math.max(0, Number(count) || 0);
  if (!n) return "0 字";
  if (n >= 10000) return `${(n / 10000).toFixed(n >= 100000 ? 1 : 2)} 万字`;
  return `${n} 字`;
}

function formatNovelCharCount(raw) {
  return formatRuneCount([...String(raw || "").trim()].length);
}

/**
 * Builds an image model <select> where every option explicitly displays the vendor/channel
 * prefix (`【官网】gpt-image-2.6` or `【厂商名】模型名`) even when the select is closed (#312).
 */
export function buildVendorImageModelSelect(modelsData = {}, currentRef = "", { allowFollow = false, followLabel = "🔗 跟随导演台生图模型" } = {}) {
  const sel = el("select", {
    class: "select select-sm",
    style: { width: "100%", maxWidth: "100%" },
    "aria-label": "选择生图厂商与模型",
  });

  if (allowFollow) {
    sel.appendChild(el("option", { value: "" }, followLabel));
  }

  const rawSite = modelsData?.site;
  const siteModels = Array.isArray(rawSite)
    ? rawSite
    : (rawSite?.specifications || rawSite?.models || rawSite?.items || []);
  const providers = Array.isArray(modelsData?.providers) ? modelsData.providers : [];
  const siteGroupLabel = modelsData?.loggedIn ? "手绘风官网模型" : "手绘风官网模型（需登录）";

  const gSite = el("optgroup", { label: siteGroupLabel });
  const seenRefs = new Set();
  for (const m of siteModels) {
    if (m && m.enabled === false) continue;
    const id = m?.model || m?.id || "";
    if (!id) continue;
    const ref = `site:${id}`;
    if (seenRefs.has(ref)) continue;
    seenRefs.add(ref);
    const label = m.label || m.name || id;
    gSite.appendChild(el("option", { value: ref }, `【官网】${label}`));
  }
  if (gSite.children.length > 0) sel.appendChild(gSite);

  for (const p of providers) {
    const models = p?.models || [];
    if (!models.length) continue;
    const vendorName = p.name || p.id || "第三方";
    const g = el("optgroup", { label: `第三方生图厂商 · ${vendorName}` });
    for (const m of models) {
      const ref = `${p.id}:${m.id}`;
      const label = m.label || m.name || m.id;
      g.appendChild(el("option", { value: ref }, `【${vendorName}】${label}`));
    }
    sel.appendChild(g);
  }

  if (sel.options.length === 0 || (!allowFollow && sel.options.length === 0)) {
    sel.appendChild(el("option", { value: "site:gpt-image-2.6" }, "【官网】gpt-image-2.6"));
  }

  const hasOption = (v) => Array.from(sel.options).some((o) => o.value === v);
  if (allowFollow && !currentRef) {
    sel.value = "";
  } else if (currentRef && hasOption(currentRef)) {
    sel.value = currentRef;
  } else if (modelsData?.defaultModel && hasOption(modelsData.defaultModel)) {
    sel.value = modelsData.defaultModel;
  } else if (hasOption("site:gpt-image-2.6")) {
    sel.value = "site:gpt-image-2.6";
  }
  return sel;
}

export function normalizeNovelPromoNode(n, catalog) {
  if (n.type === "novel_source") {
    const defImgCnt = clampInt(n.defaultImageCount, 3, 12, 7);
    const rawEps = Array.isArray(n.episodes) ? n.episodes : [];
    return {
      ...n,
      title: n.title || "1. 小说原作与分集",
      novelTitle: String(n.novelTitle || ""),
      novelText: String(n.novelText || ""),
      bookId: String(n.bookId || ""),
      bookTotalRunes: Number(n.bookTotalRunes || 0),
      bookSegmentCount: Number(n.bookSegmentCount || 0),
      bookStructureKind: String(n.bookStructureKind || ""),
      sliceStartRune: Number(n.sliceStartRune || 0),
      sliceEndRune: Number(n.sliceEndRune || 0),
      sliceWindowRunes: clampInt(n.sliceWindowRunes, 2000, 40000, 12000),
      sliceLabel: String(n.sliceLabel || ""),
      incrementalBible: Boolean(n.incrementalBible),
      episodeWriteMode: ["auto", "append", "replace"].includes(n.episodeWriteMode) ? n.episodeWriteMode : "auto",
      lastAnalyzedTextSig: String(n.lastAnalyzedTextSig || ""),
      previousContext: String(n.previousContext || ""),
      chapterSeq: Math.max(1, Number(n.chapterSeq || 1)),
      splitMode: n.splitMode === "episodes" ? "episodes" : "single",
      episodeCountMode: n.episodeCountMode === "custom" ? "custom" : "auto",
      episodeCount: clampInt(n.episodeCount, 2, 15, 3),
      imageCountMode: n.imageCountMode === "custom" ? "custom" : "auto",
      defaultImageCount: defImgCnt,
      aiPacingReason: String(n.aiPacingReason || ""),
      aiStoryCore: String(n.aiStoryCore || ""),
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      adaptStyle: n.adaptStyle === "faithful_immersive" ? "faithful_immersive" : "viral_hook",
      direction: String(n.direction || ""),
      modelRef: String(n.modelRef || ""),
      episodes: rawEps.map((ep, idx) => ({
        id: String(ep?.id || shortId("tp")),
        index: idx,
        topic: String(ep?.topic || ""),
        sourceLabel: String(ep?.sourceLabel || ""),
        openingHook: String(ep?.openingHook || ""),
        angle: String(ep?.angle || ""),
        sourceExcerpt: String(ep?.sourceExcerpt || ""),
        payoff: String(ep?.payoff || ""),
        cliffhanger: String(ep?.cliffhanger || ""),
        suspense: String(ep?.suspense || ""),
        imageCount: clampInt(ep?.imageCount, 3, 12, defImgCnt),
        styleOverride: String(ep?.styleOverride || ""),
        enabled: ep?.enabled !== false,
        status: String(ep?.status || (ep?.enabled === false ? "skipped" : "pending")),
      })),
    };
  }

  if (n.type === "novel_bible") {
    const normChars = (Array.isArray(n.characters) ? n.characters : []).map((ch, idx) => ({
      id: String(ch?.id || `char_${idx + 1}`),
      name: String(ch?.name || ""),
      roleTag: String(ch?.roleTag || ""),
      appearance: String(ch?.appearance || ""),
      wardrobe: String(ch?.wardrobe || ""),
      layout: String(ch?.layout || ""),
      ratio: String(ch?.ratio || ""),
      refSpecs: Array.isArray(ch?.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
    }));
    const normProps = (Array.isArray(n.props) ? n.props : []).map((pr, idx) => ({
      id: String(pr?.id || `prop_${idx + 1}`),
      name: String(pr?.name || ""),
      description: String(pr?.description || ""),
      layout: String(pr?.layout || ""),
      ratio: String(pr?.ratio || ""),
      refSpecs: Array.isArray(pr?.refSpecs) ? pr.refSpecs.filter(Boolean) : [],
    }));
    const normScenes = (Array.isArray(n.scenes) ? n.scenes : []).map((sc, idx) => ({
      id: String(sc?.id || `scene_${idx + 1}`),
      name: String(sc?.name || ""),
      description: String(sc?.description || ""),
      layout: String(sc?.layout || ""),
      ratio: String(sc?.ratio || ""),
      refSpecs: Array.isArray(sc?.refSpecs) ? sc.refSpecs.filter(Boolean) : [],
    }));
    return {
      ...n,
      title: n.title || "2. 设定圣经（人物·道具·场景）",
      presetId: String(n.presetId || CUSTOM_BIBLE_ID),
      novelTitle: String(n.novelTitle || ""),
      genre: String(n.genre || ""),
      worldSummary: String(n.worldSummary || ""),
      style: String(n.style || "").trim(),
      styleUserPicked: Boolean(n.styleUserPicked || String(n.style || "").trim()),
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      imageModelRef: String(n.imageModelRef || ""), // "" = follow director
      resolution: ["1k", "2k", "4k"].includes(n.resolution) ? n.resolution : "",
      activeTab: ["characters", "props", "scenes"].includes(n.activeTab) ? n.activeTab : "characters",
      characters: normChars,
      props: normProps,
      scenes: normScenes,
    };
  }

  if (n.type === "novel_director") {
    const existingStyle1 = String(n.style1 || "").trim();
    const style1 = existingStyle1 || randomFreeStyleCode(catalog?.styles);
    const validStrategies = NOVEL_FORMAT_STRATEGIES.map((s) => s.id);
    return {
      ...n,
      title: n.title || "3. 漫画推文导演台",
      batchId: String(n.batchId || ""),
      gateMode: ["plan_first", "plan_each", "canary", "auto"].includes(n.gateMode) ? n.gateMode : "plan_first",
      formatStrategy: validStrategies.includes(n.formatStrategy) ? n.formatStrategy : "hybrid_promo",
      styleStrategy: "single",
      style1,
      styleUserPicked: Boolean(existingStyle1 || n.styleUserPicked),
      layout: String(n.layout || "SB-002"),
      ratio: String(n.ratio || "3:4"),
      onError: n.onError === "skip" ? "skip" : "pause",
      ipRefMode: ["auto", "all", "none"].includes(n.ipRefMode) ? n.ipRefMode : "all",
      modelRef: String(n.modelRef || ""),
      resolution: ["1k", "2k", "4k"].includes(n.resolution) ? n.resolution : "1k",
      platform: String(n.platform || "xiaohongshu"),
      tone: String(n.tone || "悬念沉浸"),
      copyModelRef: String(n.copyModelRef || ""),
      copyRequirement: String(n.copyRequirement || ""),
      skillIds: Array.isArray(n.skillIds) ? n.skillIds.filter(Boolean) : [],
    };
  }
  return n;
}

export function buildNovelBibleFromNode(bNode, sNode = null, dNode = null) {
  if (!bNode) return null;
  return {
    id: bNode.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_") ? bNode.presetId : "",
    title: String(bNode.novelTitle || sNode?.novelTitle || "").trim(),
    genre: String(bNode.genre || "").trim(),
    worldSummary: String(bNode.worldSummary || "").trim(),
    style: String(bNode.style || dNode?.style1 || "").trim(),
    narrativePov: bNode.narrativePov || sNode?.narrativePov || "first_person",
    characters: (bNode.characters || []).map((ch, idx) => ({
      id: ch.id || `char_${idx + 1}`,
      name: String(ch.name || "").trim(),
      roleTag: String(ch.roleTag || "").trim(),
      appearance: String(ch.appearance || "").trim(),
      wardrobe: String(ch.wardrobe || "").trim(),
      refSpecs: Array.isArray(ch.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
    })).filter((ch) => ch.name || ch.appearance || ch.refSpecs.length),
    props: (bNode.props || []).map((pr, idx) => ({
      id: pr.id || `prop_${idx + 1}`,
      name: String(pr.name || "").trim(),
      description: String(pr.description || "").trim(),
      refSpecs: Array.isArray(pr.refSpecs) ? pr.refSpecs.filter(Boolean) : [],
    })).filter((pr) => pr.name || pr.description || pr.refSpecs.length),
    scenes: (bNode.scenes || []).map((sc, idx) => ({
      id: sc.id || `scene_${idx + 1}`,
      name: String(sc.name || "").trim(),
      description: String(sc.description || "").trim(),
      refSpecs: Array.isArray(sc.refSpecs) ? sc.refSpecs.filter(Boolean) : [],
    })).filter((sc) => sc.name || sc.description || sc.refSpecs.length),
  };
}

export function createNovelPromoController({
  state,
  catalog,
  modRes,
  recordEdit,
  renderWorkspace,
  renderDrawer,
  openRefPickerForList,
  xhsBatch,
  saveCanvas,
  autoSaveExecutedCanvas,
  openContinuationCanvas,
}) {
  let biblesCache = [];
  let biblesLoaded = false;
  const analyzingIds = new Set();
  const importingBookIds = new Set();
  const assetJobs = new Map(); // `${nodeId}:${kind}:${assetId}` -> live job tracking object
  let activeSourceStudio = null; // { nodeId, paintAll, focusEpisode, close }
  let activeBibleStudio = null; // { nodeId, refreshLiveSlots, paintAll, close }
  let pollAssetTimer = null;
  let elapsedTickTimer = null;
  let syncInFlight = false;
  let batchSession = {
    active: false,
    nodeId: "",
    total: 0,
    completed: 0,
    failed: 0,
    canceled: 0,
    pending: [], // [{ nodeId, kind, itemId }]
    concurrency: 2,
    stopped: false,
    startedAt: 0,
  };

  async function ensureBiblesLoaded() {
    try {
      const res = await api("GET", "/api/canvas/novel/bibles");
      biblesCache = Array.isArray(res?.items) ? res.items : [];
      biblesLoaded = true;
    } catch {
      biblesLoaded = true;
    }
  }

  function findConnectedNode(fromId, targetType) {
    const edges = state.graph.edges || [];
    const nodes = state.graph.nodes || [];
    for (const e of edges) {
      if (e.from === fromId) {
        const hit = nodes.find((n) => n.id === e.to && n.type === targetType);
        if (hit) return hit;
      }
      if (e.to === fromId) {
        const hit = nodes.find((n) => n.id === e.from && n.type === targetType);
        if (hit) return hit;
      }
    }
    return nodes.find((n) => n.type === targetType) || null;
  }

  // Canonical art style lives on Node 2 (novel_bible) so casting sheets and storyboards share
  // one single art direction; falls back to legacy director.style1 for older saved canvases (#325).
  function resolveCanonicalNovelStyle(bibleNode = null, dirNode = null) {
    const bNode = bibleNode || (state.graph?.nodes || []).find((n) => n.type === "novel_bible") || null;
    const dNode = dirNode || (bNode ? findConnectedNode(bNode.id, "novel_director") : (state.graph?.nodes || []).find((n) => n.type === "novel_director")) || null;
    const explicit = String(bNode?.style || "").trim() || String(dNode?.style1 || "").trim();
    if (explicit) {
      if (bNode && !bNode.style) bNode.style = explicit;
      if (dNode && dNode.style1 !== explicit) dNode.style1 = explicit;
      return explicit;
    }
    const fallback = randomFreeStyleCode(catalog?.styles);
    if (fallback) {
      if (bNode) bNode.style = fallback;
      if (dNode) dNode.style1 = fallback;
    }
    return fallback;
  }

  function applyCanonicalNovelStyle(bibleNode, picked, { userPicked = true, dirNode = null } = {}) {
    const code = String(picked || "").trim();
    if (!code) return;
    const bNode = bibleNode || (state.graph?.nodes || []).find((n) => n.type === "novel_bible") || null;
    const dNode = dirNode || (bNode ? findConnectedNode(bNode.id, "novel_director") : (state.graph?.nodes || []).find((n) => n.type === "novel_director")) || null;
    if (bNode) {
      bNode.style = code;
      if (userPicked) bNode.styleUserPicked = true;
    }
    if (dNode) {
      dNode.style1 = code;
      if (userPicked) dNode.styleUserPicked = true;
    }
  }

  function applySliceResultToSourceNode(node, bookSummary, sliceRes) {
    if (bookSummary?.id) {
      node.bookId = bookSummary.id;
      node.bookTotalRunes = Number(bookSummary.totalRunes || 0);
      node.bookSegmentCount = Number(bookSummary.segmentCount || 0);
      node.bookStructureKind = String(bookSummary.structureKind || "");
      if (bookSummary.title && (!node.novelTitle || node.novelTitle === "烬雪断簪录")) {
        node.novelTitle = bookSummary.title;
      }
    }
    if (sliceRes) {
      node.novelText = String(sliceRes.text || "");
      node.sliceStartRune = Number(sliceRes.startRune || 0);
      node.sliceEndRune = Number(sliceRes.endRune || 0);
      node.sliceLabel = String(sliceRes.label || "");
    }
  }

  function computeNovelTextSig(text) {
    const clean = String(text || "").replace(/\s+/g, "").trim();
    if (!clean) return "";
    return `${clean.length}:${clean.slice(0, 48)}:${clean.slice(-48)}`;
  }

  function detectEpisodeSourceLabel(node) {
    const raw = String(node?.novelText || "").trim();
    const headMatch = raw.match(/(?:^|\n)\s*((?:第[一二三四五六七八九十百千万零〇0-9]+[章节回集幕]|Chapter\s+\d+)[^\n]{0,20})/i);
    if (headMatch && headMatch[1]) {
      return headMatch[1].trim().slice(0, 18);
    }
    if (node?.sliceLabel) {
      return String(node.sliceLabel).split("（")[0].trim().slice(0, 18);
    }
    return `第 ${Math.max(1, Number(node?.chapterSeq || 1))} 章`;
  }

  function buildPreviousContextFromEpisodes(episodes) {
    const list = (Array.isArray(episodes) ? episodes : []).filter((ep) => String(ep?.topic || ep?.sourceExcerpt || "").trim());
    if (!list.length) return "";
    const last = list[list.length - 1];
    const parts = [];
    if (last.topic) parts.push(`上一集标题：《${last.topic}》`);
    if (last.payoff) parts.push(`上一集已兑现结果：${last.payoff}`);
    else if (last.sourceExcerpt) parts.push(`上一集剧情梗概：${String(last.sourceExcerpt).slice(0, 140)}`);
    if (last.cliffhanger) parts.push(`上一集结尾悬念：${last.cliffhanger}`);
    if (last.suspense) parts.push(`未解长线伏笔：${last.suspense}`);
    return parts.join("；");
  }

  function countBibleLockedRefs(bNode) {
    if (!bNode) return 0;
    const all = [
      ...(Array.isArray(bNode.characters) ? bNode.characters : []),
      ...(Array.isArray(bNode.props) ? bNode.props : []),
      ...(Array.isArray(bNode.scenes) ? bNode.scenes : []),
    ];
    return all.filter((x) => Array.isArray(x?.refSpecs) && x.refSpecs.length > 0).length;
  }

  async function syncBibleToLibrary(bibleNode, { silent = false } = {}) {
    if (!bibleNode) return null;
    const sNode = findConnectedNode(bibleNode.id, "novel_source");
    const dNode = findConnectedNode(bibleNode.id, "novel_director");
    const payload = buildNovelBibleFromNode(bibleNode, sNode, dNode);
    if (!payload?.title && !(payload?.characters?.length)) {
      if (!silent) toast("请先填写书名或添加至少 1 位人物设定");
      return null;
    }
    try {
      const res = await api("POST", "/api/canvas/novel/bibles", payload);
      if (res?.bible?.id) {
        const wasSaved = bibleNode.presetId && bibleNode.presetId !== CUSTOM_BIBLE_ID && !String(bibleNode.presetId).startsWith("preset_");
        bibleNode.presetId = res.bible.id;
        await ensureBiblesLoaded();
        recordEdit(false);
        if (!silent) {
          renderWorkspace();
          toast(`${wasSaved ? "已更新" : "已保存"}设定圣经「${res.bible.title}」（含 ${countBibleLockedRefs(bibleNode)} 张定妆图与统一画风），后续连载可直接复用`);
        }
        return res.bible;
      }
    } catch (e) {
      if (!silent) toast(e?.message || "保存设定圣经失败");
    }
    return null;
  }

  function mergeAnalyzedBibleIntoNode(bibleNode, incomingBible, incremental = false) {
    if (!bibleNode || !incomingBible) return;
    const prevChars = Array.isArray(bibleNode.characters) ? bibleNode.characters : [];
    const prevProps = Array.isArray(bibleNode.props) ? bibleNode.props : [];
    const prevScenes = Array.isArray(bibleNode.scenes) ? bibleNode.scenes : [];
    const prevCharsByName = new Map(prevChars.map((c) => [String(c.name || "").trim(), c]));
    const prevPropsByName = new Map(prevProps.map((p) => [String(p.name || "").trim(), p]));
    const prevScenesByName = new Map(prevScenes.map((s) => [String(s.name || "").trim(), s]));

    if (!incremental) bibleNode.presetId = CUSTOM_BIBLE_ID;
    bibleNode.novelTitle = (incremental && bibleNode.novelTitle) ? bibleNode.novelTitle : (incomingBible.title || bibleNode.novelTitle || "");
    bibleNode.genre = (incremental && bibleNode.genre) ? bibleNode.genre : (incomingBible.genre || bibleNode.genre || "");
    bibleNode.worldSummary = (incremental && bibleNode.worldSummary) ? bibleNode.worldSummary : (incomingBible.worldSummary || bibleNode.worldSummary || "");
    bibleNode.narrativePov = incomingBible.narrativePov || bibleNode.narrativePov || "first_person";

    if (incremental) {
      // Safe serialized merge: keep 100% of prior chapter assets & casting sheets, append only new ones (#328).
      const mergedChars = prevChars.map((c) => ({ ...c }));
      const charIdx = new Map(mergedChars.map((c, i) => [String(c.name || "").trim().toLowerCase(), i]));
      for (const ch of (incomingBible.characters || [])) {
        const key = String(ch?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (charIdx.has(key)) {
          const ex = mergedChars[charIdx.get(key)];
          if (!ex.appearance && ch.appearance) ex.appearance = ch.appearance;
          if (!ex.roleTag && ch.roleTag) ex.roleTag = ch.roleTag;
          if (!ex.wardrobe && ch.wardrobe) ex.wardrobe = ch.wardrobe;
          if ((!ex.refSpecs || !ex.refSpecs.length) && ch.refSpecs?.length) ex.refSpecs = ch.refSpecs;
        } else if (mergedChars.length < 36) {
          charIdx.set(key, mergedChars.length);
          mergedChars.push({
            id: `char_${mergedChars.length + 1}`,
            name: ch.name || "",
            roleTag: ch.roleTag || "",
            appearance: ch.appearance || "",
            wardrobe: ch.wardrobe || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(ch.refSpecs) ? ch.refSpecs : [],
          });
        }
      }
      bibleNode.characters = mergedChars;

      const mergedProps = prevProps.map((p) => ({ ...p }));
      const propIdx = new Map(mergedProps.map((p, i) => [String(p.name || "").trim().toLowerCase(), i]));
      for (const pr of (incomingBible.props || [])) {
        const key = String(pr?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (propIdx.has(key)) {
          const ex = mergedProps[propIdx.get(key)];
          if (!ex.description && pr.description) ex.description = pr.description;
          if ((!ex.refSpecs || !ex.refSpecs.length) && pr.refSpecs?.length) ex.refSpecs = pr.refSpecs;
        } else if (mergedProps.length < 24) {
          propIdx.set(key, mergedProps.length);
          mergedProps.push({
            id: `prop_${mergedProps.length + 1}`,
            name: pr.name || "",
            description: pr.description || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(pr.refSpecs) ? pr.refSpecs : [],
          });
        }
      }
      bibleNode.props = mergedProps;

      const mergedScenes = prevScenes.map((s) => ({ ...s }));
      const sceneIdx = new Map(mergedScenes.map((s, i) => [String(s.name || "").trim().toLowerCase(), i]));
      for (const sc of (incomingBible.scenes || [])) {
        const key = String(sc?.name || "").trim().toLowerCase();
        if (!key) continue;
        if (sceneIdx.has(key)) {
          const ex = mergedScenes[sceneIdx.get(key)];
          if (!ex.description && sc.description) ex.description = sc.description;
          if ((!ex.refSpecs || !ex.refSpecs.length) && sc.refSpecs?.length) ex.refSpecs = sc.refSpecs;
        } else if (mergedScenes.length < 24) {
          sceneIdx.set(key, mergedScenes.length);
          mergedScenes.push({
            id: `scene_${mergedScenes.length + 1}`,
            name: sc.name || "",
            description: sc.description || "",
            layout: "",
            ratio: "",
            refSpecs: Array.isArray(sc.refSpecs) ? sc.refSpecs : [],
          });
        }
      }
      bibleNode.scenes = mergedScenes;
      return;
    }

    bibleNode.characters = (incomingBible.characters || []).map((ch, idx) => {
      const prev = prevCharsByName.get(String(ch.name || "").trim());
      return {
        id: prev?.id || ch.id || `char_${idx + 1}`,
        name: ch.name || "",
        roleTag: ch.roleTag || prev?.roleTag || "",
        appearance: ch.appearance || prev?.appearance || "",
        wardrobe: ch.wardrobe || prev?.wardrobe || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (ch.refSpecs && ch.refSpecs.length) ? ch.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.props = (incomingBible.props || []).map((pr, idx) => {
      const prev = prevPropsByName.get(String(pr.name || "").trim());
      return {
        id: prev?.id || pr.id || `prop_${idx + 1}`,
        name: pr.name || "",
        description: pr.description || prev?.description || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (pr.refSpecs && pr.refSpecs.length) ? pr.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.scenes = (incomingBible.scenes || []).map((sc, idx) => {
      const prev = prevScenesByName.get(String(sc.name || "").trim());
      return {
        id: prev?.id || sc.id || `scene_${idx + 1}`,
        name: sc.name || "",
        description: sc.description || prev?.description || "",
        layout: prev?.layout || "",
        ratio: prev?.ratio || "",
        refSpecs: (sc.refSpecs && sc.refSpecs.length) ? sc.refSpecs : (prev?.refSpecs || []),
      };
    });
  }

  // ==================== Serialized Multi-Chapter Continuation Wizard (#328) ====================
  function openContinueNextChapterModal(anchorNode) {
    const sNode = anchorNode?.type === "novel_source"
      ? anchorNode
      : (findConnectedNode(anchorNode?.id, "novel_source") || (state.graph?.nodes || []).find((n) => n.type === "novel_source"));
    if (!sNode) {
      toast("当前画布未找到「1. 小说原作与分集」节点");
      return;
    }
    const bNode = findConnectedNode(sNode.id, "novel_bible");
    const dNode = findConnectedNode(sNode.id, "novel_director");
    const nextSeq = Math.max(2, Number(sNode.chapterSeq || 1) + 1);
    const hasBookMore = Boolean(sNode.bookId && sNode.bookTotalRunes > 0 && (sNode.sliceEndRune || 0) < sNode.bookTotalRunes);
    const prevSummary = buildPreviousContextFromEpisodes(sNode.episodes);
    const lockedRefCount = countBibleLockedRefs(bNode);
    const bibleCount = (bNode?.characters?.length || 0) + (bNode?.props?.length || 0) + (bNode?.scenes?.length || 0);

    const runNewCanvasContinuation = async () => {
      closeModal();
      if (activeSourceStudio) activeSourceStudio.close();
      if (activeBibleStudio) activeBibleStudio.close();

      // 1. Auto-sync current Novel Bible (with all casting sheets & style) to library so Chapter 2+ shares it.
      if (bNode && bibleCount > 0) {
        await syncBibleToLibrary(bNode, { silent: true });
      }

      // 2. Optionally fetch next slice if full book is attached.
      let nextSlice = null;
      if (hasBookMore) {
        try {
          nextSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(sNode.bookId)}/slice`, {
            startRune: sNode.sliceEndRune || 0,
            windowRunes: sNode.sliceWindowRunes || 12000,
          });
        } catch (e) {
          toast(e?.message || "读取下一段失败，可进入续章后手动选段");
        }
      }

      // 3. Clone current graph cleanly for Chapter N+1.
      const clonedGraph = JSON.parse(JSON.stringify({
        nodes: state.graph?.nodes || [],
        edges: state.graph?.edges || [],
      }));
      const nextS = clonedGraph.nodes.find((n) => n.id === sNode.id) || clonedGraph.nodes.find((n) => n.type === "novel_source");
      const nextD = clonedGraph.nodes.find((n) => n.id === dNode?.id) || clonedGraph.nodes.find((n) => n.type === "novel_director");
      if (nextS) {
        nextS.chapterSeq = nextSeq;
        nextS.incrementalBible = true;
        nextS.episodeWriteMode = "auto";
        nextS.lastAnalyzedTextSig = "";
        nextS.previousContext = prevSummary;
        nextS.episodes = [];
        nextS.aiPacingReason = "";
        nextS.aiStoryCore = "";
        if (nextSlice) {
          nextS.novelText = String(nextSlice.text || "");
          nextS.sliceStartRune = Number(nextSlice.startRune || 0);
          nextS.sliceEndRune = Number(nextSlice.endRune || 0);
          nextS.sliceLabel = String(nextSlice.label || "");
        } else if (!nextS.bookId) {
          nextS.novelText = "";
          nextS.sliceLabel = "";
        }
      }
      if (nextD) {
        nextD.batchId = "";
      }

      const bookName = String(sNode.novelTitle || bNode?.novelTitle || "小说连载").trim();
      const nextCanvasName = `${bookName}·第${nextSeq}章`;

      if (typeof openContinuationCanvas === "function") {
        await openContinuationCanvas({
          name: nextCanvasName,
          graph: clonedGraph,
          selectedId: nextS?.id || "",
        });
        const liveNextS = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
        if (liveNextS) {
          openSourceReviewStudio(liveNextS);
        }
        toast(
          hasBookMore && nextSlice
            ? `已封存前章并新建「${nextCanvasName}」：已自动继承设定圣经（${lockedRefCount} 张定妆图）并翻到下一段正文`
            : `已封存前章并新建「${nextCanvasName}」：已自动继承设定圣经（${lockedRefCount} 张定妆图），直接粘贴第 ${nextSeq} 章原文即可拆解`
        );
      }
    };

    const runSameCanvasAppend = async () => {
      closeModal();
      sNode.chapterSeq = nextSeq;
      sNode.incrementalBible = true;
      sNode.episodeWriteMode = "append";
      if (prevSummary) sNode.previousContext = prevSummary;

      if (hasBookMore) {
        try {
          const nextSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(sNode.bookId)}/slice`, {
            startRune: sNode.sliceEndRune || 0,
            windowRunes: sNode.sliceWindowRunes || 12000,
          });
          applySliceResultToSourceNode(sNode, null, nextSlice);
        } catch (e) {
          toast(e?.message || "读取下一段失败");
        }
      } else {
        sNode.novelText = "";
        sNode.sliceLabel = "";
      }
      recordEdit(true);
      openSourceReviewStudio(sNode);
      toast(
        hasBookMore
          ? `已保留前章 ${sNode.episodes?.length || 0} 集并翻到下一段，点击「✨ AI 拆解」将追加到现有分集后`
          : `已保留前章 ${sNode.episodes?.length || 0} 集并开启增量合并，粘贴第 ${nextSeq} 章原文后拆解将自动追加`
      );
    };

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(500px, 88vw)" } },
      el("div", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
        `当前已保留 ${sNode.episodes?.length || 0} 集大纲、${bibleCount} 项设定圣经资产（含 ${lockedRefCount} 张已锁定定妆图）。选择你的连载推进方式：`
      ),
      prevSummary
        ? el("div", { class: "pc-novel-pacing-note", style: { fontSize: "11.5px" } }, `🔗 将自动带入前情承接：${prevSummary.slice(0, 110)}${prevSummary.length > 110 ? "…" : ""}`)
        : null,
      el("div", {
        class: "col",
        style: {
          gap: "6px", padding: "11px 12px", borderRadius: "10px",
          border: "1.5px solid var(--accent)", background: "rgba(181, 83, 47, 0.05)",
        },
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, `📖 另开独立续章画布（第 ${nextSeq} 章 · 推荐）`),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { void runNewCanvasContinuation(); } }, "一键开启续章 →")
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.55" } },
          "① 自动封存当前章画布（随时在顶部「📂 打开」回看第 1 章分段与成片）；② 自动把设定圣经（含全部定妆图与统一画风）同步入库并完整继承到新画布；③ 自动开启连载增量合并（只给新出场角色补定妆图）并带入前情承接。"
        )
      ),
      el("div", {
        class: "col",
        style: {
          gap: "6px", padding: "11px 12px", borderRadius: "10px",
          border: "1px solid var(--line)", background: "var(--paper)",
        },
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("strong", { style: { fontSize: "13.5px" } }, "＋ 留在当前画布追加续集（同画布连载）"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { void runSameCanvasAppend(); } }, "同画布追加 →")
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.55" } },
          "保留当前画布里第 1 章的全部已拆解分集与已出成片，自动切换为「追加分集 + 增量合并设定」，适合把 2~5 章放在同一张画布里集中管理。"
        )
      )
    );
    showModal("📖 续做下一章（保留前章 + 复用设定圣经）", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    ]);
  }

  // ==================== Million-Word Unstructured Book Navigator & Search Modal ====================
  async function openBookNavigatorModal(node, onApplied = null) {
    if (!node.bookId) {
      toast("请先导入长篇小说文件");
      return;
    }
    let initData = null;
    try {
      initData = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=0&limit=100`);
    } catch (e) {
      toast(e?.message || "读取书源索引失败，请重新导入小说文件");
      return;
    }
    const book = initData?.book || {};
    const totalRunes = Number(book.totalRunes || node.bookTotalRunes || 1);
    let curWindowRunes = clampInt(node.sliceWindowRunes, 2000, 40000, 12000);
    let curStartRune = clampInt(node.sliceStartRune, 0, Math.max(0, totalRunes - 1000), Number(book.storyStartRune || 0));
    let previewSlice = null;

    const posLabel = el("strong", { class: "mono", style: { fontSize: "12.5px", color: "var(--accent)" } }, "");
    const syncPosLabel = () => {
      const pct = totalRunes > 0 ? ((curStartRune / totalRunes) * 100).toFixed(1) : "0.0";
      posLabel.textContent = `起点：${pct}%（第 ${(curStartRune / 10000).toFixed(2)} 万字 / 全书 ${formatRuneCount(totalRunes)}）`;
    };
    syncPosLabel();

    const rangeInput = el("input", {
      type: "range",
      min: "0",
      max: String(Math.max(0, totalRunes - 1000)),
      step: "1000",
      value: String(curStartRune),
      style: { width: "100%", accentColor: "var(--accent)" },
    });

    const wanInput = el("input", {
      class: "input",
      type: "number",
      min: "0",
      max: String((totalRunes / 10000).toFixed(2)),
      step: "0.5",
      value: (curStartRune / 10000).toFixed(2),
      style: { width: "92px" },
      title: "直接输入从第几万字开始截取（完全无需章节结构）",
    });

    const winSel = el("select", { class: "select select-sm" },
      ...SLICE_WINDOW_PRESETS.map(([val, lbl]) => el("option", { value: String(val), selected: curWindowRunes === val }, lbl))
    );

    const previewBox = el("pre", {
      class: "pc-novel-slice-preview",
    }, node.novelText ? node.novelText.slice(0, 700) + (node.novelText.length > 700 ? "\n……" : "") : "点击「预览该位置原文」或下方搜索结果查看片段…");

    const fetchPreviewSlice = async (payload) => {
      try {
        const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
          windowRunes: curWindowRunes,
          ...payload,
        });
        previewSlice = res;
        curStartRune = Number(res.startRune || 0);
        rangeInput.value = String(curStartRune);
        wanInput.value = (curStartRune / 10000).toFixed(2);
        syncPosLabel();
        const txt = String(res.text || "");
        previewBox.textContent = `【${res.label}】\n\n` + txt.slice(0, 900) + (txt.length > 900 ? "\n\n……（后续内容已就绪，点击右下「应用此选段」即可载入拆解）" : "");
      } catch (e) {
        toast(e?.message || "提取原文片段失败");
      }
    };

    rangeInput.addEventListener("input", () => {
      curStartRune = clampInt(rangeInput.value, 0, totalRunes, 0);
      wanInput.value = (curStartRune / 10000).toFixed(2);
      syncPosLabel();
    });
    rangeInput.addEventListener("change", () => {
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    wanInput.addEventListener("change", () => {
      const wan = Math.max(0, Number(wanInput.value) || 0);
      curStartRune = Math.min(Math.max(0, totalRunes - 1000), Math.round(wan * 10000));
      rangeInput.value = String(curStartRune);
      syncPosLabel();
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    winSel.addEventListener("change", () => {
      curWindowRunes = Number(winSel.value) || 12000;
      void fetchPreviewSlice({ mode: "char_window", startRune: curStartRune });
    });

    // Full-text keyword search & segment browser
    const searchIn = el("input", {
      class: "input",
      type: "search",
      placeholder: "输入人物名 / 关键道具 / 台词 / 名场面词（如：掌天瓶、墨大夫、筑基、退婚）回车秒搜全书…",
      style: { flex: "1" },
    });
    const resultsBox = el("div", { class: "col pc-novel-search-results", style: { gap: "6px" } });

    const renderSegmentBrowser = (segs, segOffset, totalSegs) => {
      clear(resultsBox);
      resultsBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } },
          book.structureKind === "unstructured_blocks"
            ? `自动切分剧情片区（共 ${totalSegs} 段，每段约 3200 字，无章回文本也可直接点选）：`
            : `全书片区与识别到的目录（共 ${totalSegs} 段，当前第 ${segOffset + 1}~${Math.min(totalSegs, segOffset + segs.length)} 段）：`
        ),
        el("div", { class: "row", style: { gap: "4px" } },
          segOffset > 0 ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const nextOff = Math.max(0, segOffset - 80);
              const r = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=${nextOff}&limit=80`);
              renderSegmentBrowser(r.segments || [], nextOff, r.total || totalSegs);
            },
          }, "‹ 上一页") : null,
          segOffset + segs.length < totalSegs ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const nextOff = segOffset + 80;
              const r = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?offset=${nextOff}&limit=80`);
              renderSegmentBrowser(r.segments || [], nextOff, r.total || totalSegs);
            },
          }, "下一页 ›") : null
        )
      ));
      segs.forEach((sg) => {
        resultsBox.appendChild(el("div", {
          class: "pc-novel-hit-row",
          onClick: () => { void fetchPreviewSlice({ mode: "char_window", startRune: sg.runeStart }); },
        },
          el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
            el("strong", { style: { fontSize: "12px" } }, sg.title),
            el("span", { class: "muted mono", style: { fontSize: "11px", flexShrink: "0" } }, `${(sg.runeStart / 10000).toFixed(2)}万字`)
          ),
          sg.preview ? el("span", { class: "muted", style: { fontSize: "11px" } }, sg.preview) : null
        ));
      });
    };

    const runKeywordSearch = async () => {
      const q = searchIn.value.trim();
      if (!q) {
        renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);
        return;
      }
      clear(resultsBox);
      resultsBox.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, `正在检索全书 ${formatRuneCount(totalRunes)} 中的「${q}」…`));
      try {
        const res = await api("GET", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}?q=${encodeURIComponent(q)}&limit=10`);
        const hits = Array.isArray(res?.searchHits) ? res.searchHits : [];
        clear(resultsBox);
        if (!hits.length) {
          resultsBox.appendChild(el("div", { class: "muted", style: { fontSize: "12px", padding: "8px 0" } }, `未找到包含「${q}」的段落，请换个关键词试试。`));
          return;
        }
        resultsBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, `找到 ${hits.length} 处名场面位置（点击任一结果自动截取该处前后剧情）：`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              searchIn.value = "";
              renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);
            },
          }, "返回片区浏览")
        ));
        hits.forEach((h) => {
          resultsBox.appendChild(el("div", {
            class: "pc-novel-hit-row",
            onClick: () => { void fetchPreviewSlice({ mode: "around_rune", aroundRune: h.runeOffset }); },
          },
            el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
              el("strong", { style: { fontSize: "12px", color: "var(--accent)" } }, `🎯 ${h.segmentTitle || `位置 #${h.index + 1}`}`),
              el("span", { class: "badge mono" }, `${h.percent.toFixed(1)}% · ${(h.runeOffset / 10000).toFixed(2)}万字`)
            ),
            el("span", { style: { fontSize: "11.5px", lineHeight: "1.45" } }, h.snippet)
          ));
        });
      } catch (e) {
        toast(e?.message || "全文检索失败");
      }
    };

    searchIn.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        ev.preventDefault();
        void runKeywordSearch();
      }
    });

    renderSegmentBrowser(initData.segments || [], 0, initData.total || 0);

    const body = el("div", { class: "col", style: { gap: "12px", minWidth: "min(760px, 90vw)" } },
      el("div", { class: "card col", style: { gap: "8px", padding: "10px 12px", background: "var(--paper)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
          posLabel,
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { void fetchPreviewSlice({ mode: "opening" }); },
            }, "🔥 跳至黄金开篇"),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "起始万字："),
            wanInput,
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "截取长度："),
            winSel
          )
        ),
        rangeInput,
        previewBox
      ),
      el("div", { class: "row", style: { gap: "6px" } },
        searchIn,
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: runKeywordSearch }, "🔍 全书检索定位")
      ),
      resultsBox
    );

    showModal(`📚 全书选段与名场面检索 · 《${book.title || node.novelTitle || "长篇小说"}》（${formatRuneCount(totalRunes)}）`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          node.sliceWindowRunes = curWindowRunes;
          if (!previewSlice) {
            try {
              previewSlice = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
                mode: "char_window",
                startRune: curStartRune,
                windowRunes: curWindowRunes,
              });
            } catch (e) {
              toast(e?.message || "提取选段失败");
              return;
            }
          }
          applySliceResultToSourceNode(node, book, previewSlice);
          recordEdit(true);
          closeModal();
          if (typeof onApplied === "function") onApplied();
          toast(`已载入选段：${node.sliceLabel}`);
        },
      }, "✅ 应用此选段（送入拆解）"),
    ]);
  }

  async function openSwitchHistoryBookModal(node) {
    try {
      const res = await api("GET", "/api/canvas/novel/books");
      const items = Array.isArray(res?.items) ? res.items : [];
      if (!items.length) {
        toast("暂无历史导入的长篇小说书源");
        return;
      }
      const list = el("div", { class: "col", style: { gap: "6px", maxHeight: "50vh", overflowY: "auto", minWidth: "min(520px, 84vw)" } });
      items.forEach((bk) => {
        list.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", alignItems: "center", padding: "8px 12px", gap: "10px" } },
          el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
            el("strong", null, `《${bk.title}》`),
            el("span", { class: "muted mono", style: { fontSize: "11.5px" } },
              `${formatRuneCount(bk.totalRunes)} · 共 ${bk.segmentCount} 段${bk.fileName ? " · " + bk.fileName : ""}`
            )
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              const sl = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(bk.id)}/slice`, {
                mode: "opening",
                windowRunes: node.sliceWindowRunes || 12000,
              });
              node.novelTitle = bk.title || node.novelTitle;
              applySliceResultToSourceNode(node, bk, sl);
              recordEdit(true);
              closeModal();
              toast(`已切换至《${bk.title}》黄金开篇片段`);
            },
          }, "选用此书")
        ));
      });
      showModal("已导入的长篇书源库", list, [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")]);
    } catch (e) {
      toast(e?.message || "加载书源列表失败");
    }
  }

  // ==================== Node 1: Novel Source & Fullscreen Episode Review Studio (#318) ====================
  function getSplitSelectValue(node) {
    if (node.splitMode !== "episodes") return "single";
    return node.episodeCountMode === "custom" ? "episodes_custom" : "episodes_auto";
  }

  function applySplitSelectValue(node, val) {
    if (val === "single") {
      node.splitMode = "single";
    } else if (val === "episodes_custom") {
      node.splitMode = "episodes";
      node.episodeCountMode = "custom";
    } else {
      node.splitMode = "episodes";
      node.episodeCountMode = "auto";
    }
  }

  async function importNovelFileIntoNode(node, f) {
    if (!f) return false;
    importingBookIds.add(node.id);
    if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
    else renderWorkspace();
    try {
      const buf = await f.arrayBuffer();
      const decoded = decodeNovelFileBytes(buf);
      if (!decoded.trim()) {
        toast("文件内容为空");
        return false;
      }
      const baseName = f.name
        .replace(/\.(txt|md|markdown)$/i, "")
        .replace(/[《》「」『』]/g, " ")
        .replace(/\s+/g, " ")
        .trim();
      const approxLen = decoded.length;
      if (approxLen > LARGE_NOVEL_THRESHOLD_RUNES) {
        const fd = new FormData();
        fd.append("title", baseName || node.novelTitle || "");
        fd.append("windowRunes", String(node.sliceWindowRunes || 12000));
        fd.append("file", new Blob([decoded], { type: "text/plain;charset=utf-8" }), f.name);
        const res = await api("POST", "/api/canvas/novel/books/import", fd);
        node.novelTitle = res.book?.title || baseName || node.novelTitle;
        node.splitMode = "episodes";
        node.episodeCountMode = node.episodeCountMode || "auto";
        applySliceResultToSourceNode(node, res.book, res.initialSlice);
        recordEdit(true);
        toast(`已挂载全本《${node.novelTitle}》（${formatRuneCount(res.book?.totalRunes)}），默认截取黄金开篇，可点「🔍 选段/搜剧情」定位任意位置`);
      } else {
        node.bookId = "";
        node.bookTotalRunes = 0;
        node.sliceLabel = "";
        node.novelText = decoded;
        if (baseName) node.novelTitle = baseName;
        recordEdit(true);
        toast(`已导入《${node.novelTitle || f.name}》（${formatNovelCharCount(decoded)}）`);
      }
      return true;
    } catch (e) {
      toast(e?.message || "导入小说文件失败");
      return false;
    } finally {
      importingBookIds.delete(node.id);
      if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
      else renderWorkspace();
    }
  }

  async function runNovelAnalyze(node, { modelRefOverride = "" } = {}) {
    if (!String(node.novelText || "").trim() && !node.bookId) {
      toast("请先粘贴小说原文或点击「📂 导入小说」");
      return false;
    }
    if (analyzingIds.has(node.id)) return false;
    analyzingIds.add(node.id);
    if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
    else renderWorkspace();

    const isEpAuto = node.splitMode === "episodes" && node.episodeCountMode !== "custom";
    const isImgAuto = node.imageCountMode !== "custom";
    const curTextSig = computeNovelTextSig(node.novelText);
    const existingEps = Array.isArray(node.episodes) ? node.episodes : [];
    const shouldAppend = existingEps.length > 0 && (
      node.episodeWriteMode === "append"
      || (node.episodeWriteMode !== "replace" && Boolean(node.lastAnalyzedTextSig) && node.lastAnalyzedTextSig !== curTextSig)
    );

    try {
      const bNode = findConnectedNode(node.id, "novel_bible");
      const hasLockedBible = countBibleLockedRefs(bNode) > 0;
      const effectiveIncremental = Boolean(node.incrementalBible || shouldAppend || (hasLockedBible && node.incrementalBible !== false));
      if (effectiveIncremental && !node.incrementalBible) {
        node.incrementalBible = true;
      }
      const existingBible = (effectiveIncremental && bNode) ? buildNovelBibleFromNode(bNode, node) : null;
      const effectivePrevCtx = String(node.previousContext || "").trim()
        || (shouldAppend ? buildPreviousContextFromEpisodes(existingEps) : "");
      const res = await api("POST", "/api/canvas/novel/analyze", {
        title: node.novelTitle || "",
        text: node.novelText,
        bookId: node.bookId || "",
        startRune: node.sliceStartRune || 0,
        windowRunes: node.sliceWindowRunes || 12000,
        existingBible,
        incrementalBible: effectiveIncremental,
        splitMode: node.splitMode || "single",
        episodeCount: isEpAuto ? 0 : (node.episodeCount || 3),
        episodeCountAuto: isEpAuto,
        defaultImageCount: isImgAuto ? 0 : (node.defaultImageCount || 7),
        imageCountAuto: isImgAuto,
        narrativePov: node.narrativePov || "first_person",
        adaptStyle: node.adaptStyle === "faithful_immersive" ? "faithful_immersive" : "viral_hook",
        previousContext: effectivePrevCtx,
        direction: node.direction || "",
        modelRef: modelRefOverride || node.modelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      });
      if (res?.bible) {
        if (res.bible.title && !node.novelTitle) node.novelTitle = res.bible.title;
        if (bNode) {
          mergeAnalyzedBibleIntoNode(bNode, res.bible, effectiveIncremental);
          // If linked to a saved library Bible and incremental merge added new chapter entities, auto-sync back.
          if (effectiveIncremental && bNode.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_")) {
            void syncBibleToLibrary(bNode, { silent: true });
          }
        }
      }
      const srcTag = detectEpisodeSourceLabel(node);
      let addedCount = 0;
      if (Array.isArray(res?.episodes) && res.episodes.length) {
        const mapped = res.episodes.map((ep, i) => ({
          id: ep.id || shortId("tp"),
          index: i,
          topic: ep.topic || "",
          sourceLabel: srcTag,
          openingHook: ep.openingHook || "",
          angle: ep.angle || "",
          sourceExcerpt: ep.sourceExcerpt || "",
          payoff: ep.payoff || "",
          cliffhanger: ep.cliffhanger || "",
          suspense: ep.suspense || "",
          imageCount: clampInt(ep.imageCount, 4, 12, node.defaultImageCount || 7),
          enabled: true,
          status: "pending",
        }));
        addedCount = mapped.length;
        if (shouldAppend) {
          node.episodes = [...existingEps, ...mapped].map((ep, idx) => ({ ...ep, index: idx }));
        } else {
          node.episodes = mapped;
        }
      }
      node.lastAnalyzedTextSig = curTextSig;
      node.aiPacingReason = String(res?.pacingReason || "").trim();
      node.aiStoryCore = String(res?.storyCore || "").trim();
      if (res?.recommendedStyle) {
        const dNode = findConnectedNode(node.id, "novel_director");
        if (bNode && !bNode.styleUserPicked) {
          applyCanonicalNovelStyle(bNode, res.recommendedStyle, { userPicked: false, dirNode: dNode });
        } else if (!bNode && dNode && !dNode.styleUserPicked) {
          dNode.style1 = res.recommendedStyle;
        }
      }
      recordEdit(true);
      if (typeof autoSaveExecutedCanvas === "function") {
        void autoSaveExecutedCanvas({ reason: "novel_analyze" });
      }
      const cCnt = bNode?.characters?.length || res?.bible?.characters?.length || 0;
      const pCnt = bNode?.props?.length || res?.bible?.props?.length || 0;
      const sCnt = bNode?.scenes?.length || res?.bible?.scenes?.length || 0;
      toast(
        shouldAppend
          ? `已追加 ${addedCount} 集（保留前章 ${existingEps.length} 集，共 ${node.episodes.length} 集）；设定圣经增量合并至 ${cCnt} 人物 / ${pCnt} 道具 / ${sCnt} 场景`
          : `拆解完成：共 ${cCnt} 人物 / ${pCnt} 道具 / ${sCnt} 场景，生成 ${node.episodes.length} 集推文大纲`
      );
      return true;
    } catch (e) {
      toast(e?.message || "AI 拆解小说失败");
      return false;
    } finally {
      analyzingIds.delete(node.id);
      if (activeSourceStudio && activeSourceStudio.nodeId === node.id) activeSourceStudio.paintAll();
      else renderWorkspace();
    }
  }

  function closeSourceStudio() {
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
  }

  function openSourceReviewStudio(node, { focusEpId = "" } = {}) {
    if (!node) return;
    if (xhsBatch && typeof xhsBatch.closeReviewStudio === "function") {
      xhsBatch.closeReviewStudio();
    }
    if (activeBibleStudio && typeof activeBibleStudio.close === "function") {
      activeBibleStudio.close();
    }
    if (activeSourceStudio) {
      if (activeSourceStudio.nodeId === node.id) {
        if (focusEpId) activeSourceStudio.focusEpisode(focusEpId);
        else activeSourceStudio.paintAll();
        return;
      }
      activeSourceStudio.close();
    }

    let highlightedEpId = focusEpId || "";
    let closed = false;

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "小说原作与分集全屏审稿台",
    });

    const headerEl = el("header", { class: "xhs-studio-header" });
    const sourcePaneEl = el("section", { class: "pc-novel-source-pane" });
    const epHeadEl = el("div", { class: "xhs-studio-main-head" });
    const epScrollEl = el("div", { class: "xhs-studio-main-scroll" });
    const epPaneEl = el("main", { class: "pc-novel-ep-pane" }, epHeadEl, epScrollEl);
    const bodyEl = el("div", { class: "pc-novel-source-studio-body" }, sourcePaneEl, epPaneEl);

    const hiddenFileIn = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
    hiddenFileIn.addEventListener("change", async () => {
      const f = hiddenFileIn.files?.[0];
      hiddenFileIn.value = "";
      if (f) await importNovelFileIntoNode(node, f);
    });

    appendNodes(overlay, headerEl, bodyEl, hiddenFileIn);

    const paintHeader = () => {
      clear(headerEl);
      const isAnalyzing = analyzingIds.has(node.id);
      const isImporting = importingBookIds.has(node.id);
      const eps = Array.isArray(node.episodes) ? node.episodes : [];
      const enabledEps = eps.filter((x) => x.enabled !== false);
      const totalImgs = enabledEps.reduce((sum, x) => sum + (Number(x.imageCount) || 7), 0);

      const titleIn = el("input", {
        class: "input",
        type: "text",
        value: node.novelTitle || "",
        placeholder: "书名 / 企划名",
        style: { width: "180px", fontWeight: "700", padding: "4px 9px", fontSize: "13.5px" },
      });
      titleIn.addEventListener("input", () => {
        node.novelTitle = titleIn.value.trim();
        const bNode = findConnectedNode(node.id, "novel_bible");
        if (bNode && !bNode.novelTitle) bNode.novelTitle = node.novelTitle;
        recordEdit(false);
      });

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => close() }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title" }, "📖 小说原作与分集审稿台"),
        titleIn,
        el("span", { class: "badge mono", "data-source-rune-stat": "1" }, formatNovelCharCount(node.novelText)),
        node.bookId ? el("span", { class: "badge badge-accent mono" }, `📚 全书 ${formatRuneCount(node.bookTotalRunes)}`) : null,
        el("span", { class: "muted mono xhs-studio-stat-pill" }, `分集 ${enabledEps.length}/${eps.length} · 预计 ${totalImgs} 张图`)
      );

      const hasMoreNext = Boolean(node.bookId && node.bookTotalRunes > 0 && node.sliceEndRune < node.bookTotalRunes);
      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: isImporting,
          onClick: () => hiddenFileIn.click(),
        }, isImporting ? "⏳ 索引中…" : "📂 导入小说"),
        node.bookId ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openBookNavigatorModal(node, () => paintAll()),
        }, "🔍 选段 / 搜名场面") : null,
        hasMoreNext ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
                mode: "char_window",
                startRune: node.sliceEndRune,
                windowRunes: node.sliceWindowRunes || 12000,
              });
              applySliceResultToSourceNode(node, null, res);
              node.incrementalBible = true;
              recordEdit(false);
              paintAll();
              toast(`已切入下一段：${res.label}`);
            } catch (e) {
              toast(e?.message || "切入下一段失败");
            }
          },
        }, "⏭ 接力下一段") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: isAnalyzing,
          onClick: () => { void runNovelAnalyze(node); },
        }, isAnalyzing ? "✨ 正在拆解设定与分集…" : "✨ AI 拆解当前选段"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "保存并回到画布 (Ctrl/Cmd+S)",
          onClick: () => close(),
        }, "✅ 完成并返回")
      );
      appendNodes(headerEl, leftGroup, rightGroup);
    };

    const paintSourcePane = () => {
      clear(sourcePaneEl);
      const isAnalyzing = analyzingIds.has(node.id);

      const splitVal = getSplitSelectValue(node);
      const splitSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "160px" } },
        el("option", { value: "episodes_auto", selected: splitVal === "episodes_auto" }, "✨ AI 推荐段数（按剧情连贯自适应）"),
        el("option", { value: "episodes_custom", selected: splitVal === "episodes_custom" }, "多集拆解 · 自填段数"),
        el("option", { value: "single", selected: splitVal === "single" }, "单篇高能精华（1 篇）")
      );
      splitSel.addEventListener("change", () => {
        applySplitSelectValue(node, splitSel.value);
        recordEdit(false);
        paintSourcePane();
      });

      const epCntIn = el("input", {
        class: "input",
        type: "number",
        min: "2",
        max: "15",
        value: String(node.episodeCount || 3),
        style: { width: "66px", padding: "4px 6px" },
        title: "自填拆解集数（2~15 集）",
      });
      epCntIn.addEventListener("change", () => {
        node.episodeCount = clampInt(epCntIn.value, 2, 15, 3);
        epCntIn.value = String(node.episodeCount);
        recordEdit(false);
      });

      const imgModeSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "150px" } },
        el("option", { value: "auto", selected: node.imageCountMode !== "custom" }, "✨ 每集张数 · AI 推荐"),
        el("option", { value: "custom", selected: node.imageCountMode === "custom" }, "每集张数 · 自填")
      );
      imgModeSel.addEventListener("change", () => {
        node.imageCountMode = imgModeSel.value === "custom" ? "custom" : "auto";
        recordEdit(false);
        paintSourcePane();
      });

      const imgCntIn = el("input", {
        class: "input",
        type: "number",
        min: "4",
        max: "12",
        value: String(node.defaultImageCount || 7),
        style: { width: "64px", padding: "4px 6px" },
        title: "自填每集图片张数（4~12 张）",
      });
      imgCntIn.addEventListener("change", () => {
        node.defaultImageCount = clampInt(imgCntIn.value, 4, 12, 7);
        imgCntIn.value = String(node.defaultImageCount);
        recordEdit(false);
      });

      const povSel = el("select", { class: "select select-sm", style: { flex: "1" } },
        ...NOVEL_POV_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.narrativePov || "first_person") === val }, lbl))
      );
      povSel.addEventListener("change", () => {
        node.narrativePov = povSel.value;
        const bNode = findConnectedNode(node.id, "novel_bible");
        if (bNode) bNode.narrativePov = node.narrativePov;
        recordEdit(false);
      });

      const adaptStyleSel = el("select", { class: "select select-sm", style: { flex: "1" }, title: "选择推文改编节奏风格" },
        ...NOVEL_ADAPT_STYLE_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.adaptStyle || "viral_hook") === val }, lbl))
      );
      adaptStyleSel.addEventListener("change", () => {
        node.adaptStyle = adaptStyleSel.value;
        recordEdit(false);
      });

      const modelPicker = createTextModelPicker(
        modRes,
        node.modelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
        "canvas",
        (val) => {
          node.modelRef = val;
          recordEdit(false);
        }
      );
      modelPicker.el.style.flex = "1";

      const dirIn = el("input", {
        class: "input",
        type: "text",
        value: node.direction || "",
        placeholder: "可选：改编重点或侧重（如：突出主角反杀名场面、保留原著经典台词）…",
        style: { fontSize: "12.5px" },
      });
      dirIn.addEventListener("input", () => {
        node.direction = dirIn.value;
        recordEdit(false);
      });

      const incChk = el("input", {
        type: "checkbox",
        checked: Boolean(node.incrementalBible),
        onChange: () => {
          node.incrementalBible = incChk.checked;
          recordEdit(false);
        },
      });

      const writeModeSel = el("select", {
        class: "select select-sm",
        style: { flex: "1" },
        title: "已有分集时，再次点 AI 拆解是保留前章追加，还是覆盖重拆",
      },
        el("option", { value: "auto", selected: (node.episodeWriteMode || "auto") === "auto" }, "✨ 智能（新章自动追加 / 同章覆盖重拆）"),
        el("option", { value: "append", selected: node.episodeWriteMode === "append" }, "＋ 始终追加到现有分集后（保留前章）"),
        el("option", { value: "replace", selected: node.episodeWriteMode === "replace" }, "↻ 覆盖重拆当前分集")
      );
      writeModeSel.addEventListener("change", () => {
        node.episodeWriteMode = writeModeSel.value;
        recordEdit(false);
      });

      let prevCtxBox = null;
      if (node.previousContext) {
        const prevTa = el("textarea", {
          class: "textarea",
          rows: "2",
          style: { fontSize: "11.5px", lineHeight: "1.5", minHeight: "48px" },
          placeholder: "上一章结尾状态与悬念（将自动喂给 AI 衔接本章开头）…",
        });
        prevTa.value = node.previousContext;
        prevTa.addEventListener("input", () => {
          node.previousContext = prevTa.value;
          recordEdit(false);
        });
        prevCtxBox = el("div", { class: "col", style: { gap: "4px", padding: "7px 8px", borderRadius: "8px", background: "rgba(181, 83, 47, 0.06)", border: "1px solid rgba(181, 83, 47, 0.22)" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontSize: "11.5px", fontWeight: "600", color: "var(--accent)" } }, "🔗 前情承接（已自动带入上章结尾）"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              onClick: () => {
                node.previousContext = "";
                recordEdit(false);
                paintSourcePane();
              },
            }, "清空")
          ),
          prevTa
        );
      }

      const strategyBox = el("div", { class: "pc-novel-source-strategy" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "拆解段数"),
          splitSel,
          splitVal === "episodes_custom" ? epCntIn : null,
          splitVal === "episodes_custom" ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "集") : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "每集张数"),
          imgModeSel,
          node.imageCountMode === "custom" ? imgCntIn : null,
          node.imageCountMode === "custom" ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "张") : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "改编节奏"),
          adaptStyleSel
        ),
        (Array.isArray(node.episodes) && node.episodes.length > 0) ? el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "分集写入"),
          writeModeSel
        ) : null,
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          povSel,
          modelPicker.el
        ),
        dirIn,
        prevCtxBox,
        el("label", { class: "row muted", style: { gap: "5px", alignItems: "center", fontSize: "11.5px", cursor: "pointer" } },
          incChk,
          el("span", null, "🔒 连载增量合并设定圣经（保留老角色外貌与全部定妆图，仅追加新出场角色/道具/场景）")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { width: "100%", marginTop: "2px" },
          disabled: isAnalyzing,
          onClick: () => { void runNovelAnalyze(node, { modelRefOverride: modelPicker.value || "" }); },
        }, isAnalyzing ? "✨ 正在拆解人物/道具/场景与分集…" : "✨ AI 拆解当前选段（提取设定圣经 + 分集）")
      );

      const novelTa = el("textarea", {
        class: "textarea pc-novel-source-ta",
        placeholder: "粘贴当前要拆解的小说原文（超过 1.8 万字粘贴或点击右上「📂 导入小说」将自动转为高速全本书源索引，零卡顿选段与全文检索）…",
      });
      novelTa.value = node.novelText || "";
      novelTa.addEventListener("input", () => {
        node.novelText = novelTa.value;
        const badge = headerEl.querySelector("[data-source-rune-stat]");
        if (badge) badge.textContent = formatNovelCharCount(node.novelText);
        recordEdit(false);
      });
      novelTa.addEventListener("change", async () => {
        if ([...node.novelText].length > LARGE_NOVEL_THRESHOLD_RUNES && !node.bookId) {
          try {
            const imp = await api("POST", "/api/canvas/novel/books/import", {
              title: node.novelTitle || "长篇小说",
              text: node.novelText,
              windowRunes: node.sliceWindowRunes || 12000,
            });
            applySliceResultToSourceNode(node, imp.book, imp.initialSlice);
            recordEdit(false);
            paintAll();
            toast(`检测到超长文本（${formatRuneCount(imp.book?.totalRunes)}），已自动建索引并截取黄金开篇`);
          } catch {}
        }
      });

      const subBar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexShrink: "0" } },
        el("strong", { style: { fontSize: "13px" } }, node.bookId ? `📄 当前截取选段原文（${node.sliceLabel || "已挂载全本"}）` : "📄 小说原文审阅与微调"),
        el("button", {
          type: "button",
          class: "pc-link-btn",
          onClick: async () => toast((await copyText(node.novelText || "")) ? "已复制当前选段原文" : "复制失败"),
        }, "📋 复制原文")
      );

      appendNodes(sourcePaneEl, strategyBox, subBar, novelTa);
    };

    const paintEpisodesPane = () => {
      clear(epHeadEl);
      clear(epScrollEl);

      const eps = Array.isArray(node.episodes) ? node.episodes : [];
      const enabledCount = eps.filter((x) => x.enabled !== false).length;
      const totalImgs = eps.filter((x) => x.enabled !== false).reduce((sum, x) => sum + (Number(x.imageCount) || 7), 0);
      const isAnalyzing = analyzingIds.has(node.id);

      appendNodes(epHeadEl,
        el("div", { class: "col", style: { gap: "4px", flex: "1", minWidth: "0" } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("h2", { class: "xhs-studio-topic-heading" }, `📋 分集大纲审校（已启用 ${enabledCount}/${eps.length} 集 · 合计 ${totalImgs} 张）`)
          ),
          node.aiStoryCore
            ? el("div", { class: "pc-novel-pacing-note", style: { background: "rgba(181, 83, 47, 0.08)", borderColor: "rgba(181, 83, 47, 0.24)" } }, `💡 故事核与信息差：${node.aiStoryCore}`)
            : null,
          node.aiPacingReason
            ? el("div", { class: "pc-novel-pacing-note" }, `✨ AI 推荐说明：${node.aiPacingReason}`)
            : (!node.aiStoryCore ? el("span", { class: "muted", style: { fontSize: "12px" } }, "每集大纲将直接送入右侧「设定圣经 + 漫画推文导演台」生成分镜，可在此逐集精修开场钩子、因果细纲、阶段兑现与断章悬念。") : null)
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: isAnalyzing,
            title: "按左侧当前原文与段数/张数配置，由 AI 拆解提取设定圣经与逐集大纲",
            onClick: () => { void runNovelAnalyze(node); },
          }, isAnalyzing ? "✨ 拆解中…" : (eps.length ? "✨ AI 拆解" : "✨ AI 拆解")),
          eps.length ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "保留当前章分段与设定圣经定妆图，继续做下一章（支持另开续章画布或同画布追加）",
            onClick: () => openContinueNextChapterModal(node),
          }, "📖 续做下一章") : null,
          eps.length ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              const allOn = eps.every((x) => x.enabled !== false);
              eps.forEach((x) => { x.enabled = !allOn; });
              recordEdit(false);
              paintHeader();
              paintEpisodesPane();
            },
          }, eps.every((x) => x.enabled !== false) ? "全部停用" : "全部启用") : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              const newEp = {
                id: shortId("tp"),
                index: eps.length,
                topic: `第 ${eps.length + 1} 集：新增高能剧情`,
                openingHook: "",
                angle: "",
                sourceExcerpt: "",
                payoff: "",
                cliffhanger: "",
                suspense: "",
                imageCount: node.defaultImageCount || 7,
                enabled: true,
                status: "pending",
              };
              node.episodes = [...eps, newEp];
              highlightedEpId = newEp.id;
              recordEdit(false);
              paintHeader();
              paintEpisodesPane();
              requestAnimationFrame(() => {
                const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${newEp.id}"]`);
                if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
              });
            },
          }, "＋ 新增一集")
        )
      );

      if (!eps.length) {
        epScrollEl.appendChild(el("div", { class: "xhs-studio-empty" },
          el("strong", { style: { fontSize: "15px" } }, isAnalyzing ? "✨ AI 正在分析原文提取设定与分集…" : "尚未拆解推文分集"),
          el("p", { class: "muted", style: { margin: "6px 0 14px", maxWidth: "460px", lineHeight: "1.6" } },
            "在左侧选择「✨ AI 推荐段数」与「✨ AI 推荐张数」（或手动填写），点击右上「✨ AI 拆解当前选段」，即可一次生成人物/道具/场景设定圣经与逐集爆款大纲。"
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            disabled: isAnalyzing,
            onClick: () => { void runNovelAnalyze(node); },
          }, isAnalyzing ? "✨ 拆解中…" : "✨ 立即 AI 拆解")
        ));
        return;
      }

      const cardsWrap = el("div", { class: "col", style: { gap: "12px" } });
      eps.forEach((ep, idx) => {
        const chk = el("input", {
          type: "checkbox",
          checked: ep.enabled !== false,
          title: "勾选后本集将送入导演台出图",
          onChange: () => {
            ep.enabled = chk.checked;
            recordEdit(false);
            paintHeader();
            paintEpisodesPane();
          },
        });
        const topicIn = el("input", {
          class: "input",
          type: "text",
          value: ep.topic || "",
          placeholder: "爆款悬念主标题（14~28字）",
          style: { flex: "1", fontWeight: "600", fontSize: "13.5px" },
        });
        topicIn.addEventListener("input", () => {
          ep.topic = topicIn.value;
          recordEdit(false);
        });

        const cntIn = el("input", {
          class: "input",
          type: "number",
          min: "3",
          max: "12",
          value: String(ep.imageCount || 7),
          style: { width: "62px", padding: "4px 6px" },
          title: "本集配图张数（3~12 张）",
        });
        cntIn.addEventListener("change", () => {
          ep.imageCount = clampInt(cntIn.value, 3, 12, node.defaultImageCount || 7);
          cntIn.value = String(ep.imageCount);
          recordEdit(false);
          paintHeader();
        });

        const openingHookIn = el("input", {
          class: "input",
          type: "text",
          value: ep.openingHook || "",
          placeholder: "首屏 3 秒具象开场钩子（反常画面 / 逼人处境 / 物证穿帮 / 点睛独白，将直接喂给第 1 页封面）…",
          style: { fontSize: "12.5px" },
        });
        openingHookIn.addEventListener("input", () => {
          ep.openingHook = openingHookIn.value;
          recordEdit(false);
        });

        const angleIn = el("input", {
          class: "input",
          type: "text",
          value: ep.angle || "",
          placeholder: "核心信息差 / 情绪冲突抓手（谁知情、谁误判、看点在哪）…",
          style: { fontSize: "12.5px" },
        });
        angleIn.addEventListener("input", () => {
          ep.angle = angleIn.value;
          recordEdit(false);
        });

        const excerptTa = el("textarea", {
          class: "textarea xhs-studio-theme-ta",
          rows: "4",
          style: { minHeight: "106px", fontSize: "13px", lineHeight: "1.65" },
          placeholder: "因果咬合的连贯情节细纲（因为→所以→但是→所以）：写清看得见的动作、物证变化与 1~2 句原著锋芒短台词…",
        });
        excerptTa.value = ep.sourceExcerpt || "";
        excerptTa.addEventListener("input", () => {
          ep.sourceExcerpt = excerptTa.value;
          recordEdit(false);
        });
        bindAutoGrowAssetTa(excerptTa, 106, 300);

        const payoffIn = el("input", {
          class: "input",
          type: "text",
          value: ep.payoff || "",
          placeholder: "本集砸实的具体阶段结果（先喂肉：救下谁 / 赢回哪口气 / 拿到什么筹码 / 关系挪到哪一步）…",
          style: { fontSize: "12.5px" },
        });
        payoffIn.addEventListener("input", () => {
          ep.payoff = payoffIn.value;
          recordEdit(false);
        });

        const cliffIn = el("input", {
          class: "input",
          type: "text",
          value: ep.cliffhanger || "",
          placeholder: "从结果自然长出的具象新险境或致命疑问（严禁“更大危机才刚开始”等万能空话）…",
          style: { fontSize: "12.5px" },
        });
        cliffIn.addEventListener("input", () => {
          ep.cliffhanger = cliffIn.value;
          recordEdit(false);
        });

        const suspenseIn = el("input", {
          class: "input",
          type: "text",
          value: ep.suspense || "",
          placeholder: "可选：留待后文回收的长线未解暗线/伏笔…",
          style: { fontSize: "12.5px" },
        });
        suspenseIn.addEventListener("input", () => {
          ep.suspense = suspenseIn.value;
          recordEdit(false);
        });

        const card = el("article", {
          class: "xhs-studio-slide-card pc-bible-studio-card"
            + (highlightedEpId === ep.id ? " is-highlighted" : "")
            + (ep.enabled === false ? " is-off" : ""),
          style: ep.enabled === false ? { opacity: "0.58" } : {},
          "data-novel-ep-id": ep.id,
        },
          el("div", { class: "xhs-studio-card-head" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flex: "1", minWidth: "200px" } },
              chk,
              el("span", { class: "pc-xhs-slide-num mono is-cover" }, `E${idx + 1}`),
              ep.sourceLabel ? el("span", { class: "badge", style: { fontSize: "10.5px", whiteSpace: "nowrap" }, title: `来源选段：${ep.sourceLabel}` }, ep.sourceLabel) : null,
              topicIn
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "张数"),
              cntIn,
              idx > 0 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "上移一集",
                onClick: () => {
                  [node.episodes[idx - 1], node.episodes[idx]] = [node.episodes[idx], node.episodes[idx - 1]];
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintEpisodesPane();
                },
              }, "↑") : null,
              idx < eps.length - 1 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "下移一集",
                onClick: () => {
                  [node.episodes[idx], node.episodes[idx + 1]] = [node.episodes[idx + 1], node.episodes[idx]];
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintEpisodesPane();
                },
              }, "↓") : null,
              eps.length > 1 ? el("button", {
                type: "button",
                class: "icon-btn",
                title: "删除本集",
                onClick: () => {
                  node.episodes.splice(idx, 1);
                  node.episodes.forEach((x, k) => { x.index = k; });
                  recordEdit(false);
                  paintHeader();
                  paintEpisodesPane();
                },
              }, "×") : null
            )
          ),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🪝 开场钩子（首屏 3 秒抓人切入）"), openingHookIn),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🎯 核心信息差与冲突抓手"), angleIn),
          el("label", { class: "pc-xhs-field" }, el("span", null, "📖 因果细纲与原著锋芒台词（写看得见的动作）"), excerptTa),
          el("label", { class: "pc-xhs-field" }, el("span", null, "🥩 本集阶段兑现（先喂肉）"), payoffIn),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("label", { class: "pc-xhs-field", style: { flex: "1.3", minWidth: "220px" } }, el("span", null, "⚡ 结尾断章钩子（由结果长出新悬念）"), cliffIn),
            el("label", { class: "pc-xhs-field", style: { flex: "1", minWidth: "180px" } }, el("span", null, "🧵 长线伏笔（可选）"), suspenseIn)
          )
        );
        cardsWrap.appendChild(card);
      });
      epScrollEl.appendChild(cardsWrap);
    };

    const paintAll = () => {
      paintHeader();
      paintSourcePane();
      paintEpisodesPane();
    };

    const onKeyDown = (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        recordEdit(false);
        toast("已保存原文与分集修改");
        return;
      }
      if (e.key === "Escape") {
        if (document.querySelector(".modal-backdrop:not([hidden]), .lightbox-backdrop, .media-lightbox, .lb-backdrop")) return;
        e.preventDefault();
        close();
      }
    };

    const close = () => {
      if (closed) return;
      closed = true;
      document.removeEventListener("keydown", onKeyDown);
      overlay.remove();
      activeSourceStudio = null;
      recordEdit(true);
    };

    activeSourceStudio = {
      nodeId: node.id,
      paintAll,
      focusEpisode: (epId) => {
        highlightedEpId = epId;
        paintEpisodesPane();
        requestAnimationFrame(() => {
          const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${epId}"]`);
          if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
        });
      },
      close,
    };

    document.body.appendChild(overlay);
    document.addEventListener("keydown", onKeyDown);
    paintAll();
    if (highlightedEpId) {
      requestAnimationFrame(() => {
        const elCard = epScrollEl.querySelector(`[data-novel-ep-id="${highlightedEpId}"]`);
        if (elCard) elCard.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
  }

  function renderNovelSourceNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });
    const isAnalyzing = analyzingIds.has(node.id);
    const isImporting = importingBookIds.has(node.id);

    const titleIn = el("input", {
      class: "input",
      type: "text",
      value: node.novelTitle || "",
      placeholder: "书名 / 企划名（如：凡人修仙传）",
      style: { flex: "1", minWidth: "0" },
    });
    titleIn.addEventListener("change", () => {
      node.novelTitle = titleIn.value.trim();
      const bNode = findConnectedNode(node.id, "novel_bible");
      if (bNode && !bNode.novelTitle) bNode.novelTitle = node.novelTitle;
      recordEdit(false);
    });

    const fileInput = el("input", { type: "file", accept: ".txt,.md,.markdown", hidden: true });
    const importBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: isImporting,
      title: "导入任意大小 .txt / .md 小说（支持几百万字非结构化全本与 UTF-8/GBK 编码，自动建索引零卡顿）",
      onClick: () => fileInput.click(),
    }, isImporting ? "⏳ 索引中…" : "📂 导入小说");

    fileInput.addEventListener("change", async () => {
      const f = fileInput.files?.[0];
      fileInput.value = "";
      if (f) await importNovelFileIntoNode(node, f);
    });

    // Mounted Long-Novel Navigator Card (shown when a large/million-word book is attached)
    let bookCard = null;
    if (node.bookId) {
      const hasMoreNext = node.bookTotalRunes > 0 && node.sliceEndRune < node.bookTotalRunes;
      bookCard = el("div", { class: "pc-novel-book-banner col", style: { gap: "6px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("span", { style: { fontSize: "11.5px", fontWeight: "600", color: "var(--accent)" } },
            `📚 全本书源：${formatRuneCount(node.bookTotalRunes)}（${node.bookSegmentCount || 1} 片区）`
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", { type: "button", class: "pc-link-btn", onClick: () => openSwitchHistoryBookModal(node) }, "换书"),
            el("button", {
              type: "button",
              class: "pc-link-btn",
              title: "解绑全本书源，仅保留下方当前选段文本",
              onClick: () => {
                node.bookId = "";
                node.bookTotalRunes = 0;
                node.sliceLabel = "";
                recordEdit(true);
              },
            }, "解绑")
          )
        ),
        el("div", { class: "muted mono", style: { fontSize: "11px" } },
          `当前选段：${node.sliceLabel || `${formatNovelCharCount(node.novelText)}`}`
        ),
        el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openBookNavigatorModal(node),
          }, "🔍 选段 / 全书搜名场面"),
          hasMoreNext ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "顺序切入紧邻的下一段原文继续做连载推文，并自动开启设定圣经增量合并",
            onClick: async () => {
              try {
                const res = await api("POST", `/api/canvas/novel/books/${encodeURIComponent(node.bookId)}/slice`, {
                  mode: "char_window",
                  startRune: node.sliceEndRune,
                  windowRunes: node.sliceWindowRunes || 12000,
                });
                applySliceResultToSourceNode(node, null, res);
                node.incrementalBible = true;
                recordEdit(true);
                toast(`已切入下一段：${res.label}（拆解时将增量保留已有角色定妆）`);
              } catch (e) {
                toast(e?.message || "切入下一段失败");
              }
            },
          }, "⏭ 接力下一段") : null
        )
      );
    }

    const charBadge = el("span", { class: "muted mono", style: { fontSize: "11px" } }, formatNovelCharCount(node.novelText));

    const textPreviewTa = el("textarea", {
      class: "textarea",
      rows: node.bookId ? "3" : "4",
      style: { minHeight: node.bookId ? "64px" : "82px", maxHeight: "128px", fontSize: "12px", lineHeight: "1.5" },
      placeholder: "粘贴章节/片段，或点击右上「📂 导入小说」挂载百万字 .txt / .md 全本（支持无章回非结构化文本）…",
    });
    textPreviewTa.value = node.novelText || "";
    textPreviewTa.addEventListener("input", () => {
      node.novelText = textPreviewTa.value;
      charBadge.textContent = formatNovelCharCount(node.novelText);
    });
    textPreviewTa.addEventListener("change", async () => {
      if ([...node.novelText].length > LARGE_NOVEL_THRESHOLD_RUNES && !node.bookId) {
        try {
          const imp = await api("POST", "/api/canvas/novel/books/import", {
            title: node.novelTitle || "长篇小说",
            text: node.novelText,
            windowRunes: node.sliceWindowRunes || 12000,
          });
          applySliceResultToSourceNode(node, imp.book, imp.initialSlice);
          toast(`超长文本已自动转为高速书源索引（全书 ${formatRuneCount(imp.book?.totalRunes)}）`);
        } catch {}
      }
      recordEdit(true);
    });
    textPreviewTa.addEventListener("wheel", (e) => {
      if (textPreviewTa.scrollHeight > textPreviewTa.clientHeight + 2) e.stopPropagation();
    }, { passive: true });

    const analyzeModelPicker = createTextModelPicker(
      modRes,
      node.modelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      "canvas",
      (val) => {
        node.modelRef = val;
        recordEdit(false);
      }
    );
    analyzeModelPicker.el.style.width = "100%";

    // Split count: AI Recommended vs Custom N vs Single (#318)
    const splitVal = getSplitSelectValue(node);
    const splitSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      el("option", { value: "episodes_auto", selected: splitVal === "episodes_auto" }, "✨ AI 推荐段数（按剧情连贯自适应）"),
      el("option", { value: "episodes_custom", selected: splitVal === "episodes_custom" }, "多集拆解 · 自填段数"),
      el("option", { value: "single", selected: splitVal === "single" }, "单篇高能推文（1 篇精华）")
    );
    splitSel.addEventListener("change", () => {
      applySplitSelectValue(node, splitSel.value);
      recordEdit(true);
    });

    const epCntIn = el("input", {
      class: "input",
      type: "number",
      min: "2",
      max: "15",
      value: String(node.episodeCount || 3),
      style: { width: "58px", padding: "4px 6px" },
      title: "将当前选段拆分为几集连载推文（2~15 集）",
    });
    epCntIn.addEventListener("change", () => {
      node.episodeCount = clampInt(epCntIn.value, 2, 15, 3);
      epCntIn.value = String(node.episodeCount);
      recordEdit(false);
    });

    // Per-episode image count: AI Recommended vs Custom M (#318)
    const imgModeSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      el("option", { value: "auto", selected: node.imageCountMode !== "custom" }, "✨ 每集张数 · AI 推荐"),
      el("option", { value: "custom", selected: node.imageCountMode === "custom" }, "每集张数 · 自填")
    );
    imgModeSel.addEventListener("change", () => {
      node.imageCountMode = imgModeSel.value === "custom" ? "custom" : "auto";
      recordEdit(true);
    });

    const imgCntIn = el("input", {
      class: "input",
      type: "number",
      min: "4",
      max: "12",
      value: String(node.defaultImageCount || 7),
      style: { width: "58px", padding: "4px 6px" },
      title: "默认每集图片张数（4~12 张）",
    });
    imgCntIn.addEventListener("change", () => {
      node.defaultImageCount = clampInt(imgCntIn.value, 4, 12, 7);
      imgCntIn.value = String(node.defaultImageCount);
      recordEdit(false);
    });

    const povSel = el("select", { class: "select select-sm", style: { width: "100%" } },
      ...NOVEL_POV_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.narrativePov || "first_person") === val }, lbl))
    );
    povSel.addEventListener("change", () => {
      node.narrativePov = povSel.value;
      const bNode = findConnectedNode(node.id, "novel_bible");
      if (bNode) bNode.narrativePov = node.narrativePov;
      recordEdit(false);
    });

    const adaptStyleSel = el("select", { class: "select select-sm", style: { width: "100%" }, title: "选择改编节奏风格" },
      ...NOVEL_ADAPT_STYLE_OPTIONS.map(([val, lbl]) => el("option", { value: val, selected: (node.adaptStyle || "viral_hook") === val }, lbl))
    );
    adaptStyleSel.addEventListener("change", () => {
      node.adaptStyle = adaptStyleSel.value;
      recordEdit(false);
    });

    const incCheckbox = el("input", {
      type: "checkbox",
      checked: Boolean(node.incrementalBible),
      onChange: () => {
        node.incrementalBible = incCheckbox.checked;
        recordEdit(false);
      },
    });
    const incLabel = el("label", {
      class: "row muted",
      style: { gap: "5px", alignItems: "center", fontSize: "11px", cursor: "pointer" },
      title: "开启后，拆解新片段时保留设定圣经中已有角色的外貌与定妆图，仅增量补充新登场的人物/道具/场景",
    }, incCheckbox, el("span", null, "连载增量合并设定（保留老角色定妆，追加新出场设定）"));

    const analyzeBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      style: { flex: "1" },
      disabled: isAnalyzing,
      onClick: () => { void runNovelAnalyze(node, { modelRefOverride: analyzeModelPicker.value || "" }); },
    }, isAnalyzing ? "✨ 正在拆解…" : "✨ AI 拆解设定与分集");

    const expandStudioBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "打开全屏原文与分集审稿台，同屏精修原文、调整 AI 推荐策略与逐集大纲",
      onClick: () => openSourceReviewStudio(node),
    }, "⛶ 全屏审稿");

    const nextChapterBtn = (Array.isArray(node.episodes) && node.episodes.length > 0) ? el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "封存本章分段并自动复用设定圣经（含定妆图与统一画风），继续制作下一章",
      onClick: () => openContinueNextChapterModal(node),
    }, "📖 续做下一章") : null;

    const epList = el("div", { class: "col pc-novel-ep-list", style: { gap: "5px" } });
    const episodes = Array.isArray(node.episodes) ? node.episodes : [];
    episodes.forEach((ep, idx) => {
      const chk = el("input", {
        type: "checkbox",
        checked: ep.enabled !== false,
        onChange: () => {
          ep.enabled = chk.checked;
          recordEdit(true);
        },
      });
      epList.appendChild(el("div", { class: "pc-novel-ep-row" + (ep.enabled === false ? " is-off" : "") },
        chk,
        el("button", {
          type: "button",
          class: "pc-novel-ep-main",
          title: [ep.topic, ep.openingHook ? `开场钩：${ep.openingHook}` : "", ep.payoff ? `兑现：${ep.payoff}` : "", ep.cliffhanger ? `断章：${ep.cliffhanger}` : ""].filter(Boolean).join("\n"),
          onClick: () => openSourceReviewStudio(node, { focusEpId: ep.id }),
        },
          el("span", { class: "pc-novel-ep-idx mono" }, `E${idx + 1}`),
          ep.sourceLabel ? el("span", { class: "badge", style: { fontSize: "10px", padding: "0 4px", flexShrink: "0" } }, ep.sourceLabel) : null,
          el("span", { class: "pc-novel-ep-title" }, ep.topic || "点击进入全屏审稿台填写标题"),
          el("span", { class: "badge mono" }, `${ep.imageCount || 7}图`)
        ),
        episodes.length > 1 ? el("button", {
          type: "button",
          class: "icon-btn",
          title: "删除本集",
          onClick: () => {
            node.episodes.splice(idx, 1);
            recordEdit(true);
          },
        }, "×") : null
      ));
    });

    const pacingNoteEl = node.aiPacingReason
      ? el("div", { class: "pc-novel-pacing-note", style: { fontSize: "11px", padding: "5px 8px" } }, `✨ ${node.aiPacingReason}`)
      : null;

    appendNodes(wrap,
      fileInput,
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        titleIn,
        importBtn,
        !node.bookId ? el("button", { type: "button", class: "btn btn-sm", title: "从已导入的长篇书源库中选择", onClick: () => openSwitchHistoryBookModal(node) }, "📚") : null
      ),
      bookCard,
      el("div", { class: "col", style: { gap: "4px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, node.bookId ? "当前待拆解选段原文" : "小说原文（短篇直贴 / 长篇导入）"),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            charBadge,
            el("button", { type: "button", class: "pc-link-btn", onClick: () => openSourceReviewStudio(node) }, "⛶ 展开")
          )
        ),
        textPreviewTa
      ),
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🤖 拆解文字模型（选厂商 / 渠道）"),
        analyzeModelPicker.el
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        splitSel,
        splitVal === "episodes_custom" ? epCntIn : null
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        imgModeSel,
        node.imageCountMode === "custom" ? imgCntIn : null
      ),
      povSel,
      adaptStyleSel,
      incLabel,
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, analyzeBtn, expandStudioBtn, nextChapterBtn),
      pacingNoteEl,
      el("div", { class: "col", style: { gap: "4px", marginTop: "2px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, `已拆解推文分集 (${episodes.filter((x) => x.enabled !== false).length}/${episodes.length})`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              node.episodes = node.episodes || [];
              const newEp = {
                id: shortId("tp"),
                index: node.episodes.length,
                topic: `第 ${node.episodes.length + 1} 集：新增高潮剧情`,
                openingHook: "",
                angle: "",
                sourceExcerpt: "",
                payoff: "",
                cliffhanger: "",
                suspense: "",
                imageCount: node.defaultImageCount || 7,
                enabled: true,
                status: "pending",
              };
              node.episodes.push(newEp);
              recordEdit(true);
              openSourceReviewStudio(node, { focusEpId: newEp.id });
            },
          }, "＋ 新增一集")
        ),
        episodes.length ? epList : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "6px 0" } }, "点击上方「AI 拆解设定与分集」或「⛶ 展开」审阅原文与分集")
      )
    );
    return [wrap];
  }

  // ==================== Node 2: Consistency World Bible + Fullscreen Casting Studio (#314) ====================
  const KIND_META = {
    character: { label: "人物", icon: "👤", role: "角色长相", defLayout: "IP-002", defRatio: "4:3" },
    prop: { label: "关键道具", icon: "🗡️", role: "服装道具", defLayout: "", defRatio: "1:1" },
    scene: { label: "核心场景", icon: "🏯", role: "场景氛围", defLayout: "", defRatio: "3:4" },
  };

  function assetJobKey(nodeId, kind, itemId) {
    return `${nodeId}:${kind}:${itemId}`;
  }

  function isJobInFlightStatus(st) {
    return st === "submitting" || st === "queued" || st === "running";
  }

  function isJobActiveStatus(st) {
    return isJobInFlightStatus(st) || st === "batch_waiting";
  }

  function formatElapsedSec(startedAt) {
    if (!startedAt) return "0s";
    const sec = Math.max(1, Math.floor((Date.now() - startedAt) / 1000));
    if (sec >= 60) {
      const m = Math.floor(sec / 60);
      const s = String(sec % 60).padStart(2, "0");
      return `${m}:${s}`;
    }
    return `${sec}s`;
  }

  function bindAutoGrowAssetTa(ta, minHeight = 108, maxHeight = 320) {
    const resize = () => {
      if (!ta) return;
      ta.style.height = "auto";
      ta.style.height = `${Math.min(maxHeight, Math.max(minHeight, ta.scrollHeight + 2))}px`;
    };
    ta.addEventListener("input", resize);
    ta.addEventListener("wheel", (e) => {
      if (ta.scrollHeight > ta.clientHeight + 2) e.stopPropagation();
    }, { passive: true });
    requestAnimationFrame(resize);
    return resize;
  }

  function findBibleNodeById(nodeId) {
    return (state.graph.nodes || []).find((n) => n.id === nodeId && n.type === "novel_bible") || null;
  }

  function findBibleAssetItem(bibleNode, kind, itemId) {
    if (!bibleNode) return null;
    const list = kind === "character" ? bibleNode.characters : (kind === "prop" ? bibleNode.props : bibleNode.scenes);
    return (list || []).find((x) => x.id === itemId) || null;
  }

  function getAssetDescText(kind, item) {
    if (!item) return "";
    if (kind === "character") {
      return [item.appearance, item.wardrobe ? `当前服饰：${item.wardrobe}` : ""].filter(Boolean).join("；");
    }
    return String(item.description || "");
  }

  function collectAllBibleEntries(bibleNode) {
    if (!bibleNode) return [];
    const out = [];
    (bibleNode.characters || []).forEach((item, idx) => out.push({ kind: "character", item, idx }));
    (bibleNode.props || []).forEach((item, idx) => out.push({ kind: "prop", item, idx }));
    (bibleNode.scenes || []).forEach((item, idx) => out.push({ kind: "scene", item, idx }));
    return out;
  }

  function collectLockedLightboxItems(bibleNode) {
    return collectAllBibleEntries(bibleNode)
      .map(({ kind, item }) => {
        const path = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";
        if (!path) return null;
        const meta = KIND_META[kind] || KIND_META.character;
        return {
          key: `${kind}:${item.id}`,
          path,
          thumb: path,
          title: `${meta.icon} ${meta.label}定妆 · ${item.name || meta.label}${item.roleTag ? `（${item.roleTag}）` : ""}`,
        };
      })
      .filter(Boolean);
  }

  function openBibleAssetLightbox(bibleNode, kind, itemId) {
    const items = collectLockedLightboxItems(bibleNode);
    if (!items.length) return;
    const idx = Math.max(0, items.findIndex((x) => x.key === `${kind}:${itemId}`));
    openMediaLightbox({
      items,
      index: idx,
      title: `${bibleNode.novelTitle || "设定圣经"} · 定妆基准图`,
    });
  }

  function resolveEffectiveAssetVisual(bibleNode, kind, item) {
    const dirNode = findConnectedNode(bibleNode.id, "novel_director");
    const meta = KIND_META[kind] || KIND_META.character;
    const modelRef = bibleNode.imageModelRef || dirNode?.modelRef || state.modelRef || modRes?.defaultModel || "site:gpt-image-2.6";
    const style = resolveCanonicalNovelStyle(bibleNode, dirNode);
    const resolution = bibleNode.resolution || dirNode?.resolution || "1k";
    const layout = String(item?.layout || meta.defLayout || "").trim();
    const ratio = String(item?.ratio || meta.defRatio || "3:4").trim();
    return { dirNode, modelRef, style, resolution, layout, ratio };
  }

  function hasAnyInFlightAssetJob() {
    for (const j of assetJobs.values()) {
      if (isJobActiveStatus(j.status)) return true;
    }
    return batchSession.active && batchSession.pending.length > 0;
  }

  function notifyAssetProgressUI({ structural = false } = {}) {
    if (activeBibleStudio) {
      if (structural) activeBibleStudio.paintAll();
      else activeBibleStudio.refreshLiveSlots();
    } else {
      renderWorkspace();
    }
  }

  function ensureElapsedTicker() {
    if (elapsedTickTimer) return;
    elapsedTickTimer = setInterval(() => {
      if (!hasAnyInFlightAssetJob()) {
        clearInterval(elapsedTickTimer);
        elapsedTickTimer = null;
        return;
      }
      document.querySelectorAll("[data-bible-elapsed-key]").forEach((node) => {
        const key = node.dataset.bibleElapsedKey;
        const job = assetJobs.get(key);
        if (job && isJobInFlightStatus(job.status)) {
          node.textContent = formatElapsedSec(job.startedAt);
        }
      });
    }, 1000);
  }

  function scheduleAssetStatusPoll(delayMs = 1100) {
    clearTimeout(pollAssetTimer);
    if (!hasAnyInFlightAssetJob()) return;
    ensureElapsedTicker();
    pollAssetTimer = setTimeout(async () => {
      await syncActiveAssetRuns();
      if (hasAnyInFlightAssetJob()) {
        scheduleAssetStatusPoll(1200);
      }
    }, delayMs);
  }

  async function submitOneAssetJob(bibleNode, kind, item) {
    const key = assetJobKey(bibleNode.id, kind, item.id);
    const meta = KIND_META[kind] || KIND_META.character;
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast(`请先填写${meta.label}名称或外观特征描述`);
      return false;
    }
    const { modelRef, style, resolution, layout, ratio } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    const job = {
      key,
      nodeId: bibleNode.id,
      kind,
      itemId: item.id,
      name: item.name || meta.label,
      refRole: meta.role,
      note: desc,
      runId: "",
      imageId: "",
      status: "submitting",
      startedAt: Date.now(),
      finishedAt: 0,
      remoteUrl: "",
      path: "",
      thumb: "",
      error: "",
      modelRef,
      style,
      layout,
      ratio,
    };
    assetJobs.set(key, job);
    ensureElapsedTicker();
    notifyAssetProgressUI({ structural: false });

    try {
      const res = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: item.id,
        name: item.name || "",
        roleTag: item.roleTag || "",
        description: desc,
        worldSummary: bibleNode.worldSummary || "",
        style,
        layout: item.layout || "",
        ratio: item.ratio || "",
        modelRef,
        resolution,
        wait: false,
      });
      job.runId = String(res?.runId || "");
      job.imageId = String(res?.imageId || "");
      job.status = String(res?.status || "queued");
      job.refRole = res?.refRole || meta.role;
      job.layout = res?.layout ?? job.layout;
      job.ratio = res?.ratio || job.ratio;
      job.modelRef = res?.modelRef || job.modelRef;
      notifyAssetProgressUI({ structural: false });
      scheduleAssetStatusPoll(500);
      return true;
    } catch (e) {
      job.status = "failed";
      job.error = e?.message || "提交定妆生图失败";
      job.finishedAt = Date.now();
      if (batchSession.active && batchSession.nodeId === bibleNode.id) {
        batchSession.failed++;
      }
      toast(job.error);
      notifyAssetProgressUI({ structural: false });
      void pumpBatchQueue();
      return false;
    }
  }

  async function pumpBatchQueue() {
    if (!batchSession.active) return;
    const bNode = findBibleNodeById(batchSession.nodeId);
    if (!bNode || batchSession.stopped) {
      // Drain remaining pending items if stopped
      while (batchSession.pending.length > 0) {
        const next = batchSession.pending.shift();
        const k = assetJobKey(next.nodeId, next.kind, next.itemId);
        if (assetJobs.get(k)?.status === "batch_waiting") {
          assetJobs.delete(k);
        }
      }
    } else {
      let inFlight = 0;
      for (const j of assetJobs.values()) {
        if (j.nodeId === batchSession.nodeId && isJobInFlightStatus(j.status)) {
          inFlight++;
        }
      }
      while (inFlight < batchSession.concurrency && batchSession.pending.length > 0 && !batchSession.stopped) {
        const next = batchSession.pending.shift();
        const item = findBibleAssetItem(bNode, next.kind, next.itemId);
        const k = assetJobKey(next.nodeId, next.kind, next.itemId);
        if (!item) {
          assetJobs.delete(k);
          continue;
        }
        inFlight++;
        void submitOneAssetJob(bNode, next.kind, item);
      }
    }

    // Check if entire batch session reached quiescence
    let stillActive = batchSession.pending.length > 0;
    if (!stillActive) {
      for (const j of assetJobs.values()) {
        if (j.nodeId === batchSession.nodeId && isJobInFlightStatus(j.status)) {
          stillActive = true;
          break;
        }
      }
    }
    if (!stillActive && batchSession.active) {
      const { completed, total, failed, stopped } = batchSession;
      batchSession.active = false;
      notifyAssetProgressUI({ structural: false });
      if (stopped) {
        toast(`已停止后续排队（已完成 ${completed}/${total} 张）`);
      } else if (total > 0) {
        toast(failed > 0
          ? `批量定妆结束：成功 ${completed} 张，失败 ${failed} 张`
          : `🎉 批量定妆完成：共锁定 ${completed} 张设定基准图`);
      }
    }
  }

  async function syncActiveAssetRuns() {
    if (syncInFlight) return;
    const activeByRunId = new Map();
    for (const job of assetJobs.values()) {
      if (job.runId && isJobInFlightStatus(job.status)) {
        activeByRunId.set(job.runId, job);
      }
    }
    if (activeByRunId.size === 0) {
      if (batchSession.active) await pumpBatchQueue();
      return;
    }

    syncInFlight = true;
    let stateChanged = false;
    let terminalReached = false;
    try {
      const res = await api("POST", "/api/canvas/novel/asset-status", {
        runIds: [...activeByRunId.keys()],
      });
      const runsMap = res?.runs || {};
      for (const [rid, job] of activeByRunId.entries()) {
        const run = runsMap[rid];
        const im = run?.images?.[0];
        if (!im) continue;

        const nextStatus = String(im.status || job.status);
        const nextRemote = String(im.remoteUrl || "");
        const nextPath = String(im.path || "");
        const nextThumb = String(im.thumb || im.path || "");
        const nextErr = String(im.error || "");

        if (
          nextStatus !== job.status
          || nextRemote !== job.remoteUrl
          || nextPath !== job.path
          || nextErr !== job.error
        ) {
          stateChanged = true;
        }
        job.status = nextStatus;
        if (nextRemote) job.remoteUrl = nextRemote;
        if (nextPath) job.path = nextPath;
        if (nextThumb) job.thumb = nextThumb;
        if (nextErr) job.error = nextErr;

        if (nextStatus === "done" && nextPath) {
          job.finishedAt = job.finishedAt || Date.now();
          const bNode = findBibleNodeById(job.nodeId);
          const item = findBibleAssetItem(bNode, job.kind, job.itemId);
          if (item) {
            const desc = getAssetDescText(job.kind, item);
            item.refSpecs = [{
              path: nextPath,
              role: job.refRole,
              label: item.name || job.name,
              note: desc,
            }];
            // Protect newly generated casting sheets by defaulting connected source node to incremental Bible merge (#328).
            const sNodeDone = findConnectedNode(bNode?.id, "novel_source");
            if (sNodeDone && !sNodeDone.incrementalBible) {
              sNodeDone.incrementalBible = true;
            }
            recordEdit(false);
            if (bNode?.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_")) {
              void syncBibleToLibrary(bNode, { silent: true });
            }
            if (typeof autoSaveExecutedCanvas === "function") {
              void autoSaveExecutedCanvas({ reason: "novel_asset_done", triggerAIName: false });
            }
          }
          if (batchSession.active && batchSession.nodeId === job.nodeId) {
            batchSession.completed++;
          } else {
            toast(`✓ 已锁定「${item?.name || job.name}」定妆基准图`);
          }
          terminalReached = true;
        } else if (nextStatus === "failed" || nextStatus === "canceled") {
          job.finishedAt = job.finishedAt || Date.now();
          if (batchSession.active && batchSession.nodeId === job.nodeId) {
            if (nextStatus === "canceled") batchSession.canceled++;
            else batchSession.failed++;
          }
          terminalReached = true;
        }
      }
    } catch {
      // Ignore transient poll errors; next tick or SSE will retry.
    } finally {
      syncInFlight = false;
    }

    if (terminalReached && batchSession.active) {
      await pumpBatchQueue();
    }
    if (stateChanged || terminalReached) {
      notifyAssetProgressUI({ structural: false });
    }
  }

  async function triggerSingleAssetSheet(bibleNode, kind, item) {
    const key = assetJobKey(bibleNode.id, kind, item.id);
    const existing = assetJobs.get(key);
    if (existing && isJobInFlightStatus(existing.status)) {
      toast("该项正在生成定妆图中，请稍候…");
      return false;
    }
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast("请先填写名称与静态外观锚点词");
      return false;
    }
    const { modelRef, style, layout } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    if (preflightGeneratePermissions({
      modelRef,
      items: [{ style, layout }],
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      actionLabel: "解锁并生定妆图",
      onUnlocked: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
    })) {
      return false;
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "novel_asset_single" });
    }
    return submitOneAssetJob(bibleNode, kind, item);
  }

  async function triggerBatchAssetSheets(bibleNode, entries) {
    const valid = (entries || []).filter(({ kind, item }) => {
      if (!item) return false;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      if (isJobInFlightStatus(assetJobs.get(key)?.status)) return false;
      const desc = getAssetDescText(kind, item);
      return Boolean(String(item.name || "").trim() || String(desc || "").trim());
    });
    if (!valid.length) {
      toast("当前没有可提交生图的有效设定项（请确认已填写名称或外观描述）");
      return;
    }
    const { modelRef, style } = resolveEffectiveAssetVisual(bibleNode, valid[0].kind, valid[0].item);
    const checkItems = valid.map(({ kind, item }) => {
      const v = resolveEffectiveAssetVisual(bibleNode, kind, item);
      return { style: v.style || style, layout: v.layout };
    });
    if (preflightGeneratePermissions({
      modelRef,
      items: checkItems,
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      actionLabel: "解锁并批量出定妆图",
      onUnlocked: () => { void triggerBatchAssetSheets(bibleNode, entries); },
    })) {
      return;
    }
    if (typeof autoSaveExecutedCanvas === "function") {
      void autoSaveExecutedCanvas({ reason: "novel_asset_batch" });
    }

    batchSession = {
      active: true,
      nodeId: bibleNode.id,
      total: valid.length,
      completed: 0,
      failed: 0,
      canceled: 0,
      pending: valid.map(({ kind, item }, idx) => {
        const k = assetJobKey(bibleNode.id, kind, item.id);
        assetJobs.set(k, {
          key: k,
          nodeId: bibleNode.id,
          kind,
          itemId: item.id,
          name: item.name || KIND_META[kind]?.label || "资产",
          refRole: KIND_META[kind]?.role || "角色长相",
          status: "batch_waiting",
          queueIndex: idx + 1,
          queueTotal: valid.length,
          startedAt: 0,
        });
        return { nodeId: bibleNode.id, kind, itemId: item.id };
      }),
      concurrency: 2,
      stopped: false,
      startedAt: Date.now(),
    };
    notifyAssetProgressUI({ structural: false });
    await pumpBatchQueue();
  }

  async function cancelAssetGeneration(key) {
    const job = assetJobs.get(key);
    if (!job) return;
    if (job.status === "batch_waiting") {
      batchSession.pending = batchSession.pending.filter(
        (p) => assetJobKey(p.nodeId, p.kind, p.itemId) !== key
      );
      assetJobs.delete(key);
      batchSession.canceled++;
      notifyAssetProgressUI({ structural: false });
      await pumpBatchQueue();
      return;
    }
    if (job.imageId && isJobInFlightStatus(job.status)) {
      try {
        await api("POST", `/api/images/${encodeURIComponent(job.imageId)}/cancel`, {});
        job.status = "canceled";
        job.finishedAt = Date.now();
        notifyAssetProgressUI({ structural: false });
        if (batchSession.active) await pumpBatchQueue();
      } catch (e) {
        toast(e?.message || "取消任务失败");
      }
    }
  }

  function stopBatchPendingQueue() {
    if (!batchSession.active) return;
    batchSession.stopped = true;
    void pumpBatchQueue();
  }

  async function previewAssetAssembledPrompt(bibleNode, kind, item) {
    const desc = getAssetDescText(kind, item);
    if (!String(item.name || "").trim() && !String(desc || "").trim()) {
      toast("请先填写名称与静态外观特征词后再预览提示词");
      return;
    }
    const { style, layout, ratio } = resolveEffectiveAssetVisual(bibleNode, kind, item);
    try {
      const spec = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: item.id,
        name: item.name || "",
        roleTag: item.roleTag || "",
        description: desc,
        worldSummary: bibleNode.worldSummary || "",
        style,
        layout: item.layout || "",
        ratio: item.ratio || "",
        previewOnly: true,
      });
      const promptRes = await api("POST", "/api/prompt", {
        style: spec.style || style,
        layout: spec.layout || "",
        theme: spec.theme || desc,
        ratio: spec.ratio || ratio,
        mode: spec.mode || "pure-visual",
        suppressGraphicTextSuffix: spec.suppressGraphicTextSuffix !== false,
      });
      const pObj = promptRes?.result || promptRes || {};
      const assembled = pObj.primary || pObj.zh || pObj.en || spec.theme || desc;
      const meta = KIND_META[kind] || KIND_META.character;
      const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(620px, 86vw)" } },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, `${meta.icon} ${meta.label}定妆 · ${item.name || "未命名"}`),
          spec.style ? el("span", { class: "badge" }, `画风 ${spec.style}`) : null,
          spec.layout ? el("span", { class: "badge" }, `版式 ${spec.layout}`) : el("span", { class: "badge" }, "纯视觉设定图"),
          el("span", { class: "badge" }, `比例 ${spec.ratio || ratio}`)
        ),
        promptRes?.siteModelOnlyNotice
          ? el("p", { class: "muted", style: { margin: 0, fontSize: "12px", color: "var(--accent)" } }, promptRes.siteModelOnlyNotice)
          : el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "以下提示词与正式定妆生图使用完全相同的规则拼接引擎："),
        el("pre", { class: "xhs-studio-prompt-pre" }, assembled)
      );
      showModal(`👁 定妆提示词预览 · ${item.name || meta.label}`, body, [
        el("button", {
          type: "button",
          class: "btn",
          onClick: async () => toast((await copyText(assembled)) ? "已复制完整定妆提示词" : "复制失败"),
        }, "📋 复制提示词"),
        el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "关闭"),
      ]);
    } catch (e) {
      toast(e?.message || "预览定妆提示词失败");
    }
  }

  // ==================== Fullscreen Novel Bible Review & Casting Studio (#314) ====================
  function closeBibleStudio() {
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
    if (activeBibleStudio && typeof activeBibleStudio.close === "function") {
      activeBibleStudio.close();
    }
  }

  function openBibleReviewStudio(bibleNode, { focusKind = "", focusId = "" } = {}) {
    if (!bibleNode) return;
    if (xhsBatch && typeof xhsBatch.closeReviewStudio === "function") {
      xhsBatch.closeReviewStudio();
    }
    if (activeSourceStudio && typeof activeSourceStudio.close === "function") {
      activeSourceStudio.close();
    }
    if (activeBibleStudio) {
      if (activeBibleStudio.nodeId === bibleNode.id) {
        if (focusKind && focusId && typeof activeBibleStudio.focusAsset === "function") {
          activeBibleStudio.focusAsset(focusKind, focusId);
        } else {
          activeBibleStudio.paintAll();
        }
        return;
      }
      activeBibleStudio.close();
    }

    let studioFilter = focusKind && ["character", "prop", "scene"].includes(focusKind) ? "all" : "all"; // all | character | prop | scene | unlocked | locked
    let studioSearch = "";
    let studioLayout = "grid"; // grid | list
    let highlightedCardKey = focusKind && focusId ? `${focusKind}:${focusId}` : "";
    let savingBible = false;
    let closed = false;

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "小说设定圣经全屏定妆审校台",
    });

    const headerEl = el("header", { class: "xhs-studio-header" });
    const railSearchIn = el("input", {
      type: "search",
      class: "input xhs-studio-search",
      placeholder: "搜索姓名、身份或外观特征词…",
    });
    const railFilterBar = el("div", { class: "xhs-studio-filters", role: "tablist" });
    const railQuickAddBar = el("div", { class: "pc-bible-quick-add-row" });
    const railListEl = el("div", { class: "xhs-studio-rail-list" });
    const railEl = el("aside", { class: "xhs-studio-rail" },
      el("div", { class: "xhs-studio-rail-top" }, railSearchIn, railFilterBar, railQuickAddBar),
      railListEl
    );

    const mainHeadEl = el("div", { class: "xhs-studio-main-head" });
    const mainGridEl = el("div", { class: "xhs-studio-slides is-grid" });
    const mainFootEl = el("div", { class: "xhs-studio-main-foot" });
    const mainScrollEl = el("div", { class: "xhs-studio-main-scroll" }, mainGridEl, mainFootEl);
    const mainEl = el("main", { class: "xhs-studio-main" }, mainHeadEl, mainScrollEl);

    const shellEl = el("div", { class: "xhs-studio-body" }, railEl, mainEl);
    appendNodes(overlay, headerEl, shellEl);

    const hiddenUploadIn = el("input", { type: "file", accept: "image/*", hidden: true });
    let pendingUploadTarget = null;
    hiddenUploadIn.addEventListener("change", async () => {
      const f = hiddenUploadIn.files?.[0];
      hiddenUploadIn.value = "";
      const target = pendingUploadTarget;
      pendingUploadTarget = null;
      if (!f || !target) return;
      try {
        const fd = new FormData();
        fd.append("file", f);
        const up = await api("POST", "/api/images/import", fd);
        if (up?.path) {
          const meta = KIND_META[target.kind] || KIND_META.character;
          target.item.refSpecs = [{
            path: up.path,
            role: meta.role,
            label: target.item.name || meta.label,
            note: getAssetDescText(target.kind, target.item),
          }];
          recordEdit(false);
          refreshLiveSlots();
          toast(`已为「${target.item.name || meta.label}」绑定本地定妆参考图`);
        }
      } catch (e) {
        toast(e?.message || "导入定妆参考图失败");
      }
    });
    overlay.appendChild(hiddenUploadIn);

    const getFilteredEntries = () => {
      const all = collectAllBibleEntries(bibleNode);
      const q = studioSearch.trim().toLowerCase();
      return all.filter(({ kind, item }) => {
        const hasRef = Boolean(item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath);
        if (studioFilter === "character" && kind !== "character") return false;
        if (studioFilter === "prop" && kind !== "prop") return false;
        if (studioFilter === "scene" && kind !== "scene") return false;
        if (studioFilter === "unlocked" && hasRef) return false;
        if (studioFilter === "locked" && !hasRef) return false;
        if (q) {
          const hay = `${item.name || ""} ${item.roleTag || ""} ${getAssetDescText(kind, item)}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      });
    };

    const getCountsSummary = () => {
      const chars = bibleNode.characters || [];
      const props = bibleNode.props || [];
      const scenes = bibleNode.scenes || [];
      const hasRef = (it) => Boolean(it?.refSpecs?.[0]?.path || it?.refSpecs?.[0]?.localPath);
      const lockedChars = chars.filter(hasRef).length;
      const lockedProps = props.filter(hasRef).length;
      const lockedScenes = scenes.filter(hasRef).length;
      const allEntries = collectAllBibleEntries(bibleNode);
      const unlockedEntries = allEntries.filter(({ kind, item }) => !hasRef(item) && (item.name || getAssetDescText(kind, item)));
      let inFlightCnt = 0;
      let waitingCnt = 0;
      const activeNames = [];
      for (const { kind, item } of allEntries) {
        const j = assetJobs.get(assetJobKey(bibleNode.id, kind, item.id));
        if (!j) continue;
        if (isJobInFlightStatus(j.status)) {
          inFlightCnt++;
          if (activeNames.length < 3) activeNames.push(item.name || KIND_META[kind]?.label || "资产");
        } else if (j.status === "batch_waiting") {
          waitingCnt++;
        }
      }
      return {
        chars,
        props,
        scenes,
        lockedChars,
        lockedProps,
        lockedScenes,
        totalAll: allEntries.length,
        lockedAll: lockedChars + lockedProps + lockedScenes,
        unlockedEntries,
        inFlightCnt,
        waitingCnt,
        activeNames,
      };
    };

    const saveBibleToLibrary = async () => {
      if (savingBible) return;
      const sNode = findConnectedNode(bibleNode.id, "novel_source");
      const payload = buildNovelBibleFromNode(bibleNode, sNode);
      if (!payload?.title && !(payload?.characters?.length)) {
        toast("请先填写书名或至少添加 1 位人物设定");
        return;
      }
      savingBible = true;
      paintHeader();
      try {
        const res = await api("POST", "/api/canvas/novel/bibles", payload);
        if (res?.bible?.id) {
          bibleNode.presetId = res.bible.id;
          await ensureBiblesLoaded();
        }
        recordEdit(false);
        toast(`已保存当前设定圣经「${payload.title || "未命名"}」及定妆绑定`);
      } catch (e) {
        toast(e?.message || "保存设定圣经失败");
      } finally {
        savingBible = false;
        paintHeader();
      }
    };

    const addNewAssetAndFocus = (kind) => {
      let created = null;
      if (kind === "character") {
        created = { id: `char_${(bibleNode.characters?.length || 0) + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", roleTag: "配角", appearance: "", wardrobe: "", layout: "", ratio: "", refSpecs: [] };
        bibleNode.characters = bibleNode.characters || [];
        bibleNode.characters.push(created);
      } else if (kind === "prop") {
        created = { id: `prop_${(bibleNode.props?.length || 0) + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", layout: "", ratio: "", refSpecs: [] };
        bibleNode.props = bibleNode.props || [];
        bibleNode.props.push(created);
      } else {
        created = { id: `scene_${(bibleNode.scenes?.length || 0) + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", layout: "", ratio: "", refSpecs: [] };
        bibleNode.scenes = bibleNode.scenes || [];
        bibleNode.scenes.push(created);
      }
      if (studioFilter !== "all" && studioFilter !== kind && studioFilter !== "unlocked") {
        studioFilter = "all";
      }
      highlightedCardKey = `${kind}:${created.id}`;
      recordEdit(false);
      paintAll();
      requestAnimationFrame(() => {
        const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
        if (cardEl) {
          cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
          const firstInput = cardEl.querySelector("input");
          if (firstInput) firstInput.focus();
        }
      });
    };

    const buildAssetPreviewDOM = (kind, item) => {
      const meta = KIND_META[kind] || KIND_META.character;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      const job = assetJobs.get(key);
      const refPath = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";

      if (job && isJobActiveStatus(job.status)) {
        const st = job.status;
        const stepIdx = st === "batch_waiting" ? 0 : (st === "submitting" ? 1 : (st === "queued" ? 2 : (job.remoteUrl ? 4 : 3)));
        const stageText = st === "batch_waiting"
          ? `⏳ 批量队列待调度（第 ${job.queueIndex || "?"}/${job.queueTotal || "?"} 项）`
          : (st === "submitting"
            ? "① 正在组装定妆提示词并提交任务…"
            : (st === "queued"
              ? "② 已进入生图队列，等待模型通道响应…"
              : (job.remoteUrl
                ? "④ 已出预览图，正在拉取无损高清原图并锁死参考…"
                : `③ 模型正在绘制${kind === "character" ? "角色三视图 (IP-002)" : (kind === "prop" ? "道具设定图" : "场景无人空镜")}…`)));

        const stepsRow = el("div", { class: "pc-bible-steps" },
          ...[
            [1, "1.组装提示词"],
            [2, "2.队列调度"],
            [3, "3.模型绘制"],
            [4, "4.原图锁死"],
          ].map(([idx, lbl]) => el("span", {
            class: "pc-bible-step-pill" + (stepIdx === idx ? " is-active" : (stepIdx > idx ? " is-done" : "")),
          }, lbl))
        );

        const remotePreviewNode = job.remoteUrl
          ? el("img", {
              src: remoteThumb(job.remoteUrl, 480),
              alt: item.name || meta.label,
              style: { maxHeight: "180px", width: "auto", borderRadius: "8px", margin: "4px auto 0", display: "block", border: "1px solid var(--line)" },
            })
          : null;

        return el("div", { class: "pc-bible-live-stage" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("strong", { style: { fontSize: "12.5px", color: "var(--accent)" } }, stageText),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              isJobInFlightStatus(st)
                ? el("span", { class: "badge badge-accent mono", "data-bible-elapsed-key": key }, formatElapsedSec(job.startedAt))
                : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "2px 8px", fontSize: "11px" },
                onClick: () => { void cancelAssetGeneration(key); },
              }, "✕ 取消")
            )
          ),
          stepsRow,
          job.modelRef ? el("div", { class: "muted mono", style: { fontSize: "11px" } },
            `模型：${job.modelRef}${job.style ? ` · 画风 ${job.style}` : ""}${job.layout ? ` · 版式 ${job.layout}` : ""} · 比例 ${job.ratio || meta.defRatio}`
          ) : null,
          remotePreviewNode
        );
      }

      if (refPath) {
        return el("div", {
          class: "xhs-studio-card-preview has-image",
          title: "点击全屏放大检视定妆细节（支持左右键切换全部定妆图）",
          onClick: () => openBibleAssetLightbox(bibleNode, kind, item.id),
        },
          el("img", { src: localImg(refPath, 640), alt: item.name || meta.label, loading: "lazy" }),
          el("span", { class: "xhs-studio-preview-badge" }, `✓ 已锁${meta.label}基准图 · 点击放大`),
          el("button", {
            type: "button",
            class: "pc-bible-preview-unlink",
            title: "解绑此参考图（改回仅使用文字视觉锚点）",
            onClick: (ev) => {
              ev.stopPropagation();
              item.refSpecs = [];
              assetJobs.delete(key);
              recordEdit(false);
              refreshLiveSlots();
            },
          }, "✕ 解绑")
        );
      }

      if (job && job.status === "failed") {
        return el("div", { class: "xhs-studio-card-preview is-failed" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { style: { fontWeight: "600" } }, "✕ 定妆图生成失败"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
            }, "↻ 重试")
          ),
          job.error ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, job.error) : null
        );
      }

      return el("div", { class: "pc-bible-preview-empty" },
        el("span", { style: { fontSize: "20px" } }, meta.icon),
        el("span", null, kind === "character"
          ? "尚未生成角色三视图 · 可点右下「🎨 单张生图」或顶部「🚀 批量出图」"
          : (kind === "prop" ? "尚未生成关键道具图 · 可单张生图或批量补齐" : "尚未生成场景无人空镜图 · 可单张生图或批量补齐"))
      );
    };

    const syncActionBtnState = (btn, kind, item) => {
      if (!btn) return;
      const key = assetJobKey(bibleNode.id, kind, item.id);
      const job = assetJobs.get(key);
      const hasRef = Boolean(item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath);
      const active = Boolean(job && isJobActiveStatus(job.status));
      btn.disabled = active;
      btn.className = "btn btn-sm" + (!hasRef && !active ? " btn-primary" : "");
      btn.textContent = active
        ? (job.status === "batch_waiting" ? "⏳ 排队待出…" : "⚡ 绘制中…")
        : (hasRef ? "↻ 重出这张" : "🎨 单张生图");
    };

    const refreshLiveSlots = () => {
      if (closed) return;
      paintHeader();
      paintRail();
      mainGridEl.querySelectorAll("[data-bible-preview-key]").forEach((host) => {
        const [kind, itemId] = String(host.dataset.biblePreviewKey || "").split(":");
        const item = findBibleAssetItem(bibleNode, kind, itemId);
        if (!item) return;
        clear(host);
        host.appendChild(buildAssetPreviewDOM(kind, item));
      });
      mainGridEl.querySelectorAll("[data-bible-genbtn-key]").forEach((btn) => {
        const [kind, itemId] = String(btn.dataset.bibleGenbtnKey || "").split(":");
        const item = findBibleAssetItem(bibleNode, kind, itemId);
        if (!item) return;
        syncActionBtnState(btn, kind, item);
      });
    };

    const paintHeader = () => {
      clear(headerEl);
      const sNode = findConnectedNode(bibleNode.id, "novel_source");
      const bookTitle = bibleNode.novelTitle || sNode?.novelTitle || "未命名小说";
      const counts = getCountsSummary();
      const filtered = getFilteredEntries();
      const isBatchRunning = batchSession.active && batchSession.nodeId === bibleNode.id;
      const anyActive = counts.inFlightCnt > 0 || counts.waitingCnt > 0 || isBatchRunning;

      let statusBadge = el("span", { class: "badge" }, "待定妆审校");
      if (anyActive) {
        const detailTxt = counts.activeNames.length
          ? `⚡ 绘制中 (${counts.activeNames.join("、")})`
          : `⚡ 定妆生图中 (${counts.inFlightCnt} 进行中)`;
        statusBadge = el("span", { class: "badge badge-accent" }, detailTxt);
      } else if (counts.totalAll > 0 && counts.lockedAll === counts.totalAll) {
        statusBadge = el("span", { class: "badge badge-ok" }, "✓ 全部设定已锁图");
      } else if (counts.lockedAll > 0) {
        statusBadge = el("span", { class: "badge badge-warn" }, `已锁 ${counts.lockedAll}/${counts.totalAll}`);
      }

      const leftGroup = el("div", { class: "xhs-studio-head-left" },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => close() }, "← 返回画布"),
        el("strong", { class: "xhs-studio-title" }, `🎭 设定圣经 · 全屏定妆台 · 《${bookTitle}》`),
        statusBadge,
        el("span", { class: "muted mono xhs-studio-stat-pill" },
          `👤 人物 ${counts.lockedChars}/${counts.chars.length} · 🗡️ 道具 ${counts.lockedProps}/${counts.props.length} · 🏯 场景 ${counts.lockedScenes}/${counts.scenes.length}`
        )
      );

      const rightGroup = el("div", { class: "xhs-studio-head-right" },
        counts.lockedAll > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "打开小说设定圣经定妆图本地输出文件夹",
          onClick: () => revealWorkPath({ relDir: "工作流/小说设定圣经", create: true }),
        }, "📂 定妆图目录") : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: savingBible,
          title: "保存当前设定圣经到跨画布复用库 (Ctrl/Cmd+S)",
          onClick: () => { void saveBibleToLibrary(); },
        }, savingBible ? "保存中…" : "💾 保存设定库"),
        isBatchRunning
          ? el("span", { class: "badge badge-accent mono", style: { padding: "5px 10px" } },
              `进度 ${batchSession.completed}/${batchSession.total}${counts.waitingCnt > 0 ? ` · 待出 ${counts.waitingCnt}` : ""}`
            )
          : null,
        (isBatchRunning && batchSession.pending.length > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => stopBatchPendingQueue(),
            }, `⏸ 停止后续排队 (${batchSession.pending.length})`)
          : null,
        (!isBatchRunning && counts.unlockedEntries.length > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              title: "一键为所有尚未锁定参考图的人物、道具与场景批量生成定妆图，实时观看绘制进度",
              onClick: () => { void triggerBatchAssetSheets(bibleNode, counts.unlockedEntries); },
            }, `🚀 批量补齐未锁图 (${counts.unlockedEntries.length} 张)`)
          : null,
        (!isBatchRunning && filtered.length > 0)
          ? el("button", {
              type: "button",
              class: "btn btn-sm" + (counts.unlockedEntries.length === 0 ? " btn-primary" : ""),
              title: "按当前选定画风与生图模型，批量生成/重新生成右侧当前筛选列表中的全部资产图",
              onClick: () => { void triggerBatchAssetSheets(bibleNode, filtered); },
            }, counts.unlockedEntries.length === 0 ? `↻ 批量重出当前列表 (${filtered.length} 张)` : `⚡ 批量出当前筛选 (${filtered.length} 张)`)
          : null
      );

      appendNodes(headerEl, leftGroup, rightGroup);
    };

    const paintRail = () => {
      const counts = getCountsSummary();
      clear(railFilterBar);
      [
        ["all", `全部 ${counts.totalAll}`],
        ["character", `👤 人物 ${counts.chars.length}`],
        ["prop", `🗡️ 道具 ${counts.props.length}`],
        ["scene", `🏯 场景 ${counts.scenes.length}`],
        ["unlocked", `⏳ 待锁图 ${counts.totalAll - counts.lockedAll}`],
        ["locked", `✓ 已锁图 ${counts.lockedAll}`],
      ].forEach(([fid, label]) => {
        railFilterBar.appendChild(el("button", {
          type: "button",
          class: "pc-xhs-filter-pill" + (studioFilter === fid ? " is-active" : ""),
          onClick: () => {
            studioFilter = fid;
            paintHeader();
            paintRail();
            paintMainCards();
          },
        }, label));
      });

      clear(railQuickAddBar);
      [
        ["character", "＋ 人物"],
        ["prop", "＋ 道具"],
        ["scene", "＋ 场景"],
      ].forEach(([k, lbl]) => {
        railQuickAddBar.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => addNewAssetAndFocus(k),
        }, lbl));
      });

      clear(railListEl);
      const filtered = getFilteredEntries();
      if (!filtered.length) {
        railListEl.appendChild(el("div", { class: "muted", style: { padding: "20px 10px", textAlign: "center", fontSize: "12px" } }, "暂无匹配设定资产"));
        return;
      }

      filtered.forEach(({ kind, item }) => {
        const meta = KIND_META[kind] || KIND_META.character;
        const cardKey = `${kind}:${item.id}`;
        const jobKey = assetJobKey(bibleNode.id, kind, item.id);
        const job = assetJobs.get(jobKey);
        const refPath = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";
        const active = Boolean(job && isJobActiveStatus(job.status));

        let thumb;
        if (active) {
          thumb = el("div", { class: "xhs-studio-rail-thumb is-ph", style: { color: "var(--accent)", borderColor: "var(--accent)" } }, "⚡");
        } else if (refPath) {
          thumb = el("img", { class: "xhs-studio-rail-thumb", src: localImg(refPath, 140), alt: item.name || "", loading: "lazy" });
        } else {
          thumb = el("div", { class: "xhs-studio-rail-thumb is-ph" }, meta.icon);
        }

        let stateBadge;
        if (active) {
          stateBadge = job.status === "batch_waiting"
            ? el("span", { class: "badge", style: { fontSize: "10px", padding: "0 5px" } }, "⏳ 排队中")
            : el("span", { class: "badge badge-accent mono", style: { fontSize: "10px", padding: "0 5px" } },
                `⚡ 绘制中 ${formatElapsedSec(job.startedAt)}`
              );
        } else if (job?.status === "failed") {
          stateBadge = el("span", { class: "badge badge-err", style: { fontSize: "10px", padding: "0 5px" } }, "✕ 失败");
        } else if (refPath) {
          stateBadge = el("span", { class: "badge badge-ok", style: { fontSize: "10px", padding: "0 5px" } }, "✓ 已锁图");
        } else {
          stateBadge = el("span", { class: "badge", style: { fontSize: "10px", padding: "0 5px" } }, "文字锚点");
        }

        railListEl.appendChild(el("button", {
          type: "button",
          class: "xhs-studio-rail-item" + (highlightedCardKey === cardKey ? " is-active" : ""),
          onClick: () => {
            highlightedCardKey = cardKey;
            paintRail();
            const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${cardKey}"]`);
            if (cardEl) {
              cardEl.classList.add("is-highlighted");
              cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
            }
          },
        },
          thumb,
          el("div", { class: "xhs-studio-rail-info" },
            el("div", { class: "xhs-studio-rail-title" }, item.name || `未命名${meta.label}`),
            el("div", { class: "xhs-studio-rail-meta" },
              el("span", { class: "muted", style: { fontSize: "10.5px" } }, item.roleTag || meta.label),
              stateBadge
            )
          )
        ));
      });
    };

    railSearchIn.addEventListener("input", () => {
      studioSearch = railSearchIn.value;
      paintRail();
      paintMainCards();
    });

    const paintSubHeader = () => {
      clear(mainHeadEl);
      const dirNode = findConnectedNode(bibleNode.id, "novel_director");
      const curStyle = resolveCanonicalNovelStyle(bibleNode, dirNode);

      const styleChip = xhsBatch.renderStyleChip(curStyle || "未选画风", {
        size: "xs",
        reason: "由「设定圣经」统一锁定，定妆图与下游分镜共用 · 点击更换",
        modelRef: bibleNode.imageModelRef || dirNode?.modelRef || state.modelRef || "",
        onClick: () => {
          openResourceDialog({
            title: "选择设定圣经统一画风（定妆基准图与正片分镜共用）",
            items: catalog?.styles || [],
            selected: curStyle,
            onPick: (picked) => {
              if (picked) {
                applyCanonicalNovelStyle(bibleNode, picked, { userPicked: true, dirNode });
                recordEdit(false);
                paintSubHeader();
              }
            },
          });
        },
      });

      const modelSel = buildVendorImageModelSelect(modRes, bibleNode.imageModelRef || "", {
        allowFollow: true,
        followLabel: "🔗 跟随导演台生图模型",
      });
      modelSel.style.width = "220px";
      modelSel.addEventListener("change", () => {
        bibleNode.imageModelRef = modelSel.value;
        recordEdit(false);
        paintSubHeader();
      });

      const effRes = bibleNode.resolution || dirNode?.resolution || "1k";
      const resSel = el("select", { class: "select select-sm", style: { width: "74px" }, title: "定妆图清晰度" },
        ...["1k", "2k", "4k"].map((r) => el("option", { value: r, selected: effRes === r }, r.toUpperCase()))
      );
      resSel.addEventListener("change", () => {
        bibleNode.resolution = resSel.value;
        recordEdit(false);
      });

      const genreIn = el("input", {
        class: "input",
        type: "text",
        value: bibleNode.genre || "",
        placeholder: "题材（如：古风仙侠）",
        style: { width: "145px", padding: "5px 8px", fontSize: "12.5px" },
      });
      genreIn.addEventListener("change", () => {
        bibleNode.genre = genreIn.value.trim();
        recordEdit(false);
      });

      const worldIn = el("input", {
        class: "input",
        type: "text",
        value: bibleNode.worldSummary || "",
        placeholder: "世界观时代建筑与光影基调（会自动注入所有定妆提示词）…",
        style: { flex: "1", minWidth: "220px", padding: "5px 9px", fontSize: "12.5px" },
      });
      worldIn.addEventListener("change", () => {
        bibleNode.worldSummary = worldIn.value.trim();
        recordEdit(false);
      });

      const layoutToggle = el("div", { class: "xhs-studio-layout-seg", role: "group" },
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "grid" ? " is-active" : ""),
          onClick: () => {
            studioLayout = "grid";
            paintSubHeader();
            paintMainCards();
          },
        }, "⊞ 并排同屏审"),
        el("button", {
          type: "button",
          class: "pc-xhs-gate-chip" + (studioLayout === "list" ? " is-active" : ""),
          onClick: () => {
            studioLayout = "list";
            paintSubHeader();
            paintMainCards();
          },
        }, "☰ 宽栏精修")
      );

      appendNodes(mainHeadEl,
        el("div", { class: "col", style: { gap: "8px", flex: "1", minWidth: "0" } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            styleChip,
            el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
              el("span", { class: "muted", style: { fontSize: "12px" } }, "生图模型："),
              modelSel,
              resSel
            )
          ),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            genreIn,
            worldIn
          )
        ),
        layoutToggle
      );
    };

    const paintMainCards = () => {
      clear(mainGridEl);
      clear(mainFootEl);
      mainGridEl.className = "xhs-studio-slides " + (studioLayout === "list" ? "is-list" : "is-grid");

      const filtered = getFilteredEntries();
      if (!filtered.length) {
        mainGridEl.appendChild(el("div", { class: "xhs-studio-empty" },
          el("strong", { style: { fontSize: "15px" } }, "当前筛选下暂无设定资产"),
          el("p", { class: "muted", style: { margin: "6px 0 14px", maxWidth: "460px", lineHeight: "1.6" } },
            "可在左侧点击「＋ 人物 / ＋ 道具 / ＋ 场景」手动添加，或返回画布在「1. 小说原作与分集」点击 AI 拆解自动提取。"
          ),
          el("div", { class: "row", style: { gap: "8px" } },
            el("button", { type: "button", class: "btn btn-primary", onClick: () => addNewAssetAndFocus("character") }, "＋ 新增人物"),
            el("button", { type: "button", class: "btn", onClick: () => addNewAssetAndFocus("prop") }, "＋ 新增道具"),
            el("button", { type: "button", class: "btn", onClick: () => addNewAssetAndFocus("scene") }, "＋ 新增场景")
          )
        ));
        return;
      }

      filtered.forEach(({ kind, item, idx }) => {
        const meta = KIND_META[kind] || KIND_META.character;
        const cardKey = `${kind}:${item.id}`;
        const effLayout = String(item.layout || meta.defLayout || "").trim();
        const effRatio = String(item.ratio || meta.defRatio || "3:4").trim();
        const layObj = effLayout
          ? (catalog?.layouts || []).find((l) => String(resourceId(l) || "").toUpperCase() === effLayout.toUpperCase())
          : null;

        const nameIn = el("input", {
          class: "input",
          type: "text",
          value: item.name || "",
          placeholder: `${meta.label}名称`,
          style: { width: "132px", fontWeight: "600", padding: "4px 8px", fontSize: "13px" },
        });
        nameIn.addEventListener("input", () => {
          item.name = nameIn.value.trim();
          recordEdit(false);
          paintRail();
        });

        const roleIn = kind === "character"
          ? el("input", {
              class: "input",
              type: "text",
              value: item.roleTag || "",
              placeholder: "女主/男主/配角",
              style: { width: "92px", padding: "4px 7px", fontSize: "12px" },
            })
          : null;
        if (roleIn) {
          roleIn.addEventListener("input", () => {
            item.roleTag = roleIn.value.trim();
            recordEdit(false);
            paintRail();
          });
        }

        const layoutBtn = el("button", {
          type: "button",
          class: "pc-novel-slide-layout-pill",
          title: "点击切换此定妆图的版式（人物默认 IP-002 三视图，道具/场景默认纯视觉设定图）",
          onClick: () => {
            openResourceDialog({
              title: `选择「${item.name || meta.label}」定妆图版式`,
              items: catalog?.layouts || [],
              selected: effLayout,
              allowEmpty: true,
              onPick: (picked) => {
                item.layout = picked || "";
                recordEdit(false);
                paintMainCards();
              },
            });
          },
        }, effLayout ? `📐 ${effLayout}${layObj ? " " + resourceName(layObj) : ""}` : "📐 纯视觉设定");

        const ratioSel = el("select", {
          class: "select select-sm",
          style: { width: "70px", padding: "2px 6px", fontSize: "11.5px" },
          title: "定妆图画幅比例",
        },
          ...["4:3", "1:1", "3:4", "16:9", "9:16"].map((r) => el("option", { value: r, selected: effRatio === r }, r))
        );
        ratioSel.addEventListener("change", () => {
          item.ratio = ratioSel.value;
          recordEdit(false);
        });

        const previewHost = el("div", { "data-bible-preview-key": cardKey }, buildAssetPreviewDOM(kind, item));

        const descTa = el("textarea", {
          class: "textarea xhs-studio-theme-ta",
          rows: "4",
          style: { minHeight: "108px", fontSize: "13px", lineHeight: "1.6" },
          placeholder: kind === "character"
            ? "静态外貌与常服锚点（年龄感、脸型五官、发型发色、标志性服饰与配色，勿写单镜头临时动作）…"
            : (kind === "prop"
              ? "道具材质、颜色、具体器型与表面纹样细节（勿写人物动作）…"
              : "纯环境空间建筑结构、标志性陈设与光影天气氛围（勿写任何人物）…"),
        });
        descTa.value = kind === "character" ? (item.appearance || "") : (item.description || "");
        descTa.addEventListener("input", () => {
          if (kind === "character") item.appearance = descTa.value;
          else item.description = descTa.value;
          recordEdit(false);
        });
        bindAutoGrowAssetTa(descTa, 108, 320);

        const wardrobeIn = kind === "character"
          ? el("input", {
              class: "input",
              type: "text",
              value: item.wardrobe || "",
              placeholder: "可选：阶段换装 / 状态补充（如：筑基期青色宗门道袍）",
              style: { fontSize: "12.5px" },
            })
          : null;
        if (wardrobeIn) {
          wardrobeIn.addEventListener("input", () => {
            item.wardrobe = wardrobeIn.value;
            recordEdit(false);
          });
        }

        const singleGenBtn = el("button", {
          type: "button",
          "data-bible-genbtn-key": cardKey,
          onClick: () => { void triggerSingleAssetSheet(bibleNode, kind, item); },
        });
        syncActionBtnState(singleGenBtn, kind, item);

        const card = el("article", {
          class: "xhs-studio-slide-card pc-bible-studio-card" + (highlightedCardKey === cardKey ? " is-highlighted" : ""),
          "data-bible-card-key": cardKey,
        },
          el("div", { class: "xhs-studio-card-head" },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("span", { class: "pc-xhs-slide-num mono" + (kind === "character" ? " is-cover" : "") }, `${meta.icon} ${meta.label}#${idx + 1}`),
              nameIn,
              roleIn
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              layoutBtn,
              ratioSel,
              el("button", {
                type: "button",
                class: "icon-btn",
                title: `删除此${meta.label}`,
                onClick: () => {
                  const list = kind === "character" ? bibleNode.characters : (kind === "prop" ? bibleNode.props : bibleNode.scenes);
                  const pos = list.findIndex((x) => x.id === item.id);
                  if (pos >= 0) list.splice(pos, 1);
                  assetJobs.delete(assetJobKey(bibleNode.id, kind, item.id));
                  recordEdit(false);
                  paintAll();
                },
              }, "×")
            )
          ),
          previewHost,
          el("label", { class: "pc-xhs-field xhs-studio-theme-field" },
            el("span", null, `锁定${meta.label}静态视觉锚点（正片每镜出场时自动注入）`),
            descTa
          ),
          wardrobeIn,
          el("div", { class: "xhs-studio-card-foot" },
            el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexWrap: "wrap" } },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "预览拼接后的完整定妆提示词",
                onClick: () => { void previewAssetAssembledPrompt(bibleNode, kind, item); },
              }, "👁 提示词"),
              openRefPickerForList ? el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "从图鉴或历史作品库选择已有图片锁定为定妆图",
                onClick: () => {
                  openRefPickerForList(item.refSpecs || [], 1, meta.role, (picked) => {
                    item.refSpecs = (picked || []).slice(0, 1).map((r) => ({
                      ...r,
                      role: meta.role,
                      label: item.name || meta.label,
                      note: getAssetDescText(kind, item),
                    }));
                    recordEdit(false);
                    refreshLiveSlots();
                  });
                },
              }, "🖼 选图") : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                title: "上传本地图片锁定为定妆基准图",
                onClick: () => {
                  pendingUploadTarget = { kind, item };
                  hiddenUploadIn.click();
                },
              }, "📁 上传")
            ),
            singleGenBtn
          )
        );
        mainGridEl.appendChild(card);
      });
    };

    const paintAll = () => {
      paintHeader();
      paintSubHeader();
      paintRail();
      paintMainCards();
    };

    const onKeyDown = (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        void saveBibleToLibrary();
        return;
      }
      if (e.key === "Escape") {
        if (document.querySelector(".modal-backdrop:not([hidden]), .lightbox-backdrop, .media-lightbox, .lb-backdrop")) return;
        e.preventDefault();
        close();
      }
    };

    const close = () => {
      if (closed) return;
      closed = true;
      document.removeEventListener("keydown", onKeyDown);
      overlay.remove();
      activeBibleStudio = null;
      recordEdit(true);
    };

    activeBibleStudio = {
      nodeId: bibleNode.id,
      refreshLiveSlots,
      paintAll,
      focusAsset: (kind, id) => {
        highlightedCardKey = `${kind}:${id}`;
        studioFilter = "all";
        paintAll();
        requestAnimationFrame(() => {
          const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
          if (cardEl) cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
        });
      },
      close,
    };

    document.body.appendChild(overlay);
    document.addEventListener("keydown", onKeyDown);
    paintAll();
    if (highlightedCardKey) {
      requestAnimationFrame(() => {
        const cardEl = mainGridEl.querySelector(`[data-bible-card-key="${highlightedCardKey}"]`);
        if (cardEl) cardEl.scrollIntoView({ behavior: "smooth", block: "center" });
      });
    }
    if (hasAnyInFlightAssetJob()) {
      scheduleAssetStatusPoll(400);
    }
  }

  function renderNovelBibleNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });

    const presetSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "0" }, "aria-label": "选择或加载小说设定圣经" });
    const fillPresets = () => {
      clear(presetSel);
      presetSel.appendChild(el("option", { value: CUSTOM_BIBLE_ID }, "✨ 当前画布设定圣经"));
      const mine = biblesCache.filter((b) => !b.builtin);
      const builtins = biblesCache.filter((b) => b.builtin);
      if (mine.length) {
        const g = el("optgroup", { label: "已保存的小说设定集" });
        mine.forEach((b) => g.appendChild(el("option", { value: b.id }, `[我的] ${b.title}`)));
        presetSel.appendChild(g);
      }
      if (builtins.length) {
        const g = el("optgroup", { label: "内置示例设定集" });
        builtins.forEach((b) => g.appendChild(el("option", { value: b.id }, `[示例] ${b.title}`)));
        presetSel.appendChild(g);
      }
      const cur = String(node.presetId || CUSTOM_BIBLE_ID);
      presetSel.value = Array.from(presetSel.options).some((o) => o.value === cur) ? cur : CUSTOM_BIBLE_ID;
    };
    fillPresets();
    if (!biblesLoaded) {
      ensureBiblesLoaded().then(() => fillPresets());
    }

    presetSel.addEventListener("change", () => {
      const pickedId = presetSel.value;
      node.presetId = pickedId;
      const found = biblesCache.find((b) => b.id === pickedId);
      if (found) {
        node.novelTitle = found.title || "";
        node.genre = found.genre || "";
        node.worldSummary = found.worldSummary || "";
        if (found.style) applyCanonicalNovelStyle(node, found.style, { userPicked: true });
        node.narrativePov = found.narrativePov || "first_person";
        node.characters = JSON.parse(JSON.stringify(found.characters || []));
        node.props = JSON.parse(JSON.stringify(found.props || []));
        node.scenes = JSON.parse(JSON.stringify(found.scenes || []));
        // Auto-enable incremental Bible merge on connected source node so Chapter 2+ analysis never wipes loaded casting sheets (#328).
        const sNode = findConnectedNode(node.id, "novel_source");
        if (sNode) {
          if (!sNode.novelTitle && found.title) sNode.novelTitle = found.title;
          sNode.narrativePov = node.narrativePov;
          sNode.incrementalBible = true;
        }
        const refCnt = countBibleLockedRefs(node);
        toast(`已复用设定圣经「${found.title}」（含 ${refCnt} 张定妆图${found.style ? ` · 画风 ${found.style}` : ""}），已自动开启连载增量合并`);
      }
      recordEdit(true);
    });

    const curCustom = biblesCache.find((b) => !b.builtin && b.id === node.presetId);
    const saveBibleBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: curCustom
        ? `原地更新已入库的设定圣经「${curCustom.title}」（同步最新角色、定妆图与统一画风）`
        : "保存当前人物/道具/场景设定集（含全部定妆图与统一画风），供后续续章或其他画布一键复用",
      onClick: () => { void syncBibleToLibrary(node, { silent: false }); },
    }, curCustom ? "💾 更新库" : "💾 存库");
    const delBibleBtn = curCustom ? el("button", {
      type: "button",
      class: "btn btn-sm btn-danger",
      title: `删除已存设定集「${curCustom.title}」`,
      onClick: async () => {
        try {
          await api("DELETE", `/api/canvas/novel/bibles/${encodeURIComponent(curCustom.id)}`);
          node.presetId = CUSTOM_BIBLE_ID;
          await ensureBiblesLoaded();
          renderWorkspace();
          toast("已删除设定集");
        } catch (e) {
          toast(e?.message || "删除失败");
        }
      },
    }, "🗑") : null;

    const worldIn = el("input", {
      class: "input",
      type: "text",
      value: node.worldSummary || "",
      placeholder: "世界观与光影基调（如：仙侠古风山门云海、冷暖光影电影感）",
    });
    worldIn.addEventListener("change", () => {
      node.worldSummary = worldIn.value.trim();
      recordEdit(false);
    });

    const dirNodeForBible = findConnectedNode(node.id, "novel_director");
    const canonicalStyle = resolveCanonicalNovelStyle(node, dirNodeForBible);
    const bibleStyleChip = xhsBatch.renderStyleChip(canonicalStyle || "未选画风", {
      size: "md",
      reason: "定妆基准图与下游正片分镜共用统一画风 · 点击更换",
      modelRef: node.imageModelRef || dirNodeForBible?.modelRef || state.modelRef || "",
      onClick: () => {
        openResourceDialog({
          title: "选择设定圣经统一画风（定妆基准图与正片分镜共用）",
          items: catalog?.styles || [],
          selected: canonicalStyle,
          onPick: (picked) => {
            if (picked) {
              applyCanonicalNovelStyle(node, picked, { userPicked: true, dirNode: dirNodeForBible });
              recordEdit(true);
            }
          },
        });
      },
    });

    const assetImgModelSel = buildVendorImageModelSelect(modRes, node.imageModelRef || "", {
      allowFollow: true,
      followLabel: "🔗 跟随右侧导演台生图模型（默认）",
    });
    assetImgModelSel.addEventListener("change", () => {
      node.imageModelRef = assetImgModelSel.value;
      recordEdit(false);
    });

    const chars = node.characters || [];
    const props = node.props || [];
    const scenes = node.scenes || [];
    const activeTab = ["characters", "props", "scenes"].includes(node.activeTab) ? node.activeTab : "characters";

    // Live Generation Progress Banner on the Canvas Node (#314)
    const allEntries = collectAllBibleEntries(node);
    const activeNodeJobs = allEntries
      .map(({ kind, item }) => ({ kind, item, job: assetJobs.get(assetJobKey(node.id, kind, item.id)) }))
      .filter((x) => x.job && isJobActiveStatus(x.job.status));
    const isBatchForNode = batchSession.active && batchSession.nodeId === node.id;

    let liveProgressBox = null;
    if (activeNodeJobs.length > 0 || isBatchForNode) {
      const inFlightList = activeNodeJobs.filter((x) => isJobInFlightStatus(x.job.status));
      const waitingCnt = activeNodeJobs.filter((x) => x.job.status === "batch_waiting").length;
      const total = isBatchForNode ? batchSession.total : activeNodeJobs.length;
      const done = isBatchForNode ? batchSession.completed : 0;
      const pct = total > 0 ? Math.min(100, Math.max(8, Math.round(((done + inFlightList.length * 0.35) / total) * 100))) : 25;
      const namesStr = inFlightList.map((x) => x.item.name || KIND_META[x.kind]?.label).filter(Boolean).slice(0, 2).join("、");

      liveProgressBox = el("div", { class: "pc-novel-live-box col", style: { gap: "5px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", fontSize: "11.5px" } },
          el("strong", { style: { color: "var(--accent)" } },
            namesStr ? `⚡ 正在绘制：${namesStr}` : "⚡ 正在调度定妆生图…"
          ),
          el("span", { class: "mono muted" },
            isBatchForNode ? `${done}/${total} 完成${waitingCnt ? ` · 待出 ${waitingCnt}` : ""}` : "实时生成中"
          )
        ),
        el("div", { class: "pc-xhs-progress-track" },
          el("div", { class: "pc-xhs-progress-fill", style: { width: `${pct}%` } })
        ),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => openBibleReviewStudio(node),
          }, "⛶ 全屏查看绘制过程与提示词"),
          (isBatchForNode && batchSession.pending.length > 0) ? el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => stopBatchPendingQueue(),
          }, "⏸ 停止排队") : null
        )
      );
    }

    const tabBar = el("div", { class: "pc-novel-tabs", role: "tablist" },
      ...[
        ["characters", `👤 人物 (${chars.length})`],
        ["props", `🗡️ 道具 (${props.length})`],
        ["scenes", `🏯 场景 (${scenes.length})`],
      ].map(([id, label]) => el("button", {
        type: "button",
        class: "pc-novel-tab" + (activeTab === id ? " is-active" : ""),
        onClick: () => {
          node.activeTab = id;
          renderWorkspace();
        },
      }, label))
    );

    const kindMap = { characters: "character", props: "prop", scenes: "scene" };
    const curKind = kindMap[activeTab];
    const curList = activeTab === "characters" ? chars : (activeTab === "props" ? props : scenes);

    const cardsBox = el("div", { class: "col pc-novel-asset-list", style: { gap: "6px" } });
    curList.forEach((item, idx) => {
      const refPath = item.refSpecs?.[0]?.path || item.refSpecs?.[0]?.localPath || "";
      const key = assetJobKey(node.id, curKind, item.id);
      const job = assetJobs.get(key);
      const isGen = Boolean(job && isJobActiveStatus(job.status));
      const desc = curKind === "character" ? item.appearance : item.description;

      let thumbNode;
      if (isGen) {
        thumbNode = el("span", { class: "pc-novel-asset-thumb is-spinning", title: "正在生成定妆基准图…" }, "⚡");
      } else if (refPath) {
        thumbNode = el("img", {
          class: "pc-novel-asset-thumb",
          src: localImg(refPath, 160),
          alt: item.name || "",
          title: "点击放大查看定妆基准图",
          onClick: (ev) => {
            ev.stopPropagation();
            openBibleAssetLightbox(node, curKind, item.id);
          },
        });
      } else {
        thumbNode = el("span", { class: "pc-novel-asset-thumb is-empty" }, curKind === "character" ? "👤" : (curKind === "prop" ? "🗡️" : "🏯"));
      }

      let statusPill = null;
      if (isGen) {
        statusPill = job.status === "batch_waiting"
          ? el("span", { class: "badge", style: { fontSize: "10px", padding: "1px 5px" } }, "排队")
          : el("span", {
              class: "badge badge-accent mono",
              style: { fontSize: "10px", padding: "1px 5px" },
              "data-bible-elapsed-key": key,
            }, formatElapsedSec(job.startedAt));
      } else if (job?.status === "failed") {
        statusPill = el("span", { class: "badge badge-err", style: { fontSize: "10px", padding: "1px 5px" }, title: job.error || "" }, "失败");
      } else if (refPath) {
        statusPill = el("span", { class: "pc-novel-ref-dot", title: "已锁定视觉参考图" }, "● 锁图");
      }

      cardsBox.appendChild(el("div", {
        class: "pc-novel-asset-card" + (refPath ? " has-ref" : "") + (isGen ? " is-generating" : ""),
        title: "点击进入全屏定妆审校台编辑或单张生图",
        onClick: () => openBibleReviewStudio(node, { focusKind: curKind, focusId: item.id }),
      },
        thumbNode,
        el("div", { class: "pc-novel-asset-meta" },
          el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
            el("strong", null, item.name || "未命名"),
            item.roleTag ? el("span", { class: "badge", style: { fontSize: "10px", padding: "1px 5px" } }, item.roleTag) : null,
            statusPill
          ),
          el("span", { class: "pc-novel-asset-desc muted" }, desc || "点击在全屏定妆台补充静态外观锚点词…")
        ),
        el("div", { class: "row", style: { gap: "3px", alignItems: "center", flexShrink: "0" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: isGen,
            title: refPath ? "重新生成此项定妆基准图" : "用选定生图模型与统一画风单张生成定妆基准图",
            onClick: (ev) => {
              ev.stopPropagation();
              void triggerSingleAssetSheet(node, curKind, item);
            },
          }, isGen ? "⚡" : (refPath ? "↻" : "🎨定妆")),
          el("button", {
            type: "button",
            class: "icon-btn",
            title: "删除此项",
            onClick: (ev) => {
              ev.stopPropagation();
              curList.splice(idx, 1);
              recordEdit(true);
            },
          }, "×")
        )
      ));
    });

    const missingAssets = allEntries.filter(
      ({ kind, item }) => !(item.refSpecs?.length) && (item.name || getAssetDescText(kind, item))
    );

    const addLabel = activeTab === "characters" ? "＋ 人物" : (activeTab === "props" ? "＋ 道具" : "＋ 场景");
    const footRow = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "5px", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            let newItem;
            if (activeTab === "characters") {
              newItem = { id: `char_${node.characters.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", roleTag: "配角", appearance: "", wardrobe: "", refSpecs: [] };
              node.characters.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "character", focusId: newItem.id });
            } else if (activeTab === "props") {
              newItem = { id: `prop_${node.props.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] };
              node.props.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "prop", focusId: newItem.id });
            } else {
              newItem = { id: `scene_${node.scenes.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] };
              node.scenes.push(newItem);
              recordEdit(true);
              openBibleReviewStudio(node, { focusKind: "scene", focusId: newItem.id });
            }
          },
        }, addLabel),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "打开全屏定妆审校台：同屏审改全部人物/道具/场景，支持提示词预览、单张生图、批量生图与实时绘制进度",
          onClick: () => openBibleReviewStudio(node),
        }, "⛶ 全屏定妆台")
      ),
      missingAssets.length ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isBatchForNode,
        title: `一键批量为全部 ${missingAssets.length} 个未锁图的人物/道具/场景生成定妆基准图`,
        onClick: () => { void triggerBatchAssetSheets(node, missingAssets); },
      }, isBatchForNode ? "⚡ 批量生图中…" : `⚡ 批量出图 (${missingAssets.length})`) : (allEntries.length ? el("span", { class: "muted", style: { fontSize: "11px" } }, "✓ 全部已锁图") : null)
    );

    appendNodes(wrap,
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, presetSel, saveBibleBtn, delBibleBtn),
      worldIn,
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🖌️ 统一画风（定妆基准图与正片分镜共用）"),
        bibleStyleChip
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🎨 定妆生图模型（选厂商 / 模型）"),
        assetImgModelSel
      ),
      liveProgressBox,
      tabBar,
      curList.length ? cardsBox : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "8px 2px" } }, "暂无条目，可由左侧小说一键拆解或点下方「⛶ 全屏定妆台」添加"),
      footRow
    );
    return [wrap];
  }

  function handleJobSSE(msg) {
    const rid = msg?.data?.runId || msg?.data?.id || "";
    if (!rid) return false;
    for (const job of assetJobs.values()) {
      if (job.runId === rid && isJobInFlightStatus(job.status)) {
        void syncActiveAssetRuns();
        return true;
      }
    }
    return false;
  }

  // ==================== Node 3: Novel Promo Director (Hybrid Layouts + Consistency Execution) ====================
  function renderNovelDirectorNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "9px" } });

    const live = node.batchId ? xhsBatch.getBatchDetail(node.batchId) : null;
    if (node.batchId && !live) {
      xhsBatch.refreshBatchDetail(node.batchId, true).then((d) => { if (d) renderWorkspace(); });
    }
    const batch = live?.batch || null;
    const stats = live?.stats || null;
    const isRunning = batch?.status === "running";
    const isPaused = batch && ["paused", "paused_canary", "paused_plan_review", "paused_error", "paused_recovered"].includes(batch.status);

    const curStrategy = NOVEL_FORMAT_STRATEGIES.find((s) => s.id === node.formatStrategy) || NOVEL_FORMAT_STRATEGIES[0];
    const fmtSel = el("select", { class: "select select-sm", disabled: isRunning },
      ...NOVEL_FORMAT_STRATEGIES.map((s) => el("option", { value: s.id, selected: curStrategy.id === s.id }, s.label))
    );
    fmtSel.addEventListener("change", () => {
      node.formatStrategy = fmtSel.value;
      recordEdit(true);
    });

    let lockedLayoutRow = null;
    if (curStrategy.id === "single_layout") {
      const layObj = (catalog?.layouts || []).find((l) => String(l.id || l.number || "").toUpperCase() === String(node.layout || "").toUpperCase());
      lockedLayoutRow = el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isRunning,
        onClick: () => {
          openResourceDialog({
            title: "选择整篇固定的推文图型（漫画分镜 / 社媒卡 / 信息图）",
            items: catalog?.layouts || [],
            selected: node.layout || "SB-002",
            onPick: (picked) => {
              if (picked) {
                node.layout = picked;
                recordEdit(true);
              }
            },
          });
        },
      }, `📐 固定版式：${node.layout || "SB-002"}${layObj ? " · " + resourceName(layObj) : ""}（点击更换）`);
    }

    const bNodeForDir = findConnectedNode(node.id, "novel_bible");
    const inheritedStyle = resolveCanonicalNovelStyle(bNodeForDir, node);
    const inheritedStyleObj = (catalog?.styles || []).find((s) => String(resourceId(s) || "").toUpperCase() === String(inheritedStyle || "").toUpperCase());
    const inheritedStyleLabel = inheritedStyle
      ? `${inheritedStyle}${inheritedStyleObj ? " · " + resourceName(inheritedStyleObj) : ""}`
      : "未选定（请先在「2. 设定圣经」选择画风）";
    const styleInheritBar = el("div", {
      class: "row",
      style: {
        justifyContent: "space-between",
        alignItems: "center",
        gap: "8px",
        padding: "7px 10px",
        borderRadius: "8px",
        background: "var(--paper)",
        border: "1px dashed var(--line)",
        fontSize: "12px",
      },
    },
      el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
        el("span", { class: "muted", style: { fontSize: "11px" } }, "🔗 统一画风（继承自「2. 设定圣经」）"),
        el("strong", { style: { fontSize: "12.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }, title: inheritedStyleLabel }, inheritedStyleLabel)
      ),
      bNodeForDir ? el("button", {
        type: "button",
        class: "pc-link-btn",
        disabled: isRunning,
        title: "打开「2. 设定圣经」全屏定妆台调整统一画风",
        onClick: () => openBibleReviewStudio(bNodeForDir),
      }, "去设定圣经调整") : null
    );

    const ratioSel = el("select", { class: "select select-sm", style: { flex: "1" }, disabled: isRunning },
      ...[
        ["3:4", "3:4 小红书推文"],
        ["9:16", "9:16 竖屏漫剧"],
        ["1:1", "1:1 方图推文"],
        ["4:3", "4:3 横版连环画"],
      ].map(([v, l]) => el("option", { value: v, selected: (node.ratio || "3:4") === v }, l))
    );
    ratioSel.addEventListener("change", () => {
      node.ratio = ratioSel.value;
      recordEdit(false);
    });

    const resSel = el("select", { class: "select select-sm", style: { width: "76px" }, disabled: isRunning },
      ...["1k", "2k", "4k"].map((r) => el("option", { value: r, selected: (node.resolution || "1k") === r }, r.toUpperCase()))
    );
    resSel.addEventListener("change", () => {
      node.resolution = resSel.value;
      recordEdit(false);
    });

    // Explicit Storyboard/Copy Text Vendor+Model Picker AND Image Vendor+Model Picker (#312)
    const planTextPicker = createTextModelPicker(
      modRes,
      node.copyModelRef || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
      "canvas",
      (val) => {
        node.copyModelRef = val;
        recordEdit(false);
      }
    );
    planTextPicker.el.style.width = "100%";

    const mSel = buildVendorImageModelSelect(modRes, node.modelRef || state.modelRef || "");
    mSel.disabled = Boolean(isRunning);
    mSel.addEventListener("change", () => {
      node.modelRef = mSel.value;
      state.modelRef = mSel.value;
      recordEdit(true);
    });

    const gateSel = el("select", { class: "select select-sm", disabled: isRunning },
      ...NOVEL_GATE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.gateMode || "plan_first") === v }, l))
    );
    gateSel.addEventListener("change", () => {
      node.gateMode = gateSel.value;
      recordEdit(false);
    });

    let progressBox = null;
    if (batch && stats) {
      const pct = stats.totalImages > 0
        ? Math.round(((stats.doneImages || 0) / stats.totalImages) * 100)
        : (stats.enabled > 0 ? Math.round((((stats.done || 0) + (stats.partial || 0)) / stats.enabled) * 100) : 0);
      progressBox = el("div", { class: "col", style: { gap: "4px", padding: "8px 10px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", fontSize: "12px" } },
          el("strong", null, batch.status === "paused_plan_review" ? "📋 分镜已就绪，待审阅出图" : (isRunning ? "⚡ 正在生成推文…" : `状态：${batch.status}`)),
          el("span", { class: "mono muted" }, `${stats.done || 0}/${stats.enabled || 0} 集 · ${stats.doneImages || 0}/${stats.totalImages || 0} 图`)
        ),
        el("div", { class: "pc-xhs-progress-track" },
          el("div", { class: "pc-xhs-progress-fill", style: { width: `${Math.min(100, Math.max(4, pct))}%` } })
        )
      );
    }

    const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    if (isRunning) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => xhsBatch.pauseBatch(node.batchId),
      }, "⏸ 暂停"));
    } else if (isPaused && node.batchId) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => xhsBatch.resumeBatch(node.batchId, node),
      }, batch?.status === "paused_plan_review" ? "▶ 确认分镜并出图" : "▶ 继续生成"));
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => xhsBatch.startOrSyncBatch(node),
      }, "↻ 重新启动"));
    } else {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        style: { flex: "1" },
        onClick: () => xhsBatch.startOrSyncBatch(node),
      }, node.gateMode === "plan_first" ? "🎬 规划分镜脚本" : "▶ 启动推文生成"));
    }

    if (node.batchId) {
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => xhsBatch.openReviewStudio(node.batchId, "", node),
      }, "🎞️ 分镜审片台"));
      actions.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          state.activeBatchId = node.batchId;
          state.activePanel = "batch";
          renderDrawer();
        },
      }, "📊 进度抽屉"));
    }

    if (node.batchId && stats && ((stats.done || 0) + (stats.partial || 0) > 0 || (stats.doneImages || 0) > 0)) {
      appendNodes(actions,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => xhsBatch.exportAllBatchPosts(node.batchId),
        }, "📦 导出套图"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "按分镜顺序无损拼接竖版高清条漫长图（适配公众号/微博长图/社群分享）",
          onClick: () => xhsBatch.exportLongstripBatch(node.batchId),
        }, "📜 导出条漫长图"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "封存本章分段与成片，自动复用设定圣经（含全部定妆图与统一画风）继续制作下一章",
          onClick: () => openContinueNextChapterModal(node),
        }, "📖 续做下一章")
      );
    }

    appendNodes(wrap,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "图型编排策略（支持漫画 / 社媒卡 / 信息图）"),
        fmtSel,
        el("span", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } }, curStrategy.desc)
      ),
      lockedLayoutRow,
      styleInheritBar,
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, ratioSel, resSel),
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🧠 分镜与文案模型（选文字厂商 / 渠道）"),
        planTextPicker.el
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🎨 推文生图模型（选生图厂商 / 模型）"),
        mSel
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, "导演审核节奏"), gateSel),
      progressBox,
      actions
    );
    return [wrap];
  }

  return {
    renderNovelSourceNodeBody,
    renderNovelBibleNodeBody,
    renderNovelDirectorNodeBody,
    openBibleReviewStudio,
    closeBibleStudio,
    handleJobSSE,
  };
}
