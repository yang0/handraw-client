import { chapterLook, includedInChapter } from "./asset-looks.js";
import { chapterNarrator, chapterStyle, connectChapterMovie } from "./chapter-movie.js";
import { comicEpisode, prepareComicAssets } from "./novel-comic.js";
import { SAVE_SHORTCUT_HINT, api, bindLocalImgFallback, bindRemoteImgRetry, clear, cloneData, closeModal, copyText, el, getCachedApi, hasOwn, inkFeedback, isMainModalOpen, localImg, money, onEvent, packImg, pulseAnchor, registerSaveShortcut, showModal, showStackedModal, toast } from "../api.js";
import { extractFileNameParts, openMediaLightbox, openRenameImageFileModal, revealWorkPath, sanitizeClientFileName } from "../lightbox.js";
import {
  maybeHandleGenerationPermissionError,
  preflightGeneratePermissions,
} from "../economy.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "../skills-ui.js";
import { XHS_BATCH_NODE_ENTRIES, createXhsBatchController, normalizeXhsBatchNode } from "./canvas-xhs-batch.js";
import { computeNovelTextSig, NOVEL_PROMO_NODE_ENTRIES, createNovelPromoController, normalizeNovelPromoNode } from "./canvas-novel-promo.js";
import { createCanvasArchitectController } from "./canvas-architect.js";
import { renderDeviceMockupNode, collectDeviceMockupOutputImages } from "./canvas-device-mockup.js";
import { createDefaultCustomNodeSpec, renderCustomNode, openDesignCustomNodeModal, loadSavedCustomNodes } from "./canvas-custom-node.js";
import { createAgentPanel } from "../agent-panel.js";
import {
  ADVANCED_TEMPLATE_IDS,
  CANVAS_PRESETS,
  buildImageFissionSubflow,
  buildPresetProposal,
  buildWallpaperAdapterSubflow,
  savePresetHabits,
} from "./canvas-presets.js";
import { openCanvasDirectTableImportModal } from "./canvas-table-direct-import.js";
import {
  SHEET_AUTO_THRESHOLD,
  buildSheetTelemetryHud,
  createSheetRow,
  demoteSheetToFields,
  expandSheetRows,
  mergeJobSnapshotIntoSheet,
  normalizeSheetState,
  openCanvasBatchSheetModal,
  openSheetLaunchModal,
  promoteFieldsToSheet,
  resolveRowPrompt,
  sheetSummaryStats,
} from "./canvas-batch-sheet.js";
import { buildGroupedModelSelect } from "./create.js";
import { openSaveToAssetKitModal } from "./asset-kits.js";
import { openPublishModal } from "./publish-modal.js";
import {
  MAX_REF_IMAGES,
  bindPageImagePaste,
  importTempReferenceFile,
  openReferencePickerModal,
} from "./ref-picker.js";
import {
  DEFAULT_MOODS,
  RATIOS,
  WHITESPACE_OPTIONS,
  field,
  isComicStoryboardLayout,
  isLogoLayout,
  openResourceDialog,
  randomFreeStyleCode,
  randomFreeStyleCodes,
  readModelPref,
  resourceId,
  resourceName,
  resourceThumbUrl,
  studioMount,
  writeModelPref,
} from "./studio-controls.js";

const REF_ROLES = [
  "角色长相",
  "产品主体",
  "构图姿势",
  "画风质感",
  "服装道具",
  "场景氛围",
  "垫图重绘",
  "自定义",
];

const RESOLUTIONS = ["1k", "2k", "4k"];

const CANVAS_PLACEHOLDER_TITLES = new Set([
  "",
  "未命名画布",
  "参数组合画布",
  "画布",
  "新建画布",
  "未命名",
  "未命名作品",
  "未命名系列图",
  "画布作品",
  "画布生成",
  "画布生成结果",
  "系列图",
  "系列创作",
  "手绘视觉主题展示",
  "基于所附参考图的手绘创作",
  "基于参考图的手绘创作",
]);

const RE_CANVAS_TITLE_LEAD = /^(?:(?:封面|主图|首图|标题|主题|痛点场景|核心干货\s*\d*|收尾总结|配图\s*\d*|分镜\s*\d*)\s*[：:\-—｜|]\s*|第\s*\d+\s*[张页图幅节章]\s*[：:\-—·、\s]\s*|(?:图|页|[Pp]|[Ss]lide)\s*\d+\s*[：:\-—·、.]\s*|\d+\s*[.、)）]\s*)/;
const RE_CANVAS_TITLE_HELPER = /\s*[（(][^（）()]{0,16}(?:视觉冲击|主图|封面图?|配图|竖版|横版|构图|手绘风)[^（）()]{0,12}[）)]\s*$/;

function stripCanvasComboSuffix(raw) {
  return String(raw || "").trim().replace(/(?:\s*·\s*组合|\s*-\s*组合)+$/, "").trim();
}

function isPlaceholderCanvasTitle(raw) {
  const s = stripCanvasComboSuffix(raw);
  if (CANVAS_PLACEHOLDER_TITLES.has(s)) return true;
  if (
    s.startsWith("小说推文工坊")
    || s.startsWith("小红书批量内容工厂")
    || s.startsWith("一题多风格")
    || s.startsWith("品牌多图对比")
    || s.startsWith("社媒图文矩阵")
  ) {
    return true;
  }
  return false;
}

function cleanCanvasTitleCandidate(raw, maxLen = 28) {
  const firstLine = String(raw || "").replace(/\r\n?/g, "\n").split("\n").map((s) => s.trim()).find(Boolean) || "";
  if (!firstLine) return "";
  let line = firstLine;
  for (let i = 0; i < 2; i++) {
    const next = line.replace(RE_CANVAS_TITLE_LEAD, "").trim();
    if (!next || next === line) break;
    line = next;
  }
  const stripped = line.replace(RE_CANVAS_TITLE_HELPER, "").trim();
  if ([...stripped].length >= 4) line = stripped;
  line = line.replace(/^[「『《“"']+|[」』》”"']+$/g, "").replace(/\s+/g, " ").trim();
  if (isPlaceholderCanvasTitle(line)) return "";
  const chars = [...line];
  if (chars.length > maxLen) {
    let cut = maxLen;
    for (let i = 8; i < maxLen && i < chars.length; i++) {
      if ("。！？；｜|—".includes(chars[i])) {
        cut = i;
        break;
      }
    }
    line = chars.slice(0, cut).join("").replace(/[，、：:；;—\-\s]+$/, "");
  }
  return isPlaceholderCanvasTitle(line) ? "" : line;
}

function canvasItemsPromptSig(items) {
  return (items || [])
    .slice(0, 8)
    .map((it) => `${String(it?.theme || "").trim()}\u0000${String(it?.text || "").trim()}`)
    .join("\u0001");
}

function deriveCanvasRunTitle(stateName, items, copyNodes = [], fallbackPrompt = "") {
  const explicit = stripCanvasComboSuffix(stateName);
  if (!isPlaceholderCanvasTitle(explicit)) return [...explicit].slice(0, 40).join("");
  for (const cn of copyNodes || []) {
    const t = cleanCanvasTitleCandidate(cn?.result?.activeTitle || cn?.result?.titles?.[0] || "", 28);
    if (t) return t;
  }
  for (const it of items || []) {
    const t = cleanCanvasTitleCandidate(it?.theme, 28) || cleanCanvasTitleCandidate(it?.text, 28);
    if (t) return t;
  }
  const fromPrompt = cleanCanvasTitleCandidate(fallbackPrompt, 24);
  if (fromPrompt) return fromPrompt;
  for (const it of items || []) {
    for (const rs of it?.refSpecs || []) {
      const t = cleanCanvasTitleCandidate(rs?.note || rs?.label, 24);
      if (t) return t;
    }
  }
  return "";
}

const COPY_PLATFORMS = [
  { id: "xiaohongshu", label: "📕 小红书", defaultTitle: "小红书文案" },
  { id: "wechat", label: "💚 公众号", defaultTitle: "公众号文案" },
  { id: "douyin", label: "🎵 抖音", defaultTitle: "抖音文案" },
  { id: "moments", label: "💬 朋友圈", defaultTitle: "朋友圈文案" },
];

const COPY_TONES = ["干货种草", "真实体验", "痛点反常识", "温暖治愈"];

const PARAM_LABELS = {
  prompt: "主题",
  text: "画面文字",
  refs: "参考图",
  style1: "画风方案",
  layout: "图型",
  ratio: "比例",
  colors: "配色",
  tones: "影调",
  moods: "氛围",
  whitespace: "留白",
  mode: "创作模式",
};

const NODE_MENU_ENTRIES = [
  ...NOVEL_PROMO_NODE_ENTRIES,
  ...XHS_BATCH_NODE_ENTRIES,
  { type: "reference", refKind: "cast", name: "👤 角色定妆", group: "生成流程", detail: "新增独立 16:9 三/四视图角色定妆卡（多角色请各自建 1 个）并自动连向下游", out: true },
  { type: "reference", refKind: "upload", name: "🖼️ 参考图素材", group: "生成流程", detail: "上传 1~6 张姿势、背景、商品或画风参考图", out: true },
  { type: "parameters", name: "🎛️ 出图参数", group: "生成流程", detail: "在一张卡里编辑主题、画面文字、参考图、画风、图型和比例", out: true },
  { type: "output", name: "🚀 批量出图", group: "生成流程", detail: "接收参数与参考图，设置模型、分辨率与每组张数", in: true },
  { type: "device_mockup", name: "📱 多设备样机与打包", group: "生成流程", detail: "零成本合成五端设备展示首图，支持精准像素打包与 AI 实景桌搭", in: true, out: true },
  { type: "custom_node", action: "design_custom_node", name: "✨ AI 设计新节点…", group: "生成流程", detail: "用一句话让 AI 设计专属分析/拆词/质检节点，可存为复用节点", in: true, out: true },
  { type: "copy", name: "📝 文案生成", group: "生成流程", detail: "读取上游分镜主题与参考元素，同步生成小红书/公众号/抖音/朋友圈标题、正文与标签", in: true },
  { type: "post", name: "📕 笔记", group: "生成流程", detail: "汇聚出图结果与文案，组成可手机预览、导出的图文笔记（不调用模型、不花钱）", in: true },
  { type: "combine", name: "🔀 参数组合", group: "高级节点", detail: "把多条连线的参考图与参数合成出图方案", in: true, out: true },
  ...Object.entries(PARAM_LABELS).filter(([k]) => k !== "refs").map(([parameter, name]) => ({
    type: "parameter",
    parameter,
    name,
    group: "单项参数",
    detail: `添加独立的「${name}」候选节点`,
    out: true,
  })),
];

function uid(prefix = "n") {
  return prefix + "_" + Math.random().toString(36).slice(2, 8);
}

const PC_ICON_PATHS = {
  folder: '<path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h3.1l1.5 1.6h6.4A1.5 1.5 0 0 1 17 8.1v6.4a1.5 1.5 0 0 1-1.5 1.5h-11A1.5 1.5 0 0 1 3 14.5z"/>',
  canvasNew: '<rect x="3.2" y="3.2" width="13.6" height="13.6" rx="3"/><path d="M10 6.8v6.4M6.8 10h6.4"/>',
  chevronDown: '<path d="m5.5 8 4.5 4.5L14.5 8"/>',
  plus: '<path d="M10 4.2v11.6M4.2 10h11.6"/>',
  minus: '<path d="M4.5 10h11"/>',
  sparkles: '<path d="M10 3.2 11.4 7.6 15.8 9 11.4 10.4 10 14.8 8.6 10.4 4.2 9 8.6 7.6z"/><path d="M15.5 3.2v2.4M14.3 4.4h2.4"/>',
  panelRight: '<rect x="3" y="4" width="14" height="12" rx="2"/><path d="M12.2 4v12"/>',
  play: '<path d="M7 5.2 15.2 10 7 14.8z" fill="currentColor" stroke="none"/>',
  stop: '<rect x="5.2" y="5.2" width="9.6" height="9.6" rx="2.1" fill="currentColor" stroke="none"/>',
  undo: '<path d="M6.5 6.8H12a3.8 3.8 0 0 1 0 7.6H8.2"/><path d="m8.8 4.3-2.6 2.5 2.6 2.5"/>',
  redo: '<path d="M13.5 6.8H8a3.8 3.8 0 0 0 0 7.6h3.8"/><path d="m11.2 4.3 2.6 2.5-2.6 2.5"/>',
  fit: '<path d="M3.8 7.2V4.8a1 1 0 0 1 1-1h2.4M16.2 7.2V4.8a1 1 0 0 0-1-1h-2.4M3.8 12.8v2.4a1 1 0 0 0 1 1h2.4M16.2 12.8v2.4a1 1 0 0 1-1 1h-2.4"/>',
  layout: '<rect x="3.2" y="4" width="5.2" height="4.8" rx="1.2"/><rect x="11.6" y="4" width="5.2" height="4.8" rx="1.2"/><rect x="11.6" y="11.2" width="5.2" height="4.8" rx="1.2"/><path d="M8.4 6.4h3.2M9.8 6.4v7.2h1.8"/>',
  help: '<circle cx="10" cy="10" r="7.2"/><path d="M8 7.8a2.1 2.1 0 0 1 4 .7c0 1.4-2 1.6-2 2.8"/><circle cx="10" cy="14" r=".7" fill="currentColor" stroke="none"/>',
  folderOpen: '<path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h3l1.4 1.6h5.6a1.5 1.5 0 0 1 1.5 1.5v1H4.8L3 14.5z"/><path d="M4.8 9.1h12.2l-1.5 5.4a1.2 1.2 0 0 1-1.2.9H3.8a.8.8 0 0 1-.8-1z"/>',
  trash: '<path d="M4.5 6h11M8 6V4.4a1 1 0 0 1 1-1h2a1 1 0 0 1 1 1V6M6.2 6l.6 9.2a1.2 1.2 0 0 0 1.2 1.1h4a1.2 1.2 0 0 0 1.2-1.1L13.8 6"/>',
  check: '<path d="m4.5 10.2 3.5 3.6 7.5-7.6"/>',
  close: '<path d="m5.5 5.5 9 9M14.5 5.5l-9 9"/>',
  save: '<path d="M4.5 3.5h8.6l3.4 3.4v8.6a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1v-11a1 1 0 0 1 1-1z"/><path d="M6.8 3.5v4.2h5.8V3.5"/><path d="M6.5 16.5v-5h7v5"/>',
  image: '<rect x="3.2" y="4" width="13.6" height="12" rx="2"/><circle cx="7.4" cy="8.2" r="1.2"/><path d="m4.5 14.5 3.6-3.6 2.6 2.5 2.1-2.1 2.7 3.2"/>',
};

function pcIcon(name, size = 14) {
  const wrap = document.createElement("span");
  wrap.className = "pc-ico";
  wrap.setAttribute("aria-hidden", "true");
  wrap.innerHTML = `<svg viewBox="0 0 20 20" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">${PC_ICON_PATHS[name] || ""}</svg>`;
  return wrap;
}

function normalizeRefItem(raw, fallbackRole = "", fallbackNote = "") {
  if (!raw) return null;
  if (typeof raw === "string") {
    const p = raw.trim();
    if (!p) return null;
    return {
      path: p,
      label: p.split(/[\\/]/).pop() || "参考图",
      role: fallbackRole || "",
      note: fallbackNote || "",
      source: "upload",
    };
  }
  const p = String(raw.path || raw.localPath || "").trim();
  if (!p) return null;
  return {
    path: p,
    label: String(raw.label || raw.name || p.split(/[\\/]/).pop() || "参考图"),
    role: String(raw.role ?? fallbackRole ?? ""),
    note: String(raw.note ?? fallbackNote ?? ""),
    source: String(raw.source || "upload"),
    galleryId: String(raw.galleryId || ""),
    itemId: String(raw.itemId || ""),
    variant: String(raw.variant || ""),
    assetId: String(raw.assetId || ""),
  };
}

function normalizeRefPathKey(rawPath) {
  let s = String(rawPath || "").trim();
  if (!s) return "";
  if (s.startsWith("/files/local")) {
    const m = s.match(/[?&]p=([^&]+)/);
    if (m) {
      try { s = decodeURIComponent(m[1]); } catch { s = m[1]; }
    }
  }
  return s.replace(/\\/g, "/").replace(/\/+/g, "/").replace(/^\.\//, "").toLowerCase();
}

function normalizeRefList(list, fallbackRole = "", fallbackNote = "") {
  const out = [];
  const seen = new Set();
  for (const raw of Array.isArray(list) ? list : []) {
    const item = normalizeRefItem(raw, fallbackRole, fallbackNote);
    if (!item) continue;
    const key = normalizeRefPathKey(item.path);
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push(item);
    if (out.length >= MAX_REF_IMAGES) break;
  }
  return out;
}

function mergeRefLists(listA, listB) {
  return normalizeRefList([...(Array.isArray(listA) ? listA : []), ...(Array.isArray(listB) ? listB : [])]);
}

function mergeRowPieces(base, piece) {
  const next = { ...(base || {}), ...(piece || {}) };
  if (Array.isArray(base?.refs) || Array.isArray(piece?.refs)) {
    next.refs = mergeRefLists(base?.refs, piece?.refs);
  }
  return next;
}

function normalizeRecommendedStyles(raw, catalog) {
  if (!Array.isArray(raw)) return [];
  const styles = Array.isArray(catalog?.styles) ? catalog.styles : [];
  const seen = new Set();
  const out = [];
  for (const item of raw) {
    const id = typeof item === "string"
      ? item.trim()
      : String(item?.id || item?.code || item?.number || item?.style || "").trim();
    if (!id) continue;
    const key = id.toUpperCase();
    if (seen.has(key)) continue;
    seen.add(key);
    const obj = styles.find((s) => String(s.number || "").toUpperCase() === key);
    const name = (typeof item === "object" && item?.name ? String(item.name).trim() : "")
      || (obj ? resourceName(obj) : "")
      || id;
    const reason = typeof item === "object" && item?.reason ? String(item.reason).trim() : "";
    out.push({
      id: obj?.number || id,
      name,
      reason,
      image: obj?.image || "",
      locked: Boolean(typeof item === "object" && item?.locked),
    });
    if (out.length >= 4) break;
  }
  return out;
}

function initialCandidate(field, catalog, existingValues = []) {
  if (field === "style1") return randomFreeStyleCode(catalog?.styles, existingValues);
  if (field === "ratio") return "3:4";
  if (field === "mode") return "graphic-text";
  if (field === "whitespace") return "";
  if (field === "refs") return [];
  if (field === "colors" || field === "tones" || field === "moods") return [];
  return "";
}

function randomizeTemplateStyles(graph, catalog) {
  if (!graph || !Array.isArray(graph.nodes)) return graph;
  for (const n of graph.nodes) {
    if (!n) continue;
    if (n.type === "parameters" && Array.isArray(n.fields?.style1) && n.fields.style1.length) {
      n.fields.style1 = randomFreeStyleCodes(catalog?.styles, n.fields.style1.length);
    } else if (n.type === "parameter" && n.parameter === "style1" && Array.isArray(n.values) && n.values.length) {
      n.values = randomFreeStyleCodes(catalog?.styles, n.values.length);
    } else if (n.type === "batch_runner") {
      const targetLen = Math.max(2, Array.isArray(n.stylePool) ? n.stylePool.length : 2);
      const pool = Array.from(new Set(randomFreeStyleCodes(catalog?.styles, targetLen)));
      n.style1 = pool[0] || randomFreeStyleCode(catalog?.styles);
      n.stylePool = pool.length ? pool : [n.style1];
    } else if (n.type === "novel_director") {
      n.style1 = randomFreeStyleCode(catalog?.styles);
      n.styleUserPicked = false;
    }
  }
  return graph;
}

function emptyOnboardingGraph() {
  return { format: 2, nodes: [], edges: [] };
}

function blankGraph(catalog) {
  const s1 = randomFreeStyleCode(catalog?.styles);
  return {
    format: 2,
    nodes: [
      {
        id: "params",
        type: "parameters",
        mode: "cartesian",
        x: 36,
        y: 36,
        fieldOrder: ["prompt", "style1", "layout", "ratio"],
        fields: {
          prompt: [""],
          style1: [s1],
          layout: [""],
          ratio: ["3:4"],
        },
      },
      {
        id: "output",
        type: "output",
        mode: "cartesian",
        repeat: 1,
        resolution: "1k",
        x: 500,
        y: 120,
      },
    ],
    edges: [{ id: "e_init", from: "params", to: "output" }],
  };
}

function dedupeGraphEdges(edges) {
  const seen = new Set();
  const out = [];
  for (const e of edges || []) {
    if (!e || !e.from || !e.to || e.from === e.to) continue;
    const key = `${e.from}->${e.to}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(e);
  }
  return out;
}

const CANONICAL_PARAM_FIELDS = [
  "prompt",
  "text",
  "refs",
  "style1",
  "layout",
  "ratio",
  "colors",
  "tones",
  "moods",
  "whitespace",
  "mode",
];

function normalizeCanvasNodeTypeAlias(rawType, node) {
  const t = String(rawType || "").trim().toLowerCase();
  if ([
    "parameters", "parameter", "reference", "combine", "output", "copy", "post",
    "device_mockup", "custom_node",
    "persona", "topics", "batch_runner",
    "novel_book", "novel_source", "novel_bible", "novel_director", "novel_video",
  ].includes(t)) {
    return { type: t, forcedParam: "" };
  }
  if (["mockup", "wallpaper_mockup", "device_showcase"].includes(t)) return { type: "device_mockup", forcedParam: "" };
  if (["custom", "ai_custom", "custom_script"].includes(t)) return { type: "custom_node", forcedParam: "" };
  if (["ref", "image_ref", "ref_image", "screenshot", "screenshots", "asset", "assets", "material", "materials", "input_image"].includes(t)) {
    return { type: "reference", forcedParam: "" };
  }
  if (["params", "param_group", "config", "prompt_group", "settings"].includes(t)) {
    return { type: "parameters", forcedParam: "" };
  }
  if (["param", "single_param"].includes(t)) {
    return { type: "parameter", forcedParam: "" };
  }
  if (["prompt", "prompts", "theme", "themes"].includes(t)) {
    return node?.fields && typeof node.fields === "object"
      ? { type: "parameters", forcedParam: "" }
      : { type: "parameter", forcedParam: "prompt" };
  }
  if (["style", "styles"].includes(t)) {
    return node?.fields && typeof node.fields === "object"
      ? { type: "parameters", forcedParam: "" }
      : { type: "parameter", forcedParam: "style1" };
  }
  if (["merge", "mixer", "join"].includes(t)) return { type: "combine", forcedParam: "" };
  if (["generate", "image_output", "render", "image_gen", "generator", "draw"].includes(t)) return { type: "output", forcedParam: "" };
  if (["text_copy", "caption", "copywriting", "article", "script"].includes(t)) return { type: "copy", forcedParam: "" };
  if (["note", "xhs_post", "assemble", "publish", "card"].includes(t)) return { type: "post", forcedParam: "" };
  return { type: "", forcedParam: "" };
}

function extractSlideStringItem(item) {
  if (typeof item === "string") return item;
  if (item && typeof item === "object") {
    for (const k of ["prompt", "theme", "desc", "description", "scene", "visual", "content"]) {
      if (typeof item[k] === "string" && item[k].trim()) {
        const t = typeof item.title === "string" ? item.title.trim() : "";
        return t && !item[k].includes(t) ? `${t}：${item[k].trim()}` : item[k].trim();
      }
    }
    if (typeof item.title === "string" && item.title.trim()) return item.title.trim();
  }
  if (typeof item === "number") return String(item);
  return "";
}

function coerceCanvasParamFieldArray(fieldName, rawVal, catalog) {
  if (fieldName === "refs") {
    if (!Array.isArray(rawVal) || !rawVal.length) return [[]];
    if (rawVal.every((x) => Array.isArray(x))) {
      return rawVal.map((g) => normalizeRefList(g));
    }
    return [normalizeRefList(rawVal)];
  }
  if (fieldName === "colors" || fieldName === "tones" || fieldName === "moods") {
    if (Array.isArray(rawVal)) {
      if (!rawVal.length) return [[]];
      if (rawVal.every((x) => Array.isArray(x))) {
        return rawVal.map((g) => g.map((s) => String(s || "").trim()).filter(Boolean));
      }
      const flat = rawVal.map((s) => String(s || "").trim()).filter(Boolean);
      return [flat];
    }
    if (typeof rawVal === "string" && rawVal.trim()) return [[rawVal.trim()]];
    return [[]];
  }
  if (fieldName === "style1") {
    const normalizeOneStyle = (it) => {
      if (typeof it === "string") return it.trim();
      if (it && typeof it === "object") {
        const s1 = String(it.style1 || it.id || it.style || it.code || "").trim();
        const s2 = String(it.style2 || "").trim();
        if (!s1) return "";
        return s2 ? { style1: s1, style2: s2 } : s1;
      }
      return "";
    };
    const arr = Array.isArray(rawVal)
      ? rawVal.map(normalizeOneStyle).filter(Boolean)
      : [normalizeOneStyle(rawVal)].filter(Boolean);
    return arr.length ? arr : [randomFreeStyleCode(catalog?.styles)];
  }
  const rawArr = Array.isArray(rawVal) ? rawVal : (rawVal != null && rawVal !== "" ? [rawVal] : []);
  const strArr = rawArr.map(extractSlideStringItem);
  if (fieldName === "prompt") {
    const nonEmpty = strArr.map((s) => s.trim()).filter(Boolean);
    return nonEmpty.length ? nonEmpty : [strArr[0] || ""];
  }
  if (fieldName === "ratio") {
    const clean = strArr.map((s) => s.trim()).filter(Boolean);
    return clean.length ? clean : ["3:4"];
  }
  if (fieldName === "mode") {
    const clean = strArr
      .map((s) => s.trim().toLowerCase())
      .filter((s) => s === "graphic-text" || s === "pure-image" || s === "poster");
    return clean.length ? clean : ["graphic-text"];
  }
  if (fieldName === "layout") {
    return strArr.length ? strArr.map((s) => s.trim()) : [""];
  }
  const clean = strArr.map((s) => s.trim());
  return clean.length ? clean : [initialCandidate(fieldName, catalog)];
}

function normalizeParametersNode(n, catalog) {
  const out = { ...n, type: "parameters" };
  let rescuedGenMode = "";
  const rawNodeMode = String(out.mode || "").trim().toLowerCase();
  if (rawNodeMode === "zip") {
    out.mode = "zip";
  } else {
    if (rawNodeMode === "graphic-text" || rawNodeMode === "pure-image" || rawNodeMode === "poster") {
      rescuedGenMode = rawNodeMode;
    }
    out.mode = "cartesian";
  }

  const rawFields = (out.fields && typeof out.fields === "object" && !Array.isArray(out.fields))
    ? { ...out.fields }
    : ((out.data && typeof out.data === "object" && !Array.isArray(out.data)) ? { ...out.data } : {});

  const keyAliases = {
    prompts: "prompt",
    scenes: "prompt",
    themes: "prompt",
    description: "prompt",
    items: "prompt",
    texts: "text",
    caption: "text",
    style: "style1",
    styles: "style1",
    layouts: "layout",
    aspectRatio: "ratio",
    aspect_ratio: "ratio",
    color: "colors",
    tone: "tones",
    mood: "moods",
  };
  for (const [srcK, dstK] of Object.entries({
    prompt: "prompt", text: "text", style1: "style1", layout: "layout", ratio: "ratio",
    colors: "colors", tones: "tones", moods: "moods", whitespace: "whitespace",
    ...keyAliases,
  })) {
    if (hasOwn(out, srcK) && !hasOwn(rawFields, dstK)) {
      rawFields[dstK] = out[srcK];
    }
    if (srcK !== "type" && srcK !== "id" && srcK !== "mode" && hasOwn(out, srcK)) {
      delete out[srcK];
    }
  }
  delete out.data;

  for (const [alias, canonical] of Object.entries(keyAliases)) {
    if (hasOwn(rawFields, alias)) {
      if (!hasOwn(rawFields, canonical)) rawFields[canonical] = rawFields[alias];
      delete rawFields[alias];
    }
  }
  if (rescuedGenMode && !hasOwn(rawFields, "mode")) {
    rawFields.mode = [rescuedGenMode];
  }

  const cleanFields = {};
  for (const fk of CANONICAL_PARAM_FIELDS) {
    if (hasOwn(rawFields, fk) && rawFields[fk] !== undefined && rawFields[fk] !== null) {
      cleanFields[fk] = coerceCanvasParamFieldArray(fk, rawFields[fk], catalog);
    }
  }
  if (!hasOwn(cleanFields, "prompt")) cleanFields.prompt = [""];
  if (!hasOwn(cleanFields, "style1")) cleanFields.style1 = [randomFreeStyleCode(catalog?.styles)];
  if (!hasOwn(cleanFields, "ratio")) cleanFields.ratio = ["3:4"];

  const rawOrder = Array.isArray(out.fieldOrder) ? out.fieldOrder : [];
  const order = [];
  const seen = new Set();
  for (const rawKey of rawOrder) {
    const k = keyAliases[rawKey] || String(rawKey || "").trim();
    if (hasOwn(PARAM_LABELS, k) && hasOwn(cleanFields, k) && !seen.has(k)) {
      seen.add(k);
      order.push(k);
    }
  }
  for (const fk of CANONICAL_PARAM_FIELDS) {
    if (hasOwn(cleanFields, fk) && !seen.has(fk)) {
      seen.add(fk);
      order.push(fk);
    }
  }
  out.fields = cleanFields;
  out.fieldOrder = order;
  const pLen = cleanFields.prompt.length;
  const rawFileNames = Array.isArray(rawFields.fileName) ? rawFields.fileName : [];
  if (rawFileNames.some((s) => String(s || "").trim() !== "")) {
    const cleanFNs = [];
    for (let i = 0; i < pLen; i++) cleanFNs.push(String(rawFileNames[i] || "").trim());
    cleanFields.fileName = cleanFNs;
  }
  if (out.fileNamePrefix !== undefined) {
    out.fileNamePrefix = String(out.fileNamePrefix || "").trim();
  }
  const rawThemeRefs = Array.isArray(out.themeRefs) ? out.themeRefs : [];
  const rawThemeHints = Array.isArray(out.themeRefHints) ? out.themeRefHints : [];
  const cleanThemeRefs = [];
  const cleanThemeHints = [];
  for (let i = 0; i < pLen; i++) {
    const hint = String(rawThemeHints[i] || "").trim();
    cleanThemeHints.push(hint);
    cleanThemeRefs.push(normalizeRefList(Array.isArray(rawThemeRefs[i]) ? rawThemeRefs[i] : [], "角色长相", hint));
  }
  out.themeRefs = cleanThemeRefs;
  out.themeRefHints = cleanThemeHints;
  if (!rawNodeMode && pLen > 1 && Array.isArray(cleanFields.layout) && cleanFields.layout.length === pLen && (cleanFields.style1?.length || 1) <= 1) {
    out.mode = "zip";
  }
  if (out.sheet && typeof out.sheet === "object") {
    out.sheet = normalizeSheetState(out.sheet, out);
  }
  return out;
}

function normalizeParameterNode(n, catalog, forcedParam = "") {
  const out = { ...n, type: "parameter" };
  let param = String(out.parameter || forcedParam || "").trim();
  const lower = param.toLowerCase();
  if (lower === "style" || lower === "styles") param = "style1";
  else if (["prompts", "theme", "themes", "scene", "scenes"].includes(lower)) param = "prompt";
  else if (lower === "texts" || lower === "caption") param = "text";
  else if (lower === "aspectratio" || lower === "aspect_ratio") param = "ratio";
  if (!hasOwn(PARAM_LABELS, param) || param === "refs") param = "prompt";
  out.parameter = param;

  const rawVals = out.values !== undefined
    ? out.values
    : (out.value !== undefined ? out.value : out.data?.items);
  delete out.value;
  delete out.data;
  out.values = coerceCanvasParamFieldArray(param, rawVals, catalog);
  return out;
}

function isLegalV2EdgeType(fromType, toType) {
  if (toType === "topics") return fromType === "persona";
  if (toType === "batch_runner") return ["persona", "topics", "parameters", "parameter", "reference", "combine", "copy"].includes(fromType);
  if (toType === "novel_book") return false;
  if (toType === "novel_source") return fromType === "novel_book";
  if (toType === "novel_bible") return fromType === "novel_source";
  if (toType === "novel_director") return ["novel_source", "novel_bible", "reference", "copy", "parameters"].includes(fromType);
  if (toType === "novel_video") return fromType === "novel_director";
  if (toType === "device_mockup") return fromType === "output" || fromType === "reference";
  if (fromType === "device_mockup") return toType === "post";
  if (toType === "custom_node") {
    return ["parameters", "parameter", "reference", "output", "copy", "combine", "custom_node"].includes(fromType);
  }
  if (fromType === "custom_node") {
    return ["parameters", "output", "copy", "post", "combine", "custom_node"].includes(toType);
  }
  if (toType === "post") return fromType === "output" || fromType === "copy" || fromType === "device_mockup" || fromType === "custom_node";
  if (toType === "reference") return fromType === "output";
  if (toType === "combine" || toType === "output" || toType === "copy") {
    return ["reference", "parameters", "parameter", "combine", "custom_node"].includes(fromType);
  }
  return false;
}

function repairNormalizedV2Graph(cleanNodes, rawEdges) {
  const byId = new Map(cleanNodes.map((n) => [n.id, n]));
  const rawPairs = [];
  const outgoing = new Map();
  const incoming = new Map();

  for (const e of rawEdges || []) {
    const from = String(e?.from || e?.source || "").trim();
    const to = String(e?.to || e?.target || "").trim();
    if (!from || !to || from === to || !byId.has(from) || !byId.has(to)) continue;
    rawPairs.push({ id: e.id || "", from, to });
    if (!outgoing.has(from)) outgoing.set(from, []);
    outgoing.get(from).push(to);
    if (!incoming.has(to)) incoming.set(to, []);
    incoming.get(to).push(from);
  }

  const findDownstreamSinks = (startId) => {
    const sinks = [];
    const seen = new Set([startId]);
    const q = [...(outgoing.get(startId) || [])];
    while (q.length) {
      const cur = q.shift();
      if (seen.has(cur)) continue;
      seen.add(cur);
      const nt = byId.get(cur)?.type;
      if (["combine", "output", "copy", "batch_runner", "novel_director"].includes(nt)) {
        sinks.push(cur);
        if (nt === "output") {
          for (const nxt of outgoing.get(cur) || []) {
            if (byId.get(nxt)?.type === "copy" && !seen.has(nxt)) sinks.push(nxt);
          }
        }
      } else {
        q.push(...(outgoing.get(cur) || []));
      }
    }
    return sinks;
  };

  const combineIds = cleanNodes.filter((n) => n.type === "combine").map((n) => n.id);
  const outputIds = cleanNodes.filter((n) => n.type === "output").map((n) => n.id);
  const copyIds = cleanNodes.filter((n) => n.type === "copy").map((n) => n.id);
  const postIds = cleanNodes.filter((n) => n.type === "post").map((n) => n.id);
  const feederIds = cleanNodes.filter((n) => ["reference", "parameters", "parameter", "combine"].includes(n.type)).map((n) => n.id);

  const expanded = [];
  for (const p of rawPairs) {
    const ft = byId.get(p.from)?.type;
    const tt = byId.get(p.to)?.type;
    if (isLegalV2EdgeType(ft, tt)) {
      expanded.push(p);
      continue;
    }
    if (["reference", "parameters", "parameter"].includes(ft) && ["parameters", "parameter", "reference"].includes(tt)) {
      let sinks = findDownstreamSinks(p.to);
      if (!sinks.length) sinks = combineIds.length ? combineIds : [...outputIds, ...copyIds];
      sinks.forEach((sk) => {
        if (sk !== p.from) expanded.push({ id: "", from: p.from, to: sk });
      });
      continue;
    }
    if (ft === "output" && tt === "copy") {
      const ups = (incoming.get(p.from) || []).filter((u) => ["reference", "parameters", "parameter", "combine"].includes(byId.get(u)?.type));
      (ups.length ? ups : feederIds).forEach((u) => expanded.push({ id: "", from: u, to: p.to }));
      postIds.forEach((pid) => expanded.push({ id: "", from: p.from, to: pid }));
      continue;
    }
    if (ft === "copy" && tt === "output") {
      const ups = (incoming.get(p.from) || []).filter((u) => ["reference", "parameters", "parameter", "combine"].includes(byId.get(u)?.type));
      (ups.length ? ups : feederIds).forEach((u) => expanded.push({ id: "", from: u, to: p.to }));
      postIds.forEach((pid) => expanded.push({ id: "", from: p.from, to: pid }));
    }
  }

  const seenEdge = new Set();
  const postCopyAssigned = new Set();
  const adj = new Map();
  const createsCycle = (from, to) => {
    const stack = [to];
    const visited = new Set();
    while (stack.length) {
      const cur = stack.pop();
      if (cur === from) return true;
      if (visited.has(cur)) continue;
      visited.add(cur);
      for (const nxt of adj.get(cur) || []) stack.push(nxt);
    }
    return false;
  };

  const validEdges = [];
  for (const ep of expanded) {
    const fn = byId.get(ep.from);
    const tn = byId.get(ep.to);
    if (!fn || !tn || ep.from === ep.to || !isLegalV2EdgeType(fn.type, tn.type)) continue;
    const key = `${ep.from}->${ep.to}`;
    if (seenEdge.has(key)) continue;
    if (tn.type === "post" && fn.type === "copy" && postCopyAssigned.has(ep.to)) continue;
    if (createsCycle(ep.from, ep.to)) continue;
    seenEdge.add(key);
    if (tn.type === "post" && fn.type === "copy") postCopyAssigned.add(ep.to);
    if (!adj.has(ep.from)) adj.set(ep.from, []);
    adj.get(ep.from).push(ep.to);
    validEdges.push({ id: ep.id || uid("edge"), from: ep.from, to: ep.to });
  }

  // Repair missing or stacked-on-same-spot coordinates automatically.
  let needsCoords = cleanNodes.some((n) => typeof n.x !== "number" || !Number.isFinite(n.x) || typeof n.y !== "number" || !Number.isFinite(n.y));
  if (!needsCoords && cleanNodes.length > 1) {
    for (let i = 0; i < cleanNodes.length && !needsCoords; i++) {
      for (let j = i + 1; j < cleanNodes.length; j++) {
        if (Math.abs(cleanNodes[i].x - cleanNodes[j].x) < 80 && Math.abs(cleanNodes[i].y - cleanNodes[j].y) < 60) {
          needsCoords = true;
          break;
        }
      }
    }
  }
  if (needsCoords) {
    layoutNodesInTopologicalColumns(cleanNodes, validEdges);
  }
  return validEdges;
}

export function layoutNodesInTopologicalColumns(nodes, edges) {
  if (!Array.isArray(nodes) || !nodes.length) return;
  const edgeList = Array.isArray(edges) ? edges : [];
  const depth = new Map();
  const getDepth = (id, seen = new Set()) => {
    if (depth.has(id)) return depth.get(id);
    if (seen.has(id)) return 0;
    seen.add(id);
    const inEdges = edgeList.filter((e) => e.to === id);
    const d = inEdges.length ? Math.max(...inEdges.map((e) => getDepth(e.from, new Set(seen)) + 1)) : 0;
    depth.set(id, d);
    return d;
  };
  nodes.forEach((n) => getDepth(n.id));

  const byId = new Map(nodes.map((n) => [n.id, n]));
  const isChainedStageOutput = (n) => n.type === "output"
    && edgeList.some((e) => e.from === n.id && ["reference", "custom_node"].includes(byId.get(e.to)?.type));

  let genDepth = 0;
  nodes.forEach((n) => {
    if (["output", "copy", "batch_runner", "novel_director"].includes(n.type) && !isChainedStageOutput(n)) {
      genDepth = Math.max(genDepth, depth.get(n.id) || 0);
    }
  });
  if (genDepth < 1 && nodes.length > 1) genDepth = 1;
  nodes.forEach((n) => {
    if (["output", "copy", "batch_runner", "novel_director"].includes(n.type) && !isChainedStageOutput(n)) {
      depth.set(n.id, Math.max(depth.get(n.id) || 0, genDepth));
    }
  });
  nodes.forEach((n) => {
    if (n.type === "device_mockup") {
      const inMax = edgeList
        .filter((e) => e.to === n.id)
        .reduce((mx, e) => Math.max(mx, depth.get(e.from) || 0), 0);
      depth.set(n.id, Math.max(depth.get(n.id) || 0, inMax + 1));
    }
  });
  nodes.forEach((n) => {
    if (n.type === "post" || n.type === "novel_video") {
      const inMax = edgeList
        .filter((e) => e.to === n.id)
        .reduce((mx, e) => Math.max(mx, depth.get(e.from) || 0), genDepth);
      depth.set(n.id, Math.max(depth.get(n.id) || 0, inMax + 1));
    }
  });

  const cols = new Map();
  nodes.forEach((n) => {
    const c = depth.get(n.id) || 0;
    if (!cols.has(c)) cols.set(c, []);
    cols.get(c).push(n);
  });
  const sortedCols = Array.from(cols.keys()).sort((a, b) => a - b);
  let curX = 36;
  sortedCols.forEach((c) => {
    const colNodes = cols.get(c);
    let colMaxW = 300;
    let curY = colNodes.length === 1 && colNodes[0].type === "post" && c > 0 && (cols.get(c - 1)?.length || 0) > 1 ? 176 : 52;
    colNodes.forEach((n) => {
      const w = n.type === "parameters" ? 390
        : (n.type === "batch_runner" || n.type === "novel_director") ? 372
        : n.type === "novel_bible" ? 364
        : ["topics", "copy", "novel_source", "novel_book", "device_mockup", "custom_node"].includes(n.type) ? 360
        : n.type === "reference" ? 340
        : n.type === "persona" ? 320
        : 300;
      const h = ["parameters", "batch_runner", "novel_director", "device_mockup"].includes(n.type) ? 340
        : ["topics", "copy", "novel_source", "novel_bible", "custom_node"].includes(n.type) ? 300
        : 250;
      n.x = curX;
      n.y = curY;
      if (w > colMaxW) colMaxW = w;
      curY += h + 34;
    });
    curX += colMaxW + 88;
  });
}

// Convert legacy v1 canvas nodes (themes/styles/recipe/generate/export) into parameter-canvas v2 nodes cleanly
function normalizeGraphData(raw, catalog, recipes) {
  const nodes = Array.isArray(raw?.nodes) ? cloneData(raw.nodes) : [];
  const edges = dedupeGraphEdges(Array.isArray(raw?.edges) ? cloneData(raw.edges) : []);
  const hasPureLegacyV1 = nodes.length > 0
    && nodes.every((n) => ["themes", "styles", "recipe", "generate", "frame", "export"].includes(String(n?.type || "")));
  if (!hasPureLegacyV1) {
    const usedIds = new Set();
    const cleanNodes = [];
    const sourceNodes = nodes.length ? nodes : blankGraph(catalog).nodes;
    for (let idx = 0; idx < sourceNodes.length; idx++) {
      const n = sourceNodes[idx];
      if (!n || typeof n !== "object") continue;
      const { type, forcedParam } = normalizeCanvasNodeTypeAlias(n.type, n);
      if (!type) continue;
      let id = String(n.id || "").trim();
      if (!id || usedIds.has(id)) {
        const base = id || `${type}_${idx + 1}`;
        id = base;
        let seq = 2;
        while (usedIds.has(id)) id = `${base}_${seq++}`;
      }
      usedIds.add(id);
      const baseNode = { ...n, id, type };

      if (type === "persona" || type === "topics" || type === "batch_runner") {
        cleanNodes.push(normalizeXhsBatchNode(baseNode, catalog));
      } else if (type === "novel_book" || type === "novel_source" || type === "novel_bible" || type === "novel_director" || type === "novel_video") {
        cleanNodes.push(normalizeNovelPromoNode(baseNode, catalog));
      } else if (type === "parameters") {
        cleanNodes.push(normalizeParametersNode(baseNode, catalog));
      } else if (type === "parameter") {
        cleanNodes.push(normalizeParameterNode(baseNode, catalog, forcedParam));
      } else if (type === "combine") {
        cleanNodes.push({
          ...baseNode,
          mode: baseNode.mode === "zip" ? "zip" : "cartesian",
        });
      } else if (type === "reference") {
        cleanNodes.push({
          ...baseNode,
          title: baseNode.title || (baseNode.sourceMode === "generate" ? "第1步 · 角色定妆" : "参考图"),
          refMode: baseNode.refMode === "variants" ? "variants" : "bundle",
          sourceMode: baseNode.sourceMode === "generate" ? "generate" : "upload",
          portraitRatio: ["3:4", "1:1", "16:9"].includes(baseNode.portraitRatio) ? baseNode.portraitRatio : "16:9",
          portraitView: ["three_view", "four_view", "full_body", "headshot"].includes(baseNode.portraitView)
            ? baseNode.portraitView
            : (baseNode.portraitRatio === "1:1" ? "headshot" : (baseNode.portraitRatio === "3:4" ? "full_body" : "three_view")),
          portraitCount: Math.max(1, Math.min(6, Number(baseNode.portraitCount || 1) || 1)),
          genRunId: String(baseNode.genRunId || ""),
          genCandidates: Array.isArray(baseNode.genCandidates) ? baseNode.genCandidates.filter((c) => c && c.path) : [],
          defaultRole: baseNode.defaultRole || "",
          defaultNote: baseNode.defaultNote || "",
          refs: normalizeRefList(baseNode.refs, baseNode.defaultRole || "", baseNode.defaultNote || ""),
        });
      } else if (type === "output") {
        cleanNodes.push({
          ...baseNode,
          mode: baseNode.mode === "zip" ? "zip" : "cartesian",
          repeat: Math.max(1, Math.min(200, Number(baseNode.repeat ?? 1) || 1)),
          resolution: RESOLUTIONS.includes(baseNode.resolution) ? baseNode.resolution : "1k",
        });
      } else if (type === "copy") {
        const plat = COPY_PLATFORMS.some((p) => p.id === baseNode.platform) ? baseNode.platform : "xiaohongshu";
        const platObj = COPY_PLATFORMS.find((p) => p.id === plat);
        cleanNodes.push({
          ...baseNode,
          title: baseNode.title || platObj?.defaultTitle || "文案生成",
          platform: plat,
          tone: String(baseNode.tone || "干货种草"),
          requirement: String(baseNode.requirement || ""),
          modelRef: String(baseNode.modelRef || ""),
          skillIds: Array.isArray(baseNode.skillIds) ? baseNode.skillIds.filter(Boolean) : [],
          result: baseNode.result && typeof baseNode.result === "object" ? baseNode.result : null,
        });
      } else if (type === "device_mockup") {
        cleanNodes.push({
          ...baseNode,
          title: baseNode.title || "多设备样机与打包",
          packPreset: String(baseNode.packPreset || "classic"),
          aspect: ["4:3", "3:4", "16:9"].includes(baseNode.aspect) ? baseNode.aspect : "4:3",
          backdrop: ["auto", "light", "dark"].includes(baseNode.backdrop) ? baseNode.backdrop : "auto",
          resolutionTier: RESOLUTIONS.includes(baseNode.resolutionTier) ? baseNode.resolutionTier : "2k",
          mockupPath: String(baseNode.mockupPath || ""),
          aiDeskPath: String(baseNode.aiDeskPath || ""),
          displayMode: baseNode.displayMode === "ai_desk" ? "ai_desk" : "mockup",
        });
      } else if (type === "custom_node") {
        const specDef = createDefaultCustomNodeSpec(baseNode);
        cleanNodes.push({
          ...specDef,
          ...baseNode,
          id: baseNode.id,
          type: "custom_node",
          title: String(baseNode.title || specDef.title || "AI 自定义节点"),
          icon: String(baseNode.icon || specDef.icon || "✨"),
          description: String(baseNode.description || specDef.description || ""),
          runtime: baseNode.runtime === "template" ? "template" : "ai_text",
          outputKind: ["parameters", "copy", "report"].includes(baseNode.outputKind) ? baseNode.outputKind : "parameters",
          fields: Array.isArray(baseNode.fields) ? baseNode.fields : specDef.fields,
          promptTemplate: String(baseNode.promptTemplate || specDef.promptTemplate || ""),
          lastOutput: baseNode.lastOutput && typeof baseNode.lastOutput === "object" ? baseNode.lastOutput : null,
        });
      } else if (type === "post") {
        cleanNodes.push({
          ...baseNode,
          title: baseNode.title || "小红书笔记",
          platform: COPY_PLATFORMS.some((p) => p.id === baseNode.platform) ? baseNode.platform : "xiaohongshu",
          postId: String(baseNode.postId || ""),
          postSig: String(baseNode.postSig || ""),
          textConflict: Boolean(baseNode.textConflict),
          preview: baseNode.preview && typeof baseNode.preview === "object" ? baseNode.preview : null,
        });
      }
    }
    if (!cleanNodes.length) {
      return blankGraph(catalog);
    }
    const cleanEdges = repairNormalizedV2Graph(cleanNodes, nodes.length ? edges : blankGraph(catalog).edges);
    return {
      format: 2,
      nodes: cleanNodes,
      edges: cleanEdges,
    };
  }

  const migratedNodes = [];
  const idMap = new Map();
  for (const n of nodes) {
    if (n.type === "frame" || n.type === "export") continue;
    if (n.type === "themes") {
      migratedNodes.push({ id: n.id, type: "parameter", parameter: "prompt", values: n.data?.items?.length ? n.data.items : [""], x: n.x ?? 40, y: n.y ?? 40 });
    } else if (n.type === "styles") {
      migratedNodes.push({ id: n.id, type: "parameter", parameter: "style1", values: n.data?.items?.length ? n.data.items : [randomFreeStyleCode(catalog?.styles)], x: n.x ?? 40, y: n.y ?? 260 });
    } else if (n.type === "recipe") {
      const rec = n.data?.recipeId ? recipes.find((r) => r.id === n.data.recipeId) : null;
      migratedNodes.push({
        id: n.id,
        type: "parameters",
        mode: "cartesian",
        x: n.x ?? 40,
        y: n.y ?? 360,
        fieldOrder: ["style1", "layout", "ratio"],
        fields: {
          style1: [rec?.styleIds?.[0] || n.data?.style || randomFreeStyleCode(catalog?.styles)],
          layout: [rec?.layoutId || n.data?.layout || ""],
          ratio: [rec?.ratio || n.data?.ratio || "3:4"],
        },
      });
    } else if (n.type === "generate") {
      migratedNodes.push({
        id: n.id,
        type: "output",
        mode: "cartesian",
        repeat: 1,
        resolution: "1k",
        x: n.x ?? 440,
        y: n.y ?? 160,
        runId: n.data?.runId || "",
      });
    }
    idMap.set(n.id, n.id);
  }
  const migratedEdges = edges.filter((e) => idMap.has(e.from) && idMap.has(e.to));
  return {
    format: 2,
    nodes: migratedNodes.length ? migratedNodes : blankGraph(catalog).nodes,
    edges: migratedEdges,
  };
}

// Templates / AI-built graphs that pair images with copy get a post node so the
// result lands in Works → 笔记 without manual wiring (#165).
function ensurePostNode(graph) {
  const nodes = graph.nodes || [];
  const edges = graph.edges || [];
  if (nodes.some((n) => n.type === "post")) return graph;
  const outs = nodes.filter((n) => n.type === "output");
  const copyNode = nodes.find((n) => n.type === "copy");
  if (!outs.length || !copyNode) return graph;
  const all = [...outs, copyNode];
  const id = uid("post");
  nodes.push({
    id,
    type: "post",
    title: copyNode.platform && copyNode.platform !== "xiaohongshu" ? "图文笔记" : "小红书笔记",
    platform: copyNode.platform || "xiaohongshu",
    postId: "",
    postSig: "",
    textConflict: false,
    preview: null,
    x: Math.round(Math.max(...all.map((n) => (n.x || 0) + (n.type === "copy" ? 380 : 340))) + 60),
    y: Math.round(Math.min(...all.map((n) => n.y || 0)) + 120),
  });
  outs.forEach((o) => edges.push({ id: uid("edge"), from: o.id, to: id }));
  edges.push({ id: uid("edge"), from: copyNode.id, to: id });
  graph.nodes = nodes;
  graph.edges = edges;
  return graph;
}

// In-memory canvas state for the current app session (#254):
// - Fresh app launch starts on a blank new canvas (never auto-loading old saved docs).
// - Switching tabs within the same running app preserves the active canvas
//   (including newly created blank canvases, unsaved edits, or an opened saved doc).
let sessionCanvasState = null;

export function _resetCanvasSessionForTest() {
  sessionCanvasState = null;
}

export async function renderCanvas(host, ctx, params = {}) {
  host = studioMount(host);

  const CANVAS_BOOT_SPECS = [
    { key: "docs", path: "/api/docs/canvas", fallback: { items: [] } },
    { key: "tpl", path: "/api/docs/template", fallback: { items: [], builtin: [] } },
    { key: "models", path: "/api/models", fallback: { site: [], providers: [] } },
    { key: "recipes", path: "/api/mine/recipes", fallback: { items: [] } },
    { key: "styles", path: "/api/resources/styles", fallback: { items: [] } },
    { key: "layouts", path: "/api/resources/layouts", fallback: { items: [] } },
    { key: "colors", path: "/api/resources/colors", fallback: { items: [] } },
    { key: "tones", path: "/api/resources/tones", fallback: { items: [] } },
    { key: "works", path: "/api/works?mode=canvas&limit=12", fallback: { items: [] } },
    { key: "proj", path: "/api/canvas/projects", fallback: null },
  ];
  const cachedBoot = {};
  for (const spec of CANVAS_BOOT_SPECS) {
    cachedBoot[spec.key] = getCachedApi(spec.path);
  }
  const coreWarm = Boolean(
    cachedBoot.docs
    && cachedBoot.models
    && cachedBoot.styles
    && cachedBoot.layouts
    && cachedBoot.colors
    && cachedBoot.tones
  );
  const bootData = {};
  if (coreWarm) {
    for (const spec of CANVAS_BOOT_SPECS) {
      bootData[spec.key] = cachedBoot[spec.key] !== null ? cachedBoot[spec.key] : spec.fallback;
    }
  } else {
    const fetched = await Promise.all(
      CANVAS_BOOT_SPECS.map((spec) =>
        cachedBoot[spec.key] !== null
          ? Promise.resolve(cachedBoot[spec.key])
          : api("GET", spec.path).catch(() => spec.fallback)
      )
    );
    CANVAS_BOOT_SPECS.forEach((spec, idx) => {
      bootData[spec.key] = fetched[idx] !== null && fetched[idx] !== undefined ? fetched[idx] : spec.fallback;
    });
  }
  if (!host.isConnected) return;

  const docsRes = bootData.docs;
  const tplRes = bootData.tpl;
  const modRes = { ...(bootData.models || { site: [], providers: [] }) };
  const recRes = bootData.recipes;
  const stylesRes = bootData.styles;
  const layoutsRes = bootData.layouts;
  const colorsRes = bootData.colors;
  const tonesRes = bootData.tones;
  const worksRes = bootData.works;
  const projRes = bootData.proj;

  const projectState = {
    active: projRes?.active || {
      dir: String(docsRes?.projectDir || "").trim(),
      name: "默认项目",
      active: true,
      exists: true,
      isDefault: true,
      canvasCount: (docsRes.items || []).length,
    },
    defaultDir: String(projRes?.defaultDir || "").trim(),
    items: Array.isArray(projRes?.items) ? projRes.items : [],
    switcherOpen: false,
  };
  if (projRes?.fallbackFrom) {
    toast("原项目目录已不存在，已自动切换回默认项目");
  }

  const catalog = {
    styles: stylesRes.items || [],
    layouts: layoutsRes.items || [],
    colors: colorsRes.items || [],
    tones: tonesRes.items || [],
  };
  let docs = docsRes.items || [];
  const builtins = tplRes.builtin || [];
  const userTpls = tplRes.items || [];
  const recipes = recRes.items || [];

  const root = el("div", { class: "creation-page creation-canvas" });
  host.appendChild(root);

  const initialRuns = Array.isArray(worksRes.items) ? worksRes.items : [];
  const runsById = new Map();
  initialRuns.forEach((r) => { if (r?.id) runsById.set(r.id, r); });

  const requestedDocId = String(params.docId || "").trim();
  let state;
  let shouldFetchRequestedDoc = false;

  if (sessionCanvasState && (!requestedDocId || sessionCanvasState.docId === requestedDocId)) {
    state = sessionCanvasState;
    // Merge fresh run records fetched on re-entry into lookup map while keeping recentRuns scoped to THIS canvas (#392).
    if (!(state.runsById instanceof Map)) state.runsById = new Map();
    if (!(state.ownedRunIds instanceof Set)) state.ownedRunIds = new Set();
    initialRuns.forEach((r) => { if (r?.id) state.runsById.set(r.id, r); });
    // Reset transient drag/wiring flags on view remount.
    state.connectFrom = "";
    state.assistantBusy = false;
    state.architectBusy = false;
    state.materializing = false;
    if (!Array.isArray(state.architectMessages)) state.architectMessages = [];
    if (typeof state.onboardingActive !== "boolean") {
      state.onboardingActive = !state.docId && !(state.graph?.nodes?.length);
    }
    if (!Array.isArray(state.assistantRecommendedStyles)) state.assistantRecommendedStyles = [];
    if (typeof state.assistantRecBarDismissed !== "boolean") state.assistantRecBarDismissed = false;
    state.copyRunningIds = new Set();
    if (!(state.selectedOrdinals instanceof Set)) state.selectedOrdinals = new Set();
    if (!(state.activeFieldTabs instanceof Map)) state.activeFieldTabs = new Map();
    if (!state.modelRef) state.modelRef = readModelPref("canvas", "image") || modRes.defaultModel || "site:gpt-image-2.6";
    if (!state.assistantModelRef) state.assistantModelRef = readModelPref("canvas", "text") || modRes.sceneModels?.canvas || modRes.defaultTextModel || "";
    // If the saved doc was deleted outside Canvas, keep the user's in-memory graph as unsaved.
    if (state.docId && !docs.some((d) => d.id === state.docId)) {
      state.docId = "";
    }
    if (!state.lastSnapshot) {
      state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    }
    if (!(state.aiNamedDocIds instanceof Set)) {
      state.aiNamedDocIds = new Set();
    }
  } else {
    const freshGraph = requestedDocId ? blankGraph(catalog) : emptyOnboardingGraph();
    state = {
      docId: requestedDocId,
      workspaceKey: uid("wf"),
      projectDir: projectState.active && !projectState.active.isDefault ? String(projectState.active.dir || "").trim() : "",
      outputRelDir: "",
      outputDir: "",
      topicMeta: null,
      name: "未命名画布",
      nameManual: false,
      autoTitlePromptSig: "",
      aiNamedDocIds: new Set(),
      executed: Boolean(requestedDocId),
      onboardingActive: !requestedDocId,
      materializing: false,
      architectMessages: [],
      architectDraft: "",
      architectBusy: false,
      modelRef: readModelPref("canvas", "image") || modRes.defaultModel || "site:gpt-image-2.6",
      view: "free", // free | guided
      panX: 0,
      panY: 0,
      scale: 1,
      selectedId: "",
      selectedEdgeId: "",
      connectFrom: "",
      dirty: false,
      activePanel: "", // "" | "assistant" | "preview" | "batch"
      activeBatchId: "",
      assistantPrompt: "",
      assistantModelRef: readModelPref("canvas", "text") || modRes.sceneModels?.canvas || modRes.defaultTextModel || "",
      assistantBusy: false,
      assistantRecommendedStyles: [],
      assistantRecBarDismissed: false,
      copyRunningIds: new Set(),
      outputNodeId: "",
      selectedOrdinals: new Set(),
      activeFieldTabs: new Map(),
      expandedOutputNodeIds: new Set(),
      trialOutputRuns: new Map(),
      graph: freshGraph,
      ownedRunIds: new Set(),
      activeRun: null,
      recentRuns: [],
      runsById,
      undoStack: [],
      redoStack: [],
      lastSnapshot: JSON.stringify({ name: "未命名画布", graph: freshGraph }),
    };
    sessionCanvasState = state;
    shouldFetchRequestedDoc = Boolean(requestedDocId);
  }

  function isRunOwnedByCurrentCanvas(r) {
    if (!r?.id) return false;
    if (state.ownedRunIds instanceof Set && state.ownedRunIds.has(r.id)) return true;
    if ((state.graph?.nodes || []).some((n) => n.type === "output" && n.runId === r.id)) return true;
    const gid = String(r.groupId || "").trim();
    if (!gid) return false;
    if (state.docId && gid === state.docId) return true;
    if (state.workspaceKey && gid === state.workspaceKey) return true;
    return false;
  }

  function syncScopedCanvasRuns() {
    if (!(state.ownedRunIds instanceof Set)) state.ownedRunIds = new Set();
    for (const n of (state.graph?.nodes || [])) {
      if (n?.type === "output" && n.runId) state.ownedRunIds.add(n.runId);
    }
    const scoped = Array.from(state.runsById.values())
      .filter((r) => isRunOwnedByCurrentCanvas(r))
      .sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || "")));
    state.recentRuns = scoped.slice(0, 16);
    if (state.activeRun?.id && isRunOwnedByCurrentCanvas(state.activeRun) && state.runsById.has(state.activeRun.id)) {
      state.activeRun = state.runsById.get(state.activeRun.id);
    } else {
      state.activeRun = state.recentRuns[0] || null;
    }
  }

  function resetCanvasRuntimeScope() {
    state.workspaceKey = uid("wf");
    state.ownedRunIds = new Set();
    state.recentRuns = [];
    state.activeRun = null;
    state.activeBatchId = "";
    state.outputNodeId = "";
    state.selectedOrdinals = new Set();
    state.trialOutputRuns = new Map();
    if (state.activePanel === "batch" || state.activePanel === "preview") {
      state.activePanel = "";
    }
  }

  syncScopedCanvasRuns();

  function upsertRun(runObj) {
    if (!runObj?.id) return;
    state.runsById.set(runObj.id, runObj);
    if (!isRunOwnedByCurrentCanvas(runObj)) return;
    const idx = state.recentRuns.findIndex((r) => r.id === runObj.id);
    if (idx >= 0) state.recentRuns[idx] = runObj;
    else state.recentRuns.unshift(runObj);
    if (state.recentRuns.length > 16) state.recentRuns = state.recentRuns.slice(0, 16);
    if (!state.activeRun || state.activeRun.id === runObj.id) state.activeRun = runObj;
  }

  function loadDocObj(doc) {
    state.onboardingActive = false;
    state.materializing = false;
    state.docId = doc.id || "";
    state.workspaceKey = doc.id || uid("wf");
    state.name = doc.name || "未命名画布";
    state.nameManual = Boolean(doc.name && !isPlaceholderCanvasTitle(doc.name));
    state.autoTitlePromptSig = "";
    state.executed = Boolean(doc.id);
    const d = typeof doc.data === "string" ? JSON.parse(doc.data) : (doc.data || {});
    if (d.aiNamed && doc.id && state.aiNamedDocIds instanceof Set) {
      state.aiNamedDocIds.add(doc.id);
    }
    state.projectDir = typeof d.projectDir === "string" ? d.projectDir.trim() : "";
    state.outputRelDir = typeof d.outputRelDir === "string" ? d.outputRelDir.trim() : "";
    state.outputDir = "";
    state.topicMeta = (d.topicMeta && typeof d.topicMeta === "object") ? d.topicMeta : null;
    state.graph = normalizeGraphData(d, catalog, recipes);
    state.assistantRecommendedStyles = normalizeRecommendedStyles(d.recommendedStyles, catalog);
    state.assistantRecBarDismissed = false;
    if (typeof d.panX === "number") state.panX = d.panX;
    if (typeof d.panY === "number") state.panY = d.panY;
    if (typeof d.scale === "number") state.scale = d.scale;
    state.view = "free";
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
      autoSaveTimer = null;
    }
    state.selectedId = "";
    state.selectedEdgeId = "";
    state.connectFrom = "";
    state.dirty = false;
    state.undoStack = [];
    state.redoStack = [];
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });

    const batchNode = (state.graph.nodes || []).find((n) => (n.type === "batch_runner" || n.type === "novel_director") && n.batchId);
    state.activeBatchId = batchNode?.batchId || "";
    state.ownedRunIds = new Set((state.graph.nodes || []).filter((n) => n.type === "output" && n.runId).map((n) => n.runId));
    if (!batchNode && state.activePanel === "batch") state.activePanel = "";
    const loadedImgModel = (state.graph.nodes || [])
      .map((n) => (n.type === "output" || n.type === "batch_runner" || n.type === "novel_director") ? String(n.modelRef || "").trim() : "")
      .find(Boolean);
    const loadedTextModel = (state.graph.nodes || [])
      .map((n) => (n.type === "novel_source" || n.type === "copy" || n.type === "topics")
        ? String(n.modelRef || "").trim()
        : ((n.type === "novel_director" || n.type === "batch_runner") ? String(n.copyModelRef || "").trim() : ""))
      .find(Boolean);
    if (loadedImgModel) state.modelRef = loadedImgModel;
    if (loadedTextModel) state.assistantModelRef = loadedTextModel;
    syncScopedCanvasRuns();
    if (typeof syncBottomDockModels === "function") syncBottomDockModels();
  }

  function hydrateLoadedCanvasRuntime() {
    const batchNodes = (state.graph.nodes || []).filter((n) => (n.type === "batch_runner" || n.type === "novel_director") && n.batchId);
    batchNodes.forEach((n) => {
      if (xhsBatch && typeof xhsBatch.refreshBatchDetail === "function") {
        void xhsBatch.refreshBatchDetail(n.batchId, true).then((d) => {
          if (d) renderWorkspace();
        });
      }
    });
    const outRunIds = [...new Set((state.graph.nodes || []).filter((n) => n.type === "output" && n.runId).map((n) => n.runId))];
    outRunIds.slice(0, 6).forEach((rid) => {
      if (state.runsById.has(rid)) return;
      void api("GET", `/api/works/${encodeURIComponent(rid)}`).then((detail) => {
        if (detail?.run) {
          upsertRun(detail.run);
          renderWorkspace();
        }
      }).catch(() => {});
    });
    // Hydrate any persisted large-batch sheet jobs so restart resumes cleanly (#839)
    (state.graph.nodes || []).forEach((n) => {
      if (n.type === "parameters" && n.sheet?.activeJobId) {
        void hydrateCanvasSheetJob(n.sheet.activeJobId, n);
      }
    });
  }

  if (shouldFetchRequestedDoc && state.docId) {
    try {
      const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(state.docId)}`);
      if (!host.isConnected) return;
      if (got.doc) loadDocObj(got.doc);
      else state.docId = "";
    } catch {
      state.docId = "";
    }
  }

  let autoSaveTimer = null;
  function scheduleAutoSave() {
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
      autoSaveTimer = null;
    }
    if (!state.docId || !state.dirty || state.onboardingActive) return;
    autoSaveTimer = setTimeout(() => {
      autoSaveTimer = null;
      if (root.isConnected && state.docId && state.dirty && !state.onboardingActive) {
        void saveCanvas({ silent: true, auto: true });
      }
    }, 1600);
  }

  function recordEdit(reRender = false) {
    const snap = JSON.stringify({ name: state.name, graph: state.graph });
    const hasLargeSheet = (state.graph?.nodes || []).some((n) => (n?.sheet?.rows?.length || 0) > 50);
    const maxUndo = hasLargeSheet ? 10 : 40;
    if (snap !== state.lastSnapshot) {
      state.undoStack.push(state.lastSnapshot);
      while (state.undoStack.length > maxUndo) state.undoStack.shift();
      state.redoStack = [];
      state.lastSnapshot = snap;
      state.dirty = true;
    }
    updateStatusAndSummaries();
    scheduleAutoSave();
    if (reRender) renderWorkspace();
  }

  function undo() {
    if (!state.undoStack.length) return;
    state.redoStack.push(JSON.stringify({ name: state.name, graph: state.graph }));
    const prev = JSON.parse(state.undoStack.pop());
    state.name = prev.name;
    state.graph = prev.graph;
    state.lastSnapshot = JSON.stringify(prev);
    state.dirty = true;
    renderWorkspace();
  }

  function redo() {
    if (!state.redoStack.length) return;
    state.undoStack.push(JSON.stringify({ name: state.name, graph: state.graph }));
    const next = JSON.parse(state.redoStack.pop());
    state.name = next.name;
    state.graph = next.graph;
    state.lastSnapshot = JSON.stringify(next);
    state.dirty = true;
    renderWorkspace();
  }

  function buildParametersFieldSources(node) {
    if (node?.sheet?.enabled) {
      const expSheet = expandSheetRows(node);
      if (expSheet) return [expSheet];
    }
    const order = (node.fieldOrder || Object.keys(node.fields || {})).filter((f) => f !== "fileName" && hasOwn(node.fields || {}, f));
    const tRefs = Array.isArray(node.themeRefs) ? node.themeRefs : [];
    const hasAnyThemeRef = tRefs.some((g) => Array.isArray(g) && normalizeRefList(g).length > 0);
    const fNames = Array.isArray(node.fields?.fileName) ? node.fields.fileName : [];
    const fnPrefix = sanitizeClientFileName(node.fileNamePrefix || "");
    const hasAnyFileName = Boolean(fnPrefix) || fNames.some((s) => sanitizeClientFileName(s || "") !== "");
    const fieldSources = order.map((f) => {
      const rawField = node.fields[f];
      const rawVals = Array.isArray(rawField) ? rawField : coerceCanvasParamFieldArray(f, rawField, catalog);
      if (f === "prompt" && (hasAnyThemeRef || hasAnyFileName)) {
        return {
          field: "prompt",
          name: PARAM_LABELS.prompt || "主题",
          values: rawVals,
          combinedRows: rawVals.map((pVal, idx) => {
            const rowObj = { prompt: pVal };
            const pageRefs = normalizeRefList(Array.isArray(tRefs[idx]) ? tRefs[idx] : []);
            if (pageRefs.length) rowObj.refs = pageRefs;
            const explicitFN = sanitizeClientFileName(fNames[idx] || "");
            if (explicitFN) {
              rowObj.fileName = explicitFN;
            } else if (fnPrefix) {
              rowObj.fileName = rawVals.length > 1
                ? `${fnPrefix}_${String(idx + 1).padStart(2, "0")}`
                : fnPrefix;
            }
            return rowObj;
          }),
        };
      }
      return {
        field: f,
        name: PARAM_LABELS[f] || f,
        values: f === "refs"
          ? (rawVals.length ? rawVals.map((g) => normalizeRefList(Array.isArray(g) ? g : [g])) : [[]])
          : rawVals,
      };
    });
    if (hasOwn(node.fields || {}, "layout")) {
      fieldSources.push(
        { field: "comicNarration", name: "旁白", values: [node.comicNarration !== false] },
        { field: "comicBubble", name: "气泡文字", values: [node.comicBubble !== false] }
      );
    }
    return fieldSources;
  }

  // ==================== Graph Matching & Cartesian / Zip Engine ====================
  function upstreamSources(nodeId, visited = new Set()) {
    if (visited.has(nodeId)) return [];
    visited.add(nodeId);
    const inEdges = dedupeGraphEdges(state.graph.edges.filter((e) => e.to === nodeId));
    // Process global reference nodes before parameter nodes so shared characters are always 图1 and per-page characters follow as 图2+.
    const orderedEdges = [...inEdges].sort((a, b) => {
      const na = state.graph.nodes.find((n) => n.id === a.from);
      const nb = state.graph.nodes.find((n) => n.id === b.from);
      const wa = na?.type === "reference" ? 0 : 1;
      const wb = nb?.type === "reference" ? 0 : 1;
      return wa - wb;
    });
    const list = [];
    for (const edge of orderedEdges) {
      const src = state.graph.nodes.find((n) => n.id === edge.from);
      if (!src) continue;
      if (src.type === "reference") {
        const cleanRefs = normalizeRefList(src.refs, src.defaultRole || "", src.defaultNote || "");
        if (!cleanRefs.length) {
          list.push({
            field: "refs",
            name: src.title || "参考图",
            values: [[]],
            refMode: src.refMode || "bundle",
          });
        } else if (src.refMode === "variants") {
          list.push({
            field: "refs",
            name: src.title || "参考图",
            values: cleanRefs.map((r) => [r]),
            refMode: "variants",
          });
        } else {
          list.push({
            field: "refs",
            name: src.title || "参考图",
            values: [cleanRefs],
            refMode: "bundle",
          });
        }
      } else if (src.type === "parameter") {
        const vals = Array.isArray(src.values) ? src.values : (src.values = [initialCandidate(src.parameter, catalog)]);
        list.push({
          field: src.parameter,
          name: PARAM_LABELS[src.parameter] || src.parameter,
          values: src.parameter === "refs" ? vals.map((g) => normalizeRefList(Array.isArray(g) ? g : [g])) : vals,
          extraRowProps: src.parameter === "layout"
            ? { comicNarration: src.comicNarration !== false, comicBubble: src.comicBubble !== false }
            : null,
        });
      } else if (src.type === "parameters") {
        const fieldSources = buildParametersFieldSources(src);
        const isSheetSrc = Boolean(src.sheet?.enabled && fieldSources.length === 1 && fieldSources[0]?.isSheet);
        if (isSheetSrc) {
          list.push(fieldSources[0]);
        } else {
          const combined = expandSourceList(fieldSources, src.mode || "cartesian");
          list.push({
            combinedRows: combined.rows,
            count: combined.rows.length,
            name: "出图参数",
            error: combined.error || "",
            mode: src.mode || "cartesian",
            fieldCountSummary: fieldSources.filter((s) => (s.values || []).length > 1).map((s) => `${s.values.length} 个${s.name}`),
          });
        }
      } else if (src.type === "combine") {
        const up = upstreamSources(src.id, visited);
        const expanded = expandRowsFromSources(up, src.mode || "cartesian");
        list.push({
          combinedRows: expanded.rows,
          count: expanded.rows.length,
          name: "上游组合",
          error: expanded.error || "",
          mode: src.mode || "cartesian",
        });
      } else if (src.type === "custom_node") {
        const out = src.lastOutput;
        if (Array.isArray(out?.rows) && out.rows.length > 0) {
          const mappedRows = out.rows
            .map((r) => {
              if (!r || typeof r !== "object") return null;
              const rowObj = {
                prompt: String(r.prompt || r.topic || r.theme || "").trim(),
                text: String(r.text || "").trim(),
                fileName: sanitizeClientFileName(r.fileName || ""),
              };
              if (r.ratio) rowObj.ratio = String(r.ratio).trim();
              if (r.style1) rowObj.style1 = r.style1;
              if (r.layout) rowObj.layout = String(r.layout).trim();
              if (r.mode) rowObj.mode = String(r.mode).trim();
              return rowObj;
            })
            .filter((r) => r && (r.prompt || r.text));
          if (mappedRows.length) {
            list.push({
              combinedRows: mappedRows,
              count: mappedRows.length,
              name: src.title || "AI 自定义节点",
              error: "",
              mode: "zip",
            });
          }
        } else if (String(out?.text || "").trim()) {
          list.push({
            field: "prompt",
            name: src.title || "AI 自定义节点",
            values: [String(out.text).trim()],
          });
        }
      }
    }
    return list;
  }

  function expandSourceList(sources, mode = "cartesian") {
    const clean = sources.filter((s) => (
      Array.isArray(s.combinedRows)
        ? s.combinedRows.length > 0
        : (Array.isArray(s.values) ? s.values.length > 0 : (s.values != null && s.values !== ""))
    ));
    return { sources: clean, ...expandRowsFromSources(clean, mode) };
  }

  function expandRowsFromSources(sources, mode = "cartesian") {
    if (!sources.length) return { rows: [], error: "请连接上游参数或参考图节点，或添加候选值", count: 0 };
    const normalized = sources.map((s) => {
      if (Array.isArray(s.combinedRows)) return s.combinedRows;
      const arr = Array.isArray(s.values) ? s.values : (s.values != null && s.values !== "" ? [s.values] : []);
      return arr.map((val) => (s.extraRowProps ? { ...s.extraRowProps, [s.field]: val } : { [s.field]: val }));
    });
    const lengths = normalized.map((arr) => arr.length);
    const longest = Math.max(1, ...lengths);
    if (mode === "zip") {
      if (lengths.some((len) => len !== 1 && len !== longest)) {
        return { rows: [], error: "按顺序配对时，各多项参数的候选数需一致（仅 1 项的参数会复用）", count: 0 };
      }
      const rows = [];
      for (let i = 0; i < longest; i++) {
        let merged = {};
        normalized.forEach((arr) => {
          merged = mergeRowPieces(merged, arr[arr.length === 1 ? 0 : i]);
        });
        rows.push(merged);
      }
      return { rows, error: "", count: rows.length };
    }
    const maxLimit = sources.some((s) => s.isSheet) ? 2000 : 200;
    // cartesian (with multi-ref merging!)
    let rows = [{}];
    for (const arr of normalized) {
      const next = [];
      for (const base of rows) {
        for (const piece of arr) {
          next.push(mergeRowPieces(base, piece));
        }
      }
      rows = next;
      if (rows.length > maxLimit) {
        return { rows: rows.slice(0, maxLimit), error: `组合数已超 ${maxLimit} 张上限，请适当精简候选数量`, count: rows.length };
      }
    }
    return { rows, error: "", count: rows.length };
  }

  function rowToGenerateItem(row) {
    const fallbackStyle = state.fallbackStyle || (state.fallbackStyle = randomFreeStyleCode(catalog?.styles));
    const s1 = typeof row.style1 === "object" && row.style1 ? (row.style1.style1 || "") : (row.style1 || fallbackStyle);
    const rawS2 = typeof row.style1 === "object" && row.style1 ? (row.style1.style2 || "") : "";
    const s2 = rawS2 && rawS2 !== s1 ? rawS2 : "";
    const color = Array.isArray(row.colors) ? (row.colors[0] || "") : (row.colors || "");
    const tone = Array.isArray(row.tones) ? (row.tones[0] || "") : (row.tones || "");
    const mood = Array.isArray(row.moods) ? row.moods.join("，") : (row.moods || "");
    const ws = row.whitespace || "";
    const mode = isLogoLayout(row.layout, catalog?.layouts) ? "pure-image" : (row.mode || "graphic-text");
    const isComic = mode !== "pure-image" && isComicStoryboardLayout(row.layout, catalog?.layouts);
    const extraParts = [];
    if (ws) extraParts.push(`留白程度：${({ normal: "正常", moderate: "适中", high: "大量" })[ws] || ws}`);
    if (mode === "poster") extraParts.push("海报设计，文字参与构图，突出主标题与视觉层级。");
    const refSpecs = normalizeRefList(row.refs).map((r) => ({
      path: r.path,
      label: r.label || "",
      role: r.role || "",
      note: r.note || "",
      source: r.source || "upload",
      galleryId: r.galleryId || "",
      itemId: r.itemId || "",
      variant: r.variant || "",
      assetId: r.assetId || "",
    }));
    return {
      theme: String(row.prompt || "").trim() || (refSpecs.length ? "基于所附参考图的手绘创作" : "手绘视觉主题展示"),
      text: String(row.text || "").trim(),
      style: s1,
      style2: s2,
      layout: row.layout || "",
      comicNarration: isComic ? (row.comicNarration !== false) : false,
      comicBubble: isComic ? (row.comicBubble !== false) : false,
      color,
      tone,
      mood,
      ratio: row.ratio || "3:4",
      mode,
      suppressGraphicTextSuffix: mode === "pure-image",
      fileName: sanitizeClientFileName(row.fileName || ""),
      extra: extraParts.join("\n"),
      refs: refSpecs.map((r) => r.path),
      refSpecs,
    };
  }

  function expandCopyNode(copyNode) {
    if (!copyNode) return { items: [], error: "请添加「文案生成」节点", count: 0 };
    const sources = upstreamSources(copyNode.id);
    if (!sources.length) {
      return { items: [], error: "请将左侧参数或参考图节点的输出圆点连到这里", count: 0 };
    }
    const errSource = sources.find((s) => s.error);
    if (errSource) return { items: [], error: errSource.error, count: 0 };
    const mode = sources.length === 1 ? "cartesian" : (copyNode.mode || "cartesian");
    const expanded = expandRowsFromSources(sources, mode);
    if (expanded.error) return { items: [], error: expanded.error, count: 0 };
    const seen = new Set();
    const items = [];
    for (const row of expanded.rows) {
      const hasContent = String(row.prompt || "").trim() || String(row.text || "").trim() || (Array.isArray(row.refs) && row.refs.length > 0);
      if (!hasContent) continue;
      const it = rowToGenerateItem(row);
      const dedupeKey = `${it.theme}\n${it.text}`;
      if (seen.has(dedupeKey)) continue;
      seen.add(dedupeKey);
      items.push({
        theme: it.theme,
        text: it.text,
        style: it.style,
        layout: it.layout,
        ratio: it.ratio,
        refSpecs: (it.refSpecs || []).map((r) => ({ label: r.label || "", role: r.role || "", note: r.note || "" })),
      });
      if (items.length >= 24) break;
    }
    if (!items.length) {
      return { items: [], error: "请先在上游参数节点填写至少 1 条主题内容", count: 0 };
    }
    return { items, error: "", count: items.length };
  }

  function resolveOutputItemFileName(outNode, item, idx, totalCount) {
    const perSlot = Array.isArray(outNode?.itemFileNames) ? sanitizeClientFileName(outNode.itemFileNames[idx] || "") : "";
    if (perSlot) return perSlot;
    const upstreamFN = sanitizeClientFileName(item?.fileName || "");
    if (upstreamFN) return upstreamFN;
    const rawTpl = String(outNode?.fileNameTemplate || "").trim();
    if (!rawTpl) return "";
    const idxPad = String(idx + 1).padStart(totalCount >= 100 ? 3 : 2, "0");
    const titleSeg = sanitizeClientFileName(String(item?.theme || "").replace(/^主题[:：]\s*/, "").slice(0, 14));
    const layoutSeg = sanitizeClientFileName(String(item?.layout || ""));
    if (/\{(index|title|layout)\}/i.test(rawTpl)) {
      const rendered = rawTpl
        .replace(/\{index\}/gi, idxPad)
        .replace(/\{title\}/gi, titleSeg || `图${idxPad}`)
        .replace(/\{layout\}/gi, layoutSeg);
      return sanitizeClientFileName(rendered);
    }
    const basePrefix = sanitizeClientFileName(rawTpl);
    if (!basePrefix) return "";
    return totalCount > 1 ? `${basePrefix}_${idxPad}` : basePrefix;
  }

  function expandOutputNode(outNode) {
    if (!outNode) return { items: [], rows: [], error: "请添加「批量出图」节点", count: 0, formula: "" };
    const sources = upstreamSources(outNode.id);
    if (!sources.length) {
      return { items: [], rows: [], error: "请将左侧参数或参考图节点的输出圆点连到这里", count: 0, formula: "" };
    }
    const errSource = sources.find((s) => s.error);
    if (errSource) return { items: [], rows: [], error: errSource.error, count: 0, formula: "" };
    const mode = sources.length === 1 ? "cartesian" : (outNode.mode || "cartesian");
    const expanded = expandRowsFromSources(sources, mode);
    if (expanded.error) return { items: [], rows: [], error: expanded.error, count: expanded.count, formula: "" };
    const hasSheetSource = sources.some((s) => s.isSheet);
    const maxOutLimit = hasSheetSource ? 2000 : 200;
    const repeat = Math.max(1, Math.min(200, Number(outNode.repeat ?? 1)));
    const rows = [];
    for (const row of expanded.rows) {
      for (let r = 0; r < repeat; r++) rows.push(row);
    }
    if (rows.length > maxOutLimit) {
      return { items: [], rows: [], error: `总计 ${rows.length} 张，超过单批 ${maxOutLimit} 张上限`, count: rows.length, formula: "" };
    }
    let formula = "";
    if (sources.length === 1 && sources[0].combinedRows) {
      const s0 = sources[0];
      formula = s0.mode === "zip"
        ? `按顺序配对 ${s0.count} 组 × 每组 ${repeat} 张`
        : `${s0.fieldCountSummary?.length ? s0.fieldCountSummary.join(" × ") : `${s0.count} 组`} × 每组 ${repeat} 张`;
    } else {
      const terms = sources.map((s) => (s.combinedRows ? `${s.count} 组` : `${(s.values || []).length} 个${s.name}`));
      formula = `${terms.join(" × ")} × 每组 ${repeat} 张`;
    }
    const items = rows.map(rowToGenerateItem).map((it, idx, arr) => ({
      ...it,
      fileName: resolveOutputItemFileName(outNode, it, idx, arr.length),
    }));
    return { items, rows, error: "", count: items.length, formula };
  }

  function simpleFlow() {
    const out = state.graph.nodes.find((n) => n.type === "output");
    const group = state.graph.nodes.find((n) => n.type === "parameters");
    if (!out || !group) return null;
    if (!state.graph.edges.some((e) => e.from === group.id && e.to === out.id)) return null;
    const refs = state.graph.nodes.filter((n) => n.type === "reference" && state.graph.edges.some((e) => e.from === n.id && e.to === out.id));
    return { group, refs, output: out };
  }
  function canGuide() {
    return Boolean(simpleFlow());
  }

  function formatValueSummary(fieldName, val) {
    if (fieldName === "refs") {
      const list = normalizeRefList(val);
      if (!list.length) return { text: "", img: "", local: false };
      const label = list.map((r, i) => `图${i + 1}${r.role ? `(${r.role})` : ""}`).join("+");
      return { text: label, img: list[0].path, local: true };
    }
    if (fieldName === "style1") {
      if (typeof val === "object" && val) {
        const n1 = resourceName(catalog.styles.find((s) => s.number === val.style1)) || val.style1;
        const effS2 = val.style2 && val.style2 !== val.style1 ? val.style2 : "";
        const n2 = effS2 ? resourceName(catalog.styles.find((s) => s.number === effS2)) || effS2 : "";
        return { text: n2 ? `${val.style1} + ${effS2}` : `${val.style1} ${n1}`, img: catalog.styles.find((s) => s.number === val.style1)?.image || "" };
      }
      const st = catalog.styles.find((s) => s.number === val);
      return { text: val ? `${val} ${st ? resourceName(st) : ""}`.trim() : "", img: st?.image || "" };
    }
    if (fieldName === "layout") {
      const l = catalog.layouts.find((x) => resourceId(x) === val);
      return { text: val ? `${val} ${l ? resourceName(l) : ""}`.trim() : "", img: l?.image || "" };
    }
    if (fieldName === "colors") {
      const list = Array.isArray(val) ? val : [val].filter(Boolean);
      const c = catalog.colors.find((x) => resourceId(x) === list[0]);
      return { text: list.join(" / "), img: c?.image || "" };
    }
    if (fieldName === "tones") {
      const list = Array.isArray(val) ? val : [val].filter(Boolean);
      const t = catalog.tones.find((x) => resourceId(x) === list[0]);
      return { text: list.join(" / "), img: t?.image || "" };
    }
    if (fieldName === "mode") {
      return { text: ({ "pure-image": "纯图", "graphic-text": "图文", poster: "海报" })[val] || val, img: "" };
    }
    if (fieldName === "whitespace") {
      return { text: ({ "": "不限", normal: "正常留白", moderate: "适中留白", high: "大量留白" })[val] || val, img: "" };
    }
    if (Array.isArray(val)) return { text: val.join("、"), img: "" };
    return { text: String(val || ""), img: "" };
  }

  // ==================== Header & Toolbar (#459) ====================
  const titleIn = el("input", {
    type: "text",
    class: "pc-title-input",
    value: state.name || "参数组合画布",
    "aria-label": "当前画布名称",
    title: "点击直接修改画布名称",
  });
  titleIn.addEventListener("input", () => {
    const trimmed = titleIn.value.trim();
    state.name = trimmed || "未命名画布";
    state.nameManual = Boolean(trimmed && !isPlaceholderCanvasTitle(trimmed));
    recordEdit(false);
  });
  titleIn.addEventListener("change", () => {
    if (state.docId) {
      void saveCanvas({ silent: true });
    }
  });
  titleIn.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      titleIn.blur();
    }
  });

  const saveDot = el("span", {
    class: "pc-save-dot",
    role: "status",
    title: "新画布",
    "aria-label": "新画布",
  });

  function activeProjectName() {
    const act = projectState.active;
    if (!act || act.isDefault) return "默认项目";
    return String(act.name || "").trim() || "默认项目";
  }

  function activeProjectDirPath() {
    return String(projectState.active?.dir || "").trim();
  }

  function applyProjectsPayload(payload) {
    if (!payload || typeof payload !== "object") return;
    if (payload.active) projectState.active = payload.active;
    if (typeof payload.defaultDir === "string") projectState.defaultDir = payload.defaultDir;
    if (Array.isArray(payload.items)) projectState.items = payload.items;
  }

  function shortenPathHint(rawPath) {
    const s = String(rawPath || "").trim();
    if (!s) return "";
    const norm = s.replace(/\\/g, "/");
    const parts = norm.split("/").filter(Boolean);
    if (parts.length <= 2) return s;
    return `…/${parts.slice(-2).join("/")}`;
  }

  const recentLabel = el("span", { class: "pc-history-label" }, activeProjectName());
  const recentCountBadge = el("span", { class: "pc-doc-count" }, docs.length ? String(docs.length) : "");
  recentCountBadge.hidden = !docs.length;
  const recentBtn = el("button", {
    type: "button",
    class: "pc-ghost-btn pc-history-btn",
    title: activeProjectDirPath() ? `当前项目：${activeProjectDirPath()}` : "切换项目与画布",
    "aria-label": "切换项目与画布",
    "aria-expanded": "false",
    onClick: async (e) => {
      e.stopPropagation();
      const open = !recentWrap.classList.contains("is-open");
      closeAllPopovers(open ? recentWrap : null);
      recentWrap.classList.toggle("is-open", open);
      recentBtn.setAttribute("aria-expanded", String(open));
      if (!open) {
        projectState.switcherOpen = false;
        return;
      }
      renderRecentMenu();
      // Refresh project & scoped canvas list quietly so newly auto-saved or external canvases stay current.
      try {
        const [freshProj, freshDocs] = await Promise.all([
          api("GET", "/api/canvas/projects").catch(() => null),
          api("GET", "/api/docs/canvas").catch(() => null),
        ]);
        if (freshProj) applyProjectsPayload(freshProj);
        if (Array.isArray(freshDocs?.items)) docs = freshDocs.items;
        syncRecentBtnLabel();
        if (recentWrap.classList.contains("is-open")) renderRecentMenu();
      } catch {}
    },
  }, pcIcon("folder", 14), recentLabel, recentCountBadge, pcIcon("chevronDown", 12));

  function syncRecentBtnLabel() {
    const name = activeProjectName();
    recentLabel.textContent = name;
    const dir = activeProjectDirPath();
    recentBtn.title = dir ? `当前项目：${name}\n${dir}` : `当前项目：${name}`;
    recentCountBadge.textContent = docs.length ? String(docs.length) : "";
    recentCountBadge.hidden = !docs.length;
    if (projectState.active) projectState.active.canvasCount = docs.length;
    const activeItem = projectState.items.find((p) => p.active);
    if (activeItem) activeItem.canvasCount = docs.length;
  }

  let aiNamingBusy = false;
  const titleAiNameBtn = el("button", {
    type: "button",
    class: "pc-title-ai-btn",
    title: "让 AI 根据当前画布内容自动起名",
    "aria-label": "AI 自动起名",
    onClick: async (e) => {
      e.stopPropagation();
      if (aiNamingBusy) return;
      aiNamingBusy = true;
      titleAiNameBtn.disabled = true;
      titleAiNameBtn.classList.add("is-busy");
      try {
        const res = await requestCanvasAIShortTitle({ force: true, showToast: true });
        if (res?.title && state.docId) {
          await saveCanvas({ silent: true, auto: true });
        }
      } finally {
        aiNamingBusy = false;
        titleAiNameBtn.disabled = false;
        titleAiNameBtn.classList.remove("is-busy");
      }
    },
  }, pcIcon("sparkles", 14));

  let titleSavingBusy = false;
  const titleSaveBtn = el("button", {
    type: "button",
    class: "pc-title-save-btn",
    title: `保存当前画布（${SAVE_SHORTCUT_HINT}）`,
    "aria-label": "保存画布",
    onClick: async (e) => {
      e.stopPropagation();
      if (titleSavingBusy) return;
      titleSavingBusy = true;
      titleSaveBtn.disabled = true;
      titleSaveBtn.classList.add("is-busy");
      try {
        const trimmed = titleIn.value.trim();
        if (trimmed && trimmed !== state.name) {
          state.name = trimmed;
          state.nameManual = !isPlaceholderCanvasTitle(trimmed);
        }
        await saveCanvas({ silent: false });
      } finally {
        titleSavingBusy = false;
        titleSaveBtn.disabled = false;
        titleSaveBtn.classList.remove("is-busy");
      }
    },
  }, pcIcon("save", 14));

  const titleDelBtn = el("button", {
    type: "button",
    class: "pc-title-del-btn",
    hidden: true,
    title: "删除当前已保存画布",
    "aria-label": "删除当前画布",
    onClick: (e) => {
      e.stopPropagation();
      if (!state.docId) return;
      const curDoc = docs.find((d) => d.id === state.docId) || { id: state.docId, name: state.name || state.docId };
      confirmDeleteSavedCanvas(curDoc);
    },
  }, pcIcon("trash", 13));

  let recentSearchQuery = "";
  const recentList = el("div", { class: "pc-recent-list", role: "menu" });
  const recentWrap = el("div", { class: "pc-open-canvases" }, recentBtn, recentList);
  const titleWrap = el("div", { class: "pc-title-wrap" }, titleIn, titleAiNameBtn, titleSaveBtn, saveDot, titleDelBtn);

  function formatDocTime(raw) {
    const s = String(raw || "").trim();
    if (!s) return "本地保存";
    const dt = new Date(s);
    if (!Number.isNaN(dt.getTime())) {
      const mm = String(dt.getMonth() + 1).padStart(2, "0");
      const dd = String(dt.getDate()).padStart(2, "0");
      const hh = String(dt.getHours()).padStart(2, "0");
      const mi = String(dt.getMinutes()).padStart(2, "0");
      return `${mm}-${dd} ${hh}:${mi}`;
    }
    return s.slice(0, 16).replace("T", " ");
  }

  function confirmDeleteSavedCanvas(docItem) {
    const name = docItem.name || docItem.id;
    let deleting = false;
    showModal(
      "删除已保存画布",
      el("div", { class: "col", style: { gap: "8px" } },
        el("div", null, `确定要删除画布「${name}」吗？`),
        el("div", { class: "muted", style: { fontSize: "12px" } },
          "仅删除该画布配置记录，不会删除已生成到本地磁盘的作品图片或角色设定集。"
        )
      ),
      [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-danger",
          onClick: async () => {
            if (deleting) return;
            deleting = true;
            try {
              await api("DELETE", `/api/docs/canvas/${encodeURIComponent(docItem.id)}`);
              docs = docs.filter((x) => x.id !== docItem.id);
              const deletedCurrent = state.docId === docItem.id;
              closeModal();
              if (deletedCurrent) {
                newCanvas();
              }
              syncRecentBtnLabel();
              renderRecentMenu();
              pulseAnchor(null, "muted");
            } catch (err) {
              toast(err?.message || "删除画布失败");
            } finally {
              deleting = false;
            }
          },
        }, "确认删除"),
      ]
    );
  }

  function openRenameSavedCanvasModal(docItem) {
    const oldName = docItem.name || docItem.id;
    const nameInput = el("input", { class: "input", value: oldName, placeholder: "输入新的画布名称", style: { flex: "1" } });
    let busy = false;
    const aiBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "根据该画布内实际内容让 AI 自动起名",
      onClick: async () => {
        if (busy) return;
        busy = true;
        aiBtn.disabled = true;
        aiBtn.textContent = "✨ 起名中…";
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(docItem.id)}`);
          const dObj = typeof got?.doc?.data === "string" ? JSON.parse(got.doc.data) : (got?.doc?.data || {});
          const payload = extractAutoTitlePayloadFromGraph(dObj.nodes || [], oldName, docItem.id);
          const res = await api("POST", "/api/canvas/auto-title", payload);
          if (res?.source === "ai" && res?.title) {
            nameInput.value = res.title;
            nameInput.focus();
            nameInput.select();
          } else {
            toast("AI 暂不可用，已保留原名称");
          }
        } catch (err) {
          toast(err?.message || "AI 起名失败");
        } finally {
          busy = false;
          aiBtn.disabled = false;
          aiBtn.textContent = "✨ AI 起名";
        }
      },
    }, "✨ AI 起名");

    showModal(
      "重命名画布",
      el("div", { class: "col", style: { gap: "8px", minWidth: "min(400px, 84vw)" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, nameInput, aiBtn)
      ),
      [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: async () => {
            const nextName = nameInput.value.trim();
            if (!nextName) {
              toast("画布名称不能为空");
              return;
            }
            try {
              const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(docItem.id)}`);
              const rawData = typeof got?.doc?.data === "string" ? JSON.parse(got.doc.data) : (got?.doc?.data || {});
              await api("PUT", `/api/docs/canvas/${encodeURIComponent(docItem.id)}`, {
                name: nextName,
                data: rawData,
              });
              docItem.name = nextName;
              if (state.docId === docItem.id) {
                state.name = nextName;
                state.nameManual = true;
                if (document.activeElement !== titleIn) titleIn.value = nextName;
                updateStatusAndSummaries();
              }
              closeModal();
              renderRecentMenu();
              pulseAnchor();
            } catch (err) {
              toast(err?.message || "重命名失败");
            }
          },
        }, "保存新名字"),
      ]
    );
    nameInput.focus();
    nameInput.select();
  }

  let batchRenamingLegacy = false;
  async function renameLegacyDuplicateCanvases() {
    if (batchRenamingLegacy) return;
    const targets = docs.filter((d) => isPlaceholderCanvasTitle(d.name || ""));
    if (!targets.length) return;
    batchRenamingLegacy = true;
    renderRecentMenu();
    let renamed = 0;
    const usedNames = docs.filter((d) => !isPlaceholderCanvasTitle(d.name || "")).map((d) => d.name).filter(Boolean);
    try {
      for (const d of targets) {
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(d.id)}`);
          const dObj = typeof got?.doc?.data === "string" ? JSON.parse(got.doc.data) : (got?.doc?.data || {});
          const payload = extractAutoTitlePayloadFromGraph(dObj.nodes || [], d.name || "", d.id, usedNames);
          const res = await api("POST", "/api/canvas/auto-title", payload);
          if (res?.source === "ai" && res?.title && res.title !== d.name) {
            dObj.aiNamed = true;
            await api("PUT", `/api/docs/canvas/${encodeURIComponent(d.id)}`, {
              name: res.title,
              data: dObj,
            });
            d.name = res.title;
            usedNames.push(res.title);
            if (state.docId === d.id) {
              state.name = res.title;
              if (document.activeElement !== titleIn) titleIn.value = res.title;
              updateStatusAndSummaries();
            }
            renamed++;
            renderRecentMenu();
          }
        } catch {}
      }
      toast(renamed > 0 ? `已由 AI 为 ${renamed} 个旧画布按内容重新命名` : "AI 暂不可用，旧画布已保持原名称");
    } finally {
      batchRenamingLegacy = false;
      renderRecentMenu();
    }
  }

  let switchingProject = false;
  async function switchCanvasProject(targetDir, { silentToast = false } = {}) {
    if (switchingProject) return false;
    switchingProject = true;
    try {
      // Auto-save dirty work to the previous project before switching so nothing is lost or misplaced (#465).
      const hasContentToSave = Boolean(state.docId) || (!state.onboardingActive && (state.graph?.nodes?.length || 0) > 0);
      if (state.dirty && hasContentToSave) {
        await saveCanvas({ silent: true, auto: true });
      }
      const res = await api("POST", "/api/canvas/projects/select", { dir: String(targetDir || "").trim() });
      if (res?.projects) applyProjectsPayload(res.projects);
      docs = Array.isArray(res?.items) ? res.items : [];
      recentSearchQuery = "";
      projectState.switcherOpen = false;
      syncRecentBtnLabel();

      if (docs.length > 0) {
        const firstDoc = docs[0];
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(firstDoc.id)}`);
          if (got?.doc) {
            loadDocObj(got.doc);
            renderWorkspace();
            hydrateLoadedCanvasRuntime();
            setTimeout(fitView, 20);
          } else {
            newCanvas();
          }
        } catch {
          newCanvas();
        }
      } else {
        newCanvas();
      }

      if (recentWrap.classList.contains("is-open")) renderRecentMenu();
      if (!silentToast) {
        pulseAnchor();
      }
      return true;
    } catch (err) {
      toast(err?.message || "切换项目目录失败");
      return false;
    } finally {
      switchingProject = false;
    }
  }

  let pickingProjectDir = false;
  async function pickCanvasProjectDirectory() {
    if (pickingProjectDir || switchingProject) return;
    pickingProjectDir = true;
    try {
      const picked = await api("POST", "/api/host/pick-directory", {});
      const chosen = String(picked?.path || "").trim();
      if (!chosen) return;
      await switchCanvasProject(chosen);
    } catch (err) {
      toast(err?.message || "选择项目目录失败");
    } finally {
      pickingProjectDir = false;
    }
  }

  async function removeRecentCanvasProject(projItem) {
    if (!projItem?.dir || projItem.isDefault || switchingProject) return;
    const wasActive = Boolean(projItem.active);
    try {
      const res = await api("DELETE", `/api/canvas/projects?dir=${encodeURIComponent(projItem.dir)}`);
      if (res?.projects) applyProjectsPayload(res.projects);
      if (Array.isArray(res?.items)) docs = res.items;
      syncRecentBtnLabel();
      if (wasActive) {
        projectState.switcherOpen = false;
        if (docs.length > 0) {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(docs[0].id)}`).catch(() => null);
          if (got?.doc) {
            loadDocObj(got.doc);
            renderWorkspace();
            hydrateLoadedCanvasRuntime();
            setTimeout(fitView, 20);
          } else {
            newCanvas();
          }
        } else {
          newCanvas();
        }
      }
      if (recentWrap.classList.contains("is-open")) renderRecentMenu();
      pulseAnchor(null, "muted");
    } catch (err) {
      toast(err?.message || "移出项目目录失败");
    }
  }

  function renderRecentMenu() {
    clear(recentList);
    const legacyCnt = docs.filter((d) => isPlaceholderCanvasTitle(d.name || "")).length;
    const curProjName = activeProjectName();
    const curProjDir = activeProjectDirPath();
    const openDirTip = curProjDir
      ? `打开项目目录：${curProjDir}`
      : "打开当前画布项目目录";
    const pickDirTip = curProjDir
      ? `当前项目目录：${curProjDir}（点击选择其他目录作为画布项目）`
      : "选择项目目录，用于存放并管理该项目的画布子目录";

    // Top project bar: inline project switcher + pick new project directory button (#465).
    const projToggleBtn = el("button", {
      type: "button",
      class: "pc-recent-proj-toggle" + (projectState.switcherOpen ? " is-open" : ""),
      title: curProjDir ? `${curProjName}\n${curProjDir}\n点击展开或切换最近项目` : `${curProjName}（点击切换最近项目）`,
      "aria-expanded": String(Boolean(projectState.switcherOpen)),
      onClick: (ev) => {
        ev.stopPropagation();
        projectState.switcherOpen = !projectState.switcherOpen;
        renderRecentMenu();
      },
    },
      pcIcon("folder", 14),
      el("span", { class: "pc-recent-proj-name" }, curProjName),
      pcIcon("chevronDown", 12)
    );

    const pickDirBtn = el("button", {
      type: "button",
      class: "pc-recent-dir-btn",
      role: "menuitem",
      title: pickDirTip,
      onClick: (ev) => {
        ev.stopPropagation();
        void pickCanvasProjectDirectory();
      },
    }, "选择项目目录");

    recentList.appendChild(el("div", { class: "pc-recent-proj-bar" }, projToggleBtn, pickDirBtn));

    // Inline collapsible recent projects list (no nested floating popovers).
    if (projectState.switcherOpen) {
      const projItems = projectState.items.length
        ? projectState.items
        : [projectState.active].filter(Boolean);
      const projListEl = el("div", { class: "pc-recent-proj-list", role: "group", "aria-label": "最近项目目录" });
      projItems.forEach((p) => {
        const isAct = Boolean(p.active);
        const isMissing = !p.isDefault && !p.exists;
        const subHint = isMissing ? "路径已失效" : shortenPathHint(p.dir);
        const itemBtn = el("button", {
          type: "button",
          class: "pc-recent-proj-item" + (isAct ? " is-active" : "") + (isMissing ? " is-missing" : ""),
          disabled: isMissing && !isAct,
          title: p.dir || p.name,
          onClick: (ev) => {
            ev.stopPropagation();
            if (isAct) {
              projectState.switcherOpen = false;
              renderRecentMenu();
              return;
            }
            void switchCanvasProject(p.isDefault ? "" : p.dir);
          },
        },
          el("span", { class: "pc-recent-proj-check" }, isAct ? pcIcon("check", 12) : ""),
          el("span", { class: "pc-recent-proj-meta" },
            el("span", { class: "pc-recent-proj-title-row" },
              el("span", { class: "pc-recent-proj-item-name" }, p.name || p.dir),
              typeof p.canvasCount === "number" && !isMissing
                ? el("span", { class: "pc-recent-proj-cnt" }, String(p.canvasCount))
                : null
            ),
            subHint ? el("span", { class: "pc-recent-proj-path" + (isMissing ? " is-missing" : "") }, subHint) : null
          )
        );
        const rmBtn = !p.isDefault
          ? el("button", {
              type: "button",
              class: "pc-recent-proj-del",
              title: `从最近项目移出「${p.name || p.dir}」（不删除本地文件）`,
              "aria-label": `移出项目 ${p.name || p.dir}`,
              onClick: (ev) => {
                ev.stopPropagation();
                void removeRecentCanvasProject(p);
              },
            }, pcIcon("close", 12))
          : null;
        projListEl.appendChild(el("div", { class: "pc-recent-proj-row" + (isAct ? " is-active" : "") }, itemBtn, rmBtn));
      });
      recentList.appendChild(projListEl);
    }

    // Scoped canvas header: count immediately followed by icon-only folder reveal (#461, #465).
    recentList.appendChild(el("div", { class: "pc-recent-head" },
      el("div", { class: "pc-recent-head-left" },
        el("span", { class: "muted", style: { fontSize: "11px" } }, `项目画布 (${docs.length})`),
        el("button", {
          type: "button",
          class: "pc-recent-open-ico",
          role: "menuitem",
          title: openDirTip,
          "aria-label": "打开当前项目文件夹",
          onClick: (ev) => {
            ev.stopPropagation();
            closeAllPopovers();
            revealWorkPath({ scope: "canvas", create: true });
          },
        }, pcIcon("folderOpen", 14))
      ),
      legacyCnt > 0
        ? el("div", { class: "pc-recent-head-right" },
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "10.5px" },
              disabled: batchRenamingLegacy,
              title: "按画布内的实际小说/选题内容，由 AI 为历史重名模板画布自动起区分度高的短名",
              onClick: (ev) => {
                ev.stopPropagation();
                void renameLegacyDuplicateCanvases();
              },
            }, batchRenamingLegacy ? "✨ 整理中…" : `✨ AI 命名 (${legacyCnt})`)
          )
        : null
    ));
    if (!docs.length) {
      recentList.appendChild(el("div", { class: "pc-recent-empty" },
        el("span", { class: "pc-recent-empty-title" }, "当前项目暂无画布"),
        el("span", { class: "muted", style: { fontSize: "11px" } }, "点击顶栏「新建」即可在此项目下创建画布")
      ));
      return;
    }

    const rowsHost = el("div", { class: "pc-recent-rows" });
    const paintRows = () => {
      clear(rowsHost);
      const q = recentSearchQuery.trim().toLowerCase();
      const filtered = q
        ? docs.filter((d) => String(d.name || d.id || "").toLowerCase().includes(q))
        : docs;
      if (!filtered.length) {
        rowsHost.appendChild(el("span", { class: "muted", style: { padding: "8px", fontSize: "12px" } }, "未找到匹配画布"));
        return;
      }
      filtered.forEach((d) => {
        const isCurrent = Boolean(state.docId && state.docId === d.id);
        const openBtn = el("button", {
          type: "button",
          class: "pc-recent-open",
          role: "menuitem",
          title: `重新打开「${d.name || d.id}」`,
          onClick: async () => {
            recentWrap.classList.remove("is-open");
            recentBtn.setAttribute("aria-expanded", "false");
            try {
              const r = await api("GET", `/api/docs/canvas/${encodeURIComponent(d.id)}`);
              if (r.doc) {
                loadDocObj(r.doc);
                renderWorkspace();
                hydrateLoadedCanvasRuntime();
                setTimeout(fitView, 20);
                pulseAnchor();
              }
            } catch (err) { toast(err.message || "打开画布失败"); }
          },
        },
          el("div", { class: "pc-recent-title-line" },
            el("strong", null, d.name || d.id),
            isCurrent ? el("span", { class: "badge badge-accent", style: { fontSize: "9.5px", padding: "0 5px", flexShrink: "0" } }, "当前") : null
          ),
          el("small", null, formatDocTime(d.updatedAt))
        );
        const refactorSavedBtn = el("button", {
          type: "button",
          class: "pc-recent-act",
          title: `用 AI 整改「${d.name || d.id}」工作流（无损补接节点/调整配置）`,
          "aria-label": `AI 整改画布 ${d.name || d.id}`,
          onClick: async (ev) => {
            ev.stopPropagation();
            recentWrap.classList.remove("is-open");
            recentBtn.setAttribute("aria-expanded", "false");
            if (!isCurrent) {
              await openCanvasDocById(d.id);
            }
            canvasArchitect.openOnboardingDialog({ fresh: false });
          },
        }, "🛠");
        const renameBtn = el("button", {
          type: "button",
          class: "pc-recent-act",
          title: `重命名「${d.name || d.id}」`,
          "aria-label": `重命名画布 ${d.name || d.id}`,
          onClick: (ev) => {
            ev.stopPropagation();
            openRenameSavedCanvasModal(d);
          },
        }, "✏️");
        const delBtn = el("button", {
          type: "button",
          class: "pc-recent-del",
          title: `删除画布「${d.name || d.id}」`,
          "aria-label": `删除画布 ${d.name || d.id}`,
          onClick: (ev) => {
            ev.stopPropagation();
            confirmDeleteSavedCanvas(d);
          },
        }, pcIcon("trash", 14));
        const rowActs = el("div", { class: "pc-recent-row-acts" }, refactorSavedBtn, renameBtn, delBtn);
        rowsHost.appendChild(el("div", { class: "pc-recent-row" + (isCurrent ? " is-active" : "") }, openBtn, rowActs));
      });
    };

    if (docs.length >= 5) {
      const searchIn = el("input", {
        type: "search",
        class: "input pc-recent-search",
        value: recentSearchQuery,
        placeholder: "搜索已保存画布名称…",
        onClick: (ev) => ev.stopPropagation(),
      });
      searchIn.addEventListener("input", () => {
        recentSearchQuery = searchIn.value;
        paintRows();
      });
      recentList.appendChild(searchIn);
    }
    paintRows();
    recentList.appendChild(rowsHost);
  }

  function resolveCanvasOutputTarget() {
    if (state.outputRelDir) return { relDir: state.outputRelDir, scope: "canvas", create: true };
    if (state.outputDir) return { path: state.outputDir };
    const outRun = (state.graph?.nodes || [])
      .filter((n) => n.type === "output" && n.runId)
      .map((n) => state.runsById.get(n.runId))
      .find((r) => r?.id);
    if (outRun?.id) return { runId: outRun.id };
    if (state.activeRun?.id) return { runId: state.activeRun.id };
    return { scope: "canvas", create: true };
  }

  const newCanvasBtn = el("button", {
    type: "button",
    class: "pc-ghost-btn pc-new-btn",
    title: "新建画布（进入模板与 AI 共创初始页）",
    onClick: () => {
      closeAllPopovers();
      newCanvas();
    },
  }, pcIcon("canvasNew", 14), el("span", null, "新建"));

  const assistantBtn = el("button", {
    type: "button",
    class: "pc-ghost-btn pc-ai-btn",
    title: "打开或收起右侧「画布 AI 架构师」对话面板（支持流式共创、无损整改、历史会话与 Skill/MCP）",
    onClick: () => {
      if (state.onboardingActive && state.graph?.nodes?.length > 0) {
        state.onboardingActive = false;
        renderWorkspace();
        return;
      }
      if (!(state.graph?.nodes?.length > 0)) {
        canvasArchitect.openOnboardingDialog({ fresh: true });
        return;
      }
      state.activePanel = state.activePanel === "assistant" ? "" : "assistant";
      renderDrawer();
    },
  }, pcIcon("sparkles", 14), el("span", null, "AI 改流程"));

  const resultsLabelEl = el("span", null, "批跑进度");
  const resultsDotEl = el("span", { class: "pc-results-dot", hidden: true });
  const resultsBtn = el("button", {
    type: "button",
    class: "pc-ghost-btn",
    hidden: true,
    title: "打开或收起右侧批跑进度面板",
    "aria-expanded": "false",
    onClick: () => {
      state.activePanel = state.activePanel === "batch" ? "" : "batch";
      renderDrawer();
    },
  }, pcIcon("panelRight", 14), resultsLabelEl, resultsDotEl);

  const runAllPlayIco = pcIcon("play", 13);
  const runAllStopIco = pcIcon("stop", 12);
  runAllStopIco.classList.add("pc-run-stop-ico");
  const runAllWaveEl = el("span", { class: "pc-run-wave", "aria-hidden": "true" },
    el("i", null),
    el("i", null),
    el("i", null)
  );
  const runAllLabelEl = el("span", { class: "pc-run-label" }, "运行生成");
  const runAllStopLabelEl = el("span", { class: "pc-run-stop-label" }, "终止生成");
  const runAllBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary pc-run-btn pc-dock-run-btn",
    onClick: () => {
      if (state.stoppingAll) return;
      const summary = getCanvasGlobalRunSummary();
      if (summary.isRunning) {
        void stopAllOutputs();
      } else {
        void runAllOutputs();
      }
    },
  }, runAllPlayIco, runAllWaveEl, runAllStopIco, runAllLabelEl, runAllStopLabelEl);

  function getCanvasGlobalRunSummary() {
    const batchNodes = state.graph.nodes.filter((n) => n.type === "batch_runner" || n.type === "novel_director");
    const boundBatchIds = batchNodes.map((n) => n.batchId).filter(Boolean);
    const runningBatchIds = boundBatchIds.filter((bid) => {
      const st = xhsBatch?.getBatchDetail?.(bid)?.batch?.status;
      return st === "running" || st === "planning" || st === "queued";
    });
    const outNodes = state.graph.nodes.filter((n) => n.type === "output");
    const activeImageIds = [];
    let totalImages = 0;
    let doneImages = 0;
    let hasRunningRun = false;
    const seenRunIds = new Set();
    for (const n of outNodes) {
      if (!n.runId || seenRunIds.has(n.runId)) continue;
      seenRunIds.add(n.runId);
      const runObj = state.runsById.get(n.runId);
      if (!runObj) continue;
      const imgs = Array.isArray(runObj.images) ? runObj.images : [];
      const busyImgs = imgs.filter((im) => im && (im.status === "queued" || im.status === "running"));
      if (busyImgs.length > 0 || runObj.status === "running" || runObj.status === "queued") {
        hasRunningRun = true;
        totalImages += imgs.length;
        doneImages += imgs.filter((im) => im && im.status === "done").length;
        for (const im of busyImgs) {
          if (im.id) activeImageIds.push(im.id);
        }
      }
    }
    const copyCount = state.copyRunningIds instanceof Set ? state.copyRunningIds.size : 0;
    const isBatchOnly = batchNodes.length > 0 && outNodes.length === 0;
    const isRunning = Boolean(
      state.runAllSubmitting ||
      runningBatchIds.length > 0 ||
      activeImageIds.length > 0 ||
      hasRunningRun ||
      copyCount > 0
    );
    return {
      isRunning,
      isBatchOnly,
      runningBatchIds,
      activeImageIds,
      totalImages,
      doneImages,
      copyCount,
    };
  }

  const healthPillBtn = el("button", {
    type: "button",
    class: "pc-health-pill",
    hidden: true,
    title: "点击查看当前工作流健康检查与一键修复建议",
    onClick: () => openCanvasHealthModal(),
  });

  function diagnoseCanvasGraph() {
    const issues = [];
    const nodes = state.graph?.nodes || [];
    const edges = state.graph?.edges || [];
    if (!nodes.length) return issues;
    const outNodes = nodes.filter((n) => n.type === "output");
    const batchNodes = nodes.filter((n) => n.type === "batch_runner");
    const copyNodes = nodes.filter((n) => n.type === "copy");
    const hasEdgeFrom = (id) => edges.some((e) => e.from === id);
    const hasEdgePair = (a, b) => edges.some((e) => e.from === a && e.to === b);

    for (const rn of nodes) {
      if (rn.type !== "reference") continue;
      if (!hasEdgeFrom(rn.id) && (outNodes.length || batchNodes.length)) {
        issues.push({
          severity: "error",
          nodeId: rn.id,
          title: `「${rn.title || "参考图"}」尚未连向下游`,
          detail: "未连线的参考图/角色定妆不会参与出图。",
          fixLabel: "一键自动连线",
          fix: () => {
            for (const o of outNodes) {
              if (!hasEdgePair(rn.id, o.id)) state.graph.edges.push({ id: uid("edge"), from: rn.id, to: o.id });
            }
            for (const c of copyNodes) {
              if (!hasEdgePair(rn.id, c.id)) state.graph.edges.push({ id: uid("edge"), from: rn.id, to: c.id });
            }
            for (const b of batchNodes) {
              if (!hasEdgePair(rn.id, b.id)) state.graph.edges.push({ id: uid("edge"), from: rn.id, to: b.id });
            }
            recordEdit(true);
            updateStatusAndSummaries();
            pulseAnchor();
          },
        });
      }
      if (rn.sourceMode === "generate" && !(rn.refs || []).length) {
        const anchor = String(rn.defaultNote || "").trim();
        if (!anchor || /可补充外貌|可补充特征描述|可补充具体特征|具体外貌与穿搭锚点|角色五官发型与标志服饰锚点/.test(anchor)) {
          issues.push({
            severity: "error",
            nodeId: rn.id,
            title: `「${rn.title || "角色定妆"}」缺少外貌与穿搭描述`,
            detail: "请填写这 1 位角色的发型、五官与服饰配色，以便生成准确的三/四视图。",
            fixLabel: "去填写",
            fix: () => {
              focusCanvasNode(rn.id);
              setTimeout(() => findMountedCardEl(rn.id)?.querySelector?.(".pc-ref-anchor-input")?.focus?.(), 60);
            },
          });
        } else {
          const multi = parseMultiCharacterCastingNote(anchor);
          if (multi.length >= 2) {
            issues.push({
              severity: "warn",
              nodeId: rn.id,
              title: `「${rn.title || "角色定妆"}」混写了 ${multi.length} 位角色`,
              detail: `检测到 ${multi.map((c) => c.name).join("、")}。不同角色应各自使用独立三/四视图节点防串脸。`,
              fixLabel: `拆分为 ${multi.length} 个独立节点`,
              fix: () => splitMultiCharacterRefNodeInCanvas(rn),
            });
          }
        }
      }
    }

    for (const pn of nodes) {
      if (pn.type !== "parameters" || !pn.fields) continue;
      if (!hasEdgeFrom(pn.id) && outNodes.length) {
        issues.push({
          severity: "error",
          nodeId: pn.id,
          title: `「${pn.title || "出图参数"}」尚未连向批量出图`,
          detail: "没有连线的参数节点不会被执行。",
          fixLabel: "一键自动连线",
          fix: () => {
            for (const o of outNodes) {
              if (!hasEdgePair(pn.id, o.id)) state.graph.edges.push({ id: uid("edge"), from: pn.id, to: o.id });
            }
            for (const c of copyNodes) {
              if (!hasEdgePair(pn.id, c.id)) state.graph.edges.push({ id: uid("edge"), from: pn.id, to: c.id });
            }
            recordEdit(true);
            updateStatusAndSummaries();
            pulseAnchor();
          },
        });
      }
      const pLen = Array.isArray(pn.fields.prompt) ? pn.fields.prompt.length : 0;
      const lLen = Array.isArray(pn.fields.layout) ? pn.fields.layout.length : 0;
      const curMode = pn.mode || "cartesian";
      if (curMode === "cartesian" && pLen >= 2 && lLen >= 2) {
        issues.push({
          severity: "warn",
          nodeId: pn.id,
          title: `「${pn.title || "出图参数"}」可能产生 ${pLen}×${lLen}=${pLen * lLen} 张图`,
          detail: "多条主题与多个图型处于「逐个交叉搭配」模式；连载套图通常应按顺序一一配对。",
          fixLabel: "切换为一一配对",
          fix: () => {
            pn.mode = "zip";
            recordEdit(true);
            updateStatusAndSummaries();
            pulseAnchor();
          },
        });
      }
      if (curMode === "zip" && pLen >= 2 && lLen >= 2 && pLen !== lLen) {
        issues.push({
          severity: "error",
          nodeId: pn.id,
          title: `「${pn.title || "出图参数"}」主题数 (${pLen}) 与图型数 (${lLen}) 不一致`,
          detail: "按顺序一一配对时，多项数组长度需保持一致。",
          fixLabel: "定位调整",
          fix: () => focusCanvasNode(pn.id),
        });
      }
      if (pLen >= 2 && Array.isArray(pn.fields.prompt)) {
        const knownCharNames = nodes
          .filter((n) => n.type === "reference" && (n.sourceMode === "generate" || n.defaultRole === "角色长相"))
          .map((n) => extractCharacterShortName(n))
          .filter((nm) => nm && nm !== "固定角色" && nm !== "主角");
        const bareRe = /(?:^|[^a-zA-Z])(她|他|两人|二人|他们|她们|对方|主角|同上|如前)(?:$|[^a-zA-Z])/;
        const vaguePages = [];
        pn.fields.prompt.forEach((raw, idx) => {
          const s = String(raw || "").trim();
          if (!s) return;
          const themeLine = s.split(/\r?\n/)[0].replace(/^主题[：:]\s*/, "").trim();
          const runes = [...themeLine];
          const hasBare = bareRe.test(themeLine);
          const namesChar = knownCharNames.some((nm) => themeLine.includes(nm));
          if (runes.length < 18 || (hasBare && knownCharNames.length > 0 && !namesChar)) {
            vaguePages.push(idx + 1);
          }
        });
        if (vaguePages.length) {
          issues.push({
            severity: "warn",
            nodeId: pn.id,
            title: `第 ${vaguePages.slice(0, 6).join("、")}${vaguePages.length > 6 ? "…" : ""} 页主题可能缺少上下文`,
            detail: "生图模型每次只看单页，建议每页写清具体角色名与穿搭（勿用她/他/两人）、时间地点、可见动作神态与关键物件。",
            fixLabel: "定位补充",
            fix: () => focusCanvasNode(pn.id),
          });
        }
      }
    }

    for (const on of outNodes) {
      const rep = Math.max(1, Number(on.repeat || 1));
      const exp = expandOutputNode(on);
      if (!exp.error && rep > 1 && exp.items.length > 1) {
        const uniq = dedupeCanvasGenerateItems(exp.items);
        if (uniq.length === 1) {
          issues.push({
            severity: "warn",
            nodeId: on.id,
            title: `单主题设置了「每题重复 ${rep}」`,
            detail: `会生成 ${exp.items.length} 张完全相同的图；如需 ${rep} 张不同场景请先拆分分镜。`,
            fixLabel: "将每题重复改回 1",
            fix: () => {
              on.repeat = 1;
              recordEdit(true);
              updateStatusAndSummaries();
              pulseAnchor();
            },
          });
        }
      }
      if (!exp.error && exp.items.length > 0) {
        const maxRefs = exp.items.reduce((mx, it) => Math.max(mx, (it.refSpecs || []).length), 0);
        if (maxRefs > 4) {
          issues.push({
            severity: "warn",
            nodeId: on.id,
            title: `单张出图挂了 ${maxRefs} 张参考图（超过 4 张）`,
            detail: "部分模型对超过 4 张参考图的一致性会下降，建议精简或拆分到各页专属参考。",
            fixLabel: "定位查看",
            fix: () => focusCanvasNode(on.id),
          });
        }
      }
    }
    if (typeof novelPromo?.diagnoseNovelNodes === "function") {
      issues.push(...novelPromo.diagnoseNovelNodes());
    }
    return issues;
  }

  function openCanvasHealthModal() {
    const issues = diagnoseCanvasGraph();
    if (!issues.length) {
      inkFeedback("流程健康", { tone: "seal" });
      return;
    }
    const list = el("div", { class: "col", style: { gap: "8px", maxHeight: "52vh", overflowY: "auto" } });
    issues.forEach((iss) => {
      list.appendChild(el("div", { class: "card row pc-health-item is-" + iss.severity },
        el("div", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
          el("strong", { style: { fontSize: "13px" } }, (iss.severity === "error" ? "⛔ " : "⚠ ") + iss.title),
          el("span", { class: "muted", style: { fontSize: "12px" } }, iss.detail)
        ),
        iss.fix
          ? el("button", {
              type: "button",
              class: "btn btn-sm " + (iss.severity === "error" ? "btn-primary" : ""),
              style: { flexShrink: "0" },
              onClick: () => {
                closeModal();
                iss.fix();
                syncHealthPill();
              },
            }, iss.fixLabel || "修复")
          : null
      ));
    });
    showModal(`工作流健康检查（${issues.length} 项待优化）`, list, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ]);
  }

  function syncHealthPill() {
    if (!state.graph?.nodes?.length || state.onboardingActive) {
      healthPillBtn.hidden = true;
      return;
    }
    const issues = diagnoseCanvasGraph();
    healthPillBtn.hidden = false;
    const errCnt = issues.filter((i) => i.severity === "error").length;
    healthPillBtn.classList.toggle("is-ok", issues.length === 0);
    healthPillBtn.classList.toggle("is-warn", issues.length > 0 && errCnt === 0);
    healthPillBtn.classList.toggle("is-error", errCnt > 0);
    healthPillBtn.textContent = issues.length === 0
      ? "✓ 就绪"
      : (errCnt > 0 ? `⛔ ${issues.length} 项待修` : `⚠ ${issues.length} 项提示`);
  }

  function syncRunAllButton() {
    syncHealthPill();
    const summary = getCanvasGlobalRunSummary();
    const isStopping = Boolean(state.stoppingAll);
    const isRunning = !isStopping && summary.isRunning;

    runAllBtn.classList.toggle("is-running", isRunning);
    runAllBtn.classList.toggle("is-stopping", isStopping);
    runAllBtn.classList.toggle("btn-primary", !isRunning && !isStopping);
    runAllBtn.disabled = isStopping;
    runAllBtn.setAttribute("aria-busy", String(isRunning || isStopping));

    if (isStopping) {
      runAllLabelEl.textContent = "正在终止…";
      runAllBtn.title = "正在终止当前画布任务…";
      return summary;
    }

    if (isRunning) {
      if (summary.runningBatchIds.length > 0) {
        runAllLabelEl.textContent = "批跑中 · 终止";
        runAllStopLabelEl.textContent = "暂停批跑";
        runAllBtn.title = "点击暂停当前批跑任务（已生成的作品会自动保留）";
      } else if (summary.totalImages > 0) {
        runAllLabelEl.textContent = `生成中 ${summary.doneImages}/${summary.totalImages}`;
        runAllStopLabelEl.textContent = "终止生成";
        runAllBtn.title = `正在生成 ${summary.doneImages}/${summary.totalImages}，点击立即终止剩余任务`;
      } else if (summary.copyCount > 0) {
        runAllLabelEl.textContent = "文案生成中";
        runAllStopLabelEl.textContent = "终止生成";
        runAllBtn.title = "正在生成文案，点击终止";
      } else {
        runAllLabelEl.textContent = "运行中…";
        runAllStopLabelEl.textContent = "终止生成";
        runAllBtn.title = "正在执行画布任务，点击终止";
      }
      return summary;
    }

    const planScript = summary.isBatchOnly && state.graph.nodes.some(n => n.sourceMode === "script") &&
      state.graph.nodes.some(n => n.type === "novel_director" && n.gateMode === "plan_first" && !n.batchId);
    runAllLabelEl.textContent = planScript ? "规划分镜" : summary.isBatchOnly ? "启动批跑" : "运行生成";
    runAllStopLabelEl.textContent = "终止生成";
    runAllBtn.title = planScript ? "先规划本集分镜，审核后再出图" : summary.isBatchOnly ? "启动当前画布的批量出图与文案工厂" : "运行当前画布的全部有效出图与文案节点";
    return summary;
  }

  function applyXhsBatchFactoryTemplate() {
    const tpl = builtins.find((t) => t.id === "tpl_xhs_batch_factory") || builtins[0];
    if (!tpl) {
      toast("未找到小红书批量工厂模板，请通过底部「添加节点」添加博主身份与选题节点");
      return;
    }
    const data = typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl);
    state.docId = "";
    resetCanvasRuntimeScope();
    state.projectDir = projectState.active && !projectState.active.isDefault ? String(projectState.active.dir || "").trim() : "";
    state.outputRelDir = "";
    state.outputDir = "";
    state.executed = false;
    state.name = tpl.name;
    state.nameManual = false;
    state.autoTitlePromptSig = "";
    state.fallbackStyle = "";
    state.onboardingActive = false;
    state.materializing = false;
    state.graph = randomizeTemplateStyles(normalizeGraphData(data, catalog, recipes), catalog);
    state.view = "free";
    if (state.activePanel === "assistant") state.activePanel = "";
    recordEdit(true);
    setTimeout(fitView, 20);
    toast("已载入「小红书批量内容工厂」：先定妆锁定 IP 角色形象，再批量出题连跑");
  }

  function applyNovelPromoTemplate() {
    const tpl = builtins.find((t) => t.id === "tpl_novel_promo_studio");
    if (!tpl) {
      toast("未找到小说推文模板，可通过底部「添加节点」添加小说原作与角色场景设定节点");
      return;
    }
    const data = typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl);
    state.docId = "";
    resetCanvasRuntimeScope();
    state.projectDir = projectState.active && !projectState.active.isDefault ? String(projectState.active.dir || "").trim() : "";
    state.outputRelDir = "";
    state.outputDir = "";
    state.executed = false;
    state.name = tpl.name;
    state.nameManual = false;
    state.autoTitlePromptSig = "";
    state.fallbackStyle = "";
    state.onboardingActive = false;
    state.materializing = false;
    state.graph = randomizeTemplateStyles(normalizeGraphData(data, catalog, recipes), catalog);
    state.view = "free";
    if (state.activePanel === "assistant") state.activePanel = "";
    recordEdit(true);
    setTimeout(fitView, 20);
    toast("已载入「小说推文工坊」：小说导入与管理 → 本章分集拆解 → 角色与场景设定 → 漫剧分镜出图");
  }

  const novelProjectSlot = el("div", { class: "pc-novel-proj-slot", hidden: true });

  const headerBar = el("header", { class: "pc-header" },
    el("div", { class: "pc-header-left", role: "toolbar", "aria-label": "画布文档" },
      recentWrap,
      newCanvasBtn,
      el("span", { class: "pc-header-sep", "aria-hidden": "true" }),
      titleWrap
    ),
    el("div", { class: "pc-header-center" },
      novelProjectSlot
    ),
    el("div", { class: "pc-header-right" },
      assistantBtn,
      resultsBtn
    )
  );

  // ==================== Bottom Floating Dock, Zoom Pill & Help FAB (#459) ====================
  const dockAddMenu = el("div", { class: "pc-dock-add-menu", role: "menu", "aria-label": "快速添加节点" });
  const dockAddBtn = el("button", {
    type: "button",
    class: "pc-dock-btn pc-dock-add-btn",
    style: { whiteSpace: "nowrap", flexShrink: "0" },
    title: "添加画布节点（也支持右键空白、从圆点拖线或直接 Ctrl+V 粘贴参考图）",
    "aria-expanded": "false",
    onClick: (e) => {
      e.stopPropagation();
      const open = !dockAddWrap.classList.contains("is-open");
      closeAllPopovers(open ? dockAddWrap : null);
      if (open) renderDockAddMenu();
      dockAddWrap.classList.toggle("is-open", open);
      dockAddBtn.setAttribute("aria-expanded", String(open));
    },
  }, pcIcon("plus", 14), el("span", null, "添加节点"));
  const dockAddWrap = el("div", { class: "pc-dock-add-wrap" }, dockAddBtn, dockAddMenu);

  function quickNodeEntriesForCurrentFlavor() {
    const flavor = inferActiveCanvasFlavor();
    if (flavor === "novel") {
      return [
        { type: "novel_book", label: "📚 小说导入与管理", hint: "导入全书 / 管理书库与章节" },
        { type: "novel_source", label: "📖 本章原文与分集", hint: "拆解本章推文分集大纲" },
        { type: "novel_bible", label: "🎭 角色与场景设定", hint: "人物/道具/场景定妆锁脸" },
        { type: "novel_director", label: "🎬 分镜审稿与出图", hint: "分镜脚本与整集出图" },
        { type: "novel_video", label: "🎞️ 漫剧视频合成", hint: "多角色配音与 9:16 动态漫" },
        { type: "reference", label: "🖼️ 参考图", hint: "挂载统一角色或风格参考图" },
      ];
    }
    if (flavor === "xhs") {
      return [
        { type: "persona", label: "🪪 博主身份", hint: "设定账号人设、受众与口吻" },
        { type: "reference", refKind: "cast", label: "👤 角色定妆", hint: "独立 16:9 三/四视图（多角色各建 1 个）" },
        { type: "topics", label: "📋 批量选题", hint: "AI 出题或导入 .txt 选题清单" },
        { type: "batch_runner", label: "🔁 轮询出图 + 文案", hint: "小红书批量生产与断点续跑" },
        { type: "reference", refKind: "upload", label: "🖼️ 参考图素材", hint: "上传构图、背景或风格参考图" },
        { type: "copy", label: "📝 文案生成", hint: "同步配置标题、正文与标签" },
      ];
    }
    return [
      { type: "reference", refKind: "cast", label: "👤 角色定妆", hint: "独立 16:9 三/四视图（多角色各建 1 个）" },
      { type: "parameters", label: "🎛️ 出图参数卡", hint: "编辑主题、画风、图型与比例" },
      { type: "reference", refKind: "upload", label: "🖼️ 参考图素材", hint: "上传姿势/背景图（支持 Ctrl+V 粘贴）" },
      { type: "output", label: "🚀 批量出图", hint: "设置模型、分辨率与每题重复" },
      { type: "copy", label: "📝 文案生成", hint: "同步生成小红书/公众号/抖音配文" },
      { type: "post", label: "📕 笔记节点", hint: "汇聚图与文案，手机预览导出" },
      { type: "combine", label: "🔀 参数组合", hint: "汇聚多条上游参数与参考图" },
    ];
  }

  function renderDockAddMenu() {
    clear(dockAddMenu);
    const entries = quickNodeEntriesForCurrentFlavor();
    dockAddMenu.appendChild(el("div", { class: "pc-ctx-head" }, "快速添加常用节点"));
    entries.forEach((it) => {
      dockAddMenu.appendChild(el("button", {
        type: "button",
        role: "menuitem",
        onClick: (ev) => {
          ev.stopPropagation();
          closeAllPopovers();
          addNodeOfType(it.type, "", null, it.refKind ? { refKind: it.refKind } : {});
        },
      },
        el("span", null, it.label),
        it.hint ? el("small", { class: "muted", style: { fontSize: "10.5px" } }, it.hint) : null
      ));
    });
    dockAddMenu.appendChild(el("div", { class: "pc-ctx-sep", role: "separator" }));
    dockAddMenu.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: (ev) => {
        ev.stopPropagation();
        closeAllPopovers();
        openDesignCustomNodeModal(buildCustomNodeCtx(), {
          onApply: (spec) => {
            addNodeOfType("custom_node", "", null, { spec });
          },
        });
      },
    }, el("span", null, "✨ AI 设计新节点…"), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "自定义")));
    dockAddMenu.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: (ev) => {
        ev.stopPropagation();
        closeAllPopovers();
        appendSubWorkflowToCanvas("wallpaper_adapter");
      },
    }, el("span", null, "🔗 衔接：壁纸五件套"), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "同图5端")));
    dockAddMenu.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: (ev) => {
        ev.stopPropagation();
        closeAllPopovers();
        appendSubWorkflowToCanvas("image_fission");
      },
    }, el("span", null, "🔗 衔接：图片裂变"), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "1图裂变")));
    dockAddMenu.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      class: "pc-dock-browse-all",
      onClick: (ev) => {
        ev.stopPropagation();
        closeAllPopovers();
        openAddNodeDialog();
      },
    }, el("span", null, `浏览全部 ${availableNodeMenuEntries().length} 种节点…`), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "搜索")));
  }

  const undoBtn = el("button", {
    type: "button",
    class: "pc-dock-btn",
    title: "撤销 (Ctrl+Z)",
    "aria-label": "撤销",
    onClick: undo,
  }, pcIcon("undo", 15));
  const redoBtn = el("button", {
    type: "button",
    class: "pc-dock-btn",
    title: "重做 (Ctrl+Y)",
    "aria-label": "重做",
    onClick: redo,
  }, pcIcon("redo", 15));
  const autoLayoutBtn = el("button", {
    type: "button",
    class: "pc-dock-btn",
    title: "按连线层级自动整理节点位置",
    "aria-label": "自动整理节点",
    onClick: autoLayoutNodes,
  }, pcIcon("layout", 15));

  function applyCanvasTextModel(val) {
    const clean = String(val || "").trim();
    state.assistantModelRef = clean;
    writeModelPref("canvas", "text", clean);
    (state.graph?.nodes || []).forEach((n) => {
      if (n.type === "copy" || n.type === "topics" || n.type === "novel_source") {
        n.modelRef = clean;
      } else if (n.type === "batch_runner" || n.type === "novel_director") {
        n.copyModelRef = clean;
      }
    });
    recordEdit(false);
  }

  function applyCanvasImageModel(val) {
    const clean = String(val || "").trim();
    state.modelRef = clean;
    writeModelPref("canvas", "image", clean);
    (state.graph?.nodes || []).forEach((n) => {
      if (n.type === "output" || n.type === "batch_runner" || n.type === "novel_director") {
        n.modelRef = clean;
      } else if (n.type === "novel_bible") {
        n.imageModelRef = "";
      }
    });
    recordEdit(true);
  }

  const initDockTextModel = state.assistantModelRef || readModelPref("canvas", "text") || modRes.sceneModels?.canvas || modRes.defaultTextModel || "";
  const dockTextPicker = createTextModelPicker(
    modRes,
    initDockTextModel,
    "canvas",
    (val) => applyCanvasTextModel(val),
    { className: "pc-dock-text-trigger", ariaLabel: "选择多模态/文字模型" }
  );
  const dockTextModelWrap = el("div", {
    class: "pc-dock-model-pill pc-dock-text-pill",
    title: "多模态 / 文字模型（用于拆解、分镜、文案与助手）",
  },
    el("span", { class: "pc-dock-model-tag" }, "多模态"),
    dockTextPicker.el
  );

  const initDockImgModel = state.modelRef || readModelPref("canvas", "image") || modRes.defaultModel || "";
  const dockImgSelect = buildGroupedModelSelect(modRes, initDockImgModel);
  dockImgSelect.className = "pc-dock-img-select";
  dockImgSelect.setAttribute("aria-label", "选择生图模型");
  dockImgSelect.addEventListener("change", () => applyCanvasImageModel(dockImgSelect.value));
  const hasImgOption = (v) => Boolean(v) && Array.from(dockImgSelect.options || []).some((o) => o.value === v);
  function normalizeCanvasImageModel(rawRef) {
    const ref = String(rawRef || "").trim();
    if (hasImgOption(ref)) return ref;
    const hasSiteOpts = Array.from(dockImgSelect.options || []).some((o) => String(o.value || "").startsWith("site:"));
    if (ref && (!ref.startsWith("site:") || !hasSiteOpts)) return ref;
    return String(dockImgSelect.value || modRes.defaultModel || "site:gpt-image-2.6").trim();
  }
  state.modelRef = normalizeCanvasImageModel(state.modelRef || initDockImgModel);
  const dockImgModelWrap = el("label", {
    class: "pc-dock-model-pill pc-dock-img-pill",
    title: "生图模型（用于画布所有出图与角色定妆）",
  },
    pcIcon("image", 13),
    dockImgSelect
  );

  function syncBottomDockModels() {
    const curText = state.assistantModelRef || readModelPref("canvas", "text") || modRes.sceneModels?.canvas || modRes.defaultTextModel || "";
    if (curText && typeof dockTextPicker.setValue === "function") {
      dockTextPicker.setValue(curText);
    }
    const curImg = state.modelRef || readModelPref("canvas", "image") || modRes.defaultModel || "";
    const effImg = normalizeCanvasImageModel(curImg);
    if (effImg && hasImgOption(effImg) && dockImgSelect.value !== effImg) {
      dockImgSelect.value = effImg;
    }
    if (effImg && state.modelRef !== effImg) {
      state.modelRef = effImg;
    }
  }

  const bottomDock = el("div", { class: "pc-bottom-dock", role: "toolbar", "aria-label": "画布工具与模型" },
    dockAddWrap,
    el("span", { class: "pc-dock-sep", "aria-hidden": "true" }),
    undoBtn,
    redoBtn,
    autoLayoutBtn,
    el("span", { class: "pc-dock-sep", "aria-hidden": "true" }),
    el("div", { class: "pc-dock-models" }, dockTextModelWrap, dockImgModelWrap),
    el("span", { class: "pc-dock-sep", "aria-hidden": "true" }),
    healthPillBtn,
    runAllBtn
  );

  const WHEEL_MODE_KEY = "handraw_canvas_wheel_mode";
  let wheelMode = "pan";
  try {
    if (localStorage.getItem(WHEEL_MODE_KEY) === "zoom") wheelMode = "zoom";
  } catch {}

  const zoomOutBtn = el("button", {
    type: "button",
    class: "pc-zoom-btn",
    title: "缩小画布",
    "aria-label": "缩小画布",
    onClick: () => zoomAtClientPoint(state.scale * 0.88),
  }, pcIcon("minus", 13));
  const zoomResetBtn = el("button", {
    type: "button",
    class: "pc-zoom-btn pc-zoom-pct",
    title: "重置为 100%（Ctrl+0）",
    onClick: () => { state.panX = 0; state.panY = 0; state.scale = 1; applyTransform(); },
  }, "100%");
  const zoomInBtn = el("button", {
    type: "button",
    class: "pc-zoom-btn",
    title: "放大画布",
    "aria-label": "放大画布",
    onClick: () => zoomAtClientPoint(state.scale * 1.14),
  }, pcIcon("plus", 13));
  const fitViewBtn = el("button", {
    type: "button",
    class: "pc-zoom-btn",
    title: "适配全画布视野（Shift+1）",
    "aria-label": "适配全画布视野",
    onClick: fitView,
  }, pcIcon("fit", 14));

  const wheelModeBtn = el("button", {
    type: "button",
    class: "pc-zoom-btn pc-zoom-mode-btn",
    "aria-label": "切换滚轮模式（平移或缩放）",
    onClick: () => {
      wheelMode = wheelMode === "pan" ? "zoom" : "pan";
      try { localStorage.setItem(WHEEL_MODE_KEY, wheelMode); } catch {}
      syncWheelModeBtn();
      inkFeedback(wheelMode === "pan" ? "滚轮：平移画布" : "滚轮：直接缩放", { icon: "none" });
    },
  });
  function syncWheelModeBtn() {
    const isZoom = wheelMode === "zoom";
    wheelModeBtn.classList.toggle("is-zoom-mode", isZoom);
    wheelModeBtn.textContent = isZoom ? "🔍 缩放" : "✋ 平移";
    wheelModeBtn.title = isZoom
      ? "滚轮模式：直接以光标为中心缩放（点击切换为滚轮平移）"
      : "滚轮模式：直接平移画布，按住 Ctrl+滚轮 缩放（点击切换为直接滚轮缩放）";
  }
  syncWheelModeBtn();

  const zoomPill = el("div", { class: "pc-zoom-pill", role: "group", "aria-label": "画布缩放" },
    zoomOutBtn,
    zoomResetBtn,
    zoomInBtn,
    el("span", { class: "pc-dock-sep", "aria-hidden": "true" }),
    fitViewBtn,
    el("span", { class: "pc-dock-sep", "aria-hidden": "true" }),
    wheelModeBtn
  );

  const helpPopover = el("div", { class: "pc-help-popover", role: "dialog", "aria-label": "画布快捷操作说明" },
    el("div", { class: "pc-help-title" }, "画布操作与快捷键"),
    el("ul", { class: "pc-help-list" },
      el("li", null, el("strong", null, "拖线新建 / 连线"), el("span", null, "从节点圆点拖到空白处松手可快速新建并接入，拖到目标圆点直接连线")),
      el("li", null, el("strong", null, "滚轮平移 / 缩放"), el("span", null, "直接滚轮平移（Shift+滚轮横向），Ctrl/Cmd+滚轮以光标为中心缩放；可在左下角切换滚轮模式")),
      el("li", null, el("strong", null, "任意位置平移"), el("span", null, "拖曳空白处、按住空格键+左键拖曳，或鼠标中键拖曳均可平移画布")),
      el("li", null, el("strong", null, "右键空白处"), el("span", null, "就地添加当前流程常用节点或整理排布")),
      el("li", null, el("strong", null, "Ctrl+V / 拖入图片"), el("span", null, "直接创建参考图节点")),
      el("li", null, el("strong", null, "快捷键"), el("span", null, "Ctrl+S 保存 · Ctrl+Z/Y 撤销重做 · Shift+1 适配视野 · Ctrl+0 重置 100%"))
    )
  );
  const helpBtn = el("button", {
    type: "button",
    class: "pc-help-btn",
    title: "画布操作与快捷键说明",
    "aria-label": "画布操作与快捷键说明",
    "aria-expanded": "false",
    onClick: (e) => {
      e.stopPropagation();
      const open = !helpWrap.classList.contains("is-open");
      closeAllPopovers(open ? helpWrap : null);
      helpWrap.classList.toggle("is-open", open);
      helpBtn.setAttribute("aria-expanded", String(open));
    },
  }, pcIcon("help", 15));
  const helpWrap = el("div", { class: "pc-help-wrap" }, helpBtn, helpPopover);

  const edgeActionsBar = el("div", { class: "pc-edge-actions", hidden: true },
    el("span", null, "已选中连线"),
    el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: deleteSelectedEdge }, "删除连线"),
    el("button", { type: "button", class: "btn btn-sm", onClick: () => { state.selectedEdgeId = ""; drawEdges(); } }, "取消")
  );

  const dropOverlay = el("div", { class: "pc-drop-overlay hidden", "aria-hidden": "true" },
    el("div", { class: "pc-drop-overlay-card" },
      el("span", { style: { fontSize: "24px" } }, "🖼️"),
      el("strong", null, "松开鼠标，立即创建「参考图」节点"),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "支持单张或多张本地图片直接拖入画布")
    )
  );

  const ctxMenuEl = el("div", { class: "pc-ctx-menu", role: "menu", "aria-label": "画布快捷操作", hidden: true });
  let ctxWorldPos = { x: 80, y: 80 };
  let ctxMenuOpenedAt = 0;
  let pendingWirePreview = null; // { nodeId, direction: "out"|"in", curX, curY }
  function closeCtxMenu() {
    ctxMenuEl.hidden = true;
    if (pendingWirePreview) {
      pendingWirePreview = null;
      drawEdges();
      updatePortsHighlight();
    }
  }
  function positionCtxMenu(clientX, clientY) {
    ctxMenuEl.hidden = false;
    ctxMenuOpenedAt = Date.now();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const mw = ctxMenuEl.offsetWidth || 240;
    const mh = ctxMenuEl.offsetHeight || 240;
    ctxMenuEl.style.left = `${Math.max(8, Math.min(clientX, vw - mw - 8))}px`;
    ctxMenuEl.style.top = `${Math.max(8, Math.min(clientY, vh - mh - 8))}px`;
    ctxMenuEl.querySelector("button")?.focus();
  }
  function nodeShortName(n) {
    if (!n) return "节点";
    if (n.type === "reference") return n.title || "参考图";
    if (n.type === "parameters") return "出图参数";
    if (n.type === "parameter") return PARAM_LABELS[n.parameter] || "单项参数";
    if (n.type === "combine") return "参数组合";
    if (n.type === "output") return "批量出图";
    if (n.type === "device_mockup") return n.title || "多设备样机与打包";
    if (n.type === "custom_node") return `${n.icon ? n.icon + " " : ""}${n.title || "AI 自定义节点"}`;
    if (n.type === "copy") return n.title || "文案生成";
    if (n.type === "post") return n.title || "笔记";
    if (n.type === "persona") return n.title || "博主身份";
    if (n.type === "topics") return n.title || "批量选题";
    if (n.type === "batch_runner") return n.title || "轮询出图+文";
    if (n.type === "novel_book") return n.title || "小说导入与管理";
    if (n.type === "novel_source") return n.title || "本章原文与分集";
    if (n.type === "novel_bible") return n.title || "角色与场景设定";
    if (n.type === "novel_director") return n.title || "分镜审稿与出图";
    if (n.type === "novel_video") return n.title || "漫剧视频合成";
    return n.type;
  }
  function compatibleCreateEntriesForWire(sourceNode, direction) {
    if (!sourceNode) return [];
    const t = sourceNode.type;
    if (direction === "out") {
      if (t === "parameters" || t === "reference" || t === "parameter" || t === "combine") {
        const list = [
          { type: "output", label: "🚀 批量出图（输出节点）", hint: "设置模型/分辨率并生图", recommended: true },
          ...(t === "reference" ? [{ type: "device_mockup", label: "📱 多设备样机与打包", hint: "直接将定稿主图合成五端展示样机" }] : []),
          { type: "custom_node", label: "✨ AI 自定义节点", hint: "自定义 AI 分析/拆词/质检节点" },
          { type: "copy", label: "📝 文案生成", hint: "同步生成小红书/公众号/抖音配文" },
          { type: "combine", label: "🔀 参数组合", hint: "汇聚多条参数与参考图连线" },
          { type: "batch_runner", label: "🔁 轮询出图+文", hint: "小红书批量流水线生产" },
        ];
        return t === "combine" ? [list[0], list[1], list[2], list[4], list[3]] : list;
      }
      if (t === "output") {
        return [
          { type: "device_mockup", label: "📱 多设备样机与打包", hint: "合成五端设备展示首图并精准像素打包", recommended: true },
          { type: "reference", label: "🖼️ 参考图 / 定稿锁图", hint: "从试样中点选定稿传给下游继续批跑" },
          { type: "post", label: "📕 笔记节点", hint: "汇聚出图与文案 → 手机预览/导出" },
          { type: "custom_node", label: "✨ AI 自定义节点", hint: "接入自定义质检/分析节点" },
        ];
      }
      if (t === "device_mockup") {
        return [
          { type: "post", label: "📕 笔记节点", hint: "将五端样机首图与壁纸汇聚到图文笔记", recommended: true },
        ];
      }
      if (t === "custom_node") {
        return [
          { type: "parameters", label: "🎛️ 出图参数", hint: "将生成的参数行同步到下游参数卡", recommended: true },
          { type: "output", label: "🚀 批量出图（输出节点）", hint: "直接把自定义节点输出行送去出图" },
          { type: "copy", label: "📝 文案生成", hint: "把文本/思路送入文案生成节点" },
          { type: "post", label: "📕 笔记节点", hint: "直接作为图文笔记文字来源" },
          { type: "custom_node", label: "✨ 下游自定义节点", hint: "串联多步 AI 处理" },
        ];
      }
      if (t === "copy") {
        return [
          { type: "post", label: "📕 笔记节点", hint: "汇聚出图与文案 → 手机预览/导出", recommended: true },
          { type: "batch_runner", label: "🔁 轮询出图+文", hint: "把文案配置接入批量流水线" },
        ];
      }
      if (t === "persona") {
        return [
          { type: "topics", label: "📋 批量选题", hint: "AI 按博主身份批量出选题", recommended: true },
          { type: "batch_runner", label: "🔁 轮询出图+文", hint: "直接连入批量出图+配文工厂" },
        ];
      }
      if (t === "topics") {
        return [
          { type: "batch_runner", label: "🔁 轮询出图+文", hint: "逐篇出图+配文并支持断点续跑", recommended: true },
        ];
      }
      if (t === "novel_book") {
        return [
          { type: "novel_source", label: "📖 本章原文与分集", hint: "将当前选段推送到本章进行拆解", recommended: true },
        ];
      }
      if (t === "novel_source") {
        return [
          { type: "novel_bible", label: "🎭 角色与场景设定", hint: "提取并锁定人物/道具/场景定妆", recommended: true },
          { type: "novel_director", label: "🎬 分镜审稿与出图", hint: "直接提供分集推文大纲" },
        ];
      }
      if (t === "novel_bible") {
        return [
          { type: "novel_director", label: "🎬 分镜审稿与出图", hint: "按镜注入在场参考图与锚点词", recommended: true },
        ];
      }
      if (t === "novel_director") {
        return [
          { type: "novel_video", label: "🎞️ 漫剧视频合成", hint: "火山多角色 TTS + 分格导览 9:16 动态漫成片", recommended: true },
        ];
      }
      return [];
    }
    if (t === "output" || t === "copy") {
      return [
        { type: "parameters", label: "🎛️ 出图参数", hint: "编辑主题、画风、图型与比例", recommended: true },
        { type: "reference", label: "🖼️ 参考图", hint: "挂载角色/构图/画风参考图" },
        { type: "combine", label: "🔀 参数组合", hint: "汇聚多条上游参数与参考图" },
      ];
    }
    if (t === "combine") {
      return [
        { type: "parameters", label: "🎛️ 出图参数", hint: "整套主题/画风/图型参数卡", recommended: true },
        { type: "reference", label: "🖼️ 参考图", hint: "挂载角色/构图/画风参考图" },
        { type: "parameter", parameter: "style1", label: "🎨 画风方案（单项）", hint: "单独挂一组候选画风对比" },
        { type: "parameter", parameter: "prompt", label: "✏️ 主题（单项）", hint: "单独挂一组候选画面主题" },
      ];
    }
    if (t === "post") {
      const hasCopy = state.graph.edges.some((e) => e.to === sourceNode.id && state.graph.nodes.find((n) => n.id === e.from)?.type === "copy");
      return [
        { type: "output", label: "🚀 批量出图（输出节点）", hint: "提供笔记配图来源", recommended: true },
        { type: "device_mockup", label: "📱 多设备样机与打包", hint: "以五端样机展示图作为首图" },
        ...(!hasCopy ? [{ type: "copy", label: "📝 文案生成", hint: "提供笔记标题、正文与标签" }] : []),
      ];
    }
    if (t === "device_mockup") {
      return [
        { type: "output", label: "🚀 批量出图（输出节点）", hint: "提供多端壁纸/套图成品图", recommended: true },
        { type: "reference", label: "🖼️ 参考图 / 定稿锁图", hint: "提供定稿主图作为样机兜底图" },
      ];
    }
    if (t === "custom_node") {
      return [
        { type: "parameters", label: "🎛️ 出图参数", hint: "读取上游主题与参数配置", recommended: true },
        { type: "reference", label: "🖼️ 参考图", hint: "读取参考图说明与数量" },
        { type: "output", label: "🚀 批量出图", hint: "读取上游出图结果" },
        { type: "copy", label: "📝 文案生成", hint: "读取上游文案正文" },
      ];
    }
    if (t === "parameters") {
      return [
        { type: "custom_node", label: "✨ AI 自定义节点", hint: "由自定义节点自动生成并同步参数行", recommended: true },
      ];
    }
    if (t === "topics") {
      return [
        { type: "persona", label: "🪪 博主身份", hint: "设定账号人设、受众与口吻", recommended: true },
      ];
    }
      if (t === "batch_runner") {
      return [
        { type: "topics", label: "📋 批量选题", hint: "提供批量选题清单", recommended: true },
        { type: "persona", label: "🪪 博主身份", hint: "绑定博主身份设定" },
        { type: "parameters", label: "🎛️ 出图参数", hint: "注入画风/图型/比例参数" },
        { type: "reference", label: "🖼️ 参考图", hint: "挂载统一角色或风格参考图" },
        { type: "copy", label: "📝 文案生成", hint: "同步文案平台与口吻配置" },
      ];
    }
    if (t === "novel_source") {
      return [
        { type: "novel_book", label: "📚 小说导入与管理", hint: "导入全本小说、管理书库与连载章节", recommended: true },
      ];
    }
    if (t === "novel_bible") {
      return [
        { type: "novel_source", label: "📖 本章原文与分集", hint: "提供本章正文并一键拆解设定", recommended: true },
      ];
    }
    if (t === "novel_director") {
      return [
        { type: "novel_bible", label: "🎭 角色与场景设定", hint: "绑定人物/道具/场景一致性设定", recommended: true },
        { type: "novel_source", label: "📖 小说原作与分集", hint: "提供推文分集大纲与原著细纲", recommended: true },
        { type: "reference", label: "🖼️ 参考图", hint: "附加全局画风或角色参考图" },
        { type: "copy", label: "📝 文案生成", hint: "自定义推文导读文案要求" },
      ];
    }
    if (t === "novel_video") {
      return [
        { type: "novel_director", label: "🎬 分镜审稿与出图", hint: "提供分集漫剧成图与角色定妆", recommended: true },
      ];
    }
    return [];
  }

  function openWireConnectMenu(sourceNode, direction, clientX, clientY, worldX, worldY) {
    const createItems = compatibleCreateEntriesForWire(sourceNode, direction);
    const existingTargets = state.graph.nodes.filter((other) => (
      other.id !== sourceNode.id
      && (direction === "out" ? !canConnect(sourceNode.id, other.id) : !canConnect(other.id, sourceNode.id))
    ));
    if (!createItems.length && !existingTargets.length) {
      pendingWirePreview = null;
      drawEdges();
      updatePortsHighlight();
      return;
    }
    pendingWirePreview = { nodeId: sourceNode.id, direction, curX: worldX, curY: worldY };
    drawEdges();
    updatePortsHighlight();

    clear(ctxMenuEl);
    ctxMenuEl.appendChild(el("div", { class: "pc-ctx-head" },
      direction === "out"
        ? `从「${nodeShortName(sourceNode)}」接入下游节点`
        : `为「${nodeShortName(sourceNode)}」接入上游节点`
    ));

    createItems.forEach((it) => {
      ctxMenuEl.appendChild(el("button", {
        type: "button",
        role: "menuitem",
        class: it.recommended ? "is-recommended" : "",
        onClick: () => {
          const dropPos = direction === "out"
            ? { x: Math.max(16, Math.round(worldX)), y: Math.max(16, Math.round(worldY - 54)) }
            : { x: Math.max(16, Math.round(worldX - defaultNodeWidth(it.type))), y: Math.max(16, Math.round(worldY - 54)) };
          pendingWirePreview = null;
          ctxMenuEl.hidden = true;
          const created = addNodeOfType(it.type, it.parameter || "", dropPos, { skipRecord: true });
          if (created) {
            const fromId = direction === "out" ? sourceNode.id : created.id;
            const toId = direction === "out" ? created.id : sourceNode.id;
            if (!canConnect(fromId, toId)) {
              state.graph.edges.push({ id: uid("edge"), from: fromId, to: toId });
              novelPromo?.syncBookPipelineDownstream?.();
            }
          }
          recordEdit(true);
        },
      },
        el("span", null, it.label, it.recommended ? el("span", { class: "pc-ctx-rec-tag" }, "推荐") : null),
        it.hint ? el("small", { class: "muted", style: { fontSize: "10.5px" } }, it.hint) : null
      ));
    });

    if (existingTargets.length) {
      if (createItems.length) {
        ctxMenuEl.appendChild(el("div", { class: "pc-ctx-sep", role: "separator" }));
      }
      ctxMenuEl.appendChild(el("div", { class: "pc-ctx-subhead" }, "🔗 连接到画布已有节点"));
      existingTargets.slice(0, 5).forEach((target) => {
        ctxMenuEl.appendChild(el("button", {
          type: "button",
          role: "menuitem",
          onClick: () => {
            pendingWirePreview = null;
            ctxMenuEl.hidden = true;
            const fromId = direction === "out" ? sourceNode.id : target.id;
            const toId = direction === "out" ? target.id : sourceNode.id;
            const err = canConnect(fromId, toId);
            if (err) {
              toast(err);
              drawEdges();
              updatePortsHighlight();
              return;
            }
            state.graph.edges.push({ id: uid("edge"), from: fromId, to: toId });
            novelPromo?.syncBookPipelineDownstream?.();
            recordEdit(true);
          },
        }, el("span", null, `🔗 ${nodeShortName(target)}`), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "已有节点")));
      });
    }

    positionCtxMenu(clientX, clientY);
  }

  function closeAllPopovers(except = null) {
    if (except !== recentWrap) {
      recentWrap.classList.remove("is-open");
      recentBtn.setAttribute("aria-expanded", "false");
      projectState.switcherOpen = false;
    }
    if (except !== dockAddWrap) {
      dockAddWrap.classList.remove("is-open");
      dockAddBtn.setAttribute("aria-expanded", "false");
    }
    if (except !== helpWrap) {
      helpWrap.classList.remove("is-open");
      helpBtn.setAttribute("aria-expanded", "false");
    }
    if (except !== ctxMenuEl && !ctxMenuEl.hidden) {
      closeCtxMenu();
    }
  }

  function openCtxMenu(clientX, clientY, worldX, worldY) {
    closeAllPopovers(ctxMenuEl);
    pendingWirePreview = null;
    ctxWorldPos = { x: Math.max(16, Math.round(worldX)), y: Math.max(16, Math.round(worldY)) };
    clear(ctxMenuEl);
    const entries = quickNodeEntriesForCurrentFlavor();
    ctxMenuEl.appendChild(el("div", { class: "pc-ctx-head" }, "在此处添加节点"));
    entries.forEach((it) => {
      ctxMenuEl.appendChild(el("button", {
        type: "button",
        role: "menuitem",
        onClick: () => { closeCtxMenu(); addNodeOfType(it.type, "", ctxWorldPos); },
      }, el("span", null, it.label), it.hint ? el("small", { class: "muted", style: { fontSize: "10.5px" } }, it.hint) : null));
    });
    ctxMenuEl.appendChild(el("div", { class: "pc-ctx-sep", role: "separator" }));
    ctxMenuEl.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: () => { closeCtxMenu(); openAddNodeDialog(); },
    }, el("span", null, `浏览全部 ${availableNodeMenuEntries().length} 种节点…`), el("small", { class: "muted", style: { fontSize: "10.5px" } }, "搜索")));
    ctxMenuEl.appendChild(el("div", { class: "pc-ctx-sep", role: "separator" }));
    ctxMenuEl.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: () => { closeCtxMenu(); autoLayoutNodes(); },
    }, el("span", null, "自动整理节点排布")));
    ctxMenuEl.appendChild(el("button", {
      type: "button",
      role: "menuitem",
      onClick: () => { closeCtxMenu(); fitView(); },
    }, el("span", null, "适配全画布视野")));
    positionCtxMenu(clientX, clientY);
  }

  // ==================== Canvas Board & World ====================
  const svgNS = "http://www.w3.org/2000/svg";
  const edgeSvg = document.createElementNS(svgNS, "svg");
  edgeSvg.setAttribute("class", "pc-edges");
  const nodesLayer = el("div");
  const world = el("div", { class: "pc-world" }, edgeSvg, nodesLayer);
  const scrollBoard = el("div", { class: "pc-scroll", tabindex: "0", "aria-label": "参数节点画布" }, world);

  // Right Drawer with integrated tabs & output-dir shortcut (#459)
  const drawerTitle = el("h2", null, "出图结果");
  const drawerTabsBar = el("div", { class: "pc-drawer-tabs", role: "tablist", "aria-label": "结果面板视图" });
  const drawerBody = el("div", { class: "pc-drawer-body" });
  const drawerDirBtn = el("button", {
    type: "button",
    class: "icon-btn",
    title: "打开当前工作流的本地图片存放目录",
    "aria-label": "打开输出目录",
    onClick: () => revealWorkPath(resolveCanvasOutputTarget()),
  }, pcIcon("folderOpen", 14));
  const drawerEl = el("aside", { class: "pc-drawer", hidden: true },
    el("div", { class: "pc-drawer-header" },
      drawerTitle,
      el("div", { class: "pc-drawer-head-acts" },
        drawerDirBtn,
        el("button", { type: "button", class: "icon-btn", "aria-label": "收起面板", onClick: () => { state.activePanel = ""; renderDrawer(); } }, "✕")
      )
    ),
    drawerTabsBar,
    drawerBody
  );

  const novelMigrationBanner = el("div", {
    class: "pc-xhs-recover-banner",
    hidden: true,
    role: "region",
    "aria-label": "有声漫工作台升级提示",
    style: {
      background: "#fdf6f2",
      borderBottom: "1px solid rgba(183, 66, 39, 0.24)",
    },
  },
    el("span", {
      style: {
        color: "var(--ink, #231f1b)",
        fontSize: "12.5px",
        lineHeight: "1.5",
      },
    }, "🎬 有声漫已升级为独立五步工作台（无需连线画布，原分镜与成片自动保留）"),
    el("button", {
      type: "button",
      class: "btn btn-sm",
      style: {
        borderColor: "rgba(183, 66, 39, 0.35)",
        background: "var(--surface, #fffdf9)",
        color: "var(--accent, #b74227)",
        fontWeight: "600",
        whiteSpace: "nowrap",
        flexShrink: "0",
      },
      onClick: () => {
        const nodes = Array.isArray(state.graph?.nodes) ? state.graph.nodes : [];
        const ref = nodes.find((n) => n?.type === "novel_source")?.novelStudioRef
          || (params?.fromNovelStudio?.projectDir ? params.fromNovelStudio : null);
        ctx?.go?.("comic", ref?.projectDir ? {
          projectDir: ref.projectDir,
          chapterKey: ref.chapterKey || "",
          adaptation: ref.adaptation || "",
          adaptationPath: ref.adaptationPath || "",
          tab: "storyboard",
        } : {});
      },
    }, "在「有声漫」中打开 →")
  );

  const recoverableBanner = el("div", { class: "pc-xhs-recover-banner", hidden: true, role: "status" });

  const xhsBatch = createXhsBatchController({
    state,
    ctx,
    catalog,
    modRes,
    recordEdit: (...args) => recordEdit(...args),
    renderWorkspace: () => renderWorkspace(),
    renderDrawer: () => renderDrawer(),
    saveCanvas: (...args) => saveCanvas(...args),
    autoSaveExecutedCanvas: (...args) => autoSaveExecutedCanvas(...args),
    normalizeRefList,
    openRefPickerForList,
    openCanvasById: (...args) => openCanvasDocById(...args),
    ensureNovelBibleReady: (dirNode, opts) => novelPromo?.ensureUpstreamBibleAssetsReady?.(dirNode, opts),
    ensureNovelPipelineReady: (dirNode, opts) => novelPromo?.ensureNovelPipelineReadyForDirector?.(dirNode, opts),
    ensureUpstreamRefsReady: (targetNode, opts) => ensureUpstreamStage1RefsReady(targetNode?.id, opts),
    getStage1GateMode: () => readStage1GateMode(),
    setStage1GateMode: (mode) => { writeStage1GateMode(mode); renderWorkspace(); },
  });

  const novelStepperBar = el("div", {
    class: "pc-novel-stepper-bar hidden",
    role: "navigation",
    "aria-label": "漫剧制作步骤导航",
  });

  function focusNodeInViewport(nodeId) {
    const target = state.graph.nodes.find((n) => n.id === nodeId);
    if (!target) return;
    const card = findMountedCardEl(nodeId);
    const w = card?.offsetWidth || defaultNodeWidth(target.type) || 340;
    const bw = Math.max(360, scrollBoard.clientWidth);
    const nextScale = Math.max(0.65, Math.min(1.0, state.scale || 0.85));
    state.scale = +nextScale.toFixed(2);
    scrollBoard.scrollLeft = 0;
    scrollBoard.scrollTop = 0;
    state.panX = Math.round(bw * 0.5 - (Number(target.x || 0) + w * 0.5) * state.scale);
    state.panY = Math.round(68 - Number(target.y || 0) * state.scale);
    applyTransform();
    if (card) {
      card.classList.remove("is-entry-pulse");
      void card.offsetWidth;
      card.classList.add("is-entry-pulse");
    }
  }

  const novelPromo = createNovelPromoController({
    state,
    ctx,
    catalog,
    modRes,
    recordEdit: (...args) => recordEdit(...args),
    renderWorkspace: () => renderWorkspace(),
    renderDrawer: () => renderDrawer(),
    openRefPickerForList,
    xhsBatch,
    saveCanvas: (...args) => saveCanvas(...args),
    autoSaveExecutedCanvas: (...args) => autoSaveExecutedCanvas(...args),
    openContinuationCanvas: (...args) => openContinuationCanvas(...args),
    openCanvasById: (...args) => openCanvasDocById(...args),
    drawEdges: () => drawEdges(),
    focusNodeInViewport: (id) => focusNodeInViewport(id),
    initialNovelStudioRef: (params?.fromNovelStudio && params.fromNovelStudio.projectDir) ? params.fromNovelStudio : null,
  });

  const workspaceArea = el("div", { class: "pc-workspace" },
    novelStepperBar,
    edgeActionsBar,
    scrollBoard,
    zoomPill,
    bottomDock,
    helpWrap,
    dropOverlay,
    drawerEl,
    ctxMenuEl
  );

  function enterBlankManualCanvas() {
    state.onboardingActive = false;
    state.materializing = false;
    if (!(state.graph?.nodes?.length)) {
      state.graph = blankGraph(catalog);
    }
    state.activePanel = "";
    recordEdit(true);
    setTimeout(fitView, 20);
    pulseAnchor();
  }

  const canvasArchitect = createCanvasArchitectController({
    state,
    ctx,
    catalog,
    recipes,
    modRes,
    novelPromo,
    getDocs: () => docs,
    builtins,
    workspaceArea,
    scrollBoard,
    nodesLayer,
    edgeSvg,
    renderNodeCard: (...args) => renderNodeCard(...args),
    drawEdges: () => drawEdges(),
    updatePortsHighlight: () => updatePortsHighlight(),
    applyTransform: () => applyTransform(),
    fitView: () => fitView(),
    defaultNodeWidth: (t) => defaultNodeWidth(t),
    nodeShortName: (n) => nodeShortName(n),
    normalizeGraphData,
    layoutNodesInTopologicalColumns,
    ensurePostNode,
    normalizeRecommendedStyles,
    cleanCanvasTitleCandidate,
    openCanvasDocById: (...args) => openCanvasDocById(...args),
    loadDocObj: (...args) => loadDocObj(...args),
    hydrateLoadedCanvasRuntime: (...args) => hydrateLoadedCanvasRuntime(...args),
    saveCanvas: (...args) => saveCanvas(...args),
    resetCanvasRuntimeScope: () => resetCanvasRuntimeScope(),
    enterBlankManualCanvas,
    recordEdit: (...args) => recordEdit(...args),
    renderWorkspace: () => renderWorkspace(),
    updateStatusAndSummaries: () => updateStatusAndSummaries(),
  });

  const injectPresetLaunchpadCallout = () => {
    if (!workspaceArea) return;
    const grids = workspaceArea.querySelectorAll(".pc-architect-presets");
    grids.forEach((grid) => {
      const parent = grid.parentElement;
      if (!parent || parent.querySelector("[data-comic-launchpad-callout]")) return;
      const titles = Array.from(grid.querySelectorAll(".pc-architect-preset-title"))
        .map((node) => String(node.textContent || "").trim());
      const isPresetLaunchpad = titles.some((t) => CANVAS_PRESETS.some((p) => p.title === t));
      if (!isPresetLaunchpad) return;
      const callout = el("div", {
        dataset: { comicLaunchpadCallout: "1" },
        style: {
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: "12px",
          flexWrap: "wrap",
          marginTop: "4px",
          padding: "10px 14px",
          borderRadius: "10px",
          border: "1px solid rgba(183, 66, 39, 0.24)",
          background: "var(--paper, #faf6ef)",
        },
      },
        el("span", {
          style: {
            fontSize: "12.5px",
            color: "var(--ink, #231f1b)",
            lineHeight: "1.5",
          },
        }, "🎬 想把长篇小说拆章改写、角色定妆并配音合成有声漫视频？"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          style: {
            borderColor: "rgba(183, 66, 39, 0.35)",
            background: "#fdf6f2",
            color: "var(--accent, #b74227)",
            fontWeight: "600",
            whiteSpace: "nowrap",
            flexShrink: "0",
          },
          onClick: () => ctx?.go?.("comic"),
        }, "前往「有声漫」工作台 →")
      );
      grid.insertAdjacentElement("afterend", callout);
    });
  };

  const origArchitectPaint = canvasArchitect.paint.bind(canvasArchitect);
  canvasArchitect.paint = (...args) => {
    const res = origArchitectPaint(...args);
    injectPresetLaunchpadCallout();
    return res;
  };

  const canvasAgentPanel = createAgentPanel({
    scope: "canvas",
    profile: "canvas_architect",
    title: "✨ 画布 AI 架构师",
    subtitle: "多轮工具协同 · 支持粘贴截图与挂载 Skill",
    compactHeader: true,
    scene: "canvas",
    defaultToolMode: "workspace-write",
    allowSkills: true,
    allowAttachments: true,
    placeholder: "描述你想怎么修改当前流程、拖入参考图/口播稿，或新建一套工作流…",
    quickPrompts: [
      "帮我检查当前画布有没有缺节点、漏连线或角色定妆问题",
      "在当前流程里无损补接一个「文案生成」节点并连好线",
      "推荐 3 个适合治愈手绘小红书的真实画风和图型编号",
      "帮我新建一套 4 页职场干货小红书图文工作流",
    ],
    getRefId: () => state.docId || "",
    getContext: () => ({
      existingGraph: {
        docId: state.docId || "",
        name: state.name || "",
        nodes: state.graph?.nodes || [],
        edges: state.graph?.edges || [],
      },
    }),
    onClose: () => {
      state.activePanel = "";
      renderDrawer();
    },
    renderArtifactCard: (art) => {
      if (art?.type !== "canvas_proposal") return null;
      const out = art.data || {};
      const prop = out.proposal || out;
      if (!prop || !Array.isArray(prop.nodes) || !prop.nodes.length) return null;
      const preview = Array.isArray(prop.nodePreview) ? prop.nodePreview : [];
      const applyBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          applyBtn.disabled = true;
          applyBtn.textContent = "应用中…";
          try {
            await canvasArchitect.materializeProposal(prop);
            state.activePanel = "";
            renderDrawer();
          } catch (e) {
            toast(e?.message || "应用画布方案失败");
            applyBtn.disabled = false;
            applyBtn.textContent = prop.isRefactor ? "✨ 一键无损应用到画布" : "✨ 一键创建工作流";
          }
        },
      }, prop.isRefactor ? "✨ 一键无损应用到画布" : `✨ 一键创建工作流（${prop.nodes.length} 个节点）`);

      return el("div", { class: "agp-artifact-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("strong", null, `📐 ${prop.title || art.title || "画布工作流提案"}`),
          el("span", { class: "badge badge-accent" }, prop.isRefactor ? "无损整改" : `${prop.nodes.length} 节点`)
        ),
        prop.summary ? el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.45" } }, prop.summary) : null,
        preview.length
          ? el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
              ...preview.slice(0, 8).map((np) => el("span", { class: "badge" },
                (np.diffStatus === "added" ? "+ " : np.diffStatus === "updated" ? "↻ " : "") + (np.label || np.type)
              ))
            )
          : null,
        el("div", { class: "row", style: { justifyContent: "flex-end", gap: "6px", marginTop: "2px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => canvasArchitect.openOnboardingDialog({ fresh: false }),
          }, "🧩 打开向导"),
          applyBtn
        )
      );
    },
  });

  root.appendChild(el("div", { class: "pc-stage" }, headerBar, novelMigrationBanner, recoverableBanner, workspaceArea));
  xhsBatch.checkRecoverableBatches(recoverableBanner);

  // ==================== Coordinate, Pan, Zoom, Paste & Drop ====================
  function clientToWorld(clientX, clientY) {
    const rect = scrollBoard.getBoundingClientRect();
    return {
      x: (clientX - rect.left + scrollBoard.scrollLeft - state.panX) / state.scale,
      y: (clientY - rect.top + scrollBoard.scrollTop - state.panY) / state.scale,
    };
  }

  function applyTransform() {
    world.style.transform = `translate(${state.panX}px, ${state.panY}px) scale(${state.scale})`;
    zoomResetBtn.textContent = `${Math.round(state.scale * 100)}%`;
  }

  function zoomAtClientPoint(nextScale, clientX = null, clientY = null) {
    const clamped = Math.max(0.35, Math.min(2.0, +Number(nextScale).toFixed(3)));
    const rect = scrollBoard.getBoundingClientRect();
    const cx = clientX == null ? rect.width * 0.5 : (clientX - rect.left);
    const cy = clientY == null ? rect.height * 0.5 : (clientY - rect.top);
    const wx = (cx + scrollBoard.scrollLeft - state.panX) / state.scale;
    const wy = (cy + scrollBoard.scrollTop - state.panY) / state.scale;
    state.scale = clamped;
    state.panX = Math.round(cx + scrollBoard.scrollLeft - wx * state.scale);
    state.panY = Math.round(cy + scrollBoard.scrollTop - wy * state.scale);
    applyTransform();
  }

  function defaultNodeWidth(type) {
    if (type === "parameters") return 390;
    if (type === "batch_runner" || type === "novel_director" || type === "novel_video") return 372;
    if (type === "novel_bible") return 364;
    if (type === "topics" || type === "copy" || type === "novel_source" || type === "novel_book" || type === "device_mockup" || type === "custom_node") return 360;
    if (type === "reference") return 340;
    if (type === "persona") return 320;
    return 300;
  }

  function fitView() {
    if (!state.graph.nodes.length) return;
    let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
    state.graph.nodes.forEach((n) => {
      const card = findMountedCardEl(n.id);
      const w = card?.offsetWidth || defaultNodeWidth(n.type);
      const h = card?.offsetHeight || 260;
      const x = n.x || 0;
      const y = n.y || 0;
      if (x < minX) minX = x;
      if (y < minY) minY = y;
      if (x + w > maxX) maxX = x + w;
      if (y + h > maxY) maxY = y + h;
    });
    const bw = Math.max(320, scrollBoard.clientWidth - 72);
    const bh = Math.max(260, scrollBoard.clientHeight - 96);
    const contentW = Math.max(100, maxX - minX);
    const contentH = Math.max(100, maxY - minY);
    const nextScale = Math.max(0.45, Math.min(1.1, Math.min(bw / contentW, bh / contentH)));
    state.scale = +nextScale.toFixed(2);
    scrollBoard.scrollLeft = 0;
    scrollBoard.scrollTop = 0;
    state.panX = Math.round(36 - minX * state.scale);
    state.panY = Math.round(66 - minY * state.scale);
    applyTransform();
  }

  function autoLayoutNodes() {
    const nodes = state.graph.nodes;
    if (!nodes.length) return;
    // Compute topological column depth (0 = inputs, middle = combine, rightmost = output)
    const depth = new Map();
    const getDepth = (id, seen = new Set()) => {
      if (depth.has(id)) return depth.get(id);
      if (seen.has(id)) return 0;
      seen.add(id);
      const inEdges = state.graph.edges.filter((e) => e.to === id);
      const d = inEdges.length ? Math.max(...inEdges.map((e) => getDepth(e.from, seen) + 1)) : 0;
      depth.set(id, d);
      return d;
    };
    nodes.forEach((n) => getDepth(n.id));
    const maxDepth = Math.max(1, ...Array.from(depth.values()));
    const hasNovelVideo = nodes.some((n) => n.type === "novel_video");
    nodes.forEach((n) => {
      if (n.type === "output" || n.type === "copy" || n.type === "batch_runner") {
        depth.set(n.id, Math.max(depth.get(n.id) || 1, maxDepth));
      } else if (n.type === "novel_director" && !hasNovelVideo) {
        depth.set(n.id, Math.max(depth.get(n.id) || 1, maxDepth));
      } else if (n.type === "novel_video") {
        depth.set(n.id, Math.max(depth.get(n.id) || 2, maxDepth));
      }
    });
    const outDepth = Math.max(1, ...nodes.filter((n) => n.type === "output" || n.type === "copy").map((n) => depth.get(n.id) || 1));
    nodes.forEach((n) => {
      if (n.type === "post") depth.set(n.id, outDepth + 1);
    });

    const cols = new Map();
    nodes.forEach((n) => {
      const c = depth.get(n.id) || 0;
      if (!cols.has(c)) cols.set(c, []);
      cols.get(c).push(n);
    });
    const sortedCols = Array.from(cols.keys()).sort((a, b) => a - b);
    let curX = 44;
    sortedCols.forEach((c) => {
      const colNodes = cols.get(c);
      let colMaxW = 300;
      let curY = 66;
      colNodes.forEach((n) => {
        const card = findMountedCardEl(n.id);
        const w = card?.offsetWidth || defaultNodeWidth(n.type);
        const h = card?.offsetHeight || 260;
        n.x = curX;
        n.y = curY;
        if (w > colMaxW) colMaxW = w;
        curY += h + 28;
      });
      curX += colMaxW + 92;
    });
    recordEdit(true);
    setTimeout(fitView, 20);
    inkFeedback("已自动整理排布", { icon: "spark" });
  }

  // Global dismiss & keyboard shortcuts
  const onDocClick = (e) => {
    if (!recentWrap.contains(e.target)) {
      recentWrap.classList.remove("is-open");
      recentBtn.setAttribute("aria-expanded", "false");
    }
    if (!dockAddWrap.contains(e.target)) {
      dockAddWrap.classList.remove("is-open");
      dockAddBtn.setAttribute("aria-expanded", "false");
    }
    if (!helpWrap.contains(e.target)) {
      helpWrap.classList.remove("is-open");
      helpBtn.setAttribute("aria-expanded", "false");
    }
    if (!ctxMenuEl.hidden && !ctxMenuEl.contains(e.target)) {
      if (Date.now() - ctxMenuOpenedAt < 120) return;
      closeCtxMenu();
    }
  };
  document.addEventListener("click", onDocClick);

  root.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      const anyOpen = !ctxMenuEl.hidden
        || recentWrap.classList.contains("is-open")
        || dockAddWrap.classList.contains("is-open")
        || helpWrap.classList.contains("is-open");
      if (anyOpen) {
        e.preventDefault();
        closeAllPopovers();
        return;
      }
    }
    if (["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName) || e.target?.isContentEditable) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "z" && !e.shiftKey) { e.preventDefault(); undo(); }
    else if ((e.ctrlKey || e.metaKey) && (e.key.toLowerCase() === "y" || (e.shiftKey && e.key.toLowerCase() === "z"))) { e.preventDefault(); redo(); }
    else if ((e.ctrlKey || e.metaKey) && e.key === "0") { e.preventDefault(); state.panX = 0; state.panY = 0; state.scale = 1; applyTransform(); }
    else if (e.shiftKey && (e.key === "!" || e.code === "Digit1")) { e.preventDefault(); fitView(); }
    else if ((e.key === "Delete" || e.key === "Backspace") && state.selectedEdgeId) { e.preventDefault(); deleteSelectedEdge(); }
    else if (e.key === "Escape") { state.connectFrom = ""; state.selectedEdgeId = ""; drawEdges(); updatePortsHighlight(); }
  });

  // Paste image directly onto Canvas -> auto-create Reference node (#155)
  async function createReferenceNodeFromFiles(files, dropPos = null) {
    const imgs = Array.from(files || []).filter((f) => String(f.type || "").startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(f.name || "")).slice(0, MAX_REF_IMAGES);
    if (!imgs.length) return;
    toast(`正在导入 ${imgs.length} 张参考图到画布…`);
    const imported = [];
    for (const f of imgs) {
      try {
        const path = await importTempReferenceFile(f);
        imported.push({
          path,
          label: (f.name || "参考图").replace(/\.[^.]+$/, "") || "参考图",
          role: "角色长相",
          note: "",
          source: "upload",
        });
      } catch (err) {
        toast(err.message || "导入参考图失败");
      }
    }
    if (!imported.length) return;
    const pos = dropPos || clientToWorld(
      scrollBoard.getBoundingClientRect().left + Math.min(260, scrollBoard.clientWidth * 0.35),
      scrollBoard.getBoundingClientRect().top + Math.min(180, scrollBoard.clientHeight * 0.35)
    );
    const id = uid("ref");
    const node = {
      id,
      type: "reference",
      title: imported.length > 1 ? `参考图组 (${imported.length} 张)` : imported[0].label,
      refMode: "bundle",
      defaultRole: "角色长相",
      defaultNote: "",
      refs: imported,
      x: Math.max(20, Math.round(pos.x)),
      y: Math.max(20, Math.round(pos.y)),
    };
    state.graph.nodes.push(node);
    // Convenience: if there's an output node and no edge yet, auto-connect to primary output or combine
    const targetNode = state.graph.nodes.find((n) => n.type === "combine") || primaryOutputNode();
    if (targetNode && !canConnect(id, targetNode.id)) {
      state.graph.edges.push({ id: uid("edge"), from: id, to: targetNode.id });
    }
    if (state.graph.nodes.some((n) => String(n?.type || "").startsWith("novel_"))) {
      novelPromo?.syncBookPipelineDownstream?.();
    }
    state.selectedId = id;
    recordEdit(true);
    pulseAnchor();
  }

  const unbindPaste = bindPageImagePaste(root, (files) => createReferenceNodeFromFiles(files, null));

  let dragDepth = 0;
  scrollBoard.addEventListener("dragenter", (e) => {
    if (!Array.from(e.dataTransfer?.types || []).includes("Files")) return;
    e.preventDefault();
    dragDepth++;
    dropOverlay.classList.remove("hidden");
  });
  scrollBoard.addEventListener("dragover", (e) => {
    if (!Array.from(e.dataTransfer?.types || []).includes("Files")) return;
    e.preventDefault();
  });
  scrollBoard.addEventListener("dragleave", () => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) dropOverlay.classList.add("hidden");
  });
  scrollBoard.addEventListener("drop", (e) => {
    e.preventDefault();
    dragDepth = 0;
    dropOverlay.classList.add("hidden");
    if (e.dataTransfer?.files?.length) {
      createReferenceNodeFromFiles(e.dataTransfer.files, clientToWorld(e.clientX, e.clientY));
    }
  });

  // Right-click blank canvas -> quick context menu (#155)
  scrollBoard.addEventListener("contextmenu", (e) => {
    if (e.target !== scrollBoard && e.target !== world && e.target !== edgeSvg) return;
    e.preventDefault();
    const wp = clientToWorld(e.clientX, e.clientY);
    openCtxMenu(e.clientX, e.clientY, wp.x, wp.y);
  });

  // Pan & zoom on scrollBoard (#597: Space/middle-drag pan, inner scroll passthrough, cursor-anchored zoom, no accidental text selection)
  let panning = null;
  let spacePanActive = false;

  const isTypingTarget = (t) => {
    if (!t || !(t instanceof Element)) return false;
    return ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName) || Boolean(t.isContentEditable);
  };
  const hasBlockingOverlay = () => Boolean(document.querySelector("dialog[open], .modal-backdrop, .lb-backdrop"));

  const setSpacePan = (active) => {
    const next = Boolean(active);
    if (spacePanActive === next) return;
    spacePanActive = next;
    scrollBoard.classList.toggle("is-space-pan", spacePanActive);
  };
  const onWinKeyDown = (e) => {
    if (!root.isConnected) return;
    if (e.code === "Space" && !e.repeat && !e.ctrlKey && !e.metaKey && !e.altKey) {
      if (state.onboardingActive || isTypingTarget(document.activeElement) || isTypingTarget(e.target) || hasBlockingOverlay()) return;
      e.preventDefault();
      setSpacePan(true);
    }
  };
  const onWinKeyUp = (e) => {
    if (e.code === "Space") setSpacePan(false);
  };
  const onWinBlur = () => {
    setSpacePan(false);
    if (panning) {
      panning = null;
      scrollBoard.classList.remove("is-panning");
    }
  };
  window.addEventListener("keydown", onWinKeyDown);
  window.addEventListener("keyup", onWinKeyUp);
  window.addEventListener("blur", onWinBlur);

  const triggerCanvasSaveShortcut = () => {
    if (state.onboardingActive) return;
    const trimmed = titleIn.value.trim();
    if (trimmed && trimmed !== state.name) {
      state.name = trimmed;
      state.nameManual = !isPlaceholderCanvasTitle(trimmed);
    }
    if (state.docId) void saveCanvas({ silent: false });
    else openSaveDialog();
  };

  const unregCanvasSaveShortcut = registerSaveShortcut({
    id: "canvas",
    element: root,
    priority: 10,
    when: () => !state.onboardingActive && !hasBlockingOverlay(),
    onSave: triggerCanvasSaveShortcut,
  });

  function startBoardPan(e, clearSelectionState = false) {
    e.preventDefault();
    try { window.getSelection?.()?.removeAllRanges?.(); } catch {}
    closeCtxMenu();
    if (clearSelectionState) {
      state.selectedId = "";
      state.selectedEdgeId = "";
      state.connectFrom = "";
      drawEdges();
      updatePortsHighlight();
    }
    panning = { sx: e.clientX, sy: e.clientY, px: state.panX, py: state.panY, pointerId: e.pointerId };
    scrollBoard.classList.add("is-panning");
    try { scrollBoard.setPointerCapture(e.pointerId); } catch {}
  }

  // Capture Space+left-drag or middle-mouse-drag anywhere over scrollBoard (including over nodes)
  scrollBoard.addEventListener("pointerdown", (e) => {
    if (e.button === 1 || (e.button === 0 && spacePanActive)) {
      e.stopPropagation();
      startBoardPan(e, false);
    }
  }, true);

  scrollBoard.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || panning) return;
    if (e.target !== scrollBoard && e.target !== world && e.target !== edgeSvg) return;
    startBoardPan(e, true);
  });
  scrollBoard.addEventListener("pointermove", (e) => {
    if (!panning) return;
    state.panX = panning.px + (e.clientX - panning.sx);
    state.panY = panning.py + (e.clientY - panning.sy);
    applyTransform();
  });
  const endBoardPan = (e) => {
    if (!panning) return;
    const pid = panning.pointerId;
    panning = null;
    scrollBoard.classList.remove("is-panning");
    try { if (e && pid != null) scrollBoard.releasePointerCapture(pid); } catch {}
  };
  scrollBoard.addEventListener("pointerup", endBoardPan);
  scrollBoard.addEventListener("pointercancel", endBoardPan);

  function hasScrollableNodeInner(target) {
    let cur = target instanceof Element ? target : target?.parentElement;
    while (cur && cur !== scrollBoard) {
      if (cur.classList?.contains("pc-node")) break;
      const cs = window.getComputedStyle(cur);
      const canY = (cs.overflowY === "auto" || cs.overflowY === "scroll") && cur.scrollHeight > cur.clientHeight + 2;
      const canX = (cs.overflowX === "auto" || cs.overflowX === "scroll") && cur.scrollWidth > cur.clientWidth + 2;
      if (canY || canX) return true;
      cur = cur.parentElement;
    }
    return false;
  }

  scrollBoard.addEventListener("wheel", (e) => {
    // Ctrl/Cmd + wheel (and trackpad pinch) always zooms anchored to cursor
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault();
      const clampedDelta = Math.max(-120, Math.min(120, e.deltaY));
      const factor = Math.exp(-clampedDelta * 0.0022);
      zoomAtClientPoint(state.scale * factor, e.clientX, e.clientY);
      return;
    }
    // Allow scrollable textareas/lists inside nodes to scroll naturally
    if (!spacePanActive && hasScrollableNodeInner(e.target)) {
      return;
    }
    e.preventDefault();
    if (wheelMode === "zoom") {
      const clampedDelta = Math.max(-120, Math.min(120, e.deltaY));
      const factor = Math.exp(-clampedDelta * 0.0018);
      zoomAtClientPoint(state.scale * factor, e.clientX, e.clientY);
      return;
    }
    // Default wheel mode: smooth pan (Shift + wheel pans horizontally)
    const dx = e.shiftKey && Math.abs(e.deltaX) < 1 ? e.deltaY : e.deltaX;
    const dy = e.shiftKey && Math.abs(e.deltaX) < 1 ? 0 : e.deltaY;
    state.panX = Math.round(state.panX - dx);
    state.panY = Math.round(state.panY - dy);
    applyTransform();
  }, { passive: false });

  // ==================== Edges & Drag-to-Wire ====================
  let dragWireState = null; // { fromId, startX, startY, curX, curY, active }
  let previewWireEl = null;

  function primaryOutputNode() {
    return state.graph.nodes.find((n) => n.id === state.selectedId && n.type === "output")
      || state.graph.nodes.find((n) => n.id === state.outputNodeId && n.type === "output")
      || state.graph.nodes.find((n) => n.type === "output");
  }

  function deleteSelectedEdge() {
    if (!state.selectedEdgeId) return;
    state.graph.edges = state.graph.edges.filter((e) => e.id !== state.selectedEdgeId);
    state.selectedEdgeId = "";
    recordEdit(true);
  }

  function canConnect(fromId, toId) {
    if (fromId === toId) return "不能连接自身";
    const fromNode = state.graph.nodes.find((n) => n.id === fromId);
    const toNode = state.graph.nodes.find((n) => n.id === toId);
    if (!fromNode || !toNode) return "节点不存在";
    if (toNode.type === "topics") {
      if (fromNode.type !== "persona") return "批量选题节点只接收「博主身份」节点";
    } else if (toNode.type === "batch_runner") {
      if (!["persona", "topics", "parameters", "parameter", "reference", "combine", "copy"].includes(fromNode.type)) {
        return "轮询出图+文节点仅接收身份、选题、参数、参考图或文案配置节点";
      }
    } else if (fromNode.type === "persona" || fromNode.type === "topics" || fromNode.type === "batch_runner") {
      if (fromNode.type === "persona") return "博主身份节点只能连到「批量选题」或「轮询出图+文」节点";
      if (fromNode.type === "topics") return "批量选题节点只能连到「轮询出图+文」节点";
      return "轮询出图+文节点已是批量终点，会自动生成独立笔记";
    } else if (toNode.type === "novel_book") {
      return "「小说导入与管理」是起始书源节点，请从其右侧输出圆点连向「本章原文与分集」";
    } else if (toNode.type === "novel_source") {
      if (fromNode.type !== "novel_book") return "本章原文与分集节点仅接收「小说导入与管理」节点";
    } else if (toNode.type === "novel_bible") {
      if (fromNode.type !== "novel_source") return "角色与场景设定节点仅接收「本章原文与分集」节点";
    } else if (toNode.type === "novel_director") {
      if (!["novel_source", "novel_bible", "reference", "copy", "parameters"].includes(fromNode.type)) {
        return "分镜审稿与出图仅接收本章原文、角色与场景设定、参考图、参数或文案节点";
      }
    } else if (toNode.type === "novel_video") {
      if (fromNode.type !== "novel_director") return "漫剧视频合成节点仅接收「分镜审稿与出图」节点";
    } else if (fromNode.type === "novel_book" || fromNode.type === "novel_source" || fromNode.type === "novel_bible" || fromNode.type === "novel_director" || fromNode.type === "novel_video") {
      if (fromNode.type === "novel_book") return "小说导入与管理节点请连接到「本章原文与分集」节点";
      if (fromNode.type === "novel_source") return "本章原文节点只能连到「角色与场景设定」或「分镜审稿与出图」";
      if (fromNode.type === "novel_bible") return "角色与场景设定节点只能连到「分镜审稿与出图」";
      if (fromNode.type === "novel_director") return "分镜审稿与出图请连接到「漫剧视频合成」节点";
      return "漫剧视频合成节点已是流水线终点";
    } else if (toNode.type === "device_mockup") {
      if (fromNode.type !== "output" && fromNode.type !== "reference") {
        return "多设备样机节点只接收「批量出图」或「参考图」节点";
      }
    } else if (fromNode.type === "device_mockup") {
      if (toNode.type !== "post") {
        return "多设备样机节点可连接到「笔记」节点作为展示首图";
      }
    } else if (toNode.type === "custom_node") {
      if (!["parameters", "parameter", "reference", "output", "copy", "combine", "custom_node"].includes(fromNode.type)) {
        return "自定义节点仅接收参数、参考图、出图、文案或自定义节点";
      }
    } else if (fromNode.type === "custom_node") {
      if (!["parameters", "output", "copy", "post", "combine", "custom_node"].includes(toNode.type)) {
        return "自定义节点可连接到参数、批量出图、文案、笔记或下游自定义节点";
      }
    } else if (toNode.type === "post") {
      if (!["output", "copy", "device_mockup", "custom_node"].includes(fromNode.type)) return "笔记节点只接收「批量出图」「多设备样机」「文案生成」或「自定义」节点";
      if (fromNode.type === "copy" && state.graph.edges.some((e) => e.to === toId && state.graph.nodes.find((n) => n.id === e.from)?.type === "copy")) {
        return "一个笔记节点只能连接一个文案节点";
      }
    } else if (toNode.type === "reference") {
      if (fromNode.type !== "output") return "参考图节点的左侧输入圆点仅接收上游「批量出图」节点的成品图";
    } else if (fromNode.type === "output" || fromNode.type === "copy" || fromNode.type === "post" || toNode.type === "parameter" || toNode.type === "parameters" || toNode.type === "persona") {
      return fromNode.type === "output"
        ? "出图节点的结果可连到「多设备样机」「笔记」「自定义节点」或下游「参考图」节点"
        : fromNode.type === "copy"
        ? "文案节点的结果可连到「笔记」或「自定义节点」"
        : "只能从上游输出圆点连接到下游输入圆点";
    }
    if (state.graph.edges.some((e) => e.from === fromId && e.to === toId)) return "连线已存在";
    // Cycle detection
    const stack = [toId];
    const seen = new Set();
    while (stack.length) {
      const cur = stack.pop();
      if (cur === fromId) return "连线会形成闭环";
      if (seen.has(cur)) continue;
      seen.add(cur);
      state.graph.edges.filter((e) => e.from === cur).forEach((e) => stack.push(e.to));
    }
    return "";
  }

  function findMountedCardEl(nodeId) {
    const target = String(nodeId || "");
    if (!target) return null;
    for (const child of nodesLayer.children) {
      if (child.dataset?.card === target) return child;
    }
    return null;
  }

  function portPosition(nodeId, direction) {
    const card = findMountedCardEl(nodeId);
    const port = card?.querySelector(`[data-port="${direction}"]`);
    if (port && card) {
      return {
        x: card.offsetLeft + port.offsetLeft + port.offsetWidth / 2,
        y: card.offsetTop + port.offsetTop + port.offsetHeight / 2,
      };
    }
    const n = state.graph.nodes.find((x) => x.id === nodeId);
    if (!n) return { x: 0, y: 0 };
    const w = defaultNodeWidth(n.type);
    return { x: (n.x || 0) + (direction === "out" ? w : 0), y: (n.y || 0) + 60 };
  }

  function drawPreviewWire() {
    if (previewWireEl) {
      previewWireEl.remove();
      previewWireEl = null;
    }
    const activeWire = dragWireState?.active
      ? { nodeId: dragWireState.nodeId || dragWireState.fromId, direction: dragWireState.direction || "out", curX: dragWireState.curX, curY: dragWireState.curY }
      : pendingWirePreview;
    if (!activeWire) return;
    const isOut = activeWire.direction !== "in";
    const anchor = portPosition(activeWire.nodeId, isOut ? "out" : "in");
    const a = isOut ? anchor : { x: activeWire.curX, y: activeWire.curY };
    const b = isOut ? { x: activeWire.curX, y: activeWire.curY } : anchor;
    const bend = Math.max(45, Math.abs(b.x - a.x) * 0.45);
    const d = `M ${a.x} ${a.y} C ${a.x + bend} ${a.y}, ${b.x - bend} ${b.y}, ${b.x} ${b.y}`;
    previewWireEl = document.createElementNS(svgNS, "path");
    previewWireEl.setAttribute("class", "pc-wire-preview");
    previewWireEl.setAttribute("d", d);
    edgeSvg.appendChild(previewWireEl);
  }

  function drawEdges() {
    while (edgeSvg.firstChild) edgeSvg.removeChild(edgeSvg.firstChild);
    previewWireEl = null;
    for (const edge of state.graph.edges) {
      const fromCard = findMountedCardEl(edge.from);
      const toCard = findMountedCardEl(edge.to);
      if (!fromCard || !toCard) continue;
      const a = portPosition(edge.from, "out");
      const b = portPosition(edge.to, "in");
      const bend = Math.max(45, Math.abs(b.x - a.x) * 0.45);
      const d = `M ${a.x} ${a.y} C ${a.x + bend} ${a.y}, ${b.x - bend} ${b.y}, ${b.x} ${b.y}`;
      const g = document.createElementNS(svgNS, "g");
      const toExec = toCard.classList.contains("is-comfy-executing");
      const fromDone = fromCard.classList.contains("is-comfy-done") || fromCard.classList.contains("is-comfy-executing");
      const flowBadge = novelPromo?.getEdgeFlowBadge ? novelPromo.getEdgeFlowBadge(edge) : null;
      g.setAttribute(
        "class",
        "pc-wire"
          + (state.selectedEdgeId === edge.id ? " is-selected" : "")
          + (flowBadge?.isBatch ? " is-batch-queue" : "")
          + (toExec ? " is-comfy-flowing" : (fromDone ? " is-comfy-done" : ""))
      );
      if (edge.id) g.setAttribute("data-edge-id", edge.id);
      const line = document.createElementNS(svgNS, "path");
      line.setAttribute("class", "pc-wire-line");
      line.setAttribute("d", d);
      const hit = document.createElementNS(svgNS, "path");
      hit.setAttribute("class", "pc-wire-hit");
      hit.setAttribute("d", d);
      hit.addEventListener("click", (e) => {
        e.stopPropagation();
        state.selectedEdgeId = state.selectedEdgeId === edge.id ? "" : edge.id;
        drawEdges();
      });
      g.append(line, hit);
      if (flowBadge?.label) {
        const mx = (a.x + b.x) / 2;
        const my = (a.y + b.y) / 2;
        const bg = document.createElementNS(svgNS, "g");
        bg.setAttribute("class", "pc-wire-badge");
        bg.setAttribute("transform", `translate(${mx.toFixed(1)}, ${my.toFixed(1)})`);
        const lblText = String(flowBadge.label);
        const pillW = Math.max(76, Math.min(168, [...lblText].length * 10 + 18));
        const rect = document.createElementNS(svgNS, "rect");
        rect.setAttribute("class", "pc-wire-badge-rect" + (flowBadge.isRunning ? " is-running" : ""));
        rect.setAttribute("x", String(-pillW / 2));
        rect.setAttribute("y", "-10.5");
        rect.setAttribute("width", String(pillW));
        rect.setAttribute("height", "21");
        rect.setAttribute("rx", "10.5");
        const txt = document.createElementNS(svgNS, "text");
        txt.setAttribute("class", "pc-wire-badge-text" + (flowBadge.isRunning ? " is-running" : ""));
        txt.setAttribute("x", "0");
        txt.setAttribute("y", "0.5");
        txt.textContent = lblText;
        bg.append(rect, txt);
        g.appendChild(bg);
      }
      edgeSvg.appendChild(g);
    }
    drawPreviewWire();
    edgeActionsBar.hidden = !state.selectedEdgeId;
  }

  function updatePortsHighlight() {
    const activeDir = dragWireState?.active
      ? (dragWireState.direction || "out")
      : (pendingWirePreview ? pendingWirePreview.direction : "out");
    const activeNode = dragWireState?.active
      ? (dragWireState.nodeId || dragWireState.fromId)
      : (pendingWirePreview ? pendingWirePreview.nodeId : state.connectFrom);
    nodesLayer.querySelectorAll("[data-port]").forEach((p) => {
      const nid = p.dataset.node;
      const dir = p.dataset.port;
      p.setAttribute("aria-pressed", String(dir === activeDir && activeNode === nid));
      const available = activeDir === "out"
        ? Boolean(activeNode && dir === "in" && !canConnect(activeNode, nid))
        : Boolean(activeNode && dir === "out" && !canConnect(nid, activeNode));
      p.classList.toggle("is-available", available);
    });
  }

  function findSnappedPort(clientX, clientY, sourceId, targetDir) {
    const canLink = (nid) => (targetDir === "in" ? !canConnect(sourceId, nid) : !canConnect(nid, sourceId));
    const sel = `[data-port="${targetDir}"]`;
    const direct = document.elementFromPoint(clientX, clientY)?.closest?.(sel);
    if (direct && direct.dataset.node && canLink(direct.dataset.node)) {
      return direct.dataset.node;
    }
    let bestId = "";
    let bestDist = 28;
    nodesLayer.querySelectorAll(sel).forEach((p) => {
      const nid = p.dataset.node;
      if (!nid || !canLink(nid)) return;
      const r = p.getBoundingClientRect();
      const cx = r.left + r.width / 2;
      const cy = r.top + r.height / 2;
      const dist = Math.hypot(clientX - cx, clientY - cy);
      if (dist < bestDist) {
        bestDist = dist;
        bestId = nid;
      }
    });
    return bestId;
  }

  function findSnappedInPort(clientX, clientY, fromId) {
    return findSnappedPort(clientX, clientY, fromId, "in");
  }

  // ==================== Shared Reference List Editor (with Roles & Purpose Note) ====================
  function openImageLightbox(imgPath, titleText, extraActions = []) {
    openMediaLightbox({
      items: [{ path: imgPath, title: titleText || "大图预览" }],
      index: 0,
      title: titleText || "大图预览",
      extraActions,
    });
  }

  function classifyImageFailure(rawErr) {
    const s = String(rawErr || "").trim();
    const low = s.toLowerCase();
    if (/safety|policy|moderation|content.?filter|violat|blocked|rejected|安全|违规|规则|敏感|审核|拦截/.test(low)) {
      return {
        shortTag: "安全拦截",
        title: "🛡 提示词触发了模型内容安全审核",
        tip: "部分生图模型（尤其是 GPT 系列）对特定人物、真实品牌或敏感描述较严格。建议直接在下方微调提示词，或切换其他生图模型单张重试。",
      };
    }
    if (/余额|不足|credit|quota|insufficient|402/.test(low)) {
      return {
        shortTag: "额度不足",
        title: "💳 账户余额或模型额度不足",
        tip: "请先充值或切换至其他可用/自配模型后再重试这张图片。",
      };
    }
    if (/429|rate.?limit|busy|too many|繁忙|限流|并发/.test(low)) {
      return {
        shortTag: "上游繁忙",
        title: "⏳ 生图接口当前并发繁忙",
        tip: "属于临时限流，直接点「仅重试这张」或切换到其他模型即可。",
      };
    }
    if (/timeout|deadline|eof|connection|502|503|504|network|超时|网络/.test(low)) {
      return {
        shortTag: "网络超时",
        title: "🌐 网络波动或上游响应超时",
        tip: "通常是短暂网络抖动，直接点「仅重试这张」即可恢复。",
      };
    }
    return {
      shortTag: "生成失败",
      title: "⚠ 单张图片生成失败",
      tip: "可检查下方报错详情与提示词后单张重试，必要时切换其他生图模型。",
    };
  }

  function parseImageMetaObj(im) {
    if (!im || !im.meta) return {};
    if (typeof im.meta === "object") return im.meta;
    try {
      const parsed = JSON.parse(String(im.meta));
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch {
      return {};
    }
  }

  async function refreshRunInCanvas(runId) {
    if (!runId) return;
    try {
      const detail = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
      if (detail?.run) {
        upsertRun(detail.run);
        renderWorkspace();
        schedulePostSync();
      }
    } catch {}
  }

  function openCanvasImageInspectModal(runObj, im, sourceNode = null) {
    if (!im || !im.id) return;
    const isFailed = im.status === "failed" || im.status === "canceled";
    const isDone = im.status === "done";
    const isBusy = im.status === "queued" || im.status === "running";
    const meta = parseImageMetaObj(im);
    const siteBody = (meta.siteBody && typeof meta.siteBody === "object") ? meta.siteBody : null;
    let runRecipe = {};
    if (runObj?.recipe) {
      if (typeof runObj.recipe === "object") runRecipe = runObj.recipe;
      else {
        try { runRecipe = JSON.parse(String(runObj.recipe)) || {}; } catch {}
      }
    }
    const style1Code = String(siteBody?.style1 || runRecipe?.style || runRecipe?.style1 || runRecipe?.styleIds?.[0] || "").trim();
    const style2Code = String(siteBody?.style2 || runRecipe?.style2 || runRecipe?.styleIds?.[1] || "").trim();
    const layoutCode = String(siteBody?.layout || runRecipe?.layout || runRecipe?.layoutId || "").trim();
    const lookupStyleLabel = (code) => {
      if (!code) return "";
      const obj = catalog.styles.find((s) => String(s.number || "").toUpperCase() === code.toUpperCase());
      const nm = obj ? resourceName(obj) : "";
      return nm && nm !== code ? `${code} ${nm}` : code;
    };
    const lookupLayoutLabel = (code) => {
      if (!code) return "";
      const obj = catalog.layouts.find((l) => String(resourceId(l) || "").toUpperCase() === code.toUpperCase());
      const nm = obj ? resourceName(obj) : "";
      return nm && nm !== code ? `${code} ${nm}` : code;
    };

    const isCloudComposed = Boolean(siteBody && !siteBody.promptFromSkill && (style1Code || layoutCode));
    const origModelRef = String(meta.modelRef || state.modelRef || modRes.defaultModel || "").trim();
    const origPrompt = isCloudComposed
      ? String(siteBody?.theme || im.theme || im.prompt || meta.prompt || "").trim()
      : String(im.prompt || meta.prompt || siteBody?.prompt || "").trim();
    const imgIdx = Math.max(0, (runObj?.images || []).findIndex((x) => x.id === im.id));
    const diag = classifyImageFailure(im.error);

    const promptTa = el("textarea", {
      class: "textarea pc-img-inspect-prompt",
      rows: isCloudComposed ? "5" : "8",
      placeholder: isCloudComposed
        ? "这里展示本张图片的主题内容；修改后云端仍会自动结合上方画风与图型完整拼接提示词…"
        : "这里展示本次生图使用的完整拼接提示词，可直接修改后单张重试…",
      "aria-label": isCloudComposed ? "本张主题内容" : "单图最终生图提示词",
    });
    promptTa.value = origPrompt;

    const charHint = el("span", { class: "muted mono", style: { fontSize: "11px" } }, `${[...origPrompt].length} 字`);
    promptTa.addEventListener("input", () => {
      const len = [...promptTa.value].length;
      const edited = promptTa.value.trim() !== origPrompt;
      charHint.textContent = edited ? `${len} 字 · 已修改` : `${len} 字`;
    });

    const modelSel = buildGroupedModelSelect(modRes, origModelRef);
    modelSel.className = "input";
    modelSel.style.cssText = "flex:1;min-width:180px;font-size:12.5px;";
    modelSel.setAttribute("aria-label", "单张重试所用生图模型");
    if (origModelRef && !Array.from(modelSel.options || []).some((o) => o.value === origModelRef)) {
      modelSel.insertBefore(el("option", { value: origModelRef }, `原模型 (${origModelRef})`), modelSel.firstChild);
      modelSel.value = origModelRef;
    }

    const diagBox = isFailed
      ? el("div", { class: "pc-img-diag-box" },
          el("div", { class: "pc-img-diag-title" }, diag.title),
          el("div", { class: "pc-img-diag-tip" }, diag.tip),
          im.error ? el("div", { class: "pc-img-diag-raw" }, im.error) : null
        )
      : el("div", { class: "pc-img-diag-box is-done" },
          el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
            (im.thumb || im.path)
              ? el("img", {
                  src: localImg(im.thumb || im.path),
                  alt: im.theme || "成品预览",
                  style: { width: "54px", height: "54px", borderRadius: "7px", objectFit: "cover", border: "1px solid var(--line)", flexShrink: "0" },
                })
              : null,
            el("div", { class: "col", style: { gap: "3px", minWidth: "0" } },
              el("div", { class: "pc-img-diag-title" }, isDone ? `第 ${imgIdx + 1} 张成品 · 配方检查与单张重绘` : `第 ${imgIdx + 1} 张正在排队/绘制中`),
              el("div", { class: "pc-img-diag-tip" }, isDone
                ? (isCloudComposed
                    ? "当前使用云端受保护画风/图型，修改下方主题或切换官网模型即可仅重绘这一张，云端会自动保留画风与图型拼接。"
                    : "可直接修改下方完整提示词或切换模型，仅重绘这一张（不影响批次内其他成品图）。")
                : "当前图片正在队列或绘制中，完成后会自动刷新到画布。")
            )
          )
        );

    const metaRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
      el("span", { class: "badge badge-accent mono" }, `#${imgIdx + 1}`),
      style1Code ? el("span", { class: "badge badge-accent" }, `🎨 画风：${lookupStyleLabel(style1Code)}`) : null,
      style2Code ? el("span", { class: "badge" }, `＋ 融合：${lookupStyleLabel(style2Code)}`) : null,
      layoutCode ? el("span", { class: "badge" }, `📐 图型：${lookupLayoutLabel(layoutCode)}`) : null,
      meta.ratio ? el("span", { class: "badge mono" }, `比例 ${meta.ratio}`) : null,
      meta.resolution ? el("span", { class: "badge mono" }, String(meta.resolution).toUpperCase()) : null,
      origModelRef ? el("span", { class: "badge mono" }, origModelRef.replace(/^site:/, "")) : null
    );

    const cloudNotice = isCloudComposed
      ? el("div", {
          class: "badge badge-warn",
          style: { whiteSpace: "normal", lineHeight: "1.5", fontSize: "11.5px", padding: "6px 9px" },
        }, "☁ 提示词由云端自动拼接：当前选用了受保护画风或图型，本地不展示明文特征词；此处显示并编辑的是「本张主题内容」，重绘时云端会自动结合上方画风与图型完整拼接。")
      : null;

    const body = el("div", { class: "col", style: { gap: "10px" } },
      diagBox,
      metaRow,
      cloudNotice,
      el("div", { class: "col", style: { gap: "5px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
          el("strong", { style: { fontSize: "12.5px" } },
            isCloudComposed
              ? "本张主题内容（云端自动结合画风/图型拼接）"
              : "最终生图提示词（已含画风/图型拼接，可直接修改）"
          ),
          charHint
        ),
        promptTa
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px", whiteSpace: "nowrap" } }, "重试模型"),
        modelSel
      )
    );

    const retryBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: isBusy,
      onClick: async () => {
        const nextPrompt = promptTa.value.trim();
        const nextModel = String(modelSel.value || "").trim();
        const payload = {};
        if (nextPrompt) payload.prompt = nextPrompt;
        if (nextModel && nextModel !== origModelRef) payload.modelRef = nextModel;
        if (isDone) payload.allowRedraw = true;
        retryBtn.disabled = true;
        retryBtn.textContent = "⏳ 正在入队…";
        try {
          await api("POST", `/api/images/${encodeURIComponent(im.id)}/retry`, payload);
          closeModal();
          toast(isDone ? `已开始重绘第 ${imgIdx + 1} 张` : `已将第 ${imgIdx + 1} 张重新加入生成队列`);
          void refreshRunInCanvas(runObj?.id || im.runId || sourceNode?.runId);
        } catch (err) {
          retryBtn.disabled = false;
          retryBtn.textContent = isDone ? "↻ 改词重绘这张" : "↻ 仅重试这张";
          if (maybeHandleGenerationPermissionError(err, {
            stacked: true,
            styles: catalog?.styles || [],
            layouts: catalog?.layouts || [],
            actionLabel: isDone ? "改词重绘这张" : "重试这张",
            onRetry: () => { retryBtn.click(); },
          })) return;
          toast(err.message || "重试失败");
        }
      },
    }, isBusy ? "绘制中…" : (isDone ? "↻ 改词重绘这张" : "↻ 仅重试这张"));

    const footerBtns = [
      runObj?.id ? el("button", {
        type: "button",
        class: "btn",
        style: { marginRight: "auto" },
        onClick: () => { closeModal(); ctx.go("works", { openRun: runObj.id }); },
      }, "在「作品」中查看 →") : null,
      el("button", {
        type: "button",
        class: "btn",
        onClick: async () => {
          const text = promptTa.value.trim();
          if (!text) { toast("提示词为空"); return; }
          await copyText(text);
          inkFeedback("已复制提示词", { icon: "copy" });
        },
      }, "📋 复制提示词"),
      retryBtn,
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ].filter(Boolean);

    showModal(
      isFailed ? `第 ${imgIdx + 1} 张失败诊断与单图重试` : `第 ${imgIdx + 1} 张提示词与重绘`,
      body,
      footerBtns,
      { className: "modal-wide" }
    );
  }

  async function retryAllFailedInRun(nodeRun) {
    const failed = (nodeRun?.images || []).filter((im) => im.status === "failed" || im.status === "canceled");
    if (!failed.length) {
      toast("当前没有失败项");
      return;
    }
    let okCnt = 0;
    let lastErr = "";
    for (const im of failed) {
      try {
        await api("POST", `/api/images/${encodeURIComponent(im.id)}/retry`, {});
        okCnt++;
      } catch (err) {
        if (maybeHandleGenerationPermissionError(err, {
          stacked: true,
          styles: catalog?.styles || [],
          layouts: catalog?.layouts || [],
          actionLabel: "重试失败图片",
          onRetry: () => { void retryAllFailedInRun(nodeRun); },
        })) break;
        lastErr = err.message || "重试失败";
      }
    }
    if (okCnt > 0) {
      toast(`已将 ${okCnt} 张失败图片重新加入生成队列`);
      void refreshRunInCanvas(nodeRun.id);
    } else if (lastErr) {
      toast(lastErr);
    }
  }

  function syncRenamedImagePathInCanvas(res) {
    if (!res?.oldPath || !res?.newPath) return;
    const oldLow = String(res.oldPath).toLowerCase();
    const matchPath = (p) => String(p || "").toLowerCase() === oldLow;
    const replaceThumb = (t) => {
      if (res.newThumbPath && res.oldThumbPath && String(t || "").toLowerCase() === String(res.oldThumbPath).toLowerCase()) {
        return res.newThumbPath;
      }
      if (matchPath(t)) return res.newPath;
      return t;
    };

    for (const runObj of state.runsById.values()) {
      if (!runObj || !Array.isArray(runObj.images)) continue;
      for (const im of runObj.images) {
        if (matchPath(im.path)) {
          im.path = res.newPath;
          im.thumb = res.newThumbPath || replaceThumb(im.thumb);
        } else if (im.thumb) {
          im.thumb = replaceThumb(im.thumb);
        }
      }
    }

    for (const n of state.graph?.nodes || []) {
      if (Array.isArray(n.refs)) {
        for (const r of n.refs) {
          if (r && matchPath(r.path)) r.path = res.newPath;
        }
      }
      if (Array.isArray(n.themeRefs)) {
        for (const grp of n.themeRefs) {
          if (!Array.isArray(grp)) continue;
          for (const r of grp) {
            if (r && matchPath(r.path)) r.path = res.newPath;
          }
        }
      }
      if (n.sheet && Array.isArray(n.sheet.rows)) {
        for (const row of n.sheet.rows) {
          if (matchPath(row.activeImagePath)) {
            row.activeImagePath = res.newPath;
            row.activeThumbPath = res.newThumbPath || replaceThumb(row.activeThumbPath);
            if (res.baseName) row.fileName = res.baseName;
          }
          if (Array.isArray(row.history)) {
            for (const h of row.history) {
              if (matchPath(h.path)) {
                h.path = res.newPath;
                h.thumb = res.newThumbPath || replaceThumb(h.thumb);
              }
            }
          }
        }
      }
    }
    recordEdit(true);
  }

  function openRunImageLightbox(runObj, clickedIm, sourceNode = null) {
    const doneImgs = (runObj?.images || []).filter((x) => x.status === "done" && (x.path || x.thumb));
    const list = doneImgs.length ? doneImgs : [clickedIm].filter(Boolean);
    const startIdx = Math.max(0, list.findIndex((x) => (clickedIm?.id && x.id === clickedIm.id) || (clickedIm?.path && x.path === clickedIm.path)));
    openMediaLightbox({
      items: list.map((x, idx) => ({
        path: x.path || x.thumb,
        thumb: x.thumb || x.path,
        title: x.theme || `${runObj?.title || "画布生成图"} #${idx + 1}`,
        width: x.width || 0,
        height: x.height || 0,
        imageId: x.id || "",
        runId: runObj?.id || "",
        raw: x,
      })),
      index: startIdx,
      title: runObj?.title || "成品预览",
      onRenamed: (res) => syncRenamedImagePathInCanvas(res),
      extraActions: (cur, close) => [
        cur?.raw ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { close(); openCanvasImageInspectModal(runObj, cur.raw, sourceNode); },
        }, "✎ 查看提示词 / 改词重绘") : null,
        cur?.raw ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { close(); promoteImageToReferenceNode(cur.raw, sourceNode); },
        }, "🔁 设为参考图节点") : null,
      ],
    });
  }

  function openRefPickerForList(currentList, { defaultRole = "", defaultNote = "", title = "选择画布参考图", onPicked } = {}) {
    const existing = normalizeRefList(currentList, defaultRole, defaultNote);
    const prevByPath = new Map(existing.map((r) => [r.path, r]));
    openReferencePickerModal({
      currentRefs: existing.map((r) => r.path),
      maxCount: MAX_REF_IMAGES,
      title,
      stacked: isMainModalOpen(),
      onConfirm: (nextPaths, nextMeta) => {
        const metaByPath = new Map((nextMeta || []).map((m) => [m.localPath, m]));
        const merged = (nextPaths || []).map((p) => {
          const prev = prevByPath.get(p);
          const m = metaByPath.get(p);
          if (prev) return { ...prev, label: prev.label || m?.label || "" };
          return {
            path: p,
            label: m?.label || p.split(/[\\/]/).pop() || "参考图",
            role: defaultRole || "角色长相",
            note: defaultNote || "",
            source: m?.source || "upload",
            galleryId: m?.galleryId || "",
            itemId: m?.itemId || "",
            variant: m?.variant || "",
            assetId: m?.assetId || "",
          };
        });
        onPicked(merged);
      },
    });
  }

  function renderReferenceItemsEditor(refList, { defaultRole = "", defaultNote = "", onChange, emptyText = "点击选择参考图（本地上传 / 粘贴 / 资产库 / 作品 / 灵感库）" } = {}) {
    const listWrap = el("div", { class: "pc-ref-list" });
    const items = normalizeRefList(refList, defaultRole, defaultNote);

    if (!items.length) {
      listWrap.appendChild(el("button", {
        type: "button",
        class: "pc-ref-drop-hint",
        onClick: () => openRefPickerForList(items, {
          defaultRole,
          defaultNote,
          onPicked: (next) => onChange(next, true),
        }),
      }, `🖼️ ${emptyText}`));
      return listWrap;
    }

    items.forEach((item, idx) => {
      const rolePills = el("div", { class: "pc-ref-roles", role: "group", "aria-label": `参考图 ${idx + 1} 作用` },
        ...REF_ROLES.map((rk) => el("button", {
          type: "button",
          class: "pc-ref-role-pill",
          "aria-pressed": String((item.role || "") === rk),
          onClick: () => {
            const next = items.map((x, j) => (j === idx ? { ...x, role: x.role === rk ? "" : rk } : x));
            onChange(next, true);
          },
        }, rk))
      );

      const noteIn = el("input", {
        type: "text",
        class: "input pc-ref-note-in",
        value: item.note || "",
        placeholder: item.role === "角色长相"
          ? "说明作用：如保留五官发型，衣服按主题重画…"
          : item.role === "构图姿势"
          ? "说明作用：如只参考动作机位，不照搬背景…"
          : "用一句话描述这张参考图的作用（选填）…",
        "aria-label": `参考图 ${idx + 1} 作用说明`,
      });
      noteIn.addEventListener("input", () => {
        items[idx].note = noteIn.value;
        onChange(items, false);
      });

      listWrap.appendChild(el("div", { class: "pc-ref-item" },
        el("div", { class: "pc-ref-item-top" },
          el("div", {
            class: "pc-ref-thumb",
            title: "点击查看大图",
            onClick: () => openImageLightbox(item.path, item.label || `参考图 ${idx + 1}`),
          },
            bindLocalImgFallback(el("img", { src: localImg(item.path), alt: item.label || `参考图 ${idx + 1}` }), { compact: true }),
            el("span", { class: "pc-ref-idx-badge" }, `图${idx + 1}`)
          ),
          el("div", { class: "pc-ref-item-meta" },
            el("div", { class: "pc-ref-item-head" },
              el("span", { class: "pc-ref-item-name", title: item.label || item.path }, item.label || `参考图 ${idx + 1}`),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "1px 6px", fontSize: "10.5px" },
                onClick: () => {
                  const next = items.filter((_, j) => j !== idx);
                  onChange(next, true);
                },
              }, "移除")
            ),
            rolePills
          )
        ),
        noteIn
      ));
    });

    if (items.length < MAX_REF_IMAGES) {
      listWrap.appendChild(el("button", {
        type: "button",
        class: "pc-add-candidate",
        onClick: () => openRefPickerForList(items, {
          defaultRole,
          defaultNote,
          onPicked: (next) => onChange(next, true),
        }),
      }, `＋ 添加/更换参考图 (${items.length}/${MAX_REF_IMAGES})`));
    }

    return listWrap;
  }

  // ==================== Apply My Recipe Dialog ====================
  function openApplyRecipeModal(paramsNode) {
    if (!recipes.length) {
      toast("暂无已保存的「我的配方」，可先在画廊/生图页保存常用配方");
      return;
    }
    const list = el("div", { class: "col", style: { gap: "8px", maxHeight: "56vh", overflowY: "auto" } });
    recipes.forEach((rec) => {
      const s1 = rec.styleIds?.[0] || rec.style || "";
      const s2 = rec.styleIds?.[1] || rec.style2 || "";
      const stObj = catalog.styles.find((s) => s.number === s1);
      const summary = [s1 && (s2 ? `${s1}+${s2}` : s1), rec.layoutId || rec.layout, rec.ratio, rec.colorId || rec.color].filter(Boolean).join(" · ");
      list.appendChild(el("button", {
        type: "button",
        class: "card row",
        style: { justifyContent: "space-between", padding: "9px 12px", textAlign: "left", cursor: "pointer", gap: "10px" },
        onClick: () => {
          const order = new Set(paramsNode.fieldOrder || Object.keys(paramsNode.fields || {}));
          if (s1) {
            paramsNode.fields.style1 = [s2 ? { style1: s1, style2: s2 } : s1];
            order.add("style1");
          }
          if (rec.layoutId || rec.layout) {
            paramsNode.fields.layout = [rec.layoutId || rec.layout];
            order.add("layout");
          }
          if (rec.ratio) {
            paramsNode.fields.ratio = [rec.ratio];
            order.add("ratio");
          }
          if (rec.colorId || rec.color) {
            paramsNode.fields.colors = [[rec.colorId || rec.color]];
            order.add("colors");
          }
          if (rec.toneId || rec.tone) {
            paramsNode.fields.tones = [[rec.toneId || rec.tone]];
            order.add("tones");
          }
          paramsNode.fieldOrder = Array.from(order);
          closeModal();
          recordEdit(true);
          pulseAnchor();
        },
      },
      el("div", { class: "row", style: { gap: "10px", minWidth: "0" } },
        stObj?.image ? el("img", { src: packImg(stObj.image), alt: "", style: { width: "36px", height: "36px", borderRadius: "6px", objectFit: "cover" } }) : null,
        el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
          el("strong", null, rec.name || "未命名配方"),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, summary || "画风配方")
        )
      ),
      el("span", { class: "badge badge-accent" }, "套用")));
    });
    showModal("套用我的配方", list, [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")]);
  }

  const refPortraitBusyIds = new Set();
  const expandedRefCandIds = new Set();

  function inferCanvasPrimaryStyleCode() {
    const nodes = state.graph?.nodes || [];
    for (const n of nodes) {
      if (n.type === "parameters" && Array.isArray(n.fields?.style1) && n.fields.style1.length) {
        const first = n.fields.style1[0];
        const code = typeof first === "string" ? first : (first?.primary || "");
        if (String(code).trim()) return String(code).trim();
      }
      if ((n.type === "batch_runner" || n.type === "novel_director") && String(n.style1 || "").trim()) {
        return String(n.style1).trim();
      }
      if (n.type === "novel_bible" && String(n.style || "").trim()) {
        return String(n.style).trim();
      }
    }
    return state.fallbackStyle || randomFreeStyleCode(catalog?.styles) || "FA-002";
  }

  function extractCharacterShortName(refNode) {
    const cleanedTitle = String(refNode?.title || "固定角色")
      .replace(/^(?:第\s*\d+\s*步|\d+)\s*[·.、:\s]*/, "")
      .replace(/(?:角色|形象|人物)?(?:参考图|定妆照|定妆)$/, "")
      .trim();
    const quotedMatch = cleanedTitle.match(/[「『《“"']([^」』》”"']{1,16})[」』》”"']/);
    return (quotedMatch ? quotedMatch[1] : cleanedTitle.replace(/^IP\s*/i, "").replace(/角色$/, "")).trim() || "固定角色";
  }

  function resolveRefPortraitView(refNode) {
    const pv = String(refNode?.portraitView || "").trim();
    if (["three_view", "four_view", "full_body", "headshot"].includes(pv)) return pv;
    const pr = String(refNode?.portraitRatio || "").trim();
    if (pr === "1:1") return "headshot";
    if (pr === "3:4") return "full_body";
    return "three_view";
  }

  const CASTING_ATTR_KEYS = new Set([
    "外貌", "外观", "发型", "发色", "头发", "五官", "脸型", "眼睛", "眼神", "神态",
    "表情", "气质", "风格", "画风", "穿搭", "服装", "服饰", "衣着", "衣服", "上衣",
    "下装", "鞋帽", "配色", "颜色", "色彩", "配饰", "饰品", "道具", "物品", "年龄",
    "性别", "身高", "体型", "身材", "体态", "职业", "身份", "性格", "特点", "特征",
    "背景", "场景", "环境", "动作", "姿势", "姿态", "视角", "镜头", "构图", "光影",
    "色调", "氛围", "质感", "材质", "细节", "备注", "要求", "注意", "说明", "补充",
    "提示", "禁止", "避免", "正面", "侧面", "背面", "左侧", "右侧", "头像", "全身",
    "半身", "三视图", "四视图", "主题", "文案", "标题", "正文", "标签", "作用", "用途",
    "角色长相", "核心特征", "标志穿搭", "标志服饰", "外貌特征", "核心穿搭", "整体风格", "角色设定",
  ]);
  const CASTING_SHARED_PREFIXES = [
    "两人均", "两人都", "两人", "二人均", "二人都", "二人",
    "双方均", "双方", "两者", "三人均", "三人都", "三人",
    "他们均", "他们都", "他们", "她们均", "她们都", "她们",
    "全员均", "全员都", "全员", "整体均", "整体上", "整体", "共同",
  ];

  // Mirrors backend parseMultiCharacterCastingNote (#639) to catch 2-6 labeled
  // characters packed into a single casting node without false positives on attribute lists.
  function parseMultiCharacterCastingNote(note) {
    const trimmed = String(note || "").trim();
    if (!trimmed || (!trimmed.includes("：") && !trimmed.includes(":"))) return [];
    const lines = trimmed
      .replace(/\r\n?/g, "\n")
      .replace(/[；;]/g, "\n")
      .replace(/([。！!？?])\s*/g, "$1\n")
      .split("\n");
    const entries = [];
    const shared = [];
    const seen = new Set();
    for (const line of lines) {
      const seg = line.replace(/^\s*(?:\d+\s*[.、)）]|[-•·*])\s*/, "").trim();
      if (!seg) continue;
      const m = seg.match(/^([^：:]{1,16}?)[：:]\s*(.+)$/);
      if (m) {
        const rawLabel = m[1].replace(/^\s*(?:\d+\s*[.、)）]|[-•·*])\s*/, "").trim();
        const qm = rawLabel.match(/[「『《“"（(]([^」』》”"）)]{1,10})[」』》”"）)]/);
        let label = (qm && qm[1].trim() && !CASTING_ATTR_KEYS.has(qm[1].trim()))
          ? qm[1].trim()
          : rawLabel.replace(/^[「」『』《》“”"'()（）[\]【】\s]+|[「」『』《》“”"'()（）[\]【】\s]+$/g, "");
        if (label && !CASTING_ATTR_KEYS.has(label)) {
          const runes = [...label];
          const looksClause = /[，,。；;！？!?的了是在有和与]/.test(label) && runes.length > 4;
          const desc = m[2].trim().replace(/[。.;；]+$/, "");
          if (runes.length >= 1 && runes.length <= 10 && !looksClause && [...desc].length >= 4 && !seen.has(label)) {
            seen.add(label);
            entries.push({ name: label, desc });
            continue;
          }
        }
      }
      if (entries.length >= 2) {
        const cleanSeg = seg.replace(/[。.;；!！?？\s]+$/, "");
        const pref = CASTING_SHARED_PREFIXES.find((p) => cleanSeg.startsWith(p));
        if (pref) {
          const rest = cleanSeg.slice(pref.length).replace(/^[：:，,、\s]+/, "");
          if ([...rest].length >= 3) {
            shared.push(rest);
            continue;
          }
        }
      }
      if (entries.length > 0) {
        const clean = seg.replace(/[。.;；]+$/, "").trim();
        if (clean) entries[entries.length - 1].desc += `；${clean}`;
      }
    }
    if (entries.length < 2 || entries.length > 6) return [];
    if (shared.length > 0) {
      const suffix = shared.join("；");
      for (const e of entries) {
        if (!e.desc.includes(suffix)) e.desc += `；${suffix}`;
      }
    }
    return entries;
  }

  function splitMultiCharacterRefNodeInCanvas(refNode) {
    if (!refNode || !state.graph) return false;
    const chars = parseMultiCharacterCastingNote(refNode.defaultNote || "");
    if (chars.length < 2) {
      toast("未检测到可拆分的多角色描述（请用「女生：...；男生：...」格式）");
      return false;
    }
    const nodes = state.graph.nodes || [];
    const edges = state.graph.edges || [];
    const idx = nodes.findIndex((n) => n.id === refNode.id);
    if (idx < 0) return false;

    const usedIds = new Set(nodes.map((n) => n.id));
    const baseX = Number.isFinite(Number(refNode.x)) ? Number(refNode.x) : 36;
    const baseY = Number.isFinite(Number(refNode.y)) ? Number(refNode.y) : 52;
    const curView = resolveRefPortraitView(refNode);
    const nextView = curView === "four_view" ? "four_view" : "three_view";
    const stepY = 400;
    const extraHeight = (chars.length - 1) * stepY;

    // Shift nodes directly below this casting node downward so cards don't overlap.
    for (const n of nodes) {
      if (n.id === refNode.id) continue;
      if (Math.abs((Number(n.x) || 0) - baseX) < 280 && (Number(n.y) || 0) > baseY) {
        n.y = (Number(n.y) || 0) + extraHeight;
      }
    }

    const created = chars.map((ch, i) => {
      let cid = `${refNode.id}_${i + 1}`;
      for (let seq = 2; usedIds.has(cid); seq++) cid = `${refNode.id}_${i + 1}_${seq}`;
      usedIds.add(cid);
      return {
        id: cid,
        type: "reference",
        title: `第1步 · 「${ch.name}」角色定妆`,
        refMode: refNode.refMode === "variants" ? "variants" : "bundle",
        sourceMode: "generate",
        portraitRatio: "16:9",
        portraitView: nextView,
        portraitCount: Math.max(1, Math.min(6, Number(refNode.portraitCount || 1) || 1)),
        genRunId: "",
        genCandidates: [],
        defaultRole: "角色长相",
        defaultNote: ch.desc,
        refs: [],
        x: baseX,
        y: baseY + i * stepY,
      };
    });

    nodes.splice(idx, 1, ...created);

    const nextEdges = [];
    let eSeq = 1;
    for (const e of edges) {
      if (e.from !== refNode.id && e.to !== refNode.id) {
        nextEdges.push(e);
        continue;
      }
      const froms = e.from === refNode.id ? created.map((c) => c.id) : [e.from];
      const tos = e.to === refNode.id ? created.map((c) => c.id) : [e.to];
      for (const nf of froms) {
        for (const nt of tos) {
          nextEdges.push({ ...e, id: `${e.id || "e_split"}_${Date.now()}_${eSeq++}`, from: nf, to: nt });
        }
      }
    }
    state.graph.edges = nextEdges;
    recordEdit(true);
    updateStatusAndSummaries();
    focusCanvasNode(created[0].id);
    const viewLabel = nextView === "four_view" ? "四视图" : "三视图";
    toast(`✓ 已拆分为 ${created.length} 个独立角色${viewLabel}定妆节点（${chars.map((c) => c.name).join("、")}），已保留全部下游连线`);
    return true;
  }

  function focusCanvasNode(nodeId) {
    const target = (state.graph?.nodes || []).find((n) => n.id === nodeId);
    if (!target) return;
    state.selectedId = target.id;
    const board = scrollBoard;
    if (board && board.clientWidth > 0 && board.clientHeight > 0) {
      const sc = state.scale || 1;
      state.panX = Math.round(board.clientWidth * 0.35 - (target.x || 36) * sc);
      state.panY = Math.round(board.clientHeight * 0.22 - (target.y || 36) * sc);
      applyTransform();
    }
    renderWorkspace();
  }

  const STAGE1_GATE_PREF_KEY = "handraw_canvas_stage1_auto_mode";
  function readStage1GateMode() {
    try {
      return localStorage.getItem(STAGE1_GATE_PREF_KEY) === "auto" ? "auto" : "confirm";
    } catch {
      return "confirm";
    }
  }
  function writeStage1GateMode(mode) {
    try {
      localStorage.setItem(STAGE1_GATE_PREF_KEY, mode === "auto" ? "auto" : "confirm");
    } catch {}
  }

  function pendingStage1RefNodesFor(targetNodeId) {
    const visited = new Set();
    const pending = [];
    const walk = (nid) => {
      if (visited.has(nid)) return;
      visited.add(nid);
      const inEdges = (state.graph?.edges || []).filter((e) => e.to === nid);
      for (const edge of inEdges) {
        const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
        if (!src) continue;
        if (src.type === "reference") {
          const hasUpstreamOut = (state.graph?.edges || []).some((e) => e.to === src.id && (state.graph?.nodes || []).find((n) => n.id === e.from)?.type === "output");
          if ((src.sourceMode === "generate" || hasUpstreamOut) && !(src.refs || []).length) {
            pending.push(src);
          }
        } else if (src.type === "combine") {
          walk(src.id);
        }
      }
    };
    walk(targetNodeId);
    return pending;
  }

  async function waitForInFlightRefPortrait(refNode) {
    const startedAt = Date.now();
    while (refPortraitBusyIds.has(refNode.id) && Date.now() - startedAt < 185000) {
      if (!host.isConnected) return { ok: false, status: "aborted" };
      await new Promise((r) => setTimeout(r, 800));
    }
    const latest = (state.graph?.nodes || []).find((n) => n.id === refNode.id);
    if (latest && Array.isArray(latest.refs) && latest.refs.length > 0) {
      return { ok: true, status: "done", lockedPath: latest.refs[0].path, candidates: latest.genCandidates || [] };
    }
    return { ok: false, status: "failed" };
  }

  async function runInlineRefPortrait(refNode, confirmed = false, opts = {}) {
    if (!refNode) return { ok: false, status: "invalid" };
    if (refPortraitBusyIds.has(refNode.id)) {
      if (opts.fromAutoChain) {
        return await waitForInFlightRefPortrait(refNode);
      }
      toast("该角色的定妆照正在生成中，请稍候…");
      return { ok: false, status: "busy" };
    }
    const rawTitle = extractCharacterShortName(refNode);
    const anchor = String(refNode.defaultNote || "").trim();
    if (!anchor || /可补充外貌|可补充特征描述|可补充具体特征|具体外貌与穿搭锚点|角色五官发型与标志服饰锚点/.test(anchor)) {
      toast(`请先在「${refNode.title || rawTitle}」填写具体的角色外貌与穿搭描述（如发型、五官、服饰配色）`, "error");
      focusCanvasNode(refNode.id);
      const ta = findMountedCardEl(refNode.id)?.querySelector?.(".pc-ref-anchor-input");
      if (ta && typeof ta.focus === "function") ta.focus();
      return { ok: false, status: "invalid" };
    }
    const view = resolveRefPortraitView(refNode);
    const ratio = (view === "three_view" || view === "four_view") ? "16:9" : (view === "headshot" ? "1:1" : "3:4");
    if (!confirmed && !opts.skipMultiCharCheck) {
      const multi = parseMultiCharacterCastingNote(anchor);
      if (multi.length >= 2) {
        showModal(
          "检测到多个角色写在同一张定妆卡中",
          el("div", { class: "col", style: { gap: "8px" } },
            el("p", { style: { margin: 0 } }, `当前定妆描述包含 ${multi.length} 位角色（${multi.map((c) => c.name).join("、")}）。把多人画在同一张定妆照上容易串脸或导致三/四视图构图混乱。`),
            el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "建议拆分为各自独立的 16:9 三视图/四视图角色定妆节点，下游出图会自动同时带上每位角色的参考图。")
          ),
          [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", {
              type: "button",
              class: "btn",
              onClick: () => {
                closeModal();
                void runInlineRefPortrait(refNode, false, { ...opts, skipMultiCharCheck: true });
              },
            }, "仍合并生成 1 张"),
            el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: () => {
                closeModal();
                splitMultiCharacterRefNodeInCanvas(refNode);
              },
            }, `✂ 拆分为 ${multi.length} 个独立角色节点（推荐）`),
          ]
        );
        return { ok: false, status: "needs_split" };
      }
    }
    const count = Math.max(1, Math.min(6, Number(refNode.portraitCount || 1) || 1));
    const ratioHint = view === "four_view"
      ? "单人角色设定四视图（正面、左侧面、右侧面、背面），标准中立站姿整齐排列，身高比例一致，纯净浅色背景"
      : view === "three_view"
      ? "单人角色设定三视图（正面、侧面、背面），标准中立站姿水平整齐排列，身高比例一致，纯净浅色背景"
      : view === "headshot"
      ? "单人正面半身与脸部特写清晰定妆照，纯净浅色背景"
      : "单人正面清晰全身角色定妆照，纯净浅色背景";
    const promptText = anchor
      ? `${rawTitle} 角色定妆参考图：${anchor}。${ratioHint}，保持五官、发型与核心服饰细节清晰可辨。画面仅限这 1 位角色，严禁出现其他人物或双人同框，不含任何文字与水印。`
      : `${rawTitle} 角色定妆参考图：${ratioHint}，五官表情自然有记忆点，穿搭风格鲜明。画面仅限这 1 位角色，严禁出现其他人物或双人同框，不含任何文字与水印。`;
    const styleCode = inferCanvasPrimaryStyleCode();
    const effModel = state.modelRef || primaryOutputNode()?.modelRef || "";
    const effRes = "1k";
    const items = Array.from({ length: count }, () => ({
      theme: promptText,
      text: "",
      style1: styleCode,
      style2: "",
      layout: "",
      ratio,
      mode: "pure-image",
      colors: [],
      tones: [],
      moods: [],
      whitespace: "",
      refs: [],
      refSpecs: [],
    }));
    if (!opts.skipPreflight && preflightGeneratePermissions({
      modelRef: effModel,
      items,
      styles: catalog.styles,
      layouts: catalog.layouts,
      actionLabel: "继续生成角色定妆图",
      onUnlocked: () => {
        void (async () => {
          const r = await runInlineRefPortrait(refNode, confirmed, opts);
          if (r?.ok && opts.onConfirmedContinue) opts.onConfirmedContinue();
        })();
      },
    })) {
      return { ok: false, status: "need_unlock" };
    }
    try {
      const res = await api("POST", "/api/generate", {
        mode: "canvas",
        title: `${rawTitle} · 角色定妆图`,
        groupId: state.docId || state.workspaceKey || "",
        groupTitle: state.name || "画布工作流",
        outputRelDir: state.outputRelDir || "",
        modelRef: effModel,
        resolution: effRes,
        confirmed,
        items,
      });
      if (res.needConfirm) {
        if (opts.deferConfirm) {
          return { ok: false, status: "need_confirm", refNode, rawTitle, count, totalCents: Number(res.totalCents || 0), styleCode };
        }
        showModal(`确认生成「${rawTitle}」角色定妆图`, el("p", null, `将生成 ${count} 张角色定妆参考图（1K，画风 ${styleCode}），预计 ${money(res.totalCents)}。生成后将自动锁定用于后续套图，确认继续？`), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              closeModal();
              void (async () => {
                const r = await runInlineRefPortrait(refNode, true, opts);
                if (r?.ok && opts.onConfirmedContinue) opts.onConfirmedContinue();
              })();
            },
          }, "确认生成"),
        ]);
        return { ok: false, status: "need_confirm" };
      }
      const runObj = { ...res.run, images: res.images || [] };
      if (res.outputRelDir && !state.outputRelDir) state.outputRelDir = res.outputRelDir;
      if (!(state.ownedRunIds instanceof Set)) state.ownedRunIds = new Set();
      state.ownedRunIds.add(runObj.id);
      upsertRun(runObj);
      refNode.genRunId = runObj.id;
      refPortraitBusyIds.add(refNode.id);
      if (typeof opts.onStarted === "function") opts.onStarted(refNode);
      renderWorkspace();
      if (!opts.silent) {
        toast(opts.fromAutoChain
          ? `阶段 1/2：正在自动生成前置「${rawTitle}」定妆图（${count} 张）…`
          : `正在生成「${rawTitle}」定妆图（${count} 张），完成后自动锁定`);
      }

      const startedAt = Date.now();
      let autoLocked = false;
      let lockedPath = "";
      let finalCands = [];
      while (Date.now() - startedAt < 180000) {
        await new Promise((r) => setTimeout(r, 2200));
        if (!host.isConnected) break;
        let cur = state.runsById.get(runObj.id);
        try {
          const detail = await api("GET", `/api/works/${encodeURIComponent(runObj.id)}`);
          if (detail?.run) {
            upsertRun(detail.run);
            cur = detail.run;
          }
        } catch { /* ignore transient poll error */ }
        const imgs = Array.isArray(cur?.images) ? cur.images : [];
        const doneImgs = imgs.filter((im) => im && im.status === "done" && im.path);
        const targetNode = (state.graph?.nodes || []).find((n) => n.id === refNode.id);
        if (targetNode && doneImgs.length) {
          const prevCands = Array.isArray(targetNode.genCandidates) ? targetNode.genCandidates : [];
          const doneKeys = new Set(doneImgs.map((d) => normalizeRefPathKey(d.path)).filter(Boolean));
          const merged = [];
          const seenMerged = new Set();
          doneImgs.forEach((im, i) => {
            const k = normalizeRefPathKey(im.path);
            if (!k || seenMerged.has(k)) return;
            seenMerged.add(k);
            merged.push({ path: im.path, thumb: im.thumb || im.path, label: `${rawTitle}定妆 #${i + 1}` });
          });
          for (const c of prevCands) {
            const k = normalizeRefPathKey(c?.path);
            if (!k || doneKeys.has(k) || seenMerged.has(k)) continue;
            seenMerged.add(k);
            merged.push(c);
          }
          targetNode.genCandidates = merged.slice(0, 6);
          finalCands = targetNode.genCandidates;
          if (!autoLocked) {
            const first = doneImgs[0];
            lockedPath = first.path;
            targetNode.refs = [{
              path: first.path,
              label: `${rawTitle}定妆照`,
              role: targetNode.defaultRole || "角色长相",
              note: String(targetNode.defaultNote || "").trim() || `保持${rawTitle}五官、发型与核心服饰特征一致`,
              source: "work",
            }];
            autoLocked = true;
            recordEdit(true);
            if (!opts.fromAutoChain) {
              toast(`「${rawTitle}」角色定妆图已锁定！现在可以直接运行右侧后续套图`);
            }
          } else {
            renderWorkspace();
          }
        }
        const stillRunning = imgs.some((im) => im && (im.status === "queued" || im.status === "running"));
        if (!stillRunning && (doneImgs.length > 0 || cur?.status === "done" || cur?.status === "error" || cur?.status === "failed")) {
          if (!doneImgs.length) {
            const failImg = imgs.find((im) => im && im.error);
            toast(`角色定妆图生成失败：${failImg?.error || cur?.error || "请稍后重试"}`, "error");
          }
          break;
        }
      }
      refPortraitBusyIds.delete(refNode.id);
      if (host.isConnected) renderWorkspace();
      return autoLocked
        ? { ok: true, status: "done", lockedPath, candidates: finalCands }
        : { ok: false, status: "failed" };
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog.styles,
        layouts: catalog.layouts,
        resolution: effRes,
        actionLabel: "继续生成定妆图",
        onRetry: () => {
          void (async () => {
            const r = await runInlineRefPortrait(refNode, confirmed, opts);
            if (r?.ok && opts.onConfirmedContinue) opts.onConfirmedContinue();
          })();
        },
      })) {
        return { ok: false, status: "need_unlock" };
      }
      toast(e?.message || "提交角色定妆图失败", "error");
      return { ok: false, status: "failed" };
    }
  }

  function openStage1ConfirmAndContinueModal(refNodes, { downstreamLabel = "后续节点", continueFn } = {}) {
    const body = el("div", { class: "col", style: { gap: "14px" } });
    const listWrap = el("div", { class: "col", style: { gap: "12px" } });

    const paintList = () => {
      clear(listWrap);
      for (const rn of refNodes) {
        const liveNode = (state.graph?.nodes || []).find((n) => n.id === rn.id) || rn;
        const shortName = extractCharacterShortName(liveNode);
        const lockedKey = normalizeRefPathKey(liveNode.refs?.[0]?.path || "");
        const cands = [];
        const seen = new Set();
        for (const c of (liveNode.genCandidates || [])) {
          const k = normalizeRefPathKey(c?.path);
          if (k && !seen.has(k)) { seen.add(k); cands.push(c); }
        }
        for (const r of (liveNode.refs || [])) {
          const k = normalizeRefPathKey(r?.path);
          if (k && !seen.has(k)) { seen.add(k); cands.push({ path: r.path, thumb: r.path, label: r.label || `${shortName}定妆` }); }
        }
        const isBusy = refPortraitBusyIds.has(liveNode.id);
        const grid = el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", alignItems: "flex-start" } });
        const isWide = ["three_view", "four_view"].includes(resolveRefPortraitView(liveNode)) || liveNode.portraitRatio === "16:9";
        for (const cand of cands.slice(0, 4)) {
          const isLocked = lockedKey && normalizeRefPathKey(cand.path) === lockedKey;
          const card = el("div", {
            style: {
              position: "relative",
              width: isWide ? "216px" : "136px",
              borderRadius: "10px",
              overflow: "hidden",
              cursor: "pointer",
              border: isLocked ? "2px solid var(--accent)" : "1px solid var(--line)",
              boxShadow: isLocked ? "0 0 0 3px color-mix(in srgb, var(--accent) 18%, transparent)" : "none",
              background: "var(--surface)",
            },
            title: isLocked ? "当前已锁定用于下游（点击查看大图）" : "点击切换锁定此定妆图",
            onClick: () => {
              if (isLocked) {
                openImageLightbox(cand.path, cand.label || `${shortName}定妆照`);
                return;
              }
              liveNode.refs = [{
                path: cand.path,
                label: cand.label || `${shortName}定妆照`,
                role: liveNode.defaultRole || "角色长相",
                note: String(liveNode.defaultNote || "").trim() || `保持${shortName}五官、发型与核心服饰特征一致`,
                source: "work",
              }];
              recordEdit(true);
              paintList();
            },
          },
            bindLocalImgFallback(el("img", {
              src: localImg(cand.thumb || cand.path),
              alt: cand.label || "角色定妆",
              style: { width: "100%", height: isWide ? "122px" : "160px", objectFit: "cover", display: "block" },
            }), { compact: true }),
            el("span", {
              style: {
                position: "absolute",
                top: "6px",
                left: "6px",
                fontSize: "11px",
                fontWeight: 600,
                padding: "2px 7px",
                borderRadius: "999px",
                background: isLocked ? "var(--accent)" : "rgba(28,25,23,0.68)",
                color: "#fff",
              },
            }, isLocked ? "✓ 已锁定" : "点击锁定")
          );
          grid.append(card);
        }
        listWrap.append(
          el("div", { class: "col", style: { gap: "8px", padding: "10px 12px", borderRadius: "10px", background: "var(--surface-2)", border: "1px solid var(--line)" } },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
              el("strong", { style: { fontSize: "13px" } }, `🎭 ${liveNode.title || shortName}`),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                disabled: isBusy,
                onClick: async () => {
                  liveNode.refs = [];
                  paintList();
                  const r = await runInlineRefPortrait(liveNode, true, { fromAutoChain: true, silent: true });
                  if (r?.ok) toast(`「${shortName}」已重新生成定妆图`);
                  paintList();
                },
              }, isBusy ? "⏳ 重画中…" : "🔄 不满意，重画定妆")
            ),
            grid
          )
        );
      }
    };
    paintList();

    const autoChk = el("input", {
      type: "checkbox",
      checked: readStage1GateMode() === "auto",
      onChange: (e) => {
        writeStage1GateMode(e.currentTarget.checked ? "auto" : "confirm");
        renderWorkspace();
      },
    });

    body.append(
      el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.55" } },
        `已自动完成前置角色定妆并默认锁定首张。确认长相与穿搭满意后，点击下方按钮将立即携带锁定定妆图继续运行「${downstreamLabel}」。`
      ),
      listWrap,
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", color: "var(--ink-muted)", cursor: "pointer" } },
        autoChk,
        "下次定妆完成后自动锁定并直跑下游（不再弹窗确认）"
      )
    );

    showModal("第 1 步角色定妆已完成 · 确认后继续下游", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "先停在这里"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          closeModal();
          if (typeof continueFn === "function") continueFn();
        },
      }, `✓ 确认锁定并继续「${downstreamLabel}」`),
    ]);
  }

  /**
   * Unified upstream Stage-1 character casting driver (#632):
   * - Already-locked upstream reference nodes are reused directly (zero extra cost).
   * - Unlocked upstream reference(generate) nodes are executed automatically before downstream runs.
   * - Respects two user-selectable gate modes:
   *   1) "confirm" (default): auto-generate casting -> show picker modal -> 1-click continue downstream.
   *   2) "auto": auto-generate casting -> auto-lock first image -> continue downstream immediately.
   */
  async function ensureUpstreamStage1RefsReady(targetNodeId, { downstreamLabel = "后续节点", continueFn = null, skipFn = null, allConfirmed = false, skipMultiCharCheck = false } = {}) {
    const pending = pendingStage1RefNodesFor(targetNodeId);
    if (!pending.length) return { ready: true };

    const genRefs = pending.filter((rn) => rn.sourceMode === "generate");
    const nonGenRefs = pending.filter((rn) => rn.sourceMode !== "generate");

    if (!genRefs.length && nonGenRefs.length) {
      // Upstream reference node is fed by an upstream output node that hasn't run yet.
      const firstRef = nonGenRefs[0];
      showModal(
        "前置参考图节点尚未就绪",
        el("div", { class: "col", style: { gap: "8px" } },
          el("p", { style: { margin: 0 } }, `上游节点「${firstRef.title || "参考图"}」还没有锁定图片。`),
          el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "建议先运行上游出图或上传参考图，也可以暂不锁参考图直接继续。")
        ),
        [
          typeof skipFn === "function"
            ? el("button", { type: "button", class: "btn", onClick: () => { closeModal(); skipFn(); } }, "暂不锁参考，直接运行")
            : el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); focusCanvasNode(firstRef.id); } }, "定位到上游节点"),
        ]
      );
      return { ready: false, waitingManual: true };
    }

    const mode = readStage1GateMode();
    if (genRefs.length === 1) {
      const r = await runInlineRefPortrait(genRefs[0], allConfirmed, {
        fromAutoChain: true,
        skipMultiCharCheck,
        onConfirmedContinue: () => {
          void (async () => {
            const next = await ensureUpstreamStage1RefsReady(targetNodeId, { downstreamLabel, continueFn, skipFn, skipMultiCharCheck: true });
            if (next?.ready && typeof continueFn === "function") continueFn();
          })();
        },
      });
      if (!r?.ok) {
        return { ready: false, status: r?.status || "failed" };
      }
    } else {
      // Pre-validate all character nodes before firing parallel requests (#640).
      for (const rn of genRefs) {
        const anchor = String(rn.defaultNote || "").trim();
        const shortName = extractCharacterShortName(rn);
        if (!anchor || /可补充外貌|可补充特征描述|可补充具体特征|具体外貌与穿搭锚点|角色五官发型与标志服饰锚点/.test(anchor)) {
          toast(`请先在「${rn.title || shortName}」填写具体的角色外貌与穿搭描述（如发型、五官、服饰配色）`, "error");
          focusCanvasNode(rn.id);
          return { ready: false, status: "invalid" };
        }
        if (!skipMultiCharCheck && parseMultiCharacterCastingNote(anchor).length >= 2) {
          await runInlineRefPortrait(rn, false, { fromAutoChain: true });
          return { ready: false, status: "needs_split" };
        }
      }
      const styleCode = inferCanvasPrimaryStyleCode();
      const effModel = state.modelRef || primaryOutputNode()?.modelRef || "";
      if (preflightGeneratePermissions({
        modelRef: effModel,
        items: [{ style1: styleCode, style2: "", layout: "", mode: "pure-image" }],
        styles: catalog.styles,
        layouts: catalog.layouts,
        actionLabel: "继续并行生成角色定妆图",
        onUnlocked: () => {
          void (async () => {
            const next = await ensureUpstreamStage1RefsReady(targetNodeId, { downstreamLabel, continueFn, skipFn, allConfirmed, skipMultiCharCheck: true });
            if (next?.ready && typeof continueFn === "function") continueFn();
          })();
        },
      })) {
        return { ready: false, status: "need_unlock" };
      }

      const names = genRefs.map((rn) => extractCharacterShortName(rn)).join("、");
      let startedToastShown = false;
      const emitParallelToast = () => {
        if (startedToastShown) return;
        startedToastShown = true;
        toast(`阶段 1/2：正在并行生成 ${genRefs.length} 位角色的定妆图（${names}）…`);
      };
      if (allConfirmed) emitParallelToast();

      const results = await Promise.all(genRefs.map((rn) => runInlineRefPortrait(rn, allConfirmed, {
        fromAutoChain: true,
        silent: true,
        deferConfirm: true,
        skipPreflight: true,
        skipMultiCharCheck: true,
        onStarted: emitParallelToast,
      })));

      const needConfirms = results.filter((r) => r?.status === "need_confirm");
      if (needConfirms.length) {
        const sumCount = needConfirms.reduce((acc, r) => acc + (Number(r.count) || 1), 0);
        const sumCents = needConfirms.reduce((acc, r) => acc + (Number(r.totalCents) || 0), 0);
        const cNames = needConfirms.map((r) => r.rawTitle || "角色").join("、");
        showModal(
          `确认并行生成 ${needConfirms.length} 位角色定妆图`,
          el("p", null, `将并行生成「${cNames}」共 ${sumCount} 张角色定妆参考图（1K，画风 ${styleCode}），预计共 ${money(sumCents)}。生成后将自动锁定用于后续套图，确认继续？`),
          [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: () => {
                closeModal();
                void (async () => {
                  const next = await ensureUpstreamStage1RefsReady(targetNodeId, {
                    downstreamLabel,
                    continueFn,
                    skipFn,
                    allConfirmed: true,
                    skipMultiCharCheck: true,
                  });
                  if (next?.ready && typeof continueFn === "function") continueFn();
                })();
              },
            }, "确认并行生成"),
          ]
        );
        return { ready: false, status: "need_confirm" };
      }

      const failed = results.filter((r) => !r?.ok);
      if (failed.length) {
        if (failed.some((r) => r?.status === "need_unlock")) {
          return { ready: false, status: "need_unlock" };
        }
        toast("部分角色定妆生成未完成，已成功锁定的角色已保留，请检查后重试", "error");
        return { ready: false, status: failed[0]?.status || "failed" };
      }
    }

    if (mode === "auto") {
      toast(`✓ 前置角色定妆已自动锁定，正在继续运行「${downstreamLabel}」…`);
      return { ready: true };
    }

    openStage1ConfirmAndContinueModal(genRefs, { downstreamLabel, continueFn });
    return { ready: false, waitingConfirm: true };
  }

  function openGenerateRefPortraitModal(refNode) {
    if (!refNode) return;
    if (refPortraitBusyIds.has(refNode.id)) {
      toast("该角色的定妆照正在生成中，请稍候…");
      return;
    }
    const cleanedTitle = String(refNode.title || "固定角色")
      .replace(/^\d+\.\s*/, "")
      .replace(/(?:角色|形象|人物)?参考图$/, "")
      .trim();
    const quotedMatch = cleanedTitle.match(/[「『《“"']([^」』》”"']{1,16})[」』》”"']/);
    const rawTitle = (quotedMatch ? quotedMatch[1] : cleanedTitle.replace(/^IP\s*/i, "").replace(/角色$/, "")).trim() || "固定角色";
    const anchor = String(refNode.defaultNote || "").trim();
    const defaultPrompt = anchor
      ? `${rawTitle} 角色定妆参考图：${anchor}。纯净浅色背景，正面清晰全身与半身展示，保持五官、发型与核心服饰细节清晰可辨，画面不含任何文字与水印。`
      : `${rawTitle} 角色定妆参考图：纯净浅色背景，人物正面全身清晰展示，五官表情自然有记忆点，穿搭风格鲜明，画面不含任何文字与水印。`;
    const styleCode = inferCanvasPrimaryStyleCode();
    const stObj = (catalog?.styles || []).find((s) => s.number === styleCode);
    const styleLabel = stObj ? `${stObj.number} ${stObj.name || ""}`.trim() : styleCode;

    const promptTa = el("textarea", {
      class: "input",
      rows: 4,
      value: defaultPrompt,
      placeholder: "描述角色的外貌特征、发型、服装配色与气质…",
      style: { width: "100%", resize: "vertical", lineHeight: "1.5" },
    });
    promptTa.value = defaultPrompt;

    const ratioSel = el("select", { class: "select" },
      el("option", { value: "16:9:three_view", selected: true }, "16:9 单人角色三视图设定卡（推荐）"),
      el("option", { value: "16:9:four_view" }, "16:9 单人角色四视图设定卡（正/左/右/背）"),
      el("option", { value: "3:4:full_body" }, "3:4 竖版全身定妆照"),
      el("option", { value: "1:1:headshot" }, "1:1 方图头像 / 半身定妆")
    );

    const statusLine = el("div", { class: "muted", style: { fontSize: "12px", minHeight: "18px" } },
      `将自动沿用当前画布画风「${styleLabel}」，以纯图模式（无文字）生成 1 张定妆参考图，完成后自动填入「${refNode.title || "参考图"}」节点。`
    );

    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "角色定妆画面描述（可直接微调外貌/穿搭）"),
        promptTa
      ),
      el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "定妆构图"),
        ratioSel
      ),
      statusLine
    );

    const submitPortrait = async (confirmed = false) => {
      const promptText = String(promptTa.value || "").trim();
      if (!promptText) {
        toast("请先填写角色外貌与穿搭描述");
        return;
      }
      const effModel = state.modelRef || primaryOutputNode()?.modelRef || "";
      const effRes = "1k";
      const [selRatio, selView] = String(ratioSel.value || "16:9:three_view").split(":");
      const viewSuffix = selView === "four_view"
        ? "。单人角色设定四视图（正面、左侧面、右侧面、背面），仅限这 1 位角色，严禁多人同框。"
        : selView === "three_view"
        ? "。单人角色设定三视图（正面、侧面、背面），仅限这 1 位角色，严禁多人同框。"
        : "";
      const genItem = {
        theme: viewSuffix && !promptText.includes("视图") ? (promptText + viewSuffix) : promptText,
        text: "",
        style1: styleCode,
        style2: "",
        layout: "",
        ratio: selRatio || "16:9",
        mode: "pure-image",
        colors: [],
        tones: [],
        moods: [],
        whitespace: "",
        refs: [],
        refSpecs: [],
      };
      if (preflightGeneratePermissions({
        modelRef: effModel,
        items: [genItem],
        styles: catalog.styles,
        layouts: catalog.layouts,
        actionLabel: "继续生成定妆照",
        onUnlocked: () => {
          void submitPortrait(confirmed);
        },
      })) {
        return;
      }
      try {
        const res = await api("POST", "/api/generate", {
          mode: "canvas",
          title: `${rawTitle} · 角色定妆照`,
          groupId: state.docId || state.workspaceKey || "",
          groupTitle: state.name || "画布工作流",
          outputRelDir: state.outputRelDir || "",
          modelRef: effModel,
          resolution: effRes,
          confirmed,
          items: [genItem],
        });
        if (res.needConfirm) {
          showModal("确认生成角色定妆照", el("p", null, `将生成 1 张角色定妆参考图（1K），预计 ${money(res.totalCents)}。确认继续？`), [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); void submitPortrait(true); } }, "确认生成"),
          ]);
          return;
        }
        const runObj = { ...res.run, images: res.images || [] };
        if (res.outputRelDir && !state.outputRelDir) state.outputRelDir = res.outputRelDir;
        if (!(state.ownedRunIds instanceof Set)) state.ownedRunIds = new Set();
        state.ownedRunIds.add(runObj.id);
        upsertRun(runObj);
        refPortraitBusyIds.add(refNode.id);
        closeModal();
        renderWorkspace();
        toast(`正在生成「${rawTitle}」定妆照，完成后将自动锁入参考图节点`);

        const pollUntilDone = async () => {
          const startedAt = Date.now();
          while (Date.now() - startedAt < 180000) {
            await new Promise((r) => setTimeout(r, 2200));
            if (!host.isConnected) break;
            let cur = state.runsById.get(runObj.id);
            try {
              const detail = await api("GET", `/api/works/${encodeURIComponent(runObj.id)}`);
              if (detail?.run) {
                upsertRun(detail.run);
                cur = detail.run;
              }
            } catch { /* ignore transient poll error */ }
            const doneImg = (cur?.images || []).find((im) => im && im.status === "done" && im.path);
            if (doneImg) {
              const targetNode = (state.graph?.nodes || []).find((n) => n.id === refNode.id);
              if (targetNode) {
                const nextRef = {
                  path: doneImg.path,
                  label: `${rawTitle}定妆照`,
                  role: targetNode.defaultRole || "角色长相",
                  note: String(targetNode.defaultNote || "").trim() || `保持${rawTitle}五官、发型与核心服饰特征一致`,
                  source: "work",
                };
                const existingRefs = Array.isArray(targetNode.refs) ? targetNode.refs : [];
                targetNode.refs = [nextRef, ...existingRefs.filter((r) => r.path !== doneImg.path)].slice(0, MAX_REF_IMAGES);
                recordEdit(true);
                toast(`「${rawTitle}」定妆照已生成并自动锁入参考图节点！`);
              }
              break;
            }
            const failedImg = (cur?.images || []).find((im) => im && im.status === "error");
            if (failedImg || cur?.status === "error" || cur?.status === "failed") {
              toast(`角色定妆照生成失败：${failedImg?.error || cur?.error || "请稍后重试"}`, "error");
              break;
            }
          }
          refPortraitBusyIds.delete(refNode.id);
          if (host.isConnected) renderWorkspace();
        };
        void pollUntilDone();
      } catch (e) {
        if (maybeHandleGenerationPermissionError(e, {
          stacked: true,
          styles: catalog.styles,
          layouts: catalog.layouts,
          resolution: effRes,
          actionLabel: "继续生成定妆照",
          onRetry: () => { void submitPortrait(confirmed); },
        })) {
          return;
        }
        toast(e?.message || "提交定妆照生成失败", "error");
      }
    };

    showModal(`✨ 生成「${rawTitle}」角色定妆照`, body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", { type: "button", class: "btn btn-primary", onClick: () => void submitPortrait(false) }, "✨ 生成并自动锁入节点"),
    ]);
  }

  // ==================== Spawn Reference Node From Generated Image (Visual Loop #155) ====================
  function promoteImageToReferenceNode(im, anchorNode = null) {
    const imgPath = String(im?.path || "").trim();
    if (!imgPath) return;
    const baseNode = anchorNode || primaryOutputNode();
    const x = baseNode ? Math.round((baseNode.x || 480) + 360) : 840;
    const y = baseNode ? Math.round(baseNode.y || 120) : 120;
    const id = uid("ref");
    const newNode = {
      id,
      type: "reference",
      title: `衍生参考 · ${String(im.theme || "成品图").slice(0, 14)}`,
      refMode: "bundle",
      defaultRole: "垫图重绘",
      defaultNote: "",
      refs: [{
        path: imgPath,
        label: im.theme || "画布生成图",
        role: "垫图重绘",
        note: "基于上轮生成图继续微调或延展",
        source: "work",
      }],
      x,
      y,
    };
    state.graph.nodes.push(newNode);
    if (state.graph.nodes.some((n) => String(n?.type || "").startsWith("novel_"))) {
      novelPromo?.syncBookPipelineDownstream?.();
    }
    state.selectedId = id;
    if (state.view === "guided") state.view = "free";
    recordEdit(true);
    inkFeedback("已转为参考图节点");
  }

  // ==================== Parameter Field Editor ====================
  function renderFieldEditor(node, fieldName, rawValues) {
    let values = rawValues;
    if (!Array.isArray(values)) {
      values = coerceCanvasParamFieldArray(fieldName, values, catalog);
      if (node?.type === "parameters" && node.fields && typeof node.fields === "object") {
        node.fields[fieldName] = values;
      } else if (node?.type === "parameter") {
        node.values = values;
      }
    }
    const wrap = el("div", { class: "col", style: { gap: "8px" } });

    const syncEcommerceHabitFromNode = () => {
      if (node?.type !== "parameters" || node.presetId !== "ecommerce_batch") return;
      const patch = {};
      if (Array.isArray(node.fields?.style1) && node.fields.style1[0]) patch.styleIds = [String(node.fields.style1[0])];
      if (Array.isArray(node.fields?.ratio) && node.fields.ratio[0]) patch.ratio = String(node.fields.ratio[0]);
      if (Array.isArray(node.fields?.layout) && node.fields.layout.length) {
        const cleanL = node.fields.layout.map((x) => String(x || "").trim().toUpperCase()).filter(Boolean);
        if (cleanL.length) patch.layouts = cleanL;
      }
      if (Array.isArray(node.fields?.prompt) && node.fields.prompt.length) patch.pageCount = node.fields.prompt.length;
      savePresetHabits("ecommerce_batch", patch);
    };

    values.forEach((val, idx) => {
      const card = el("div", { class: "pc-candidate" });
      const canReorder = (fieldName === "layout" || fieldName === "prompt") && values.length > 1;
      const swapItems = (fromIdx, toIdx) => {
        if (toIdx < 0 || toIdx >= values.length) return;
        [values[fromIdx], values[toIdx]] = [values[toIdx], values[fromIdx]];
        if (fieldName === "prompt" && node?.type === "parameters") {
          if (Array.isArray(node.themeRefs) && node.themeRefs.length > Math.max(fromIdx, toIdx)) {
            [node.themeRefs[fromIdx], node.themeRefs[toIdx]] = [node.themeRefs[toIdx], node.themeRefs[fromIdx]];
          }
          if (Array.isArray(node.themeRefHints) && node.themeRefHints.length > Math.max(fromIdx, toIdx)) {
            [node.themeRefHints[fromIdx], node.themeRefHints[toIdx]] = [node.themeRefHints[toIdx], node.themeRefHints[fromIdx]];
          }
          if (Array.isArray(node.fields?.fileName) && node.fields.fileName.length > Math.max(fromIdx, toIdx)) {
            [node.fields.fileName[fromIdx], node.fields.fileName[toIdx]] = [node.fields.fileName[toIdx], node.fields.fileName[fromIdx]];
          }
        }
        syncEcommerceHabitFromNode();
        recordEdit(true);
      };
      card.appendChild(el("div", { class: "pc-candidate-heading" },
        el("span", null, `${PARAM_LABELS[fieldName] || fieldName} ${idx + 1}`),
        el("div", { class: "row", style: { gap: "3px", alignItems: "center" } },
          canReorder ? el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { padding: "1px 5px", fontSize: "10.5px" },
            disabled: idx === 0,
            title: "上移顺序",
            onClick: () => swapItems(idx, idx - 1),
          }, "↑") : null,
          canReorder ? el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { padding: "1px 5px", fontSize: "10.5px" },
            disabled: idx === values.length - 1,
            title: "下移顺序",
            onClick: () => swapItems(idx, idx + 1),
          }, "↓") : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { padding: "1px 6px", fontSize: "10.5px" },
            onClick: () => {
              if (values.length === 1) {
                values[0] = initialCandidate(fieldName, catalog, [val]);
                if (fieldName === "prompt" && node?.type === "parameters") {
                  if (!Array.isArray(node.themeRefs)) node.themeRefs = [[]];
                  else node.themeRefs[0] = [];
                  if (!Array.isArray(node.themeRefHints)) node.themeRefHints = [""];
                  else node.themeRefHints[0] = "";
                  if (Array.isArray(node.fields?.fileName)) node.fields.fileName[0] = "";
                }
              } else {
                values.splice(idx, 1);
                if (fieldName === "prompt" && node?.type === "parameters") {
                  if (Array.isArray(node.themeRefs)) node.themeRefs.splice(idx, 1);
                  if (Array.isArray(node.themeRefHints)) node.themeRefHints.splice(idx, 1);
                  if (Array.isArray(node.fields?.fileName)) node.fields.fileName.splice(idx, 1);
                }
              }
              syncEcommerceHabitFromNode();
              recordEdit(true);
            },
          }, "移除")
        )
      ));

      if (fieldName === "refs") {
        card.appendChild(renderReferenceItemsEditor(Array.isArray(val) ? val : [val], {
          defaultRole: "角色长相",
          onChange: (next, shouldReRender) => {
            values[idx] = next;
            recordEdit(shouldReRender);
          },
          emptyText: "添加本组参考图并设定作用",
        }));
      } else if (fieldName === "prompt") {
        const ta = el("textarea", { class: "textarea", rows: "2", style: { minHeight: "56px", fontSize: "12.5px" }, placeholder: "描述想要画的主题内容，如：雨夜书店窗边的猫…" });
        ta.value = String(val || "");
        ta.addEventListener("input", () => { values[idx] = ta.value; recordEdit(false); });
        card.appendChild(ta);

        if (node?.type === "parameters") {
          if (!Array.isArray(node.themeRefs)) node.themeRefs = [];
          if (!Array.isArray(node.themeRefHints)) node.themeRefHints = [];
          while (node.themeRefs.length < values.length) node.themeRefs.push([]);
          while (node.themeRefHints.length < values.length) node.themeRefHints.push("");
          const hint = String(node.themeRefHints[idx] || "").trim();
          const pageRefs = normalizeRefList(Array.isArray(node.themeRefs[idx]) ? node.themeRefs[idx] : [], "角色长相", hint);
          const openThemeRefPicker = () => {
            openRefPickerForList(pageRefs, {
              defaultRole: "角色长相",
              defaultNote: hint,
              title: hint ? `选择「${hint}」参考图（仅主题 ${idx + 1} 生效）` : `选择主题 ${idx + 1} 专属参考图`,
              onPicked: (next) => {
                node.themeRefs[idx] = next;
                recordEdit(true);
              },
            });
          };

          const slotWrap = el("div", { class: "pc-theme-ref-slot" + (pageRefs.length ? " has-refs" : (hint ? " has-hint" : "")) });
          if (!pageRefs.length) {
            slotWrap.appendChild(el("button", {
              type: "button",
              class: "pc-theme-ref-add-btn" + (hint ? " is-hinted" : ""),
              title: "只对当前这 1 页生效的角色或场景参考图（会自动与外部固定角色合并，不会串到其他页）",
              onClick: openThemeRefPicker,
            }, hint ? `📎 本页专属 · 待选图：${hint}` : "＋ 本页专属角色 / 参考图（仅本页生效）"));
          } else {
            slotWrap.appendChild(el("div", { class: "pc-theme-ref-head" },
              el("span", { class: "pc-theme-ref-label" },
                `📎 本页专属（${pageRefs.length} 张 · 仅主题 ${idx + 1} 生效）`
              ),
              el("button", {
                type: "button",
                class: "pc-theme-ref-mini-btn",
                onClick: openThemeRefPicker,
              }, "＋ 选图 / 更换")
            ));
            const chipsRow = el("div", { class: "pc-theme-ref-chips" });
            pageRefs.forEach((refItem, rIdx) => {
              const nameInput = el("input", {
                type: "text",
                class: "pc-theme-ref-note",
                value: refItem.note || "",
                placeholder: hint || "角色名/作用（如：反派老板）",
                "aria-label": `主题 ${idx + 1} 专属参考图 ${rIdx + 1} 说明`,
              });
              nameInput.addEventListener("input", () => {
                pageRefs[rIdx].note = nameInput.value;
                node.themeRefs[idx] = pageRefs;
                recordEdit(false);
              });
              chipsRow.appendChild(el("div", { class: "pc-theme-ref-chip" },
                el("div", {
                  class: "pc-theme-ref-thumb",
                  title: "点击查看大图",
                  onClick: () => openImageLightbox(refItem.path, refItem.note || refItem.label || `主题 ${idx + 1} 专属参考`),
                }, bindLocalImgFallback(el("img", { src: localImg(refItem.path), alt: refItem.label || "" }), { compact: true })),
                el("div", { class: "pc-theme-ref-chip-body" },
                  el("div", { class: "row", style: { alignItems: "center", justifyContent: "space-between", gap: "4px" } },
                    el("span", { class: "pc-theme-ref-chip-name", title: refItem.label || "" }, refItem.label || `专属图 ${rIdx + 1}`),
                    el("button", {
                      type: "button",
                      class: "pc-theme-ref-del",
                      "aria-label": "移除本页参考图",
                      title: "移除",
                      onClick: () => {
                        node.themeRefs[idx] = pageRefs.filter((_, j) => j !== rIdx);
                        recordEdit(true);
                      },
                    }, "✕")
                  ),
                  nameInput
                )
              ));
            });
            slotWrap.appendChild(chipsRow);
          }
          card.appendChild(slotWrap);
        }
      } else if (fieldName === "text") {
        const formatTextStats = (s) => {
          const str = String(s || "");
          const chars = [...str].length;
          if (!chars) return "0 字";
          const lines = str.split(/\r?\n/).length;
          return lines > 1 ? `${chars} 字 · ${lines} 行` : `${chars} 字`;
        };
        const ta = el("textarea", {
          class: "textarea pc-canvas-text-ta",
          rows: "2",
          placeholder: "可选：画面文字（支持换行与长文案，点下方「⤢ 大窗编辑」可展开查看）…",
        });
        ta.value = String(val || "");
        const statEl = el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, formatTextStats(ta.value));
        const syncTaHeight = () => {
          ta.style.height = "auto";
          ta.style.height = `${Math.min(200, Math.max(54, ta.scrollHeight + 2))}px`;
        };
        ta.addEventListener("input", () => {
          values[idx] = ta.value;
          statEl.textContent = formatTextStats(ta.value);
          syncTaHeight();
          recordEdit(false);
        });
        ta.addEventListener("wheel", (e) => {
          if (ta.scrollHeight > ta.clientHeight + 2) e.stopPropagation();
        }, { passive: true });
        requestAnimationFrame(syncTaHeight);

        const openLongTextModal = () => {
          const bigTa = el("textarea", {
            class: "textarea pc-canvas-longtext-ta",
            rows: "11",
            placeholder: "输入要渲染在图片中的文字内容（支持多行换行、要点列表与长文案）…",
          });
          bigTa.value = String(values[idx] || "");
          const bigStat = el("span", { class: "muted mono", style: { fontSize: "12px", marginRight: "auto" } }, formatTextStats(bigTa.value));
          bigTa.addEventListener("input", () => {
            bigStat.textContent = formatTextStats(bigTa.value);
          });
          const body = el("div", { class: "col", style: { gap: "8px" } },
            el("div", { class: "muted", style: { fontSize: "12px" } }, "支持多行排版与较长信息图/干货卡片文案；保存后自动同步回当前画布节点。"),
            bigTa
          );
          showModal(`🔤 编辑画面文字（第 ${idx + 1} 项）`, body, [
            bigStat,
            el("button", {
              type: "button",
              class: "btn",
              onClick: async () => toast((await copyText(bigTa.value)) ? "已复制画面文字" : "复制失败"),
            }, "📋 复制全文"),
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: () => {
                values[idx] = bigTa.value;
                ta.value = bigTa.value;
                statEl.textContent = formatTextStats(bigTa.value);
                syncTaHeight();
                recordEdit(false);
                closeModal();
                pulseAnchor();
              },
            }, "保存并关闭"),
          ], { className: "modal-canvas-longtext" });
          requestAnimationFrame(() => bigTa.focus());
        };

        card.appendChild(ta);
        card.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          statEl,
          el("button", {
            type: "button",
            class: "pc-xhs-mini-link",
            title: "在大窗口中舒适查看和编辑长文案",
            onClick: openLongTextModal,
          }, "⤢ 大窗编辑")
        ));
      } else if (fieldName === "style1") {
        const pair = typeof val === "object" && val ? { ...val } : { style1: String(val || ""), style2: "" };
        const makeStyleCard = (subKey, lbl) => {
          const code = pair[subKey] || "";
          const obj = catalog.styles.find((s) => s.number === code);
          return el("button", {
            type: "button",
            class: "make-image-picker-card" + (code ? " is-selected" : ""),
            style: { minHeight: "56px", padding: "6px 8px" },
            onClick: () => {
              openResourceDialog(lbl, catalog.styles, code, (picked) => {
                pair[subKey] = picked;
                values[idx] = !pair.style1 ? "" : (pair.style2 ? pair : pair.style1);
                syncEcommerceHabitFromNode();
                recordEdit(true);
              }, { empty: subKey === "style2" ? "不融合第二画风" : "", kind: "style" });
            },
          },
          el("div", { class: "make-image-picker-thumb", style: { width: "34px", height: "38px", flexBasis: "34px" } },
            obj?.image ? el("img", { src: packImg(obj.image), alt: "" }) : el("span", { class: "make-image-picker-placeholder" }, "＋")
          ),
          el("div", { class: "make-image-picker-info" },
            el("span", { class: "make-image-picker-badge" }, code ? `${lbl} · ${code}` : lbl),
            el("strong", { class: "make-image-picker-name" }, obj ? resourceName(obj) : (subKey === "style2" ? "可选融合副画风" : "点击选择画风"))
          ));
        };
        card.appendChild(makeStyleCard("style1", "主画风"));
        if (pair.style1) card.appendChild(makeStyleCard("style2", "融合副画风"));
      } else if (fieldName === "layout") {
        const code = String(val || "");
        const obj = catalog.layouts.find((l) => resourceId(l) === code);
        card.appendChild(el("button", {
          type: "button",
          class: "make-image-picker-card" + (code ? " is-selected" : ""),
          style: { minHeight: "56px", padding: "6px 8px" },
          onClick: () => {
            openResourceDialog("图型", catalog.layouts, code, (picked) => {
              values[idx] = picked;
              if (isLogoLayout(picked, catalog?.layouts)) {
                if (!node.fields) node.fields = {};
                const modesArr = Array.isArray(node.fields.mode) ? node.fields.mode : [];
                modesArr[idx] = "pure-image";
                node.fields.mode = modesArr;
                inkFeedback("Logo 图型已切纯图", { icon: "spark" });
              }
              if (isComicStoryboardLayout(picked, catalog?.layouts)) {
                if (node.comicNarration === undefined) node.comicNarration = true;
                if (node.comicBubble === undefined) node.comicBubble = true;
              }
              syncEcommerceHabitFromNode();
              recordEdit(true);
            }, { empty: "自由构图", kind: "layout" });
          },
        },
        el("div", { class: "make-image-picker-thumb", style: { width: "34px", height: "38px", flexBasis: "34px" } },
          obj?.image ? el("img", { src: packImg(obj.image), alt: "" }) : el("span", { class: "make-image-picker-placeholder" }, "＋")
        ),
        el("div", { class: "make-image-picker-info" },
          el("span", { class: "make-image-picker-badge" }, code ? `图型 · ${code}` : "图型"),
          el("strong", { class: "make-image-picker-name" }, obj ? resourceName(obj) : "自由构图（点击挑选）")
        )));
        if (isComicStoryboardLayout(code, catalog?.layouts)) {
          const narrChk = el("input", { type: "checkbox", checked: node.comicNarration !== false });
          const bubChk = el("input", { type: "checkbox", checked: node.comicBubble !== false });
          narrChk.addEventListener("change", () => { node.comicNarration = narrChk.checked; recordEdit(false); });
          bubChk.addEventListener("change", () => { node.comicBubble = bubChk.checked; recordEdit(false); });
          card.appendChild(el("div", { class: "pc-comic-param-row" },
            el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600" } }, "漫画分镜"),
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
          ));
        }
      } else if (fieldName === "ratio") {
        const inp = el("input", { class: "input", style: { fontSize: "12px", fontFamily: "var(--font-mono)" }, value: String(val || "3:4"), placeholder: "如 3:4、3:2、4:5、21:9" });
        inp.addEventListener("input", () => { values[idx] = inp.value.trim(); syncEcommerceHabitFromNode(); recordEdit(false); });
        const pills = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          ...RATIOS.map(([rv, rl]) => el("button", {
            type: "button",
            class: "btn btn-sm" + (val === rv ? " btn-primary" : ""),
            style: { padding: "2px 7px", fontSize: "11px" },
            onClick: () => { values[idx] = rv; syncEcommerceHabitFromNode(); recordEdit(true); },
          }, `${rl} ${rv}`))
        );
        card.append(pills, inp);
      } else if (fieldName === "mode") {
        const nodeLayout = node.fields?.layout?.[idx] || node.fields?.layout?.[0] || "";
        const logoActive = isLogoLayout(nodeLayout, catalog?.layouts);
        const shownMode = logoActive ? "pure-image" : val;
        card.appendChild(el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
          ...[["graphic-text", "图文"], ["pure-image", "纯图"], ["poster", "海报"]].map(([mv, ml]) => el("button", {
            type: "button",
            class: "btn btn-sm" + (shownMode === mv ? " btn-primary" : ""),
            onClick: () => {
              if (logoActive && mv !== "pure-image") {
                values[idx] = "pure-image";
                inkFeedback("Logo 图型已切纯图", { icon: "spark" });
                recordEdit(true);
                return;
              }
              values[idx] = mv;
              recordEdit(true);
            },
          }, ml))
        ));
      } else if (fieldName === "whitespace") {
        card.appendChild(el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
          ...WHITESPACE_OPTIONS.map(([wv, wl]) => el("button", {
            type: "button",
            class: "btn btn-sm" + ((val || "") === wv ? " btn-primary" : ""),
            onClick: () => { values[idx] = wv; recordEdit(true); },
          }, wl))
        ));
      } else if (fieldName === "colors" || fieldName === "tones") {
        const list = Array.isArray(val) ? val : [val].filter(Boolean);
        const catalogList = fieldName === "colors" ? catalog.colors : catalog.tones;
        const first = catalogList.find((x) => resourceId(x) === list[0]);
        card.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            openResourceDialog(PARAM_LABELS[fieldName], catalogList, list[0] || "", (picked) => {
              values[idx] = picked ? [picked] : [];
              recordEdit(true);
            }, { empty: "不指定" });
          },
        }, list[0] ? `${list[0]} ${first ? resourceName(first) : ""}（更换）` : `＋ 选择${PARAM_LABELS[fieldName]}`));
      } else if (fieldName === "moods") {
        const list = Array.isArray(val) ? val : [val].filter(Boolean);
        card.appendChild(el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          ...DEFAULT_MOODS.map((m) => el("button", {
            type: "button",
            class: "btn btn-sm studio-chip-btn" + (list.includes(m) ? " btn-primary" : ""),
            onClick: () => {
              values[idx] = list.includes(m) ? list.filter((x) => x !== m) : [...list, m];
              recordEdit(true);
            },
          }, m))
        ));
      }

      wrap.appendChild(card);
    });

    const addBtn = el("button", {
      type: "button",
      class: "pc-add-candidate",
      style: { flex: "1 1 auto" },
      onClick: () => {
        values.push(initialCandidate(fieldName, catalog, values));
        if (fieldName === "prompt" && node?.type === "parameters") {
          if (!Array.isArray(node.themeRefs)) node.themeRefs = [];
          if (!Array.isArray(node.themeRefHints)) node.themeRefHints = [];
          while (node.themeRefs.length < values.length) node.themeRefs.push([]);
          while (node.themeRefHints.length < values.length) node.themeRefHints.push("");
        }
        recordEdit(true);
      },
    }, fieldName === "refs" ? "＋ 添加下一组参考图方案" : `＋ 添加${PARAM_LABELS[fieldName] || fieldName}候选`);

    if (fieldName === "prompt" && node?.type === "parameters") {
      const tableBtn = el("button", {
        type: "button",
        class: "pc-add-candidate",
        style: { flexShrink: "0" },
        title: "支持 0 Token 直通列映射导入最多 2000 行（.xlsx / .csv / .tsv / Ctrl+V），或切换 AI 智能解析",
        onClick: () => {
          const applyAITableRows = ({ rows, importMode }) => {
            if (!Array.isArray(rows) || !rows.length) return;
            const newPrompts = rows.map((r) => {
              const t = String(r.topic || "").trim();
              const c = String(r.copy || "").trim();
              if (t && c) return `主题：${t}\n文案：${c}`;
              return t || c;
            });
            const newHints = rows.map((r) => String(r.refHint || "").trim() || (node.presetId === "ecommerce_batch" ? "可选：为这一页单独上传背景图或过场人物图，不传则直接文生" : ""));
            const newLayouts = rows.map((r) => String(r.layout || "").trim().toUpperCase());
            const hasAnyLayout = newLayouts.some(Boolean);
            const existingPrompts = Array.isArray(node.fields?.prompt) ? node.fields.prompt : [];
            const existingLayouts = Array.isArray(node.fields?.layout) ? node.fields.layout : [];
            const existingRefs = Array.isArray(node.themeRefs) ? node.themeRefs : [];
            const existingHints = Array.isArray(node.themeRefHints) ? node.themeRefHints : [];
            if (importMode === "append" && existingPrompts.some((p) => String(p || "").trim())) {
              node.fields.prompt = [...existingPrompts, ...newPrompts];
              node.themeRefs = [...existingRefs, ...newPrompts.map(() => [])];
              node.themeRefHints = [...existingHints, ...newHints];
              if (hasAnyLayout) {
                const baseL = existingLayouts.length ? existingLayouts : existingPrompts.map(() => "");
                const fallbackL = baseL[0] || newLayouts.find(Boolean) || "";
                const paddedBase = existingPrompts.map((_, i) => baseL[i % baseL.length] || fallbackL);
                node.fields.layout = [...paddedBase, ...newLayouts.map((c) => c || fallbackL)];
                if (!node.fieldOrder.includes("layout")) node.fieldOrder.push("layout");
              }
            } else {
              node.fields.prompt = newPrompts;
              node.themeRefs = newPrompts.map(() => []);
              node.themeRefHints = newHints;
              if (hasAnyLayout) {
                const fallbackL = existingLayouts[0] || newLayouts.find(Boolean) || "EC-001";
                node.fields.layout = newLayouts.map((c, i) => c || existingLayouts[i % Math.max(1, existingLayouts.length)] || fallbackL);
                if (!node.fieldOrder.includes("layout")) node.fieldOrder.push("layout");
              }
            }
            const firstRowRatio = rows.find((r) => r.ratio)?.ratio;
            if (firstRowRatio && Array.isArray(node.fields?.ratio)) {
              node.fields.ratio = [firstRowRatio];
            }
            if ((node.fields.prompt || []).length > 1) node.mode = "zip";
            syncEcommerceHabitFromNode();
            recordEdit(true);
            toast(`已导入 ${rows.length} 页分镜（按顺序一一配对）`);
          };
          openCanvasDirectTableImportModal({
            node,
            catalog,
            modelRef: state.assistantModelRef || readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
            onApplyDirect: ({ rows: imported, varColumns, importMode }) => {
              const sheet = promoteFieldsToSheet(node);
              const newRows = imported.map((r) => createSheetRow(r));
              if (importMode === "overwrite") {
                sheet.rows = newRows;
                sheet.varColumns = [...varColumns];
              } else if (sheet.rows.length === 1 && !sheet.rows[0].prompt && !sheet.rows[0].text) {
                sheet.rows = newRows;
                sheet.varColumns = [...new Set([...(sheet.varColumns || []), ...varColumns])];
              } else {
                sheet.rows = [...sheet.rows, ...newRows];
                sheet.varColumns = [...new Set([...(sheet.varColumns || []), ...varColumns])];
              }
              recordEdit(true);
              toast(`✓ 已导入 ${newRows.length} 行到批量数据表`);
              openBatchSheetForParamsNode(node);
            },
            onApplyAI: applyAITableRows,
          });
        },
      }, "📊 表格导入");
      const splitBtn = el("button", {
        type: "button",
        class: "pc-add-candidate",
        style: { flexShrink: "0", color: "var(--accent)", borderColor: "color-mix(in srgb, var(--accent) 42%, var(--line))" },
        title: "用 AI 把当前主题自动拆分为多页不同场景的连载分镜（自动保留你的画风与参考图）",
        onClick: () => {
          const seed = String(values.find((v) => String(v || "").trim()) || "").trim();
          if (!seed) {
            toast("请先在上方「主题 1」填入一个故事主题，再用 AI 拆分多页分镜");
            return;
          }
          const linkedOut = (state.graph?.nodes || []).find((n) =>
            n.type === "output" && (state.graph?.edges || []).some((e) => e.from === node.id && e.to === n.id)
          ) || primaryOutputNode();
          const defCnt = linkedOut && Number(linkedOut.repeat || 1) > 1 ? Math.min(24, Math.max(2, Number(linkedOut.repeat))) : 6;
          openSplitScenesModal(node, linkedOut, defCnt);
        },
      }, "✨ AI 拆为多页");
      wrap.appendChild(el("div", { class: "row", style: { gap: "6px", alignItems: "stretch", flexWrap: "wrap" } }, addBtn, tableBtn, splitBtn));
    } else {
      wrap.appendChild(addBtn);
    }

    return wrap;
  }

  function buildMatchingBlock(node, isGuided = false) {
    const outInfo = node.type === "output" ? expandOutputNode(node) : null;
    const sources = node.type === "parameters"
      ? buildParametersFieldSources(node)
      : upstreamSources(node.id);
    const expanded = expandRowsFromSources(sources, node.mode || "cartesian");
    const box = el("div", { class: "pc-matching-preview" });

    if (expanded.error) {
      box.appendChild(el("p", { class: "badge badge-warn" }, expanded.error));
      return box;
    }

    const varying = sources.filter((s) => (s.values?.length || s.count || 0) > 1);
    if (varying.length > 1 || node.type === "parameters" || node.type === "combine") {
      const cart = expandRowsFromSources(sources, "cartesian");
      const zip = expandRowsFromSources(sources, "zip");
      const curMode = node.mode || "cartesian";
      const cartHint = varying.length >= 2 ? `${varying.map((s) => `${(s.values || []).length}`).join("×")}=${cart.count} 组` : `共 ${cart.count} 组`;
      const zipHint = zip.error ? "数量不同需对齐" : (varying.length >= 2 ? `按序配对 · 共 ${zip.count} 组` : `共 ${zip.count} 组`);
      box.appendChild(el("div", { class: "pc-match-choices", role: "group", "aria-label": "搭配方式" },
        el("button", {
          type: "button",
          "aria-pressed": String(curMode === "cartesian"),
          onClick: () => { node.mode = "cartesian"; recordEdit(true); },
        }, el("strong", null, "逐个交叉搭配"), el("span", null, cartHint)),
        el("button", {
          type: "button",
          "aria-pressed": String(curMode === "zip"),
          onClick: () => { node.mode = "zip"; recordEdit(true); },
        }, el("strong", null, "按顺序一一配对"), el("span", null, zipHint))
      ));
    }

    const sampleRows = (outInfo ? outInfo.rows : expanded.rows).slice(0, isGuided ? 6 : 3);
    if (sampleRows.length) {
      box.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } }, `预览组合 (${(outInfo ? outInfo.count : expanded.count)} 项)：`));
      const ol = el("ol", { class: "pc-match-examples" });
      sampleRows.forEach((row, idx) => {
        const li = el("li", null, el("span", { class: "muted mono" }, `${idx + 1}.`));
        const valsWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", minWidth: "0" } });
        Object.keys(PARAM_LABELS).forEach((fk) => {
          if (!hasOwn(row, fk)) return;
          if (fk === "refs") {
            const refItems = normalizeRefList(row[fk]);
            refItems.slice(0, 4).forEach((r, ri) => {
              const shortTag = (r.note || r.label || r.role || `图${ri + 1}`).slice(0, 12);
              valsWrap.appendChild(el("span", { class: "pc-match-ref-pill", title: r.note || r.label || `参考图 ${ri + 1}` },
                bindLocalImgFallback(el("img", { src: localImg(r.path), alt: "" }), { compact: true }),
                shortTag
              ));
            });
            return;
          }
          const info = formatValueSummary(fk, row[fk]);
          if (!info.text) return;
          valsWrap.appendChild(el("span", { style: { display: "inline-flex", alignItems: "center", gap: "3px" } },
            info.img
              ? (info.local
                  ? bindLocalImgFallback(el("img", { src: localImg(info.img), alt: "" }), { compact: true })
                  : bindRemoteImgRetry(el("img", { src: packImg(info.img), alt: "" })))
              : null,
            info.text.slice(0, 26)
          ));
        });
        li.appendChild(valsWrap);
        ol.appendChild(li);
      });
      box.appendChild(ol);
    }
    return box;
  }

  // ==================== Node Card Renderer ====================
  function duplicateNode(node) {
    const copy = cloneData(node);
    copy.id = uid(node.type);
    copy.x = Math.round((node.x || 40) + 36);
    copy.y = Math.round((node.y || 40) + 36);
    if (copy.type === "output") delete copy.runId;
    if (copy.type === "device_mockup") { copy.mockupPath = ""; copy.aiDeskPath = ""; }
    if (copy.type === "custom_node") { copy.lastOutput = null; }
    if (copy.type === "copy") copy.result = null;
    if (copy.type === "post") { copy.postId = ""; copy.postSig = ""; copy.preview = null; copy.textConflict = false; }
    if (copy.type === "batch_runner" || copy.type === "novel_director") copy.batchId = "";
    state.graph.nodes.push(copy);
    state.selectedId = copy.id;
    recordEdit(true);
    inkFeedback("已复制节点", { icon: "copy" });
  }

  function renderNodeCard(node, guidedMode = false) {
    try {
      return renderNodeCardInner(node, guidedMode);
    } catch (err) {
      console.error("[canvas] renderNodeCard failed:", node, err);
      const fallbackCard = el("section", {
        class: "pc-node",
        dataset: { card: node?.id || uid("err") },
        style: guidedMode ? {} : { left: `${node?.x || 36}px`, top: `${node?.y || 36}px` },
      },
        el("header", null,
          el("strong", null, nodeShortName(node)),
          el("div", { class: "pc-node-head-acts" },
            el("button", {
              type: "button",
              class: "icon-btn",
              style: { width: "24px", height: "24px" },
              title: "移除异常节点",
              onClick: (e) => {
                e.stopPropagation();
                state.graph.nodes = state.graph.nodes.filter((n) => n.id !== node?.id);
                state.graph.edges = state.graph.edges.filter((ed) => ed.from !== node?.id && ed.to !== node?.id);
                recordEdit(true);
              },
            }, "×")
          )
        ),
        el("div", { class: "pc-node-body" },
          el("div", { class: "badge badge-warn", style: { whiteSpace: "normal", lineHeight: "1.45" } },
            `节点数据格式已自动隔离（${err?.message || "渲染异常"}），可移除后重新添加`
          )
        )
      );
      return fallbackCard;
    }
  }

  function renderNodeCardInner(node, guidedMode = false) {
    const titleText = node.type === "reference" ? (node.title || (node.sourceMode === "generate" ? "第1步 · 角色定妆" : "参考图"))
      : node.type === "parameters" ? (node.title || "出图参数")
      : node.type === "parameter" ? (PARAM_LABELS[node.parameter] || node.parameter)
      : node.type === "combine" ? "参数组合"
      : node.type === "device_mockup" ? (node.title || "多设备样机与打包")
      : node.type === "custom_node" ? `${node.icon ? node.icon + " " : ""}${node.title || "AI 自定义节点"}`
      : node.type === "copy" ? (node.title || "文案生成")
      : node.type === "post" ? (node.title || "笔记")
      : node.type === "persona" ? (node.title || "博主身份")
      : node.type === "topics" ? (node.title || "批量选题清单")
      : node.type === "batch_runner" ? (node.title || "轮询出图 + 文案")
      : node.type === "novel_book" ? (node.title || "小说导入与管理")
      : node.type === "novel_source" ? (node.title || "本章原文与分集")
      : node.type === "novel_bible" ? (node.title || "角色与场景设定")
      : node.type === "novel_director" ? (node.title || "分镜审稿与出图")
      : node.type === "novel_video" ? (node.title || "漫剧视频合成")
      : (node.title || "批量出图");

    const typeCls = node.type === "parameters" ? " pc-parameter-group"
      : node.type === "reference" ? " pc-reference-node"
      : node.type === "output" ? " pc-output-node"
      : node.type === "device_mockup" ? " pc-device-mockup-node"
      : node.type === "custom_node" ? " pc-custom-node"
      : node.type === "copy" ? " pc-copy-node"
      : node.type === "post" ? " pc-post-node"
      : node.type === "persona" ? " pc-xhs-persona-node"
      : node.type === "topics" ? " pc-xhs-topics-node"
      : node.type === "batch_runner" ? " pc-xhs-batch-node"
      : node.type === "novel_book" ? " pc-novel-book-node"
      : node.type === "novel_source" ? " pc-novel-source-node"
      : node.type === "novel_bible" ? " pc-novel-bible-node"
      : node.type === "novel_director" ? " pc-novel-director-node"
      : node.type === "novel_video" ? " pc-novel-video-node"
      : "";

    let execState = novelPromo?.getNodeExecutionState ? novelPromo.getNodeExecutionState(node) : null;
    if (!execState && node.type === "batch_runner" && node.batchId) {
      const bLive = xhsBatch?.getBatchDetail?.(node.batchId);
      if (bLive?.batch?.status === "running") {
        const st = bLive.stats || {};
        const p = st.totalImages > 0 ? Math.round(((st.doneImages || 0) / st.totalImages) * 100) : 0;
        execState = { status: "executing", badge: st.totalImages > 0 ? `⚡ ${st.doneImages || 0}/${st.totalImages} 图` : "⚡ 运行中", pct: p };
      } else if ((bLive?.stats?.doneImages || 0) > 0) {
        execState = { status: "done", badge: `✓ ${bLive.stats.doneImages} 图` };
      }
    } else if (!execState && node.type === "reference") {
      if (refPortraitBusyIds.has(node.id)) {
        execState = { status: "executing", badge: "⚡ 定妆中", pct: 0 };
      } else if (node.sourceMode === "generate" && (node.refs || []).length > 0) {
        execState = { status: "done", badge: "✓ 已锁角色" };
      }
    } else if (!execState && node.type === "output" && node.runId) {
      const runObj = state.runsById.get(node.runId);
      if (runObj && (runObj.status === "running" || runObj.status === "queued")) {
        execState = { status: "executing", badge: "⚡ 生图中", pct: 0 };
      } else if (runObj?.status === "done") {
        execState = { status: "done", badge: "✓ 已出图" };
      }
    }
    const comfyCls = execState?.status === "executing"
      ? " is-comfy-executing"
      : (execState?.status === "done" ? " is-comfy-done" : "");

    const card = el("section", {
      class: "pc-node" + typeCls + comfyCls + (guidedMode ? " pc-parameter-guided" : "") + (state.selectedId === node.id ? " is-selected" : ""),
      dataset: { card: node.id },
      style: guidedMode ? {} : { left: `${node.x || 36}px`, top: `${node.y || 36}px` },
    });

    if (!guidedMode) {
      const hasCustomOnBoard = state.graph.nodes.some((n) => n.type === "custom_node");
      const hasIn = node.type === "reference" || node.type === "output" || node.type === "combine" || node.type === "device_mockup" || node.type === "custom_node" || (node.type === "parameters" && hasCustomOnBoard) || node.type === "copy" || node.type === "post" || node.type === "topics" || node.type === "batch_runner" || node.type === "novel_source" || node.type === "novel_bible" || node.type === "novel_director" || node.type === "novel_video";
      const hasOut = node.type !== "post" && node.type !== "batch_runner" && node.type !== "novel_video";
      if (hasIn) {
        let suppressInClick = false;
        const inPort = el("button", {
          type: "button",
          class: "pc-port pc-port-in" + (state.graph.edges.some((e) => e.to === node.id) ? " is-linked" : ""),
          dataset: { port: "in", node: node.id },
          title: "输入锚点：按住向左拖线快速接入上游节点，或点击完成连线",
          "aria-label": `${titleText}输入锚点`,
          onClick: (e) => {
            e.stopPropagation();
            if (suppressInClick) { suppressInClick = false; return; }
            if (!state.connectFrom) return toast("请先从上游节点右侧输出圆点拖线，或按住此圆点向左拖出上游节点");
            const err = canConnect(state.connectFrom, node.id);
            if (err) return toast(err);
            state.graph.edges.push({ id: uid("edge"), from: state.connectFrom, to: node.id });
            state.connectFrom = "";
            novelPromo?.syncBookPipelineDownstream?.();
            recordEdit(true);
          },
        }, el("span"));

        inPort.addEventListener("pointerdown", (e) => {
          if (e.button !== 0) return;
          e.stopPropagation();
          closeCtxMenu();
          const sx = e.clientX;
          const sy = e.clientY;
          dragWireState = { nodeId: node.id, direction: "in", startX: sx, startY: sy, curX: 0, curY: 0, active: false };
          const onMove = (me) => {
            if (!dragWireState) return;
            if (!dragWireState.active && Math.hypot(me.clientX - sx, me.clientY - sy) > 5) {
              dragWireState.active = true;
              state.connectFrom = "";
              updatePortsHighlight();
            }
            if (dragWireState.active) {
              const wp = clientToWorld(me.clientX, me.clientY);
              dragWireState.curX = wp.x;
              dragWireState.curY = wp.y;
              drawPreviewWire();
            }
          };
          const onUp = (ue) => {
            window.removeEventListener("pointermove", onMove);
            window.removeEventListener("pointerup", onUp);
            window.removeEventListener("pointercancel", onUp);
            if (dragWireState?.active) {
              suppressInClick = true;
              const targetId = findSnappedPort(ue.clientX, ue.clientY, node.id, "out");
              const dropWp = clientToWorld(ue.clientX, ue.clientY);
              dragWireState = null;
              if (targetId && !canConnect(targetId, node.id)) {
                state.graph.edges.push({ id: uid("edge"), from: targetId, to: node.id });
                novelPromo?.syncBookPipelineDownstream?.();
                recordEdit(true);
              } else {
                const boardRect = scrollBoard.getBoundingClientRect();
                const inBoard = ue.clientX >= boardRect.left && ue.clientX <= boardRect.right && ue.clientY >= boardRect.top && ue.clientY <= boardRect.bottom;
                if (inBoard) {
                  openWireConnectMenu(node, "in", ue.clientX, ue.clientY, dropWp.x, dropWp.y);
                } else {
                  drawEdges();
                  updatePortsHighlight();
                }
              }
            } else {
              dragWireState = null;
            }
          };
          window.addEventListener("pointermove", onMove);
          window.addEventListener("pointerup", onUp);
          window.addEventListener("pointercancel", onUp);
        });
        card.appendChild(inPort);
      }
      if (hasOut) {
        let suppressClick = false;
        const outPort = el("button", {
          type: "button",
          class: "pc-port pc-port-out" + (state.graph.edges.some((e) => e.from === node.id) ? " is-linked" : ""),
          dataset: { port: "out", node: node.id },
          title: "输出锚点：拖线到空白处松手快速接入下游节点，或拖到目标圆点连线",
          "aria-label": `${titleText}输出锚点`,
          onClick: (e) => {
            e.stopPropagation();
            if (suppressClick) { suppressClick = false; return; }
            state.connectFrom = state.connectFrom === node.id ? "" : node.id;
            updatePortsHighlight();
          },
        }, el("span"));

        // Drag-to-wire with live Bezier preview + quick-connect menu on empty drop (#155, #267)
        outPort.addEventListener("pointerdown", (e) => {
          if (e.button !== 0) return;
          e.stopPropagation();
          closeCtxMenu();
          const sx = e.clientX;
          const sy = e.clientY;
          dragWireState = { nodeId: node.id, fromId: node.id, direction: "out", startX: sx, startY: sy, curX: 0, curY: 0, active: false };
          const onMove = (me) => {
            if (!dragWireState) return;
            if (!dragWireState.active && Math.hypot(me.clientX - sx, me.clientY - sy) > 5) {
              dragWireState.active = true;
              state.connectFrom = "";
              updatePortsHighlight();
            }
            if (dragWireState.active) {
              const wp = clientToWorld(me.clientX, me.clientY);
              dragWireState.curX = wp.x;
              dragWireState.curY = wp.y;
              drawPreviewWire();
            }
          };
          const onUp = (ue) => {
            window.removeEventListener("pointermove", onMove);
            window.removeEventListener("pointerup", onUp);
            window.removeEventListener("pointercancel", onUp);
            if (dragWireState?.active) {
              suppressClick = true;
              const targetId = findSnappedInPort(ue.clientX, ue.clientY, node.id);
              const dropWp = clientToWorld(ue.clientX, ue.clientY);
              dragWireState = null;
              if (targetId && !canConnect(node.id, targetId)) {
                state.graph.edges.push({ id: uid("edge"), from: node.id, to: targetId });
                novelPromo?.syncBookPipelineDownstream?.();
                recordEdit(true);
              } else {
                const boardRect = scrollBoard.getBoundingClientRect();
                const inBoard = ue.clientX >= boardRect.left && ue.clientX <= boardRect.right && ue.clientY >= boardRect.top && ue.clientY <= boardRect.bottom;
                if (inBoard) {
                  openWireConnectMenu(node, "out", ue.clientX, ue.clientY, dropWp.x, dropWp.y);
                } else {
                  drawEdges();
                  updatePortsHighlight();
                }
              }
            } else {
              dragWireState = null;
            }
          };
          window.addEventListener("pointermove", onMove);
          window.addEventListener("pointerup", onUp);
          window.addEventListener("pointercancel", onUp);
        });
        card.appendChild(outPort);
      }
    }

    const headTitleEl = (node.type === "reference" || node.type === "copy" || node.type === "post" || node.type === "device_mockup" || node.type === "custom_node")
      ? (() => {
          const fallbackTitle = node.type === "copy" ? "文案生成"
            : node.type === "post" ? "笔记"
            : node.type === "device_mockup" ? "多设备样机与打包"
            : node.type === "custom_node" ? "AI 自定义节点"
            : "参考图";
          const inp = el("input", {
            type: "text",
            class: "pc-node-title-in",
            value: node.title || fallbackTitle,
            "aria-label": `${fallbackTitle}节点名称`,
          });
          inp.addEventListener("input", () => { node.title = inp.value; recordEdit(false); });
          return inp;
        })()
      : el("strong", null, titleText);

    const execPillEl = execState?.badge
      ? el("span", {
          class: "pc-node-exec-pill " + (execState.status === "executing" ? "is-executing" : "is-done"),
          title: execState.stage || execState.badge,
        }, execState.badge)
      : null;

    const headActs = el("div", { class: "pc-node-head-acts" },
      execPillEl,
      !guidedMode
        ? el("button", {
            type: "button",
            class: "icon-btn",
            style: { width: "24px", height: "24px", fontSize: "12px" },
            title: "复制节点",
            "aria-label": `复制${titleText}`,
            onClick: (e) => { e.stopPropagation(); duplicateNode(node); },
          }, "❐")
        : null,
      el("button", {
        type: "button",
        class: "icon-btn",
        style: { width: "24px", height: "24px" },
        title: "移除节点",
        "aria-label": `移除${titleText}`,
        onClick: (e) => {
          e.stopPropagation();
          state.graph.nodes = state.graph.nodes.filter((n) => n.id !== node.id);
          state.graph.edges = state.graph.edges.filter((ed) => ed.from !== node.id && ed.to !== node.id);
          if (state.view === "guided" && !canGuide()) state.view = "free";
          recordEdit(true);
        },
      }, "×")
    );

    const head = el("header", null, headTitleEl, headActs);

    if (!guidedMode) {
      head.addEventListener("pointerdown", (e) => {
        if (e.button !== 0 || e.target.closest("button, input")) return;
        e.stopPropagation();
        closeCtxMenu();
        state.selectedId = node.id;
        head.classList.add("is-dragging");
        const sx = e.clientX, sy = e.clientY, ox = node.x || 0, oy = node.y || 0;
        const onMove = (me) => {
          node.x = Math.round(ox + (me.clientX - sx) / state.scale);
          node.y = Math.round(oy + (me.clientY - sy) / state.scale);
          card.style.left = `${node.x}px`;
          card.style.top = `${node.y}px`;
          drawEdges();
        };
        const onUp = () => {
          head.classList.remove("is-dragging");
          window.removeEventListener("pointermove", onMove);
          window.removeEventListener("pointerup", onUp);
          window.removeEventListener("pointercancel", onUp);
          recordEdit(false);
        };
        window.addEventListener("pointermove", onMove);
        window.addEventListener("pointerup", onUp);
        window.addEventListener("pointercancel", onUp);
      });
    }

    const body = el("div", { class: "pc-node-body" });

    if (node.type === "reference") {
      const srcMode = node.sourceMode === "generate" ? "generate" : "upload";
      const curMode = node.refMode === "variants" ? "variants" : "bundle";
      const rawTitle = extractCharacterShortName(node);
      const lockedPaths = new Set((node.refs || []).map((r) => normalizeRefPathKey(r.path)).filter(Boolean));
      const lockCandidatePath = (cand) => {
        if (!cand?.path) return;
        const nextRef = {
          path: cand.path,
          label: cand.label || `${rawTitle}定妆照`,
          role: node.defaultRole || "角色长相",
          note: String(node.defaultNote || "").trim() || `保持${rawTitle}五官、发型与核心服饰特征一致`,
          source: "work",
        };
        node.refs = [nextRef];
        expandedRefCandIds.delete(node.id);
        recordEdit(true);
      };

      // Top 2-tab switch: ✨ 先生成角色图 | 📤 已有图选图
      body.appendChild(el("div", { class: "pc-ref-source-tabs", role: "tablist", "aria-label": "角色图来源方式" },
        el("button", {
          type: "button",
          role: "tab",
          class: "pc-ref-source-tab" + (srcMode === "generate" ? " is-active" : ""),
          "aria-selected": String(srcMode === "generate"),
          onClick: () => {
            node.sourceMode = "generate";
            if (!node.defaultRole) node.defaultRole = "角色长相";
            recordEdit(true);
          },
        }, "✨ 先生成角色图"),
        el("button", {
          type: "button",
          role: "tab",
          class: "pc-ref-source-tab" + (srcMode === "upload" ? " is-active" : ""),
          "aria-selected": String(srcMode === "upload"),
          onClick: () => {
            node.sourceMode = "upload";
            recordEdit(true);
          },
        }, "📤 已有图选图")
      ));

      // Upstream chained output -> reference support: let user click finished upstream images to lock!
      const upstreamOutputs = (state.graph?.edges || [])
        .filter((e) => e.to === node.id)
        .map((e) => (state.graph?.nodes || []).find((n) => n.id === e.from && n.type === "output"))
        .filter(Boolean);
      if (upstreamOutputs.length) {
        const upImgs = [];
        for (const uo of upstreamOutputs) {
          const rObj = uo.runId ? state.runsById.get(uo.runId) : null;
          for (const im of (rObj?.images || [])) {
            if (im && im.status === "done" && im.path) {
              upImgs.push({ path: im.path, thumb: im.thumb || im.path, label: im.theme || `${uo.title || "上游成品"}` });
            }
          }
        }
        const upBox = el("div", { class: "pc-ref-anchor-box" },
          el("span", { class: "pc-ref-anchor-label" }, upImgs.length ? `🔗 来自上游出图（点击锁定为本节点参考图）` : `🔗 已连接上游出图节点（上游出图完成后自动出现在这里）`)
        );
        if (upImgs.length) {
          const grid = el("div", { class: "pc-ref-cand-grid" });
          upImgs.slice(0, 6).forEach((cand) => {
            const isLocked = lockedPaths.has(cand.path);
            grid.appendChild(el("button", {
              type: "button",
              class: "pc-ref-cand-item" + (isLocked ? " is-locked" : ""),
              title: isLocked ? "已锁定为参考图（点击可保持）" : "点击锁定为本节点参考图",
              onClick: () => lockCandidatePath(cand),
            },
              bindLocalImgFallback(el("img", { src: localImg(cand.thumb || cand.path), alt: cand.label || "上游成品" }), { compact: true }),
              el("span", { class: "pc-ref-cand-badge" }, isLocked ? "✓ 已锁定" : "选用")
            ));
          });
          upBox.appendChild(grid);
        }
        body.appendChild(upBox);
      }

      if (srcMode === "generate") {
        const anchorTa = el("textarea", {
          class: "pc-ref-anchor-input",
          rows: 3,
          value: node.defaultNote || "",
          placeholder: `描述「${rawTitle}」的五官、发型、标志穿搭与配色（例如：圆框眼镜、短发、薄荷绿连帽卫衣）…`,
          "aria-label": "角色外貌与穿搭描述",
        });
        anchorTa.value = node.defaultNote || "";
        const initialMulti = parseMultiCharacterCastingNote(node.defaultNote || "");
        let lastMultiCount = initialMulti.length;
        anchorTa.addEventListener("input", () => {
          node.defaultNote = anchorTa.value;
          recordEdit(false);
        });
        anchorTa.addEventListener("blur", () => {
          const curMultiCount = parseMultiCharacterCastingNote(node.defaultNote || "").length;
          if (curMultiCount !== lastMultiCount) {
            lastMultiCount = curMultiCount;
            recordEdit(true);
          }
        });
        body.appendChild(el("div", { class: "pc-ref-anchor-box" },
          el("span", { class: "pc-ref-anchor-label" }, `🪪 第 1 步 · 设定「${rawTitle}」外貌与穿搭（单人）`),
          anchorTa
        ));

        if (initialMulti.length >= 2) {
          body.appendChild(el("div", {
            class: "pc-stage-gate-banner",
            style: { background: "color-mix(in srgb, #d97706 10%, var(--paper))", borderColor: "color-mix(in srgb, #d97706 38%, var(--line))" },
          },
            el("div", { class: "pc-stage-gate-text" },
              `⚠ 检测到 ${initialMulti.length} 位角色（${initialMulti.map((c) => c.name).join("、")}）写在同一张卡中，请一角一卡各自生成三/四视图防串脸：`
            ),
            el("button", {
              type: "button",
              class: "pc-stage-gate-btn",
              onClick: () => splitMultiCharacterRefNodeInCanvas(node),
            }, `✂ 拆分为 ${initialMulti.length} 个独立角色节点`)
          ));
        }

        const curView = resolveRefPortraitView(node);
        const curCount = Math.max(1, Math.min(6, Number(node.portraitCount || 1) || 1));
        const styleCode = inferCanvasPrimaryStyleCode();
        const castCntIn = el("input", {
          type: "number",
          class: "input pc-architect-qcfg-num",
          min: "1",
          max: "6",
          value: String(curCount),
          style: { width: "44px" },
          title: "自由输入定妆候选张数（1~6 张）",
          "aria-label": "定妆候选张数",
        });
        castCntIn.value = String(curCount);
        castCntIn.addEventListener("change", () => {
          node.portraitCount = Math.max(1, Math.min(6, Math.round(Number(castCntIn.value) || 1)));
          castCntIn.value = String(node.portraitCount);
          recordEdit(true);
        });
        body.appendChild(el("div", { class: "pc-ref-inline-opts" },
          el("div", { class: "pc-ref-pill-group", role: "group", "aria-label": "定妆视图与比例" },
            ...[
              ["three_view", "三视图 16:9", "16:9"],
              ["four_view", "四视图 16:9", "16:9"],
              ["full_body", "全身 3:4", "3:4"],
              ["headshot", "头像 1:1", "1:1"],
            ].map(([vk, vl, vr]) => el("button", {
              type: "button",
              class: "pc-ref-opt-pill" + (curView === vk ? " is-active" : ""),
              onClick: () => { node.portraitView = vk; node.portraitRatio = vr; recordEdit(true); },
            }, vl))
          ),
          el("div", { class: "pc-ref-pill-group", role: "group", "aria-label": "候选张数" },
            ...[1, 2].map((cnt) => el("button", {
              type: "button",
              class: "pc-ref-opt-pill" + (curCount === cnt ? " is-active" : ""),
              onClick: () => { node.portraitCount = cnt; recordEdit(true); },
            }, `${cnt}张`)),
            castCntIn,
            el("span", { class: "muted", style: { fontSize: "10.5px" } }, "张")
          ),
          el("span", { class: "muted", style: { fontSize: "10.5px" } }, `画风 ${styleCode}`)
        ));

        // Merge candidates from locked refs + active genRunId + persisted genCandidates
        // using normalized path keys so the same image never appears twice (#640).
        const candList = [];
        const seenCand = new Set();
        const pushCand = (c) => {
          const key = normalizeRefPathKey(c?.path);
          if (!key || seenCand.has(key)) return;
          seenCand.add(key);
          candList.push({ ...c, _key: key });
        };
        for (const r of (node.refs || [])) pushCand({ path: r.path, thumb: r.path, label: r.label || `${rawTitle}定妆` });
        const liveRun = node.genRunId ? state.runsById.get(node.genRunId) : null;
        for (const im of (liveRun?.images || [])) {
          if (im && im.status === "done" && im.path) {
            pushCand({ path: im.path, thumb: im.thumb || im.path, label: `${rawTitle}定妆` });
          }
        }
        for (const c of (node.genCandidates || [])) pushCand(c);

        const isBusy = refPortraitBusyIds.has(node.id);
        body.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm " + (candList.length ? "" : "btn-primary") + " pc-ref-stage-run-btn",
          disabled: isBusy,
          onClick: () => void runInlineRefPortrait(node, false),
        }, isBusy
          ? "⏳ 正在绘制角色定妆图，完成后自动锁定…"
          : (candList.length ? "🔄 再生成一批定妆图挑选" : `▶ 生成「${rawTitle}」角色定妆图（第 1 步）`)
        ));

        if (candList.length) {
          const aspectClass = (curView === "three_view" || curView === "four_view")
            ? "is-wide"
            : (curView === "headshot" ? "is-square" : "is-tall");
          const buildCandCard = (cand, isLocked, extraCls = "") => el("div", {
            class: `pc-ref-cand-item${isLocked ? " is-locked" : ""}${extraCls ? " " + extraCls : ""}`,
          },
            bindLocalImgFallback(el("img", {
              src: localImg(cand.thumb || cand.path),
              alt: cand.label || "角色定妆候选",
              title: isLocked ? "当前已锁定用于后续套图（点击放大预览）" : "点击锁定这张定妆图用于后续套图",
              onClick: () => {
                if (isLocked) openImageLightbox(cand.path, cand.label || `${rawTitle}定妆照`);
                else lockCandidatePath(cand);
              },
            }), { compact: true }),
            el("button", {
              type: "button",
              class: "pc-ref-cand-badge",
              onClick: (e) => { e.stopPropagation(); lockCandidatePath(cand); },
            }, isLocked ? "✓ 已锁定" : "设为锁定"),
            el("button", {
              type: "button",
              class: "pc-ref-cand-zoom",
              title: "放大查看大图",
              onClick: (e) => { e.stopPropagation(); openImageLightbox(cand.path, cand.label || `${rawTitle}定妆照`); },
            }, "🔍")
          );

          const lockedCand = candList.find((c) => lockedPaths.has(c._key));
          const otherCands = lockedCand
            ? candList.filter((c) => c._key !== lockedCand._key)
            : [];

          if (lockedCand) {
            body.appendChild(el("div", { class: "pc-ref-cand-grid is-single" }, buildCandCard(lockedCand, true, aspectClass)));
            if (otherCands.length > 0) {
              const isExpanded = expandedRefCandIds.has(node.id);
              body.appendChild(el("button", {
                type: "button",
                class: "pc-ref-cand-toggle",
                onClick: () => {
                  if (isExpanded) expandedRefCandIds.delete(node.id);
                  else expandedRefCandIds.add(node.id);
                  renderWorkspace();
                },
              }, isExpanded ? `收起其他 ${otherCands.length} 张候选 ▴` : `切换其他 ${otherCands.length} 张候选 ▾`));
              if (isExpanded) {
                body.appendChild(el("div", { class: "pc-ref-cand-grid" }, ...otherCands.slice(0, 4).map((c) => buildCandCard(c, false, ""))));
              }
            }
          } else {
            const isSingle = candList.length === 1;
            body.appendChild(el("div", { class: "pc-ref-cand-grid" + (isSingle ? " is-single" : "") },
              ...candList.slice(0, 4).map((c) => buildCandCard(c, false, isSingle ? aspectClass : ""))
            ));
          }
          body.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } },
            lockedCand
              ? `✅ 已锁定「${rawTitle}」定妆图，将自动带入右侧后续所有套图。`
              : "👆 点击上方任意定妆图即可锁定并传给右侧套图。"
          ));
          if (lockedCand || (node.refs && node.refs.length > 0)) {
            const imgPath = lockedCand?.path || node.refs?.[0]?.path || "";
            const hasLink = Boolean(node.sourceAssetRef?.kitId && node.sourceAssetRef?.itemId);
            body.appendChild(el("div", { class: "row", style: { gap: "6px", marginTop: "6px" } },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { width: "100%" },
                onClick: () => {
                  const kindMap = { "角色长相": "character", "服装道具": "prop", "场景氛围": "scene" };
                  void openSaveToAssetKitModal({
                    kind: node.sourceAssetRef?.kind || kindMap[node.defaultRole] || "character",
                    name: rawTitle,
                    description: String(node.defaultNote || "").trim(),
                    imagePath: imgPath,
                    styleId: String(node.style || "").trim(),
                    targetKitId: String(node.targetAssetKitId || "").trim(),
                    sourceAssetRef: node.sourceAssetRef || null,
                    onSaved: (saved) => {
                      node.sourceAssetRef = { kitId: saved.kitId, kind: saved.kind, itemId: saved.itemId };
                      recordEdit(true);
                    },
                  });
                },
              }, hasLink ? "↑ 回写更新 / 存为新造型" : "⭐ 存入资产库")
            ));
          }
        } else {
          body.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } },
            "💡 先在这里生成 1~2 张定妆图并锁定，右侧「批量出套图」就能自动保持角色长相一致。"
          ));
        }
      } else {
        body.appendChild(el("div", { class: "pc-ref-mode-row", role: "group", "aria-label": "参考图组合模式" },
          el("button", {
            type: "button",
            class: "pc-ref-mode-btn",
            "aria-pressed": String(curMode === "bundle"),
            onClick: () => { node.refMode = "bundle"; recordEdit(true); },
          }, el("strong", null, "每张都带上"), el("span", null, "全篇每页都会出现")),
          el("button", {
            type: "button",
            class: "pc-ref-mode-btn",
            "aria-pressed": String(curMode === "variants"),
            onClick: () => { node.refMode = "variants"; recordEdit(true); },
          }, el("strong", null, "轮流换着画"), el("span", null, "多张图轮流对比测试"))
        ));
        body.appendChild(renderReferenceItemsEditor(node.refs || [], {
          defaultRole: node.defaultRole || "角色长相",
          defaultNote: node.defaultNote || "",
          onChange: (next, shouldReRender) => {
            node.refs = next;
            recordEdit(shouldReRender);
          },
        }));
        if (!(node.refs || []).length) {
          const showAnchor = Boolean(String(node.defaultNote || "").trim()) || (node.defaultRole || "角色长相") === "角色长相";
          if (showAnchor) {
            const anchorTa = el("textarea", {
              class: "pc-ref-anchor-input",
              rows: 2,
              value: node.defaultNote || "",
              placeholder: "写一句角色外貌锚点（如：小灵通，圆框眼镜短发、薄荷绿连帽卫衣），选图时自动锁定",
              "aria-label": "角色外貌锚点说明",
            });
            anchorTa.value = node.defaultNote || "";
            anchorTa.addEventListener("input", () => {
              node.defaultNote = anchorTa.value;
              recordEdit(false);
            });
            body.appendChild(el("div", { class: "pc-ref-anchor-box" },
              el("span", { class: "pc-ref-anchor-label" }, "🪪 角色外貌锚点（锁定五官发型与穿搭）"),
              anchorTa
            ));
          }
          body.appendChild(el("button", {
            type: "button",
            class: "pc-ref-gen-btn",
            onClick: () => {
              node.sourceMode = "generate";
              if (!node.defaultRole) node.defaultRole = "角色长相";
              recordEdit(true);
            },
          }, "✨ 还没现成图？切换到「先生成角色图」"));
          body.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } },
            "💡 放这里的角色/参考图会自动出现在每一页；如果某个角色只出现在单独一页，直接在「出图参数」对应主题下方点「＋ 本页专属角色」即可。"
          ));
        }
      }
    } else if (node.type === "parameters") {
      const promptCount = Array.isArray(node.fields?.prompt) ? node.fields.prompt.length : 0;
      if (!node.sheet?.enabled && promptCount >= SHEET_AUTO_THRESHOLD) {
        promoteFieldsToSheet(node);
      }
      if (node.sheet?.enabled) {
        const stats = sheetSummaryStats(node);
        const defStyle = String(typeof node.fields?.style1?.[0] === "object" ? (node.fields.style1[0]?.style1 || "") : (node.fields?.style1?.[0] || ""));
        const defLayout = String(node.fields?.layout?.[0] || "").toUpperCase();
        const defRatio = String(node.fields?.ratio?.[0] || "3:4");
        const activeJob = node.sheet.activeJobId ? sheetJobsById.get(node.sheet.activeJobId) : null;
        const pct = stats.enabled > 0 ? Math.min(100, Math.round((stats.done / stats.enabled) * 100)) : 0;
        const previewRows = (node.sheet.rows || []).slice(0, 3);
        const liveHud = activeJob ? buildSheetTelemetryHud(activeJob, {
          compact: true,
          onPause: () => void pauseCanvasSheetJob(activeJob.id, node),
          onResume: (retryFailed) => void resumeCanvasSheetJob(activeJob.id, node, { retryFailed }),
          onRetryFailed: () => void resumeCanvasSheetJob(activeJob.id, node, { retryFailed: true }),
          onStop: () => void stopCanvasSheetJob(activeJob.id, node),
        }) : null;

        const defStyleObj = catalog.styles.find((s) => String(resourceId(s) || "").toUpperCase() === String(defStyle || "").toUpperCase());
        const defLayoutObj = catalog.layouts.find((l) => String(resourceId(l) || "").toUpperCase() === String(defLayout || "").toUpperCase());
        const defStyleThumb = defStyleObj?.image ? resourceThumbUrl(defStyleObj) : "";
        const defLayoutThumb = defLayoutObj?.image ? resourceThumbUrl(defLayoutObj) : "";

        body.append(...[
          el("div", { class: "pc-sheet-summary" },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
              el("strong", { style: { fontSize: "13px" } }, `📋 批量数据表 · ${stats.total} 行`),
              el("span", { class: "badge badge-accent mono" }, `已勾选 ${stats.enabled} · 已出图 ${stats.done}${stats.failed ? ` · 失败 ${stats.failed}` : ""}`)
            ),
            el("div", { class: "pc-hud-bar", style: { marginTop: "6px" } },
              el("div", { class: "pc-hud-fill", style: { width: `${pct}%` } })
            ),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", marginTop: "8px", fontSize: "11.5px" } },
              el("button", {
                type: "button",
                class: "pc-sh-res-chip" + (defStyleThumb ? " is-custom" : " is-empty"),
                title: `全局画风：${defStyleObj ? `${defStyle} ${resourceName(defStyleObj)}` : (defStyle || "随机")}（点击更换）`,
                onClick: () => openResourceDialog({
                  title: "全局默认画风",
                  items: catalog.styles,
                  selected: defStyle,
                  kind: "style",
                  createKind: "style",
                  allowRandom: true,
                  empty: "不指定画风",
                  onSelect: (picked) => {
                    node.fields.style1 = picked ? [picked] : [""];
                    recordEdit(true);
                  },
                }),
              }, defStyleThumb ? el("img", { src: defStyleThumb, alt: defStyle || "画风" }) : el("span", { class: "pc-sh-res-chip-ph" }, "画风")),
              el("button", {
                type: "button",
                class: "pc-sh-res-chip" + (defLayoutThumb ? " is-custom" : " is-inherit is-empty"),
                title: `默认图型：${defLayoutObj ? `${defLayout} ${resourceName(defLayoutObj)}` : (defLayout || "纯视觉/不套图型")}（点击更换）`,
                onClick: () => openResourceDialog({
                  title: "全局默认图型",
                  items: catalog.layouts,
                  selected: defLayout,
                  kind: "layout",
                  createKind: "layout",
                  allowRandom: true,
                  empty: "不指定图型",
                  onSelect: (picked) => {
                    node.fields.layout = picked ? [picked] : [""];
                    recordEdit(true);
                  },
                }),
              }, defLayoutThumb ? el("img", { src: defLayoutThumb, alt: defLayout || "图型" }) : el("span", { class: "pc-sh-res-chip-ph" }, "图型")),
              el("span", { class: "pc-sh-ratio-pill" }, defRatio),
              node.sheet.template ? el("span", { class: "ak-cs-pill" }, `🧩 模板变量 (${(node.sheet.varColumns || []).length})`) : null
            ),
            el("div", { class: "pc-sheet-summary-list" },
              ...previewRows.map((r, i) => el("div", { class: "pc-sheet-summary-row" },
                el("span", { class: "mono muted" }, `#${i + 1}`),
                r.group ? el("span", { class: "ak-tree-pill" }, r.group) : null,
                el("span", { class: "pc-sheet-summary-txt" }, (resolveRowPrompt(r, node.sheet) || r.text || "（空白行）").slice(0, 38)),
                r.activeImagePath ? el("span", { class: "pc-sheet-summary-ok" }, "✓") : null
              )),
              stats.total > 3 ? el("div", { class: "muted", style: { fontSize: "11px", paddingTop: "2px" } }, `…其余 ${stats.total - 3} 行请在全屏数据表中浏览与编辑`) : null
            )
          ),
          liveHud,
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            el("button", { type: "button", class: "btn btn-sm btn-primary", style: { flex: "1 1 auto" }, onClick: () => openBatchSheetForParamsNode(node) }, "⤢ 打开批量数据表"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openCanvasDirectTableImportModal({
                node,
                catalog,
                modelRef: state.assistantModelRef || readModelPref("canvas", "text") || "",
                onApplyDirect: ({ rows: imported, varColumns, importMode }) => {
                  const s = promoteFieldsToSheet(node);
                  const newRows = imported.map((r) => createSheetRow(r));
                  if (importMode === "overwrite") {
                    s.rows = newRows;
                    s.varColumns = [...varColumns];
                  } else {
                    s.rows = [...s.rows, ...newRows];
                    s.varColumns = [...new Set([...(s.varColumns || []), ...varColumns])];
                  }
                  recordEdit(true);
                  toast(`✓ 已导入 ${newRows.length} 行（共 ${s.rows.length} 行）`);
                },
              }),
            }, "📊 导入表格"),
            el("button", { type: "button", class: "btn btn-sm", onClick: () => openApplyRecipeModal(node), title: "修改公共默认画风/图型/比例，自动对全表未覆盖的行生效" }, "📋 全局配方")
          ),
          stats.total <= 12 ? el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { alignSelf: "flex-end", fontSize: "11px" },
            onClick: () => { demoteSheetToFields(node); recordEdit(true); },
          }, "切换回卡片逐条编辑") : null,
        ].filter(Boolean));
      } else {
      const order = (node.fieldOrder || Object.keys(node.fields || {})).filter((f) => f !== "fileName" && hasOwn(node.fields || {}, f));
      const activeField = order.includes(state.activeFieldTabs.get(node.id)) ? state.activeFieldTabs.get(node.id) : (order[0] || "prompt");
      state.activeFieldTabs.set(node.id, activeField);

      const tabsBar = el("div", { class: "pc-field-tabs" },
        ...order.map((f) => {
          const rawField = node.fields[f];
          const fieldArr = Array.isArray(rawField) ? rawField : coerceCanvasParamFieldArray(f, rawField, catalog);
          node.fields[f] = fieldArr;
          const cnt = f === "refs"
            ? fieldArr.reduce((acc, g) => acc + normalizeRefList(Array.isArray(g) ? g : [g]).length, 0)
            : fieldArr.length;
          return el("button", {
            type: "button",
            "aria-pressed": String(f === activeField),
            onClick: () => { state.activeFieldTabs.set(node.id, f); renderWorkspace(); },
          }, `${PARAM_LABELS[f] || f}${cnt > (f === "refs" ? 0 : 1) ? ` (${cnt})` : ""}`);
        })
      );

      const avail = Object.keys(PARAM_LABELS).filter((f) => !order.includes(f));
      if (avail.length) {
        tabsBar.appendChild(el("details", { class: "pc-field-menu" },
          el("summary", null, "＋ 参数"),
          el("div", null,
            ...avail.map((f) => el("button", {
              type: "button",
              onClick: () => {
                node.fields[f] = [initialCandidate(f, catalog)];
                node.fieldOrder = [...order, f];
                state.activeFieldTabs.set(node.id, f);
                recordEdit(true);
              },
            }, PARAM_LABELS[f]))
          )
        ));
      }

      tabsBar.appendChild(el("button", {
        type: "button",
        dataset: { helpId: "canvas.params.sheet" },
        title: "在全屏批量数据表中浏览、编辑、导入（支持 10~2000 行与 {{变量}} 模板）",
        onClick: () => openBatchSheetForParamsNode(node),
      }, "⤢ 数据表"));
      tabsBar.appendChild(el("button", {
        type: "button",
        title: "从「我的配方」一键填入画风、图型与比例",
        onClick: () => openApplyRecipeModal(node),
      }, "📋 套用配方"));

      body.appendChild(tabsBar);
      if (hasOwn(node.fields || {}, "style1") || activeField === "style1") {
        const recStrip = renderRecommendedStylesStrip(node, "node");
        if (recStrip) body.appendChild(recStrip);
      }
      if (hasOwn(node.fields || {}, activeField)) {
        body.appendChild(renderFieldEditor(node, activeField, node.fields[activeField]));
        if (order.length > 1 && activeField !== "prompt") {
          body.appendChild(el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { alignSelf: "flex-end" },
            onClick: () => {
              delete node.fields[activeField];
              node.fieldOrder = order.filter((f) => f !== activeField);
              recordEdit(true);
            },
          }, `移除「${PARAM_LABELS[activeField]}」`));
        }
      }
      if (!guidedMode) body.appendChild(buildMatchingBlock(node));
      }
    } else if (node.type === "parameter") {
      if (node.parameter === "style1") {
        const recStrip = renderRecommendedStylesStrip(node, "node");
        if (recStrip) body.appendChild(recStrip);
      }
      body.appendChild(renderFieldEditor(node, node.parameter, node.values || (node.values = [initialCandidate(node.parameter, catalog)])));
    } else if (node.type === "combine") {
      body.appendChild(buildMatchingBlock(node));
    } else if (node.type === "output") {
      const effModel = state.modelRef || node.modelRef || readModelPref("canvas", "image");
      const repIn = el("input", {
        class: "input",
        type: "number",
        min: "1",
        max: "200",
        value: String(node.repeat ?? 1),
        style: { width: "64px" },
        title: "每条主题重复抽卡生成几张；如果要生成多张不同场景的连载套图，请在左侧「出图参数」点击「✨ AI 拆为多页」",
      });
      repIn.addEventListener("input", () => { node.repeat = Math.max(1, Math.min(200, Number(repIn.value) || 1)); updateStatusAndSummaries(); recordEdit(false); });
      repIn.addEventListener("change", () => { recordEdit(true); });
      const curRes = RESOLUTIONS.includes(node.resolution) ? node.resolution : "1k";
      const resPills = el("div", { class: "pc-res-pills", role: "group", "aria-label": "分辨率" },
        ...RESOLUTIONS.map((rv) => el("button", {
          type: "button",
          class: "btn btn-sm" + (curRes === rv ? " btn-primary" : ""),
          onClick: () => { node.resolution = rv; recordEdit(true); },
        }, rv.toUpperCase()))
      );
      const exp = expandOutputNode(node);
      const hasRefs = exp.items.some((it) => Array.isArray(it.refs) && it.refs.length > 0);

      const pendingStage1 = pendingStage1RefNodesFor(node.id);
      const genStage1Refs = pendingStage1.filter((rn) => rn.sourceMode === "generate");
      const manualStage1Refs = pendingStage1.filter((rn) => rn.sourceMode !== "generate");
      const curStage1Mode = readStage1GateMode();
      const stageGateBanner = genStage1Refs.length
        ? el("div", { class: "pc-stage-gate-banner" },
            el("div", { class: "pc-stage-gate-text" },
              genStage1Refs.length > 1
                ? `✨ 运行时将自动先并行完成 ${genStage1Refs.length} 位角色定妆（${genStage1Refs.map((rn) => extractCharacterShortName(rn)).join("、")}）${curStage1Mode === "auto" ? "并直跑本批套图" : "，确认选图后自动续跑"}`
                : `✨ 运行时将自动先完成「${genStage1Refs[0].title || "角色定妆"}」${curStage1Mode === "auto" ? "并直跑本批套图" : "，确认选图后自动续跑"}`
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: 0, alignItems: "center" } },
              el("button", {
                type: "button",
                class: "pc-stage-gate-btn",
                title: curStage1Mode === "auto"
                  ? "当前：全自动直跑（点击切换为「定妆后确认再续跑」）"
                  : "当前：定妆后确认再续跑（点击切换为「全自动直跑」）",
                onClick: () => {
                  const next = curStage1Mode === "auto" ? "confirm" : "auto";
                  writeStage1GateMode(next);
                  pulseAnchor();
                  renderWorkspace();
                },
              }, curStage1Mode === "auto" ? "⚡ 全自动直跑" : "⏸ 定妆后确认")
            )
          )
        : (manualStage1Refs.length
            ? el("div", { class: "pc-stage-gate-banner" },
                el("div", { class: "pc-stage-gate-text" },
                  `📌 请先运行上游试样并点击「✓ 设为定稿」，或直接往「${manualStage1Refs[0].title || "参考图"}」上传定稿图后再批量出图`
                )
              )
            : null);

      const curRep = Math.max(1, Number(node.repeat || 1));
      const uniqueOutItems = (!exp.error && exp.items.length > 1) ? dedupeCanvasGenerateItems(exp.items) : exp.items;
      const outDupCount = Math.max(0, exp.items.length - uniqueOutItems.length);
      const upParamsForSplit = (outDupCount > 0 && curRep > 1 && uniqueOutItems.length === 1)
        ? findUpstreamParamsNodeForOutput(node.id)
        : null;
      const dupRepeatBanner = (outDupCount > 0 && curRep > 1)
        ? el("div", { class: "pc-stage-gate-banner", style: { background: "color-mix(in srgb, #d97706 10%, var(--paper))", borderColor: "color-mix(in srgb, #d97706 38%, var(--line))" } },
            el("div", { class: "pc-stage-gate-text" },
              `⚠ 当前为 ${uniqueOutItems.length} 个主题 × 每题重复 ${curRep} 张（会画 ${outDupCount} 张一样的图）。${upParamsForSplit ? "想要不同场景请点右侧一键拆分：" : "若只需 1 张，请将「每题重复」改回 1。"}`
            ),
            upParamsForSplit
              ? el("button", {
                  type: "button",
                  class: "pc-stage-gate-btn",
                  onClick: () => void splitSingleThemeIntoScenes(upParamsForSplit, node, Math.min(24, Math.max(2, curRep))),
                }, `✨ AI 拆为 ${Math.min(24, Math.max(2, curRep))} 页不同场景`)
              : null
          )
        : null;

      const hasAnyOutFileName = exp.items.some((it) => Boolean(it.fileName));

      body.append(...[
        el("div", { class: "row", style: { gap: "10px", justifyContent: "space-between", flexWrap: "wrap" } },
          el("div", { class: "row", style: { gap: "6px" } }, el("span", { class: "muted" }, "分辨率"), resPills),
          el("div", { class: "row", style: { gap: "5px" }, title: "每条主题重复抽卡几张；做连载多图请保持为 1 并在左侧添加多条主题" }, el("span", { class: "muted" }, "每题重复"), repIn)
        ),
        el("div", { class: "badge" + (exp.error ? " badge-warn" : (outDupCount > 0 && curRep > 1 ? " badge-warn" : " badge-accent")), dataset: { outputSummary: node.id } },
          exp.error || (outDupCount > 0 && curRep > 1 ? `预计输出 ${exp.count} 张（含 ${outDupCount} 张重复）· ${curRes.toUpperCase()}` : `预计输出 ${exp.count} 张 · ${curRes.toUpperCase()}`)
        ),
        dupRepeatBanner,
        stageGateBanner,
        (!exp.error && (hasRefs || hasAnyOutFileName) && exp.items.length > 0)
          ? el("div", { class: "pc-output-ref-map" },
              ...exp.items.slice(0, 4).map((it, ii) => el("div", { class: "pc-output-ref-row" },
                el("span", { class: "muted mono", style: { fontSize: "10.5px", flexShrink: 0 } }, `#${ii + 1}`),
                it.fileName ? el("span", { class: "pc-match-fn-pill mono", title: `落盘文件名：${it.fileName}.png` }, `📄 ${it.fileName}.png`) : null,
                ...(it.refSpecs || []).slice(0, 3).map((r, ri) => el("span", { class: "pc-match-ref-pill", title: r.note || r.label || `参考图 ${ri + 1}` },
                  bindLocalImgFallback(el("img", { src: localImg(r.path), alt: "" }), { compact: true }),
                  (r.note || r.label || r.role || `图${ri + 1}`).slice(0, 10)
                )),
                (!it.fileName && !(it.refSpecs || []).length) ? el("span", { class: "muted", style: { fontSize: "10.5px" } }, "默认命名") : null
              )),
              exp.items.length > 4 ? el("span", { class: "muted", style: { fontSize: "10.5px" } }, `…其余 ${exp.items.length - 4} 张见「预览清单」`) : null
            )
          : null,
        el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px" } },
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => runOutputNode(node, false) }, "▶ 运行生成"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            hidden: Boolean(exp.error || exp.items.length <= 1),
            dataset: { outputTrialBtn: node.id },
            title: "只试跑第 1 张查看效果，满意后再跑其余图片",
            onClick: () => runOutputNode(node, false, false, { onlyIndex: 0 }),
          }, "试跑 1 张"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { state.outputNodeId = node.id; state.activePanel = "preview"; renderDrawer(); } }, "预览清单")
        ),
        (() => {
          const upParams = findUpstreamParamsNodeForOutput(node.id);
          const sJob = upParams?.sheet?.activeJobId ? sheetJobsById.get(upParams.sheet.activeJobId) : null;
          if (!sJob) return null;
          return buildSheetTelemetryHud(sJob, {
            compact: true,
            onPause: () => void pauseCanvasSheetJob(sJob.id, upParams),
            onResume: (retryFailed) => void resumeCanvasSheetJob(sJob.id, upParams, { retryFailed }),
            onRetryFailed: () => void resumeCanvasSheetJob(sJob.id, upParams, { retryFailed: true }),
            onStop: () => void stopCanvasSheetJob(sJob.id, upParams),
            onOpenSheet: () => openBatchSheetForParamsNode(upParams),
          });
        })(),
      ].filter(Boolean));

      // Embedded Live Results & Result-to-Reference Loop inside Output Node (#155, #156, #597)
      const nodeRun = node.runId ? state.runsById.get(node.runId) : null;
      if (nodeRun && Array.isArray(nodeRun.images) && nodeRun.images.length) {
        const imgs = nodeRun.images;
        const doneCnt = imgs.filter((im) => im.status === "done").length;
        const failCnt = imgs.filter((im) => im.status === "failed" || im.status === "canceled").length;
        const activeCnt = imgs.filter((im) => im.status === "queued" || im.status === "running").length;
        if (!(state.expandedOutputNodeIds instanceof Set)) state.expandedOutputNodeIds = new Set();
        const isExpanded = state.expandedOutputNodeIds.has(node.id);
        const visibleImgs = isExpanded ? imgs : imgs.slice(0, 6);
        const hiddenImgs = isExpanded ? [] : imgs.slice(6);
        const hiddenFailCnt = hiddenImgs.filter((im) => im.status === "failed" || im.status === "canceled").length;
        const thumbs = el("div", { class: "pc-out-thumbs" });
        const downstreamRefNodes = (state.graph?.edges || [])
          .filter((e) => e.from === node.id)
          .map((e) => (state.graph?.nodes || []).find((n) => n.id === e.to && n.type === "reference"))
          .filter(Boolean);
        const lockedDownstreamPaths = new Set();
        for (const rn of downstreamRefNodes) {
          for (const r of (rn.refs || [])) {
            const pk = normalizeRefPathKey(r?.path || "");
            if (pk) lockedDownstreamPaths.add(pk);
          }
        }
        visibleImgs.forEach((im, visIdx) => {
          const idxLabel = `#${visIdx + 1}`;
          if (im.status === "done" && (im.thumb || im.path)) {
            const diskFile = extractFileNameParts(im.path || "").fileName;
            const imPathKey = normalizeRefPathKey(im.path || "");
            const isLockedMaster = Boolean(downstreamRefNodes.length && imPathKey && lockedDownstreamPaths.has(imPathKey));
            const triggerRename = (e) => {
              e.stopPropagation();
              if (!im.path) return;
              openRenameImageFileModal({
                path: im.path,
                onRenamed: (res) => syncRenamedImagePathInCanvas(res),
              });
            };
            const lockToDownstreamRefs = (e) => {
              e.stopPropagation();
              if (!im.path || !downstreamRefNodes.length) return;
              for (const rn of downstreamRefNodes) {
                rn.refs = [{
                  path: im.path,
                  label: im.theme || `${node.title || "试样"}定稿`,
                  role: rn.defaultRole || "垫图重绘",
                  note: String(rn.defaultNote || "").trim(),
                  source: "work",
                }];
              }
              recordEdit(true);
              inkFeedback("已设为定稿，可启动下游批量出图", { anchor: e.currentTarget, icon: "check" });
            };
            thumbs.appendChild(el("div", {
              class: "pc-out-thumb-card" + (isLockedMaster ? " is-locked-master" : ""),
              onContextmenu: (e) => {
                if (!im.path) return;
                e.preventDefault();
                triggerRename(e);
              },
            },
              bindLocalImgFallback(el("img", {
                src: localImg(im.thumb || im.path),
                alt: im.theme || "成品图",
                title: "点击放大查看（支持查看提示词、改词重绘与左右翻页）",
                onPointerdown: (e) => e.stopPropagation(),
                onClick: (e) => { e.stopPropagation(); openRunImageLightbox(nodeRun, im, node); },
              }), { fallbackSrc: im.thumb && im.path && im.thumb !== im.path ? localImg(im.path) : "", compact: true }),
              el("span", { class: "pc-out-thumb-zoomhint", "aria-hidden": "true" }, "🔍 放大"),
              im.path ? el("button", {
                type: "button",
                class: "pc-out-thumb-renbtn",
                title: `重命名文件：${diskFile}`,
                onPointerdown: (e) => e.stopPropagation(),
                onClick: triggerRename,
              }, "✏️ 改名") : null,
              diskFile ? el("span", {
                class: "pc-out-thumb-fname mono",
                title: `${diskFile}（双击重命名文件）`,
                onPointerdown: (e) => e.stopPropagation(),
                onClick: (e) => e.stopPropagation(),
                onDblclick: triggerRename,
              }, diskFile) : null,
              downstreamRefNodes.length > 0 && im.path
                ? el("button", {
                    type: "button",
                    class: "pc-out-thumb-refbtn pc-out-thumb-lockbtn" + (isLockedMaster ? " is-locked" : ""),
                    title: isLockedMaster ? "已锁定为下游定稿主图" : "锁定为下游定稿主图，再点启动批跑即可生成五件套",
                    onPointerdown: (e) => e.stopPropagation(),
                    onClick: lockToDownstreamRefs,
                  }, isLockedMaster ? "✓ 已设定稿" : "✓ 设为定稿")
                : el("button", {
                    type: "button",
                    class: "pc-out-thumb-refbtn",
                    title: "将此图转为新的参考图节点继续迭代",
                    onPointerdown: (e) => e.stopPropagation(),
                    onClick: (e) => { e.stopPropagation(); promoteImageToReferenceNode(im, node); },
                  }, "🔁 设参考")
            ));
          } else if (im.status === "failed" || im.status === "canceled") {
            const diag = classifyImageFailure(im.error);
            thumbs.appendChild(el("button", {
              type: "button",
              class: "pc-out-thumb-card is-failed",
              title: `${im.error || "生成失败"}（点击查看完整提示词并单张重试）`,
              onPointerdown: (e) => e.stopPropagation(),
              onClick: (e) => {
                e.stopPropagation();
                openCanvasImageInspectModal(nodeRun, im, node);
              },
            },
              el("span", { class: "pc-out-thumb-idx" }, idxLabel),
              el("span", { class: "pc-out-fail-kind" }, diag.shortTag),
              el("span", { class: "pc-out-fail-cta" }, "查看/重试")
            ));
          } else {
            thumbs.appendChild(el("div", { class: "pc-out-thumb-card" },
              el("span", { class: "pc-out-thumb-idx" }, idxLabel),
              el("span", { class: "muted", style: { fontSize: "10.5px", textAlign: "center", padding: "4px" } },
                im.status === "running" ? "绘制中…" : "排队中"
              )
            ));
          }
        });

        const expandToggleBtn = imgs.length > 6
          ? el("button", {
              type: "button",
              class: "pc-out-expand-btn" + (hiddenFailCnt > 0 ? " has-fail" : ""),
              onPointerdown: (e) => e.stopPropagation(),
              onClick: (e) => {
                e.stopPropagation();
                if (isExpanded) state.expandedOutputNodeIds.delete(node.id);
                else state.expandedOutputNodeIds.add(node.id);
                renderWorkspace();
              },
            }, isExpanded
              ? `收起至前 6 张（共 ${imgs.length} 张）`
              : (hiddenFailCnt > 0
                  ? `展开全部 ${imgs.length} 张（另有 ${hiddenFailCnt} 张失败待重试）`
                  : `展开全部 ${imgs.length} 张（+${imgs.length - 6}）`))
          : null;

        const trialMeta = state.trialOutputRuns instanceof Map ? state.trialOutputRuns.get(node.id) : null;
        const canRunRemainingAfterTrial = Boolean(
          trialMeta
          && trialMeta.runId === nodeRun.id
          && imgs.length === 1
          && doneCnt === 1
          && activeCnt === 0
          && failCnt === 0
          && !exp.error
          && exp.items.length > 1
          && trialMeta.itemIndex >= 0
          && trialMeta.itemIndex < exp.items.length
          && canvasSingleItemSig(exp.items[trialMeta.itemIndex]) === trialMeta.itemSig
        );

        body.appendChild(el("div", { class: "pc-out-results" },
          el("div", { class: "pc-out-results-head" },
            el("span", null, activeCnt > 0 ? `绘制中 ${doneCnt}/${imgs.length}` : (canRunRemainingAfterTrial ? "试跑完成 1/1" : `最近结果 ${doneCnt}/${imgs.length}${failCnt ? ` · 失败 ${failCnt}` : ""}`)),
            el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", justifyContent: "flex-end" } },
              canRunRemainingAfterTrial ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                style: { padding: "1px 7px", fontSize: "10.5px" },
                title: `跳过已试跑的第 ${trialMeta.itemIndex + 1} 张，直接生成其余 ${exp.items.length - 1} 张`,
                onPointerdown: (e) => e.stopPropagation(),
                onClick: (e) => { e.stopPropagation(); void runOutputNode(node, false, false, { skipIndex: trialMeta.itemIndex }); },
              }, `▶ 跑其余 ${exp.items.length - 1} 张`) : null,
              failCnt > 0 ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                style: { padding: "1px 6px", fontSize: "10.5px" },
                title: `仅重新生成失败的 ${failCnt} 张，不重跑已成功图片`,
                onPointerdown: (e) => e.stopPropagation(),
                onClick: (e) => { e.stopPropagation(); void retryAllFailedInRun(nodeRun); },
              }, `↻ 重试失败 (${failCnt})`) : null,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "1px 6px", fontSize: "10.5px" },
                title: "在文件管理器中打开图片存放目录",
                onPointerdown: (e) => e.stopPropagation(),
                onClick: (e) => { e.stopPropagation(); revealWorkPath({ runId: nodeRun.id }); },
              }, "📂 目录"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "1px 6px", fontSize: "10.5px" },
                onPointerdown: (e) => e.stopPropagation(),
                onClick: () => ctx.go("works", { openRun: nodeRun.id }),
              }, "去作品查看 →")
            )
          ),
          thumbs,
          expandToggleBtn
        ));
      }
    } else if (node.type === "copy") {
      const curPlat = COPY_PLATFORMS.some((p) => p.id === node.platform) ? node.platform : "xiaohongshu";
      const curTone = node.tone || "干货种草";
      const copyExp = expandCopyNode(node);
      const isBusy = state.copyRunningIds.has(node.id);

      const platPills = el("div", { class: "pc-copy-pills", role: "group", "aria-label": "发布平台" },
        ...COPY_PLATFORMS.map((p) => el("button", {
          type: "button",
          class: "pc-copy-pill",
          "aria-pressed": String(curPlat === p.id),
          onClick: () => {
            const oldPlat = COPY_PLATFORMS.find((x) => x.id === curPlat);
            node.platform = p.id;
            if (!node.title || node.title === "文案生成" || (oldPlat && node.title === oldPlat.defaultTitle)) {
              node.title = p.defaultTitle;
            }
            recordEdit(true);
          },
        }, p.label))
      );

      const tonePills = el("div", { class: "pc-copy-pills", role: "group", "aria-label": "文案风格" },
        ...COPY_TONES.map((tn) => el("button", {
          type: "button",
          class: "pc-copy-pill",
          "aria-pressed": String(curTone === tn),
          onClick: () => { node.tone = tn; recordEdit(true); },
        }, tn))
      );

      const skillCount = Array.isArray(node.skillIds) ? node.skillIds.length : 0;
      const skillBtn = el("button", {
        type: "button",
        class: "btn btn-sm" + (skillCount ? " btn-primary" : ""),
        title: "可选挂载已安装写作 Skill（如去 AI 味、小红书爆款公式等）",
        onClick: () => {
          openSharedSkillPickerModal({
            title: "选择文案写作 Skill",
            selectedIds: Array.isArray(node.skillIds) ? node.skillIds : [],
            onChange: (ids) => {
              node.skillIds = ids;
              recordEdit(true);
            },
          });
        },
      }, skillCount ? `⚡ Skill (${skillCount})` : "⚡ Skill");

      const reqIn = el("input", {
        type: "text",
        class: "input",
        style: { fontSize: "12px" },
        value: node.requirement || "",
        placeholder: "补充文案要求（选填，如：面向零基础新手、口语像朋友分享）…",
        "aria-label": "补充文案要求",
      });
      reqIn.addEventListener("input", () => { node.requirement = reqIn.value; recordEdit(false); });

      body.append(
        platPills,
        tonePills,
        reqIn,
        el("div", {
          class: "badge" + (copyExp.error ? " badge-warn" : " badge-accent"),
          dataset: { copySummary: node.id },
        }, copyExp.error || `已接入 ${copyExp.count} 页分镜主题 · 将同步生成标题、正文与标签`),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: isBusy,
            onClick: () => runCopyNode(node),
          }, isBusy ? "⏳ 正在撰写文案…" : (node.result ? "↻ 重新生成文案" : "✨ 生成文案")),
          skillBtn
        )
      );

      if (node.result && typeof node.result === "object") {
        const res = node.result;
        const titles = Array.isArray(res.titles) && res.titles.length ? res.titles : [""];
        const selIdx = Math.max(0, Math.min(titles.length - 1, Number(res.selectedTitleIdx || 0)));
        res.selectedTitleIdx = selIdx;
        const activeTitle = typeof res.activeTitle === "string" && res.activeTitle ? res.activeTitle : (titles[selIdx] || "");
        res.activeTitle = activeTitle;

        const titleInput = el("input", {
          type: "text",
          class: "input",
          style: { fontSize: "12.5px", fontWeight: "600" },
          value: activeTitle,
          "aria-label": "当前选中标题",
        });
        titleInput.addEventListener("input", () => {
          res.activeTitle = titleInput.value;
          recordEdit(false);
        });

        const titleChips = titles.length > 1
          ? el("div", { class: "pc-copy-titles", role: "group", "aria-label": "备选标题" },
              ...titles.map((t, idx) => el("button", {
                type: "button",
                class: "pc-copy-title-chip",
                "aria-pressed": String(idx === selIdx),
                onClick: () => {
                  res.selectedTitleIdx = idx;
                  res.activeTitle = t;
                  recordEdit(true);
                },
              }, `${idx + 1}. ${t}`))
            )
          : null;

        const bodyTa = el("textarea", {
          class: "textarea",
          rows: "6",
          style: { minHeight: "120px", fontSize: "12px", lineHeight: "1.55" },
          "aria-label": "生成文案正文",
        });
        bodyTa.value = String(res.content || "");
        bodyTa.addEventListener("input", () => {
          res.content = bodyTa.value;
          recordEdit(false);
        });

        const tags = Array.isArray(res.tags) ? res.tags.filter(Boolean) : [];
        const tagsRow = tags.length
          ? el("div", { class: "pc-copy-tags" }, ...tags.map((tg) => el("span", { class: "pc-copy-tag" }, `#${String(tg).replace(/^#+/, "")}`)))
          : null;

        const copyFullBtn = el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            const headLine = String(res.activeTitle || titles[selIdx] || "").trim();
            const contentText = String(res.content || "").trim();
            const tagLine = tags.map((tg) => `#${String(tg).replace(/^#+/, "")}`).join(" ");
            const full = [headLine, contentText, tagLine].filter(Boolean).join("\n\n");
            copyTextToClipboard(full).then(() => inkFeedback("已复制完整笔记", { icon: "copy" }));
          },
        }, "📋 复制完整笔记");

        const resultBox = el("div", { class: "pc-copy-result" });
        resultBox.append(...[
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            el("strong", { style: { fontSize: "12px" } }, "生成结果"),
            res.model ? el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, String(res.model).slice(0, 26)) : null
          ),
          titleChips,
          titleInput,
          bodyTa,
          tagsRow,
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            copyFullBtn,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: isBusy,
              onClick: () => runCopyNode(node),
            }, "↻ 换一版")
          ),
        ].filter(Boolean));
        body.appendChild(resultBox);
      }
      if (node.result && !postNodeFor(node)) {
        body.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm pc-post-compose",
          title: "把这份文案和上游出图结果组成一篇可预览、导出的笔记",
          onClick: () => composePostFrom(node),
        }, "📕 组成笔记"));
      }
    } else if (node.type === "device_mockup") {
      renderDeviceMockupNode(node, body, buildDeviceMockupCtx(node));
    } else if (node.type === "custom_node") {
      renderCustomNode(node, body, buildCustomNodeCtx(node));
    } else if (node.type === "post") {
      body.append(...renderPostNodeBody(node));
    } else if (node.type === "persona") {
      body.append(...xhsBatch.renderPersonaNodeBody(node));
    } else if (node.type === "topics") {
      body.append(...xhsBatch.renderTopicsNodeBody(node));
    } else if (node.type === "batch_runner") {
      body.append(...xhsBatch.renderBatchRunnerNodeBody(node));
    } else if (node.type === "novel_book") {
      body.append(...novelPromo.renderNovelBookNodeBody(node));
    } else if (node.type === "novel_source") {
      body.append(...novelPromo.renderNovelSourceNodeBody(node));
    } else if (node.type === "novel_bible") {
      body.append(...novelPromo.renderNovelBibleNodeBody(node));
    } else if (node.type === "novel_director") {
      body.append(...novelPromo.renderNovelDirectorNodeBody(node));
    } else if (node.type === "novel_video") {
      body.append(...novelPromo.renderNovelVideoNodeBody(node));
    }
    if (node.type === "output" && node.runId && !postNodeFor(node) && state.graph.nodes.some((n) => n.type === "copy" && n.result)) {
      body.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm pc-post-compose",
        title: "把这组图和文案组成一篇可预览、导出的笔记",
        onClick: () => composePostFrom(node),
      }, "📕 组成笔记"));
    }

    if (execState?.status === "executing") {
      const hasPct = Number(execState.pct) > 0 && Number(execState.pct) < 100;
      const execRailEl = el("div", { class: "pc-node-exec-rail", "aria-hidden": "true" },
        el("div", {
          class: "pc-node-exec-rail-fill" + (hasPct ? "" : " is-indeterminate"),
          style: hasPct ? { width: `${Math.min(99, Math.max(6, Number(execState.pct)))}%` } : {},
        })
      );
      card.append(head, execRailEl, body);
    } else {
      card.append(head, body);
    }
    return card;
  }

  // ==================== Device Mockup & AI Custom Node Context Bridges (#996) ====================
  function getUpstreamImagesForMockup(mockupNodeId) {
    const inEdges = dedupeGraphEdges((state.graph?.edges || []).filter((e) => e.to === mockupNodeId));
    const outImgs = [];
    const seenPaths = new Set();
    for (const edge of inEdges) {
      const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
      if (!src || src.type !== "output" || !src.runId) continue;
      const run = state.runsById.get(src.runId);
      if (!run || !Array.isArray(run.images)) continue;
      const exp = expandOutputNode(src);
      const expItems = Array.isArray(exp?.items) ? exp.items : [];
      const sorted = [...run.images].sort((a, b) => (a.idx || 0) - (b.idx || 0));
      sorted.forEach((im, idx) => {
        if (!im || im.status !== "done" || !im.path) return;
        const pk = normalizeRefPathKey(im.path);
        if (!pk || seenPaths.has(pk)) return;
        seenPaths.add(pk);
        const itemMeta = expItems[im.idx ?? idx] || expItems[idx] || null;
        const diskName = extractFileNameParts(im.path).fileName;
        outImgs.push({
          path: im.path,
          thumb: im.thumb || im.path,
          fileName: itemMeta?.fileName || diskName || "",
          diskFileName: diskName || "",
          ratio: String(im.ratio || itemMeta?.ratio || "").trim(),
          theme: String(im.theme || itemMeta?.theme || "").trim(),
          label: String(itemMeta?.fileName || im.theme || diskName || "").trim(),
          runId: run.id,
          imageId: im.id || "",
          idx: im.idx ?? idx,
          width: Number(im.width || 0),
          height: Number(im.height || 0),
        });
      });
    }
    return outImgs;
  }

  function getUpstreamMasterImageForMockup(mockupNodeId) {
    const inEdges = dedupeGraphEdges((state.graph?.edges || []).filter((e) => e.to === mockupNodeId));
    // 1. Direct upstream reference node
    for (const edge of inEdges) {
      const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
      if (src?.type === "reference" && Array.isArray(src.refs) && src.refs[0]?.path) {
        return src.refs[0].path;
      }
    }
    // 2. Reference node feeding an upstream output node (e.g. ref_master -> out_suite -> mockup1)
    for (const edge of inEdges) {
      const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
      if (src?.type !== "output") continue;
      const upRefEdges = (state.graph?.edges || []).filter((e) => e.to === src.id);
      for (const re of upRefEdges) {
        const rn = (state.graph?.nodes || []).find((n) => n.id === re.from && n.type === "reference");
        if (rn && Array.isArray(rn.refs) && rn.refs[0]?.path) {
          return rn.refs[0].path;
        }
      }
    }
    return "";
  }

  function openCanvasGenericLightbox(itemsOrPath, startIndex = 0) {
    if (!itemsOrPath) return;
    if (typeof itemsOrPath === "string") {
      openMediaLightbox({
        items: [{ path: itemsOrPath, thumb: itemsOrPath, title: extractFileNameParts(itemsOrPath).fileName || "预览" }],
        index: 0,
        title: "图片预览",
      });
      return;
    }
    if (Array.isArray(itemsOrPath)) {
      const items = itemsOrPath
        .map((it, idx) => (typeof it === "string"
          ? { path: it, thumb: it, title: extractFileNameParts(it).fileName || `图片 #${idx + 1}` }
          : (it && (it.path || it.thumb) ? { ...it, path: it.path || it.thumb, thumb: it.thumb || it.path } : null)))
        .filter(Boolean);
      if (!items.length) return;
      openMediaLightbox({
        items,
        index: Math.max(0, Math.min(items.length - 1, Number(startIndex) || 0)),
        title: "样机与壁纸预览",
      });
      return;
    }
    if (typeof itemsOrPath === "object" && Array.isArray(itemsOrPath.items)) {
      openMediaLightbox(itemsOrPath);
    }
  }

  function buildDeviceMockupCtx(node) {
    return {
      doc: { id: state.docId, name: state.name, graph: state.graph, modelRef: state.modelRef },
      save: (reRender = false) => {
        recordEdit(Boolean(reRender));
        schedulePostSync();
      },
      redraw: () => renderWorkspace(),
      getUpstreamImages: (nid = node?.id) => getUpstreamImagesForMockup(nid),
      getUpstreamMasterImage: (nid = node?.id) => getUpstreamMasterImageForMockup(nid),
      toast,
      openLightbox: openCanvasGenericLightbox,
      openPublishModal,
      api,
      el,
      clear,
      showModal,
      closeModal,
    };
  }

  function getUpstreamContextForCustomNode(customNodeId) {
    const prompts = [];
    const texts = [];
    const rows = [];
    const params = {};
    let imageCount = 0;

    const inEdges = dedupeGraphEdges((state.graph?.edges || []).filter((e) => e.to === customNodeId));
    for (const edge of inEdges) {
      const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
      if (!src) continue;
      if (src.type === "parameters" || src.type === "parameter" || src.type === "combine") {
        const upSources = upstreamSources(src.id);
        const exp = src.type === "combine"
          ? expandRowsFromSources(upSources, src.mode || "cartesian")
          : (src.type === "parameters"
              ? expandSourceList(buildParametersFieldSources(src), src.mode || "cartesian")
              : expandRowsFromSources([{
                  field: src.parameter,
                  values: Array.isArray(src.values) ? src.values : [],
                }], "cartesian"));
        for (const r of (exp.rows || [])) {
          const p = String(r.prompt || "").trim();
          const t = String(r.text || "").trim();
          if (p) prompts.push(p);
          if (t) texts.push(t);
          if (!params.style1 && r.style1) params.style1 = typeof r.style1 === "object" ? r.style1.style1 : r.style1;
          if (!params.ratio && r.ratio) params.ratio = r.ratio;
          if (!params.layout && r.layout) params.layout = r.layout;
          if (!params.mode && r.mode) params.mode = r.mode;
          rows.push({
            prompt: p,
            text: t,
            ratio: String(r.ratio || "").trim(),
            fileName: String(r.fileName || "").trim(),
            style1: typeof r.style1 === "object" ? (r.style1?.style1 || "") : String(r.style1 || ""),
            layout: String(r.layout || "").trim(),
          });
        }
      } else if (src.type === "reference") {
        const cleanRefs = normalizeRefList(src.refs, src.defaultRole || "", src.defaultNote || "");
        imageCount += cleanRefs.length;
        const note = String(src.defaultNote || "").trim();
        if (note) texts.push(note);
        for (const r of cleanRefs) {
          if (r.note && r.note !== note) texts.push(r.note);
        }
      } else if (src.type === "output") {
        const run = src.runId ? state.runsById.get(src.runId) : null;
        for (const im of (run?.images || [])) {
          if (im?.status === "done") {
            imageCount++;
            if (im.theme) prompts.push(String(im.theme).trim());
          }
        }
      } else if (src.type === "copy") {
        const res = src.result;
        if (res) {
          const head = String(res.activeTitle || res.titles?.[0] || "").trim();
          const bodyTxt = String(res.content || "").trim();
          const joined = [head, bodyTxt].filter(Boolean).join("\n");
          if (joined) texts.push(joined);
        }
      } else if (src.type === "custom_node") {
        const lo = src.lastOutput;
        if (lo?.text) texts.push(String(lo.text).trim());
        if (Array.isArray(lo?.rows)) {
          for (const r of lo.rows) {
            if (!r || typeof r !== "object") continue;
            const p = String(r.prompt || r.topic || r.theme || "").trim();
            if (p) prompts.push(p);
            rows.push({
              prompt: p,
              text: String(r.text || "").trim(),
              ratio: String(r.ratio || "").trim(),
              fileName: String(r.fileName || "").trim(),
            });
          }
        }
      }
    }
    return { prompts, texts, params, imageCount, rows };
  }

  function syncCustomNodeRowsToDownstreamParams(customNodeId, rows = []) {
    const cleanRows = (Array.isArray(rows) ? rows : [])
      .map((r) => {
        if (!r || typeof r !== "object") return null;
        const prompt = String(r.prompt || r.topic || r.theme || "").trim();
        const text = String(r.text || "").trim();
        if (!prompt && !text) return null;
        return {
          prompt: prompt || text,
          text,
          ratio: String(r.ratio || "").trim(),
          fileName: sanitizeClientFileName(r.fileName || ""),
        };
      })
      .filter(Boolean);
    if (!cleanRows.length) {
      toast("没有可同步到下游参数节点的有效行");
      return 0;
    }

    const srcNode = (state.graph?.nodes || []).find((n) => n.id === customNodeId);
    let targetParams = (state.graph?.edges || [])
      .filter((e) => e.from === customNodeId)
      .map((e) => (state.graph?.nodes || []).find((n) => n.id === e.to && n.type === "parameters"))
      .filter(Boolean);

    let createdNew = false;
    if (!targetParams.length) {
      const pos = srcNode
        ? { x: Math.round((srcNode.x || 36) + defaultNodeWidth(srcNode.type) + 84), y: Math.round(srcNode.y || 48) }
        : null;
      const newParams = addNodeOfType("parameters", "", pos, { skipRecord: true });
      if (newParams) {
        state.graph.edges.push({ id: uid("edge"), from: customNodeId, to: newParams.id });
        targetParams = [newParams];
        createdNew = true;
      }
    }

    const hasRatios = cleanRows.some((r) => r.ratio);
    const hasTexts = cleanRows.some((r) => r.text);
    const hasFileNames = cleanRows.some((r) => r.fileName);

    for (const pn of targetParams) {
      if (!pn.fields || typeof pn.fields !== "object") pn.fields = {};
      if (!Array.isArray(pn.fieldOrder)) pn.fieldOrder = ["prompt", "style1", "layout", "ratio"];
      if (!pn.fieldOrder.includes("prompt")) pn.fieldOrder.unshift("prompt");
      pn.fields.prompt = cleanRows.map((r) => r.prompt);
      if (hasTexts) {
        pn.fields.text = cleanRows.map((r) => r.text);
        if (!pn.fieldOrder.includes("text")) pn.fieldOrder.splice(1, 0, "text");
      }
      if (hasRatios) {
        const defRatio = String(pn.fields.ratio?.[0] || "3:4");
        pn.fields.ratio = cleanRows.map((r) => r.ratio || defRatio);
        if (!pn.fieldOrder.includes("ratio")) pn.fieldOrder.push("ratio");
      }
      if (hasFileNames) {
        pn.fields.fileName = cleanRows.map((r) => r.fileName);
      }
      pn.mode = cleanRows.length > 1 ? "zip" : "cartesian";
      if (pn.sheet?.enabled) {
        pn.sheet.rows = cleanRows.map((r) => createSheetRow({
          prompt: r.prompt,
          text: r.text,
          ratio: r.ratio,
          fileName: r.fileName,
        }));
      }
    }
    recordEdit(true);
    toast(createdNew
      ? `已新建下游参数节点并同步 ${cleanRows.length} 条数据`
      : `已同步 ${cleanRows.length} 条数据到 ${targetParams.length} 个下游参数节点`);
    return cleanRows.length;
  }

  function buildCustomNodeCtx(node = null) {
    return {
      doc: { id: state.docId, name: state.name, graph: state.graph, modelRef: state.assistantModelRef || state.modelRef },
      save: (reRender = false) => recordEdit(Boolean(reRender)),
      redraw: () => renderWorkspace(),
      getUpstreamContext: (nid = node?.id) => getUpstreamContextForCustomNode(nid),
      syncRowsToDownstreamParams: (nid = node?.id, rows = []) => syncCustomNodeRowsToDownstreamParams(nid, rows),
      toast,
      api,
      el,
      clear,
      showModal,
      closeModal,
    };
  }

  // ==================== Post (笔记) Node (#165) ====================
  // A post node never calls a model: it gathers the done images of upstream
  // output nodes (in wire order) plus one copy result and upserts a draft in
  // Works → 笔记. The node only keeps postId + a signature of its inputs.
  function postNodeFor(node) {
    return state.graph.nodes.find((n) => n.type === "post"
      && state.graph.edges.some((e) => e.from === node.id && e.to === n.id)) || null;
  }

  function postUpstream(post) {
    const ups = state.graph.edges
      .filter((e) => e.to === post.id)
      .map((e) => state.graph.nodes.find((n) => n.id === e.from))
      .filter(Boolean);
    return {
      outputs: ups.filter((n) => n.type === "output"),
      mockups: ups.filter((n) => n.type === "device_mockup"),
      copyNode: ups.find((n) => n.type === "copy") || null,
      customNodes: ups.filter((n) => n.type === "custom_node"),
    };
  }

  function wirePostNode(post, preferCopy = null) {
    const mockups = state.graph.nodes.filter((n) => n.type === "device_mockup");
    const outs = mockups.length ? mockups : state.graph.nodes.filter((n) => n.type === "output");
    const copyNode = preferCopy
      || state.graph.nodes.find((n) => n.type === "copy" && n.result)
      || state.graph.nodes.find((n) => n.type === "copy");
    [...outs, copyNode].filter(Boolean).forEach((src) => {
      if (!canConnect(src.id, post.id)) state.graph.edges.push({ id: uid("edge"), from: src.id, to: post.id });
    });
  }

  function composePostFrom(node) {
    addNodeOfType("post");
    const post = state.graph.nodes.find((n) => n.id === state.selectedId && n.type === "post");
    if (!post) return;
    if (node.type === "copy") {
      state.graph.edges = state.graph.edges.filter((e) => !(e.to === post.id && state.graph.nodes.find((n) => n.id === e.from)?.type === "copy"));
      state.graph.edges.push({ id: uid("edge"), from: node.id, to: post.id });
      recordEdit(true);
    }
    syncPostNodes({ force: true, onlyId: post.id });
  }

  async function ensureRunLoaded(runId) {
    if (!runId) return null;
    const cached = state.runsById.get(runId);
    if (cached && Array.isArray(cached.images)) return cached;
    try {
      const detail = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
      if (detail?.run) {
        const runObj = { ...detail.run, images: detail.run.images || detail.images || [] };
        state.runsById.set(runObj.id, runObj);
        return runObj;
      }
    } catch {}
    return null;
  }

  async function collectPostInputs(post) {
    const { outputs, mockups, copyNode, customNodes } = postUpstream(post);
    const images = [];
    const seenImageIds = new Set();
    const mockupImagePaths = [];
    const seenMockupPaths = new Set();
    let active = 0;

    // 1. Collect hero showcase & device images from upstream device_mockup nodes first (Cover #1!)
    const indirectOutputs = [];
    for (const mn of mockups) {
      const mPaths = collectDeviceMockupOutputImages(mn, getUpstreamImagesForMockup(mn.id));
      for (const p of (Array.isArray(mPaths) ? mPaths : [])) {
        const pk = normalizeRefPathKey(p);
        if (pk && !seenMockupPaths.has(pk)) {
          seenMockupPaths.add(pk);
          mockupImagePaths.push(p);
        }
      }
      // Also gather underlying output nodes feeding this device_mockup so /api/posts/assemble gets real imageIds
      const mInEdges = (state.graph?.edges || []).filter((e) => e.to === mn.id);
      for (const me of mInEdges) {
        const upOut = (state.graph?.nodes || []).find((n) => n.id === me.from && n.type === "output");
        if (upOut && !outputs.includes(upOut) && !indirectOutputs.includes(upOut)) {
          indirectOutputs.push(upOut);
        }
      }
    }

    for (const o of [...outputs, ...indirectOutputs]) {
      const run = await ensureRunLoaded(o.runId);
      if (!run) continue;
      const imgs = [...(run.images || [])].sort((a, b) => (a.idx || 0) - (b.idx || 0));
      imgs.forEach((im) => {
        if (im.status === "queued" || im.status === "running") active++;
        if (im.status === "done" && im.path && !seenImageIds.has(im.id)) {
          seenImageIds.add(im.id);
          images.push({ runId: run.id, imageId: im.id });
        }
      });
    }
    const r = copyNode?.result;
    let copy = r ? {
      titles: Array.isArray(r.titles) ? r.titles : [],
      activeTitle: String(r.activeTitle || ""),
      content: String(r.content || ""),
      tags: Array.isArray(r.tags) ? r.tags : [],
    } : null;
    if (!copy && customNodes.length) {
      const cText = customNodes.map((cn) => String(cn?.lastOutput?.text || "").trim()).filter(Boolean).join("\n\n");
      if (cText) {
        const firstLine = cText.split(/\r?\n/).map((s) => s.trim()).find(Boolean) || state.name || "自定义节点输出";
        copy = {
          titles: [firstLine.slice(0, 32)],
          activeTitle: firstLine.slice(0, 32),
          content: cText,
          tags: [],
        };
      }
    }
    return { outputs, mockups, copyNode, customNodes, images, mockupImagePaths, copy, active };
  }

  let postSyncTimer = null;
  function schedulePostSync() {
    clearTimeout(postSyncTimer);
    postSyncTimer = setTimeout(() => syncPostNodes(), 500);
  }

  const postSyncing = new Set();
  async function syncPostNodes({ force = false, onlyId = "", overwriteText = false } = {}) {
    const posts = state.graph.nodes.filter((n) => n.type === "post" && (!onlyId || n.id === onlyId));
    let changed = false;
    for (const post of posts) {
      if (postSyncing.has(post.id)) continue;
      const inp = await collectPostInputs(post);
      if (!inp.images.length && !inp.mockupImagePaths.length && !inp.copy) {
        if (force) toast("笔记节点还没有可用的出图结果、样机图或文案，请先运行上游节点");
        continue;
      }
      if (inp.active > 0 && !force) continue; // wait until the batch finishes
      const sig = JSON.stringify({ i: inp.images.map((x) => x.imageId), m: inp.mockupImagePaths, c: inp.copy });
      if (!force && !overwriteText && post.postId && sig === post.postSig) continue;
      postSyncing.add(post.id);
      try {
        const heroCover = inp.mockupImagePaths[0] || "";
        if (inp.images.length || inp.copy) {
          const res = await api("POST", "/api/posts/assemble", {
            postId: post.postId || "",
            canvasId: state.docId || "",
            nodeId: post.id,
            platform: inp.copyNode?.platform || post.platform || "xiaohongshu",
            images: inp.images,
            copy: inp.copy,
            overwriteText,
          });
          const p = res.post || {};
          const resolved = p.resolvedImages || [];
          const coverIm = resolved.find((im) => im.imageId === p.images?.[p.coverIndex]?.imageId) || resolved[0];
          post.postId = p.id || post.postId;
          post.postSig = sig;
          post.textConflict = Boolean(res.textConflict);
          post.preview = {
            title: p.title || "",
            cover: heroCover || (coverIm ? (coverIm.thumb || coverIm.path) : ""),
            count: Math.max(inp.mockupImagePaths.length, resolved.length),
            tags: (p.tags || []).slice(0, 3),
          };
        } else if (heroCover) {
          post.postSig = sig;
          post.preview = {
            title: post.preview?.title || state.name || "多设备壁纸展示笔记",
            cover: heroCover,
            count: inp.mockupImagePaths.length,
            tags: post.preview?.tags || [],
          };
        }
        changed = true;
        if (force || overwriteText) toast(overwriteText ? "已用画布最新文案覆盖笔记" : "笔记草稿已更新，可在 作品 → 笔记 中预览");
      } catch (e) {
        if (force) toast(e.message || "组成笔记失败");
      } finally {
        postSyncing.delete(post.id);
      }
    }
    if (changed) {
      // Bookkeeping only: keep it out of undo history but mark the canvas dirty.
      state.dirty = true;
      state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
      renderWorkspace();
    }
  }

  async function openPostFromNode(post) {
    if (!post.postId) {
      await syncPostNodes({ force: true, onlyId: post.id });
      if (!post.postId) return;
    }
    if (state.dirty) await saveCanvas();
    ctx.go("works", { tab: "posts", openPost: post.postId });
  }

  async function publishPostFromNode(node) {
    const inp = await collectPostInputs(node);
    const mockupPaths = inp.mockupImagePaths || [];
    if (!node.postId && (inp.images.length || inp.copy)) {
      await syncPostNodes({ force: true, onlyId: node.id });
    }
    try {
      let post = null;
      if (node.postId) {
        const res = await api("GET", `/api/posts/${encodeURIComponent(node.postId)}`);
        post = res?.post || null;
      }
      const imgById = new Map((post?.resolvedImages || []).map((im) => [im.imageId, im]));
      const ordered = (post?.images || []).map((r) => imgById.get(r.imageId)).filter((im) => im && im.path);
      const postImgs = ordered.length ? ordered : (post?.resolvedImages || []).filter((im) => im && im.path);

      // Put device_mockup showcase hero image(s) FIRST (Cover #1!), followed by deduped real output images!
      const mergedPaths = [];
      const seenKeys = new Set();
      for (const p of mockupPaths) {
        const k = normalizeRefPathKey(p);
        if (k && !seenKeys.has(k)) {
          seenKeys.add(k);
          mergedPaths.push(p);
        }
      }
      for (const im of postImgs) {
        const k = normalizeRefPathKey(im.path);
        if (k && !seenKeys.has(k)) {
          seenKeys.add(k);
          mergedPaths.push(im.path);
        }
      }
      if (!mergedPaths.length) {
        toast("请先完成上游出图或样机合成，再发布到平台草稿箱");
        return;
      }
      const plat = post?.platform || inp.copyNode?.platform || node.platform || "xiaohongshu";
      await openPublishModal({
        source: "post",
        draftKey: post?.id ? `post:${post.id}` : `canvas_post:${node.id}`,
        title: post?.title || inp.copy?.activeTitle || state.name || "未命名笔记",
        plainText: post?.body || inp.copy?.content || "",
        markdown: post?.body || inp.copy?.content || "",
        tags: Array.isArray(post?.tags) ? post.tags : (Array.isArray(inp.copy?.tags) ? inp.copy.tags : []),
        media: mergedPaths.map((p, i) => ({
          path: p,
          role: i === 0 ? "cover" : "slide",
          filename: String(p || "").split(/[\\/]/).pop() || `slide_${i + 1}.png`,
          placeholder: `local://${i}`,
        })),
        defaultTargets: plat === "douyin" ? ["douyin"] : plat === "wechat" ? ["weixin"] : ["xiaohongshu"],
        forceTargets: true,
      });
    } catch (e) {
      toast(e?.message || "加载笔记草稿失败");
    }
  }

  function renderPostNodeBody(node) {
    const { outputs, mockups, copyNode, customNodes } = postUpstream(node);
    const parts = [];
    const pv = node.preview;
    const liveMockupPaths = mockups.flatMap((m) => collectDeviceMockupOutputImages(m, getUpstreamImagesForMockup(m.id)) || []);
    const coverPath = liveMockupPaths[0] || pv?.cover || "";
    const mediaSourceCount = outputs.length + mockups.length;
    const hasTextSource = Boolean(copyNode || customNodes.some((cn) => String(cn?.lastOutput?.text || "").trim()));
    if (coverPath || pv?.title) {
      parts.push(el("button", {
        type: "button",
        class: "pc-post-preview",
        title: "打开笔记预览",
        onClick: () => openPostFromNode(node),
      },
        coverPath
          ? bindLocalImgFallback(el("img", { src: localImg(coverPath), alt: pv?.title || "笔记封面", loading: "lazy" }), { compact: true })
          : el("div", { class: "pc-post-preview-empty" }, "暂无图片"),
        el("div", { class: "pc-post-preview-meta" },
          el("strong", null, pv?.title || (liveMockupPaths.length ? "五端样机展示首图已就绪" : "（还没有标题）")),
          el("span", { class: "muted" }, `共 ${Math.max(liveMockupPaths.length, pv?.count || 0)} 图${liveMockupPaths.length ? " · 首图=样机" : ""}`),
          pv?.tags?.length ? el("span", { class: "pc-post-preview-tags" }, pv.tags.map((t) => "#" + t).join(" ")) : null
        )
      ));
    } else {
      parts.push(el("div", { class: "pc-post-empty muted" }, "上游出图、样机或文案完成后，会自动组成一篇笔记草稿"));
    }
    parts.push(el("div", {
      class: "badge" + (mediaSourceCount && hasTextSource ? " badge-accent" : " badge-warn"),
    }, `已接入 ${outputs.length} 组出图${mockups.length ? ` + ${mockups.length} 样机` : ""} · ${hasTextSource ? "文案 ✓" : "未连接文案"}`));
    if (node.textConflict) {
      parts.push(el("div", { class: "pc-post-conflict" },
        el("span", null, "笔记里的文字已手动修改，画布的新文案没有覆盖它。"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => syncPostNodes({ onlyId: node.id, overwriteText: true }),
        }, "用新文案覆盖")
      ));
    }
    parts.push(el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => openPostFromNode(node),
      }, "📱 打开预览"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "一键同步到小红书、抖音图文、微信公众号贴图（小绿书）、X 推文或手绘风社区",
        onClick: () => publishPostFromNode(node),
      }, "🚀 发布到平台"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: postSyncing.has(node.id),
        onClick: () => syncPostNodes({ force: true, onlyId: node.id }),
      }, "↻ 更新笔记")
    ));
    return parts;
  }


  function findStyleTargetNode(preferredNode = null) {
    if (preferredNode && (preferredNode.type === "parameters" || (preferredNode.type === "parameter" && preferredNode.parameter === "style1"))) {
      return preferredNode;
    }
    return state.graph.nodes.find((n) => n.type === "parameters" && hasOwn(n.fields || {}, "style1"))
      || state.graph.nodes.find((n) => n.type === "parameter" && n.parameter === "style1")
      || state.graph.nodes.find((n) => n.type === "parameters")
      || null;
  }

  function activeStyleCodesOfNode(node) {
    const out = new Set();
    if (!node) return out;
    const rawList = node.type === "parameters"
      ? (Array.isArray(node.fields?.style1) ? node.fields.style1 : [])
      : (node.type === "parameter" && node.parameter === "style1" && Array.isArray(node.values) ? node.values : []);
    for (const v of rawList) {
      const code = typeof v === "object" && v ? String(v.style1 || "").trim() : String(v || "").trim();
      if (code) out.add(code.toUpperCase());
    }
    return out;
  }

  function applyRecommendedStyleToCanvas(rec, mode = "replace", preferredNode = null) {
    const target = findStyleTargetNode(preferredNode);
    if (!target) {
      toast("当前画布没有参数节点，请先添加参数卡");
      return;
    }
    const styleId = String(rec?.id || "").trim();
    if (!styleId) return;
    const key = styleId.toUpperCase();
    const label = rec?.name && rec.name !== styleId ? `${styleId} ${rec.name}` : styleId;

    if (target.type === "parameters") {
      if (!target.fields) target.fields = {};
      if (!Array.isArray(target.fieldOrder)) target.fieldOrder = Object.keys(target.fields);
      if (!target.fieldOrder.includes("style1")) target.fieldOrder.push("style1");
      const cur = Array.isArray(target.fields.style1) ? [...target.fields.style1] : [];
      if (mode === "append") {
        const has = cur.some((v) => String(typeof v === "object" && v ? v.style1 : v).trim().toUpperCase() === key);
        if (has) {
          inkFeedback("已在画风方案中", { tone: "muted", icon: "none" });
          return;
        }
        target.fields.style1 = [...cur.filter(Boolean), styleId];
        recordEdit(true);
        if (state.activePanel === "assistant") renderDrawer();
        pulseAnchor();
        return;
      }
      target.fields.style1 = [styleId];
      recordEdit(true);
      if (state.activePanel === "assistant") renderDrawer();
      pulseAnchor();
      return;
    }

    if (target.type === "parameter" && target.parameter === "style1") {
      const cur = Array.isArray(target.values) ? [...target.values] : [];
      if (mode === "append") {
        const has = cur.some((v) => String(typeof v === "object" && v ? v.style1 : v).trim().toUpperCase() === key);
        if (has) {
          inkFeedback("已在画风方案中", { tone: "muted", icon: "none" });
          return;
        }
        target.values = [...cur.filter(Boolean), styleId];
        recordEdit(true);
        if (state.activePanel === "assistant") renderDrawer();
        pulseAnchor();
        return;
      }
      target.values = [styleId];
      recordEdit(true);
      if (state.activePanel === "assistant") renderDrawer();
      pulseAnchor();
    }
  }

  function openStyleLibraryPickerForNode(preferredNode = null) {
    const target = findStyleTargetNode(preferredNode);
    if (!target) {
      toast("当前画布没有参数节点，请先添加参数卡");
      return;
    }
    const activeCodes = Array.from(activeStyleCodesOfNode(target));
    const currentCode = activeCodes[0] || "";
    openResourceDialog("画风方案", catalog.styles, currentCode, (picked) => {
      if (!picked) return;
      const obj = catalog.styles.find((s) => String(resourceId(s) || "").toUpperCase() === String(picked).toUpperCase());
      applyRecommendedStyleToCanvas({
        id: picked,
        name: obj ? resourceName(obj) : picked,
        image: obj?.image || "",
      }, "replace", target);
    });
  }

  function formatActiveStyleSummary(target) {
    const codes = Array.from(activeStyleCodesOfNode(target));
    if (!codes.length) return "未选画风";
    if (codes.length === 1) {
      const code = codes[0];
      const obj = catalog.styles.find((s) => String(s.number || "").toUpperCase() === code);
      const name = obj ? resourceName(obj) : "";
      return name && name !== code ? `当前：${code} ${name}` : `当前：${code}`;
    }
    return `已选 ${codes.length} 个画风`;
  }

  function openRecommendedStylePreviewModal(initialRec, allRecs = [], preferredNode = null) {
    const target = findStyleTargetNode(preferredNode);
    const list = (Array.isArray(allRecs) && allRecs.length ? allRecs : [initialRec]).filter(Boolean);
    let currentRec = initialRec || list[0];
    if (!currentRec) return;

    const detailCache = new Map();
    const body = el("div", { class: "col", style: { gap: "10px" } });
    const tabsWrap = el("div", { class: "pc-style-preview-tabs", role: "tablist", "aria-label": "AI 推荐画风切换" });
    const stageWrap = el("div", { class: "pc-style-preview-stage" });
    const metaWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
    const reasonWrap = el("div", { class: "pc-style-preview-reason" });
    const traitsWrap = el("div", { class: "col", style: { gap: "4px" } });

    const browseBtn = el("button", {
      type: "button",
      class: "btn",
      style: { marginRight: "auto" },
      onClick: () => {
        closeModal();
        openStyleLibraryPickerForNode(target);
      },
    }, "浏览全部画风 →");
    const appendBtn = el("button", {
      type: "button",
      class: "btn",
      onClick: () => {
        applyRecommendedStyleToCanvas(currentRec, "append", target);
        renderPreviewBody();
      },
    }, "＋ 加入对比");
    const applyBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: () => {
        applyRecommendedStyleToCanvas(currentRec, "replace", target);
        closeModal();
      },
    }, "✓ 设为当前画风");

    let showGrid = false;
    let loadSeq = 0;

    function paintStyleContent(rc, detailRes) {
      const st = detailRes?.style || catalog.styles.find((s) => String(s.number || "").toUpperCase() === String(rc.id || "").toUpperCase()) || {};
      const code = String(rc.id || st.number || "").trim();
      const activeCodes = activeStyleCodesOfNode(target);
      const isActive = activeCodes.has(code.toUpperCase());
      const isSoleActive = isActive && activeCodes.size === 1;

      const isProtected = Boolean(st.promptHidden || st.siteModelOnly || st.source === "community" || st.source === "exclusive" || rc.locked);
      const isLocked = isProtected && !st.unlocked && !st.isMine;
      const imgPath = (showGrid && !isProtected && st.grid) ? st.grid : (st.image || rc.image || "");
      const nameZh = st.nameZh || rc.name || (st.number ? resourceName(st) : code);
      const nameEn = st.generation_name && st.generation_name !== nameZh ? st.generation_name : "";

      clear(stageWrap);
      if (imgPath) {
        const imgEl = el("img", {
          src: packImg(imgPath, showGrid ? 960 : 720),
          alt: `${code} ${nameZh}`,
        });
        stageWrap.appendChild(imgEl);
      } else {
        stageWrap.appendChild(el("div", { class: "muted", style: { padding: "48px 16px", fontSize: "13px" } }, "暂无该画风样张预览"));
      }
      if (!isProtected && st.grid) {
        stageWrap.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { position: "absolute", right: "10px", bottom: "10px" },
          onClick: () => {
            showGrid = !showGrid;
            paintStyleContent(rc, detailRes);
          },
        }, showGrid ? "查看单张主图" : "切换四宫格参考图"));
      }

      clear(metaWrap);
      metaWrap.append(...[
        el("span", { class: "badge badge-accent mono" }, code),
        el("strong", { style: { fontSize: "14px" } }, nameZh),
        nameEn ? el("span", { class: "muted", style: { fontSize: "12px" } }, nameEn) : null,
        isActive ? el("span", { class: "badge badge-accent" }, "✓ 当前画布已选用") : null,
        (st.groupZh || st.group) ? el("span", { class: "badge" }, st.groupZh || st.group) : null,
        isProtected ? el("span", { class: "badge badge-warn" }, isLocked ? `🔒 ${Math.max(1, Number(st.unlockCost || 1))} 积分解锁` : "☁ 仅限网站模型生图") : null,
      ].filter(Boolean));

      reasonWrap.hidden = !rc.reason;
      if (rc.reason) {
        clear(reasonWrap);
        reasonWrap.append(
          el("strong", { style: { color: "var(--accent)", marginRight: "6px" } }, "✨ AI 推荐理由："),
          rc.reason
        );
      }

      clear(traitsWrap);
      if (isProtected) {
        traitsWrap.appendChild(el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.6" } },
          st.description || "该收费/限定画风受云端特征词保护，选择网站生图模型后将自动注入完整视觉特征。"
        ));
      } else {
        if (st.traits) {
          traitsWrap.appendChild(el("div", { style: { fontSize: "12.5px", lineHeight: "1.6" } }, st.traits));
        }
        if (st.traitsEn) {
          traitsWrap.appendChild(el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } }, st.traitsEn));
        }
      }

      applyBtn.textContent = isSoleActive ? "✓ 已是当前画风（确认关闭）" : "✓ 设为当前画风";
      appendBtn.textContent = isActive ? "已在画风方案中" : "＋ 加入对比";
      appendBtn.disabled = isActive;
    }

    function renderPreviewBody() {
      const activeCodes = activeStyleCodesOfNode(target);
      clear(tabsWrap);
      if (list.length > 1) {
        tabsWrap.hidden = false;
        list.forEach((rc) => {
          const obj = catalog.styles.find((s) => String(s.number || "").toUpperCase() === String(rc.id || "").toUpperCase());
          const imgPath = rc.image || obj?.image || "";
          const name = rc.name || (obj ? resourceName(obj) : rc.id);
          const isViewing = String(rc.id || "").toUpperCase() === String(currentRec?.id || "").toUpperCase();
          const isActive = activeCodes.has(String(rc.id || "").toUpperCase());
          tabsWrap.appendChild(el("button", {
            type: "button",
            role: "tab",
            "aria-selected": String(isViewing),
            class: "pc-style-preview-tab" + (isViewing ? " is-viewing" : ""),
            onClick: () => {
              currentRec = rc;
              showGrid = false;
              renderPreviewBody();
            },
          },
            imgPath ? el("img", { src: packImg(imgPath), alt: "" }) : null,
            el("span", { class: "mono" }, rc.id),
            el("span", null, name),
            isActive ? el("span", { class: "pc-rec-chip-badge" }, "✓ 已选") : null
          ));
        });
      } else {
        tabsWrap.hidden = true;
      }

      const key = String(currentRec.id || "").toUpperCase();
      paintStyleContent(currentRec, detailCache.get(key) || null);
      if (!detailCache.has(key)) {
        const mySeq = ++loadSeq;
        api("GET", `/api/resources/styles/${encodeURIComponent(currentRec.id)}`).then((res) => {
          if (res?.style) detailCache.set(key, res);
          if (mySeq === loadSeq && String(currentRec.id || "").toUpperCase() === key) {
            paintStyleContent(currentRec, res);
          }
        }).catch(() => {});
      }
    }

    body.append(tabsWrap, stageWrap, metaWrap, reasonWrap, traitsWrap);
    renderPreviewBody();
    showModal("画风预览与选用", body, [
      browseBtn,
      appendBtn,
      applyBtn,
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ], { className: "modal-wide" });
  }

  function renderRecommendedStylesStrip(preferredNode = null, variant = "node") {
    const recs = state.assistantRecommendedStyles || [];
    if (!recs.length) return null;
    if (variant === "node" && state.assistantRecBarDismissed) return null;

    const target = findStyleTargetNode(preferredNode);
    const activeCodes = activeStyleCodesOfNode(target);

    if (variant === "drawer") {
      return el("div", { class: "pc-ai-rec-panel" },
        el("div", { class: "pc-ai-rec-head" },
          el("span", { class: "studio-row-label", style: { margin: "0" } }, "✨ AI 推荐画风（点击预览大图或一键应用）")
        ),
        el("div", { class: "pc-ai-rec-list" },
          ...recs.map((rc) => {
            const obj = catalog.styles.find((s) => String(s.number || "").toUpperCase() === String(rc.id || "").toUpperCase());
            const imgPath = rc.image || obj?.image || "";
            const displayName = rc.name || (obj ? resourceName(obj) : rc.id);
            const isActive = activeCodes.has(String(rc.id || "").toUpperCase());
            return el("div", { class: "pc-ai-rec-card" + (isActive ? " is-active" : "") },
              el("div", {
                class: "pc-ai-rec-thumb",
                style: { cursor: "pointer" },
                title: "点击查看大图样张与风格详情",
                onClick: () => openRecommendedStylePreviewModal(rc, recs, target),
              },
                imgPath ? el("img", { src: packImg(imgPath), alt: displayName, loading: "lazy" }) : el("span", null, "🎨")
              ),
              el("div", { class: "pc-ai-rec-info" },
                el("div", { class: "pc-ai-rec-title" },
                  el("strong", {
                    style: { cursor: "pointer" },
                    title: "点击查看大图样张与风格详情",
                    onClick: () => openRecommendedStylePreviewModal(rc, recs, target),
                  }, `${rc.id} ${displayName}`),
                  isActive ? el("span", { class: "pc-rec-chip-badge" }, "✓ 已选") : null,
                  rc.locked ? el("span", { class: "badge badge-warn", style: { fontSize: "10px", padding: "0 5px" } }, "需解锁") : null
                ),
                rc.reason ? el("p", { class: "pc-ai-rec-reason" }, rc.reason) : null,
                el("div", { class: "pc-ai-rec-acts" },
                  el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    onClick: () => openRecommendedStylePreviewModal(rc, recs, target),
                  }, "🔍 预览"),
                  el("button", {
                    type: "button",
                    class: "btn btn-sm" + (isActive ? " btn-primary" : ""),
                    onClick: () => applyRecommendedStyleToCanvas(rc, "replace", target),
                  }, isActive ? "✓ 已应用" : "应用画风"),
                  el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    title: "追加到当前画风方案，用于多画风横评对比",
                    onClick: () => applyRecommendedStyleToCanvas(rc, "append", target),
                  }, "＋ 对比")
                )
              )
            );
          })
        )
      );
    }

    const activeRec = recs.find((rc) => activeCodes.has(String(rc.id || "").toUpperCase())) || recs[0];
    return el("div", { class: "pc-rec-strip" },
      el("div", { class: "pc-rec-strip-head" },
        el("div", { class: "pc-rec-strip-head-left" },
          el("span", null, "✨ AI 推荐画风"),
          el("span", {
            class: "pc-rec-strip-active-tag",
            title: formatActiveStyleSummary(target),
          }, formatActiveStyleSummary(target))
        ),
        el("div", { class: "pc-rec-strip-head-acts" },
          el("button", {
            type: "button",
            class: "pc-rec-strip-browse",
            title: "打开完整画风库自由浏览和挑选",
            onClick: (e) => {
              e.stopPropagation();
              openStyleLibraryPickerForNode(target);
            },
          }, "全部画风"),
          el("button", {
            type: "button",
            class: "pc-rec-strip-close",
            title: "收起节点内画风推荐（右侧 AI 助手中仍可查看）",
            onClick: (e) => {
              e.stopPropagation();
              state.assistantRecBarDismissed = true;
              renderWorkspace();
            },
          }, "×")
        )
      ),
      el("div", { class: "pc-rec-chips" },
        ...recs.slice(0, 3).map((rc) => {
          const obj = catalog.styles.find((s) => String(s.number || "").toUpperCase() === String(rc.id || "").toUpperCase());
          const imgPath = rc.image || obj?.image || "";
          const displayName = rc.name || (obj ? resourceName(obj) : rc.id);
          const isActive = activeCodes.has(String(rc.id || "").toUpperCase());
          return el("div", {
            class: "pc-rec-chip" + (isActive ? " is-active" : ""),
            title: `${rc.id} ${displayName}${rc.reason ? `：${rc.reason}` : ""}（点击预览大图样张，右侧按钮快速选用/对比）`,
          },
            el("button", {
              type: "button",
              class: "pc-rec-chip-main",
              onClick: (e) => {
                e.stopPropagation();
                openRecommendedStylePreviewModal(rc, recs, target);
              },
            },
              el("span", { class: "pc-rec-chip-thumb-wrap" },
                imgPath ? el("img", { src: packImg(imgPath), alt: "", loading: "lazy" }) : el("span", { class: "pc-rec-chip-ph" }, "🎨"),
                el("span", { class: "pc-rec-chip-zoom", "aria-hidden": "true" }, "🔍")
              ),
              el("span", { class: "pc-rec-chip-text" },
                el("strong", null, rc.id),
                el("small", null, displayName)
              )
            ),
            el("div", { class: "pc-rec-chip-acts" },
              el("button", {
                type: "button",
                class: "pc-rec-chip-act" + (isActive ? " is-selected" : ""),
                title: isActive ? "当前已选用该画风" : `直接设为当前画风：${rc.id} ${displayName}`,
                onClick: (e) => {
                  e.stopPropagation();
                  applyRecommendedStyleToCanvas(rc, "replace", target);
                },
              }, "✓"),
              el("button", {
                type: "button",
                class: "pc-rec-chip-act",
                title: "追加到画风方案用于多风格对比",
                onClick: (e) => {
                  e.stopPropagation();
                  applyRecommendedStyleToCanvas(rc, "append", target);
                },
              }, "＋")
            )
          );
        })
      ),
      activeRec?.reason ? el("div", { class: "pc-rec-strip-reason" }, `${activeRec.id}：${activeRec.reason} · 点击卡片可预览大图`) : null
    );
  }

  // ==================== Right Drawer (Preview Plan & Batch Progress) ====================
  function syncDrawerTabs() {
    clear(drawerTabsBar);
    if (!state.activePanel || state.activePanel === "assistant") {
      drawerTabsBar.hidden = true;
      return;
    }
    const hasBatchRunner = state.graph.nodes.some((n) => n.type === "batch_runner" || n.type === "novel_director");
    const isBatchOnly = hasBatchRunner && !state.graph.nodes.some((n) => n.type === "output");
    const tabs = [];
    if (hasBatchRunner) tabs.push({ id: "batch", label: "批跑进度" });
    if (!isBatchOnly) tabs.push({ id: "preview", label: "预览清单" });

    drawerTabsBar.hidden = tabs.length <= 1;
    tabs.forEach((t) => {
      drawerTabsBar.appendChild(el("button", {
        type: "button",
        role: "tab",
        class: "pc-drawer-tab" + (state.activePanel === t.id ? " is-active" : ""),
        "aria-selected": String(state.activePanel === t.id),
        onClick: () => {
          state.activePanel = t.id;
          renderDrawer();
        },
      }, t.label));
    });
  }

  async function renderDrawer() {
    const validPanel = state.activePanel === "batch" || state.activePanel === "preview" || state.activePanel === "assistant";
    if (!validPanel) {
      state.activePanel = "";
      canvasAgentPanel.unmount();
      drawerEl.hidden = true;
      drawerEl.classList.remove("is-assistant-open");
      drawerBody.classList.remove("is-agent-pane");
      workspaceArea.classList.remove("has-drawer-open");
      assistantBtn.classList.toggle("is-active", Boolean(state.onboardingActive && state.graph?.nodes?.length > 0));
      resultsBtn.classList.remove("is-active");
      resultsBtn.setAttribute("aria-expanded", "false");
      return;
    }
    const isBatchOpen = state.activePanel === "batch";
    const isAssistantOpen = state.activePanel === "assistant";
    drawerEl.hidden = false;
    drawerEl.classList.toggle("is-assistant-open", isAssistantOpen);
    drawerBody.classList.toggle("is-agent-pane", isAssistantOpen);
    workspaceArea.classList.add("has-drawer-open");
    assistantBtn.classList.toggle("is-active", Boolean(state.onboardingActive && state.graph?.nodes?.length > 0) || isAssistantOpen);
    resultsBtn.classList.toggle("is-active", isBatchOpen);
    resultsBtn.setAttribute("aria-expanded", String(isBatchOpen));
    if (!isAssistantOpen) {
      canvasAgentPanel.unmount();
    }
    syncDrawerTabs();
    clear(drawerBody);

    if (state.activePanel === "batch") {
      await xhsBatch.renderBatchDrawer(drawerBody, drawerTitle);
      return;
    }

    if (isAssistantOpen) {
      drawerTitle.textContent = "✨ 画布 AI 架构师";
      const host = el("div", { style: { flex: "1 1 auto", height: "100%", minHeight: "0", display: "flex", flexDirection: "column" } });
      drawerBody.appendChild(host);
      void canvasAgentPanel.mount(host);
      return;
    }

    if (state.activePanel === "preview") {
      drawerTitle.textContent = "预览清单";
      const copyNodes = state.graph.nodes.filter((n) => n.type === "copy");
      if (copyNodes.length) {
        const copyCard = el("div", { class: "card col", style: { padding: "9px 10px", gap: "4px" } },
          el("strong", { style: { fontSize: "12.5px" } }, `📝 同步文案任务 (${copyNodes.length})`),
          ...copyNodes.map((cn) => {
            const ce = expandCopyNode(cn);
            const platLabel = COPY_PLATFORMS.find((p) => p.id === cn.platform)?.label || "小红书";
            return el("span", { class: "muted", style: { fontSize: "11.5px" } },
              `${cn.title || "文案生成"} · ${platLabel} · ${cn.tone || "干货种草"} · ${ce.error || `接入 ${ce.count} 页分镜`}`
            );
          })
        );
        drawerBody.appendChild(copyCard);
      }
      const out = primaryOutputNode();
      const exp = expandOutputNode(out);
      if (exp.error || !exp.items.length) {
        drawerBody.appendChild(el("p", { class: "badge badge-warn" }, exp.error || "暂无待生成组合"));
        return;
      }
      const effModel = normalizeCanvasImageModel(state.modelRef || out?.modelRef);
      const effRes = RESOLUTIONS.includes(out?.resolution) ? out.resolution : "1k";
      if (!state.selectedOrdinals.size || state.selectedOrdinals.size > exp.items.length) {
        state.selectedOrdinals = new Set(exp.items.map((_, i) => i));
      }

      const quoteLine = el("div", { class: "badge", role: "status" }, "核对预计费用中…");
      const selCount = state.selectedOrdinals.size;
      const goBtn = el("button", {
        type: "button",
        class: "btn btn-primary",
        disabled: selCount === 0,
        onClick: () => {
          const freshExp = expandOutputNode(out);
          runItems(freshExp.items.filter((_, i) => state.selectedOrdinals.has(i)), false, out);
        },
      }, `开始生成选中的 ${selCount} 张 (${effRes.toUpperCase()})`);

      const upParamsForSheet = out ? findUpstreamParamsNodeForOutput(out.id) : null;
      const sheetNameHint = upParamsForSheet
        ? el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "需要自定义文件名？请在批量数据表用 AI 一键命名"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openBatchSheetForParamsNode(upParamsForSheet),
            }, "⤢ 打开批量数据表")
          )
        : null;

      const listEl = el("div", { class: "pc-plan-list" });
      exp.items.forEach((it, idx) => {
        const chk = el("input", { type: "checkbox", checked: state.selectedOrdinals.has(idx) });
        chk.addEventListener("change", () => {
          if (chk.checked) state.selectedOrdinals.add(idx);
          else state.selectedOrdinals.delete(idx);
          renderDrawer();
        });
        const fnBadge = it.fileName
          ? el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              el("span", { class: "pc-match-fn-pill mono", title: `落盘文件名：${it.fileName}.png` }, `📄 ${it.fileName}.png`)
            )
          : null;
        const refRow = Array.isArray(it.refSpecs) && it.refSpecs.length
          ? el("div", { class: "pc-plan-refs" },
              ...it.refSpecs.map((rs, rIdx) => el("span", {
                class: "pc-plan-ref-chip",
                title: rs.note ? `${rs.role || "参考"}：${rs.note}` : (rs.role || rs.label || "参考图"),
              },
                bindLocalImgFallback(el("img", { src: localImg(rs.path), alt: "" }), { compact: true }),
                `图${rIdx + 1}${rs.role ? `·${rs.role}` : ""}${rs.note ? `(${rs.note.slice(0, 12)}${rs.note.length > 12 ? "…" : ""})` : ""}`
              ))
            )
          : null;
        listEl.appendChild(el("div", { class: "pc-plan-item" },
          chk,
          el("div", { class: "col", style: { gap: "4px", minWidth: "0", flex: "1" } },
            el("strong", null, `${idx + 1}. ${it.theme.slice(0, 48)}`),
            el("span", { class: "muted" }, [it.style, it.style2, it.layout, it.ratio, it.color].filter(Boolean).join(" · ")),
            fnBadge,
            refRow
          ),
          exp.items.length > 1
            ? el("button", {
                type: "button",
                class: "btn btn-sm pc-plan-trial-btn",
                title: `只试跑第 ${idx + 1} 张预览效果`,
                onClick: (e) => {
                  e.preventDefault();
                  e.stopPropagation();
                  void runOutputNode(out, false, false, { onlyIndex: idx });
                },
              }, "试跑")
            : null
        ));
      });

      drawerBody.append(...[quoteLine, goBtn, sheetNameHint, listEl].filter(Boolean));

      if (selCount > 0) {
        api("POST", "/api/quote", { modelRef: effModel, resolution: effRes, count: selCount })
          .then((q) => {
            quoteLine.className = "badge " + (q.source === "provider" || q.freeCount > 0 ? "badge-ok" : "");
            quoteLine.textContent = q.source === "provider"
              ? `自带接口直出 · ${effRes.toUpperCase()} · 已选 ${selCount} 张`
              : `已选 ${selCount} 张 (${effRes.toUpperCase()}) · 免费 ${q.freeCount || 0} 张 · 预计 ${money(q.totalCents)}`;
          })
          .catch(() => { quoteLine.textContent = `已选 ${selCount} / ${exp.items.length} 张 · ${effRes.toUpperCase()}`; });
      }
      return;
    }
  }

  function updateStatusAndSummaries() {
    if (document.activeElement !== titleIn) titleIn.value = state.name || "参数组合画布";
    const statusText = state.dirty ? "有未保存改动（Ctrl+S 保存）" : (state.docId ? "已保存" : "新画布");
    saveDot.classList.toggle("is-dirty", Boolean(state.dirty));
    saveDot.classList.toggle("is-saved", Boolean(!state.dirty && state.docId));
    saveDot.title = statusText;
    saveDot.setAttribute("aria-label", statusText);
    titleAiNameBtn.hidden = Boolean(state.onboardingActive);
    titleSaveBtn.hidden = Boolean(state.onboardingActive);
    titleSaveBtn.classList.toggle("is-dirty", Boolean(state.dirty || !state.docId));
    titleSaveBtn.title = state.dirty ? `保存画布（有未保存改动 · ${SAVE_SHORTCUT_HINT}）` : `保存当前画布（${SAVE_SHORTCUT_HINT}）`;
    titleDelBtn.hidden = Boolean(state.onboardingActive || !state.docId);
    undoBtn.disabled = !state.undoStack.length;
    redoBtn.disabled = !state.redoStack.length;
    state.graph.nodes.filter((n) => n.type === "output").forEach((n) => {
      const cardEl = findMountedCardEl(n.id);
      const badge = cardEl?.querySelector("[data-output-summary]");
      const trialBtn = cardEl?.querySelector("[data-output-trial-btn]");
      if (badge || trialBtn) {
        try {
          const exp = expandOutputNode(n);
          const curRes = RESOLUTIONS.includes(n.resolution) ? n.resolution : "1k";
          if (badge) {
            badge.className = "badge" + (exp.error ? " badge-warn" : " badge-accent");
            badge.textContent = exp.error || `预计输出 ${exp.count} 张 · ${curRes.toUpperCase()}`;
          }
          if (trialBtn) {
            trialBtn.hidden = Boolean(exp.error || exp.items.length <= 1);
          }
        } catch (err) {
          console.error("[canvas] expandOutputNode summary failed:", err);
        }
      }
    });
    state.graph.nodes.filter((n) => n.type === "copy").forEach((n) => {
      const badge = findMountedCardEl(n.id)?.querySelector("[data-copy-summary]");
      if (badge) {
        try {
          const ce = expandCopyNode(n);
          badge.className = "badge" + (ce.error ? " badge-warn" : " badge-accent");
          badge.textContent = ce.error || `已接入 ${ce.count} 页分镜主题 · 将同步生成标题、正文与标签`;
        } catch (err) {
          console.error("[canvas] expandCopyNode summary failed:", err);
        }
      }
    });
  }

  function renderWorkspace() {
    const onboarding = Boolean(state.onboardingActive);
    headerBar.classList.toggle("is-onboarding", onboarding);
    assistantBtn.hidden = onboarding;
    runAllBtn.hidden = onboarding;
    edgeActionsBar.hidden = onboarding || !state.selectedEdgeId;
    bottomDock.classList.toggle("hidden", onboarding);
    zoomPill.classList.toggle("hidden", onboarding);
    helpWrap.classList.toggle("hidden", onboarding);

    const hasBatchRunner = state.graph.nodes.some((n) => n.type === "batch_runner" || n.type === "novel_director");
    const boundBatchIds = state.graph.nodes
      .filter((n) => (n.type === "batch_runner" || n.type === "novel_director") && n.batchId)
      .map((n) => n.batchId);
    if (!hasBatchRunner) {
      state.activeBatchId = "";
      if (state.activePanel === "batch") state.activePanel = "";
    } else if (state.activeBatchId && !boundBatchIds.includes(state.activeBatchId)) {
      state.activeBatchId = boundBatchIds[0] || "";
    }
    const isBatchOnly = hasBatchRunner && !state.graph.nodes.some((n) => n.type === "output");
    xhsBatch?.syncRecoverBannerVisibility?.();
    resultsBtn.hidden = onboarding || !hasBatchRunner;
    const batchRunning = hasBatchRunner && boundBatchIds.some((bid) => xhsBatch?.getBatchDetail?.(bid)?.batch?.status === "running");
    resultsDotEl.hidden = !batchRunning;
    syncRunAllButton();

    if (!state.materializing) {
      applyTransform();
      clear(nodesLayer);
      state.graph.nodes.forEach((node) => nodesLayer.appendChild(renderNodeCard(node, false)));
      drawEdges();
      updatePortsHighlight();
    }
    canvasArchitect.paint();
    if (novelPromo && typeof novelPromo.syncHeaderProjectSlot === "function") {
      novelPromo.syncHeaderProjectSlot(novelProjectSlot);
      if (onboarding) novelProjectSlot.hidden = true;
    }
    const showNovelMigration = !onboarding && !state.materializing && (state.graph?.nodes || []).some(
      (n) => n && (n.type === "novel_source" || n.type === "novel_director" || n.type === "novel_video")
    );
    novelMigrationBanner.hidden = !showNovelMigration;
    if (showNovelMigration && novelProjectSlot && !novelProjectSlot.hidden) {
      Array.from(novelProjectSlot.querySelectorAll("button")).forEach((btn) => {
        if (String(btn.textContent || "").includes("返回有声漫")) {
          btn.remove();
        }
      });
      if (!novelProjectSlot.children.length) {
        novelProjectSlot.hidden = true;
      }
    }
    if (novelPromo && typeof novelPromo.syncPipelineStepperBar === "function") {
      novelPromo.syncPipelineStepperBar(novelStepperBar, { hidden: onboarding || Boolean(state.materializing) });
    }
    updateStatusAndSummaries();
    renderDrawer();
  }

  // ==================== Actions ====================
  async function openCanvasDocById(docId) {
    const cleanId = String(docId || "").trim();
    if (!cleanId) return false;
    if (state.docId === cleanId) {
      // A new mount can reuse the session graph, but not its DOM or batch cache.
      renderWorkspace();
      hydrateLoadedCanvasRuntime();
      return true;
    }
    if (state.dirty && state.docId) {
      await saveCanvas({ silent: true, auto: true });
    }
    try {
      const r = await api("GET", `/api/docs/canvas/${encodeURIComponent(cleanId)}`);
      if (r?.doc) {
        const parsedData = typeof r.doc.data === "string" ? JSON.parse(r.doc.data) : (r.doc.data || {});
        const docProjDir = String(parsedData?.projectDir || "").trim();
        const curIsDef = Boolean(projectState.active?.isDefault);
        const curProj = curIsDef ? "" : activeProjectDirPath();
        if (docProjDir.toLowerCase() !== curProj.toLowerCase()) {
          const sel = await api("POST", "/api/canvas/projects/select", { dir: docProjDir }).catch(() => null);
          if (sel?.projects) applyProjectsPayload(sel.projects);
          if (Array.isArray(sel?.items)) docs = sel.items;
          syncRecentBtnLabel();
        }
        loadDocObj(r.doc);
        renderWorkspace();
        hydrateLoadedCanvasRuntime();
        setTimeout(fitView, 20);
        pulseAnchor();
        return true;
      }
    } catch (err) {
      toast(err?.message || "打开章节画布失败");
    }
    return false;
  }
  async function openContinuationCanvas({ name = "", graph = null, selectedId = "" } = {}) {
    if (!graph || !Array.isArray(graph.nodes)) return false;
    // Archive the current chapter canvas first so its episodes & outputs are safely preserved in 📂 打开 (#328).
    await saveCanvas({ silent: true });
    state.docId = "";
    resetCanvasRuntimeScope();
    state.projectDir = projectState.active && !projectState.active.isDefault ? String(projectState.active.dir || "").trim() : "";
    state.outputRelDir = "";
    state.outputDir = "";
    state.executed = false;
    state.name = String(name || "").trim() || "小说连载·续章";
    state.nameManual = false;
    state.autoTitlePromptSig = "";
    state.onboardingActive = false;
    state.materializing = false;
    state.graph = graph;
    state.selectedId = selectedId || "";
    state.selectedEdgeId = "";
    state.connectFrom = "";
    state.dirty = false;
    state.undoStack = [];
    state.redoStack = [];
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    await saveCanvas({ silent: true });
    return true;
  }

  function newCanvas() {
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
      autoSaveTimer = null;
    }
    canvasArchitect.resetForNewCanvas();
    state.docId = "";
    resetCanvasRuntimeScope();
    state.projectDir = projectState.active && !projectState.active.isDefault ? String(projectState.active.dir || "").trim() : "";
    state.outputRelDir = "";
    state.outputDir = "";
    state.executed = false;
    state.name = "未命名画布";
    state.nameManual = false;
    state.autoTitlePromptSig = "";
    state.fallbackStyle = "";
    state.graph = emptyOnboardingGraph();
    state.view = "free";
    state.panX = 0;
    state.panY = 0;
    state.scale = 1;
    state.selectedId = "";
    state.selectedEdgeId = "";
    state.connectFrom = "";
    state.activePanel = "";
    state.assistantPrompt = "";
    state.assistantRecommendedStyles = [];
    state.assistantRecBarDismissed = false;
    state.dirty = false;
    state.undoStack = [];
    state.redoStack = [];
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    canvasArchitect.paint({ focusInput: true });
  }

  function appendSubWorkflowToCanvas(kind) {
    if (state.onboardingActive) {
      state.onboardingActive = false;
      state.materializing = false;
    }
    const existing = state.graph.nodes || [];
    const originX = existing.length
      ? Math.round(existing.reduce((mx, n) => Math.max(mx, (n.x || 0) + (n.type === "parameters" ? 420 : 380)), 40))
      : 40;
    const originY = 56;
    const prefix = uid(kind === "image_fission" ? "fs" : "wp");
    const primaryStyle = state.fallbackStyle || randomFreeStyleCode(catalog?.styles) || "FA-002";
    const sub = kind === "image_fission"
      ? buildImageFissionSubflow({ fissionDirection: "seasons", pageCount: 4, ratio: "16:9", finalResolution: "2k", primaryStyle, originX, originY, idPrefix: prefix })
      : buildWallpaperAdapterSubflow({ packPreset: "classic", finalResolution: "2k", primaryStyle, originX, originY, idPrefix: prefix });

    // Auto-wire from the rightmost output node on the current canvas (if any) into the sub-workflow's entry reference node
    const latestOutput = [...existing]
      .filter((n) => n.type === "output")
      .sort((a, b) => (b.x || 0) - (a.x || 0))[0] || null;

    state.graph.nodes.push(...sub.nodes);
    state.graph.edges.push(...sub.edges);
    if (latestOutput && sub.entryNodeId) {
      state.graph.edges.push({
        id: uid("e_chain"),
        from: latestOutput.id,
        to: sub.entryNodeId,
      });
    }
    recordEdit(true);
    if (kind === "image_fission") {
      toast(latestOutput
        ? "🔗 已在右侧衔接「图片裂变」4 节点！点击上游满意图「✓ 设为定稿」后即可按自定方向批量裂变"
        : "🧬 已添加「图片裂变」4 节点！上传 1 张源图并指定裂变方向即可批量裂变");
    } else {
      toast(latestOutput
        ? "🔗 已在右侧衔接「壁纸五件套同图适配」4 节点！点击上游满意图「✓ 设为定稿」即可无缝出五端尺寸"
        : "🖼️ 已添加「壁纸五件套同图适配」4 节点！上传 1 张定稿壁纸即可一键适配五端尺寸与样机");
    }
  }

  function addNodeOfType(type, parameter = "", customPos = null, opts = {}) {
    if (state.onboardingActive) {
      state.onboardingActive = false;
      state.materializing = false;
    }
    const existing = state.graph.nodes;
    const x = customPos ? customPos.x : (existing.length
      ? Math.round(existing.reduce((mx, n) => Math.max(mx, (n.x || 0) + (n.type === "parameters" ? 410 : 350)), 36))
      : 36);
    const y = customPos ? customPos.y : (existing.length ? Math.round(48 + ((existing.length - 1) % 3) * 44) : 48);
    const id = uid(type === "reference" ? "ref" : type);
    let node;
    if (type === "reference") {
      const refCount = existing.filter((n) => n.type === "reference").length;
      const isCast = opts.refKind === "cast";
      const castCount = existing.filter((n) => n.type === "reference" && n.sourceMode === "generate").length;
      const refX = customPos ? customPos.x : (isCast ? 36 : x);
      const refY = customPos ? customPos.y : (isCast ? Math.round(36 + castCount * 390) : y);
      node = {
        id,
        type: "reference",
        title: isCast ? `第1步 · 「角色 ${castCount + 1}」角色定妆` : (refCount ? `参考图 ${refCount + 1}` : "参考图"),
        refMode: "bundle",
        sourceMode: isCast ? "generate" : "upload",
        portraitRatio: "16:9",
        portraitView: "three_view",
        portraitCount: 1,
        defaultRole: isCast ? "角色长相" : "",
        defaultNote: "",
        refs: [],
        x: refX,
        y: refY,
      };
    } else if (type === "parameters") {
      node = {
        id,
        type: "parameters",
        mode: "cartesian",
        x,
        y,
        fieldOrder: ["prompt", "style1", "layout", "ratio"],
        fields: { prompt: [""], style1: [initialCandidate("style1", catalog)], layout: [""], ratio: ["3:4"] },
      };
    } else if (type === "parameter") {
      node = { id, type: "parameter", parameter, values: [initialCandidate(parameter, catalog)], x, y };
    } else if (type === "combine") {
      node = { id, type: "combine", mode: "cartesian", x, y };
    } else if (type === "device_mockup") {
      const outs = existing.filter((n) => n.type === "output");
      const lastOut = outs[outs.length - 1];
      node = {
        id,
        type: "device_mockup",
        title: "多设备样机与打包",
        packPreset: String(opts.packPreset || "classic"),
        aspect: String(opts.aspect || "4:3"),
        backdrop: String(opts.backdrop || "auto"),
        resolutionTier: String(opts.resolutionTier || lastOut?.resolution || "2k"),
        mockupPath: "",
        aiDeskPath: "",
        displayMode: "mockup",
        x: customPos ? customPos.x : (lastOut ? Math.round((lastOut.x || 500) + defaultNodeWidth(lastOut.type) + 80) : x),
        y: customPos ? customPos.y : (lastOut ? Math.round(lastOut.y || 120) : y),
      };
    } else if (type === "custom_node") {
      const spec = createDefaultCustomNodeSpec(opts.spec || {});
      node = {
        ...spec,
        id,
        type: "custom_node",
        lastOutput: null,
        x,
        y,
      };
    } else if (type === "copy") {
      const outNode = existing.find((n) => n.type === "output");
      node = {
        id,
        type: "copy",
        title: "小红书文案",
        platform: "xiaohongshu",
        tone: "干货种草",
        requirement: "",
        modelRef: "",
        skillIds: [],
        result: null,
        x: customPos ? customPos.x : (outNode ? Math.round(outNode.x || 500) : x),
        y: customPos ? customPos.y : (outNode ? Math.round((outNode.y || 120) + 310) : y),
      };
    } else if (type === "post") {
      const outs = existing.filter((n) => n.type === "output" || n.type === "copy");
      const rightMost = outs.reduce((mx, n) => Math.max(mx, (n.x || 0) + (n.type === "copy" ? 380 : 340)), 0);
      node = {
        id,
        type: "post",
        title: "小红书笔记",
        platform: "xiaohongshu",
        postId: "",
        postSig: "",
        textConflict: false,
        preview: null,
        x: customPos ? customPos.x : (outs.length ? Math.round(rightMost + 60) : x),
        y: customPos ? customPos.y : (outs.length ? Math.round(Math.min(...outs.map((n) => n.y || 0)) + 120) : y),
      };
    } else if (type === "persona") {
      node = normalizeXhsBatchNode({ id, type: "persona", title: "博主身份", x, y }, catalog);
    } else if (type === "topics") {
      node = normalizeXhsBatchNode({ id, type: "topics", title: "批量选题清单", x, y }, catalog);
    } else if (type === "batch_runner") {
      node = normalizeXhsBatchNode({ id, type: "batch_runner", title: "轮询出图 + 文案", x, y }, catalog);
    } else if (type === "novel_book") {
      node = normalizeNovelPromoNode({ id, type: "novel_book", title: "1. 小说导入与管理", x, y }, catalog);
    } else if (type === "novel_source") {
      const hasBook = existing.some((n) => n.type === "novel_book");
      node = normalizeNovelPromoNode({ id, type: "novel_source", title: hasBook ? "2. 本章原文与分集" : "小说原作与分集", x, y }, catalog);
    } else if (type === "novel_bible") {
      const bkSrc = existing.find((n) => n.type === "novel_book");
      const hasBook = Boolean(bkSrc);
      const inheritedStyle = String(bkSrc?.style || "").trim();
      node = normalizeNovelPromoNode({
        id,
        type: "novel_bible",
        title: hasBook ? "3. 角色与场景设定" : "2. 角色与场景设定",
        projectId: String(bkSrc?.projectId || ""),
        novelTitle: String(bkSrc?.novelTitle || ""),
        eraSpec: String(bkSrc?.eraSpec || ""),
        style: inheritedStyle,
        styleUserPicked: Boolean(inheritedStyle),
        x,
        y,
      }, catalog);
    } else if (type === "novel_director") {
      const bkSrc = existing.find((n) => n.type === "novel_book");
      const bibSrc = existing.find((n) => n.type === "novel_bible");
      const hasBook = Boolean(bkSrc);
      const inheritedStyle = String(bibSrc?.style || bkSrc?.style || "").trim();
      node = normalizeNovelPromoNode({
        id,
        type: "novel_director",
        title: hasBook ? "4. 分镜审稿与出图" : "3. 分镜审稿与出图",
        style1: inheritedStyle,
        styleUserPicked: Boolean(inheritedStyle && (bibSrc?.styleUserPicked || bkSrc?.styleUserPicked || bkSrc?.style)),
        x,
        y,
      }, catalog);
    } else if (type === "novel_video") {
      const hasBook = existing.some((n) => n.type === "novel_book");
      node = normalizeNovelPromoNode({ id, type: "novel_video", title: hasBook ? "5. 漫剧视频合成" : "4. 漫剧视频合成", x, y }, catalog);
    } else {
      node = { id, type: "output", mode: "cartesian", repeat: 1, resolution: "1k", x, y };
    }
    state.graph.nodes.push(node);
    if (type === "reference" && opts.refKind === "cast" && !customPos) {
      for (const dst of existing) {
        if (dst.type === "output" || dst.type === "copy" || dst.type === "batch_runner") {
          if (!state.graph.edges.some((e) => e.from === id && e.to === dst.id)) {
            state.graph.edges.push({ id: uid("edge"), from: id, to: dst.id });
          }
        }
      }
    }
    if (type === "post" && !customPos) wirePostNode(node);
    if (type === "device_mockup" && !customPos) {
      const outs = existing.filter((n) => n.type === "output");
      const lastOut = outs[outs.length - 1];
      if (lastOut && !canConnect(lastOut.id, id)) {
        state.graph.edges.push({ id: uid("edge"), from: lastOut.id, to: id });
      }
    }
    if (type === "novel_book" && !customPos) {
      const sDst = existing.find((n) => n.type === "novel_source");
      if (sDst && !canConnect(id, sDst.id)) state.graph.edges.push({ id: uid("edge"), from: id, to: sDst.id });
    }
    if (type === "novel_source" && !customPos) {
      const bkSrc = existing.find((n) => n.type === "novel_book");
      if (bkSrc && !canConnect(bkSrc.id, id)) state.graph.edges.push({ id: uid("edge"), from: bkSrc.id, to: id });
    }
    if (type === "topics" && !customPos) {
      const pSrc = existing.find((n) => n.type === "persona");
      if (pSrc && !canConnect(pSrc.id, id)) state.graph.edges.push({ id: uid("edge"), from: pSrc.id, to: id });
    }
    if (type === "batch_runner" && !customPos) {
      for (const srcType of ["persona", "topics", "reference"]) {
        const src = existing.find((n) => n.type === srcType);
        if (src && !canConnect(src.id, id)) state.graph.edges.push({ id: uid("edge"), from: src.id, to: id });
      }
    }
    if (type === "novel_bible" && !customPos) {
      const sSrc = existing.find((n) => n.type === "novel_source");
      if (sSrc && !canConnect(sSrc.id, id)) state.graph.edges.push({ id: uid("edge"), from: sSrc.id, to: id });
    }
    if (type === "novel_video" && !customPos) {
      const dSrc = existing.find((n) => n.type === "novel_director");
      if (dSrc && !canConnect(dSrc.id, id)) state.graph.edges.push({ id: uid("edge"), from: dSrc.id, to: id });
    }
    if (type === "novel_director" && !customPos) {
      for (const srcType of ["novel_source", "novel_bible", "reference"]) {
        const src = existing.find((n) => n.type === srcType);
        if (src && !canConnect(src.id, id)) state.graph.edges.push({ id: uid("edge"), from: src.id, to: id });
      }
    }
    if (type === "copy" && !customPos) {
      const src = existing.find((n) => n.type === "combine") || existing.find((n) => n.type === "parameters");
      if (src && !canConnect(src.id, id)) {
        state.graph.edges.push({ id: uid("edge"), from: src.id, to: id });
      }
    }
    if (state.graph.nodes.some((n) => String(n?.type || "").startsWith("novel_"))) {
      novelPromo?.syncBookPipelineDownstream?.();
    }
    state.selectedId = id;
    if (!opts?.skipRecord) recordEdit(true);
    return node;
  }

  function hasLegacyNovelNodes() {
    return (state.graph?.nodes || []).some((n) => String(n?.type || "").startsWith("novel_"));
  }

  function availableNodeMenuEntries() {
    return hasLegacyNovelNodes()
      ? NODE_MENU_ENTRIES
      : NODE_MENU_ENTRIES.filter((it) => !String(it?.type || "").startsWith("novel_"));
  }

  function inferActiveCanvasFlavor() {
    const nodes = Array.isArray(state.graph?.nodes) ? state.graph.nodes : [];
    const nm = String(state.name || "");
    if (hasLegacyNovelNodes()) {
      return "novel";
    }
    if (nodes.some((n) => ["persona", "topics", "batch_runner"].includes(n.type)) || /小红书/.test(nm)) {
      return "xhs";
    }
    return "matrix";
  }

  function openAddNodeDialog() {
    const hasNovel = hasLegacyNovelNodes();
    const entriesPool = availableNodeMenuEntries();
    const activeFlavor = inferActiveCanvasFlavor();
    let showAllNodes = false;
    const flavorMeta = {
      xhs: {
        badge: "📕 当前：小红书批量图文工坊",
        groups: ["小红书批量", "生成流程"],
      },
      novel: {
        badge: "🎬 当前：小说漫剧推文工坊",
        groups: ["小说推文", "生成流程"],
      },
      matrix: {
        badge: "🧩 当前：自由参数矩阵工坊",
        groups: hasNovel ? ["生成流程", "小红书批量", "小说推文"] : ["生成流程", "小红书批量"],
      },
    }[activeFlavor];

    const searchIn = el("input", { class: "input", type: "search", placeholder: "搜索任意节点，如：多设备样机、自定义节点、参考图、主题…" });
    const scopeBar = el("div", { class: "canvas-node-scope-bar" });
    const listBox = el("div", { class: "col", style: { gap: "6px", maxHeight: "52vh", overflowY: "auto" } });
    let savedCustomNodes = [];
    const allGroups = hasNovel
      ? ["小说推文", "小红书批量", "生成流程", "高级节点", "单项参数"]
      : ["小红书批量", "生成流程", "高级节点", "单项参数"];

    const paint = () => {
      clear(scopeBar);
      clear(listBox);
      const q = searchIn.value.trim().toLowerCase();
      const visibleGroups = (q || showAllNodes) ? allGroups : flavorMeta.groups;
      const hiddenCount = (q || showAllNodes)
        ? 0
        : entriesPool.filter((it) => !visibleGroups.includes(it.group)).length;

      scopeBar.append(
        el("span", { class: "muted", style: { fontSize: "12px" } }, q ? `🔍 搜索全部 ${entriesPool.length} 种画布节点` : `${flavorMeta.badge} · 已默认精简显示常用关联节点`)
      );
      if (!q && hiddenCount > 0) {
        scopeBar.append(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            showAllNodes = !showAllNodes;
            paint();
          },
        }, showAllNodes ? "收起不相关高级节点" : `展开全部节点 (+${hiddenCount})`));
      } else if (!q && showAllNodes) {
        scopeBar.append(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            showAllNodes = false;
            paint();
          },
        }, "收起不相关高级节点"));
      }

      visibleGroups.forEach((grp) => {
        const items = entriesPool.filter((it) => it.group === grp && `${it.name} ${it.detail} ${it.parameter || ""}`.toLowerCase().includes(q));
        if (!items.length) return;
        listBox.appendChild(el("span", { class: "studio-row-label", style: { marginTop: "6px" } }, grp));
        items.forEach((it) => {
          listBox.appendChild(el("button", {
            type: "button",
            class: "card row",
            style: { justifyContent: "space-between", padding: "9px 12px", textAlign: "left", cursor: "pointer" },
            onClick: () => {
              closeModal();
              if (it.action === "design_custom_node") {
                openDesignCustomNodeModal(buildCustomNodeCtx(), {
                  onApply: (spec) => {
                    addNodeOfType("custom_node", "", null, { spec });
                  },
                });
                return;
              }
              addNodeOfType(it.type, it.parameter || "", null, it.refKind ? { refKind: it.refKind } : {});
            },
          },
          el("div", { class: "col", style: { gap: "2px" } },
            el("strong", null, it.name),
            it.detail ? el("span", { class: "muted" }, it.detail) : null
          ),
          el("span", { class: "badge" }, it.action === "design_custom_node" ? "设计" : "添加")));
        });
      });

      const matchedSaved = savedCustomNodes.filter((item) => {
        const spec = item?.spec || item?.data || item || {};
        const hay = `${spec.title || item?.name || ""} ${spec.description || ""}`.toLowerCase();
        return !q || hay.includes(q);
      });
      if (matchedSaved.length) {
        listBox.appendChild(el("span", { class: "studio-row-label", style: { marginTop: "6px" } }, `✨ 我的自定义节点 (${matchedSaved.length})`));
        matchedSaved.forEach((item) => {
          const spec = item?.spec || item?.data || item || {};
          const title = `${spec.icon || "✨"} ${spec.title || item?.name || "自定义节点"}`;
          listBox.appendChild(el("button", {
            type: "button",
            class: "card row",
            style: { justifyContent: "space-between", padding: "9px 12px", textAlign: "left", cursor: "pointer" },
            onClick: () => {
              closeModal();
              addNodeOfType("custom_node", "", null, { spec });
            },
          },
          el("div", { class: "col", style: { gap: "2px" } },
            el("strong", null, title),
            spec.description ? el("span", { class: "muted" }, spec.description) : null
          ),
          el("span", { class: "badge badge-accent" }, "添加")));
        });
      }
    };
    searchIn.addEventListener("input", paint);
    showModal("添加画布节点", el("div", { class: "col", style: { gap: "10px" } }, searchIn, scopeBar, listBox), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ]);
    paint();
    searchIn.focus();
    void loadSavedCustomNodes(api).then((items) => {
      if (!listBox.isConnected || !Array.isArray(items) || !items.length) return;
      savedCustomNodes = items;
      paint();
    }).catch(() => {});
  }

  function extractAutoTitlePayloadFromGraph(nodes = [], currentName = "", excludeDocId = "", extraExisting = null) {
    const list = Array.isArray(nodes) ? nodes : [];
    const novelBook = list.find((n) => n.type === "novel_book");
    const novelSrc = list.find((n) => n.type === "novel_source");
    const novelBible = list.find((n) => n.type === "novel_bible");
    const novelDir = list.find((n) => n.type === "novel_director");
    const persona = list.find((n) => n.type === "persona");
    const topicsNode = list.find((n) => n.type === "topics");
    const batchNode = list.find((n) => n.type === "batch_runner");
    const copyNodes = list.filter((n) => n.type === "copy");

    const kind = (novelBook || novelSrc || novelBible || novelDir)
      ? "novel_promo"
      : ((persona || topicsNode || batchNode) ? "xhs_batch" : "combo");

    const themes = [];
    for (const n of list) {
      if (n.type === "parameters" && Array.isArray(n.fields?.theme)) {
        for (const t of n.fields.theme) {
          const s = String(t || "").trim();
          if (s && themes.length < 5) themes.push(s.slice(0, 60));
        }
      } else if (n.type === "prompt" && n.text) {
        const s = String(n.text || "").trim();
        if (s && themes.length < 5) themes.push(s.slice(0, 60));
      }
    }
    if (!themes.length && list === state.graph?.nodes && state.assistantPrompt) {
      themes.push(String(state.assistantPrompt).trim().slice(0, 60));
    }

    const topics = [];
    if (novelSrc?.episodes?.length) {
      for (const ep of novelSrc.episodes) {
        const tp = String(ep?.topic || "").trim();
        if (tp && topics.length < 5) topics.push(tp.slice(0, 48));
      }
    }
    if (topicsNode?.items?.length) {
      for (const it of topicsNode.items) {
        const tp = String(it?.topic || "").trim();
        if (tp && topics.length < 5) topics.push(tp.slice(0, 48));
      }
    }

    const characters = (novelBible?.characters || [])
      .map((c) => String(c?.name || "").trim())
      .filter(Boolean)
      .slice(0, 5);

    const modelRef = novelSrc?.modelRef
      || novelDir?.copyModelRef
      || topicsNode?.modelRef
      || batchNode?.copyModelRef
      || copyNodes[0]?.modelRef
      || state.assistantModelRef
      || modRes?.sceneModels?.canvas
      || modRes?.defaultTextModel
      || "";

    const cleanNovelTitle = String(novelBook?.novelTitle || novelSrc?.novelTitle || novelBible?.novelTitle || "")
      .replace(/[《》「」『』]/g, " ")
      .replace(/\s+/g, " ")
      .trim();

    const existingNames = Array.isArray(extraExisting)
      ? extraExisting.slice(0, 12)
      : docs
          .filter((d) => d.id !== (excludeDocId || state.docId) && d.name && !isPlaceholderCanvasTitle(d.name))
          .map((d) => d.name)
          .slice(0, 12);

    return {
      kind,
      currentName: currentName || "",
      novelTitle: cleanNovelTitle,
      sliceLabel: String(novelSrc?.sliceLabel || "").trim(),
      genre: String(novelBible?.genre || "").trim(),
      worldSummary: String(novelBible?.worldSummary || "").trim(),
      characters,
      personaName: String(persona?.name || "").trim(),
      personaNiche: String(persona?.niche || "").trim(),
      topics,
      themes,
      copyRequirement: String(copyNodes[0]?.requirement || "").trim(),
      existingNames,
      modelRef,
    };
  }

  function buildCanvasAutoTitlePayload() {
    return extractAutoTitlePayloadFromGraph(state.graph?.nodes || [], state.name || "", state.docId || "");
  }

  function buildCanvasDocDataPayload() {
    return {
      format: 2,
      nodes: state.graph.nodes,
      edges: state.graph.edges,
      view: state.view,
      panX: state.panX,
      panY: state.panY,
      scale: state.scale,
      executed: Boolean(state.executed),
      aiNamed: Boolean(state.docId && state.aiNamedDocIds instanceof Set && state.aiNamedDocIds.has(state.docId)),
      ...(state.projectDir ? { projectDir: state.projectDir } : {}),
      ...(state.outputRelDir ? { outputRelDir: state.outputRelDir } : {}),
      ...(state.topicMeta ? { topicMeta: state.topicMeta } : {}),
      ...(state.assistantRecommendedStyles?.length ? { recommendedStyles: state.assistantRecommendedStyles } : {}),
    };
  }

  function openSaveDialog() {
    const defaultName = state.name || "未命名画布";
    const nameInput = el("input", { class: "input", value: defaultName, placeholder: "例如：凡人修仙传·韩立出山", style: { flex: "1" } });
    const aiSuggestBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "让 AI 根据画布实际内容起一个可区分的名字（AI 不可用时保留原名）",
      onClick: async () => {
        aiSuggestBtn.disabled = true;
        aiSuggestBtn.textContent = "✨ 起名中…";
        try {
          const res = await api("POST", "/api/canvas/auto-title", buildCanvasAutoTitlePayload());
          if (res?.source === "ai" && res?.title) {
            nameInput.value = res.title;
            nameInput.focus();
            nameInput.select();
          } else {
            toast("AI 暂不可用，已保留当前名称");
          }
        } catch (err) {
          toast(err?.message || "AI 暂不可用，已保留当前名称");
        } finally {
          aiSuggestBtn.disabled = false;
          aiSuggestBtn.textContent = "✨ AI 缩略起名";
        }
      },
    }, "✨ AI 缩略起名");
    const useStacked = isMainModalOpen();
    let closeSaveDlg = () => closeModal();
    const dlg = (useStacked ? showStackedModal : showModal)("保存画布", el("div", { class: "col", style: { gap: "8px", minWidth: "min(420px, 84vw)" } },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, nameInput, aiSuggestBtn),
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "执行过的画布会自动保存；也可随时在顶部标题栏或「📂 打开」菜单中重命名、打开或删除。")
    ), [
      el("button", { type: "button", class: "btn", onClick: () => closeSaveDlg() }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: async () => {
          const trimmed = nameInput.value.trim();
          state.name = trimmed || "未命名画布";
          state.nameManual = Boolean(trimmed && !isPlaceholderCanvasTitle(trimmed));
          closeSaveDlg();
          await saveCanvas();
        },
      }, "保存"),
    ]);
    if (useStacked && dlg?._closeSelf) closeSaveDlg = dlg._closeSelf;
    nameInput.focus();
    nameInput.select();
  }

  let activeSaveChain = Promise.resolve();

  async function saveCanvas({ silent = false, auto = false } = {}) {
    const run = async () => {
      try {
        const res = await api("PUT", `/api/docs/canvas/${encodeURIComponent(state.docId || "new")}`, {
          name: state.name || "未命名画布",
          data: buildCanvasDocDataPayload(),
        });
        state.docId = res.doc.id;
        try {
          const savedData = typeof res.doc.data === "string" ? JSON.parse(res.doc.data) : (res.doc.data || {});
          if (typeof savedData.outputRelDir === "string" && savedData.outputRelDir.trim()) {
            state.outputRelDir = savedData.outputRelDir.trim();
          }
          state.projectDir = typeof savedData.projectDir === "string" ? savedData.projectDir.trim() : "";
        } catch {}
        state.dirty = false;
        state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
        docs = (await api("GET", "/api/docs/canvas").catch(() => ({ items: docs }))).items || [];
        if (projectState.active) projectState.active.canvasCount = docs.length;
        syncRecentBtnLabel();
        updateStatusAndSummaries();
        if (!silent) inkFeedback("已保存画布", { tone: "seal" });
        else if (auto && saveDot) {
          saveDot.title = "已自动保存";
          saveDot.setAttribute("aria-label", "已自动保存");
        }
        return res.doc;
      } catch (e) {
        if (!silent) toast(e.message);
        return null;
      }
    };
    const next = activeSaveChain.then(run, run);
    activeSaveChain = next.then(() => undefined, () => undefined);
    return next;
  }

  async function requestCanvasAIShortTitle({ targetDocId = "", force = false, showToast = false } = {}) {
    const docIdAtStart = targetDocId || state.docId || "";
    if (!force && state.nameManual) return null;
    if (!force && docIdAtStart && state.aiNamedDocIds instanceof Set && state.aiNamedDocIds.has(docIdAtStart)) {
      return null;
    }
    const payload = buildCanvasAutoTitlePayload();
    try {
      const res = await api("POST", "/api/canvas/auto-title", payload);
      if (res?.source !== "ai") {
        // AI unreachable/failed -> preserve the existing/old name untouched (#319).
        if (showToast) toast("AI 暂不可用，已保留当前名称");
        return null;
      }
      const shortTitle = String(res?.title || "").trim();
      if (!shortTitle) return null;
      if (docIdAtStart && state.aiNamedDocIds instanceof Set) {
        state.aiNamedDocIds.add(docIdAtStart);
      }
      const sameDoc = !docIdAtStart || state.docId === docIdAtStart;
      if (sameDoc && (force || !state.nameManual)) {
        state.name = shortTitle;
        if (force) state.nameManual = true;
        if (document.activeElement !== titleIn) titleIn.value = shortTitle;
        if (state.docId) {
          await saveCanvas({ silent: true, auto: true });
        } else {
          updateStatusAndSummaries();
        }
      } else if (docIdAtStart && !sameDoc) {
        // User already switched away while AI was naming; rename that saved doc directly in SQLite.
        try {
          const got = await api("GET", `/api/docs/canvas/${encodeURIComponent(docIdAtStart)}`);
          if (got?.doc) {
            const parsedData = typeof got.doc.data === "string" ? JSON.parse(got.doc.data) : (got.doc.data || {});
            parsedData.aiNamed = true;
            await api("PUT", `/api/docs/canvas/${encodeURIComponent(docIdAtStart)}`, {
              name: shortTitle,
              data: parsedData,
            });
            docs = (await api("GET", "/api/docs/canvas").catch(() => ({ items: docs }))).items || [];
            syncRecentBtnLabel();
          }
        } catch {}
      }
      if (showToast) {
        pulseAnchor();
      }
      return res;
    } catch {
      return null;
    }
  }

  async function autoSaveExecutedCanvas({ reason = "", triggerAIName = true } = {}) {
    state.executed = true;
    const saved = await saveCanvas({ silent: true, auto: true });
    const savedId = saved?.id || state.docId || "";
    if (triggerAIName && savedId && !state.nameManual && !(state.aiNamedDocIds instanceof Set && state.aiNamedDocIds.has(savedId))) {
      void requestCanvasAIShortTitle({ targetDocId: savedId, force: false, showToast: false });
    }
    return saved;
  }

  async function copyTextToClipboard(text) {
    if (navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return;
      } catch {}
    }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); } finally { ta.remove(); }
  }

  async function runCopyNode(copyNode) {
    if (!copyNode || state.copyRunningIds.has(copyNode.id)) return;
    const exp = expandCopyNode(copyNode);
    if (exp.error && !copyNode.requirement?.trim()) {
      toast(exp.error);
      return;
    }
    const copySeq = (state._copyCancelEpoch || 0);
    state.copyRunningIds.add(copyNode.id);
    renderWorkspace();
    try {
      const copyPromptSig = canvasItemsPromptSig(exp.items);
      const copyBaseName = (state.nameManual || (state.autoTitlePromptSig && copyPromptSig === state.autoTitlePromptSig))
        ? state.name
        : "";
      const effectiveCopyTitle = deriveCanvasRunTitle(copyBaseName, exp.items, [], copyBaseName ? state.assistantPrompt : "");
      const res = await api("POST", "/api/canvas/copy", {
        platform: copyNode.platform || "xiaohongshu",
        tone: copyNode.tone || "干货种草",
        title: effectiveCopyTitle,
        requirement: copyNode.requirement || "",
        modelRef: state.assistantModelRef || copyNode.modelRef || readModelPref("canvas", "text") || modRes.sceneModels?.canvas || modRes.defaultTextModel || "",
        skillIds: Array.isArray(copyNode.skillIds) ? copyNode.skillIds : [],
        items: exp.items,
      });
      if ((state._copyCancelEpoch || 0) !== copySeq) return;
      const titles = Array.isArray(res.titles) && res.titles.length ? res.titles : [effectiveCopyTitle || "新图文笔记"];
      copyNode.result = {
        platform: res.platform || copyNode.platform || "xiaohongshu",
        titles,
        selectedTitleIdx: 0,
        activeTitle: titles[0] || "",
        content: String(res.content || ""),
        tags: Array.isArray(res.tags) ? res.tags : [],
        model: res.model || res.harnessName || "",
        usedSkills: Array.isArray(res.usedSkills) ? res.usedSkills : [],
      };
      recordEdit(true);
      void autoSaveExecutedCanvas({ reason: "copy_node" });
      toast(`「${copyNode.title || "文案生成"}」已生成 ${titles.length} 个备选标题与正文`);
      schedulePostSync();
    } catch (e) {
      if ((state._copyCancelEpoch || 0) === copySeq) {
        toast(e.message || "文案生成失败");
      }
    } finally {
      state.copyRunningIds.delete(copyNode.id);
      renderWorkspace();
    }
  }

  async function stopAllOutputs() {
    if (state.stoppingAll) return;
    const summary = getCanvasGlobalRunSummary();
    if (!summary.isRunning) {
      syncRunAllButton();
      return;
    }
    state.stoppingAll = true;
    state.runAllSubmitting = false;
    syncRunAllButton();

    let canceledImgs = 0;
    let pausedBatches = 0;
    let canceledCopies = 0;
    try {
      const jobs = [];
      for (const bid of summary.runningBatchIds) {
        jobs.push(
          api("POST", `/api/canvas/batch/${encodeURIComponent(bid)}/pause`, {})
            .then(() => {
              pausedBatches++;
              return xhsBatch?.refreshBatch?.(bid);
            })
            .catch(() => {})
        );
      }
      for (const imId of summary.activeImageIds) {
        jobs.push(
          api("POST", `/api/images/${encodeURIComponent(imId)}/cancel`, {})
            .then(() => { canceledImgs++; })
            .catch(() => {})
        );
      }
      if (state.copyRunningIds instanceof Set && state.copyRunningIds.size > 0) {
        canceledCopies = state.copyRunningIds.size;
        state._copyCancelEpoch = (state._copyCancelEpoch || 0) + 1;
        state.copyRunningIds.clear();
      }
      await Promise.allSettled(jobs);

      // Refresh run snapshots for affected output nodes so UI reflects canceled status promptly.
      const outRunIds = Array.from(new Set(
        state.graph.nodes.filter((n) => n.type === "output" && n.runId).map((n) => n.runId)
      ));
      await Promise.allSettled(outRunIds.map((rid) => refreshRunInCanvas(rid).catch(() => {})));

      const parts = [];
      if (canceledImgs > 0) parts.push(`已终止 ${canceledImgs} 张出图`);
      if (pausedBatches > 0) parts.push(`已暂停 ${pausedBatches} 个批跑工厂`);
      if (canceledCopies > 0) parts.push(`已取消 ${canceledCopies} 项文案生成`);
      toast(parts.length ? `${parts.join(" · ")}（已完成内容已保留）` : "已终止当前运行任务");
    } finally {
      state.stoppingAll = false;
      renderWorkspace();
    }
  }

  const stage1PendingGuideNodeIds = new Set();

  async function runAllOutputs() {
    const batchRunners = state.graph.nodes.filter((n) => n.type === "batch_runner" || n.type === "novel_director");
    const outNodes = state.graph.nodes.filter((n) => n.type === "output");
    const copyNodes = state.graph.nodes.filter((n) => n.type === "copy");
    if (batchRunners.length && !outNodes.length) {
      const targetRunner = batchRunners[0];
      if (targetRunner?.type === "novel_director" && (targetRunner.gateMode || "plan_first") === "plan_first") {
        await xhsBatch.planDirectorScripts(targetRunner);
        return;
      }
      state.runAllSubmitting = true;
      syncRunAllButton();
      try {
        await xhsBatch.startOrSyncBatch(targetRunner);
      } finally {
        state.runAllSubmitting = false;
        syncRunAllButton();
      }
      return;
    }
    const validOuts = outNodes.filter((n) => {
      const e = expandOutputNode(n);
      return !e.error && e.items.length > 0;
    });
    const validCopies = copyNodes.filter((n) => {
      const e = expandCopyNode(n);
      return (!e.error && e.items.length > 0) || Boolean(n.requirement?.trim());
    });
    if (!validOuts.length && !validCopies.length) {
      const firstOut = primaryOutputNode();
      if (firstOut) {
        await runOutputNode(firstOut, false);
      } else if (copyNodes[0]) {
        await runCopyNode(copyNodes[0]);
      } else {
        toast("请先添加并连接「批量出图」或「文案生成」节点");
      }
      return;
    }
    // DAG-stage-aware execution (#996):
    // 1) When an upstream output feeds a downstream reference node whose refs is empty,
    //    run ONLY the ready Stage-1 output(s) first and skip gated downstream output(s) cleanly.
    // 2) Once the user locks a master image into that reference node, skip re-running the
    //    already-completed Stage-1 output so Stage-2 runs directly without burning extra credits.
    const isGatedByEmptyUpstreamOutRef = (outNode) => {
      const pending = pendingStage1RefNodesFor(outNode.id);
      return pending.some((rn) => rn.sourceMode !== "generate" && !(rn.refs || []).length);
    };
    const isCompletedStage1DraftWithLockedDownstream = (outNode, allValidOuts) => {
      const runObj = outNode.runId ? state.runsById.get(outNode.runId) : null;
      const hasDone = Boolean(runObj?.images?.some((im) => im.status === "done" && im.path));
      if (!hasDone) return false;
      const lockedRefIds = (state.graph?.edges || [])
        .filter((e) => e.from === outNode.id)
        .map((e) => (state.graph?.nodes || []).find((n) => n.id === e.to && n.type === "reference"))
        .filter((rn) => rn && Array.isArray(rn.refs) && rn.refs.length > 0)
        .map((rn) => rn.id);
      if (!lockedRefIds.length) return false;
      return allValidOuts.some((other) => other.id !== outNode.id
        && (state.graph?.edges || []).some((e) => lockedRefIds.includes(e.from) && e.to === other.id));
    };

    const gatedOuts = validOuts.filter(isGatedByEmptyUpstreamOutRef);
    let outsToRun = validOuts;
    let pausedAfterStage1 = false;
    if (gatedOuts.length > 0) {
      const readyOuts = validOuts.filter((n) => !isGatedByEmptyUpstreamOutRef(n));
      if (readyOuts.length > 0) {
        outsToRun = readyOuts;
        pausedAfterStage1 = true;
      }
    } else if (validOuts.length > 1) {
      const stage2Outs = validOuts.filter((n) => !isCompletedStage1DraftWithLockedDownstream(n, validOuts));
      if (stage2Outs.length > 0 && stage2Outs.length < validOuts.length) {
        outsToRun = stage2Outs;
      }
    }

    state.runAllSubmitting = true;
    syncRunAllButton();
    try {
      const tasks = [
        ...outsToRun.map((n) => runOutputNode(n, false)),
        ...(pausedAfterStage1 ? [] : validCopies.map((n) => runCopyNode(n))),
      ];
      await Promise.allSettled(tasks);
      if (pausedAfterStage1) {
        let anyAlreadyDone = false;
        let anyPendingAsync = false;
        for (const n of outsToRun) {
          const rObj = n.runId ? state.runsById.get(n.runId) : null;
          const imgs = Array.isArray(rObj?.images) ? rObj.images : [];
          const hasDone = imgs.some((im) => im.status === "done");
          const hasActive = imgs.some((im) => im.status === "queued" || im.status === "running");
          if (hasDone && !hasActive) {
            anyAlreadyDone = true;
          } else if (n.runId) {
            stage1PendingGuideNodeIds.add(n.id);
            anyPendingAsync = true;
          }
        }
        if (anyAlreadyDone) {
          toast("试样已完成！点击满意样图上的「✓ 设为定稿」，再点击启动批跑即可继续生成下游五件套");
        } else if (anyPendingAsync) {
          toast("已启动试样出图，完成后点击满意样图上的「✓ 设为定稿」，再点击启动批跑即可继续生成下游五件套");
        }
      }
    } finally {
      state.runAllSubmitting = false;
      syncRunAllButton();
    }
  }

  // ==================== Persistent Large-Batch Sheet Job Manager (#839) ====================
  const sheetJobsById = new Map();
  const sheetJobTimers = new Map();
  let activeSheetJobSync = null;

  function stopSheetJobPoll(jobId) {
    const t = sheetJobTimers.get(jobId);
    if (t) {
      clearInterval(t);
      sheetJobTimers.delete(jobId);
    }
  }

  function applySheetJobUpdate(job, paramsNode) {
    if (!job?.id) return;
    sheetJobsById.set(job.id, job);
    if (paramsNode?.sheet) {
      paramsNode.sheet.activeJobId = job.id;
      const changed = mergeJobSnapshotIntoSheet(paramsNode, job);
      if (changed) {
        state.dirty = true;
        scheduleAutoSave();
      }
    }
    activeSheetJobSync?.(job);
    const activeTag = document.activeElement?.tagName;
    const isTyping = activeTag === "INPUT" || activeTag === "TEXTAREA";
    if (!isTyping) renderWorkspace();
  }

  function startSheetJobPoll(jobId, paramsNode) {
    stopSheetJobPoll(jobId);
    const poll = async () => {
      if (!host.isConnected) { stopSheetJobPoll(jobId); return; }
      try {
        const res = await api("GET", `/api/canvas/sheet-jobs/${encodeURIComponent(jobId)}`);
        const job = res?.job;
        if (!job) return;
        const prev = sheetJobsById.get(jobId);
        applySheetJobUpdate(job, paramsNode);
        if (job.status !== "running") {
          stopSheetJobPoll(jobId);
          if (prev?.status === "running") {
            const hasPermErr = Boolean(job.lastErrorCode || job.lastError) && (job.status === "error" || job.status === "paused" || (job.status === "done" && job.failed > 0));
            const permHandled = hasPermErr && maybeHandleGenerationPermissionError(job, {
              stacked: true,
              styles: catalog?.styles || [],
              layouts: catalog?.layouts || [],
              actionLabel: "续跑批量出图",
              onRetry: () => { void resumeCanvasSheetJob(job.id, paramsNode, { retryFailed: true }); },
            });
            if (!permHandled) {
              if (job.status === "done") toast(`✓ 批量出图完成：成功 ${job.completed} 张${job.failed ? `，失败 ${job.failed} 张` : ""}`, job.failed ? { type: "warn" } : undefined);
              else if (job.status === "paused") toast("⏸ 批量出图已暂停，可随时断点续跑");
              else if (job.status === "stopped") toast(`⏹ 已终止批量出图（已完成 ${job.completed} 张）`);
              else if (job.status === "error") toast(`批量出图失败：${job.lastError || "请检查模型配置"}`, { type: "error" });
            }
          }
          void saveCanvas({ silent: true, auto: true });
        }
      } catch {
        // transient poll error
      }
    };
    sheetJobTimers.set(jobId, setInterval(() => void poll(), 1200));
  }

  async function hydrateCanvasSheetJob(jobId, paramsNode) {
    if (!jobId) return;
    try {
      const res = await api("GET", `/api/canvas/sheet-jobs/${encodeURIComponent(jobId)}`);
      const job = res?.job;
      if (!job) return;
      applySheetJobUpdate(job, paramsNode);
      if (job.status === "running") startSheetJobPoll(job.id, paramsNode);
    } catch {}
  }

  async function pauseCanvasSheetJob(jobId, paramsNode) {
    try {
      const res = await api("POST", `/api/canvas/sheet-jobs/${encodeURIComponent(jobId)}/pause`, {});
      if (res?.job) applySheetJobUpdate(res.job, paramsNode);
    } catch (e) { toast(e?.message || "暂停失败", { type: "error" }); }
  }

  async function resumeCanvasSheetJob(jobId, paramsNode, opts = {}) {
    const targetOut = paramsNode?.id ? findDownstreamOutputForParams(paramsNode.id) : null;
    const effModel = state.modelRef || targetOut?.modelRef || readModelPref("canvas", "image") || "";
    const effRes = targetOut?.resolution || "1k";
    let checkItems = [];
    if (paramsNode) {
      const exp = targetOut ? expandOutputNode(targetOut) : null;
      if (exp && !exp.error && Array.isArray(exp.items) && exp.items.length) {
        checkItems = exp.items;
      } else {
        const directSheet = expandSheetRows(paramsNode);
        if (directSheet && !directSheet.error && Array.isArray(directSheet.combinedRows)) {
          checkItems = directSheet.combinedRows.map(rowToGenerateItem);
        }
      }
    }
    if (checkItems.length && preflightGeneratePermissions({
      model: effModel,
      modelRef: effModel,
      items: checkItems,
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      stacked: true,
      actionLabel: "解锁并续跑批量出图",
      onUnlocked: () => { void resumeCanvasSheetJob(jobId, paramsNode, opts); },
    })) {
      return;
    }
    try {
      const res = await api("POST", `/api/canvas/sheet-jobs/${encodeURIComponent(jobId)}/resume`, {
        retryFailed: Boolean(opts.retryFailed),
        rowIds: Array.isArray(opts.rowIds) ? opts.rowIds : [],
        concurrency: opts.concurrency || 0,
      });
      if (res?.job) {
        applySheetJobUpdate(res.job, paramsNode);
        startSheetJobPoll(res.job.id, paramsNode);
        toast("▶ 已从断点恢复批量出图");
      }
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        resolution: effRes,
        actionLabel: "解锁并续跑批量出图",
        onRetry: () => { void resumeCanvasSheetJob(jobId, paramsNode, opts); },
      })) {
        return;
      }
      toast(e?.message || "续跑失败", { type: "error" });
    }
  }

  async function stopCanvasSheetJob(jobId, paramsNode) {
    try {
      const res = await api("POST", `/api/canvas/sheet-jobs/${encodeURIComponent(jobId)}/stop`, {});
      stopSheetJobPoll(jobId);
      if (res?.job) applySheetJobUpdate(res.job, paramsNode);
    } catch (e) { toast(e?.message || "终止失败", { type: "error" }); }
  }

  function findDownstreamOutputForParams(paramsNodeId) {
    const outEdge = (state.graph?.edges || []).find((e) => e.from === paramsNodeId);
    if (outEdge) {
      const direct = (state.graph?.nodes || []).find((n) => n.id === outEdge.to && n.type === "output");
      if (direct) return direct;
    }
    return primaryOutputNode();
  }

  async function startCanvasSheetJob({ node, outNode = null, runMode = "all", trialCount = 3, rowIds = null, modelRef = "", resolution = "", concurrency = 3 }) {
    const targetOut = outNode || findDownstreamOutputForParams(node.id);
    let exp = targetOut ? expandOutputNode(targetOut) : null;
    if (!exp || exp.error || !exp.rows?.length) {
      const directSheet = expandSheetRows(node);
      if (!directSheet || directSheet.error) {
        return toast(directSheet?.error || exp?.error || "没有可执行的出图行", { type: "warn" });
      }
      exp = { rows: directSheet.combinedRows, items: directSheet.combinedRows.map(rowToGenerateItem) };
    }
    const idFilter = Array.isArray(rowIds) && rowIds.length ? new Set(rowIds) : null;
    const payloadItems = [];
    for (let i = 0; i < exp.rows.length; i++) {
      const r = exp.rows[i];
      const rid = r._sheetRowId || `row_${i + 1}`;
      if (idFilter && !idFilter.has(rid)) continue;
      payloadItems.push({
        rowId: rid,
        rowIndex: r._sheetRowIndex || (i + 1),
        group: r._sheetGroup || "",
        fileName: r._sheetFileName || exp.items[i]?.fileName || "",
        title: r._sheetTitle || String(exp.items[i]?.theme || "").slice(0, 20),
        item: exp.items[i],
      });
    }
    if (!payloadItems.length) return toast("所选范围内没有待出图的行", { type: "warn" });

    const effModel = modelRef || state.modelRef || targetOut?.modelRef || readModelPref("canvas", "image") || "";
    const effRes = resolution || targetOut?.resolution || "1k";
    if (preflightGeneratePermissions({
      model: effModel,
      modelRef: effModel,
      items: payloadItems.map((p) => p.item).filter(Boolean),
      styles: catalog?.styles || [],
      layouts: catalog?.layouts || [],
      stacked: true,
      imageCount: payloadItems.length,
      actionLabel: `解锁并启动 ${payloadItems.length} 张批量出图`,
      onUnlocked: () => {
        void startCanvasSheetJob({ node, outNode, runMode, trialCount, rowIds, modelRef, resolution, concurrency });
      },
    })) {
      return;
    }
    try {
      const res = await api("POST", "/api/canvas/sheet-jobs/start", {
        canvasDocId: state.docId || state.workspaceKey || "",
        paramsNodeId: node.id,
        outputNodeId: targetOut?.id || "",
        title: state.name || node.title || "画布批量出图",
        outputRelDir: state.outputRelDir || "",
        modelRef: effModel,
        resolution: effRes,
        concurrency: concurrency || 3,
        runMode,
        trialCount: trialCount || 3,
        items: payloadItems,
      });
      const job = res?.job;
      if (!job?.id) return;
      promoteFieldsToSheet(node);
      applySheetJobUpdate(job, node);
      startSheetJobPoll(job.id, node);
      toast(`🚀 已启动 ${job.total} 张批量出图任务（${job.concurrency} 路并发）`);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        stacked: true,
        styles: catalog?.styles || [],
        layouts: catalog?.layouts || [],
        resolution: effRes,
        actionLabel: `解锁并启动 ${payloadItems.length} 张批量出图`,
        onRetry: () => {
          void startCanvasSheetJob({ node, outNode, runMode, trialCount, rowIds, modelRef, resolution, concurrency });
        },
      })) {
        return;
      }
      toast(e?.message || "启动批量作业失败", { type: "error" });
    }
  }

  function openBatchSheetForParamsNode(paramsNode) {
    const outNode = findDownstreamOutputForParams(paramsNode.id);
    const activeJob = paramsNode.sheet?.activeJobId ? sheetJobsById.get(paramsNode.sheet.activeJobId) : null;
    openCanvasBatchSheetModal({
      node: paramsNode,
      catalog,
      modelRef: state.assistantModelRef || readModelPref("canvas", "text") || "",
      defaultImageModel: state.modelRef || outNode?.modelRef || readModelPref("canvas", "image") || "",
      defaultResolution: outNode?.resolution || "1k",
      activeJob,
      onChanged: () => { recordEdit(false); },
      onSave: () => { triggerCanvasSaveShortcut(); },
      onImageRenamed: (res) => syncRenamedImagePathInCanvas(res),
      onStartSheetJob: (opts) => void startCanvasSheetJob({ ...opts, outNode }),
      onPauseJob: (jid) => void pauseCanvasSheetJob(jid, paramsNode),
      onResumeJob: (jid, opts) => void resumeCanvasSheetJob(jid, paramsNode, opts),
      onStopJob: (jid) => void stopCanvasSheetJob(jid, paramsNode),
      onPickRefs: (row, done) => {
        openRefPickerForList(row.refs || [], {
          defaultRole: "角色长相",
          defaultNote: row.refHint || "",
          title: `为本行选择专属参考图`,
          onPicked: (next) => done(next),
        });
      },
      registerJobSync: (fn) => {
        activeSheetJobSync = fn;
        return () => { if (activeSheetJobSync === fn) activeSheetJobSync = null; };
      },
      onClosed: () => { renderWorkspace(); },
    });
  }

  async function runOutputNode(outNode, confirmed, skipStageGate = false, runOpts = null) {
    let exp = expandOutputNode(outNode);
    if (exp.error || !exp.items.length) {
      toast(exp.error || "请先连接包含有效主题、画风或参考图的节点");
      return;
    }
    if (!skipStageGate && !confirmed) {
      const gateRes = await ensureUpstreamStage1RefsReady(outNode.id, {
        downstreamLabel: outNode.title || "批量出图",
        continueFn: () => { void runOutputNode(outNode, confirmed, true, runOpts); },
        skipFn: () => { void runOutputNode(outNode, confirmed, true, runOpts); },
      });
      if (!gateRes?.ready) return;
      // Re-expand so newly locked upstream character reference image(s) flow into every output item (#632).
      exp = expandOutputNode(outNode);
      if (exp.error || !exp.items.length) {
        toast(exp.error || "请先连接包含有效主题、画风或参考图的节点");
        return;
      }
    }
    // Route sheet-backed or large batches (>10 images) through the persistent resumable Canvas Sheet Runner (#839)
    const upParams = findUpstreamParamsNodeForOutput(outNode.id);
    if (!runOpts && upParams && (upParams.sheet?.enabled || exp.items.length > 10)) {
      promoteFieldsToSheet(upParams);
      const stats = sheetSummaryStats(upParams);
      const pendingCnt = upParams.sheet.rows.filter((r) => r.enabled !== false && r.status !== "done").length;
      const totalToRun = pendingCnt > 0 ? pendingCnt : stats.enabled;
      void openSheetLaunchModal({
        title: state.name || outNode.title || "画布批量出图",
        totalCount: totalToRun || exp.items.length,
        failedCount: stats.failed,
        defaultModelRef: state.modelRef || outNode.modelRef || readModelPref("canvas", "image") || "",
        defaultResolution: outNode.resolution || "1k",
        onLaunch: ({ runMode, trialCount, modelRef, resolution, concurrency }) => {
          let targetIds = null;
          if (runMode === "failed") targetIds = upParams.sheet.rows.filter((r) => r.status === "failed" || r.needsRedraw).map((r) => r.id);
          else if (runMode === "all" && pendingCnt > 0) targetIds = upParams.sheet.rows.filter((r) => r.enabled !== false && r.status !== "done").map((r) => r.id);
          void startCanvasSheetJob({
            node: upParams,
            outNode,
            runMode,
            trialCount,
            rowIds: targetIds,
            modelRef,
            resolution,
            concurrency,
          });
        },
      });
      return;
    }
    if (runOpts && Number.isInteger(runOpts.onlyIndex)) {
      const idx = Math.max(0, Math.min(exp.items.length - 1, runOpts.onlyIndex));
      const one = exp.items[idx];
      await runItems([one], confirmed, outNode, true, {
        isTrial: true,
        trialIndex: idx,
        trialSig: canvasSingleItemSig(one),
      });
      return;
    }
    if (runOpts && Number.isInteger(runOpts.skipIndex)) {
      const remaining = exp.items.filter((_, i) => i !== runOpts.skipIndex);
      if (!remaining.length) {
        toast("所有待出图已生成完成");
        return;
      }
      await runItems(remaining, confirmed, outNode, false);
      return;
    }
    await runItems(exp.items, confirmed, outNode);
  }

  function canvasSingleItemSig(it) {
    return JSON.stringify([
      String(it?.theme || "").trim(),
      String(it?.text || "").trim(),
      String(it?.style || "").trim(),
      String(it?.style2 || "").trim(),
      String(it?.layout || "").trim(),
      String(it?.color || "").trim(),
      String(it?.tone || "").trim(),
      String(it?.mood || "").trim(),
      String(it?.ratio || "").trim(),
      String(it?.mode || "").trim(),
      String(it?.extra || "").trim(),
      Array.isArray(it?.refs) ? it.refs : [],
    ]);
  }

  function dedupeCanvasGenerateItems(items) {
    const seen = new Set();
    const unique = [];
    for (const it of items || []) {
      const sig = canvasSingleItemSig(it);
      if (!seen.has(sig)) {
        seen.add(sig);
        unique.push(it);
      }
    }
    return unique;
  }

  function findUpstreamParamsNodeForOutput(outNodeId) {
    const visited = new Set();
    const walk = (nid) => {
      if (visited.has(nid)) return null;
      visited.add(nid);
      for (const edge of (state.graph?.edges || [])) {
        if (edge.to !== nid) continue;
        const src = (state.graph?.nodes || []).find((n) => n.id === edge.from);
        if (!src) continue;
        if (src.type === "parameters") return src;
        if (src.type === "combine") {
          const hit = walk(src.id);
          if (hit) return hit;
        }
      }
      return null;
    };
    return walk(outNodeId);
  }

  const SPLIT_SKILL_PREF_KEY = "handraw:canvas:splitSkillIds";
  function readSavedSkillIds(key) {
    try {
      const raw = JSON.parse(localStorage.getItem(key) || "[]");
      return Array.isArray(raw) ? raw.filter((v) => typeof v === "string" && v.trim()) : [];
    } catch {
      return [];
    }
  }
  function saveSkillIds(key, ids) {
    try {
      const cleaned = Array.isArray(ids) ? ids.filter((v) => typeof v === "string" && v.trim()) : [];
      localStorage.setItem(key, JSON.stringify(cleaned));
    } catch {}
  }

  let splittingScenesBusy = false;
  async function splitSingleThemeIntoScenes(paramsNode, outNode, targetCount = 6, skillIds = null) {
    if (!paramsNode || splittingScenesBusy) return false;
    const prompts = Array.isArray(paramsNode.fields?.prompt) ? paramsNode.fields.prompt : [];
    const seed = String(prompts.find((v) => String(v || "").trim()) || "").trim();
    if (!seed) {
      toast("请先在「出图参数」填写主题内容");
      return false;
    }
    const count = Math.max(2, Math.min(24, Number(targetCount) || 6));
    const effSkillIds = Array.isArray(skillIds) ? skillIds.filter(Boolean) : readSavedSkillIds(SPLIT_SKILL_PREF_KEY);
    splittingScenesBusy = true;
    toast(`✨ 正在用 AI 将主题拆分为 ${count} 页连续不同场景分镜…`);
    try {
      const refNodes = (state.graph?.nodes || []).filter((n) => n.type === "reference" && (n.refs?.length || n.defaultNote));
      const charDescs = refNodes
        .filter((n) => n.sourceMode === "generate" || n.defaultRole === "角色长相")
        .map((n) => {
          const nm = extractCharacterShortName(n);
          const note = String(n.defaultNote || "").trim().slice(0, 60);
          return note ? `${nm}（${note}）` : nm;
        });
      const refHint = charDescs.length
        ? `已知固定角色：${charDescs.join("；")}。请在每页主题中直接写出具体角色名与简短核心穿搭特征。`
        : (refNodes.length ? "保持同一固定主角形象连贯出场。" : "");
      const ask = `请将这个主题拆分为 ${count} 张连续推进、各不相同的故事场景图文分镜（严格输出 ${count} 条 fields.prompt，output.repeat 固定为 1，并为每页搭配最匹配的图型 layout）：「${seed}」。${refHint}【严禁出封面主题图：若为漫画/故事/连载，不要在第 1 页画封面海报或大标题引导页，第 1 页直接进入故事第 1 幕真实剧情开讲，优先选用 SB-006/SC-025/SB-003/SB-007/SC-005/SB-002 等故事分镜图型，不要选 SC-001 封面卡。】【极其重要：生图时每张图完全无上下文，每条主题必须 40~90 字完全自包含——严禁使用「她/他/两人/他们/主角/对方/同上」等裸代词或「终于回应/约定」等抽象概括，必须写清具体是谁（名字+穿搭）、具体时间地点、可被画出来的动作神态与关键物件。】`;
      const res = await api("POST", "/api/canvas/assistant", {
        prompt: ask,
        modelRef: state.assistantModelRef || readModelPref("canvas", "text") || "",
        ...(effSkillIds.length ? { skillIds: effSkillIds } : {}),
      });
      const nodes = res?.nodes || res?.raw?.nodes || [];
      const genParams = nodes.find((n) => n && n.type === "parameters" && n.fields && Array.isArray(n.fields.prompt) && n.fields.prompt.length >= 2);
      const newPrompts = (genParams?.fields?.prompt || []).map((s) => String(s || "").trim()).filter(Boolean);
      if (newPrompts.length < 2) {
        toast("AI 未能拆出多页分镜，请手动点「＋ 添加主题候选」或换个描述重试", "error");
        return false;
      }
      if (!paramsNode.fields || typeof paramsNode.fields !== "object") paramsNode.fields = {};
      paramsNode.fields.prompt = newPrompts;
      paramsNode.mode = "zip";
      const newLayouts = Array.isArray(genParams?.fields?.layout)
        ? genParams.fields.layout.map((s) => String(s || "").trim())
        : [];
      if (newLayouts.length === newPrompts.length && newLayouts.some(Boolean)) {
        paramsNode.fields.layout = newLayouts;
        if (!Array.isArray(paramsNode.fieldOrder)) paramsNode.fieldOrder = ["prompt", "style1", "layout", "ratio"];
        if (!paramsNode.fieldOrder.includes("layout")) paramsNode.fieldOrder.push("layout");
      }
      paramsNode.themeRefs = newPrompts.map(() => []);
      paramsNode.themeRefHints = newPrompts.map(() => "");
      if (outNode && outNode.type === "output") {
        outNode.repeat = 1;
      }
      recordEdit(true);
      updateStatusAndSummaries();
      toast(`✓ 已拆分为 ${newPrompts.length} 页不同场景分镜（已保留你的画风与参考图，每题重复已重置为 1）`);
      focusCanvasNode(paramsNode.id);
      return true;
    } catch (err) {
      toast(err?.message || "AI 拆分分镜失败，请稍后重试", "error");
      return false;
    } finally {
      splittingScenesBusy = false;
    }
  }

  function openSplitScenesModal(paramsNode, outNode, defaultCount = 6) {
    let chosen = Math.max(2, Math.min(24, Number(defaultCount) || 6));
    let chosenSkillIds = readSavedSkillIds(SPLIT_SKILL_PREF_KEY);
    const seed = String((paramsNode.fields?.prompt || []).find((v) => String(v || "").trim()) || "").trim();
    const numIn = el("input", {
      type: "number",
      class: "input",
      min: "2",
      max: "24",
      value: String(chosen),
      style: { width: "78px" },
      onInput: (e) => { chosen = Math.max(2, Math.min(24, Number(e.currentTarget.value) || 6)); },
    });
    const pillsWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    const paintPills = () => {
      clear(pillsWrap);
      for (const n of [4, 6, 8, 10]) {
        pillsWrap.append(el("button", {
          type: "button",
          class: "btn btn-sm" + (chosen === n ? " btn-primary" : ""),
          onClick: () => {
            chosen = n;
            numIn.value = String(n);
            paintPills();
          },
        }, `${n} 页`));
      }
    };
    const skillBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (chosenSkillIds.length ? " pill-accent" : ""),
      title: "挂载已启用的分镜 Skill（仅控制叙事节奏、钩子与结构，不影响严格 JSON 与自包含规则）",
      onClick: () => openSharedSkillPickerModal({
        selectedIds: chosenSkillIds,
        title: "挂载分镜拆分 Skill（可选）",
        onChange: (ids) => {
          chosenSkillIds = Array.isArray(ids) ? ids.filter(Boolean) : [];
          saveSkillIds(SPLIT_SKILL_PREF_KEY, chosenSkillIds);
          skillBtn.textContent = chosenSkillIds.length ? `🎬 分镜 Skill (${chosenSkillIds.length})` : "🎬 分镜 Skill";
          skillBtn.classList.toggle("pill-accent", chosenSkillIds.length > 0);
        },
      }),
    }, chosenSkillIds.length ? `🎬 分镜 Skill (${chosenSkillIds.length})` : "🎬 分镜 Skill");
    paintPills();
    showModal("✨ AI 拆分为多页连续分镜", el("div", { class: "col", style: { gap: "10px" } },
      el("p", { style: { margin: 0, fontSize: "13px" } }, `当前主题：「${seed.slice(0, 60)}${seed.length > 60 ? "…" : ""}」`),
      el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "将自动生成多条连续推进的不同场景并匹配图型，同时保留你已选的画风、比例与全部角色参考图。"),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "拆分页数"),
        pillsWrap,
        numIn
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "分镜方法论"),
        skillBtn
      )
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          closeModal();
          void splitSingleThemeIntoScenes(paramsNode, outNode, chosen, chosenSkillIds);
        },
      }, "✨ 开始拆分"),
    ]);
  }

  async function runItems(items, confirmed, outNode = null, batchConfirmed = false, metaOpts = null) {
    if (!items.length) return;
    const isTrialRun = Boolean(metaOpts?.isTrial && items.length === 1);
    const targetOut = outNode || primaryOutputNode();
    const effModel = state.modelRef || targetOut?.modelRef;
    const effRes = RESOLUTIONS.includes(targetOut?.resolution) ? targetOut.resolution : "1k";
    if (!confirmed && !batchConfirmed) {
      const uniqueItems = dedupeCanvasGenerateItems(items);
      const dupCount = items.length - uniqueItems.length;
      if (dupCount > 0 && (items.length >= 8 || dupCount >= 4)) {
        const upParams = (uniqueItems.length === 1 && targetOut && Number(targetOut.repeat || 1) > 1)
          ? findUpstreamParamsNodeForOutput(targetOut.id)
          : null;
        const targetSplitCnt = Math.min(24, Math.max(2, Number(targetOut?.repeat || items.length)));
        showModal(
          "检测到重复出图组合",
          el("div", { class: "col", style: { gap: "8px" } },
            el("p", { style: { margin: 0 } },
              upParams
                ? `当前只有 1 个主题，但「每题重复」设为 ${targetOut.repeat}（会画出 ${items.length} 张一样的图）。`
                : `本次预计生成 ${items.length} 张图片，但其中有 ${dupCount} 张与其它组合完全重复（去重后仅 ${uniqueItems.length} 张）。`
            ),
            el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
              upParams
                ? `如果你想要 ${targetSplitCnt} 张不同场景的连载套图，建议先点下方「✨ AI 拆为 ${targetSplitCnt} 页不同场景」，再运行生成。`
                : "常见原因是多组参数处于「逐个交叉搭配」模式，或出图节点的「每题重复」大于 1。建议先去重再生成。"
            )
          ),
          [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", { type: "button", class: "btn", onClick: () => { closeModal(); runItems(items, false, targetOut, true); } }, `仍生成全部 ${items.length} 张`),
            el("button", { type: "button", class: "btn" + (upParams ? "" : " btn-primary"), onClick: () => { closeModal(); runItems(uniqueItems, false, targetOut, true); } }, `去重后生成 ${uniqueItems.length} 张`),
            upParams
              ? el("button", {
                  type: "button",
                  class: "btn btn-primary",
                  onClick: () => {
                    closeModal();
                    void splitSingleThemeIntoScenes(upParams, targetOut, targetSplitCnt);
                  },
                }, `✨ AI 拆为 ${targetSplitCnt} 页不同场景（推荐）`)
              : null,
          ].filter(Boolean)
        );
        return;
      }
      if (items.length >= 16) {
        showModal(
          "大批量出图确认",
          el("p", { style: { margin: 0 } }, `本次预计批量生成 ${items.length} 张图片（${effRes.toUpperCase()}）。如果预期张数没这么多，请取消后将多参数卡切换为「按顺序一一配对」，或先试跑 1 张查看效果。`),
          [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", {
              type: "button",
              class: "btn",
              onClick: () => {
                closeModal();
                runItems([items[0]], false, targetOut, true, {
                  isTrial: true,
                  trialIndex: 0,
                  trialSig: canvasSingleItemSig(items[0]),
                });
              },
            }, "先试跑 1 张"),
            el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); runItems(items, false, targetOut, true); } }, `确认生成 ${items.length} 张`),
          ]
        );
        return;
      }
    }
    if (preflightGeneratePermissions({
      modelRef: effModel,
      items,
      styles: catalog.styles,
      layouts: catalog.layouts,
      actionLabel: "继续生成",
      onUnlocked: () => {
        renderWorkspace();
        runItems(items, confirmed, targetOut, true, metaOpts);
      },
    })) {
      return;
    }
    try {
      const copyNodes = state.graph.nodes.filter((n) => n.type === "copy");
      const curPromptSig = canvasItemsPromptSig(items);
      const runBaseName = (state.nameManual || (state.autoTitlePromptSig && curPromptSig === state.autoTitlePromptSig))
        ? state.name
        : "";
      const runTitle = deriveCanvasRunTitle(runBaseName, items, copyNodes, runBaseName ? state.assistantPrompt : "");
      if (runTitle && (!state.nameManual || isPlaceholderCanvasTitle(state.name))) {
        state.name = runTitle;
        state.nameManual = false;
        state.autoTitlePromptSig = curPromptSig;
        updateStatusAndSummaries();
      }
      const res = await api("POST", "/api/generate", {
        mode: "canvas",
        title: runTitle,
        groupId: state.docId || state.workspaceKey || "",
        groupTitle: state.name || runTitle || "画布工作流",
        outputRelDir: state.outputRelDir || "",
        modelRef: effModel,
        resolution: effRes,
        confirmed,
        items,
        ...(state.topicMeta ? { topicMeta: state.topicMeta } : {}),
      });
      if (res.needConfirm) {
        showModal("画布组合费用确认", el("p", null, `本次将${isTrialRun ? "试跑" : "批量生成"} ${res.count} 张图片（${effRes.toUpperCase()}），预计 ${money(res.totalCents)}。确认执行？`), [
          el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => { closeModal(); runItems(items, true, targetOut, true, metaOpts); } }, "确认生成"),
        ]);
        return;
      }
      const prevOutputRelDir = state.outputRelDir || "";
      if (res.outputRelDir) state.outputRelDir = res.outputRelDir;
      if (res.dir) state.outputDir = res.dir;
      if (state.docId && state.outputRelDir && state.outputRelDir !== prevOutputRelDir) {
        // Persist bound workflow folder silently so reopening this canvas keeps using the same folder (#263).
        void api("PUT", `/api/docs/canvas/${encodeURIComponent(state.docId)}`, {
          name: state.name || "未命名画布",
          data: {
            format: 2,
            nodes: state.graph.nodes,
            edges: state.graph.edges,
            view: state.view,
            panX: state.panX,
            panY: state.panY,
            scale: state.scale,
            outputRelDir: state.outputRelDir,
            ...(state.topicMeta ? { topicMeta: state.topicMeta } : {}),
            ...(state.assistantRecommendedStyles?.length ? { recommendedStyles: state.assistantRecommendedStyles } : {}),
          },
        }).catch(() => {});
      }
      const runObj = { ...res.run, images: res.images || [] };
      if (!(state.ownedRunIds instanceof Set)) state.ownedRunIds = new Set();
      state.ownedRunIds.add(runObj.id);
      upsertRun(runObj);
      state.activeRun = runObj;
      if (targetOut) {
        targetOut.runId = runObj.id;
        if (!(state.trialOutputRuns instanceof Map)) state.trialOutputRuns = new Map();
        if (isTrialRun) {
          state.trialOutputRuns.set(targetOut.id, {
            runId: runObj.id,
            itemIndex: Number.isInteger(metaOpts?.trialIndex) ? metaOpts.trialIndex : 0,
            itemSig: String(metaOpts?.trialSig || canvasSingleItemSig(items[0])),
          });
        } else {
          state.trialOutputRuns.delete(targetOut.id);
        }
      }
      renderWorkspace();
      void autoSaveExecutedCanvas({ reason: "generate_items" });
      toast(isTrialRun
        ? `已提交试跑 1 张（${effRes.toUpperCase()}），完成后可在节点内直接预览效果`
        : `已提交 ${items.length} 张组合生图（${effRes.toUpperCase()}），完成后可在节点或「作品」查看`);
    } catch (e) {
      if (maybeHandleGenerationPermissionError(e, {
        styles: catalog.styles,
        layouts: catalog.layouts,
        resolution: effRes,
        actionLabel: "继续生成",
        onRetry: () => {
          renderWorkspace();
          runItems(items, confirmed, targetOut, batchConfirmed, metaOpts);
        },
        onSwitchTo1k: () => {
          if (targetOut) targetOut.resolution = "1k";
          renderWorkspace();
          runItems(items, false, targetOut, batchConfirmed, metaOpts);
        },
      })) {
        return;
      }
      toast(e.message);
    }
  }

  function openTemplatesModal() {
    const body = el("div", { class: "col", style: { gap: "10px", maxHeight: "58vh", overflowY: "auto" } });
    const renderEntryCard = ({ tpl, isBuiltin }) => {
      const data = typeof tpl.data === "string" ? JSON.parse(tpl.data) : (tpl.data || tpl);
      const tplNodes = data.nodes || [];
      const hasRef = tplNodes.some((n) => n.type === "reference");
      const hasCharConsistency = tplNodes.some((n) => n.type === "novel_bible" || (n.type === "reference" && n.defaultRole === "角色长相"));
      const hasCopy = tplNodes.some((n) => n.type === "copy");
      const hasBatch = tplNodes.some((n) => n.type === "batch_runner");
      const hasNovel = tplNodes.some((n) => n.type === "novel_director");
      return el("div", { class: "card row", style: { justifyContent: "space-between", padding: "10px 12px", gap: "10px" } },
        el("div", { class: "col", style: { gap: "3px", minWidth: "0" } },
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            el("strong", null, tpl.name),
            hasNovel ? el("span", { class: "badge badge-accent" }, "📖 小说推文") : null,
            hasBatch ? el("span", { class: "badge badge-accent" }, "📕 批量矩阵") : null,
            hasCharConsistency ? el("span", { class: "badge badge-ok" }, "👤 人物一致性") : null,
            hasCopy ? el("span", { class: "badge badge-ok" }, "配图 + 文案") : null,
            hasRef && !hasCharConsistency ? el("span", { class: "badge badge-accent" }, "含参考图") : null
          ),
          el("span", { class: "muted", style: { fontSize: "12px" } }, data.desc || tpl.desc || `包含 ${(data.nodes || []).length} 个节点`)
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { flexShrink: "0" },
          onClick: () => {
            state.docId = "";
            resetCanvasRuntimeScope();
            state.outputRelDir = "";
            state.outputDir = "";
            state.executed = false;
            state.name = tpl.name;
            state.nameManual = false;
            state.autoTitlePromptSig = "";
            state.fallbackStyle = "";
            let graph = normalizeGraphData(data, catalog, recipes);
            if (isBuiltin) graph = randomizeTemplateStyles(graph, catalog);
            state.onboardingActive = false;
            state.materializing = false;
            state.graph = ensurePostNode(graph);
            if (state.activePanel === "assistant") state.activePanel = "";
            closeModal();
            recordEdit(true);
            setTimeout(fitView, 20);
            pulseAnchor();
          },
        }, "套用模板")
      );
    };

    const coreBuiltins = builtins.filter((t) => t.tier !== "advanced" && !ADVANCED_TEMPLATE_IDS.has(t.id));
    const advBuiltins = builtins.filter((t) => t.tier === "advanced" || ADVANCED_TEMPLATE_IDS.has(t.id));

    if (coreBuiltins.length) {
      body.appendChild(el("span", { class: "studio-row-label" }, "常用工作流"));
      coreBuiltins.forEach((tpl) => body.appendChild(renderEntryCard({ tpl, isBuiltin: true })));
    }
    if (advBuiltins.length) {
      const det = el("details", { class: "pc-tpl-adv-details" },
        el("summary", { class: "studio-row-label", style: { cursor: "pointer", userSelect: "none" } }, `进阶自定义模板 (${advBuiltins.length}) ▾`),
        el("div", { class: "col", style: { gap: "8px", marginTop: "6px" } }, ...advBuiltins.map((tpl) => renderEntryCard({ tpl, isBuiltin: true })))
      );
      body.appendChild(det);
    }
    if (userTpls.length) {
      body.appendChild(el("span", { class: "studio-row-label" }, "我的自定义模板"));
      userTpls.forEach((tpl) => body.appendChild(renderEntryCard({ tpl, isBuiltin: false })));
    }
    showModal("工作流模板库", body, [el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭")]);
  }

  // ==================== SSE Live Updates (Multi-Run & Embedded Output Cards) ====================
  const unsub = onEvent(async (msg) => {
    if (!root.isConnected) {
      if (autoSaveTimer) {
        clearTimeout(autoSaveTimer);
        autoSaveTimer = null;
      }
      document.removeEventListener("click", onDocClick);
      window.removeEventListener("keydown", onWinKeyDown);
      window.removeEventListener("keyup", onWinKeyUp);
      window.removeEventListener("blur", onWinBlur);
      unregCanvasSaveShortcut();
      unbindPaste();
      canvasArchitect.clearAnimTimers();
      xhsBatch.closeReviewStudio();
      novelPromo.disposeVideo();
      novelPromo.closeBibleStudio();
      unsub();
      return;
    }
    if (msg.type === "xhs_batch") {
      xhsBatch.handleBatchSSE(msg.data);
      syncRunAllButton();
      return;
    }
    if (msg.type === "novel_autopilot_event") {
      novelPromo.handleAutopilotSSE(msg.data);
      return;
    }
    if (msg.type === "image" || msg.type === "job" || msg.type === "run") {
      novelPromo.handleJobSSE(msg);
    }
    const rid = msg.data?.runId || msg.data?.id;
    const isTracked = rid && (
      state.runsById.has(rid)
      || state.activeRun?.id === rid
      || state.graph.nodes.some((n) => n.type === "output" && n.runId === rid)
    );
    if ((msg.type === "image" || msg.type === "job" || msg.type === "run") && isTracked) {
      try {
        const detail = await api("GET", `/api/works/${encodeURIComponent(rid)}`);
        if (detail?.run) {
          upsertRun(detail.run);
          if (stage1PendingGuideNodeIds.size > 0) {
            const imgs = Array.isArray(detail.run.images) ? detail.run.images : [];
            const hasDone = imgs.some((im) => im.status === "done");
            const hasActive = imgs.some((im) => im.status === "queued" || im.status === "running");
            if (hasDone && !hasActive) {
              const matched = state.graph.nodes.filter((n) => n.type === "output" && n.runId === detail.run.id && stage1PendingGuideNodeIds.has(n.id));
              if (matched.length) {
                matched.forEach((n) => stage1PendingGuideNodeIds.delete(n.id));
                toast("试样已完成！点击满意样图上的「✓ 设为定稿」，再点击启动批跑即可继续生成下游五件套");
              }
            }
          }
          renderWorkspace();
          schedulePostSync();
        }
      } catch {}
    }
  });

  let ecomHandoff = null;
  try {
    const rawHandoff = sessionStorage.getItem("handraw:ecom-remix-handoff");
    if (rawHandoff) {
      sessionStorage.removeItem("handraw:ecom-remix-handoff");
      const parsed = JSON.parse(rawHandoff);
      if (parsed && typeof parsed === "object" && parsed.version === 1 && parsed.presetId === "ecommerce_batch") {
        ecomHandoff = parsed;
      }
    }
  } catch {
    ecomHandoff = null;
  }

  if (params?.fromTranscript && params.fromTranscript.script) {
    const tr = params.fromTranscript;
    state.name = (tr.title || "口播图文复刻").slice(0, 32);
    state.nameManual = false;
    state.onboardingActive = true;
    renderWorkspace();
    canvasArchitect.attachTranscript(tr);
    toast("✓ 口播稿已作为附件加入输入框，输入你的创作要求即可开始");
  } else if (params?.createAssetForKit && params.createAssetForKit.kitId) {
    const req = params.createAssetForKit;
    const roleMap = { character: "角色长相", prop: "服装道具", scene: "场景氛围" };
    const nid = uid("ref");
    state.docId = "";
    state.name = `构建资产 · ${req.name || "新定妆"}`;
    state.nameManual = false;
    state.onboardingActive = false;
    state.graph = {
      nodes: [{
        id: nid,
        type: "reference",
        title: req.name ? `${req.name} 定妆` : (req.kind === "prop" ? "道具定妆" : (req.kind === "scene" ? "场景空镜" : "角色定妆")),
        x: 120,
        y: 90,
        sourceMode: "generate",
        portraitView: req.kind === "prop" ? "headshot" : "three_view",
        portraitCount: 2,
        defaultRole: roleMap[req.kind] || "角色长相",
        defaultNote: String(req.description || "").trim(),
        style: String(req.styleId || "").trim(),
        targetAssetKitId: String(req.kitId).trim(),
        refs: [],
        candidates: [],
      }],
      edges: [],
    };
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    if (typeof focusNodeInViewport === "function") setTimeout(() => focusNodeInViewport(nid), 60);
    toast("✓ 已打开定妆画布；生成并锁图后点击「⭐ 存入资产库」即可存回该库");
  } else if (params?.fromNovelStudio && params.fromNovelStudio.projectDir) {
    const req = params.fromNovelStudio;
    if (req.canvasId) {
      if (!await openCanvasDocById(req.canvasId)) throw new Error("无法打开原画布，请重试。未创建重复画布。");
      const before = JSON.stringify(state.graph);
      connectChapterMovie(state.graph, req);
      if (JSON.stringify(state.graph) !== before) {
        recordEdit(true);
        await saveCanvas({ silent: true, auto: true });
        setTimeout(fitView, 60);
      }
      return;
    }
    const q = new URLSearchParams({ dir: req.projectDir });
    if (req.adaptation) q.set("adaptation", req.adaptation);
    if (req.chapterKey) q.set("key", req.chapterKey);
    if (req.adaptationPath) q.set("adaptationPath", req.adaptationPath);
    const useAdapt = req.useAdaptation !== false;
    const [chRes, kitRes] = req.prepared ? [null, null] : await Promise.all([
      api("GET", "/api/novel-studio/chapter/read?" + q),
      req.assetKitId ? api("GET", "/api/asset-kits/" + encodeURIComponent(req.assetKitId)) : null,
    ]);
    const textBody = req.prepared?.text || (useAdapt ? chRes?.adaptationText : chRes?.original);
    if (!textBody?.trim()) throw new Error("文稿为空，请返回有声漫完成文稿");
    const kit = req.prepared || kitRes?.kit;
    const prepared = req.prepared || (useAdapt && kit ? await prepareComicAssets(chRes, kit) : null);
    if (useAdapt && (chRes?.readerLookError || !prepared || prepared.missing.length ||
        !(prepared.characters.length || prepared.scenes.length || prepared.props.length))) {
      throw new Error("请返回有声漫检查造型关联并补齐角色/道具图片：" + (prepared?.missing || []).join("、"));
    }
    const styleCode = chapterStyle(req.defaultStyleId, kit, prepared?.characters);
    const bookLabel = req.bookTitle || "未命名小说";
    const chLabel = req.chapterTitle || (useAdapt ? chRes?.adaptationTitle : chRes?.title) || "章节";
    const adaptationFormat = useAdapt ? (chRes?.adaptationFormat || req.adaptationFormat || "") : "";
    const srcNode = {
      id: "novel_src1",
      type: "novel_source",
      title: "1. 剧本文稿与分集",
      x: 36,
      y: 52,
      novelTitle: bookLabel,
      sliceLabel: chLabel,
      chapterSeq: Number(req.seq) || 1,
      novelText: String(textBody).trim(),
      adaptationFormat,
      previousContext: String(req.prevHandoffSummary || "").trim(),
      narrativePov: String(req.narrativePov || chRes?.recipeNarrativePov || kit?.narrativePov || "third_limited"),
      adaptStyle: "faithful_cliffhanger",
      defaultImageCount: 7,
      novelStudioRef: {
        projectDir: req.projectDir,
        bookTitle: bookLabel,
        adaptation: req.adaptation || chRes?.adaptation || "漫剧主线版",
        adaptationPath: useAdapt ? (chRes?.adaptationPath || req.adaptationPath || "") : "",
        adaptationFormat,
        chapterKey: req.chapterKey || chRes?.key || "",
        chapterTitle: chLabel,
        useAdaptation: useAdapt,
      },
    };
    if (prepared) {
      const ep = comicEpisode(srcNode.novelText, chLabel, adaptationFormat);
      Object.assign(srcNode, {
        title: "1. 改写稿与页数", sourceMode: "script", splitMode: "single", imageCountMode: "custom",
        defaultImageCount: ep.imageCount, episodes: [ep], allowNoCharacters: !prepared.characters.length,
        lastAnalyzedTextSig: computeNovelTextSig(srcNode.novelText),
      });
    }
    // Only seed a new canvas. Reopening a saved board keeps its chosen page count.
    const comicPages = useAdapt && (chRes?.comicPages || req.comicPages);
    if (comicPages) {
      srcNode.defaultImageCount = comicPages;
      if (srcNode.episodes?.length === 1) srcNode.episodes[0].imageCount = comicPages;
    }
    const chapterKey = srcNode.novelStudioRef.chapterKey;
    const included = a => includedInChapter(a, chapterKey);
    const chapterCharacters = prepared ? cloneData(prepared.characters) : cloneData(kit?.characters || []).filter(included);
    if (!prepared) for (const ch of chapterCharacters) {
      const look = chapterLook(ch, [chapterKey]);
      if (look !== ch) {
        ch.activeLookId = look.id;
        ch.appearance = look.appearance;
        ch.refSpecs = look.refSpecs || [];
      }
    }
    const bibleNode = {
      id: "novel_bible1",
      type: "novel_bible",
      title: prepared ? "2. 本章图片与造型" : "2. 资产定妆与设定",
      assetMode: prepared ? "snapshot" : "editable",
      ...chapterNarrator(kit),
      x: 436,
      y: 52,
      novelTitle: bookLabel,
      style: styleCode,
      narrativePov: srcNode.narrativePov,
      assetKitId: kit?.id || req.assetKitId || "",
      presetId: kit?.id || "",
      eraSpec: kit?.eraSpec || "",
      worldSummary: kit?.summary || "",
      characters: chapterCharacters,
      shotLookNotes: prepared?.shotLookNotes || [],
      chapterScopedTextSig: srcNode.lastAnalyzedTextSig || "",
      props: prepared ? cloneData(prepared.props) : cloneData(kit?.props || []).filter(included),
      scenes: prepared ? cloneData(prepared.scenes) : cloneData(kit?.scenes || []).filter(included),
    };
    const dirNode = {
      id: "novel_dir1",
      type: "novel_director",
      title: "3. 漫画导演台",
      x: 836,
      y: 52,
      formatStrategy: prepared ? "comic_storyboard" : "hybrid_promo",
      styleStrategy: "single",
      style1: styleCode,
      layout: "SB-002",
      comicNarration: true,
      comicBubble: true,
      comicGraphicText: true,
      ratio: "3:4",
      gateMode: "plan_first",
    };
    state.docId = "";
    const edition = req.expectedCanvasId ? " · " + new Date().toLocaleString("zh-CN", {
      month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false,
    }) : "";
    state.name = `${bookLabel} · ${chLabel}${edition}`;
    state.nameManual = true;
    state.onboardingActive = false;
    state.graph = {
      nodes: [srcNode, bibleNode, dirNode],
      edges: [
        { id: "e_np1", from: "novel_src1", to: "novel_bible1" },
        { id: "e_np2", from: "novel_src1", to: "novel_dir1" },
        { id: "e_np3", from: "novel_bible1", to: "novel_dir1" },
      ],
    };
    if (prepared) connectChapterMovie(state.graph, req, true);
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    setTimeout(fitView, 60);
    await saveCanvas({ silent: true, auto: true });
    if (!state.docId) {
      state.dirty = true;
      toast("画布保存失败，请手动保存后再继续", { type: "error" });
      return;
    }
    try {
      const linked = await api("POST", "/api/novel-studio/chapter/sync-status", {
        dir: req.projectDir,
        adaptation: srcNode.novelStudioRef.adaptation,
        adaptationPath: srcNode.novelStudioRef.adaptationPath,
        chapterKey: srcNode.novelStudioRef.chapterKey,
        canvasId: state.docId,
        expectedCanvasId: req.expectedCanvasId,
        doneImages: 0,
        status: "planned",
      });
      if (linked?.ok === false) throw new Error(linked.reason || "无法写入章节状态");
    } catch (err) {
      toast("画布已保存，但未关联到本章，请从画布列表打开：" + err.message, { type: "warn" });
      return;
    }
    toast(`✓ 已载入「${chLabel}」（${useAdapt ? "改写稿" : "原作"}）到漫画画布`);
  } else if (params?.fromTopicEditor && params.fromTopicEditor.title) {
    const req = params.fromTopicEditor;
    const isComic = Boolean(req.isComic);
    const titleStr = String(req.title || "精选选题").trim();
    const subtitleStr = String(req.subtitle || "").trim();
    const summaryStr = String(req.summary || "").trim();
    const styleCode = String(req.style || "").trim() || randomFreeStyleCode(catalog?.styles);
    const ratioStr = String(req.ratio || "").trim() || "3:4";
    const sanitizeLayout = (raw) => {
      const l = String(raw || "").trim();
      // Invariant: comics/story series start directly on Scene 1 with story layouts (not SC-001 or IG-*).
      if (isComic && (!l || /^SC-001$/i.test(l) || /^IG-/i.test(l))) return "SB-002";
      return l;
    };
    const defaultLayout = sanitizeLayout(req.layout);

    const rawPages = Array.isArray(req.pages) && req.pages.length
      ? req.pages
      : [{
          title: titleStr,
          subject: summaryStr || titleStr,
          displayCopy: isComic ? "" : [titleStr, subtitleStr].filter(Boolean).join("\n"),
          layout: defaultLayout,
          ratio: ratioStr,
        }];

    const prompts = [];
    const texts = [];
    const layouts = [];
    rawPages.slice(0, 12).forEach((p, idx) => {
      const pTitle = String(p?.title || "").trim();
      const pSubj = String(p?.subject || "").trim();
      let combined = pSubj || pTitle || summaryStr || titleStr;
      if (pTitle && pSubj && !pSubj.includes(pTitle) && idx > 0) {
        combined = `${pTitle}：${pSubj}`;
      }
      prompts.push(combined);
      const copy = (idx === 0 && isComic) ? "" : String(p?.displayCopy || "").trim();
      texts.push(copy);
      layouts.push(sanitizeLayout(p?.layout || defaultLayout));
    });

    const hasAnyText = texts.some((t) => Boolean(t));
    const distinctLayouts = Array.from(new Set(layouts));
    const usePerPageLayout = distinctLayouts.length > 1;
    const useZip = prompts.length > 1 && (hasAnyText || usePerPageLayout);

    const fields = {
      prompt: prompts,
      style1: [styleCode],
      layout: usePerPageLayout ? layouts : [distinctLayouts[0] || defaultLayout || ""],
      ratio: [ratioStr],
    };
    const fieldOrder = ["prompt", "style1", "layout", "ratio"];
    if (hasAnyText) {
      fields.text = texts;
      fieldOrder.splice(1, 0, "text");
    }

    const pkCoverPath = String(req.pkCoverPath || "").trim();
    const nodes = [];
    const edges = [];

    if (pkCoverPath) {
      nodes.push({
        id: "ref_topic_cover",
        type: "reference",
        title: "封面试水参考图",
        refMode: "bundle",
        sourceMode: "upload",
        defaultRole: "画风质感",
        defaultNote: "保持封面试水图的画风、色调与视觉氛围一致",
        refs: [{
          path: pkCoverPath,
          label: `${titleStr.slice(0, 18)} · 封面试水`,
          role: "画风质感",
          note: "保持封面试水图的画风、色调与视觉氛围一致",
          source: "work",
        }],
        x: 36,
        y: 36,
      });
    }

    const paramsX = pkCoverPath ? 420 : 36;
    const outputX = pkCoverPath ? 880 : 500;
    nodes.push({
      id: "params_topic",
      type: "parameters",
      title: `选题分镜参数 · ${prompts.length} 页`,
      mode: useZip ? "zip" : "cartesian",
      x: paramsX,
      y: 36,
      fieldOrder,
      fields,
    });
    nodes.push({
      id: "out_topic",
      type: "output",
      mode: "cartesian",
      repeat: 1,
      resolution: "1k",
      x: outputX,
      y: 120,
    });

    if (pkCoverPath) {
      edges.push({ id: "e_topic_ref", from: "ref_topic_cover", to: "out_topic" });
    }
    edges.push({ id: "e_topic_out", from: "params_topic", to: "out_topic" });

    state.docId = "";
    state.workspaceKey = uid("wf");
    state.name = titleStr.slice(0, 32);
    state.nameManual = true;
    state.onboardingActive = false;
    state.activePanel = "";
    state.topicMeta = (req.topicMeta && typeof req.topicMeta === "object") ? { ...req.topicMeta } : null;
    state.graph = normalizeGraphData({ format: 2, nodes, edges }, catalog, recipes);
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    setTimeout(fitView, 60);
    await saveCanvas({ silent: true, auto: true });
    toast(`✓ 已将「${titleStr.slice(0, 18)}」载入画布（共 ${prompts.length} 页${pkCoverPath ? " · 已挂载封面试水参考图" : ""}），点击「🚀 批量出图」即可开画`);
  } else if (ecomHandoff) {
    const rawTitle = String(ecomHandoff.title || "").trim() || "电商商品";
    const shortTitle = rawTitle.slice(0, 18);
    const plat = String(ecomHandoff.platform || "").toLowerCase();
    const ratio = plat === "amazon" ? "1:1" : "3:4";
    const bullets = Array.isArray(ecomHandoff.bullets)
      ? ecomHandoff.bullets.map((b) => String(b || "").trim()).filter(Boolean)
      : [];
    const pageCount = bullets.length >= 7 ? 8 : 6;
    const topicSeed = [
      rawTitle,
      bullets.slice(0, 3).join("；"),
    ].filter(Boolean).join(" · ").slice(0, 180);
    const proposal = buildPresetProposal(
      "ecommerce_batch",
      { topic: topicSeed, ratio, pageCount, ecomSeed: ecomHandoff },
      { catalog, builtins }
    );
    state.docId = "";
    state.workspaceKey = uid("wf");
    state.name = `${rawTitle.slice(0, 26)} · 电商套图`;
    state.nameManual = true;
    state.onboardingActive = false;
    state.activePanel = "";
    state.graph = normalizeGraphData({ format: 2, nodes: proposal.nodes, edges: proposal.edges }, catalog, recipes);
    state.lastSnapshot = JSON.stringify({ name: state.name, graph: state.graph });
    renderWorkspace();
    setTimeout(fitView, 60);
    await saveCanvas({ silent: true, auto: true });
    toast(`已带入「${shortTitle}」商品信息与参考图，可直接规划电商套图`);
  } else if (params?.openPreset) {
    canvasArchitect.openOnboardingDialog({ fresh: true, openPreset: String(params.openPreset).trim() });
  } else if (params?.fromArticlePreset) {
    canvasArchitect.openOnboardingDialog({ fresh: true, fromArticlePreset: params.fromArticlePreset });
  } else if (params?.openAssetKitId) {
    canvasArchitect.openOnboardingDialog({ fresh: true, assetKitId: params.openAssetKitId });
  } else {
    renderWorkspace();
    if (state.onboardingActive) canvasArchitect.paint({ focusInput: true });
  }
  // Expose read-only live canvas snapshot for the Help Center's offscreen
  // real-screenshot capture iframe, plus a capture-only preparation hook so
  // canvas help screenshots always show real workflow nodes / batch sheet
  // instead of the empty onboarding screen (#857).
  const isHelpCaptureMode = new URLSearchParams(location.search).get("helpCapture") === "1";
  if (!isHelpCaptureMode) {
    window.__handrawActiveCanvasSnapshot = () => {
      if (!state || state.onboardingActive || !(state.graph?.nodes?.length > 0)) return null;
      try {
        return { name: state.name || "当前画布", graph: JSON.parse(JSON.stringify(state.graph)) };
      } catch {
        return null;
      }
    };
  } else {
    window.__handrawCanvasHelpPrep = async (step = {}) => {
      try { closeModal(); } catch {}
      const tid = String(step?.targetId || "");
      const ttxt = String(step?.targetText || "");
      const title = String(step?.title || "");
      const surface = String(step?.surface || "");
      const clickBefore = Array.isArray(step?.clickBefore) ? step.clickBefore.map(String) : [];
      const hay = `${tid} ${ttxt} ${title} ${clickBefore.join(" ")}`;

      const wantsNovel =
        /漫剧|小说|有声漫|novel_video|novel_director|分镜审稿/.test(hay);
      const wantsSheetModal =
        tid === "canvas.sheet.ai_filename" ||
        clickBefore.includes("canvas.params.sheet") ||
        (surface === "modal" && /数据表|文件名|取名|审图墙/.test(hay)) ||
        /AI 取名|AI 取文件名|审图墙/.test(hay);
      const wantsPreviewDrawer =
        surface === "drawer" && /预览清单/.test(hay);

      const ensureStandardWorkflow = () => {
        // Prefer mirroring the user's real currently open canvas from parent window
        let parentSnap = null;
        try {
          if (window.parent && window.parent !== window && typeof window.parent.__handrawActiveCanvasSnapshot === "function") {
            parentSnap = window.parent.__handrawActiveCanvasSnapshot();
          }
        } catch {}
        const parentHasParams = Boolean(parentSnap?.graph?.nodes?.some((n) => n.type === "parameters"));
        if (parentHasParams && (state.onboardingActive || !state.graph?.nodes?.some((n) => n.type === "parameters"))) {
          state.docId = "";
          state.name = parentSnap.name || "当前画布";
          state.onboardingActive = false;
          state.activePanel = "";
          state.graph = normalizeGraphData(parentSnap.graph, catalog, recipes);
          renderWorkspace();
          fitView();
          return;
        }
        if (state.onboardingActive || !state.graph?.nodes?.some((n) => n.type === "parameters")) {
          const g = blankGraph(catalog);
          const pNode = g.nodes.find((n) => n.type === "parameters");
          if (pNode?.fields) {
            pNode.fields.prompt = ["温暖手绘风咖啡馆清晨桌景", "雨夜巷口提灯少年背影"];
          }
          state.docId = "";
          state.name = "批量出图画布";
          state.onboardingActive = false;
          state.activePanel = "";
          state.graph = normalizeGraphData(g, catalog, recipes);
          renderWorkspace();
          fitView();
        }
      };

      if (wantsNovel) {
        const hasNovel = (state.graph?.nodes || []).some((n) =>
          ["novel_book", "novel_source", "novel_bible", "novel_director", "novel_video"].includes(n.type)
        );
        if (state.onboardingActive || !hasNovel) {
          applyNovelPromoTemplate();
          // Ensure a novel_video node is visible in the pipeline if template omitted it
          if (!(state.graph?.nodes || []).some((n) => n.type === "novel_video")) {
            const dir = (state.graph?.nodes || []).find((n) => n.type === "novel_director");
            if (dir) {
              const vNode = normalizeNovelPromoNode({
                id: "novel_video_help",
                type: "novel_video",
                title: "漫剧视频合成",
                x: (dir.x || 820) + 420,
                y: dir.y || 52,
              }, catalog);
              state.graph.nodes.push(vNode);
              state.graph.edges.push({ id: "e_help_nv", from: dir.id, to: vNode.id });
            }
          }
          renderWorkspace();
          fitView();
        }
        return;
      }

      ensureStandardWorkflow();

      if (wantsSheetModal) {
        const pNode = (state.graph?.nodes || []).find((n) => n.type === "parameters");
        if (pNode) {
          openBatchSheetForParamsNode(pNode);
        }
        return;
      }

      if (wantsPreviewDrawer) {
        const outNode = (state.graph?.nodes || []).find((n) => n.type === "output");
        if (outNode) {
          state.outputNodeId = outNode.id;
          state.activePanel = "preview";
          renderDrawer();
        }
        return;
      }

      state.activePanel = "";
      renderWorkspace();
      fitView();
    };
  }

  if (state.docId) hydrateLoadedCanvasRuntime();

  if (coreWarm) {
    const isCanvasAlive = () => host.isConnected && root.isConnected;
    const mergeMeta = (targetList, incoming) => {
      if (!Array.isArray(targetList) || !Array.isArray(incoming)) return;
      const byId = new Map(incoming.map((x) => [String(resourceId(x)).toUpperCase(), x]));
      for (const item of targetList) {
        const hit = byId.get(String(resourceId(item)).toUpperCase());
        if (!hit) continue;
        item.unlocked = Boolean(hit.unlocked || hit.isMine);
        item.isMine = Boolean(hit.isMine);
      }
    };
    api("GET", "/api/docs/canvas").then((fresh) => {
      if (!isCanvasAlive() || !Array.isArray(fresh?.items)) return;
      docs = fresh.items;
      syncRecentBtnLabel();
      if (recentWrap.classList.contains("is-open")) renderRecentMenu();
    }).catch(() => {});
    api("GET", "/api/canvas/projects").then((fresh) => {
      if (!isCanvasAlive() || !fresh) return;
      if (fresh.fallbackFrom && !projRes?.fallbackFrom) {
        toast("原项目目录已不存在，已自动切换回默认项目");
      }
      applyProjectsPayload(fresh);
      syncRecentBtnLabel();
      if (recentWrap.classList.contains("is-open")) renderRecentMenu();
    }).catch(() => {});
    api("GET", "/api/docs/template").then((fresh) => {
      if (!isCanvasAlive() || !fresh) return;
      if (Array.isArray(fresh.builtin)) builtins.splice(0, builtins.length, ...fresh.builtin);
      if (Array.isArray(fresh.items)) userTpls.splice(0, userTpls.length, ...fresh.items);
    }).catch(() => {});
    api("GET", "/api/mine/recipes").then((fresh) => {
      if (!isCanvasAlive() || !Array.isArray(fresh?.items)) return;
      recipes.splice(0, recipes.length, ...fresh.items);
    }).catch(() => {});
    api("GET", "/api/models").then((fresh) => {
      if (!isCanvasAlive() || !fresh) return;
      Object.assign(modRes, fresh);
      syncBottomDockModels();
    }).catch(() => {});
    api("GET", "/api/resources/styles").then((fresh) => {
      if (isCanvasAlive()) mergeMeta(catalog.styles, fresh?.items);
    }).catch(() => {});
    api("GET", "/api/resources/layouts").then((fresh) => {
      if (isCanvasAlive()) mergeMeta(catalog.layouts, fresh?.items);
    }).catch(() => {});
    api("GET", "/api/resources/colors").then((fresh) => {
      if (isCanvasAlive()) mergeMeta(catalog.colors, fresh?.items);
    }).catch(() => {});
    api("GET", "/api/resources/tones").then((fresh) => {
      if (isCanvasAlive()) mergeMeta(catalog.tones, fresh?.items);
    }).catch(() => {});
    api("GET", "/api/works?mode=canvas&limit=12").then((fresh) => {
      if (!isCanvasAlive() || !Array.isArray(fresh?.items)) return;
      let addedOwned = false;
      for (const r of fresh.items) {
        if (!r?.id) continue;
        const existed = state.runsById.has(r.id);
        state.runsById.set(r.id, r);
        if (!existed && isRunOwnedByCurrentCanvas(r)) addedOwned = true;
      }
      if (addedOwned) syncScopedCanvasRuns();
    }).catch(() => {});
  }
}
