import { api, clear, closeModal, el, localImg, showModal, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openResourceDialog, randomFreeStyleCode, resourceName } from "./studio-controls.js";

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
    label: "✨ 混合爆款推文（漫画分镜 + 社媒卡 + 信息图）",
    short: "混合混排",
    desc: "封面钩子卡 + 人物关系/世界观信息图 + 多格漫画名场面 + 金句社媒卡 + 结尾断章悬念卡智能混排",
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
      splitMode: n.splitMode === "episodes" ? "episodes" : "single",
      episodeCount: clampInt(n.episodeCount, 2, 15, 3),
      defaultImageCount: defImgCnt,
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      direction: String(n.direction || ""),
      modelRef: String(n.modelRef || ""),
      episodes: rawEps.map((ep, idx) => ({
        id: String(ep?.id || shortId("tp")),
        index: idx,
        topic: String(ep?.topic || ""),
        angle: String(ep?.angle || ""),
        sourceExcerpt: String(ep?.sourceExcerpt || ""),
        cliffhanger: String(ep?.cliffhanger || ""),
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
      refSpecs: Array.isArray(ch?.refSpecs) ? ch.refSpecs.filter(Boolean) : [],
    }));
    const normProps = (Array.isArray(n.props) ? n.props : []).map((pr, idx) => ({
      id: String(pr?.id || `prop_${idx + 1}`),
      name: String(pr?.name || ""),
      description: String(pr?.description || ""),
      refSpecs: Array.isArray(pr?.refSpecs) ? pr.refSpecs.filter(Boolean) : [],
    }));
    const normScenes = (Array.isArray(n.scenes) ? n.scenes : []).map((sc, idx) => ({
      id: String(sc?.id || `scene_${idx + 1}`),
      name: String(sc?.name || ""),
      description: String(sc?.description || ""),
      refSpecs: Array.isArray(sc?.refSpecs) ? sc.refSpecs.filter(Boolean) : [],
    }));
    return {
      ...n,
      title: n.title || "2. 设定圣经（人物·道具·场景）",
      presetId: String(n.presetId || CUSTOM_BIBLE_ID),
      novelTitle: String(n.novelTitle || ""),
      genre: String(n.genre || ""),
      worldSummary: String(n.worldSummary || ""),
      narrativePov: ["first_person", "third_person", "dialogue"].includes(n.narrativePov) ? n.narrativePov : "first_person",
      imageModelRef: String(n.imageModelRef || ""), // "" = follow director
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

export function buildNovelBibleFromNode(bNode, sNode = null) {
  if (!bNode) return null;
  return {
    id: bNode.presetId && bNode.presetId !== CUSTOM_BIBLE_ID && !String(bNode.presetId).startsWith("preset_") ? bNode.presetId : "",
    title: String(bNode.novelTitle || sNode?.novelTitle || "").trim(),
    genre: String(bNode.genre || "").trim(),
    worldSummary: String(bNode.worldSummary || "").trim(),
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
}) {
  let biblesCache = [];
  let biblesLoaded = false;
  const analyzingIds = new Set();
  const importingBookIds = new Set();
  const generatingAssetKeys = new Set(); // `${nodeId}:${kind}:${assetId}`
  let batchAssetGenBusy = false;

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

  function mergeAnalyzedBibleIntoNode(bibleNode, incomingBible, incremental = false) {
    if (!bibleNode || !incomingBible) return;
    const prevCharsByName = new Map((bibleNode.characters || []).map((c) => [String(c.name || "").trim(), c]));
    const prevPropsByName = new Map((bibleNode.props || []).map((p) => [String(p.name || "").trim(), p]));
    const prevScenesByName = new Map((bibleNode.scenes || []).map((s) => [String(s.name || "").trim(), s]));

    if (!incremental) bibleNode.presetId = CUSTOM_BIBLE_ID;
    bibleNode.novelTitle = incomingBible.title || bibleNode.novelTitle || "";
    bibleNode.genre = incomingBible.genre || bibleNode.genre || "";
    bibleNode.worldSummary = incomingBible.worldSummary || bibleNode.worldSummary || "";
    bibleNode.narrativePov = incomingBible.narrativePov || bibleNode.narrativePov || "first_person";

    bibleNode.characters = (incomingBible.characters || []).map((ch, idx) => {
      const prev = prevCharsByName.get(String(ch.name || "").trim());
      return {
        id: prev?.id || ch.id || `char_${idx + 1}`,
        name: ch.name || "",
        roleTag: ch.roleTag || prev?.roleTag || "",
        appearance: (incremental && prev?.appearance) ? prev.appearance : (ch.appearance || prev?.appearance || ""),
        wardrobe: ch.wardrobe || prev?.wardrobe || "",
        refSpecs: (ch.refSpecs && ch.refSpecs.length) ? ch.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.props = (incomingBible.props || []).map((pr, idx) => {
      const prev = prevPropsByName.get(String(pr.name || "").trim());
      return {
        id: prev?.id || pr.id || `prop_${idx + 1}`,
        name: pr.name || "",
        description: (incremental && prev?.description) ? prev.description : (pr.description || prev?.description || ""),
        refSpecs: (pr.refSpecs && pr.refSpecs.length) ? pr.refSpecs : (prev?.refSpecs || []),
      };
    });
    bibleNode.scenes = (incomingBible.scenes || []).map((sc, idx) => {
      const prev = prevScenesByName.get(String(sc.name || "").trim());
      return {
        id: prev?.id || sc.id || `scene_${idx + 1}`,
        name: sc.name || "",
        description: (incremental && prev?.description) ? prev.description : (sc.description || prev?.description || ""),
        refSpecs: (sc.refSpecs && sc.refSpecs.length) ? sc.refSpecs : (prev?.refSpecs || []),
      };
    });
  }

  // ==================== Million-Word Unstructured Book Navigator & Search Modal ====================
  async function openBookNavigatorModal(node) {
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

  // ==================== Node 1: Novel Source & Episode Outlines ====================
  function openFullNovelTextModal(node) {
    const titleIn = el("input", {
      class: "input",
      type: "text",
      value: node.novelTitle || "",
      placeholder: "小说书名或推文企划名称（如：凡人修仙传）",
    });
    const statBadge = el("span", { class: "badge mono" }, formatNovelCharCount(node.novelText));
    const ta = el("textarea", {
      class: "textarea",
      rows: "16",
      style: { minHeight: "340px", fontFamily: "inherit", lineHeight: "1.65" },
      placeholder: "粘贴当前要改编的小说片段（若为百万字全本小说，建议直接点节点上的「📂 导入小说」走高速书源索引，零卡顿选段）…",
    });
    ta.value = node.novelText || "";
    ta.addEventListener("input", () => {
      statBadge.textContent = formatNovelCharCount(ta.value);
    });

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(680px, 86vw)" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
        el("div", { style: { flex: "1" } }, titleIn),
        statBadge
      ),
      ta
    );
    showModal(node.bookId ? "查看 / 微调当前截取选段原文" : "编辑小说原文", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          node.novelTitle = titleIn.value.trim();
          const pasted = ta.value;
          if ([...pasted].length > LARGE_NOVEL_THRESHOLD_RUNES) {
            try {
              const imp = await api("POST", "/api/canvas/novel/books/import", {
                title: node.novelTitle || "粘贴长篇小说",
                text: pasted,
                windowRunes: node.sliceWindowRunes || 12000,
              });
              applySliceResultToSourceNode(node, imp.book, imp.initialSlice);
              toast(`检测到长文本（${formatRuneCount(imp.book?.totalRunes)}），已自动转为高速书源索引并截取黄金开篇`);
            } catch {
              node.novelText = pasted.slice(0, 30000);
            }
          } else {
            node.novelText = pasted;
          }
          recordEdit(true);
          closeModal();
        },
      }, "保存原文"),
    ]);
  }

  function openEpisodeEditorModal(node, epIdx) {
    const ep = node.episodes?.[epIdx];
    if (!ep) return;
    const topicIn = el("input", { class: "input", type: "text", value: ep.topic || "", placeholder: "爆款悬念主标题" });
    const angleIn = el("input", { class: "input", type: "text", value: ep.angle || "", placeholder: "本集核心冲突或情绪爽点" });
    const countIn = el("input", { class: "input", type: "number", min: "3", max: "12", value: String(ep.imageCount || 7), style: { width: "90px" } });
    const excerptTa = el("textarea", {
      class: "textarea",
      rows: "5",
      placeholder: "本集对应的原著关键情节与核心台词细纲（分镜导演将紧扣此细纲设计每幕内容）",
    });
    excerptTa.value = ep.sourceExcerpt || "";
    const cliffIn = el("input", { class: "input", type: "text", value: ep.cliffhanger || "", placeholder: "最后一页断章悬念卡点（留钩子不剧透大结局）" });

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(560px, 84vw)" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "flex-end" } },
        el("label", { class: "pc-xhs-field", style: { flex: "1" } }, el("span", null, "推文悬念主标题"), topicIn),
        el("label", { class: "pc-xhs-field" }, el("span", null, "张数"), countIn)
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, "冲突钩子切入点"), angleIn),
      el("label", { class: "pc-xhs-field" }, el("span", null, "本集原著情节与关键对白细纲"), excerptTa),
      el("label", { class: "pc-xhs-field" }, el("span", null, "结尾断章悬念"), cliffIn)
    );

    showModal(`编辑第 ${epIdx + 1} 集推文细纲`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          ep.topic = topicIn.value.trim() || ep.topic;
          ep.angle = angleIn.value.trim();
          ep.imageCount = clampInt(countIn.value, 3, 12, node.defaultImageCount || 7);
          ep.sourceExcerpt = excerptTa.value.trim();
          ep.cliffhanger = cliffIn.value.trim();
          recordEdit(true);
          closeModal();
        },
      }, "保存本集"),
    ]);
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
      if (!f) return;
      importingBookIds.add(node.id);
      renderWorkspace();
      try {
        const buf = await f.arrayBuffer();
        const decoded = decodeNovelFileBytes(buf);
        if (!decoded.trim()) {
          toast("文件内容为空");
          return;
        }
        const baseName = f.name.replace(/\.(txt|md|markdown)$/i, "").replace(/^[《「『]|[》」』]$/g, "").trim();
        const approxLen = decoded.length;
        if (approxLen > LARGE_NOVEL_THRESHOLD_RUNES) {
          const fd = new FormData();
          fd.append("title", baseName || node.novelTitle || "");
          fd.append("windowRunes", String(node.sliceWindowRunes || 12000));
          fd.append("file", new Blob([decoded], { type: "text/plain;charset=utf-8" }), f.name);
          const res = await api("POST", "/api/canvas/novel/books/import", fd);
          node.novelTitle = res.book?.title || baseName || node.novelTitle;
          node.splitMode = "episodes";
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
      } catch (e) {
        toast(e?.message || "导入小说文件失败");
      } finally {
        importingBookIds.delete(node.id);
        renderWorkspace();
      }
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

    // Explicit Text/LLM Vendor + Model Picker on Node 1 (#312)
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

    const splitSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      el("option", { value: "single", selected: node.splitMode !== "episodes" }, "单篇高能推文（1 篇精华）"),
      el("option", { value: "episodes", selected: node.splitMode === "episodes" }, "多集连载拆解（本段拆 N 集）")
    );
    splitSel.addEventListener("change", () => {
      node.splitMode = splitSel.value;
      recordEdit(true);
    });

    const epCntIn = el("input", {
      class: "input",
      type: "number",
      min: "2",
      max: "15",
      value: String(node.episodeCount || 3),
      style: { width: "60px", padding: "4px 6px" },
      title: "将当前选段拆分为几集连载推文（2~15 集）",
    });
    epCntIn.addEventListener("change", () => {
      node.episodeCount = clampInt(epCntIn.value, 2, 15, 3);
      epCntIn.value = String(node.episodeCount);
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
      style: { width: "100%" },
      disabled: isAnalyzing,
      onClick: async () => {
        if (!String(node.novelText || "").trim() && !node.bookId) {
          toast("请先粘贴小说原文或点击「📂 导入小说」");
          return;
        }
        analyzingIds.add(node.id);
        renderWorkspace();
        try {
          const bNode = findConnectedNode(node.id, "novel_bible");
          const existingBible = (node.incrementalBible && bNode) ? buildNovelBibleFromNode(bNode, node) : null;
          const res = await api("POST", "/api/canvas/novel/analyze", {
            title: node.novelTitle || "",
            text: node.novelText,
            bookId: node.bookId || "",
            startRune: node.sliceStartRune || 0,
            windowRunes: node.sliceWindowRunes || 12000,
            existingBible,
            incrementalBible: Boolean(node.incrementalBible),
            splitMode: node.splitMode || "single",
            episodeCount: node.episodeCount || 3,
            defaultImageCount: node.defaultImageCount || 7,
            narrativePov: node.narrativePov || "first_person",
            direction: node.direction || "",
            modelRef: node.modelRef || analyzeModelPicker.value || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
          });
          if (res?.bible) {
            if (res.bible.title && !node.novelTitle) node.novelTitle = res.bible.title;
            if (bNode) mergeAnalyzedBibleIntoNode(bNode, res.bible, Boolean(node.incrementalBible));
          }
          if (Array.isArray(res?.episodes) && res.episodes.length) {
            node.episodes = res.episodes.map((ep, i) => ({
              id: ep.id || shortId("tp"),
              index: i,
              topic: ep.topic || "",
              angle: ep.angle || "",
              sourceExcerpt: ep.sourceExcerpt || "",
              cliffhanger: ep.cliffhanger || "",
              imageCount: clampInt(ep.imageCount, 4, 12, node.defaultImageCount || 7),
              enabled: true,
              status: "pending",
            }));
          }
          if (res?.recommendedStyle) {
            const dNode = findConnectedNode(node.id, "novel_director");
            if (dNode && !dNode.styleUserPicked) {
              dNode.style1 = res.recommendedStyle;
            }
          }
          recordEdit(true);
          const cCnt = res?.bible?.characters?.length || 0;
          const pCnt = res?.bible?.props?.length || 0;
          const sCnt = res?.bible?.scenes?.length || 0;
          toast(`拆解完成：当前共 ${cCnt} 人物 / ${pCnt} 道具 / ${sCnt} 场景，生成 ${node.episodes.length} 集推文大纲`);
        } catch (e) {
          toast(e?.message || "AI 拆解小说失败");
        } finally {
          analyzingIds.delete(node.id);
          renderWorkspace();
        }
      },
    }, isAnalyzing ? "✨ 正在拆解人物/道具/场景与分集…" : "✨ AI 拆解当前选段（设定圣经 + 分集）");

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
          title: [ep.topic, ep.angle ? `钩子：${ep.angle}` : "", ep.cliffhanger ? `断章：${ep.cliffhanger}` : ""].filter(Boolean).join("\n"),
          onClick: () => openEpisodeEditorModal(node, idx),
        },
          el("span", { class: "pc-novel-ep-idx mono" }, `E${idx + 1}`),
          el("span", { class: "pc-novel-ep-title" }, ep.topic || "点击填写本集标题"),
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

    wrap.append(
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
            el("button", { type: "button", class: "pc-link-btn", onClick: () => openFullNovelTextModal(node) }, "⛶ 展开")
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
        node.splitMode === "episodes" ? epCntIn : null
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        povSel,
        el("span", { class: "muted", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, "每集张数"),
        imgCntIn
      ),
      incLabel,
      analyzeBtn,
      el("div", { class: "col", style: { gap: "4px", marginTop: "2px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, `已拆解推文分集 (${episodes.filter((x) => x.enabled !== false).length}/${episodes.length})`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => {
              node.episodes = node.episodes || [];
              node.episodes.push({
                id: shortId("tp"),
                index: node.episodes.length,
                topic: `第 ${node.episodes.length + 1} 集：新增高潮剧情`,
                angle: "",
                sourceExcerpt: "",
                cliffhanger: "",
                imageCount: node.defaultImageCount || 7,
                enabled: true,
                status: "pending",
              });
              recordEdit(true);
              openEpisodeEditorModal(node, node.episodes.length - 1);
            },
          }, "＋ 新增一集")
        ),
        episodes.length ? epList : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "6px 0" } }, "点击上方「AI 拆解当前选段」自动提取设定与分集")
      )
    );
    return [wrap];
  }

  // ==================== Node 2: Consistency World Bible (Characters / Props / Scenes) ====================
  async function generateSingleAssetSheet(bibleNode, kind, item) {
    const dirNode = findConnectedNode(bibleNode.id, "novel_director");
    const key = `${bibleNode.id}:${kind}:${item.id}`;
    if (generatingAssetKeys.has(key)) return false;

    const desc = kind === "character"
      ? [item.appearance, item.wardrobe ? `当前服饰：${item.wardrobe}` : ""].filter(Boolean).join("；")
      : (item.description || "");
    if (!item.name && !desc) {
      toast("请先填写名称与外观特征描述");
      return false;
    }

    const chosenImageModel = bibleNode.imageModelRef || dirNode?.modelRef || state.modelRef || "";

    generatingAssetKeys.add(key);
    renderWorkspace();
    try {
      const res = await api("POST", "/api/canvas/novel/asset-image", {
        kind,
        id: item.id,
        name: item.name || "",
        roleTag: item.roleTag || "",
        description: desc,
        worldSummary: bibleNode.worldSummary || "",
        style: dirNode?.style1 || "",
        modelRef: chosenImageModel,
        resolution: dirNode?.resolution || "1k",
      });
      if (res?.refSpec?.path) {
        item.refSpecs = [res.refSpec];
        recordEdit(true);
        toast(`已生成「${item.name}」定妆基准图`);
        return true;
      }
    } catch (e) {
      toast(e?.message || `生成「${item.name || "资产"}」定妆图失败`);
    } finally {
      generatingAssetKeys.delete(key);
      renderWorkspace();
    }
    return false;
  }

  function openAssetEditorModal(bibleNode, kind, idx) {
    const list = kind === "character" ? bibleNode.characters : (kind === "prop" ? bibleNode.props : bibleNode.scenes);
    const item = list?.[idx];
    if (!item) return;

    const kindLabel = kind === "character" ? "人物" : (kind === "prop" ? "关键道具" : "核心场景");
    const defaultRole = kind === "character" ? "角色长相" : (kind === "prop" ? "服装道具" : "场景氛围");

    const nameIn = el("input", { class: "input", type: "text", value: item.name || "", placeholder: `${kindLabel}名称` });
    const roleTagIn = kind === "character"
      ? el("input", { class: "input", type: "text", value: item.roleTag || "", placeholder: "男主 / 女主 / 反派 / 配角", style: { width: "150px" } })
      : null;
    const descTa = el("textarea", {
      class: "textarea",
      rows: "4",
      placeholder: kind === "character"
        ? "静态外貌与常服锚点（如：18岁山村清秀少年，皮肤微黑，浓眉黑眸眼神沉稳内敛，身穿洗得发白的青布短衫）——请勿写入单镜头临时动作"
        : (kind === "prop"
          ? "道具材质、颜色、器型与纹样锚点（如：巴掌大小的墨绿色古朴小瓶，瓶身布满暗金色叶片花纹，瓶颈细长）"
          : "纯环境建筑、陈设与光影天气锚点（如：云雾缭绕的险峻青石山门，苍松古柏掩映飞檐楼阁，晨曦金光穿透山雾）"),
    });
    descTa.value = kind === "character" ? (item.appearance || "") : (item.description || "");
    const wardrobeIn = kind === "character"
      ? el("input", { class: "input", type: "text", value: item.wardrobe || "", placeholder: "可选：特殊换装/状态补充（如：黄枫谷青色弟子道袍）" })
      : null;

    let draftRefs = Array.isArray(item.refSpecs) ? [...item.refSpecs] : [];
    const refPreviewWrap = el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } });
    const fileIn = el("input", { type: "file", accept: "image/*", hidden: true });

    const paintRefPreview = () => {
      clear(refPreviewWrap);
      const curRef = draftRefs[0];
      const path = curRef?.path || curRef?.localPath || "";
      if (path) {
        const imgUrl = localImg(path, 320);
        refPreviewWrap.append(
          el("img", {
            src: imgUrl,
            alt: item.name || kindLabel,
            style: { width: "84px", height: "84px", objectFit: "cover", borderRadius: "8px", border: "1px solid var(--line)", cursor: "zoom-in" },
            onClick: () => openMediaLightbox([{ src: localImg(path, 0), title: `${kindLabel}定妆图 · ${nameIn.value || item.name}` }], 0),
          }),
          el("div", { class: "col", style: { gap: "4px" } },
            el("span", { class: "badge badge-ok" }, `✓ 已锁定${kindLabel}定妆图`),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                draftRefs = [];
                paintRefPreview();
              },
            }, "✕ 移除参考图（仅用文字锚点）")
          )
        );
      } else {
        refPreviewWrap.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } },
          kind === "scene"
            ? "尚未绑定场景空镜图（未绑定时自动使用上方环境文字锚点；点击下方可一键生成无人空镜基准图）"
            : `尚未绑定${kindLabel}定妆参考图（未绑定时自动使用文字锚点；绑定后出图模型将同时锁死视觉参考图）`
        ));
      }
    };
    paintRefPreview();

    fileIn.addEventListener("change", async () => {
      const f = fileIn.files?.[0];
      fileIn.value = "";
      if (!f) return;
      try {
        const fd = new FormData();
        fd.append("file", f);
        const up = await api("POST", "/api/images/import", fd);
        if (up?.path) {
          draftRefs = [{ path: up.path, role: defaultRole, label: nameIn.value.trim() || item.name, note: descTa.value.trim() }];
          paintRefPreview();
        }
      } catch (e) {
        toast(e?.message || "上传参考图失败");
      }
    });

    const genBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: async () => {
        item.name = nameIn.value.trim() || item.name;
        if (kind === "character") {
          item.roleTag = roleTagIn.value.trim();
          item.appearance = descTa.value.trim();
          item.wardrobe = wardrobeIn.value.trim();
        } else {
          item.description = descTa.value.trim();
        }
        genBtn.disabled = true;
        genBtn.textContent = "🎨 生成定妆图中…";
        const ok = await generateSingleAssetSheet(bibleNode, kind, item);
        genBtn.disabled = false;
        genBtn.textContent = kind === "character" ? "🎨 AI 生成角色三视图 (IP-002)" : (kind === "prop" ? "🎨 AI 生成道具设定图" : "🎨 AI 生成无人空镜图");
        if (ok && item.refSpecs?.length) {
          draftRefs = [...item.refSpecs];
          paintRefPreview();
        }
      },
    }, kind === "character" ? "🎨 AI 生成角色三视图 (IP-002)" : (kind === "prop" ? "🎨 AI 生成道具设定图" : "🎨 AI 生成无人空镜图"));

    const pickGalleryBtn = openRefPickerForList ? el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        openRefPickerForList(draftRefs, 1, defaultRole, (pickedList) => {
          draftRefs = (pickedList || []).slice(0, 1).map((r) => ({
            ...r,
            role: defaultRole,
            label: nameIn.value.trim() || item.name,
            note: descTa.value.trim(),
          }));
          paintRefPreview();
        });
      },
    }, "🖼 从图鉴 / 作品库选图") : null;

    const uploadBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => fileIn.click(),
    }, "📁 上传本地图片");

    const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(560px, 84vw)" } },
      fileIn,
      el("div", { class: "row", style: { gap: "8px" } },
        el("label", { class: "pc-xhs-field", style: { flex: "1" } }, el("span", null, `${kindLabel}名称`), nameIn),
        roleTagIn ? el("label", { class: "pc-xhs-field" }, el("span", null, "身份定位"), roleTagIn) : null
      ),
      el("label", { class: "pc-xhs-field" }, el("span", null, `锁定${kindLabel}视觉锚点词（跨分镜复用）`), descTa),
      wardrobeIn ? el("label", { class: "pc-xhs-field" }, el("span", null, "换装 / 状态补充（可选）"), wardrobeIn) : null,
      el("div", { class: "card col", style: { gap: "8px", padding: "10px 12px", background: "var(--paper)" } },
        el("strong", { style: { fontSize: "12.5px" } }, `${kindLabel}定妆基准图（可选 · 双轨一致性强化）`),
        refPreviewWrap,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, genBtn, pickGalleryBtn, uploadBtn)
      )
    );

    showModal(`编辑${kindLabel}设定 · ${item.name || kindLabel}`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          item.name = nameIn.value.trim() || item.name;
          if (kind === "character") {
            item.roleTag = roleTagIn.value.trim();
            item.appearance = descTa.value.trim();
            item.wardrobe = wardrobeIn.value.trim();
          } else {
            item.description = descTa.value.trim();
          }
          item.refSpecs = draftRefs;
          recordEdit(true);
          closeModal();
        },
      }, "保存设定"),
    ]);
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
        node.narrativePov = found.narrativePov || "first_person";
        node.characters = JSON.parse(JSON.stringify(found.characters || []));
        node.props = JSON.parse(JSON.stringify(found.props || []));
        node.scenes = JSON.parse(JSON.stringify(found.scenes || []));
      }
      recordEdit(true);
    });

    const saveBibleBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "保存当前人物/道具/场景设定集，供后续百万字连载或其他画布直接复用",
      onClick: async () => {
        const sNode = findConnectedNode(node.id, "novel_source");
        const payload = buildNovelBibleFromNode(node, sNode);
        if (!payload?.title && !(payload?.characters?.length)) {
          toast("请先填写书名或添加至少 1 位人物设定");
          return;
        }
        try {
          const res = await api("POST", "/api/canvas/novel/bibles", payload);
          if (res?.bible?.id) {
            node.presetId = res.bible.id;
            await ensureBiblesLoaded();
            recordEdit(false);
            renderWorkspace();
            toast(`已保存设定圣经「${res.bible.title}」，后续连载可直接选用`);
          }
        } catch (e) {
          toast(e?.message || "保存设定圣经失败");
        }
      },
    }, "💾 存库");

    const curCustom = biblesCache.find((b) => !b.builtin && b.id === node.presetId);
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

    // Explicit Asset Sheet Image Vendor + Model Selector on Node 2 (#312)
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
      const key = `${node.id}:${curKind}:${item.id}`;
      const isGen = generatingAssetKeys.has(key);
      const desc = curKind === "character" ? item.appearance : item.description;
      const thumbNode = refPath
        ? el("img", {
            class: "pc-novel-asset-thumb",
            src: localImg(refPath, 160),
            alt: item.name || "",
            onClick: (ev) => {
              ev.stopPropagation();
              openMediaLightbox([{ src: localImg(refPath, 0), title: item.name || "定妆基准图" }], 0);
            },
          })
        : el("span", { class: "pc-novel-asset-thumb is-empty" }, curKind === "character" ? "👤" : (curKind === "prop" ? "🗡️" : "🏯"));

      cardsBox.appendChild(el("div", {
        class: "pc-novel-asset-card" + (refPath ? " has-ref" : ""),
        onClick: () => openAssetEditorModal(node, curKind, idx),
      },
        thumbNode,
        el("div", { class: "pc-novel-asset-meta" },
          el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
            el("strong", null, item.name || "未命名"),
            item.roleTag ? el("span", { class: "badge", style: { fontSize: "10px", padding: "1px 5px" } }, item.roleTag) : null,
            refPath ? el("span", { class: "pc-novel-ref-dot", title: "已锁定视觉参考图" }, "● 锁图") : null
          ),
          el("span", { class: "pc-novel-asset-desc muted" }, desc || "点击补充静态外观锚点词…")
        ),
        el("div", { class: "row", style: { gap: "3px", alignItems: "center", flexShrink: "0" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: isGen,
            title: refPath ? "重新生成定妆基准图" : "用选定生图模型与统一画风一键生成定妆基准图",
            onClick: (ev) => {
              ev.stopPropagation();
              void generateSingleAssetSheet(node, curKind, item);
            },
          }, isGen ? "…" : (refPath ? "↻" : "🎨定妆")),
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

    const missingAssets = [
      ...chars.filter((c) => !(c.refSpecs?.length) && (c.name || c.appearance)).map((item) => ({ kind: "character", item })),
      ...props.filter((p) => !(p.refSpecs?.length) && (p.name || p.description)).slice(0, 2).map((item) => ({ kind: "prop", item })),
      ...scenes.filter((s) => !(s.refSpecs?.length) && (s.name || s.description)).slice(0, 2).map((item) => ({ kind: "scene", item })),
    ];

    const addLabel = activeTab === "characters" ? "＋ 人物" : (activeTab === "props" ? "＋ 道具" : "＋ 场景");
    const footRow = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          if (activeTab === "characters") {
            node.characters.push({ id: `char_${node.characters.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", roleTag: "配角", appearance: "", wardrobe: "", refSpecs: [] });
            recordEdit(true);
            openAssetEditorModal(node, "character", node.characters.length - 1);
          } else if (activeTab === "props") {
            node.props.push({ id: `prop_${node.props.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] });
            recordEdit(true);
            openAssetEditorModal(node, "prop", node.props.length - 1);
          } else {
            node.scenes.push({ id: `scene_${node.scenes.length + 1}_${Math.random().toString(36).slice(2, 5)}`, name: "", description: "", refSpecs: [] });
            recordEdit(true);
            openAssetEditorModal(node, "scene", node.scenes.length - 1);
          }
        },
      }, addLabel),
      missingAssets.length ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: batchAssetGenBusy,
        title: `按选定生图模型依次为 ${missingAssets.length} 个未锁图的核心人物/道具/场景生成定妆基准图（可选，不生成也可直接靠文字锚点出图）`,
        onClick: async () => {
          batchAssetGenBusy = true;
          renderWorkspace();
          let okCnt = 0;
          try {
            for (const entry of missingAssets) {
              const ok = await generateSingleAssetSheet(node, entry.kind, entry.item);
              if (ok) okCnt++;
            }
            toast(`已完成 ${okCnt}/${missingAssets.length} 张核心设定定妆图`);
          } finally {
            batchAssetGenBusy = false;
            renderWorkspace();
          }
        },
      }, batchAssetGenBusy ? "⚡ 生成定妆中…" : `⚡ 补齐定妆图 (${missingAssets.length})`) : el("span", { class: "muted", style: { fontSize: "11px" } }, "✓ 核心资产已齐备")
    );

    wrap.append(
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, presetSel, saveBibleBtn, delBibleBtn),
      worldIn,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🎨 定妆生图模型（选厂商 / 模型）"),
        assetImgModelSel
      ),
      tabBar,
      curList.length ? cardsBox : el("div", { class: "muted", style: { fontSize: "11.5px", padding: "8px 2px" } }, "暂无条目，可由左侧小说一键拆解或手动添加"),
      footRow
    );
    return [wrap];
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

    const pickStyle = () => {
      if (isRunning) return;
      openResourceDialog({
        title: "选择统一漫画推文画风（定妆图与全部分镜共用）",
        items: catalog?.styles || [],
        selected: node.style1 || "",
        onPick: (picked) => {
          if (picked) {
            node.style1 = picked;
            node.styleUserPicked = true;
            recordEdit(true);
          }
        },
      });
    };
    const styleChip = xhsBatch.renderStyleChip(node.style1, {
      size: "md",
      reason: "全篇与定妆图共用统一画风 · 点击更换",
      onClick: pickStyle,
      modelRef: node.modelRef || state.modelRef || "",
    });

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
      actions.append(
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
        }, "📜 导出条漫长图")
      );
    }

    wrap.append(
      el("label", { class: "pc-xhs-field" },
        el("span", null, "图型编排策略（支持漫画 / 社媒卡 / 信息图）"),
        fmtSel,
        el("span", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } }, curStrategy.desc)
      ),
      lockedLayoutRow,
      el("div", { class: "pc-xhs-field" },
        el("span", null, "统一画风（锁定跨画面笔触与色调）"),
        styleChip
      ),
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
  };
}
