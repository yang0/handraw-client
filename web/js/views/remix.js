import {
  SAVE_SHORTCUT_HINT,
  api,
  bindLocalImgFallback,
  clear,
  copyText,
  el,
  getCachedApi,
  inkFeedback,
  isAuthCanceledError,
  isLoggedIn,
  localImg,
  openAuthPromptModal,
  openURL,
  pulseAnchor,
  registerSaveShortcut,
  toast,
  viralVideoSrc,
} from "../api.js";
import { createHandrawLoaderOverlay } from "../handraw-loader.js";
import { preflightGeneratePermissions, unlockSingleAssetWithGuide } from "../economy.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { bindPageImagePaste, importTempReferenceFile } from "./ref-picker.js";
import {
  compileNoRefRecreationPrompt,
  formatTopologyBadgeText,
  normalizeVisualTopology,
  renderModularExtractionPanel,
  renderVisionGroundingStrip,
} from "./remix-extract-panels.js";
import { ensureYouTubeLocalVideo } from "../yt-ejs-solver.js";
import {
  openResourceDialog,
  randomFreeStyleCode,
  resourceDisplayCode,
  resourceId,
  resourceName,
  resourceThumbUrl,
} from "./studio-controls.js";

const PRIMARY_REMIX_INTENTS = [
  { id: "note", icon: "📝", label: "复刻图文", short: "套图 / 单图 + 文案", seal: "复", btn: "✨ 读图并生成图文方案", placeholder: "" },
  { id: "style", icon: "🎨", label: "提取画风", short: "提炼笔触 / 配色 / 质感", seal: "风", btn: "🎨 提炼自建画风配方", placeholder: "可选：如「去掉暗角，色调更温暖柔和，适合儿童绘本」…" },
  { id: "layout", icon: "📐", label: "提取构图", short: "抽象版式骨架 / 图型", seal: "构", btn: "📐 拆解构图与图型配方", placeholder: "可选：如「抽象成通用小红书对比干货卡，留足顶部标题区」…" },
  { id: "asset", icon: "👤", label: "提取角色资产", short: "拆解人物 / 道具 / 场景", seal: "角", btn: "👤 提取独立角色与资产", placeholder: "可选：如「只提取穿红衣的女孩和桌上猫头鹰，保留服装细节」…" },
];
const CUSTOM_REMIX_INTENT = {
  id: "custom", icon: "✨", label: "自定义组合", short: "自由组合复刻维度", seal: "炼", btn: "✨ 按自定义要求拆解",
  placeholder: "说清你要学什么、改什么、想拿去做什么（配合上方复选维度更精准）…",
};
const ALL_REMIX_INTENTS = [...PRIMARY_REMIX_INTENTS, CUSTOM_REMIX_INTENT];

const FIDELITY_MODES = [
  {
    id: "prompt_recreate",
    icon: "🧬",
    label: "纯词复刻",
    sub: "不传原图 · 仅借版式骨架",
    refMode: "text_only",
    desc: "生图时不传原图，仅提炼原图的分格版式骨架、每格画面层次与文字排版；留空可复现同款版式，填新主题可借版式骨架替换新内容。",
    reqLabel: "替换主题或文案（留空=按版式骨架复现）",
    reqPlaceholder: "留空 = 不传原图、按原图版式骨架复现；填新主题 = 锁定原图分格版式与画风，仅换内容…",
  },
  {
    id: "style_swap",
    icon: "🎨",
    label: "仅换画风",
    sub: "保留构图内容 · 只换画风",
    refMode: "style_swap",
    desc: "保留原图的人物、物体、构图布局与图上文字，只把整张图重新画成你指定的目标画风。",
    reqLabel: "可选微调（留空 = 只换画风）",
    reqPlaceholder: "可选：如「把图上文字改成『慢慢来』」「衣服换成浅蓝色」，留空则只换画风…",
  },
  {
    id: "style_ref",
    icon: "🎨",
    label: "借风重做",
    sub: "带原图参考 · 借画风与角色",
    refMode: "style_ref",
    desc: "生图时携带原图参考画风、笔触与主角形象；可填写新主题重做，也可留空做同款变体。",
    reqLabel: "想画什么新主题 / 改写要求",
    reqPlaceholder: "留空 = 沿用原图题材与主角做同款变体；或填新主题，如「换成早起喝咖啡的治愈语录」…",
  },
  {
    id: "inspire",
    icon: "✨",
    label: "自由发挥",
    sub: "不传原图 · 仅借氛围灵感",
    refMode: "text_only",
    desc: "仅借鉴参考图的配色氛围与版式节奏，生图时不带原图，适合彻底换题自由原创。",
    reqLabel: "新主题与创意方向",
    reqPlaceholder: "建议写清你想画的新主题、受众或风格微调，如「借鉴这种留白节奏，画一套职场复盘干货卡」…",
  },
];

const MULTI_IMAGE_MODES = [
  { id: "shared_ref", label: "🎨 多图共同定调（默认）", hint: "综合全部参考图提取统一画风与角色，创作指定页数" },
  { id: "fuse", label: "🧩 多图要素拼融", hint: "把多张参考图的不同主体与版式元素融合进同一页" },
];

const CUSTOM_DIMENSIONS = [
  { id: "style", label: "🎨 画风笔触" },
  { id: "layout", label: "📐 构图版式" },
  { id: "asset", label: "👤 角色形象" },
  { id: "palette", label: "🌈 配色光影" },
  { id: "copy", label: "📝 图文与文案" },
];

const REMIX_PAGE_PRESETS = [1, 3, 4, 6, 9];
const REMIX_PAGE_MIN = 1;
const REMIX_PAGE_MAX = 20;
const REMIX_DRAFT_STORAGE_KEY = "handraw_remix_draft_v1";
const ECOM_HANDOFF_STORAGE_KEY = "handraw:ecom-remix-handoff";

function normalizeProductMeta(raw) {
  if (!raw || typeof raw !== "object") return null;
  const str = (v) => String(v ?? "").trim();
  const strArr = (arr, maxLen = 20) =>
    Array.isArray(arr)
      ? arr.map((x) => str(x)).filter(Boolean).slice(0, maxLen)
      : [];
  const platform = str(raw.platform).toLowerCase();
  const itemId = str(raw.itemId);
  const asin = str(raw.asin);
  const title = str(raw.title);
  const brand = str(raw.brand);
  const shopName = str(raw.shopName);
  const price = str(raw.price);
  const currency = str(raw.currency);
  const rating = str(raw.rating);
  const reviewCount = str(raw.reviewCount);
  const category = str(raw.category);
  const bullets = strArr(raw.bullets, 12);
  const specs = strArr(raw.specs, 30);
  const variants = strArr(raw.variants, 30);
  const mainImages = strArr(raw.mainImages, 36);
  const skuImages = strArr(raw.skuImages, 36);
  const detailImages = strArr(raw.detailImages, 36);
  const mainCount = Number.isFinite(Number(raw.mainCount)) && Number(raw.mainCount) > 0
    ? Math.floor(Number(raw.mainCount))
    : mainImages.length;
  const skuCount = Number.isFinite(Number(raw.skuCount)) && Number(raw.skuCount) > 0
    ? Math.floor(Number(raw.skuCount))
    : skuImages.length;
  const detailCount = Number.isFinite(Number(raw.detailCount)) && Number(raw.detailCount) > 0
    ? Math.floor(Number(raw.detailCount))
    : detailImages.length;
  const hasAny = Boolean(
    platform || itemId || asin || title || brand || shopName || price ||
    bullets.length || specs.length || variants.length || mainImages.length ||
    skuImages.length || detailImages.length || mainCount || skuCount || detailCount
  );
  if (!hasAny) return null;
  return {
    platform,
    itemId,
    asin,
    title,
    brand,
    shopName,
    price,
    currency,
    rating,
    reviewCount,
    category,
    bullets,
    specs,
    variants,
    mainImages,
    skuImages,
    detailImages,
    mainCount,
    skuCount,
    detailCount,
  };
}

function formatEcomPrice(price, currency) {
  const p = String(price || "").trim();
  const c = String(currency || "").trim();
  if (!p) return "";
  if (!c) return p;
  if (p.toLowerCase().startsWith(c.toLowerCase()) || /^[$¥￥€£₹₩]/.test(p) || /^(USD|CNY|JPY|EUR|GBP|CAD|AUD|HKD)\b/i.test(p)) {
    return p;
  }
  return `${c}${p}`;
}

function ecomPlatformLabel(platform) {
  const p = String(platform || "").toLowerCase();
  if (p === "amazon") return { key: "amazon", label: "Amazon" };
  if (p === "tmall") return { key: "tmall", label: "天猫" };
  if (p === "taobao") return { key: "taobao", label: "淘宝" };
  return { key: "ecom", label: "电商" };
}

function calcTaobaoTitleUnits(text) {
  let units = 0;
  for (const ch of String(text || "")) {
    units += ch.charCodeAt(0) > 127 ? 2 : 1;
  }
  return units;
}

function getEcomComplianceHints(pm, fallbackTitle = "") {
  if (!pm) return [];
  const p = String(pm.platform || "").toLowerCase();
  const title = String(pm.title || fallbackTitle || "").trim();
  const hints = [];
  if (p === "amazon") {
    if (title) {
      const len = Array.from(title).length;
      hints.push({
        warn: len > 200,
        text: len > 200
          ? `⚠ 标题 ${len}/200 字符（超出 Amazon 建议上限）`
          : `✓ 标题 ${len}/200 字符`,
      });
    }
    if (Array.isArray(pm.bullets) && pm.bullets.length) {
      const overCount = pm.bullets.filter((b) => Array.from(String(b || "")).length > 250).length;
      hints.push({
        warn: overCount > 0,
        text: overCount > 0
          ? `⚠ ${overCount} 条五点超出 250 字符`
          : `✓ 五点均 ≤250 字符`,
      });
    }
  } else if (p === "taobao" || p === "tmall") {
    if (title) {
      const units = calcTaobaoTitleUnits(title);
      const han = Math.ceil(units / 2);
      hints.push({
        warn: units > 60,
        text: units > 60
          ? `⚠ 标题 ${units}/60 字符（约 ${han}/30 汉字，建议精简）`
          : `✓ 标题 ${units}/60 字符（约 ${han}/30 汉字）`,
      });
    }
  }
  return hints;
}

function isAvifFile(file) {
  if (!file) return false;
  const t = String(file.type || "").toLowerCase();
  if (t === "image/avif") return true;
  return /\.avif$/i.test(String(file.name || ""));
}

async function convertAvifFileToJpeg(file) {
  const baseName = String(file?.name || "image").replace(/\.avif$/i, "") || "image";
  let source = null;
  let w = 0;
  let h = 0;
  let objUrl = "";
  try {
    if (typeof createImageBitmap === "function") {
      try {
        const bmp = await createImageBitmap(file);
        source = bmp;
        w = bmp.width;
        h = bmp.height;
      } catch {
        source = null;
      }
    }
    if (!source) {
      objUrl = URL.createObjectURL(file);
      const img = await new Promise((resolve, reject) => {
        const elImg = new Image();
        elImg.onload = () => resolve(elImg);
        elImg.onerror = () => reject(new Error("AVIF decode failed"));
        elImg.src = objUrl;
      });
      source = img;
      w = img.naturalWidth || img.width;
      h = img.naturalHeight || img.height;
    }
    if (!(w > 0 && h > 0)) throw new Error("AVIF empty dimensions");
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx2d = canvas.getContext("2d");
    if (!ctx2d) throw new Error("Canvas context unavailable");
    ctx2d.fillStyle = "#ffffff";
    ctx2d.fillRect(0, 0, w, h);
    ctx2d.drawImage(source, 0, 0, w, h);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.92));
    canvas.width = 0;
    canvas.height = 0;
    if (!blob) throw new Error("AVIF JPEG encode failed");
    return new File([blob], `${baseName}.jpg`, { type: "image/jpeg" });
  } finally {
    if (source && typeof source.close === "function") {
      try { source.close(); } catch {}
    }
    if (objUrl) {
      try { URL.revokeObjectURL(objUrl); } catch {}
    }
  }
}

function clampRemixPageCount(val, fallback = 1) {
  const n = Math.round(Number(val));
  if (!Number.isFinite(n) || n <= 0) return fallback;
  return Math.max(REMIX_PAGE_MIN, Math.min(REMIX_PAGE_MAX, n));
}

function createRemixPageCountControl({ label = "生成页数", value = 1, onChange = () => {} } = {}) {
  let current = clampRemixPageCount(value);
  const pillsWrap = el("div", { class: "rm-page-count-pills", role: "group", "aria-label": label });
  const pillBtns = new Map();

  const numIn = el("input", {
    type: "number",
    class: "rm-page-count-num",
    min: String(REMIX_PAGE_MIN),
    max: String(REMIX_PAGE_MAX),
    step: "1",
    value: String(current),
    "aria-label": `${label}（1 到 20 页）`,
  });
  const decBtn = el("button", { type: "button", class: "rm-page-count-step", "aria-label": "减少 1 页", title: "减少 1 页" }, "−");
  const incBtn = el("button", { type: "button", class: "rm-page-count-step", "aria-label": "增加 1 页", title: "增加 1 页" }, "+");
  const stepper = el("div", { class: "rm-page-count-stepper" },
    decBtn,
    numIn,
    incBtn,
    el("span", { class: "rm-page-count-unit" }, "页")
  );

  function sync(nextVal, { preserveText = false } = {}) {
    current = clampRemixPageCount(nextVal, current);
    const isPreset = REMIX_PAGE_PRESETS.includes(current);
    pillBtns.forEach((btn, v) => {
      const active = v === current;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-pressed", String(active));
    });
    stepper.classList.toggle("is-active", !isPreset);
    if (!preserveText || document.activeElement !== numIn) {
      numIn.value = String(current);
    }
    decBtn.disabled = current <= REMIX_PAGE_MIN;
    incBtn.disabled = current >= REMIX_PAGE_MAX;
  }

  function commit(nextVal, { preserveText = false } = {}) {
    const clamped = clampRemixPageCount(nextVal, current);
    const changed = clamped !== current;
    sync(clamped, { preserveText });
    if (changed) onChange(clamped);
  }

  REMIX_PAGE_PRESETS.forEach((v) => {
    const b = el("button", {
      type: "button",
      class: "rm-page-count-pill",
      onClick: () => commit(v),
    }, `${v} 页`);
    pillBtns.set(v, b);
    pillsWrap.appendChild(b);
  });

  decBtn.addEventListener("click", () => commit(current - 1));
  incBtn.addEventListener("click", () => commit(current + 1));
  numIn.addEventListener("input", () => {
    const raw = numIn.value.trim();
    if (!raw) return;
    const n = Number(raw);
    if (Number.isFinite(n) && n >= REMIX_PAGE_MIN && n <= REMIX_PAGE_MAX) {
      commit(n, { preserveText: true });
    }
  });
  numIn.addEventListener("change", () => commit(numIn.value));
  numIn.addEventListener("blur", () => commit(numIn.value));
  numIn.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      commit(numIn.value);
      numIn.blur();
    }
  });

  const ctrl = el("div", { class: "rm-page-count-ctrl" }, pillsWrap, stepper);
  const rootField = el("div", { class: "rm-field" }, el("span", null, label), ctrl);
  sync(current);
  return {
    el: rootField,
    sync: (v) => sync(v),
  };
}

function normalizeFidelityMode(raw, legacyExact = false) {
  const fm = String(raw || "").trim();
  if (fm === "style_swap" || fm === "prompt_recreate" || fm === "style_ref" || fm === "inspire") return fm;
  if (fm === "exact" || fm === "pixel_lock" || legacyExact) return "style_swap";
  return "prompt_recreate";
}

function fidelityToRefMode(fidelityMode) {
  if (fidelityMode === "style_swap") return "style_swap";
  if (fidelityMode === "prompt_recreate" || fidelityMode === "inspire") return "text_only";
  return "style_ref";
}

function getFidelityMeta(fidelityMode) {
  return FIDELITY_MODES.find((m) => m.id === fidelityMode) || FIDELITY_MODES.find((m) => m.id === "prompt_recreate") || FIDELITY_MODES[0];
}

function getRefModeBadge(refMode, fidelityMode = "", preserveLayout = false) {
  if (refMode === "style_swap" || fidelityMode === "style_swap") return { cls: "is-style_swap", text: "🎨 仅换画风" };
  if (fidelityMode === "prompt_recreate") return { cls: "is-recreate", text: "🧬 纯词复刻 · 仅借版式骨架" };
  if (refMode === "text_only") return { cls: "is-text", text: "✨ 自由发挥" };
  return { cls: "is-style", text: preserveLayout ? "🎨 借风重做 · 锁构图" : "🎨 借风重做" };
}

function findStyleById(stylesList, id) {
  const key = String(id || "").trim().toUpperCase();
  if (!key || !Array.isArray(stylesList)) return null;
  return stylesList.find((st) => {
    const rid = String(resourceId(st) || "").trim().toUpperCase();
    const cc = String(st?.communityCode || "").trim().toUpperCase();
    return rid === key || (cc && cc === key);
  }) || null;
}

function normalizeSwapCompareStyles(primaryId, rawList) {
  const primaryKey = String(primaryId || "").trim().toUpperCase();
  const out = [];
  const seen = new Set(primaryKey ? [primaryKey] : []);
  for (const raw of Array.isArray(rawList) ? rawList : []) {
    const id = String(raw || "").trim();
    const key = id.toUpperCase();
    if (!id || seen.has(key)) continue;
    seen.add(key);
    out.push(id);
    if (out.length >= 3) break;
  }
  return out;
}

function getActiveSwapStyleIds(d, selCount = 1) {
  const primary = String(d?.targetStyle || "").trim();
  if (!primary) return [];
  if (selCount > 1) return [primary];
  return [primary, ...normalizeSwapCompareStyles(primary, d?.compareStyles)];
}

const REMIX_AUTO_SAVE_VIRAL_KEY = "handraw_remix_auto_save_viral";
function getAutoSaveViralPref() {
  try { return localStorage.getItem(REMIX_AUTO_SAVE_VIRAL_KEY) === "1"; } catch { return false; }
}
function setAutoSaveViralPref(v) {
  try { localStorage.setItem(REMIX_AUTO_SAVE_VIRAL_KEY, v ? "1" : "0"); } catch {}
}
function fmtRemixMetric(n) {
  const v = Number(n || 0);
  if (!v) return "";
  if (v >= 10000) return (v / 10000).toFixed(1).replace(/\.0$/, "") + "万";
  if (v >= 1000) return (v / 1000).toFixed(1).replace(/\.0$/, "") + "k";
  return String(v);
}

function suggestRemixStyleName(plan) {
  const dedicated = String(plan?.styleName || plan?.extractedStyle?.name || "").trim();
  if (dedicated) {
    const chars = Array.from(dedicated);
    return chars.length > 14 ? chars.slice(0, 14).join("") : dedicated;
  }
  const now = new Date();
  const mm = String(now.getMonth() + 1).padStart(2, "0");
  const dd = String(now.getDate()).padStart(2, "0");
  return `复刻画风 ${mm}-${dd}`;
}

function fmtVideoTime(sec) {
  const s = Math.max(0, Number(sec) || 0);
  const mins = Math.floor(s / 60);
  const rem = Math.floor(s % 60);
  return `${String(mins).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
}

const STANDARD_REMIX_RATIOS = [
  ["3:4", 3 / 4],
  ["1:1", 1],
  ["4:3", 4 / 3],
  ["16:9", 16 / 9],
  ["9:16", 9 / 16],
  ["2.35:1", 2.35],
];

function snapAspectRatio(w, h) {
  if (!(w > 0 && h > 0)) return "3:4";
  const aspect = w / h;
  let best = "3:4";
  let bestDiff = Infinity;
  for (const [label, val] of STANDARD_REMIX_RATIOS) {
    const diff = Math.abs(Math.log(aspect / val));
    if (diff < bestDiff) {
      bestDiff = diff;
      best = label;
    }
  }
  return best;
}

function probeLocalImageRatio(path, fallback = "3:4") {
  if (!path) return Promise.resolve(fallback || "3:4");
  return new Promise((resolve) => {
    let settled = false;
    const finish = (ratio) => {
      if (settled) return;
      settled = true;
      resolve(ratio || fallback || "3:4");
    };
    const timer = setTimeout(() => finish(fallback || "3:4"), 2500);
    const img = new Image();
    img.onload = () => {
      clearTimeout(timer);
      finish(snapAspectRatio(img.naturalWidth, img.naturalHeight));
    };
    img.onerror = () => {
      clearTimeout(timer);
      finish(fallback || "3:4");
    };
    img.src = localImg(path, 480);
  });
}

function makeDraftId() {
  return `rm_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`;
}

const clonePlan = (p) => (p ? JSON.parse(JSON.stringify(p)) : null);

let draft;
function newDraft(rawNote) {
  const note = rawNote && typeof rawNote === "object" ? rawNote : {};
  const images = [...new Set((note.refs || []).filter(Boolean))];
  const rawVideo = String(note.videoPath || note.videoUrl || "").trim();
  const initFidelity = normalizeFidelityMode(note.fidelityMode, Boolean(note.exact));
  const rawTargetStyles = Array.isArray(note.targetStyles) ? note.targetStyles.filter(Boolean) : [];
  const initTargetStyle = String(note.targetStyle || rawTargetStyles[0] || "").trim();
  const initCompareStyles = normalizeSwapCompareStyles(
    initTargetStyle,
    Array.isArray(note.compareStyles) ? note.compareStyles : rawTargetStyles.slice(1)
  );
  const initCount = clampRemixPageCount(note.count || images.length || 1, 1);
  return {
    ...note,
    draftId: note.draftId || makeDraftId(),
    images,
    selected: new Set(images.slice(0, 20)),
    fidelityMode: initFidelity,
    targetStyle: initTargetStyle,
    compareStyles: initCompareStyles,
    preserveLayout: Boolean(note.preserveLayout),
    swapScope: note.swapScope === "first" ? "first" : "all", // "all" (1 per selected image) | "first" (only 1st image -> 1 page)
    multiImageMode: note.multiImageMode || "shared_ref",
    intent: note.intent || "note",
    dimensions: Array.isArray(note.dimensions) && note.dimensions.length ? [...note.dimensions] : ["style", "layout"],
    stylePreserve: note.stylePreserve || "faithful",
    layoutCategory: note.layoutCategory || "auto",
    assetScope: note.assetScope || "auto",
    targetAssetKitId: note.targetAssetKitId || "",
    defaultRatio: String(note.ratio || "").trim(),
    hasTranscript: Boolean(note.hasTranscript),
    count: initCount,
    userCount: initCount,
    characters: "auto",
    request: String(note.request || ""),
    plan: null,
    prevPlan: null,
    planInputSig: "",
    planStale: false,
    plansByIntent: {},
    refineText: "",
    refineStatus: "",
    refineError: false,
    refineModelRef: "",
    refineOpen: false,
    groundingCollapsed: false,
    visionError: null,
    saveAsStyle: false,
    styleName: "",
    savedStyleDocId: "",
    savedStyleNumber: "",
    savedViralId: note.viralId || "",
    videoSrc: rawVideo ? viralVideoSrc(rawVideo) : "",
    videoName: note.videoName || "",
    videoBlobUrl: "",
    videoCollapsed: false,
    autoFrameCount: 6,
    frameMeta: {},
    ytVideoLoading: false,
    ytVideoStage: "",
    ytVideoError: "",
    ytVideoAutoTried: false,
    productMeta: normalizeProductMeta(note.productMeta),
    ecomCollapsed: false,
  };
}

function computeDraftInputSig(d) {
  if (!d) return "";
  const sel = (d.images || []).filter((p) => d.selected?.has(p));
  const pm = d.productMeta;
  return JSON.stringify({
    sel,
    intent: d.intent || "note",
    fidelityMode: d.fidelityMode || "prompt_recreate",
    targetStyle: String(d.targetStyle || "").trim(),
    compareStyles: normalizeSwapCompareStyles(d.targetStyle, d.compareStyles),
    preserveLayout: Boolean(d.preserveLayout),
    swapScope: d.swapScope || "all",
    multiImageMode: d.multiImageMode || "shared_ref",
    count: Number(d.count || 1),
    characters: d.characters || "auto",
    request: String(d.request || "").trim(),
    dimensions: [...(d.dimensions || [])].sort(),
    stylePreserve: d.stylePreserve || "faithful",
    layoutCategory: d.layoutCategory || "auto",
    assetScope: d.assetScope || "auto",
    title: String(d.title || "").trim(),
    text: String(d.text || "").trim(),
    modelRef: d.modelRef || "",
    ...(pm ? { ecomId: pm.asin || pm.itemId || pm.title || pm.platform || "" } : {}),
  });
}

function persistDraftToSession(d) {
  if (!d) return;
  try {
    const serializable = {
      ...d,
      selected: [...(d.selected || [])],
      videoBlobUrl: "",
      videoSrc: String(d.videoSrc || "").startsWith("blob:") ? "" : (d.videoSrc || ""),
      ytVideoLoading: false,
    };
    sessionStorage.setItem(REMIX_DRAFT_STORAGE_KEY, JSON.stringify(serializable));
  } catch {}
}

function loadDraftFromSession() {
  try {
    const raw = sessionStorage.getItem(REMIX_DRAFT_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return null;
    const base = newDraft({});
    const images = Array.isArray(parsed.images) ? parsed.images.filter(Boolean) : [];
    const selList = Array.isArray(parsed.selected) ? parsed.selected.filter((p) => images.includes(p)) : images.slice(0, 20);
    const migratedFidelity = normalizeFidelityMode(parsed.fidelityMode, Boolean(parsed.exact));
    const migratedSwapScope = parsed.swapScope === "first" || (!parsed.swapScope && parsed.exactScope === "first") ? "first" : "all";
    const migratedTargetStyle = String(parsed.targetStyle || "").trim();
    const migratedCompareStyles = normalizeSwapCompareStyles(migratedTargetStyle, parsed.compareStyles);
    const migrateStoredPlan = (p) => {
      if (!p || typeof p !== "object") return p;
      const nextP = { ...p };
      if (nextP.fidelityMode === "exact" || nextP.fidelityMode === "pixel_lock" || nextP.exact) {
        nextP.fidelityMode = nextP.targetStyle ? "style_swap" : "style_ref";
      }
      delete nextP.exact;
      if (Array.isArray(nextP.pages)) {
        nextP.pages = nextP.pages.map((pg) => {
          if (!pg || typeof pg !== "object") return pg;
          if (pg.refMode === "pixel_lock") {
            return { ...pg, refMode: nextP.fidelityMode === "style_swap" ? "style_swap" : "style_ref" };
          }
          return pg;
        });
      }
      return nextP;
    };
    const migratedPlansByIntent = {};
    if (parsed.plansByIntent && typeof parsed.plansByIntent === "object") {
      for (const [k, entry] of Object.entries(parsed.plansByIntent)) {
        if (!entry || typeof entry !== "object") continue;
        migratedPlansByIntent[k] = {
          ...entry,
          plan: migrateStoredPlan(entry.plan),
          prevPlan: migrateStoredPlan(entry.prevPlan),
        };
      }
    }
    const cleanParsed = { ...parsed };
    delete cleanParsed.exactScope;
    delete cleanParsed.exact;
    return {
      ...base,
      ...cleanParsed,
      fidelityMode: migratedFidelity,
      swapScope: migratedSwapScope,
      targetStyle: migratedTargetStyle,
      compareStyles: migratedCompareStyles,
      plan: migrateStoredPlan(parsed.plan),
      prevPlan: migrateStoredPlan(parsed.prevPlan),
      images,
      selected: new Set(selList),
      plansByIntent: migratedPlansByIntent,
      productMeta: normalizeProductMeta(parsed.productMeta),
      ecomCollapsed: Boolean(parsed.ecomCollapsed),
    };
  } catch {
    return null;
  }
}

function hydrateDraftFromTurn(turn) {
  const srcImgs = Array.isArray(turn?.sourceImages) ? turn.sourceImages.filter(Boolean) : [];
  const items = Array.isArray(turn?.items) ? turn.items : [];
  const rawTurnRef = String(turn?.remixRefMode || "").trim();
  const rawTurnFidelity = String(turn?.fidelityMode || "").trim();
  const inferredTargetStyles = [
    ...(Array.isArray(turn?.targetStyles) ? turn.targetStyles : []),
    turn?.targetStyle || "",
    ...items.map((it) => it?.style || ""),
  ].map((s) => String(s || "").trim()).filter(Boolean);
  const uniqTargetStyles = [...new Set(inferredTargetStyles)];
  let fidelityMode = "style_ref";
  if (["style_swap", "prompt_recreate", "style_ref", "inspire"].includes(rawTurnFidelity)) {
    fidelityMode = rawTurnFidelity;
  } else if (rawTurnRef === "style_swap") {
    fidelityMode = "style_swap";
  } else if (rawTurnRef === "text_only") {
    fidelityMode = items.some((it) => it?.compiledPrompt) ? "prompt_recreate" : "inspire";
  } else if (rawTurnFidelity === "exact" || rawTurnRef === "pixel_lock" || turn?.exactRemix) {
    fidelityMode = uniqTargetStyles.length ? "style_swap" : "style_ref";
  }
  const refMode = fidelityToRefMode(fidelityMode);
  const preserveLayout = Boolean(turn?.preserveLayout && fidelityMode === "style_ref");
  const d = newDraft({
    refs: srcImgs,
    fidelityMode,
    targetStyle: fidelityMode === "style_swap" ? (uniqTargetStyles[0] || "") : "",
    targetStyles: fidelityMode === "style_swap" ? uniqTargetStyles.slice(0, 4) : [],
    preserveLayout,
    count: Math.max(1, items.length || srcImgs.length || 1),
    title: turn?.xhsCopy?.activeTitle || turn?.userMessage || "",
  });
  const cleanStyle = String(turn?.visualGuide || "").replace(/^全局视觉风格[：:]\s*/, "").trim();
  if (turn?.savedStyle) {
    d.saveAsStyle = true;
    d.styleName = turn.savedStyle.name || turn.styleName || "";
    d.savedStyleDocId = turn.savedStyle.docId || "";
    d.savedStyleNumber = turn.savedStyle.number || "";
  } else if (turn?.styleName) {
    d.styleName = turn.styleName;
  }
  if (items.length) {
    d.plan = {
      intent: "note",
      fidelityMode,
      targetStyle: d.targetStyle || "",
      targetStyleName: String(turn?.targetStyleName || "").trim(),
      preserveLayout: Boolean(turn?.preserveLayout || fidelityMode === "prompt_recreate"),
      style: fidelityMode === "style_swap" ? "" : (cleanStyle || "保持参考原图的视觉风格与色彩质感"),
      styleName: d.styleName || "",
      characters: Array.isArray(turn?.characters) ? [...turn.characters] : [],
      observations: Array.isArray(turn.observations) ? clonePlan(turn.observations) : [],
      visionMeta: turn.visionMeta ? clonePlan(turn.visionMeta) : null,
      pages: items.map((it, idx) => ({
        title: it.title || `第 ${idx + 1} 页`,
        subject: it.subjectEdited ? (it.subject || "") : (it.rawSubject || it.subject || ""),
        copy: it.rawCopy !== undefined ? (it.rawCopy || "") : (it.displayCopy || ""),
        style: String(it.style || "").trim(),
        cast: Array.isArray(it.cast) ? [...it.cast] : [],
        sourceImage: it.sourceImage || srcImgs[Math.min(idx, Math.max(0, srcImgs.length - 1))] || "",
        sourceImages: Array.isArray(it.sourceImages) && it.sourceImages.length ? [...it.sourceImages] : (it.sourceImage ? [it.sourceImage] : []),
        sourceImageIndices: Array.isArray(it.sourceImageIndices) ? [...it.sourceImageIndices] : [],
        refMode: (it.refMode && it.refMode !== "pixel_lock") ? it.refMode : refMode,
        ratio: it.ratio || "3:4",
        topology: it.topology ? clonePlan(it.topology) : null,
        panels: Array.isArray(it.panels) ? clonePlan(it.panels) : [],
        headerText: it.headerText || "",
        compiledPrompt: it.subjectEdited ? (it.subject || it.compiledPrompt || "") : (it.compiledPrompt || ""),
        compiledPromptEn: it.compiledPromptEn || "",
      })),
      title: turn?.xhsCopy?.activeTitle || turn?.userMessage || "灵感复刻",
      content: turn?.xhsCopy?.content || "",
      tags: Array.isArray(turn?.xhsCopy?.tags) ? [...turn.xhsCopy.tags] : [],
    };
    d.planInputSig = computeDraftInputSig(d);
    d.planStale = false;
    d.plansByIntent.note = { plan: clonePlan(d.plan), prevPlan: null, planInputSig: d.planInputSig };
  }
  return d;
}

function hasUsableLocalVision(modelsObj) {
  if (!modelsObj || typeof modelsObj !== "object") return false;
  const provs = Array.isArray(modelsObj.textProviders) ? modelsObj.textProviders : [];
  for (const p of provs) {
    if (p?.enabled === false) continue;
    for (const m of p?.models || []) {
      if (m && (m.vision !== false)) return true;
    }
  }
  const harnesses = Array.isArray(modelsObj.harnesses) ? modelsObj.harnesses : [];
  for (const h of harnesses) {
    if (h && h.available && h.vision !== false) return true;
  }
  return false;
}

function isLikelyImageFile(file) {
  if (!file) return false;
  const t = String(file.type || "").toLowerCase();
  if (t.startsWith("image/")) return true;
  return /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(String(file.name || ""));
}

function isLikelyVideoFile(file) {
  if (!file) return false;
  const t = String(file.type || "").toLowerCase();
  if (t.startsWith("video/")) return true;
  return /\.(mp4|mov|webm|mkv|m4v)$/i.test(String(file.name || ""));
}

const REFINE_PRESETS = [
  { label: "✍ 文案更口语真诚", prompt: "保持分镜画面和视觉设定不变，把新标题与改写正文改得更口语真诚、有生活温度，去掉说教感和 AI 腔" },
  { label: "✨ 标题更抓人", prompt: "只优化新标题与正文开头两句，增强好奇心或反差感，保留正文核心观点和全部分镜" },
  { label: "🎨 画面更简洁留白", prompt: "保留各页核心主体与叙事，精简全套视觉设定与每页画面描述，增加呼吸感和留白，文案不变" },
  { label: "💬 减少图中文字", prompt: "保留每页画面构图，精简或清空内页「画面文字」，仅保留封面简洁标题文字" },
];

const button = (label, fn, primary = false, extraAttrs = {}) =>
  el("button", { type: "button", class: primary ? "btn btn-primary" : "btn", onClick: fn, ...extraAttrs }, label);
const field = (label, control) => el("label", { class: "rm-field" }, el("span", null, label), control);
function edit(obj, key, label, rows = 1, changed = () => {}) {
  const node = el(rows === 1 ? "input" : "textarea", {
    class: "input",
    rows,
    "aria-label": label,
    onInput: (e) => {
      obj[key] = e.target.value;
      changed();
    },
  });
  if (rows === 1) {
    node.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") e.preventDefault();
    });
  }
  node.value = obj[key] || "";
  return field(label, node);
}
function choice(data, key, label, options, changed) {
  const node = el("select", {
    class: "input",
    "aria-label": label,
    onChange: (e) => {
      data[key] = typeof data[key] === "number" ? Number(e.target.value) : e.target.value;
      changed();
    },
  }, ...options.map(([v, t]) => el("option", { value: v }, t)));
  node.value = String(data[key]);
  return field(label, node);
}

export async function renderRemix(root, ctx, params = {}) {
  const cachedModels = getCachedApi("/api/models");
  const cachedStyles = getCachedApi("/api/resources/styles");
  const needsTake = !params.note && Boolean(params.fromViral);
  const modelsPromise = cachedModels
    ? Promise.resolve(cachedModels)
    : api("GET", "/api/models").catch(() => ({}));
  const stylesPromise = cachedStyles
    ? Promise.resolve(cachedStyles)
    : api("GET", "/api/resources/styles").catch(() => ({ items: [] }));

  let incomingNote = params.note || undefined;
  let models = cachedModels || null;
  let stylesRes = cachedStyles || null;
  if (needsTake) {
    const [taken, nextModels, nextStyles] = await Promise.all([
      api("POST", "/api/remix/take", {}).catch(() => null),
      models ? Promise.resolve(models) : modelsPromise,
      stylesRes ? Promise.resolve(stylesRes) : stylesPromise,
    ]);
    if (taken?.note) incomingNote = taken.note;
    if (!models) models = nextModels;
    if (!stylesRes) stylesRes = nextStyles;
  }
  if (!root.isConnected) return;

  if (incomingNote) {
    draft = newDraft(incomingNote);
  } else if (params.fresh) {
    draft = newDraft({});
  } else if (params.restoreTurn) {
    const turnSrcs = Array.isArray(params.restoreTurn.sourceImages) ? params.restoreTurn.sourceImages : [];
    const sameDraft = draft && draft.plan && turnSrcs.length === draft.images.length && turnSrcs.every((p, i) => draft.images[i] === p);
    if (!sameDraft) {
      draft = hydrateDraftFromTurn(params.restoreTurn);
    }
  } else if (!draft) {
    draft = loadDraftFromSession() || newDraft({});
  }
  persistDraftToSession(draft);

  const d = draft;
  let unmounted = false;
  let activeLoader = null;
  const destroyActiveLoader = () => {
    if (activeLoader) {
      try { activeLoader.destroy(); } catch {}
      activeLoader = null;
    }
  };

  const page = el("section", { class: "rm-page" });
  root.append(page);

  const preserveRemixScroll = (fn) => {
    const mainEl = document.getElementById("main");
    const pageTop = page.scrollTop;
    const mainTop = mainEl ? mainEl.scrollTop : 0;
    fn();
    if (page.isConnected) page.scrollTop = pageTop;
    if (mainEl) mainEl.scrollTop = mainTop;
  };

  if (!models || !stylesRes) {
    const [nextModels, nextStyles] = await Promise.all([
      models ? Promise.resolve(models) : modelsPromise,
      stylesRes ? Promise.resolve(stylesRes) : stylesPromise,
    ]);
    if (!models) models = nextModels;
    if (!stylesRes) stylesRes = nextStyles;
  }
  if (!root.isConnected || unmounted) return;
  const stylesList = Array.isArray(stylesRes?.items) ? stylesRes.items : [];
  if (cachedModels || cachedStyles) {
    if (cachedModels) {
      api("GET", "/api/models").then((fresh) => {
        if (!root.isConnected || unmounted || !fresh) return;
        Object.assign(models, fresh);
      }).catch(() => {});
    }
    if (cachedStyles) {
      api("GET", "/api/resources/styles").then((fresh) => {
        if (!root.isConnected || unmounted || !Array.isArray(fresh?.items)) return;
        if (fresh.items.length && fresh.items.length !== stylesList.length) {
          stylesList.splice(0, stylesList.length, ...fresh.items);
        }
      }).catch(() => {});
    }
  }

  const leftFields = el("fieldset", { class: "rm-left-fields" });
  const leftStickyFoot = el("div", { class: "rm-left-sticky-foot" });
  const left = el("section", { class: "rm-panel rm-left-panel" }, leftFields, leftStickyFoot);
  const right = el("section", { class: "rm-panel rm-result" });
  const grid = el("div", { class: "rm-images" });
  const counter = el("span", { class: "muted" });
  const status = el("div", { class: "rm-status", role: "status" });
  const staleBanner = el("div", { class: "rm-stale-banner", hidden: true },
    el("span", null, "⚠ 左侧设置已变更 · 当前保留上次方案与你的编辑，需要按新设置更新时请点重新读图"),
    el("button", { type: "button", class: "btn btn-sm btn-accent-soft", onClick: () => void run() }, "↻ 按新设置重新读图")
  );
  const analyze = button("✨ 读图并生成图文方案", run, true, {
    class: "btn btn-primary rm-primary-analyze-btn",
    dataset: { helpId: "remix.analyze" },
  });

  const picker = createTextModelPicker(
    models,
    d.modelRef || models.defaultVisionModel || "",
    "vision",
    (ref) => {
      d.modelRef = ref;
      d.visionError = null;
      syncVisionBadge();
      invalidate();
    },
    { ariaLabel: "识图模型", className: "hm-trigger-sm", purpose: "vision" }
  );
  d.modelRef = picker.value;
  const refinePicker = createTextModelPicker(
    models,
    d.refineModelRef || models.defaultTextModel || "",
    "text",
    (ref) => { d.refineModelRef = ref; },
    { ariaLabel: "精修文本模型", className: "hm-trigger-sm" }
  );
  d.refineModelRef = refinePicker.value;

  let isRefining = false;
  let syncVisionBadge = () => {};
  let activeCleanups = [];
  function disposeMountedWorkbenches() {
    while (activeCleanups.length) {
      const fn = activeCleanups.pop();
      try { fn?.(); } catch {}
    }
  }

  function syncStaleBannerUI() {
    const show = Boolean(d.plan && d.planStale);
    staleBanner.hidden = !show;
  }

  let styleSwapBtn = null;
  let bottomNote = null;

  function syncAnalyzeButton() {
    const selCount = d.images.filter((p) => d.selected.has(p)).length;
    const cur = d.intent || "note";
    const isStyleSwap = cur === "note" && d.fidelityMode === "style_swap";
    const meta = ALL_REMIX_INTENTS.find((x) => x.id === cur) || PRIMARY_REMIX_INTENTS[0];
    if (isStyleSwap) {
      const swapStyles = getActiveSwapStyleIds(d, selCount);
      if (styleSwapBtn) {
        styleSwapBtn.hidden = false;
        styleSwapBtn.disabled = leftFields.disabled || selCount === 0;
        if (selCount === 0) {
          styleSwapBtn.textContent = d.images.length > 0 ? "请勾选至少 1 张原图" : "＋ 请先添加或粘贴原图";
        } else if (selCount === 1 && swapStyles.length > 1) {
          styleSwapBtn.textContent = `🎨 立即换画风出图（${swapStyles.length} 个画风对比）→`;
        } else if (selCount > 1 && d.swapScope !== "first") {
          styleSwapBtn.textContent = `🎨 立即换画风出图（${selCount} 页）→`;
        } else {
          styleSwapBtn.textContent = "🎨 立即换画风出图 →";
        }
      }
      analyze.disabled = leftFields.disabled || selCount === 0;
      analyze.className = "btn btn-sm rm-secondary-analyze-btn";
      analyze.textContent = d.plan
        ? (d.planStale ? "↻ 按新设置重新读图" : "↻ 重新读图拆解")
        : "✨ 需要配文案/改字？先读图拆解";
      if (bottomNote) bottomNote.textContent = "主按钮免读图直达生图台 · 仅换画风不耗识图额度";
      return;
    }
    if (styleSwapBtn) styleSwapBtn.hidden = true;
    if (bottomNote) bottomNote.textContent = "此步骤仅读图核验，不扣生图额度";
    if (selCount === 0) {
      analyze.disabled = true;
      analyze.className = "btn rm-primary-analyze-btn";
      analyze.textContent = d.images.length > 0 ? "请勾选至少 1 张参考图" : "＋ 请先添加或粘贴参考图";
      return;
    }
    analyze.disabled = leftFields.disabled;
    if (d.plan) {
      if (d.planStale) {
        analyze.className = "btn btn-primary rm-primary-analyze-btn";
        analyze.textContent = "↻ 按新设置重新读图";
      } else {
        analyze.className = "btn rm-reanalyze-btn rm-primary-analyze-btn";
        analyze.textContent = cur === "note" ? "↻ 重新读图生成" : "↻ 重新读图分析";
      }
    } else {
      analyze.className = "btn btn-primary rm-primary-analyze-btn";
      analyze.textContent = meta.btn;
    }
  }

  const openVisionPickerAndFocus = () => {
    if (picker.el && picker.el.isConnected) {
      picker.el.scrollIntoView({ behavior: "smooth", block: "center" });
    }
    setTimeout(() => {
      picker.open?.();
    }, 60);
  };

  function cacheCurrentIntentPlan(intentKey) {
    const k = intentKey || d.intent || "note";
    d.plansByIntent = d.plansByIntent || {};
    if (d.plan) {
      d.plansByIntent[k] = {
        plan: clonePlan(d.plan),
        prevPlan: clonePlan(d.prevPlan),
        planInputSig: d.planInputSig || "",
      };
    }
  }

  // Non-destructive invalidation (#914 P1-1): never wipe existing d.plan / manual edits on keystrokes or option clicks.
  function invalidate() {
    d.revision = (d.revision || 0) + 1;
    const hadVisionError = Boolean(d.visionError);
    d.visionError = null;
    if (d.plan) {
      d.planStale = Boolean(d.planInputSig && computeDraftInputSig(d) !== d.planInputSig);
      syncStaleBannerUI();
      syncAnalyzeButton();
    } else {
      d.planStale = false;
      syncAnalyzeButton();
      if (hadVisionError) renderPlan();
    }
    status.textContent = "";
    persistDraftToSession(d);
  }

  function resolvePageBindings(p, idx, selPaths, fallbackRefMode) {
    const rawRef = p.refMode === "pixel_lock" ? "style_ref" : p.refMode;
    const refMode = rawRef || fallbackRefMode || "style_ref";
    if (refMode === "text_only") {
      return { refMode, sourceImages: [], sourceImageIndices: [] };
    }
    let srcs = Array.isArray(p.sourceImages) ? p.sourceImages.filter(Boolean) : [];
    if (!srcs.length && p.sourceImage) srcs = [p.sourceImage];
    if (!srcs.length && selPaths.length) {
      if (refMode === "style_swap") {
        srcs = [selPaths[Math.min(idx, selPaths.length - 1)]];
      } else if (selPaths.length === (d.plan?.pages?.length || 1)) {
        srcs = [selPaths[idx]];
      } else {
        srcs = [...selPaths];
      }
    }
    const indices = srcs.map((sp) => selPaths.indexOf(sp) + 1).filter((n) => n > 0);
    return { refMode, sourceImages: srcs, sourceImageIndices: indices };
  }

  function renderVisionErrorCard(errObj) {
    const code = String(errObj?.code || "").toUpperCase();
    const signedOut = !isLoggedIn();
    const isUnsupported = code === "VISION_UNSUPPORTED";
    const isUngrounded = code === "VISION_UNGROUNDED";
    const isEncodeFail = code === "VISION_IMAGE_ENCODE_FAILED";
    const title = signedOut && (isUnsupported || code === "LOGIN_REQUIRED")
      ? "登录手绘风即可使用官方多模态识图服务"
      : isUnsupported
        ? "当前所选模型不支持看图，已拦截"
        : isUngrounded
          ? "模型未能真正看到你的参考图，已拦截以防瞎编"
          : isEncodeFail
            ? "部分参考图无法读取或编码"
            : "识图分析未成功";
    const hint = signedOut && (isUnsupported || code === "LOGIN_REQUIRED")
      ? "当前未登录官网账号，且本机尚未配置支持看图（Vision）的第三方模型。点击下方「🔑 立即登录官网」授权后将自动继续读图；也可切换至已配置的多模态接口。"
      : isUnsupported
        ? "为了防止纯文本模型脱离原图凭空编造方案，系统已主动拦截。请切换至标注「✓ 看图」的官网识图服务、支持看图的第三方模型，或 Claude / Codex / OpenCode / DSH。"
        : isUngrounded
          ? "检测到模型返回了无法读图或未基于原图的内容。请切换其他多模态识图模型后重新读图，避免产出跑题方案。"
          : isEncodeFail
            ? "请重新添加或勾选清晰的本地参考图（PNG/JPG/WebP）后再试。"
            : "可先尝试切换识图模型或检查网络/登录状态后重新读图。";
    const loginBtn = signedOut
      ? el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: async () => {
            const ok = await openAuthPromptModal({
              mode: "feature",
              featureName: "AI 灵感复刻识图",
              allowByok: true,
            });
            if (ok && root.isConnected && !unmounted) {
              d.visionError = null;
              void run();
            }
          },
        }, "🔑 立即登录官网")
      : null;
    return el("section", { class: "rm-vision-err-card", role: "alert" },
      el("div", { class: "rm-vision-err-head" },
        el("span", { class: "rm-vision-err-icon", "aria-hidden": "true" }, signedOut ? "🔑" : "⚠"),
        el("strong", null, title)
      ),
      errObj?.message ? el("p", { class: "rm-vision-err-msg" }, errObj.message) : null,
      el("p", { class: "rm-vision-err-hint muted" }, hint),
      el("div", { class: "rm-vision-err-acts" },
        loginBtn,
        el("button", {
          type: "button",
          class: "btn btn-accent-soft btn-sm",
          onClick: openVisionPickerAndFocus,
        }, "🔄 切换识图模型"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void run(),
        }, "↻ 重新读图")
      )
    );
  }

  function renderPlan() {
    preserveRemixScroll(() => {
      disposeMountedWorkbenches();
      clear(right);
      right.classList.remove("has-sticky-foot");
      syncAnalyzeButton();
      const plan = d.plan;
      const selPaths = d.images.filter((p) => d.selected.has(p));
      const curIntent = ALL_REMIX_INTENTS.find((x) => x.id === (d.intent || "note")) || PRIMARY_REMIX_INTENTS[0];
      if (!plan) {
        staleBanner.hidden = true;
        if (d.visionError) {
          right.append(
            el("h2", null, curIntent.id === "note" ? "出图方案" : `${curIntent.icon} 拆解预览`),
            renderVisionErrorCard(d.visionError)
          );
          return;
        }
        const fMeta = getFidelityMeta(d.fidelityMode);
        const hasAnyRefMedia = d.images.length > 0 || Boolean(d.videoSrc) || (d.platform === "youtube" && Boolean(d.sourceUrl));
        if (!hasAnyRefMedia) {
          right.append(
            el("h2", null, "出图方案"),
            el("div", { class: "rm-empty" },
              el("strong", null, "第 1 步：在左侧拖入或粘贴 1–20 张参考图"),
              el("p", null, "添加图片或视频帧后，左侧会自动展开「仅换画风 / 纯词复刻 / 借风重做 / 提取画风与角色」等复刻选项。"),
              el("p", { class: "muted" }, "支持直接按 Ctrl+V 粘贴截图、拖入本地图片或视频截帧，也可粘贴社媒作品链接一键导入。")
            )
          );
          return;
        }
        const emptyTips = {
          note: [
            d.fidelityMode === "style_swap"
              ? "🎨 仅换画风：保留构图内容，只换目标画风"
              : d.fidelityMode === "prompt_recreate"
                ? "🧬 纯词复刻：不传原图 · 仅借版式骨架还原分格与细节"
                : d.fidelityMode === "inspire"
                  ? "✨ 自由发挥：不传原图 · 借原图氛围与节奏自由创作"
                  : "🎨 借风重做：带原图参考画风与角色，确认后再出图",
            d.fidelityMode === "style_swap"
              ? "在左侧选好原图与目标画风后，点击「🎨 立即换画风出图 →」即可免等待直达生图工作台（单张原图最多可添加 4 个画风一次对比出图）。"
              : d.fidelityMode === "prompt_recreate"
                ? "AI 会自动识别原图是单幅还是两宫格/四宫格分栏，逐格提炼版式骨架、主体景别与文字层级；新主题留空=复现同款版式，填新主题=借版式骨架替换新内容。"
                : d.fidelityMode === "inspire"
                  ? "填好左侧你想画的新主题后点击读图。AI 会先向你核验它从原图中看到的视觉信息，再生成纯文字重绘方案。"
                  : "在左侧选图并点击读图（新主题留空将严格沿用原图题材与主角做同款变体）。读图后可先核验 AI 看到的画面，再调整画风、角色与分镜。",
            d.fidelityMode === "style_swap"
              ? "如需同时修改图上文字或生成配套图文文案，点击「✨ 需要配文案/改字？先读图拆解」，AI 会先读图提取文字再生成可编辑方案。"
              : `当前复刻方式：${fMeta.icon} ${fMeta.label}（${fMeta.sub}）· 读图完成后右侧顶部将第一时间展示「🔍 识图核验」与版式检测。`,
          ],
          style: [
            "🎨 提取画风：提炼可跨题材复用的画风配方",
            "AI 会先逐图核验所见内容，再自动过滤具体物体与情节，只抽取出绘画媒介、线条笔触、色彩体系、材质肌理与光影氛围。",
            "完成后可一键存入「我的画风」永久复用，或直接带入生图工作台创作新主题。",
          ],
          layout: [
            "📐 提取构图：抽离具象物体，提炼通用图型骨架",
            "AI 会分析画面分区比例、留白节奏、标题与文字层级、视觉动线，生成一套去具象化的自定义图型配方。",
            "完成后可一键存入「我的图型」，或直接套用该构图进入生图工作台。",
          ],
          asset: [
            "👤 提取角色 / 道具 / 场景，无缝衔接 AI 资产工坊定妆",
            "AI 会逐一识别图中的主角、配角、关键道具与场景环境；多位角色严格拆分为独立卡片并生成独立 16:9 三视图定妆描述。",
            "完成后可直接在右侧资产工坊批量生成定妆图并入库，或带图去生图工作台。",
          ],
          custom: [
            "✨ 自定义组合：只提取你勾选的维度",
            "自由组合画风、构图、角色、配色光影与图文结构，并在要求栏写清意图。",
            "右侧将先展示识图核验，再按你的勾选呈现对应模块卡片。",
          ],
        };
        const [h3, p1, p2] = emptyTips[curIntent.id] || emptyTips.note;
        right.append(
          el("h2", null, curIntent.id === "note" ? "出图方案" : `${curIntent.icon} 拆解预览`),
          el("div", { class: "rm-empty" },
            el("strong", null, h3),
            el("p", null, p1),
            el("p", { class: "muted" }, p2)
          )
        );
        return;
      }

      syncStaleBannerUI();
      const isModularPlan = Boolean(plan.intent && plan.intent !== "note");
      const cast = (plan.characters ||= []);
      plan.tagLine ??= (plan.tags || []).join(" ");
      const planFidelity = normalizeFidelityMode(plan.fidelityMode || d.fidelityMode || "prompt_recreate", false);
      const planRefMode = fidelityToRefMode(planFidelity);
      const isStyleSwapPlan = planFidelity === "style_swap";

      const undoBtn = d.prevPlan
        ? el("button", {
            type: "button",
            class: "btn btn-sm rm-undo-btn",
            disabled: isRefining,
            title: "回退到上一次 AI 精修前的方案与文案",
            onClick: () => {
              d.plan = clonePlan(d.prevPlan);
              d.prevPlan = null;
              d.refineStatus = "已恢复到上次精修前的方案";
              d.refineError = false;
              cacheCurrentIntentPlan(plan.intent || d.intent);
              persistDraftToSession(d);
              renderPlan();
            },
          }, "↩ 撤销精修")
        : null;

      const refinePlaceholder = isModularPlan
        ? ({
            style: "说说想怎么微调画风？如：线条更细、去掉暗角、纸纹更明显…（Ctrl+Enter）",
            layout: "说说想怎么微调构图？如：顶部标题区加大、改成左右三栏对比…（Ctrl+Enter）",
            asset: "说说想怎么微调资产？如：把角色年龄调小一点、衣服改成浅蓝针织…（Ctrl+Enter）",
          }[plan.intent] || "说说想怎么调整当前拆解结果…（Ctrl+Enter 提交）")
        : "说说你想怎么改？如：标题更有悬念、第 2 页换成咖啡桌俯拍、正文去掉说教感…（Ctrl+Enter 提交）";

      const refineInput = el("textarea", {
        class: "input rm-refine-input",
        rows: 2,
        disabled: isRefining,
        "aria-label": "AI 修改建议",
        placeholder: refinePlaceholder,
        onInput: (e) => {
          d.refineText = e.target.value;
          persistDraftToSession(d);
        },
      });
      refineInput.value = d.refineText || "";
      const refineBtn = el("button", {
        type: "button",
        class: "btn btn-accent-soft rm-refine-submit",
        disabled: isRefining,
        onClick: () => void refinePlan(),
      }, "✨ 执行精修");
      refineInput.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
          e.preventDefault();
          void refinePlan();
        }
      });

      async function refinePlan() {
        const instruction = (refineInput.value || "").trim();
        if (!instruction) {
          refineInput.focus({ preventScroll: true });
          return toast("请先输入或点选一条修改建议");
        }
        if (isRefining || !d.plan) return;
        isRefining = true;
        d.refineText = instruction;
        d.refineStatus = "";
        d.refineError = false;
        d.refineOpen = true;
        const rev = d.revision;
        const prevObs = clonePlan(d.plan.observations || []);
        const prevMeta = clonePlan(d.plan.visionMeta || null);
        const prevStyleName = d.plan.styleName || d.styleName || "";
        const prevPagesMeta = (d.plan.pages || []).map((p) => ({
          sourceImage: p.sourceImage || "",
          sourceImages: Array.isArray(p.sourceImages) ? [...p.sourceImages] : [],
          sourceImageIndices: Array.isArray(p.sourceImageIndices) ? [...p.sourceImageIndices] : [],
          style: p.style || "",
          refMode: p.refMode || "",
          ratio: p.ratio || "",
          topology: p.topology ? clonePlan(p.topology) : null,
          panels: Array.isArray(p.panels) ? clonePlan(p.panels) : [],
          headerText: p.headerText || "",
          compiledPrompt: p.compiledPrompt || "",
          compiledPromptEn: p.compiledPromptEn || "",
        }));
        const effPlanPreserveLayout = planFidelity === "prompt_recreate"
          ? true
          : Boolean(d.plan.preserveLayout ?? d.preserveLayout);
        const effTargetStyle = String(d.targetStyle || d.plan.targetStyle || "").trim();
        const effTargetStyleObj = findStyleById(stylesList, effTargetStyle);
        const effTargetStyleName = effTargetStyleObj ? resourceName(effTargetStyleObj) : String(d.plan.targetStyleName || "").trim();
        const snapshot = isModularPlan
          ? clonePlan(d.plan)
          : {
              summary: d.plan.summary || "",
              style: d.plan.style || "",
              styleName: prevStyleName,
              targetStyle: effTargetStyle,
              targetStyleName: effTargetStyleName,
              characters: [...(d.plan.characters || [])],
              fidelityMode: planFidelity,
              preserveLayout: effPlanPreserveLayout,
              multiImageMode: d.plan.multiImageMode || d.multiImageMode || "shared_ref",
              observations: prevObs,
              visionMeta: prevMeta,
              pages: (d.plan.pages || []).map((p) => ({
                title: p.title || "",
                subject: p.subject || "",
                copy: p.copy || "",
                style: p.style || "",
                cast: [...(p.cast || [])],
                sourceImage: p.sourceImage || "",
                sourceImages: Array.isArray(p.sourceImages) ? [...p.sourceImages] : [],
                sourceImageIndices: Array.isArray(p.sourceImageIndices) ? [...p.sourceImageIndices] : [],
                refMode: p.refMode || planRefMode,
                ratio: p.ratio || "",
                topology: p.topology ? clonePlan(p.topology) : undefined,
                panels: Array.isArray(p.panels) && p.panels.length ? clonePlan(p.panels) : undefined,
                headerText: p.headerText || "",
                compiledPrompt: p.compiledPrompt || "",
                compiledPromptEn: p.compiledPromptEn || "",
              })),
              title: d.plan.title || "",
              content: d.plan.content || "",
              tags: String(d.plan.tagLine ?? (d.plan.tags || []).join(" ")).split(/[\s,，#＃]+/).filter(Boolean),
            };
        refineBtn.textContent = "✨ 精修中…";
        refineBtn.disabled = true;
        refineInput.disabled = true;
        destroyActiveLoader();
        const loader = createHandrawLoaderOverlay(right, {
          title: "AI 正在按你的建议精修方案",
          subtitle: instruction.slice(0, 56),
          sealText: "修",
          steps: [
            { label: "理解修改意图与约束条件", durationMs: 1400 },
            { label: "定向更新分镜描述与配套文案", durationMs: 3200 },
            { label: "保留原图绑定与画幅一致性校验", durationMs: 2000 },
          ],
        });
        activeLoader = loader;
        try {
          const next = await api("POST", "/api/remix/refine", {
            plan: snapshot,
            instruction,
            characters: d.characters || "auto",
            fidelityMode: planFidelity,
            preserveLayout: effPlanPreserveLayout,
            modelRef: (!d.refineModelRef || d.refineModelRef === "site:auto") ? "site:text" : d.refineModelRef,
          });
          if (unmounted || rev !== d.revision || draft !== d) {
            destroyActiveLoader();
            return;
          }
          loader.finish("✨ 精修完成！");
          await new Promise((r) => setTimeout(r, 180));
          destroyActiveLoader();
          if ((!Array.isArray(next.observations) || !next.observations.length) && prevObs.length) {
            next.observations = prevObs;
          }
          if (!next.visionMeta && prevMeta) next.visionMeta = prevMeta;
          if (!next.fidelityMode) next.fidelityMode = planFidelity;
          if (!next.targetStyle && effTargetStyle) next.targetStyle = effTargetStyle;
          if (!next.targetStyleName && effTargetStyleName) next.targetStyleName = effTargetStyleName;
          if (next.preserveLayout === undefined) next.preserveLayout = effPlanPreserveLayout;
          if (!next.styleName && prevStyleName) next.styleName = prevStyleName;
          if (!isModularPlan && Array.isArray(next.pages)) {
            next.pages.forEach((pg, idx) => {
              const pm = prevPagesMeta[Math.min(idx, Math.max(0, prevPagesMeta.length - 1))];
              if (!pm) return;
              if (!pg.sourceImage && pm.sourceImage) pg.sourceImage = pm.sourceImage;
              if ((!Array.isArray(pg.sourceImages) || !pg.sourceImages.length) && pm.sourceImages.length) pg.sourceImages = pm.sourceImages;
              if ((!Array.isArray(pg.sourceImageIndices) || !pg.sourceImageIndices.length) && pm.sourceImageIndices.length) pg.sourceImageIndices = pm.sourceImageIndices;
              if (!pg.style && pm.style) pg.style = pm.style;
              if (!pg.refMode && pm.refMode) pg.refMode = pm.refMode;
              if (!pg.ratio && pm.ratio) pg.ratio = pm.ratio;
              if (!pg.topology && pm.topology) pg.topology = pm.topology;
              if ((!Array.isArray(pg.panels) || !pg.panels.length) && pm.panels.length && next.pages.length === prevPagesMeta.length) {
                pg.panels = pm.panels;
              }
              if (!pg.headerText && pm.headerText) pg.headerText = pm.headerText;
            });
          }
          d.prevPlan = clonePlan(snapshot);
          d.plan = next;
          d.refineText = "";
          d.refineError = false;
          d.refineStatus = next.summary ? `✓ ${next.summary}` : "✓ 已按建议完成精修";
          cacheCurrentIntentPlan(next.intent || d.intent);
          persistDraftToSession(d);
          renderPlan();
          toast("✓ 已按你的建议完成 AI 精修");
        } catch (e) {
          destroyActiveLoader();
          refineBtn.textContent = "✨ 执行精修";
          refineBtn.disabled = false;
          refineInput.disabled = false;
          if (isAuthCanceledError(e) || unmounted || rev !== d.revision || draft !== d) return;
          d.refineError = true;
          d.refineStatus = e?.message || "精修失败，请更换模型或稍后重试";
          renderPlan();
        } finally {
          isRefining = false;
        }
      }

      const refineBox = el("section", { class: "rm-refine" + (isRefining ? " is-busy" : ""), "aria-label": "AI 辅助修改方案与文案" },
        el("div", { class: "rm-refine-head" },
          el("div", { class: "rm-refine-title-group" },
            el("strong", null, "✨ AI 辅助精修"),
            el("span", { class: "muted" }, isModularPlan ? "一句话微调当前提炼结果" : "输入建议，智能修正分镜、画风或正文")
          ),
          refinePicker.el
        ),
        !isModularPlan
          ? el("div", { class: "rm-refine-chips" },
              ...REFINE_PRESETS.map((p) =>
                el("button", {
                  type: "button",
                  class: "rm-refine-chip",
                  disabled: isRefining,
                  onClick: () => {
                    const cur = (refineInput.value || "").trim();
                    refineInput.value = cur ? (cur.includes(p.prompt) ? cur : `${cur}；${p.prompt}`) : p.prompt;
                    d.refineText = refineInput.value;
                    refineInput.focus({ preventScroll: true });
                  },
                }, p.label)
              )
            )
          : null,
        el("div", { class: "rm-refine-row" }, refineInput, refineBtn),
        d.refineStatus ? el("div", { class: "rm-refine-note" + (d.refineError ? " is-error" : ""), role: "status" }, d.refineStatus) : null
      );

      if (isModularPlan) {
        const modularNodes = renderModularExtractionPanel({
          plan,
          d,
          selPaths,
          ctx,
          refineBox,
          undoBtn,
          renderPlan,
          probeLocalImageRatio,
          onSwitchVisionModel: openVisionPickerAndFocus,
          onRetry: () => void run(),
          registerCleanup: (fn) => {
            if (typeof fn === "function") activeCleanups.push(fn);
          },
        });
        right.append(staleBanner, ...modularNodes);
        return;
      }

      // ---- Note mode right pane (Trust-First Hierarchy) ----
      const leadImg = d.images.find((p) => d.selected.has(p)) || d.images[0] || "";
      if (!d.styleName) d.styleName = suggestRemixStyleName(plan);
      const styleNameIn = el("input", {
        type: "text",
        class: "input rm-style-name-in",
        placeholder: "输入自建画风名称（如：水彩钢笔手账风）",
        "aria-label": "自建画风名称",
        value: d.styleName,
        disabled: !d.saveAsStyle,
        onInput: (e) => {
          d.styleName = e.target.value;
          persistDraftToSession(d);
        },
      });
      styleNameIn.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") e.preventDefault();
      });
      const styleSaveMeta = el("div", { class: "rm-style-save-meta" + (d.saveAsStyle ? "" : " is-off") },
        leadImg
          ? bindLocalImgFallback(
              el("img", {
                class: "rm-style-save-thumb",
                src: localImg(leadImg, 96),
                alt: "临时封面",
                title: "先以参考图作临时封面，生成首图后自动替换为你的成图",
              }),
              { compact: true }
            )
          : null,
        styleNameIn,
        d.savedStyleNumber ? el("span", { class: "rm-style-saved-tag" }, `✓ ${d.savedStyleNumber}`) : null
      );
      const saveStyleChk = el("input", {
        type: "checkbox",
        checked: Boolean(d.saveAsStyle),
        onChange: (e) => {
          d.saveAsStyle = Boolean(e.target.checked);
          styleNameIn.disabled = !d.saveAsStyle;
          styleSaveMeta.classList.toggle("is-off", !d.saveAsStyle);
          persistDraftToSession(d);
        },
      });
      const styleSaveBar = el("div", { class: "rm-style-save" },
        el("label", { class: "rm-style-save-toggle" },
          saveStyleChk,
          el("span", null, "确认时顺便存入「我的画风」")
        ),
        styleSaveMeta
      );

      const fMeta = getFidelityMeta(planFidelity);
      const groundingHost = el("div", { class: "rm-grounding-host" });
      const mountGrounding = () => {
        clear(groundingHost);
        const strip = renderVisionGroundingStrip({
          plan,
          selPaths,
          d,
          onSwitchVisionModel: openVisionPickerAndFocus,
          onRetry: () => void run(),
          onToggleCollapse: () => {
            d.groundingCollapsed = !d.groundingCollapsed;
            persistDraftToSession(d);
            mountGrounding();
          },
        });
        if (strip) groundingHost.appendChild(strip);
      };
      mountGrounding();

      const planPreserveLayout = planFidelity === "prompt_recreate"
        ? true
        : Boolean(plan.preserveLayout ?? d.preserveLayout);
      const pagePromptSyncers = [];
      const syncAllPageCompiledPrompts = () => {
        pagePromptSyncers.forEach((fn) => fn());
      };

      const contentWrap = el("div", { class: "rm-result-body" });
      const headBadge = getRefModeBadge(planRefMode, planFidelity, planPreserveLayout);
      const planTargetStyleId = String(d.targetStyle || plan.targetStyle || "").trim();
      const planTargetStyleObj = findStyleById(stylesList, planTargetStyleId);
      const planTargetStyleBar = isStyleSwapPlan
        ? el("div", { class: "rm-style-swap-plan-bar" },
            el("div", { class: "rm-style-swap-plan-info" },
              planTargetStyleObj?.image
                ? el("img", { class: "rm-style-swap-thumb", src: resourceThumbUrl(planTargetStyleObj), alt: resourceName(planTargetStyleObj) })
                : el("span", { class: "rm-style-swap-thumb is-empty", "aria-hidden": "true" }, "🎨"),
              el("div", { class: "rm-style-swap-info" },
                el("span", { class: "rm-style-swap-kicker" }, "目标画风（仅换画风模式 · 进生图台后仍可随时切换）"),
                el("strong", { class: "rm-style-swap-name" },
                  planTargetStyleObj ? `${resourceName(planTargetStyleObj)} · ${resourceDisplayCode(planTargetStyleObj)}` : (planTargetStyleId || "尚未选择目标画风")
                )
              )
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openTargetStylePicker(),
            }, planTargetStyleId ? "更换画风" : "选择画风")
          )
        : null;
      const headNodes = [
        staleBanner,
        el("div", { class: "rm-head-bar" },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("h2", null, "出图方案 · " + plan.pages.length + " 页"),
            el("span", { class: "rm-mode-pill " + headBadge.cls }, headBadge.text)
          ),
          undoBtn
        ),
        groundingHost,
        ...(plan.warnings || []).map((text) => el("p", { class: "rm-summary rm-warning-note", role: "alert" }, text)),
        ...(plan.summary ? [el("p", { class: "rm-summary" }, plan.summary)] : []),
      ];
      if (isStyleSwapPlan) {
        if (planTargetStyleBar) headNodes.push(planTargetStyleBar);
      } else {
        headNodes.push(
          edit(plan, "style", "全套视觉设定", 3, () => {
            syncAllPageCompiledPrompts();
            persistDraftToSession(d);
          }),
          styleSaveBar
        );
      }
      contentWrap.append(...headNodes);

      function renderCast() {
        if (!cast.length) {
          if (d.characters === "off") return;
          contentWrap.append(
            el("div", { class: "rm-cast-empty-bar" },
              el("span", { class: "muted" }, "未锁定固定角色（每页按画面独立安排主体）"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  cast.push("");
                  persistDraftToSession(d);
                  renderPlan();
                },
              }, "＋ 添加固定角色")
            )
          );
          return;
        }
        const box = el("section", { class: "rm-cast" });
        const toAssetKitBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "将已识别的独立角色送入「AI 资产构建工坊」生成专属 16:9 三视图定妆图",
          onClick: () => {
            const validChars = cast.map((desc) => String(desc || "").trim()).filter(Boolean);
            if (!validChars.length) return toast("请先填写角色外貌特征");
            const draftChars = validChars.map((desc, idx) => {
              const nameMatch = desc.match(/^([^：:，,（(\s]{1,12})[：:]/);
              const name = nameMatch ? nameMatch[1].trim() : `角色 ${idx + 1}`;
              return {
                tempId: `rm_note_ch_${idx + 1}`,
                name,
                roleTag: idx === 0 ? "主角" : "配角",
                baseFeatures: desc,
                appearance: `16:9 独立角色定妆三视图（正面全身、侧面全身、背面全身），纯浅暖灰干净背景，仅包含单一角色「${name}」，${desc}，比例结构一致、线条清晰干净、无多余文字水印。`,
                portraitView: "three_view",
                refImage: leadImg || "",
                selected: true,
                scope: "core",
              };
            });
            ctx.go("asset-kits", {
              openArchitect: true,
              architectSeed: {
                draft: {
                  kitName: (d.styleName || plan.styleName || "灵感复刻") + " · 角色资产",
                  summary: plan.summary || "",
                  defaultStyleId: d.savedStyleNumber || "",
                  characters: draftChars,
                  props: [],
                  scenes: [],
                },
                images: leadImg ? [leadImg] : [],
                notice: `已从「灵感复刻」带入 ${draftChars.length} 位独立角色（严格单角色独立 16:9 三视图定妆）。点击右下角即可一键入库并批量生成定妆图。`,
              },
            });
          },
        }, "👤 送入资产工坊定妆 ↗");

        box.append(
          el("div", { class: "rm-cast-head" },
            el("div", { class: "col", style: { gap: "2px" } },
              el("strong", null, "固定角色 · " + cast.length + " 位（单角色独立设定）"),
              el("span", { class: "muted", style: { fontSize: "12px" } }, "只在勾选出镜的页面写入对应角色特征，多人严禁混写。")
            ),
            toAssetKitBtn
          )
        );
        cast.forEach((_, i) => {
          box.append(
            el("div", { class: "rm-cast-card" },
              edit(cast, i, "角色 " + (i + 1) + " · 名称与固定外貌服饰", 3, () => {
                syncAllPageCompiledPrompts();
                persistDraftToSession(d);
              }),
              el("div", { class: "rm-cast-card-foot" },
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    cast.splice(i, 1);
                    for (const pg of plan.pages) {
                      pg.cast = (pg.cast || []).filter((n) => n !== i + 1).map((n) => (n > i + 1 ? n - 1 : n));
                    }
                    persistDraftToSession(d);
                    renderPlan();
                  },
                }, "移除此角色")
              )
            )
          );
        });
        if (d.characters !== "off") {
          box.append(el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              cast.push("");
              persistDraftToSession(d);
              renderPlan();
            },
          }, "＋ 添加固定角色"));
        }
        contentWrap.append(box);
      }
      renderCast();

      const refLightboxItems = selPaths.map((sp, idx) => ({
        path: sp,
        thumb: sp,
        title: `参考原图 ${idx + 1}`,
      }));

      let updateStickySummary = () => {};

      plan.pages.forEach((p, i) => {
        p.cast ||= [];
        const bound = resolvePageBindings(p, i, selPaths, planRefMode);
        p.refMode = bound.refMode;
        p.sourceImages = bound.sourceImages;
        p.sourceImage = bound.sourceImages[0] || "";
        p.sourceImageIndices = bound.sourceImageIndices;

        const defaultSlideRatio = p.ratio || p.topology?.aspectRatio || d.defaultRatio || "3:4";
        if (!p.ratio) p.ratio = defaultSlideRatio;

        const normTopo = (p.topology || (Array.isArray(p.panels) && p.panels.length > 0))
          ? normalizeVisualTopology(p.topology, p.panels, p.ratio)
          : null;
        if (normTopo && p.topology) {
          p.topology = { ...p.topology, ...normTopo, aspectRatio: p.ratio };
        }
        const hasMultiPanels = Array.isArray(p.panels) && p.panels.length >= 2;
        const isMultiTopo = Boolean(hasMultiPanels || (normTopo && (normTopo.panelCount >= 2 || normTopo.kind !== "single")));
        const shouldCompilePage = Boolean(
          planFidelity === "prompt_recreate" ||
          isMultiTopo ||
          planPreserveLayout ||
          p.compiledPrompt
        );

        let refreshCompiledDrawer = () => {};
        const syncPageCompiledPrompt = ({ syncSummaryFromPanels = false } = {}) => {
          if (syncSummaryFromPanels && hasMultiPanels) {
            const summarySegs = p.panels
              .map((pn, pIdx) => {
                const s = String(pn.subject || "").trim();
                const slot = String(pn.slot || `第${pIdx + 1}格`).trim();
                return s ? `【${slot}】${s}` : "";
              })
              .filter(Boolean);
            if (summarySegs.length) p.subject = summarySegs.join("；");
            p.copy = [p.headerText, ...p.panels.map((pn) => pn.text)]
              .map((s) => String(s || "").trim())
              .filter(Boolean)
              .join(" / ");
          }
          if (!shouldCompilePage) return;
          if (p.topology) p.topology.aspectRatio = p.ratio || "3:4";
          const charGuideStr = (p.cast || [])
            .map((n) => (cast[n - 1] ? `角色 ${n}：${cast[n - 1]}` : ""))
            .filter(Boolean)
            .join("；");
          const compiled = compileNoRefRecreationPrompt({
            topology: p.topology || normTopo,
            panels: p.panels,
            headerText: p.headerText,
            subjectFallback: p.subject,
            copyFallback: p.copy,
            visualGuide: plan.style,
            characterGuide: charGuideStr,
            fallbackRatio: p.ratio || "3:4",
          });
          p.compiledPrompt = compiled.zh;
          p.compiledPromptEn = compiled.en;
          refreshCompiledDrawer();
        };
        if (shouldCompilePage && (!p.compiledPrompt || (hasMultiPanels && !String(p.subject || "").trim()))) {
          syncPageCompiledPrompt({ syncSummaryFromPanels: hasMultiPanels && !String(p.subject || "").trim() });
        }
        pagePromptSyncers.push(() => syncPageCompiledPrompt());

        const modeBadge = getRefModeBadge(p.refMode, planFidelity, planPreserveLayout);
        const ratioSel = el("select", {
          class: "input rm-slide-ratio-sel",
          "aria-label": `第 ${i + 1} 页画幅比例`,
          title: "本页画幅比例",
          onChange: (e) => {
            p.ratio = e.target.value;
            syncPageCompiledPrompt();
            updateStickySummary();
            persistDraftToSession(d);
          },
        }, ...STANDARD_REMIX_RATIOS.map(([r]) =>
          el("option", { value: r, selected: p.ratio === r }, r)
        ));

        const removePageBtn = plan.pages.length > 1
          ? el("button", {
              type: "button",
              class: "btn btn-sm rm-slide-rm-btn",
              title: "从当前出图方案中移除这一页",
              onClick: () => {
                plan.pages.splice(i, 1);
                if (Array.isArray(plan.characters) && plan.characters.length) {
                  const used = new Set();
                  plan.pages.forEach((pg) => (pg.cast || []).forEach((n) => used.add(n)));
                  const remap = new Map();
                  const kept = [];
                  plan.characters.forEach((desc, idx) => {
                    if (used.has(idx + 1)) {
                      kept.push(desc);
                      remap.set(idx + 1, kept.length);
                    }
                  });
                  plan.characters = kept;
                  plan.pages.forEach((pg) => {
                    pg.cast = [...new Set((pg.cast || []).map((n) => remap.get(n)).filter(Boolean))];
                  });
                }
                persistDraftToSession(d);
                renderPlan();
              },
            }, "× 移除")
          : null;

        const refChipsHost = el("div", { class: "rm-slide-refs" });
        const refPickerHost = el("div", { class: "rm-slide-ref-picker", hidden: !p._editingRefs });
        const toggleRefEditBtn = p.refMode !== "text_only" && selPaths.length > 1
          ? el("button", {
              type: "button",
              class: "rm-slide-ref-edit-btn",
              title: "自由勾选绑定到本页的参考原图",
              onClick: () => {
                p._editingRefs = !p._editingRefs;
                refPickerHost.hidden = !p._editingRefs;
                toggleRefEditBtn.textContent = p._editingRefs ? "完成" : "换参考图";
              },
            }, p._editingRefs ? "完成" : "换参考图")
          : null;

        const paintSlideRefs = () => {
          clear(refChipsHost);
          if (p.refMode !== "text_only" && p.sourceImages.length > 0) {
            p.sourceImages.forEach((sp) => {
              const origIdx = selPaths.indexOf(sp);
              const labelNum = origIdx >= 0 ? origIdx + 1 : i + 1;
              refChipsHost.appendChild(el("button", {
                type: "button",
                class: "rm-slide-src-chip " + modeBadge.cls,
                title: p.refMode === "style_swap"
                  ? `点击预览原图 ${labelNum}（作为本页换画风的内容与构图基准）`
                  : `点击预览原图 ${labelNum}（作为本页画风/角色视觉参考）`,
                onClick: () => {
                  const lbIdx = refLightboxItems.findIndex((x) => x.path === sp);
                  openMediaLightbox({
                    items: lbIdx >= 0 ? refLightboxItems : [{ path: sp, thumb: sp, title: `原图 ${labelNum}` }],
                    index: Math.max(0, lbIdx),
                    title: `第 ${i + 1} 页 · 绑定参考原图`,
                  });
                },
              },
                bindLocalImgFallback(el("img", { src: localImg(sp, 64), alt: `原图 ${labelNum}` }), { compact: true }),
                el("span", null, `原图 ${labelNum}`)
              ));
            });
          }
          clear(refPickerHost);
          if (p.refMode !== "text_only" && selPaths.length > 1) {
            refPickerHost.append(
              el("span", { class: "muted", style: { fontSize: "11.5px" } },
                p.refMode === "style_swap" ? "点选本页换画风原图：" : "勾选挂载到本页的参考原图（可多选）："
              ),
              el("div", { class: "rm-slide-ref-opts" },
                ...selPaths.map((sp, sIdx) => {
                  const on = p.sourceImages.includes(sp);
                  return el("button", {
                    type: "button",
                    class: "rm-slide-ref-opt" + (on ? " is-on" : ""),
                    "aria-pressed": String(on),
                    onClick: () => {
                      if (p.refMode === "style_swap") {
                        p.sourceImages = [sp];
                      } else if (on) {
                        if (p.sourceImages.length > 1) {
                          p.sourceImages = p.sourceImages.filter((x) => x !== sp);
                        } else {
                          return toast("至少保留 1 张参考原图（若不需要参考图请切换为「自由发挥」）");
                        }
                      } else {
                        p.sourceImages = [...p.sourceImages, sp];
                      }
                      p.sourceImage = p.sourceImages[0] || "";
                      p.sourceImageIndices = p.sourceImages.map((x) => selPaths.indexOf(x) + 1).filter((n) => n > 0);
                      paintSlideRefs();
                      updateStickySummary();
                      persistDraftToSession(d);
                    },
                  },
                    bindLocalImgFallback(el("img", { src: localImg(sp, 64), alt: `图 ${sIdx + 1}` }), { compact: true }),
                    el("span", null, (on ? "✓ " : "") + `图 ${sIdx + 1}`)
                  );
                })
              )
            );
          } else {
            refPickerHost.hidden = true;
          }
        };
        paintSlideRefs();

        const topoBadgeEl = isMultiTopo
          ? el("span", {
              class: "rm-topo-badge",
              title: [
                formatTopologyBadgeText(p.topology || normTopo, p.panels),
                (p.topology || normTopo)?.divider,
                (p.topology || normTopo)?.outerFrame,
              ].filter(Boolean).join(" · "),
            }, `📐 ${formatTopologyBadgeText(p.topology || normTopo, p.panels, { preferCount: true })}`)
          : null;

        const slideHead = el("div", { class: "rm-slide-head" },
          el("div", { class: "rm-slide-head-left" },
            el("strong", null, "第 " + (i + 1) + " 页"),
            el("span", { class: "rm-ref-mode-pill " + modeBadge.cls }, modeBadge.text),
            topoBadgeEl,
            p.refMode !== "text_only" ? refChipsHost : null,
            toggleRefEditBtn
          ),
          el("div", { class: "rm-slide-head-right" }, ratioSel, removePageBtn)
        );

        let visualBodyNodes;
        if (hasMultiPanels) {
          const panelCards = p.panels.map((pn, pIdx) => {
            const panelNum = Number(pn.index || pIdx + 1);
            const slotLabel = String(pn.slot || `画格 ${panelNum}`).trim();
            const metaInfo = [pn.shotScale, pn.textPlacement].map((s) => String(s || "").trim()).filter(Boolean).join(" · ");
            return el("div", { class: "rm-panel-subcard" },
              el("div", { class: "rm-panel-subhead" },
                el("span", { class: "rm-panel-slot-tag" }, `第 ${panelNum} 格 · ${slotLabel}`),
                metaInfo ? el("span", { class: "rm-panel-meta-tag" }, metaInfo) : null
              ),
              edit(pn, "subject", `第 ${panelNum} 格画面内容`, 2, () => {
                syncPageCompiledPrompt({ syncSummaryFromPanels: true });
                persistDraftToSession(d);
              }),
              edit(pn, "text", `第 ${panelNum} 格格内文字`, 1, () => {
                syncPageCompiledPrompt({ syncSummaryFromPanels: true });
                persistDraftToSession(d);
              })
            );
          });
          const panelsEditor = el("div", { class: "rm-panels-editor" },
            el("div", { class: "rm-panels-head" },
              el("span", null, `📐 分格独立编辑（共 ${p.panels.length} 格 · 修改即时同步反推提示词）`),
              (p.topology || normTopo)?.splitRatio
                ? el("span", { class: "muted", style: { fontWeight: "500", fontSize: "11.5px" } }, (p.topology || normTopo).splitRatio)
                : null
            ),
            p.headerText
              ? edit(p, "headerText", "跨格通栏主标题（无则留空）", 1, () => {
                  syncPageCompiledPrompt({ syncSummaryFromPanels: true });
                  persistDraftToSession(d);
                })
              : null,
            ...panelCards
          );
          visualBodyNodes = [panelsEditor];
        } else {
          visualBodyNodes = [
            edit(p, "subject", "画面描述", 4, () => {
              syncPageCompiledPrompt();
              persistDraftToSession(d);
            }),
            edit(p, "copy", "画面文字", 2, () => {
              syncPageCompiledPrompt();
              persistDraftToSession(d);
            }),
          ];
        }

        let compiledDrawerNode = null;
        if (shouldCompilePage && p.compiledPrompt) {
          let compiledOpen = Boolean(p._compiledOpen);
          let compiledLang = p._compiledLang === "en" ? "en" : "zh";
          const compiledBox = el("pre", { class: "rm-compiled-box" }, "");
          const zhTab = el("button", {
            type: "button",
            class: "rm-compiled-lang-tab",
            onClick: () => {
              compiledLang = "zh";
              p._compiledLang = "zh";
              refreshCompiledDrawer();
            },
          }, "中文结构化提示词");
          const enTab = el("button", {
            type: "button",
            class: "rm-compiled-lang-tab",
            onClick: () => {
              compiledLang = "en";
              p._compiledLang = "en";
              refreshCompiledDrawer();
            },
          }, "English Prompt");
          const copyCompiledBtn = el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const txt = compiledLang === "en" && p.compiledPromptEn ? p.compiledPromptEn : (p.compiledPrompt || "");
              const ok = await copyText(txt);
              toast(ok ? "✓ 已复制结构化反推提示词" : "复制失败");
            },
          }, "📋 复制提示词");
          const compiledBody = el("div", { class: "rm-compiled-body", hidden: !compiledOpen },
            el("div", { class: "rm-compiled-toolbar" },
              el("div", { class: "rm-compiled-lang-tabs" }, zhTab, enTab),
              copyCompiledBtn
            ),
            compiledBox
          );
          const toggleCompiledBtn = el("button", {
            type: "button",
            class: "rm-compiled-toggle-btn",
            "aria-expanded": String(compiledOpen),
            onClick: () => {
              compiledOpen = !compiledOpen;
              p._compiledOpen = compiledOpen;
              compiledBody.hidden = !compiledOpen;
              toggleCompiledBtn.setAttribute("aria-expanded", String(compiledOpen));
              toggleCompiledBtn.textContent = compiledOpen ? "📋 收起反推提示词 ▴" : "📋 查看 / 复制反推提示词 ▾";
            },
          }, compiledOpen ? "📋 收起反推提示词 ▴" : "📋 查看 / 复制反推提示词 ▾");

          refreshCompiledDrawer = () => {
            const hasEn = Boolean(p.compiledPromptEn);
            enTab.hidden = !hasEn;
            if (!hasEn && compiledLang === "en") compiledLang = "zh";
            zhTab.classList.toggle("is-active", compiledLang === "zh");
            enTab.classList.toggle("is-active", compiledLang === "en");
            compiledBox.textContent = (compiledLang === "en" && hasEn) ? p.compiledPromptEn : (p.compiledPrompt || "");
          };
          refreshCompiledDrawer();

          compiledDrawerNode = el("div", { class: "rm-compiled-drawer" },
            el("div", { class: "rm-compiled-toggle-row" },
              toggleCompiledBtn,
              el("button", {
                type: "button",
                class: "btn-link",
                style: { fontSize: "12px" },
                onClick: async () => {
                  const ok = await copyText(p.compiledPrompt || "");
                  toast(ok ? "✓ 已复制结构化反推提示词" : "复制失败");
                },
              }, "一键复制")
            ),
            compiledBody
          );
        }

        const row = el("section", { class: "rm-slide" },
          slideHead,
          p.refMode !== "text_only" && selPaths.length > 1 ? refPickerHost : null,
          edit(p, "title", "页标题", 1, () => persistDraftToSession(d)),
          ...visualBodyNodes,
          compiledDrawerNode
        );
        if (cast.length) {
          row.append(el("div", { class: "rm-line" }, "出镜",
            ...cast.map((_, idx) => el("label", { class: "rm-autosave-toggle" }, el("input", {
              type: "checkbox",
              checked: p.cast.includes(idx + 1),
              onChange: (e) => {
                p.cast = e.target.checked ? [...p.cast, idx + 1] : p.cast.filter((n) => n !== idx + 1);
                syncPageCompiledPrompt();
                persistDraftToSession(d);
              },
            }), " 角色 " + (idx + 1)))));
        }
        contentWrap.append(row);
      });

      plan.tagLine ??= (plan.tags || []).join(" ");
      contentWrap.append(
        el("h2", null, "笔记文案"),
        edit(plan, "title", "新标题", 1, () => persistDraftToSession(d)),
        edit(plan, "content", "改写正文", 5, () => persistDraftToSession(d)),
        edit(plan, "tagLine", "话题 · 空格分隔", 1, () => persistDraftToSession(d))
      );

      // ---- Sticky Footer + Local-Toggle Collapsible AI Refine Drawer ----
      const stickySummary = el("span", { class: "rm-sticky-summary" });
      updateStickySummary = () => {
        const ratios = [...new Set(plan.pages.map((p) => p.ratio || "3:4"))];
        const ratioStr = ratios.length === 1 ? ratios[0] : `${ratios[0]} 等`;
        const boundCount = new Set(plan.pages.flatMap((p) => (p.refMode !== "text_only" ? (p.sourceImages || []) : []))).size;
        const refDesc = planFidelity === "prompt_recreate"
          ? "0 参考图 · 结构化纯词还原"
          : (planRefMode === "text_only"
              ? "仅按文字重绘"
              : (boundCount > 0
                  ? `挂 ${boundCount} 张原图${planRefMode === "style_swap" ? "换画风基准" : (planPreserveLayout ? "参考+锁构图" : "参考")}`
                  : "无参考图"));
        stickySummary.textContent = `${plan.pages.length} 页 · ${ratioStr} · ${fMeta.label} · ${refDesc}`;
      };
      updateStickySummary();

      let refineOpen = Boolean(d.refineOpen || isRefining || d.refineError);
      const refineDrawerEl = el("div", { class: "rm-refine-drawer", hidden: !refineOpen }, refineBox);
      const refineDot = el("span", {
        class: "rm-refine-dot",
        title: d.refineStatus || "",
        hidden: !(d.refineStatus && !refineOpen),
      });
      const refineToggleLabel = el("span", null, refineOpen ? "✨ 收起 AI 精修 ▴" : "✨ AI 精修 ▾");
      const refineToggleBtn = el("button", {
        type: "button",
        class: "btn btn-sm rm-refine-toggle-btn" + (refineOpen ? " is-open" : ""),
        "aria-expanded": String(refineOpen),
        onClick: () => {
          refineOpen = !refineOpen;
          d.refineOpen = refineOpen;
          refineDrawerEl.hidden = !refineOpen;
          refineToggleBtn.classList.toggle("is-open", refineOpen);
          refineToggleBtn.setAttribute("aria-expanded", String(refineOpen));
          refineToggleLabel.textContent = refineOpen ? "✨ 收起 AI 精修 ▴" : "✨ AI 精修 ▾";
          refineDot.hidden = !(d.refineStatus && !refineOpen);
          persistDraftToSession(d);
          if (refineOpen) {
            requestAnimationFrame(() => refineInput.focus({ preventScroll: true }));
          }
        },
      }, refineToggleLabel, refineDot);

      const defaultConfirmLabel = isStyleSwapPlan
        ? "确认方案，仅换画风出图 →"
        : (planFidelity === "prompt_recreate" ? "确认方案，借版式骨架纯词出图 →" : "确认方案，进入生图工作台 →");
      const confirmBtn = button(
        defaultConfirmLabel,
        async () => {
          syncAllPageCompiledPrompts();
          const hasEmptyVisual = plan.pages.some((p) => {
            const hasSubj = Boolean(String(p.subject || "").trim());
            const hasPanels = Array.isArray(p.panels) && p.panels.some((pn) => String(pn?.subject || "").trim());
            return !hasSubj && !hasPanels;
          });
          if (isStyleSwapPlan) {
            const effTarget = String(d.targetStyle || plan.targetStyle || "").trim();
            if (!effTarget) {
              toast("请先选择目标画风");
              openTargetStylePicker();
              return;
            }
            if (hasEmptyVisual) {
              return toast("请补全每页画面描述");
            }
          } else if (!plan.style.trim() || hasEmptyVisual || !plan.title.trim() || !plan.content.trim()) {
            return toast("请补全画面、视觉设定和笔记文案");
          }
          if (d.characters === "fixed" && !cast.length) return toast("请添加固定角色，或切换为不固定");
          if (cast.some((v, i) => !v.trim() || !plan.pages.some((p) => p.cast.includes(i + 1)))) {
            return toast("请补全角色特征，并至少勾选一个出镜页");
          }
          confirmBtn.disabled = true;
          confirmBtn.textContent = "正在准备生图工作台…";
          try {
            let savedStyleMeta = null;
            if (!isStyleSwapPlan && d.saveAsStyle) {
              savedStyleMeta = await saveRemixStyleToMine(plan, leadImg);
            }
            if (getAutoSaveViralPref() && !unmounted) {
              await saveCurrentToViral({ silent: true });
            }
            const effTargetStyle = isStyleSwapPlan ? String(d.targetStyle || plan.targetStyle || "").trim() : "";
            const effTargetStyleObj = effTargetStyle ? findStyleById(stylesList, effTargetStyle) : null;
            const effTargetStyleName = effTargetStyleObj ? resourceName(effTargetStyleObj) : String(plan.targetStyleName || "").trim();
            const activeSwapIds = isStyleSwapPlan
              ? (selPaths.length <= 1 ? getActiveSwapStyleIds(d, 1) : (effTargetStyle ? [effTargetStyle] : []))
              : [];
            if (isStyleSwapPlan && activeSwapIds.length) {
              const effImgModel = models?.defaultModel || "site:gpt-image-2.6";
              if (preflightGeneratePermissions({
                model: effImgModel,
                modelRef: effImgModel,
                styles: stylesList,
                styleIds: activeSwapIds,
                actionLabel: "解锁并前往生图",
                onUnlocked: () => {
                  syncFidelityControls();
                  renderPlan();
                  confirmBtn.click();
                },
              })) {
                return;
              }
            }
            const builtPages = await Promise.all(plan.pages.map(async (p, idx) => {
              const bound = resolvePageBindings(p, idx, selPaths, planRefMode);
              const leadSrc = bound.sourceImages[0] || "";
              const ratio = p.ratio || p.topology?.aspectRatio || (leadSrc ? await probeLocalImageRatio(leadSrc, d.defaultRatio || "3:4") : (d.defaultRatio || "3:4"));
              return {
                title: p.title,
                subject: p.subject,
                copy: p.copy,
                style: isStyleSwapPlan ? (p.style || effTargetStyle) : "",
                styleName: isStyleSwapPlan ? effTargetStyleName : "",
                cast: [...(p.cast || [])],
                sourceImage: leadSrc,
                sourceImages: bound.sourceImages,
                sourceImageIndices: bound.sourceImageIndices,
                refMode: bound.refMode,
                ratio,
                characterGuide: p.cast.map((n) => "角色 " + n + "：" + cast[n - 1]).join("\n"),
                topology: p.topology ? clonePlan(p.topology) : null,
                panels: Array.isArray(p.panels) ? clonePlan(p.panels) : [],
                headerText: p.headerText || "",
                compiledPrompt: p.compiledPrompt || "",
                compiledPromptEn: p.compiledPromptEn || "",
              };
            }));
            const fanOutMultiStyle = Boolean(
              isStyleSwapPlan && selPaths.length === 1 && builtPages.length === 1 && activeSwapIds.length > 1
            );
            const pages = fanOutMultiStyle
              ? activeSwapIds.map((stId) => {
                  const stObj = findStyleById(stylesList, stId);
                  const stName = stObj ? resourceName(stObj) : stId;
                  const base = builtPages[0];
                  return {
                    ...base,
                    title: stName,
                    style: stId,
                    styleName: stName,
                    cast: [...(base.cast || [])],
                    sourceImages: [...(base.sourceImages || [])],
                    sourceImageIndices: [...(base.sourceImageIndices || [])],
                    topology: base.topology ? clonePlan(base.topology) : null,
                    panels: Array.isArray(base.panels) ? clonePlan(base.panels) : [],
                  };
                })
              : builtPages;
            const preparedTargetStyles = isStyleSwapPlan
              ? (fanOutMultiStyle ? activeSwapIds : (effTargetStyle ? [effTargetStyle] : []))
              : [];
            persistDraftToSession(d);
            ctx.go("create", {
              preparedRemix: {
                fidelityMode: planFidelity,
                refMode: planRefMode,
                targetStyle: effTargetStyle,
                targetStyleName: effTargetStyleName,
                targetStyles: preparedTargetStyles,
                preserveLayout: planPreserveLayout,
                sourceImages: [...selPaths],
                pages,
                style: isStyleSwapPlan ? "" : plan.style,
                styleName: isStyleSwapPlan ? effTargetStyleName : String(d.styleName || plan.styleName || "").trim(),
                title: plan.title,
                content: plan.content,
                tags: plan.tagLine.split(/[\s,，#＃]+/).filter(Boolean),
                characters: [...cast],
                observations: Array.isArray(plan.observations) ? plan.observations : [],
                visionMeta: plan.visionMeta || null,
                savedStyle: savedStyleMeta,
              },
            });
          } finally {
            confirmBtn.disabled = false;
            confirmBtn.textContent = defaultConfirmLabel;
          }
        },
        true
      );

      const stickyFoot = el("div", { class: "rm-sticky-foot" },
        refineDrawerEl,
        el("div", { class: "rm-sticky-bar" },
          el("div", { class: "rm-sticky-left" },
            stickySummary,
            refineToggleBtn
          ),
          confirmBtn
        )
      );

      right.classList.add("has-sticky-foot");
      right.append(contentWrap, stickyFoot);
    });
  }

  async function saveRemixStyleToMine(plan, leadImg) {
    const traits = String(plan?.style || "").trim();
    if (!traits) return null;
    const cover = String(leadImg || "").trim();
    if (!cover) {
      toast("请先选择至少 1 张参考原图作为封面，才能存入「我的画风」");
      return null;
    }
    const name = String(d.styleName || "").trim() || suggestRemixStyleName(plan);
    const traitsEn = String(plan?.styleEn || plan?.extractedStyle?.traitsEn || traits).trim();
    const tags = Array.isArray(plan?.extractedStyle?.tags) ? [...plan.extractedStyle.tags] : [];
    try {
      const res = await api("POST", "/api/mine/styles", {
        docId: d.savedStyleDocId || "",
        number: d.savedStyleNumber || "",
        name,
        description: traits,
        traits,
        traitsEn,
        tags,
        image: cover,
        images: [cover],
        requireCover: true,
      });
      const st = res?.style || {};
      if (res?.docId) d.savedStyleDocId = res.docId;
      if (st.number) d.savedStyleNumber = st.number;
      window.dispatchEvent(new CustomEvent("handraw:custom-resource-saved", { detail: { kind: "style", item: st } }));
      toast(`✓ 已存入自建画风「${name}」${st.number ? `（${st.number}）` : ""}，首图生成后将自动替换封面`);
      return {
        docId: res?.docId || d.savedStyleDocId || "",
        number: st.number || d.savedStyleNumber || "",
        name,
        traits,
        traitsEn,
        tags,
        coverReplaced: false,
      };
    } catch (e) {
      toast("自建画风保存未成功：" + (e?.message || "可稍后在我的画风中手动添加"));
      return null;
    }
  }

  let savingViral = false;
  let saveViralBtn = null;
  async function saveCurrentToViral({ silent = false } = {}) {
    if (savingViral || unmounted) return false;
    if (!d.images.length && !String(d.title || "").trim() && !String(d.text || "").trim()) {
      if (!silent) toast("请先导入图片或填写笔记内容再收藏");
      return false;
    }
    savingViral = true;
    if (saveViralBtn) {
      saveViralBtn.disabled = true;
      saveViralBtn.textContent = "收藏中…";
    }
    try {
      const m = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
      const existingId = (d.savedViralId && d.savedViralId !== "saved") ? String(d.savedViralId) : "";
      const analysisPayload = d.plan
        ? {
            whyItWorked: d.plan.summary || "",
            visualStyleNotes: d.plan.style || "",
            remixPages: (d.plan.pages || []).map((p, idx) => `第 ${idx + 1} 页 ${p.title || ""}：${p.subject || ""}`.trim()),
            titleTemplates: d.plan.title ? [d.plan.title] : [],
          }
        : undefined;

      if (existingId && analysisPayload) {
        try {
          await api("PATCH", `/api/viral/${encodeURIComponent(existingId)}`, {
            analysis: analysisPayload,
          });
          if (saveViralBtn) saveViralBtn.textContent = "✓ 已更新到爆款库";
          if (!silent) inkFeedback("已更新到爆款库", { icon: "heart", tone: "seal" });
          return true;
        } catch {}
      }

      const cleanUrl = String(d.sourceUrl || "").trim();
      const payload = {
        ...(existingId ? { id: existingId } : {}),
        canonicalKey: cleanUrl ? "" : `remix:${d.draftId || "local"}`,
        platform: d.platform || "xiaohongshu",
        contentType: d.contentType || (d.videoSrc || d.videoPath || d.videoUrl ? "video" : "note"),
        title: String(d.title || "").trim() || "小红书笔记",
        summary: String(d.text || "").trim().slice(0, 220),
        rawText: String(d.text || "").trim(),
        sourceUrl: cleanUrl,
        authorName: String(d.authorName || "").trim(),
        authorHandle: String(d.authorHandle || "").trim(),
        tags: Array.isArray(d.tags) ? d.tags : [],
        localImagePaths: d.images.slice(0, 24),
        ingestMode: "remix",
        metrics: {
          views: Number(m.views || 0),
          likes: Number(m.likes || 0),
          collects: Number(m.collects || 0),
          comments: Number(m.comments || 0),
          shares: Number(m.shares || 0),
          imageCount: Math.max(Number(m.imageCount || 0), d.images.length),
          metricSource: m.metricSource || "clipper",
        },
        ...(analysisPayload ? { analysis: analysisPayload } : {}),
      };
      const res = await api("POST", "/api/viral", payload);
      d.savedViralId = res?.item?.id || existingId || "saved";
      persistDraftToSession(d);
      if (saveViralBtn) saveViralBtn.textContent = d.plan ? "✓ 已更新到爆款库" : "✓ 已收藏到爆款库";
      if (!silent) inkFeedback("已收藏到爆款库", { icon: "heart", tone: "seal" });
      return true;
    } catch (e) {
      if (saveViralBtn) saveViralBtn.textContent = "🔥 收藏到爆款库";
      if (!silent && !isAuthCanceledError(e)) toast(e?.message || "收藏失败");
      return false;
    } finally {
      savingViral = false;
      if (saveViralBtn) saveViralBtn.disabled = false;
    }
  }

  async function run() {
    const paths = d.images.filter((p) => d.selected.has(p));
    if (!paths.length) return toast("请先选择要分析的图片");

    const usingSiteVision = !d.modelRef || d.modelRef.startsWith("site:");
    if (!isLoggedIn() && usingSiteVision && !hasUsableLocalVision(models)) {
      const logged = await openAuthPromptModal({
        mode: "feature",
        featureName: "AI 灵感复刻识图",
        allowByok: true,
      });
      if (!logged || unmounted || !root.isConnected) return;
    }

    const vStatus = picker.getVisionStatus ? picker.getVisionStatus() : { supported: true };
    if (!vStatus.supported && vStatus.reason === "no_vision") {
      if (!isLoggedIn() && usingSiteVision) {
        const logged = await openAuthPromptModal({
          mode: "feature",
          featureName: "AI 灵感复刻识图",
          allowByok: true,
        });
        if (!logged || unmounted || !root.isConnected) return;
      } else {
        d.visionError = {
          code: "VISION_UNSUPPORTED",
          message: `当前所选的「${picker.getDisplayLabel()}」不支持看图。`,
        };
        renderPlan();
        toast("当前模型不支持看图，请先切换为支持看图的识图模型");
        return;
      }
    }

    leftFields.disabled = true;
    syncAnalyzeButton();
    d.visionError = null;
    const revision = d.revision;
    const reqSig = computeDraftInputSig(d);
    const intent = d.intent || "note";
    const intentMeta = ALL_REMIX_INTENTS.find((x) => x.id === intent) || PRIMARY_REMIX_INTENTS[0];
    const isStyleSwap = intent === "note" && d.fidelityMode === "style_swap";
    const effPaths = isStyleSwap && d.swapScope === "first" && paths.length > 1 ? [paths[0]] : paths;
    const effCount = isStyleSwap ? effPaths.length : d.count;
    const fidelityMode = intent === "note" ? (d.fidelityMode || "prompt_recreate") : "style_ref";
    const effStrength = fidelityMode === "style_swap"
      ? 95
      : (fidelityMode === "prompt_recreate" ? 92 : (fidelityMode === "style_ref" ? 75 : 35));
    const effPreserveLayout = intent === "note"
      ? (fidelityMode === "style_swap" || fidelityMode === "prompt_recreate"
          ? true
          : (fidelityMode === "style_ref" ? Boolean(d.preserveLayout) : false))
      : false;
    const targetStyleObj = isStyleSwap && d.targetStyle ? findStyleById(stylesList, d.targetStyle) : null;
    const targetStyleName = targetStyleObj ? resourceName(targetStyleObj) : "";
    const keepOriginalTopic = intent === "note" && !String(d.request || "").trim() && fidelityMode !== "inspire";
    const multiImageMode = (effPaths.length > 1 && effCount < effPaths.length)
      ? (d.multiImageMode || "shared_ref")
      : (effPaths.length === effCount ? "per_image" : "shared_ref");

    const loaderSteps = {
      note: [
        { label: `精读并核验 ${effPaths.length} 张参考图画面主体与文字`, durationMs: 1800 },
        { label: `按「${getFidelityMeta(fidelityMode).label}」生成 ${effCount} 页分镜与画风`, durationMs: 3600 },
        { label: "整理配套笔记标题、正文与话题", durationMs: 3200 },
      ],
      style: [
        { label: `核验 ${paths.length} 张参考图笔触、材质与光影`, durationMs: 1600 },
        { label: "剥离具体画面物体，抽象通用画风基因", durationMs: 3000 },
        { label: "生成中英双语画风配方与配色标签", durationMs: 2600 },
      ],
      layout: [
        { label: `核验 ${paths.length} 张参考图版面分区与留白`, durationMs: 1600 },
        { label: "抽离具体题材，提炼通用构图骨架", durationMs: 3000 },
        { label: "输出可复用图型指令与画幅建议", durationMs: 2600 },
      ],
      asset: [
        { label: `逐图核验并识别人物、道具与标志性场景`, durationMs: 1800 },
        { label: "按单角色独立成卡原则拆解外貌与服饰", durationMs: 3400 },
        { label: "补全每位角色的独立 16:9 三视图定妆词", durationMs: 3000 },
      ],
      custom: [
        { label: `按勾选维度核验并定向读图 (${paths.length} 张)`, durationMs: 1800 },
        { label: "融合自定义要求，拆解对应模块卡片", durationMs: 3400 },
        { label: "匹配最佳去向并整理输出", durationMs: 2800 },
      ],
    };
    status.textContent = "";
    destroyActiveLoader();
    const loader = createHandrawLoaderOverlay(right, {
      title: `AI 正在${intentMeta.label}`,
      subtitle: `正在深度读图并核验所选 ${effPaths.length} 张参考图，请稍候片刻`,
      sealText: intentMeta.seal || "墨",
      steps: loaderSteps[intent] || loaderSteps.note,
    });
    activeLoader = loader;
    try {
      const plan = await api("POST", "/api/remix/plan", {
        paths: effPaths,
        intent,
        fidelityMode: intent === "note" ? fidelityMode : undefined,
        refMode: intent === "note" ? fidelityToRefMode(fidelityMode) : undefined,
        targetStyle: isStyleSwap && d.targetStyle ? d.targetStyle : undefined,
        targetStyleName: isStyleSwap && targetStyleName ? targetStyleName : undefined,
        preserveLayout: intent === "note" ? effPreserveLayout : undefined,
        multiImageMode: intent === "note" ? multiImageMode : undefined,
        keepOriginalTopic: intent === "note" ? keepOriginalTopic : undefined,
        dimensions: intent === "custom" ? (d.dimensions || ["style", "layout"]) : undefined,
        stylePreserve: intent === "style" ? (d.stylePreserve || "faithful") : undefined,
        layoutCategory: intent === "layout" ? (d.layoutCategory || "auto") : undefined,
        assetScope: intent === "asset" ? (d.assetScope || "auto") : undefined,
        title: d.title || "",
        text: d.text || "",
        request: d.request,
        strength: effStrength,
        count: effCount,
        characters: d.characters,
        modelRef: (!d.modelRef || d.modelRef === "site:auto") ? "site:vision" : d.modelRef,
        ...(d.productMeta ? { productMeta: d.productMeta } : {}),
      });
      if (unmounted || revision !== d.revision || draft !== d) {
        destroyActiveLoader();
        return;
      }
      loader.finish("✨ 读图核验完成！");
      await new Promise((r) => setTimeout(r, 200));
      destroyActiveLoader();
      d.plan = plan;
      if (isStyleSwap && plan?.targetStyle && !d.targetStyle) {
        d.targetStyle = String(plan.targetStyle).trim();
        syncFidelityControls();
      }
      d.prevPlan = null;
      d.planInputSig = reqSig;
      d.planStale = false;
      d.styleName = suggestRemixStyleName(plan);
      d.refineStatus = "";
      d.refineError = false;
      d.refineOpen = false;
      d.groundingCollapsed = false;
      d.visionError = null;
      cacheCurrentIntentPlan(intent);
      persistDraftToSession(d);
      renderPlan();
      if (getAutoSaveViralPref() && !unmounted) {
        void saveCurrentToViral({ silent: true });
      }
      if (intent === "note") {
        status.textContent = plan.warnings?.length
          ? "已保留可用分镜，请先查看右侧识图核验与提示。"
          : "已完成 " + plan.pages.length + " 页方案，请先核验识图结果。";
      } else {
        status.textContent = plan.summary || "已完成定向拆解，请在右侧核验后继续生图或保存配方。";
      }
    } catch (e) {
      destroyActiveLoader();
      if (isAuthCanceledError(e) || unmounted || revision !== d.revision || draft !== d) return;
      d.visionError = { code: e?.code || "", message: e?.message || "识图失败，请更换模型重试" };
      if (!d.plan) renderPlan();
      status.textContent = e?.message || "识图失败，请更换模型重试";
    } finally {
      leftFields.disabled = false;
      syncAnalyzeButton();
    }
  }

  let syncFidelityControls = () => {};
  let syncProgressiveDisclosure = () => {};
  const emptyDropzone = el("div", {
    class: "rm-dropzone",
    role: "button",
    tabindex: "0",
    "aria-label": "拖入参考图、粘贴截图或点击选择图片",
  });
  const mediaHintEl = el("small", { class: "muted", hidden: true });

  function renderImages() {
    const prevScroll = grid.scrollTop;
    clear(grid);
    const hasImgs = d.images.length > 0;
    emptyDropzone.hidden = hasImgs;
    if (!hasImgs) {
      mediaHintEl.hidden = true;
      mediaHintEl.textContent = "";
    } else if (d.blocked || d.total > d.images.length || d.truncated) {
      mediaHintEl.hidden = false;
      mediaHintEl.textContent = "图片不全时可手动翻看笔记后重新导入，或在此粘贴截图。";
    } else if (d.images.length > 1) {
      mediaHintEl.hidden = false;
      mediaHintEl.textContent = "点击缩略图可勾选/取消要分析的参考图，最多 20 张。";
    } else {
      mediaHintEl.hidden = false;
      mediaHintEl.textContent = "已自动选中当前参考图，支持继续拖入、Ctrl+V 粘贴或视频截帧（最多 20 张）。";
    }
    counter.textContent = hasImgs
      ? ("已导入 " + d.images.length + (d.total > d.images.length ? " / " + d.total : "") + " 张 · 选中 " + d.selected.size + " 张")
      : "";
    syncProgressiveDisclosure();
    syncFidelityControls();
    syncAnalyzeButton();
    if (!d.plan) renderPlan();
    if (!hasImgs) return;

    const lightboxItems = d.images.map((p, idx) => ({
      path: p,
      thumb: p,
      title: d.frameMeta?.[p] ? `视频帧 ${d.frameMeta[p]} · 第 ${idx + 1} 张` : `原图 ${idx + 1}`,
    }));
    d.images.forEach((path, i) => {
      const selected = d.selected.has(path);
      const frameTs = d.frameMeta?.[path] || "";
      const thumbImg = bindLocalImgFallback(
        el("img", { src: localImg(path, 240), loading: "lazy", alt: "原图 " + (i + 1) }),
        { compact: true }
      );
      const thumb = el("button", {
        type: "button",
        "aria-pressed": String(selected),
        "aria-label": "选择原图 " + (i + 1),
        onClick: () => {
          if (selected) d.selected.delete(path);
          else if (d.selected.size < 20) d.selected.add(path);
          else return toast("一次最多分析 20 张原图");
          invalidate();
          renderImages();
        },
      },
        thumbImg,
        el("span", null, (selected ? "✓ " : "") + (i + 1) + (frameTs ? ` · ${frameTs}` : ""))
      );
      const delBtn = el("button", {
        type: "button",
        class: "rm-thumb-del",
        title: "移除此图",
        "aria-label": "移除原图 " + (i + 1),
        onClick: (e) => {
          e.stopPropagation();
          d.images = d.images.filter((x) => x !== path);
          d.selected.delete(path);
          if (d.frameMeta) delete d.frameMeta[path];
          invalidate();
          renderImages();
        },
      }, "×");
      const zoomBtn = el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          openMediaLightbox({ items: lightboxItems, index: i, title: "灵感复刻素材" });
        },
      }, "放大");
      grid.append(el("div", { class: "rm-thumb" }, thumb, delBtn, zoomBtn));
    });
    grid.scrollTop = prevScroll;
  }

  // ---------- Video Frame Capture Workbench (#533) ----------
  const videoHost = el("div", { class: "rm-video-host" });
  let autoCapturing = false;
  let autoCaptureCancel = false;
  let ownedBlobUrl = "";

  function revokeOwnedBlobUrl() {
    if (ownedBlobUrl) {
      try { URL.revokeObjectURL(ownedBlobUrl); } catch {}
      ownedBlobUrl = "";
    }
  }

  function loadLocalVideoFile(file) {
    if (!file || !isLikelyVideoFile(file)) return;
    revokeOwnedBlobUrl();
    const blobUrl = URL.createObjectURL(file);
    ownedBlobUrl = blobUrl;
    d.videoSrc = blobUrl;
    d.videoName = file.name || "本地视频";
    d.contentType = "video";
    d.videoCollapsed = false;
    renderVideoWorkbench();
    toast(`🎬 已载入视频「${d.videoName}」，可手动截帧或一键自动抽帧`);
  }

  let pageCountCtrl = null;
  let customPageCountCtrl = null;

  async function captureFrameFromVideo(videoEl, tsLabel = "") {
    const vw = videoEl?.videoWidth || 0;
    const vh = videoEl?.videoHeight || 0;
    if (!vw || !vh) throw new Error("视频尚未加载出画面，请稍候或先播放一帧");
    const maxEdge = 1440;
    const scale = Math.min(1, maxEdge / Math.max(vw, vh));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(vw * scale));
    canvas.height = Math.max(1, Math.round(vh * scale));
    const ctx2d = canvas.getContext("2d");
    if (!ctx2d) throw new Error("无法创建画布上下文");
    ctx2d.drawImage(videoEl, 0, 0, canvas.width, canvas.height);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.90));
    canvas.width = 0;
    canvas.height = 0;
    if (!blob) throw new Error("视频帧导出失败（可能受跨域限制）");
    const safeTag = (tsLabel || fmtVideoTime(videoEl.currentTime)).replace(/[:\s]+/g, "-");
    const file = new File([blob], `frame_${safeTag}_${Date.now()}.jpg`, { type: "image/jpeg" });
    const savedPath = await importTempReferenceFile(file);
    const wasEmpty = d.images.length === 0;
    if (!d.images.includes(savedPath)) d.images.push(savedPath);
    if (d.selected.size < 20) d.selected.add(savedPath);
    d.frameMeta = d.frameMeta || {};
    d.frameMeta[savedPath] = tsLabel || fmtVideoTime(videoEl.currentTime);
    if (wasEmpty) {
      d.count = Math.max(1, d.selected.size);
      d.userCount = d.count;
      pageCountCtrl?.sync(d.count);
      customPageCountCtrl?.sync(d.count);
    }
    invalidate();
    renderImages();
    return savedPath;
  }

  function seekVideoTo(videoEl, targetSec) {
    return new Promise((resolve, reject) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        cleanup();
        resolve();
      }, 3500);
      const onSeeked = () => {
        if (settled) return;
        settled = true;
        cleanup();
        requestAnimationFrame(() => resolve());
      };
      const onError = () => {
        if (settled) return;
        settled = true;
        cleanup();
        reject(new Error("视频跳转失败"));
      };
      const cleanup = () => {
        clearTimeout(timer);
        videoEl.removeEventListener("seeked", onSeeked);
        videoEl.removeEventListener("error", onError);
      };
      videoEl.addEventListener("seeked", onSeeked, { once: true });
      videoEl.addEventListener("error", onError, { once: true });
      try {
        videoEl.currentTime = Math.max(0, Math.min(targetSec, Math.max(0, (videoEl.duration || 0) - 0.05)));
      } catch (err) {
        settled = true;
        cleanup();
        reject(err);
      }
    });
  }

  async function loadYouTubeVideoIntoWorkbench(forceRetry = false) {
    if (d.videoSrc || d.ytVideoLoading) return;
    if (d.platform !== "youtube" || !d.sourceUrl) return;
    if (!forceRetry && d.ytVideoAutoTried) return;
    d.ytVideoAutoTried = true;
    d.ytVideoLoading = true;
    d.ytVideoError = "";
    d.ytVideoStage = "正在解析 YouTube 视频流…";
    renderVideoWorkbench();
    try {
      const cached = await ensureYouTubeLocalVideo({
        sourceUrl: d.sourceUrl,
        itemId: d.savedViralId || d.viralId || "",
        onStage: (msg) => {
          d.ytVideoStage = msg;
          if (root.isConnected && !unmounted) renderVideoWorkbench();
        },
      });
      if (!root.isConnected || unmounted) return;
      d.videoPath = cached.videoPath;
      d.videoSrc = viralVideoSrc(cached.videoPath);
      d.videoName = d.videoName || d.title || "YouTube 视频";
      d.contentType = "video";
      d.videoCollapsed = false;
      d.ytVideoLoading = false;
      d.ytVideoError = "";
      d.ytVideoStage = "";
      persistDraftToSession(d);
      renderVideoWorkbench();
      toast("🎬 YouTube 视频已载入复刻工作台，可拖动进度条手动选帧");
    } catch (err) {
      if (!root.isConnected || unmounted) return;
      d.ytVideoLoading = false;
      d.ytVideoError = err?.message || "加载 YouTube 视频失败";
      renderVideoWorkbench();
    }
  }

  function renderVideoWorkbench() {
    clear(videoHost);
    const isPendingYouTube = !d.videoSrc && d.platform === "youtube" && Boolean(d.sourceUrl);
    const hasVideo = Boolean(d.videoSrc);
    syncProgressiveDisclosure();
    if (!hasVideo && !isPendingYouTube) {
      videoHost.hidden = true;
      return;
    }
    videoHost.hidden = false;

    if (isPendingYouTube) {
      const retryBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: d.ytVideoLoading,
        onClick: () => void loadYouTubeVideoIntoWorkbench(true),
      }, d.ytVideoLoading ? "加载中…" : "↻ 重试载入视频");
      const localBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => videoInput.click(),
      }, "导入本地视频");
      videoHost.append(
        el("section", { class: "rm-video-card" },
          el("div", { class: "rm-video-head" },
            el("div", { class: "rm-video-title-wrap" },
              el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
              el("span", { class: "rm-video-name muted" }, d.title || "YouTube 视频")
            ),
            el("div", { class: "rm-video-head-acts" }, localBtn)
          ),
          el("div", { class: "col", style: { gap: "10px", padding: "18px 14px", alignItems: "center", textAlign: "center" } },
            d.ytVideoLoading
              ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", justifyContent: "center" } },
                  el("span", { class: "vr-caching-dot" }),
                  el("span", { style: { fontSize: "13px", color: "var(--ink)" } }, d.ytVideoStage || "正在准备 YouTube 视频以供手动截帧…")
                )
              : el("div", { style: { fontSize: "13px", color: d.ytVideoError ? "var(--danger, #a73521)" : "var(--ink-soft)" } },
                  d.ytVideoError || "点击下方按钮将 YouTube 视频载入工作台，随后可自由拖动进度条手动截帧"
                ),
            el("div", { class: "row", style: { gap: "8px", justifyContent: "center" } }, retryBtn, localBtn)
          )
        )
      );
      if (!d.ytVideoAutoTried) {
        void loadYouTubeVideoIntoWorkbench(false);
      }
      return;
    }

    const toggleBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      onClick: () => {
        d.videoCollapsed = !d.videoCollapsed;
        renderVideoWorkbench();
      },
    }, d.videoCollapsed ? "展开视频截帧" : "收起");

    const swapBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      title: "选择另一段本地视频文件截帧",
      onClick: () => videoInput.click(),
    }, "更换视频");

    const head = el("div", { class: "rm-video-head" },
      el("div", { class: "rm-video-title-wrap" },
        el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
        el("span", { class: "rm-video-name muted", title: d.videoName || d.title || "" }, d.videoName || "拖动进度条选关键画面，截取后直接用于读图复刻")
      ),
      el("div", { class: "rm-video-head-acts" }, swapBtn, toggleBtn)
    );

    if (d.videoCollapsed) {
      videoHost.append(el("section", { class: "rm-video-card is-collapsed" }, head));
      return;
    }

    const shutterFlash = el("div", { class: "rm-video-flash", "aria-hidden": "true" });
    const videoEl = el("video", {
      class: "rm-video-player",
      src: d.videoSrc,
      controls: true,
      playsinline: true,
      preload: "metadata",
      crossOrigin: "anonymous",
    });

    const timePill = el("span", { class: "rm-video-time mono" }, "00:00 / --:--");
    const syncTimePill = () => {
      const cur = fmtVideoTime(videoEl.currentTime);
      const dur = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? fmtVideoTime(videoEl.duration) : "--:--";
      timePill.textContent = `${cur} / ${dur}`;
    };
    videoEl.addEventListener("loadedmetadata", syncTimePill);
    videoEl.addEventListener("timeupdate", syncTimePill);

    const stepBackBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "后退 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        videoEl.currentTime = Math.max(0, (videoEl.currentTime || 0) - 0.5);
        syncTimePill();
      },
    }, "‹ -0.5s");

    const stepFwdBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "前进 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        const maxT = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? videoEl.duration : (videoEl.currentTime || 0) + 10;
        videoEl.currentTime = Math.min(maxT, (videoEl.currentTime || 0) + 0.5);
        syncTimePill();
      },
    }, "+0.5s ›");

    const captureBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary rm-video-capture-btn",
      title: "将当前画面截取为高清参考图并自动勾选",
      onClick: async () => {
        if (autoCapturing) return;
        videoEl.pause();
        captureBtn.disabled = true;
        const prevTxt = captureBtn.textContent;
        captureBtn.textContent = "截帧中…";
        try {
          const ts = fmtVideoTime(videoEl.currentTime);
          shutterFlash.classList.remove("is-flash");
          void shutterFlash.offsetWidth;
          shutterFlash.classList.add("is-flash");
          await captureFrameFromVideo(videoEl, ts);
          inkFeedback(`已截取 ${ts} 帧`);
        } catch (err) {
          toast(err?.message || "截帧失败，请确认视频已加载出画面");
        } finally {
          captureBtn.disabled = false;
          captureBtn.textContent = prevTxt;
        }
      },
    }, "📸 截取当前帧");

    const countSel = el("select", {
      class: "input rm-video-count-sel",
      "aria-label": "自动抽帧数量",
      onChange: (e) => { d.autoFrameCount = Number(e.target.value) || 6; },
    },
      el("option", { value: "4", selected: d.autoFrameCount === 4 }, "4 帧"),
      el("option", { value: "6", selected: d.autoFrameCount === 6 }, "6 帧"),
      el("option", { value: "8", selected: d.autoFrameCount === 8 }, "8 帧")
    );

    const autoBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-auto-btn",
      title: "自动跳过片头片尾，按时长等距抽取关键帧",
      onClick: async () => {
        if (autoCapturing) {
          autoCaptureCancel = true;
          return;
        }
        const dur = Number(videoEl.duration || 0);
        if (!Number.isFinite(dur) || dur <= 0.2) {
          toast("请先等待视频加载完成（获取时长后再自动抽帧）");
          return;
        }
        const n = Math.max(2, Math.min(12, Number(d.autoFrameCount) || 6));
        const slotsLeft = Math.max(0, 20 - d.selected.size);
        if (slotsLeft === 0) {
          toast("已选中满 20 张图，请先取消或移除部分图片");
          return;
        }
        const targetCount = Math.min(n, slotsLeft);
        autoCapturing = true;
        autoCaptureCancel = false;
        videoEl.pause();
        captureBtn.disabled = true;
        countSel.disabled = true;
        let okCount = 0;
        const startT = Math.min(dur * 0.06, 1.5);
        const endT = Math.max(startT + 0.1, dur - Math.min(dur * 0.06, 1.5));
        const span = Math.max(0.1, endT - startT);
        try {
          for (let i = 0; i < targetCount; i++) {
            if (autoCaptureCancel || unmounted || !videoEl.isConnected) break;
            autoBtn.textContent = `抽帧 ${i + 1}/${targetCount} · 停止`;
            const t = targetCount === 1 ? startT : startT + (span * i) / (targetCount - 1);
            await seekVideoTo(videoEl, t);
            syncTimePill();
            await captureFrameFromVideo(videoEl, fmtVideoTime(t));
            okCount++;
          }
          if (okCount > 0) {
            d.count = Math.min(20, Math.max(1, d.selected.size));
            d.userCount = d.count;
            pageCountCtrl?.sync(d.count);
            customPageCountCtrl?.sync(d.count);
            toast(`✨ 已自动抽取 ${okCount} 张关键帧并勾选，可直接点「读图并生成方案」`);
          }
        } catch (err) {
          toast(err?.message || "自动抽帧中断，已保留已截取的帧");
        } finally {
          autoCapturing = false;
          autoCaptureCancel = false;
          captureBtn.disabled = false;
          countSel.disabled = false;
          autoBtn.textContent = "✨ 自动抽帧";
        }
      },
    }, "✨ 自动抽帧");

    const stage = el("div", { class: "rm-video-stage" }, videoEl, shutterFlash);
    const bar = el("div", { class: "rm-video-bar" },
      el("div", { class: "rm-video-bar-group" }, timePill, stepBackBtn, stepFwdBtn),
      el("div", { class: "rm-video-bar-group" },
        captureBtn,
        el("span", { class: "rm-video-sep", "aria-hidden": "true" }),
        countSel,
        autoBtn
      )
    );
    videoHost.append(el("section", { class: "rm-video-card" }, head, stage, bar));
  }

  async function add(files, dt = null) {
    if (leftFields.disabled) return;
    const list = Array.from(files || []);
    if (!list.length && dt) {
      const uri = String(dt.getData?.("text/uri-list") || dt.getData?.("text/plain") || "").trim();
      const html = String(dt.getData?.("text/html") || "").trim();
      if (/^https?:\/\//i.test(uri) || /<img\b/i.test(html)) {
        toast("网页外链图片请先右键「复制图片」再按 Ctrl+V 粘贴，或保存到本地后拖入");
      }
      return;
    }
    const empty = !d.images.length;
    let addedImg = false;
    let ignoredUnsupported = 0;
    for (const f of list) {
      if (isLikelyVideoFile(f)) {
        loadLocalVideoFile(f);
        continue;
      }
      if (!isLikelyImageFile(f)) {
        ignoredUnsupported++;
        continue;
      }
      let uploadFile = f;
      if (isAvifFile(f)) {
        try {
          uploadFile = await convertAvifFileToJpeg(f);
        } catch {
          toast("当前环境暂不支持 AVIF 格式，请截图粘贴或转为 PNG/JPG");
          continue;
        }
      }
      try {
        const path = await importTempReferenceFile(uploadFile);
        if (!d.images.includes(path)) d.images.push(path);
        if (d.selected.size < 20) d.selected.add(path);
        addedImg = true;
      } catch (e) {
        toast(e.message);
      }
    }
    if (!addedImg && ignoredUnsupported > 0) {
      toast("请选择 PNG / JPG / WebP 等图片文件，或 MP4 / MOV 视频文件");
    }
    if (addedImg) {
      if (empty) {
        d.count = Math.max(1, d.selected.size);
        d.userCount = d.count;
        pageCountCtrl?.sync(d.count);
        customPageCountCtrl?.sync(d.count);
      }
      invalidate();
      renderImages();
    }
  }

  const input = el("input", {
    type: "file",
    hidden: true,
    multiple: true,
    accept: "image/*,video/*,.png,.jpg,.jpeg,.webp,.gif,.bmp,.avif,.mp4,.mov,.webm",
    onChange: () => {
      void add([...input.files]);
      input.value = "";
    },
  });
  const videoInput = el("input", {
    type: "file",
    hidden: true,
    accept: "video/*,.mp4,.mov,.webm,.mkv,.m4v",
    onChange: () => {
      const f = videoInput.files?.[0];
      if (f) loadLocalVideoFile(f);
      videoInput.value = "";
    },
  });

  emptyDropzone.append(
    el("span", { class: "rm-dropzone-icon", "aria-hidden": "true" }, "🖼"),
    el("span", { class: "rm-dropzone-title" }, "拖入参考图、按 Ctrl+V 粘贴截图，或点此选择图片"),
    el("span", { class: "rm-dropzone-sub" }, "支持 1–20 张 PNG / JPG / WebP（可做仅换画风、纯词复刻、借风重做、提炼画风/构图或提取角色）"),
    el("div", { class: "rm-dropzone-acts" },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: (e) => { e.stopPropagation(); input.click(); },
      }, "📂 选择参考图"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: (e) => { e.stopPropagation(); videoInput.click(); },
      }, "🎬 视频截帧")
    )
  );
  emptyDropzone.addEventListener("click", () => {
    if (!leftFields.disabled) input.click();
  });
  emptyDropzone.addEventListener("keydown", (e) => {
    if ((e.key === "Enter" || e.key === " ") && !leftFields.disabled) {
      e.preventDefault();
      input.click();
    }
  });

  const unbind = bindPageImagePaste(page, (files) => add(files));
  let dragDepth = 0;
  const setDragVisual = (on) => {
    left.classList.toggle("is-dragover", on);
    emptyDropzone.classList.toggle("is-dragover", on);
  };
  page.addEventListener("dragenter", (e) => {
    e.preventDefault();
    dragDepth++;
    setDragVisual(true);
  });
  page.addEventListener("dragover", (e) => {
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
    setDragVisual(true);
  });
  page.addEventListener("dragleave", (e) => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0 || (e.relatedTarget && !page.contains(e.relatedTarget))) {
      dragDepth = 0;
      setDragVisual(false);
    }
  });
  page.addEventListener("drop", (e) => {
    e.preventDefault();
    dragDepth = 0;
    setDragVisual(false);
    void add(e.dataTransfer?.files || [], e.dataTransfer || null);
  });

  root._onUnmount = () => {
    unmounted = true;
    d.revision = (d.revision || 0) + 1;
    destroyActiveLoader();
    disposeMountedWorkbenches();
    unbind();
    revokeOwnedBlobUrl();
    autoCaptureCancel = true;
  };

  pageCountCtrl = createRemixPageCountControl({
    label: "生成页数",
    value: d.count || 1,
    onChange: (nextCount) => {
      d.count = nextCount;
      if (d.fidelityMode !== "style_swap") d.userCount = nextCount;
      customPageCountCtrl?.sync(nextCount);
      invalidate();
      syncFidelityControls();
    },
  });

  customPageCountCtrl = createRemixPageCountControl({
    label: "生成图文页数",
    value: d.count || 1,
    onChange: (nextCount) => {
      d.count = nextCount;
      d.userCount = nextCount;
      pageCountCtrl?.sync(nextCount);
      invalidate();
    },
  });

  // Unified 4-tier Fidelity Mode selector
  const fidelitySeg = el("div", { class: "rm-fidelity-seg", role: "radiogroup", "aria-label": "选择复刻方式" });
  const fidelityDesc = el("p", { class: "rm-fidelity-desc muted" }, "");
  const styleSwapPanel = el("div", { class: "rm-style-swap-panel", hidden: true });
  const swapScopeRow = el("div", { class: "rm-multi-img-bar", hidden: true });

  const openTargetStylePicker = () => {
    openResourceDialog({
      title: "目标画风",
      items: stylesList,
      selected: d.targetStyle || "",
      kind: "style",
      createKind: "style",
      allowRandom: true,
      empty: "",
      onSelect: (pickedId) => {
        const clean = String(pickedId || "").trim();
        if (!clean) return;
        d.targetStyle = clean;
        d.compareStyles = normalizeSwapCompareStyles(clean, d.compareStyles);
        invalidate();
        syncFidelityControls();
        if (d.plan && d.plan.fidelityMode === "style_swap") {
          d.plan.targetStyle = clean;
          const obj = findStyleById(stylesList, clean);
          d.plan.targetStyleName = obj ? resourceName(obj) : "";
          renderPlan();
        }
        pulseAnchor(null, "seal");
      },
    });
  };

  const openCompareStylePicker = () => {
    const existing = new Set(getActiveSwapStyleIds(d, 1).map((id) => id.toUpperCase()));
    if (existing.size >= 4) {
      return toast("单张原图最多添加 4 个画风同时对比");
    }
    openResourceDialog({
      title: "对比画风（最多 4 个）",
      items: stylesList,
      selected: "",
      kind: "style",
      createKind: "style",
      allowRandom: true,
      empty: "",
      onSelect: (pickedId) => {
        const clean = String(pickedId || "").trim();
        if (!clean) return;
        if (existing.has(clean.toUpperCase())) {
          return toast("该画风已在当前对比列表中");
        }
        if (!d.targetStyle) {
          d.targetStyle = clean;
        } else {
          d.compareStyles = normalizeSwapCompareStyles(d.targetStyle, [...(d.compareStyles || []), clean]);
        }
        invalidate();
        syncFidelityControls();
        pulseAnchor(null, "ink");
      },
    });
  };

  const pickRandomSwapStyle = () => {
    if (!stylesList.length) return toast("画风库尚未加载完成，请稍候重试");
    const exclude = [d.targetStyle, ...(d.compareStyles || [])].filter(Boolean);
    let nextId = randomFreeStyleCode(stylesList, exclude, "");
    if (!nextId) {
      const pool = stylesList.filter((s) => !exclude.includes(resourceId(s)));
      const picked = (pool.length ? pool : stylesList)[Math.floor(Math.random() * (pool.length ? pool.length : stylesList.length))];
      nextId = resourceId(picked);
    }
    if (!nextId) return;
    d.targetStyle = nextId;
    d.compareStyles = normalizeSwapCompareStyles(nextId, d.compareStyles);
    const obj = findStyleById(stylesList, nextId);
    invalidate();
    syncFidelityControls();
    if (d.plan && d.plan.fidelityMode === "style_swap") {
      d.plan.targetStyle = nextId;
      d.plan.targetStyleName = obj ? resourceName(obj) : "";
      renderPlan();
    }
    inkFeedback(`🎲 已随机切换画风：${obj ? resourceName(obj) : nextId}`, { tone: "seal" });
  };

  const makeStyleSwapAction = async (btnEl) => {
    const sel = d.images.filter((p) => d.selected.has(p));
    if (!sel.length) return toast("请先添加并勾选要换画风的原图");
    if (!String(d.targetStyle || "").trim()) {
      toast("请先选择目标画风");
      openTargetStylePicker();
      return;
    }
    const preflightSwapStyles = getActiveSwapStyleIds(d, sel.length);
    const effImgModel = models?.defaultModel || "site:gpt-image-2.6";
    if (preflightGeneratePermissions({
      model: effImgModel,
      modelRef: effImgModel,
      styles: stylesList,
      styleIds: preflightSwapStyles,
      imageCount: sel.length === 1 && preflightSwapStyles.length > 1 ? preflightSwapStyles.length : (d.swapScope === "first" ? 1 : sel.length),
      actionLabel: "解锁并前往换画风生图",
      onUnlocked: () => {
        syncFidelityControls();
        void makeStyleSwapAction(btnEl);
      },
    })) {
      return;
    }
    const prevLabel = btnEl.textContent;
    btnEl.disabled = true;
    btnEl.textContent = "正在读取原图规格…";
    try {
      if (getAutoSaveViralPref() && !unmounted) {
        await saveCurrentToViral({ silent: true });
      }
      const customReq = String(d.request || "").trim();
      const swapStyles = getActiveSwapStyleIds(d, sel.length);
      const primaryId = swapStyles[0];
      const primaryObj = findStyleById(stylesList, primaryId);
      const primaryName = primaryObj ? resourceName(primaryObj) : primaryId;
      const baseSubject = customReq
        ? `保留原图的画面主体、人物姿态、构图布局与图内原有文字，全面改用目标画风重新绘制；额外微调：${customReq}`
        : "保留原图的画面主体、人物姿态、构图布局与图内原有文字，全面改用目标画风重新绘制。";

      let paths;
      let pages;
      if (sel.length === 1 && swapStyles.length > 1) {
        paths = [sel[0]];
        const ratio = await probeLocalImageRatio(sel[0], d.defaultRatio || "3:4");
        pages = swapStyles.map((stId, idx) => {
          const stObj = findStyleById(stylesList, stId);
          const stName = stObj ? resourceName(stObj) : stId;
          return {
            title: `${stName}`,
            subject: baseSubject,
            copy: "",
            style: stId,
            styleName: stName,
            sourceImage: sel[0],
            sourceImages: [sel[0]],
            sourceImageIndices: [1],
            refMode: "style_swap",
            ratio,
            characterGuide: "",
          };
        });
      } else {
        paths = d.swapScope === "first" && sel.length > 1 ? [sel[0]] : sel;
        const ratios = await Promise.all(paths.map((p) => probeLocalImageRatio(p, d.defaultRatio || "3:4")));
        pages = paths.map((p, idx) => ({
          title: paths.length > 1 ? `第 ${idx + 1} 页 · ${primaryName}` : (String(d.title || "").trim() || `仅换画风 · ${primaryName}`),
          subject: baseSubject,
          copy: "",
          style: primaryId,
          styleName: primaryName,
          sourceImage: p,
          sourceImages: [p],
          sourceImageIndices: [idx + 1],
          refMode: "style_swap",
          ratio: ratios[idx] || d.defaultRatio || "3:4",
          characterGuide: "",
        }));
      }

      const rawTitle = String(d.title || "").trim();
      const rawText = String(d.text || "").trim();
      persistDraftToSession(d);
      ctx.go("create", {
        preparedRemix: {
          fidelityMode: "style_swap",
          refMode: "style_swap",
          targetStyle: primaryId,
          targetStyleName: primaryName,
          targetStyles: swapStyles,
          sourceImages: [...paths],
          hasCopy: Boolean(rawTitle && rawText),
          pages,
          style: "",
          styleName: primaryName,
          title: rawTitle || (swapStyles.length > 1 ? `仅换画风对比（${swapStyles.length} 种画风）` : `仅换画风 · ${primaryName}`),
          content: rawText,
          tags: Array.isArray(d.tags) ? [...d.tags] : [],
          characters: [],
          observations: [],
          visionMeta: null,
          savedStyle: null,
        },
      });
    } finally {
      btnEl.disabled = false;
      btnEl.textContent = prevLabel;
      syncAnalyzeButton();
    }
  };

  styleSwapBtn = el("button", {
    type: "button",
    class: "btn btn-primary rm-style-swap-cta-btn",
    hidden: true,
    title: "免去读图等待，直接按原图比例和选定目标画风进入生图工作台",
    onClick: () => void makeStyleSwapAction(styleSwapBtn),
  }, "🎨 立即换画风出图 →");

  const preserveLayoutChk = el("input", {
    type: "checkbox",
    checked: Boolean(d.preserveLayout),
    onChange: (e) => {
      d.preserveLayout = Boolean(e.target.checked);
      invalidate();
      pulseAnchor(null, d.preserveLayout ? "seal" : "ink");
    },
  });
  const preserveLayoutRow = el("div", { class: "rm-preserve-layout-row", hidden: true },
    el("label", { class: "rm-autosave-toggle" },
      preserveLayoutChk,
      el("span", null, "🔒 保持原图宫格构图")
    ),
    el("span", { class: "muted", style: { fontSize: "11px" } }, "锁定分格比例，不打散重排")
  );

  const fidelityCard = el("div", { class: "rm-fidelity-box" },
    el("div", { class: "rm-fidelity-top" },
      el("span", { class: "rm-section-kicker" }, "复刻方式")
    ),
    fidelitySeg,
    fidelityDesc,
    styleSwapPanel,
    preserveLayoutRow,
    swapScopeRow
  );

  const multiImageRow = el("div", { class: "rm-multi-img-bar", hidden: true });
  const pageCountWrap = el("div", { class: "rm-count-wrap" }, pageCountCtrl.el);

  const link = el("input", {
    class: "input",
    placeholder: "粘贴小红书 / 抖音 / B站 / X 链接一键导入素材…",
    "aria-label": "社媒作品链接",
  });
  const ingestLinkBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      const rawUrl = link.value.trim();
      if (!rawUrl) return toast("请先粘贴作品分享链接");
      ingestLinkBtn.disabled = true;
      ingestLinkBtn.textContent = "解析中…";
      try {
        const res = await api("POST", "/api/viral/ingest-url", { url: rawUrl });
        const vId = res?.item?.id;
        if (vId) {
          const rm = await api("POST", `/api/viral/${encodeURIComponent(vId)}/open-remix`, {});
          if (rm?.note) {
            ctx.go("remix", { fromViral: vId, note: rm.note });
            toast("✓ 已导入作品素材到灵感复刻");
            return;
          }
        }
        toast("已解析文案；若该平台限制直抓图片，请在浏览器打开配合灵感捕手插件导入");
      } catch (err) {
        const xhsUrl = rawUrl.match(/https:\/\/(?:[\w-]+\.)*(?:xiaohongshu\.com|xhslink\.(?:com|cn))\/[^\s，。！）<>"'【】]+/i)?.[0];
        if (xhsUrl) {
          openURL(xhsUrl);
          toast("已在浏览器打开笔记，可点击网页上的「灵感复刻」或复制截图按 Ctrl+V 粘贴");
        } else {
          toast(err?.message || "链接解析失败，可直接截图按 Ctrl+V 粘贴");
        }
      } finally {
        ingestLinkBtn.disabled = false;
        ingestLinkBtn.textContent = "一键导入";
      }
    },
  }, "一键导入");
  link.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      ingestLinkBtn.click();
    }
  });

  const requestField = edit(d, "request", "想画什么新主题 / 改写要求", 2, () => {
    invalidate();
    syncTopicHint();
  });
  const requestLabelEl = requestField.querySelector("span");
  const requestInput = requestField.querySelector("textarea");
  const topicHint = el("div", { class: "rm-topic-hint", hidden: true });

  const syncTopicHint = () => {
    const isNote = (d.intent || "note") === "note";
    const emptyReq = !String(d.request || "").trim();
    if (isNote && d.fidelityMode === "prompt_recreate") {
      topicHint.hidden = false;
      topicHint.textContent = emptyReq
        ? "💡 当前留空：生图时不传原图，仅借原图的分格版式骨架与细节描述复现画面"
        : "💡 已填新主题：生图时不传原图，锁定原图分格版式骨架与画风，仅按新主题替换内容与文字";
    } else if (isNote && d.fidelityMode === "style_ref" && emptyReq) {
      topicHint.hidden = false;
      topicHint.textContent = "💡 当前留空：AI 将严格沿用原图题材与主角做同款变体，不会擅自跑题";
    } else if (isNote && d.fidelityMode === "inspire" && emptyReq) {
      topicHint.hidden = false;
      topicHint.textContent = "💡 自由发挥模式不传原图，建议填一句你想画的新主题以获得更佳效果";
    } else {
      topicHint.hidden = true;
    }
  };

  // Intent selector (4 primary cards + lightweight custom toggle)
  const intentBar = el("div", {
    class: "rm-intent-grid",
    role: "radiogroup",
    "aria-label": "选择复刻目标",
    dataset: { helpId: "remix.intents" },
  });
  const switchIntent = (nextIntent) => {
    const prev = d.intent || "note";
    if (prev === nextIntent) return;
    cacheCurrentIntentPlan(prev);
    d.intent = nextIntent;
    const cached = d.plansByIntent?.[nextIntent];
    if (cached && cached.plan) {
      d.plan = clonePlan(cached.plan);
      d.prevPlan = clonePlan(cached.prevPlan);
      d.planInputSig = cached.planInputSig || "";
      d.planStale = Boolean(d.planInputSig && computeDraftInputSig(d) !== d.planInputSig);
    } else {
      d.plan = null;
      d.prevPlan = null;
      d.planInputSig = "";
      d.planStale = false;
    }
    d.visionError = null;
    d.revision = (d.revision || 0) + 1;
    persistDraftToSession(d);
    syncIntentUI();
    renderPlan();
    pulseAnchor(null, "ink");
  };

  const customToggleBtn = el("button", {
    type: "button",
    class: "rm-custom-toggle-btn",
    dataset: { helpId: "remix.intent.custom" },
    onClick: () => switchIntent(d.intent === "custom" ? "note" : "custom"),
  }, "✨ 自定义组合维度…");
  const customDimBar = el("div", { class: "rm-dim-wrap" });

  const stylePreserveField = choice(d, "stylePreserve", "画风还原倾向", [
    ["faithful", "忠实还原原图画风"],
    ["tuned", "保留基因并按要求微调"],
  ], invalidate);
  const layoutCatField = choice(d, "layoutCategory", "目标图型类别", [
    ["auto", "自动判断最适合类型"],
    ["SC", "SC · 社媒封面 / 单图"],
    ["IG", "IG · 信息图 / 对比 / 清单"],
    ["SB", "SB · 漫画 / 多格分镜"],
  ], invalidate);
  const assetScopeField = choice(d, "assetScope", "提取资产范围", [
    ["auto", "自动识别全部可用资产"],
    ["character", "仅提取人物 / IP 角色"],
    ["all", "角色 + 道具 + 场景全提取"],
  ], invalidate);

  const charConsistencyField = choice(d, "characters", "角色一致性（识图后也可调整）", [
    ["auto", "自动判断（推荐）"],
    ["fixed", "强制固定主角"],
    ["off", "不固定角色"],
  ], invalidate);

  const transcriptPill = d.hasTranscript
    ? el("div", { class: "rm-transcript-pill" }, "🎙 已自动带入该视频的口播稿辅助生成图文文案")
    : null;

  const advancedSummary = el("summary", null, "更多设置（角色策略 / 链接导入 / 原笔记文字参考）");
  const noteMetaFold = el("details", { class: "rm-meta-fold", open: Boolean(d.title || d.text) },
    advancedSummary,
    el("div", { class: "col", style: { gap: "10px", paddingTop: "8px" } },
      charConsistencyField,
      el("div", { class: "rm-line" }, link, ingestLinkBtn),
      edit(d, "title", "原笔记标题", 1, invalidate),
      edit(d, "text", "原笔记描述 / 口播稿", 3, invalidate)
    )
  );

  const customCountWrap = el("div", { class: "rm-custom-count-wrap" }, customPageCountCtrl.el);
  const visionBadge = el("span", { class: "rm-vision-pill" });
  bottomNote = el("small", { class: "muted" }, "此步骤仅读图核验，不扣生图额度");

  syncVisionBadge = () => {
    const st = picker.getVisionStatus ? picker.getVisionStatus() : { supported: true, label: "✓ 支持看图", kind: "ok" };
    visionBadge.className = "rm-vision-pill is-" + (st.kind || "ok");
    visionBadge.textContent = st.label || "✓ 支持看图";
  };
  syncVisionBadge();

  syncFidelityControls = () => {
    const isNote = (d.intent || "note") === "note";
    const selCount = d.images.filter((p) => d.selected.has(p)).length;
    const fm = d.fidelityMode || "prompt_recreate";
    const fMeta = getFidelityMeta(fm);

    clear(fidelitySeg);
    FIDELITY_MODES.forEach((m) => {
      const on = m.id === fm;
      fidelitySeg.append(
        el("button", {
          type: "button",
          role: "radio",
          "aria-checked": String(on),
          dataset: { helpId: `remix.fidelity.${m.id}` },
          class: "rm-fidelity-btn" + (on ? " is-active" : ""),
          onClick: () => {
            if (d.fidelityMode === m.id) return;
            d.fidelityMode = m.id;
            invalidate();
            syncFidelityControls();
            if (!d.plan) renderPlan();
            pulseAnchor(null, m.id === "style_swap" ? "seal" : "ink");
          },
        },
          el("span", { class: "rm-fidelity-btn-title" }, `${m.icon} ${m.label}`),
          el("span", { class: "rm-fidelity-btn-sub" }, m.sub)
        )
      );
    });

    fidelityDesc.textContent = fMeta.desc;
    preserveLayoutChk.checked = Boolean(d.preserveLayout);
    preserveLayoutRow.hidden = !(isNote && fm === "style_ref");

    const isStyleSwap = Boolean(isNote && fm === "style_swap");
    const isStyleLocked = (stObj) => Boolean(stObj && !stObj.unlocked && !stObj.isMine && Number(stObj.unlockCost || 0) > 0);
    clear(styleSwapPanel);
    if (isStyleSwap) {
      styleSwapPanel.hidden = false;
      const targetObj = findStyleById(stylesList, d.targetStyle);
      const targetThumb = targetObj?.image ? resourceThumbUrl(targetObj) : "";
      const targetLabel = targetObj ? resourceName(targetObj) : (d.targetStyle ? `已选画风 (${d.targetStyle})` : "尚未选择目标画风");
      const targetCode = targetObj ? resourceDisplayCode(targetObj) : (d.targetStyle || "");
      const targetLocked = isStyleLocked(targetObj);
      const targetUnlockCost = targetLocked ? Math.max(1, Math.round(Number(targetObj.unlockCost || 1))) : 0;
      const primaryCard = el("div", { class: "rm-style-swap-card" + (d.targetStyle ? " has-style" : "") },
        el("button", {
          type: "button",
          class: "rm-style-swap-pick-area",
          title: "点击打开画风库选择或更换目标画风",
          onClick: () => openTargetStylePicker(),
        },
          targetThumb
            ? el("img", { class: "rm-style-swap-thumb", src: targetThumb, alt: targetLabel })
            : el("span", { class: "rm-style-swap-thumb is-empty", "aria-hidden": "true" }, "🎨"),
          el("div", { class: "rm-style-swap-info" },
            el("span", { class: "rm-style-swap-kicker" }, "目标画风"),
            el("div", { class: "rm-style-swap-title-row" },
              el("strong", { class: "rm-style-swap-name" }, targetLabel),
              targetCode ? el("span", { class: "rm-style-swap-code" }, targetCode) : null,
              targetLocked ? el("span", { class: "badge badge-accent", style: { fontSize: "11px" } }, `🔒 ${targetUnlockCost}积分`) : null
            )
          )
        ),
        el("div", { class: "rm-style-swap-acts" },
          targetLocked ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            title: `使用 ${targetUnlockCost} 积分解锁此画风`,
            onClick: () => {
              unlockSingleAssetWithGuide({
                code: resourceId(targetObj),
                name: targetLabel,
                kind: "style",
                unlockCost: targetUnlockCost,
                source: targetObj.source || targetObj.sourceType || "community",
              }, {
                styles: stylesList,
                actionLabel: "完成解锁",
                onUnlocked: () => {
                  syncFidelityControls();
                  if (d.plan) renderPlan();
                },
              });
            },
          }, "解锁") : null,
          el("button", {
            type: "button",
            class: "btn btn-sm" + (d.targetStyle && !targetLocked ? "" : (targetLocked ? "" : " btn-primary")),
            onClick: () => openTargetStylePicker(),
          }, d.targetStyle ? "更换画风" : "选择画风"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "随机挑一个画风试试效果",
            onClick: () => pickRandomSwapStyle(),
          }, "🎲 随机画风")
        )
      );
      styleSwapPanel.appendChild(primaryCard);

      if (selCount <= 1) {
        d.compareStyles = normalizeSwapCompareStyles(d.targetStyle, d.compareStyles);
        const totalStyles = (d.targetStyle ? 1 : 0) + d.compareStyles.length;
        const compareChips = d.compareStyles.map((stId) => {
          const stObj = findStyleById(stylesList, stId);
          const stThumb = stObj?.image ? resourceThumbUrl(stObj) : "";
          const stName = stObj ? resourceName(stObj) : stId;
          const stCode = stObj ? resourceDisplayCode(stObj) : stId;
          const chipLocked = isStyleLocked(stObj);
          const chipCost = chipLocked ? Math.max(1, Math.round(Number(stObj.unlockCost || 1))) : 0;
          return el("span", { class: "rm-style-swap-chip", title: `${stName} (${stCode})` },
            stThumb
              ? el("img", { class: "rm-style-swap-chip-thumb", src: stThumb, alt: stName })
              : el("span", { class: "rm-style-swap-chip-thumb is-empty", "aria-hidden": "true" }, "🎨"),
            el("span", { class: "rm-style-swap-chip-name" }, stName),
            chipLocked ? el("button", {
              type: "button",
              class: "badge badge-accent",
              style: { fontSize: "10.5px", cursor: "pointer", border: "none" },
              title: `需 ${chipCost} 积分，点击立即解锁`,
              onClick: (e) => {
                e.stopPropagation();
                unlockSingleAssetWithGuide({
                  code: resourceId(stObj),
                  name: stName,
                  kind: "style",
                  unlockCost: chipCost,
                  source: stObj.source || stObj.sourceType || "community",
                }, {
                  styles: stylesList,
                  actionLabel: "完成解锁",
                  onUnlocked: () => {
                    syncFidelityControls();
                    if (d.plan) renderPlan();
                  },
                });
              },
            }, `🔒 ${chipCost}积分 · 解锁`) : null,
            el("button", {
              type: "button",
              class: "rm-style-swap-chip-rm",
              "aria-label": `移除对比画风 ${stName}`,
              title: "移除此对比画风",
              onClick: () => {
                d.compareStyles = (d.compareStyles || []).filter((x) => x !== stId);
                invalidate();
                syncFidelityControls();
              },
            }, "×")
          );
        });
        const compareRow = el("div", { class: "rm-style-swap-compare" },
          el("div", { class: "rm-style-swap-compare-list" },
            ...compareChips,
            d.targetStyle && totalStyles < 4
              ? el("button", {
                  type: "button",
                  class: "rm-style-swap-add-btn",
                  title: "单张原图可同时添加最多 4 个画风一次出图对比",
                  onClick: () => openCompareStylePicker(),
                }, `＋ 加对比画风 (${totalStyles}/4)`)
              : null
          ),
          el("span", { class: "muted rm-style-swap-compare-hint" },
            d.compareStyles.length > 0
              ? `本次将用同一张原图一次生成 ${totalStyles} 个不同画风版本方便对比`
              : (d.targetStyle ? "单张原图可加选最多 4 个画风，一次出图对比效果" : "先选一个目标画风，支持单图多画风对比")
          )
        );
        styleSwapPanel.appendChild(compareRow);
      }
    } else {
      styleSwapPanel.hidden = true;
    }

    clear(swapScopeRow);
    if (isStyleSwap && selCount > 1) {
      swapScopeRow.hidden = false;
      swapScopeRow.append(
        el("span", { class: "rm-multi-img-label" }, `已选 ${selCount} 张原图：`),
        el("div", { class: "rm-seg-pills" },
          el("button", {
            type: "button",
            class: "rm-seg-pill" + (d.swapScope !== "first" ? " is-active" : ""),
            onClick: () => { d.swapScope = "all"; d.count = selCount; invalidate(); syncFidelityControls(); },
          }, `逐张换画风（${selCount} 页）`),
          el("button", {
            type: "button",
            class: "rm-seg-pill" + (d.swapScope === "first" ? " is-active" : ""),
            onClick: () => { d.swapScope = "first"; d.count = 1; invalidate(); syncFidelityControls(); },
          }, "仅换第 1 张（1 页）")
        )
      );
    } else {
      swapScopeRow.hidden = true;
    }

    if (isStyleSwap) {
      const swapStyles = getActiveSwapStyleIds(d, selCount);
      d.count = selCount === 1
        ? Math.max(1, swapStyles.length || 1)
        : (d.swapScope === "first" && selCount > 1 ? 1 : Math.max(1, Math.min(20, selCount || 1)));
      pageCountWrap.hidden = true;
    } else {
      const restored = clampRemixPageCount(d.userCount || d.count || 1, 1);
      d.count = restored;
      pageCountCtrl.sync(d.count);
      pageCountWrap.hidden = !isNote;
    }

    const showMulti = isNote && fm !== "style_swap" && selCount > 1 && d.count < selCount;
    clear(multiImageRow);
    multiImageRow.hidden = !showMulti;
    if (showMulti) {
      multiImageRow.append(
        el("span", { class: "rm-multi-img-label" }, `已选 ${selCount} 张图 → 生成 ${d.count} 页，怎么用这些图？`),
        el("div", { class: "rm-seg-pills" },
          ...MULTI_IMAGE_MODES.map((mm) => {
            const on = (d.multiImageMode || "shared_ref") === mm.id;
            return el("button", {
              type: "button",
              class: "rm-seg-pill" + (on ? " is-active" : ""),
              title: mm.hint,
              onClick: () => {
                d.multiImageMode = mm.id;
                invalidate();
                syncFidelityControls();
              },
            }, mm.label);
          })
        )
      );
    }

    if (isNote) {
      if (requestLabelEl) requestLabelEl.textContent = fMeta.reqLabel;
      if (requestInput) {
        requestInput.placeholder = fMeta.reqPlaceholder;
        requestInput.rows = 2;
      }
    }
    syncAnalyzeButton();
    syncTopicHint();
  };

  const renderCustomDims = () => {
    clear(customDimBar);
    const activeSet = new Set(d.dimensions || ["style", "layout"]);
    customDimBar.append(
      el("span", { class: "rm-dim-label" }, "勾选要从原图里复刻的维度（可多选）："),
      el("div", { class: "rm-dim-chips" },
        ...CUSTOM_DIMENSIONS.map((dm) => {
          const on = activeSet.has(dm.id);
          return el("button", {
            type: "button",
            class: "rm-dim-chip" + (on ? " is-on" : ""),
            "aria-pressed": String(on),
            onClick: () => {
              if (activeSet.has(dm.id)) {
                if (activeSet.size > 1) activeSet.delete(dm.id);
              } else {
                activeSet.add(dm.id);
              }
              d.dimensions = Array.from(activeSet);
              invalidate();
              syncIntentUI();
            },
          }, (on ? "✓ " : "") + dm.label);
        })
      )
    );
  };

  const syncIntentUI = () => {
    const cur = d.intent || "note";
    const meta = ALL_REMIX_INTENTS.find((x) => x.id === cur) || PRIMARY_REMIX_INTENTS[0];
    clear(intentBar);
    PRIMARY_REMIX_INTENTS.forEach((it) => {
      const on = it.id === cur;
      intentBar.append(
        el("button", {
          type: "button",
          role: "radio",
          "aria-checked": String(on),
          dataset: { helpId: it.id === "asset" ? "remix.extract_asset" : `remix.intent.${it.id}` },
          class: "rm-intent-card" + (on ? " is-active" : ""),
          onClick: () => switchIntent(it.id),
        },
          el("span", { class: "rm-intent-title" }, `${it.icon} ${it.label}`),
          el("span", { class: "rm-intent-sub" }, it.short)
        )
      );
    });

    const isNote = cur === "note";
    const isStyle = cur === "style";
    const isLayout = cur === "layout";
    const isAsset = cur === "asset";
    const isCustom = cur === "custom";
    const customHasCopy = isCustom && Array.isArray(d.dimensions) && d.dimensions.includes("copy");

    customToggleBtn.classList.toggle("is-active", isCustom);
    customToggleBtn.setAttribute("aria-pressed", String(isCustom));
    customToggleBtn.textContent = isCustom ? "✓ 正在使用：自定义组合维度（点击切回）" : "✨ 自定义组合维度…";

    customDimBar.hidden = !isCustom;
    if (isCustom) renderCustomDims();

    fidelityCard.hidden = !isNote;
    pageCountWrap.hidden = !isNote;
    charConsistencyField.hidden = !isNote;
    advancedSummary.textContent = isNote ? "更多设置（角色策略 / 链接导入 / 原笔记文字参考）" : "作品链接导入与文字参考（可选）";

    stylePreserveField.hidden = !isStyle;
    layoutCatField.hidden = !isLayout;
    assetScopeField.hidden = !isAsset;

    customCountWrap.hidden = !customHasCopy;
    if (customHasCopy) {
      customPageCountCtrl.sync(d.count || 1);
    }

    if (!isNote) {
      if (requestLabelEl) requestLabelEl.textContent = "补充要求（可选）";
      if (requestInput) requestInput.placeholder = meta.placeholder;
    }
    syncFidelityControls();
    syncAnalyzeButton();
  };

  const visionBar = el("div", { class: "rm-vision-bar" },
    el("div", { class: "rm-vision-bar-left" },
      el("span", { class: "rm-vision-label" }, "识图引擎"),
      picker.el
    ),
    visionBadge
  );

  const ecomCardHost = el("div", { class: "rx-ecom-host" });
  const renderProductMetaCard = () => {
    clear(ecomCardHost);
    const pm = d.productMeta;
    if (!pm) {
      ecomCardHost.hidden = true;
      return;
    }
    ecomCardHost.hidden = false;
    const plat = ecomPlatformLabel(pm.platform);
    const priceText = formatEcomPrice(pm.price, pm.currency);
    const idLabel = pm.asin ? "ASIN" : (pm.itemId ? "ID" : "");
    const idVal = pm.asin || pm.itemId || "";
    const shopOrBrand = pm.brand || pm.shopName || "";
    const mainCount = Number(pm.mainCount || pm.mainImages?.length || 0);
    const skuCount = Number(pm.skuCount || pm.skuImages?.length || 0);
    const detailCount = Number(pm.detailCount || pm.detailImages?.length || 0);
    const complianceHints = getEcomComplianceHints(pm, d.title);
    const collapsed = Boolean(d.ecomCollapsed);

    const idCopyBtn = idVal
      ? el("button", {
          type: "button",
          class: "rx-ecom-id-btn",
          title: `复制 ${idLabel}：${idVal}`,
          onClick: async () => {
            const ok = await copyText(idVal);
            toast(ok ? `已复制 ${idLabel}：${idVal}` : "复制失败");
          },
        }, `${idLabel}: ${idVal}`)
      : null;

    const toggleBtn = el("button", {
      type: "button",
      class: "rx-ecom-toggle",
      "aria-expanded": String(!collapsed),
      onClick: () => {
        d.ecomCollapsed = !d.ecomCollapsed;
        persistDraftToSession(d);
        renderProductMetaCard();
      },
    }, collapsed ? "展开详情 ▾" : "收起 ▴");

    const headRow = el("div", { class: "rx-ecom-head" },
      el("div", { class: "rx-ecom-head-left" },
        el("span", { class: `rx-ecom-badge is-${plat.key}` }, plat.label),
        shopOrBrand ? el("span", { class: "rx-ecom-brand", title: shopOrBrand }, shopOrBrand) : null,
        priceText ? el("span", { class: "rx-ecom-price" }, priceText) : null,
        pm.rating ? el("span", { class: "rx-ecom-rating" }, `★ ${pm.rating}${pm.reviewCount ? ` (${pm.reviewCount})` : ""}`) : null,
        idCopyBtn
      ),
      toggleBtn
    );

    const countParts = [`主图 ${mainCount} 张`];
    if (skuCount > 0) countParts.push(`SKU 图 ${skuCount} 张`);
    countParts.push(`详情/A+ ${detailCount} 张`);
    const countsChip = el("span", { class: "rx-ecom-counts" }, countParts.join(" · "));
    const complianceNodes = complianceHints.map((h) =>
      el("span", { class: "rx-ecom-compliance" + (h.warn ? " is-warn" : " is-ok") }, h.text)
    );
    const metaRow = el("div", { class: "rx-ecom-meta-row" }, countsChip, ...complianceNodes);

    const handoffBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary rx-ecom-handoff-btn",
      onClick: () => {
        const selectedPaths = d.images.filter((p) => d.selected.has(p));
        const hasSelection = selectedPaths.length > 0;
        const pool = hasSelection ? selectedPaths : d.images;
        let refPaths;
        const canBalanceSku =
          pool.length > 6 &&
          skuCount > 0 &&
          mainCount > 0 &&
          d.images.length === mainCount + skuCount + detailCount;
        if (canBalanceSku) {
          const filterBucket = (arr) => (hasSelection ? arr.filter((p) => d.selected.has(p)) : arr);
          const mainBucket = filterBucket(d.images.slice(0, mainCount));
          const skuBucket = filterBucket(d.images.slice(mainCount, mainCount + skuCount));
          const detailBucket = filterBucket(d.images.slice(mainCount + skuCount));
          const picked = [];
          const seen = new Set();
          const pushSlice = (arr, limit) => {
            for (const p of arr) {
              if (picked.length >= 6 || limit <= 0) break;
              if (p && !seen.has(p)) {
                seen.add(p);
                picked.push(p);
                limit--;
              }
            }
          };
          pushSlice(mainBucket, 3);
          pushSlice(skuBucket, 2);
          pushSlice(detailBucket, 1);
          pushSlice(pool, 6 - picked.length);
          refPaths = picked;
        } else {
          refPaths = pool.slice(0, 6);
        }
        const payload = {
          version: 1,
          presetId: "ecommerce_batch",
          platform: pm.platform || "",
          title: pm.title || d.title || "",
          brand: pm.brand || pm.shopName || "",
          price: pm.price || "",
          currency: pm.currency || "",
          bullets: Array.isArray(pm.bullets) ? pm.bullets.slice(0, 12) : [],
          specs: Array.isArray(pm.specs) ? pm.specs.slice(0, 20) : [],
          variants: Array.isArray(pm.variants) ? pm.variants.slice(0, 20) : [],
          mainImages: Array.isArray(pm.mainImages) ? pm.mainImages.slice(0, 12) : [],
          skuImages: Array.isArray(pm.skuImages) ? pm.skuImages.slice(0, 12) : [],
          detailImages: Array.isArray(pm.detailImages) ? pm.detailImages.slice(0, 12) : [],
          refPaths,
          sourceUrl: String(d.sourceUrl || "").trim(),
          mainCount,
          skuCount,
          detailCount,
          createdAt: Date.now(),
        };
        try {
          sessionStorage.setItem(ECOM_HANDOFF_STORAGE_KEY, JSON.stringify(payload));
        } catch (err) {
          toast("写入电商套图交接数据失败：" + (err?.message || "存储空间不足"));
          return;
        }
        ctx.go("canvas");
      },
    }, "🎨 一键转为电商套图");

    const footRow = el("div", { class: "rx-ecom-foot" },
      el("span", { class: "rx-ecom-foot-hint muted" }, "将带入标题、卖点与最多 6 张参考图到电商画布"),
      handoffBtn
    );

    const hasDetailBody = Boolean(
      pm.title ||
      (Array.isArray(pm.bullets) && pm.bullets.length) ||
      (Array.isArray(pm.specs) && pm.specs.length) ||
      (Array.isArray(pm.variants) && pm.variants.length)
    );
    const bodyEl = hasDetailBody
      ? el("div", { class: "rx-ecom-body", hidden: collapsed },
          pm.title ? el("div", { class: "rx-ecom-title" }, pm.title) : null,
          Array.isArray(pm.bullets) && pm.bullets.length
            ? el("div", { class: "rx-ecom-section" },
                el("span", { class: "rx-ecom-section-label" }, `五点卖点（${pm.bullets.length}）`),
                el("ul", { class: "rx-ecom-bullets" },
                  ...pm.bullets.map((b) => el("li", null, b))
                )
              )
            : null,
          Array.isArray(pm.variants) && pm.variants.length
            ? el("div", { class: "rx-ecom-section" },
                el("span", { class: "rx-ecom-section-label" }, `SKU 规格（${pm.variants.length}）`),
                el("div", { class: "rx-ecom-variants" },
                  ...pm.variants.map((v) => el("span", { class: "rx-ecom-variant-pill" }, v))
                )
              )
            : null,
          Array.isArray(pm.specs) && pm.specs.length
            ? el("div", { class: "rx-ecom-section" },
                el("span", { class: "rx-ecom-section-label" }, `参数规格（${pm.specs.length}）`),
                el("ul", { class: "rx-ecom-specs" },
                  ...pm.specs.map((s) => el("li", null, s))
                )
              )
            : null
        )
      : null;

    const card = el("section", { class: "rx-ecom-card", "aria-label": "商品信息摘要" },
      headRow,
      metaRow,
      bodyEl,
      footRow
    );
    ecomCardHost.appendChild(card);
  };

  const mediaHeadActs = el("div", { class: "row rm-media-head-acts", style: { gap: "6px", alignItems: "center" }, hidden: true },
    el("button", { type: "button", class: "btn btn-sm", onClick: () => input.click() }, "＋ 添加图片"),
    el("button", { type: "button", class: "btn btn-sm", title: "导入本地视频进行手动或自动等距截帧", onClick: () => videoInput.click() }, "🎬 视频截帧")
  );

  const step1LinkInput = el("input", {
    class: "input input-sm",
    placeholder: "或粘贴小红书 / 抖音 / B站 / X 作品链接导入素材…",
    "aria-label": "粘贴社媒作品链接导入",
  });
  step1LinkInput.addEventListener("input", () => {
    link.value = step1LinkInput.value;
  });
  step1LinkInput.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      link.value = step1LinkInput.value;
      ingestLinkBtn.click();
    }
  });
  const step1LinkBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      link.value = step1LinkInput.value;
      ingestLinkBtn.click();
    },
  }, "链接导入");
  const step1LinkRow = el("div", { class: "rm-step1-link-row" }, step1LinkInput, step1LinkBtn);

  const step2ParamsWrap = el("div", { class: "rm-step2-params", hidden: true },
    el("div", { class: "rm-intent-section" },
      el("span", { class: "rm-section-kicker" }, "你想从这些参考图里复刻什么？"),
      intentBar,
      customToggleBtn,
      customDimBar
    ),
    fidelityCard,
    pageCountWrap,
    multiImageRow,
    requestField,
    topicHint,
    stylePreserveField,
    layoutCatField,
    assetScopeField,
    customCountWrap,
    noteMetaFold
  );

  syncProgressiveDisclosure = () => {
    const hasImgs = d.images.length > 0;
    const isPendingYouTube = !d.videoSrc && d.platform === "youtube" && Boolean(d.sourceUrl);
    const hasVideo = Boolean(d.videoSrc) || isPendingYouTube;
    const hasAnyMedia = hasImgs || hasVideo;
    // Deduplicate: hide top-right add/video pair while emptyDropzone already shows the primary pair
    mediaHeadActs.hidden = !hasAnyMedia;
    step1LinkRow.hidden = hasAnyMedia;
    // Two-step progressive disclosure: reveal 5-dimension & 4-mode controls as soon as >=1 image is loaded
    step2ParamsWrap.hidden = !hasImgs;
    leftStickyFoot.hidden = !hasImgs;
    left.classList.toggle("is-step1-empty", !hasImgs);
  };

  leftFields.append(
    input,
    videoInput,
    el("div", { class: "rm-line rm-media-head", style: { justifyContent: "space-between", gap: "8px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "baseline" } },
        el("h2", null, "原始素材"),
        counter
      ),
      mediaHeadActs
    ),
    ecomCardHost,
    videoHost,
    emptyDropzone,
    step1LinkRow,
    grid,
    mediaHintEl,
    ...(transcriptPill ? [transcriptPill] : []),
    step2ParamsWrap
  );

  leftStickyFoot.append(
    visionBar,
    el("div", { class: "rm-left-cta-row" }, styleSwapBtn, analyze),
    el("div", { class: "rm-left-foot-meta" }, bottomNote, status)
  );

  syncIntentUI();
  saveViralBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: `将当前原图、标题/正文描述、社媒互动数据及读图拆解持久保存到本地「爆款」库（${SAVE_SHORTCUT_HINT}）`,
    onClick: () => void saveCurrentToViral(),
  }, d.savedViralId ? "✓ 已收藏到爆款库" : "🔥 收藏到爆款库");

  registerSaveShortcut({
    id: "remix-viral",
    element: page,
    priority: 10,
    when: () => !document.querySelector("dialog[open]"),
    onSave: () => saveCurrentToViral({ silent: false }),
  });

  const autoSaveViralChk = el("input", {
    type: "checkbox",
    checked: getAutoSaveViralPref(),
    onChange: (e) => {
      setAutoSaveViralPref(Boolean(e.target.checked));
      pulseAnchor(null, e.target.checked ? "ink" : "muted");
    },
  });

  const mInfo = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
  const metricBadges = [];
  if (d.authorName) metricBadges.push(el("span", { class: "vr-metric-chip" }, `@${d.authorName}`));
  if (mInfo.likes) metricBadges.push(el("span", { class: "vr-metric-chip" }, `♥ ${fmtRemixMetric(mInfo.likes)}`));
  if (mInfo.collects) metricBadges.push(el("span", { class: "vr-metric-chip" }, `★ ${fmtRemixMetric(mInfo.collects)}`));
  if (mInfo.comments) metricBadges.push(el("span", { class: "vr-metric-chip" }, `💬 ${fmtRemixMetric(mInfo.comments)}`));
  if (d.sourceUrl) {
    metricBadges.push(el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: () => openURL(d.sourceUrl) }, "原笔记 ↗"));
  }
  const socialBar = metricBadges.length
    ? el("div", { class: "row rm-viral-meta-bar", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "已带入社媒数据："),
        ...metricBadges
      )
    : null;

  page.append(
    el("div", { class: "rm-line rm-top" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        button("← 返回生图", () => ctx.go("create")),
        el("h1", null, "灵感复刻"),
        button("清空并重新开始", () => {
          destroyActiveLoader();
          disposeMountedWorkbenches();
          try { sessionStorage.removeItem(REMIX_DRAFT_STORAGE_KEY); } catch {}
          ctx.go("remix", { fresh: true });
        })
      ),
      el("div", { class: "rm-top-right" },
        el("label", { class: "rm-autosave-toggle" }, autoSaveViralChk, el("span", null, "复刻时顺便收藏")),
        saveViralBtn,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("viral") }, "查看爆款库 →")
      )
    ),
    ...(socialBar ? [socialBar] : []),
    el("div", { class: "rm-columns" }, left, right)
  );
  renderProductMetaCard();
  renderVideoWorkbench();
  renderImages();
  renderPlan();
}
