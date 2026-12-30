import {
  api,
  clear,
  closeModal,
  confirmModal,
  el,
  imgCacheKey,
  inkFeedback,
  isLoggedIn,
  localImg,
  money,
  onEvent,
  packImg,
  showModal,
  toast,
} from "../api.js";
import {
  maybeHandleGenerationPermissionError,
  parseEconomy,
  preflightGeneratePermissions,
} from "../economy.js";
import { saveImageFile } from "../image-context-menu.js";
import { openMediaLightbox } from "../lightbox.js";
import { openPublishModal } from "./publish-modal.js";
import {
  openResourceDialog,
  readModelPref,
  resourceId,
  resourceName,
  writeModelPref,
} from "./studio-controls.js";

const STARTER_THEMES = [
  "秋日窗边打盹的橘猫书房",
  "雨夜赛博霓虹街角咖啡店",
  "宫崎骏感夏日云海列车",
  "极简北欧雪山晨雾湖面",
  "春日樱花古镇青石板清晨",
];

const SAMPLE_RATIOS = [
  { id: "16:9", label: "16:9 横屏" },
  { id: "3:4", label: "3:4 竖屏" },
  { id: "1:1", label: "1:1 方形" },
];

const SAMPLE_COUNTS = [
  { value: 1, label: "1 张" },
  { value: 2, label: "2 张" },
  { value: 4, label: "4 张" },
];

const SAMPLE_RESOLUTIONS = [
  { id: "1k", label: "1K（省额度）" },
  { id: "2k", label: "2K" },
];

const FINAL_RESOLUTIONS = [
  { id: "1k", label: "1K（免额）" },
  { id: "2k", label: "2K（高清）" },
  { id: "4k", label: "4K（超清原图）" },
];

const MOCKUP_ASPECTS = [
  { id: "4:3", label: "4:3 通用" },
  { id: "3:4", label: "3:4 小红书封面" },
  { id: "16:9", label: "16:9 宽屏" },
];

const MOCKUP_BACKDROPS = [
  { id: "auto", label: "自动主色" },
  { id: "light", label: "柔和浅底" },
  { id: "dark", label: "深邃暗底" },
];

const DEVICE_RATIO_OPTIONS = {
  pc: ["16:9", "21:9", "3:2"],
  laptop: ["3:2", "16:9", "4:3"],
  pad: ["4:3", "3:4", "16:9"],
  phone: ["9:16", "3:4"],
  watch: ["4:5", "1:1"],
  custom: ["16:9", "9:16", "3:4", "1:1"],
};

const VALID_MOCKUP_DEVICES = new Set(["pc", "laptop", "pad", "phone", "watch"]);

const WALLPAPER_REF_NOTE =
  "严格沿用此定稿样图的画风、主色调、光影与核心元素，按目标设备屏幕比例自然重绘延展构图，禁止变形拉伸，画面中严禁出现设备边框、文字或水印";

export const WALLPAPER_PACK_PRESETS = [
  {
    id: "classic",
    label: "经典五件套",
    desc: "台式宽屏 + 笔记本 + 平板 Pad + 手机 + 手表",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "台式宽屏",
        ratio: "16:9",
        enabled: true,
        custom: false,
        hint: "横屏大视野全景延展构图，左右舒展平衡，适合桌面宽屏壁纸",
      },
      {
        id: "laptop",
        device: "laptop",
        icon: "💻",
        label: "笔记本",
        ratio: "3:2",
        enabled: true,
        custom: false,
        hint: "3:2 均衡构图，底部预留清爽 Dock 呼吸空间，主体清晰舒展",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        enabled: true,
        custom: false,
        hint: "4:3 均衡构图，主体稳定居中偏下，适配平板桌面与分屏视野",
      },
      {
        id: "phone",
        device: "phone",
        icon: "📱",
        label: "手机",
        ratio: "9:16",
        enabled: true,
        custom: false,
        hint: "竖屏构图，顶部 22% 留出干净天空或纯背景作为锁屏时钟区，主体位于画面中下部",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "4:5",
        enabled: true,
        custom: false,
        hint: "表盘极简微距构图，核心视觉主体居中突出，边缘干净低干扰",
      },
    ],
  },
  {
    id: "creator",
    label: "博主五件套",
    desc: "PC 桌面 + 手机锁屏 + 手机主屏 + 平板 Pad + 手表",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "PC 桌面",
        ratio: "16:9",
        enabled: true,
        custom: false,
        hint: "横屏大视野桌面壁纸，左侧略留简洁呼吸空间方便摆放图标",
      },
      {
        id: "phone_lock",
        device: "phone",
        icon: "🔒",
        label: "手机锁屏",
        ratio: "9:16",
        enabled: true,
        custom: false,
        hint: "手机锁屏壁纸，顶部 25% 保持干净留白便于清晰展示时间日期，核心主体位于中下部",
      },
      {
        id: "phone_home",
        device: "phone",
        icon: "📱",
        label: "手机主屏",
        ratio: "9:16",
        enabled: true,
        custom: false,
        hint: "手机主屏壁纸，整体极简通透留白充足，低对比不抢眼，方便摆放应用图标",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        enabled: true,
        custom: false,
        hint: "平板桌面均衡构图，边缘干净，横竖展示俱佳",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "4:5",
        enabled: true,
        custom: false,
        hint: "表盘极简居中构图，提炼最具代表性的核心元素，边缘干净清爽",
      },
    ],
  },
  {
    id: "ultrawide",
    label: "带鱼屏五件套",
    desc: "PC 桌面 + 带鱼屏 21:9 + 平板 Pad + 手机 + 手表 1:1",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "PC 桌面",
        ratio: "16:9",
        enabled: true,
        custom: false,
        hint: "标准 16:9 宽屏桌面延展构图，画面完整舒展",
      },
      {
        id: "ultrawide",
        device: "pc",
        icon: "🎞️",
        label: "带鱼屏",
        ratio: "21:9",
        enabled: true,
        custom: false,
        hint: "21:9 超宽电影画幅全景横向延展，左右自然拓展景深与环境氛围，严禁拉伸变形",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        enabled: true,
        custom: false,
        hint: "4:3 均衡构图，主体稳定完整",
      },
      {
        id: "phone",
        device: "phone",
        icon: "📱",
        label: "手机",
        ratio: "9:16",
        enabled: true,
        custom: false,
        hint: "竖屏 9:16 构图，顶部 22% 干净留白供锁屏时钟使用，主体位于中下部",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "1:1",
        enabled: true,
        custom: false,
        hint: "1:1 方形表盘极简居中构图，聚焦单一核心视觉元素，四周干净",
      },
    ],
  },
];

function normalizeResolutionTier(raw = "2k") {
  const s = String(raw || "2k").trim().toLowerCase();
  if (s === "1k" || s === "2k" || s === "4k") return s;
  return "2k";
}

function inferMockupDevice(slot) {
  const explicit = String(slot?.device || "").trim().toLowerCase();
  if (VALID_MOCKUP_DEVICES.has(explicit)) return explicit;
  const ratio = String(slot?.ratio || "").trim();
  if (ratio === "9:16") return "phone";
  if (ratio === "4:5" || ratio === "1:1") return "watch";
  if (ratio === "3:2") return "laptop";
  if (ratio === "4:3" || ratio === "3:4") return "pad";
  return "pc";
}

function sanitizeFileToken(raw = "", fallback = "wallpaper") {
  const clean = String(raw || "")
    .trim()
    .replace(/[\\/:*?"<>|\s]+/g, "_")
    .replace(/_+/g, "_")
    .replace(/^_+|_+$/g, "");
  return clean ? clean.slice(0, 48) : fallback;
}

/**
 * Resolves exact export pixel dimensions for a wallpaper slot and resolution tier ("1k"|"2k"|"4k").
 */
export function buildWallpaperTargetPixels(slotOrRatio, resolution = "2k") {
  const tier = normalizeResolutionTier(resolution);
  const isObj = slotOrRatio && typeof slotOrRatio === "object";
  const device = isObj ? String(slotOrRatio.device || "").trim().toLowerCase() : "";
  const id = isObj ? String(slotOrRatio.id || "").trim().toLowerCase() : "";
  const ratio = isObj
    ? String(slotOrRatio.ratio || "").trim()
    : String(slotOrRatio || "16:9").trim();

  const table = {
    "16:9": { "4k": [3840, 2160], "2k": [2560, 1440], "1k": [1920, 1080] },
    "21:9": { "4k": [3440, 1440], "2k": [3440, 1440], "1k": [2560, 1080] },
    "3:2": { "4k": [2880, 1800], "2k": [2560, 1600], "1k": [1920, 1200] },
    "4:3": { "4k": [2732, 2048], "2k": [2048, 1536], "1k": [1600, 1200] },
    "3:4": { "4k": [2048, 2732], "2k": [1536, 2048], "1k": [1200, 1600] },
    "9:16": { "4k": [1290, 2796], "2k": [1170, 2532], "1k": [1080, 1920] },
    "4:5": { "4k": [1024, 1280], "2k": [820, 1004], "1k": [410, 502] },
    "1:1":
      device === "watch" || id.includes("watch")
        ? { "4k": [1024, 1024], "2k": [1024, 1024], "1k": [512, 512] }
        : { "4k": [2048, 2048], "2k": [1440, 1440], "1k": [1024, 1024] },
  };

  if (table[ratio]) {
    const [width, height] = table[ratio][tier];
    return { width, height, label: `${width}×${height}` };
  }

  // Device-name fallback when caller passes "pc"/"laptop"/"pad"/"phone"/"watch" directly
  const byDevice = {
    pc: "16:9",
    ultrawide: "21:9",
    laptop: "3:2",
    pad: "4:3",
    phone: "9:16",
    watch: "4:5",
  };
  const mappedRatio = byDevice[ratio.toLowerCase()] || byDevice[device];
  if (mappedRatio && table[mappedRatio]) {
    const [width, height] = table[mappedRatio][tier];
    return { width, height, label: `${width}×${height}` };
  }

  // Generic W:H ratio calculation
  const parts = ratio.split(":").map(Number);
  if (parts.length === 2 && parts[0] > 0 && parts[1] > 0) {
    const longEdge = tier === "4k" ? 3200 : tier === "2k" ? 2048 : 1280;
    if (parts[0] >= parts[1]) {
      const width = longEdge;
      const height = Math.max(256, Math.round((longEdge * parts[1]) / parts[0]));
      return { width, height, label: `${width}×${height}` };
    }
    const height = longEdge;
    const width = Math.max(256, Math.round((longEdge * parts[0]) / parts[1]));
    return { width, height, label: `${width}×${height}` };
  }

  const [width, height] = table["16:9"][tier];
  return { width, height, label: `${width}×${height}` };
}

function defaultCompositionHint(slot) {
  if (slot?.hint && String(slot.hint).trim()) return String(slot.hint).trim();
  const dev = inferMockupDevice(slot);
  if (dev === "phone") return "竖屏构图，顶部 22% 留出干净背景作为锁屏时钟区，主体位于中下部";
  if (dev === "watch") return "表盘极简居中构图，核心视觉元素突出，边缘干净无杂乱细节";
  if (dev === "laptop") return "均衡桌面构图，底部略留 Dock 呼吸空间";
  if (dev === "pad") return "均衡完整构图，横竖浏览俱佳";
  return "宽屏全景自然延展构图，四周舒展大气";
}

/**
 * Builds the `POST /api/generate` request payload for batch 5-device wallpaper generation
 * (or single-device redraw when passed a 1-element `slots` array).
 */
export function buildWallpaperBatchGeneratePayload({
  suiteName = "壁纸五件套",
  theme = "",
  style = "",
  modelRef = "",
  resolution = "2k",
  masterImagePath = "",
  slots = [],
  groupId = "",
  confirmed = false,
} = {}) {
  const cleanSuiteName = String(suiteName || "壁纸五件套").trim() || "壁纸五件套";
  const cleanTheme = String(theme || "").trim();
  const cleanStyle = String(style || "").trim();
  const cleanMaster = String(masterImagePath || "").trim();
  const effRes = normalizeResolutionTier(resolution);
  const activeSlots = (Array.isArray(slots) ? slots : []).filter((s) => s && s.enabled !== false);

  const items = activeSlots.map((slot, idx) => {
    const label = String(slot.label || `设备${idx + 1}`).trim();
    const ratio = String(slot.ratio || "16:9").trim();
    const directive = defaultCompositionHint(slot);
    const topicParts = [
      cleanTheme ? `壁纸画面主题：${cleanTheme}` : "高清艺术壁纸延展重绘",
      `适配终端：${label}（${ratio}）`,
      `构图要求：${directive}`,
      "纯净壁纸画面，严禁出现任何文字、水印、LOGO、时间数字或设备屏幕边框",
    ];
    const ratioSlug = ratio.replace(":", "x");
    const fileName = `${String(idx + 1).padStart(2, "0")}_${sanitizeFileToken(label, `device_${idx + 1}`)}_${ratioSlug}`;
    const item = {
      theme: topicParts.join("；"),
      style: cleanStyle,
      layout: "",
      ratio,
      mode: "pure-image",
      suppressGraphicTextSuffix: true,
      fileName,
      slotIndex: idx,
      refs: cleanMaster ? [cleanMaster] : [],
      refSpecs: cleanMaster
        ? [
            {
              path: cleanMaster,
              localPath: cleanMaster,
              role: "画风质感",
              label: "定稿主图",
              fidelity: "high",
              note: WALLPAPER_REF_NOTE,
            },
          ]
        : [],
    };
    return item;
  });

  const payload = {
    mode: items.length > 1 ? "series" : "single",
    title: cleanSuiteName,
    originalRequest: cleanTheme || cleanSuiteName,
    modelRef: String(modelRef || "").trim(),
    resolution: effRes,
    quality: "standard",
    directPrompt: false,
    suppressGraphicTextSuffix: true,
    items,
  };
  if (groupId) payload.groupId = String(groupId);
  if (confirmed) payload.confirmed = true;
  return payload;
}

/**
 * Builds the `POST /api/wallpaper/mockup` payload matching the backend Go contract.
 */
export function buildWallpaperMockupPayload(state = {}) {
  const aspectRaw = String(state.mockupAspect || "4:3").trim();
  const aspect = aspectRaw === "3:4" || aspectRaw === "16:9" ? aspectRaw : "4:3";
  const backdropRaw = String(state.mockupBackdrop || "auto").trim();
  const backdrop = backdropRaw === "light" || backdropRaw === "dark" ? backdropRaw : "auto";
  const masterImagePath = String(state.masterImagePath || "").trim();
  const rawSlots = Array.isArray(state.slots) ? state.slots : [];

  const slots = rawSlots
    .filter((s) => s && s.enabled !== false && (String(s.imagePath || "").trim() || String(s.remoteUrl || "").trim()))
    .map((s) => ({
      id: String(s.id || "").trim(),
      device: inferMockupDevice(s),
      label: String(s.label || "").trim(),
      imagePath: String(s.imagePath || "").trim(),
      remoteUrl: String(s.remoteUrl || "").trim(),
    }));

  return {
    suiteId: String(state.docId || state.suiteId || "draft").trim() || "draft",
    title: String(state.suiteName || "壁纸五件套").trim() || "壁纸五件套",
    aspect,
    backdrop,
    masterImagePath,
    slots,
  };
}

/**
 * Builds the `POST /api/wallpaper/export` payload matching the backend Go contract.
 */
export function buildWallpaperExportPayload(state = {}, opts = {}) {
  const rawMode = String(opts.mode || "zip").trim();
  const mode = rawMode === "pick_dir" || rawMode === "downloads" ? rawMode : "zip";
  const resolution = normalizeResolutionTier(state.finalResolution || "2k");
  const rawSlots = Array.isArray(state.slots) ? state.slots : [];

  const items = rawSlots
    .filter((s) => s && s.enabled !== false && (String(s.imagePath || "").trim() || String(s.remoteUrl || "").trim()))
    .map((s) => {
      const px = buildWallpaperTargetPixels(s, resolution);
      return {
        id: String(s.id || "").trim(),
        label: String(s.label || "").trim(),
        imagePath: String(s.imagePath || "").trim(),
        remoteUrl: String(s.remoteUrl || "").trim(),
        targetWidth: px.width,
        targetHeight: px.height,
      };
    });

  return {
    suiteName: String(state.suiteName || "壁纸五件套").trim() || "壁纸五件套",
    mode,
    exactResize: opts.exactResize !== undefined ? Boolean(opts.exactResize) : state.exactResize !== false,
    includeMockup: opts.includeMockup !== undefined ? Boolean(opts.includeMockup) : state.includeMockup !== false,
    mockupPath: String(state.mockupPath || "").trim(),
    aiMockupPath: String(state.aiMockupPath || "").trim(),
    reveal: opts.reveal !== undefined ? Boolean(opts.reveal) : mode === "pick_dir",
    items,
  };
}

/**
 * Builds a clean reusable wallpaper template document for `PUT /api/docs/wallpaper_template/{id}`.
 */
export function buildWallpaperTemplateDoc(state = {}, name = "") {
  const cleanName = String(name || state.activeTemplateName || state.suiteName || "我的壁纸模板").trim() || "我的壁纸模板";
  const rawSlots = Array.isArray(state.slots) ? state.slots : [];
  return {
    name: cleanName,
    data: {
      version: 1,
      packPresetId: String(state.packPresetId || "classic").trim() || "classic",
      style: String(state.style || "").trim(),
      sampleRatio: String(state.sampleRatio || "16:9").trim() || "16:9",
      sampleCount: Math.max(1, Math.min(4, Number(state.sampleCount) || 2)),
      sampleResolution: normalizeResolutionTier(state.sampleResolution || "1k"),
      finalResolution: normalizeResolutionTier(state.finalResolution || "2k"),
      mockupAspect: String(state.mockupAspect || "4:3").trim() || "4:3",
      mockupBackdrop: String(state.mockupBackdrop || "auto").trim() || "auto",
      exactResize: state.exactResize !== false,
      includeMockup: state.includeMockup !== false,
      slots: rawSlots.map((s, idx) => ({
        id: String(s.id || `slot_${idx + 1}`).trim(),
        device: inferMockupDevice(s),
        icon: String(s.icon || "🖼️"),
        label: String(s.label || `设备 ${idx + 1}`).trim(),
        ratio: String(s.ratio || "16:9").trim(),
        enabled: s.enabled !== false,
        custom: Boolean(s.custom),
        hint: String(s.hint || "").trim(),
      })),
    },
  };
}

/**
 * Applies a saved `wallpaper_template` doc onto current suite state while preserving
 * the user's current theme, master image, samples, and matching generated slot outputs.
 */
export function applyWallpaperTemplateDoc(state = {}, doc = null) {
  if (!doc || typeof doc !== "object") return { ...state };
  let parsed = doc.data;
  if (typeof parsed === "string") {
    try {
      parsed = JSON.parse(parsed);
    } catch {
      parsed = {};
    }
  }
  const d = parsed && typeof parsed === "object" ? parsed : {};
  const existingById = new Map(
    (Array.isArray(state.slots) ? state.slots : []).map((s) => [String(s.id || ""), s])
  );
  const templateSlots = Array.isArray(d.slots) && d.slots.length
    ? d.slots.map((ts, idx) => {
        const sid = String(ts.id || `slot_${idx + 1}`).trim();
        const prev = existingById.get(sid);
        return {
          id: sid,
          device: inferMockupDevice(ts),
          icon: String(ts.icon || prev?.icon || "🖼️"),
          label: String(ts.label || `设备 ${idx + 1}`).trim(),
          ratio: String(ts.ratio || "16:9").trim(),
          enabled: ts.enabled !== false,
          custom: Boolean(ts.custom),
          hint: String(ts.hint || "").trim(),
          status: prev?.status || "idle",
          imageId: prev?.imageId || "",
          runId: prev?.runId || "",
          imagePath: prev?.imagePath || "",
          thumbPath: prev?.thumbPath || "",
          remoteUrl: prev?.remoteUrl || "",
          error: prev?.error || "",
        };
      })
    : (Array.isArray(state.slots) ? state.slots : clonePresetSlots("classic"));

  return {
    ...state,
    packPresetId: String(d.packPresetId || state.packPresetId || "classic"),
    style: d.style !== undefined ? String(d.style || "").trim() : String(state.style || ""),
    sampleRatio: d.sampleRatio || state.sampleRatio || "16:9",
    sampleCount: d.sampleCount ? Math.max(1, Math.min(4, Number(d.sampleCount) || 2)) : (state.sampleCount || 2),
    sampleResolution: d.sampleResolution ? normalizeResolutionTier(d.sampleResolution) : (state.sampleResolution || "1k"),
    finalResolution: d.finalResolution ? normalizeResolutionTier(d.finalResolution) : (state.finalResolution || "2k"),
    mockupAspect: d.mockupAspect || state.mockupAspect || "4:3",
    mockupBackdrop: d.mockupBackdrop || state.mockupBackdrop || "auto",
    exactResize: d.exactResize !== undefined ? Boolean(d.exactResize) : state.exactResize !== false,
    includeMockup: d.includeMockup !== undefined ? Boolean(d.includeMockup) : state.includeMockup !== false,
    slots: templateSlots,
    activeTemplateId: String(doc.id || ""),
    activeTemplateName: String(doc.name || "自定义模板").trim() || "自定义模板",
  };
}

function clonePresetSlots(presetId = "classic") {
  const preset = WALLPAPER_PACK_PRESETS.find((p) => p.id === presetId) || WALLPAPER_PACK_PRESETS[0];
  return preset.slots.map((s) => ({
    ...s,
    status: "idle",
    imageId: "",
    runId: "",
    imagePath: "",
    thumbPath: "",
    remoteUrl: "",
    error: "",
  }));
}

/**
 * Formats an N-image quote badge cleanly even when the remote site quote endpoint
 * prices a single unit item (quotedCount < count) (#994).
 */
export function formatWallpaperQuoteLabel(quoteRes, { count = 1, resolution = "2k", economy = null, modelRef = "" } = {}) {
  const n = Math.max(1, Math.round(Number(count) || 1));
  const resKey = normalizeResolutionTier(resolution).toUpperCase();
  if (!quoteRes || typeof quoteRes !== "object") {
    return { text: `${n} 张 · ${resKey}`, isFree: false };
  }
  if (quoteRes.source === "provider") {
    const total = Number(quoteRes.totalCents || 0);
    return {
      text: total > 0 ? `自有接口 · 预计 ${money(total)}` : "自有接口直连",
      isFree: false,
    };
  }

  let raw = quoteRes.raw;
  if (typeof raw === "string") {
    try {
      raw = JSON.parse(raw);
    } catch {
      raw = null;
    }
  }

  let quotedCount = Number(raw?.count || 0);
  if (!quotedCount && Array.isArray(raw?.items) && raw.items.length > 0) {
    quotedCount = raw.items.reduce((sum, it) => sum + Math.max(1, Number(it?.count || 1)), 0);
  }
  if (!quotedCount) {
    const fc = Number(quoteRes.freeCount || 0);
    const tc = Number(quoteRes.totalCents || 0);
    if (fc > 0 || tc > 0) quotedCount = Math.max(1, fc);
  }

  const rawTotalCents = Math.max(0, Number(quoteRes.totalCents || 0));
  const rawFreeCount = Math.max(0, Number(quoteRes.freeCount || 0));

  let effFree = rawFreeCount;
  let effTotalCents = rawTotalCents;

  if (quotedCount > 0 && quotedCount < n) {
    // Site quote returned fewer items than requested (typically 1 unit item). Scale cleanly using live economy quota + unit price.
    const tier = Array.isArray(economy?.quotaTiers)
      ? economy.quotaTiers.find((q) => String(q?.resolution || "").toUpperCase() === resKey)
      : null;
    const freeAvail = tier ? Math.max(0, Number(tier.remaining || 0)) : (rawFreeCount > 0 && resKey === "1K" ? n : rawFreeCount);
    effFree = (rawFreeCount > 0 || (resKey === "1K" && freeAvail > 0)) ? Math.min(n, freeAvail) : 0;
    const paidNeeded = Math.max(0, n - effFree);

    let unitCents = 0;
    const paidInQuote = Math.max(0, quotedCount - Math.min(quotedCount, rawFreeCount));
    if (rawTotalCents > 0 && paidInQuote > 0) {
      unitCents = Math.round(rawTotalCents / paidInQuote);
    } else {
      const fromRaw = Number(
        raw?.unitCents ??
        raw?.priceCents ??
        raw?.items?.[0]?.unitCents ??
        raw?.items?.[0]?.priceCents ??
        0
      );
      if (fromRaw > 0) {
        unitCents = Math.round(fromRaw);
      } else if (Array.isArray(economy?.specs)) {
        const cleanModel = String(modelRef || "").replace(/^site:/, "").trim().toLowerCase();
        const spec = economy.specs.find(
          (sp) =>
            (!cleanModel || String(sp?.model || sp?.id || "").toLowerCase() === cleanModel) &&
            String(sp?.resolution || "").toUpperCase() === resKey
        );
        if (spec && Number(spec.priceCents || 0) > 0) {
          unitCents = Math.round(Number(spec.priceCents));
        }
      }
    }
    effTotalCents = paidNeeded * unitCents;
  }

  if (effFree >= n && effTotalCents === 0) {
    return { text: `免额抵扣 ${n} 张`, isFree: true };
  }
  if (effFree > 0 && effTotalCents > 0) {
    return { text: `免额 ${effFree} 张 + 预计 ${money(effTotalCents)}`, isFree: false };
  }
  if (effTotalCents > 0) {
    return { text: n > 1 ? `预计 ${money(effTotalCents)}（${n} 张）` : `预计 ${money(effTotalCents)}`, isFree: false };
  }
  if (effFree > 0) {
    return { text: `免额抵扣 ${effFree} 张`, isFree: true };
  }
  return { text: `${n} 张 · ${resKey}`, isFree: false };
}

function createInitialSuiteState() {
  return {
    docId: "",
    suiteName: "我的壁纸五件套",
    theme: "",
    style: "",
    step1RefPath: "",
    sampleRatio: "16:9",
    sampleCount: 2,
    sampleResolution: "1k",
    samples: [], // { imageId, runId, status, path, thumb, error }
    masterImagePath: "",
    masterSampleImageId: "",
    masterSource: "", // "sample" | "local"
    packPresetId: "classic",
    activeTemplateId: "",
    activeTemplateName: "经典五件套",
    finalResolution: "2k",
    slots: clonePresetSlots("classic"),
    mockupAspect: "4:3",
    mockupBackdrop: "auto",
    mockupDisplayMode: "precise", // "precise" | "ai"
    mockupPath: "",
    mockupUrl: "",
    mockupRev: 0,
    aiMockupPath: "",
    aiMockupStatus: "idle", // "idle" | "running" | "done" | "failed"
    aiMockupRunId: "",
    aiMockupImageId: "",
    aiMockupError: "",
    exactResize: true,
    includeMockup: true,
    modelRef: "",
    activeStep: 1,
  };
}

function formatRelTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso).slice(0, 16);
  const diff = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function triggerBrowserDownload(downloadUrl, fileName = "") {
  if (!downloadUrl || typeof document === "undefined") return;
  const a = document.createElement("a");
  a.href = String(downloadUrl);
  if (fileName) a.download = String(fileName);
  a.rel = "noopener";
  a.style.display = "none";
  document.body.appendChild(a);
  a.click();
  setTimeout(() => {
    try { a.remove(); } catch {}
  }, 0);
}

function getAllImageModels(modRes) {
  const out = [];
  const siteList = Array.isArray(modRes?.site) ? modRes.site : [];
  for (const m of siteList) {
    const id = String(m.id || m.model || "").trim();
    if (!id) continue;
    out.push({
      ref: `site:${id}`,
      label: m.label || m.name || id,
      source: "官网模型",
      supportsFreeQuota: Boolean(m.supportsFreeQuota),
    });
  }
  const provList = Array.isArray(modRes?.providers) ? modRes.providers : [];
  for (const p of provList) {
    for (const m of p.models || []) {
      const id = String(m.id || "").trim();
      if (!id) continue;
      out.push({
        ref: `${p.id}:${id}`,
        label: `${p.name || p.id} · ${m.name || id}`,
        source: "自有接口",
        supportsFreeQuota: false,
      });
    }
  }
  return out;
}

function resolveDefaultModelRef(modRes, savedRef = "") {
  const all = getAllImageModels(modRes);
  if (savedRef && all.some((m) => m.ref === savedRef)) return savedRef;
  const pref = readModelPref("studio", "image");
  if (pref && all.some((m) => m.ref === pref)) return pref;
  if (modRes?.defaultModel) return String(modRes.defaultModel);
  if (all.length) return all[0].ref;
  return "site:gpt-image-2.6";
}

function styleThumbSrc(stObj) {
  if (!stObj) return "";
  const raw = String(stObj.image || stObj.cover || "").trim();
  if (!raw) return "";
  if (raw.startsWith("http://") || raw.startsWith("https://") || raw.startsWith("/")) return raw;
  if (/^[a-zA-Z]:[\\/]/.test(raw)) return localImg(raw, 160);
  return packImg(raw, 160);
}

function buildSampleGeneratePayload(st) {
  const cleanTheme = String(st.theme || "").trim();
  const cleanStyle = String(st.style || "").trim();
  const cleanRef = String(st.step1RefPath || "").trim();
  const count = Math.max(1, Math.min(4, Number(st.sampleCount) || 2));
  const ratio = String(st.sampleRatio || "16:9").trim();
  const effRes = normalizeResolutionTier(st.sampleResolution || "1k");

  const themePrompt = [
    cleanTheme ? `壁纸画面主题：${cleanTheme}` : "高质感艺术壁纸试样图",
    "高清艺术壁纸构图，画面干净完整，主体与光影氛围出众，严禁出现任何文字、水印或设备边框",
  ].join("；");

  const items = Array.from({ length: count }, (_, idx) => ({
    theme: themePrompt,
    style: cleanStyle,
    layout: "",
    ratio,
    mode: "pure-image",
    suppressGraphicTextSuffix: true,
    fileName: `sample_${String(idx + 1).padStart(2, "0")}`,
    slotIndex: idx,
    refs: cleanRef ? [cleanRef] : [],
    refSpecs: cleanRef
      ? [
          {
            path: cleanRef,
            localPath: cleanRef,
            role: "画风质感",
            label: "参考图",
            fidelity: "high",
            note: "参考此图的氛围色调、构图气质或画面元素进行风格化重绘，输出纯净无文字壁纸",
          },
        ]
      : [],
  }));

  return {
    mode: count > 1 ? "series" : "single",
    title: `${st.suiteName || "壁纸五件套"} · 试样`,
    originalRequest: cleanTheme || st.suiteName || "壁纸试样",
    modelRef: st.modelRef,
    resolution: effRes,
    quality: "standard",
    directPrompt: false,
    suppressGraphicTextSuffix: true,
    items,
  };
}

function buildAiMockupGeneratePayload(st) {
  const refs = [];
  const refSpecs = [];
  if (st.mockupPath) {
    refs.push(st.mockupPath);
    refSpecs.push({
      path: st.mockupPath,
      localPath: st.mockupPath,
      role: "构图姿势",
      label: "多设备布局图",
      fidelity: "high",
      note: "严格遵循该图的多设备排布与每个设备屏幕内展示的壁纸画面内容，将台式显示器、笔记本电脑、平板电脑、智能手机与智能手表真实自然地置于柔和光影的极简高质感实景桌面棚拍环境中",
    });
  }
  if (st.masterImagePath) {
    refs.push(st.masterImagePath);
    refSpecs.push({
      path: st.masterImagePath,
      localPath: st.masterImagePath,
      role: "画风质感",
      label: "定稿原图",
      fidelity: "high",
      note: "确保各个设备屏幕中显示的壁纸画风、色彩与主体细节和定稿原图保持高度一致",
    });
  }
  const backdropCue =
    st.mockupBackdrop === "dark"
      ? "深色调高级暗光书桌环境，屏幕发出柔和微光"
      : st.mockupBackdrop === "light"
        ? "明亮清爽原木浅色桌面，自然晨光柔和洒落"
        : "与壁纸主色和谐呼应的高级极简美学桌面实景棚拍，柔和自然光影";

  return {
    mode: "single",
    title: `${st.suiteName || "壁纸五件套"} · 实景桌搭样机`,
    originalRequest: `${st.suiteName || "壁纸五件套"} 多设备实景桌搭展示图`,
    modelRef: st.modelRef,
    resolution: st.finalResolution === "1k" ? "1k" : "2k",
    quality: "standard",
    directPrompt: false,
    suppressGraphicTextSuffix: true,
    items: [
      {
        theme: `高质感多设备数码桌搭实景展示摄影：桌面上整齐陈列台式显示器、笔记本电脑、平板、手机与智能手表，各设备屏幕清晰亮屏展示同套壁纸作品，${backdropCue}，浅景深商业级产品摄影，画面干净无额外水印或杂乱文字`,
        style: "",
        layout: "",
        ratio: st.mockupAspect || "4:3",
        mode: "pure-image",
        suppressGraphicTextSuffix: true,
        fileName: `${sanitizeFileToken(st.suiteName, "wallpaper")}_ai_showcase`,
        refs,
        refSpecs,
      },
    ],
  };
}

export async function renderWallpaperSuite(container, ctx, params = {}) {
  let st = createInitialSuiteState();
  let styles = [];
  let modRes = {};
  let savedSuites = [];
  let savedTemplates = [];
  let economyState = null;
  let disposed = false;
  let saveTimer = null;
  let saveStateText = "";
  let savingNow = false;
  let pendingSave = false;
  let activeSavePromise = null;
  let suiteEpoch = 0;
  let sampleSubmitting = false;
  let batchSubmitting = false;
  let aiMockupSubmitting = false;
  let mockupLoading = false;
  let mockupSeq = 0;
  let mockupDebounce = null;
  let quoteStep1Text = "";
  let quoteStep1Free = false;
  let quoteStep2Text = "";
  let quoteStep2Free = false;
  let quoteStep1Seq = 0;
  let quoteStep2Seq = 0;
  const pendingRunSync = new Map();

  const root = el("div", { class: "wp-root" });
  container.replaceChildren(root);

  const headerHost = el("header", { class: "wp-header" });
  const scrollHost = el("div", { class: "wp-scroll" });
  const innerContainer = el("div", { class: "wp-container" });
  const step1Host = el("section", { class: "wp-step1-host", "aria-label": "步骤一：试样定稿" });
  const step2Host = el("section", { class: "wp-step2-host", "aria-label": "步骤二：批量出五件套" });
  const deliveryHost = el("footer", { class: "wp-delivery-bar" });

  innerContainer.append(step1Host, step2Host);
  scrollHost.append(innerContainer);
  root.append(headerHost, scrollHost, deliveryHost);

  const prefersReducedMotion = () =>
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  function scrollToSection(node) {
    if (!node || !scrollHost.isConnected) return;
    try {
      node.scrollIntoView({ behavior: prefersReducedMotion() ? "auto" : "smooth", block: "start" });
    } catch {}
  }

  function findStyleObj(code) {
    const clean = String(code || "").trim().toUpperCase();
    if (!clean) return null;
    return styles.find((s) => String(resourceId(s) || "").trim().toUpperCase() === clean) || null;
  }

  function findModelLabel(ref) {
    const all = getAllImageModels(modRes);
    const hit = all.find((m) => m.ref === ref);
    if (hit) return hit.label;
    return String(ref || "默认模型").replace(/^site:/, "");
  }

  function enabledSlots() {
    return (st.slots || []).filter((s) => s.enabled !== false);
  }

  function doneSlots() {
    return enabledSlots().filter((s) => s.status === "done" && (s.imagePath || s.remoteUrl));
  }

  function serializeSuiteForSave() {
    return {
      version: 1,
      suiteName: st.suiteName,
      theme: st.theme,
      style: st.style,
      step1RefPath: st.step1RefPath,
      sampleRatio: st.sampleRatio,
      sampleCount: st.sampleCount,
      sampleResolution: st.sampleResolution,
      samples: (st.samples || []).map((s) => ({
        imageId: s.imageId || "",
        runId: s.runId || "",
        status: s.status || "idle",
        path: s.path || "",
        thumb: s.thumb || "",
        error: s.error || "",
      })),
      masterImagePath: st.masterImagePath,
      masterSampleImageId: st.masterSampleImageId || "",
      masterSource: st.masterSource,
      packPresetId: st.packPresetId,
      activeTemplateId: st.activeTemplateId,
      activeTemplateName: st.activeTemplateName,
      finalResolution: st.finalResolution,
      slots: (st.slots || []).map((s) => ({
        id: s.id,
        device: s.device,
        icon: s.icon,
        label: s.label,
        ratio: s.ratio,
        enabled: s.enabled !== false,
        custom: Boolean(s.custom),
        hint: s.hint || "",
        status: s.status || "idle",
        imageId: s.imageId || "",
        runId: s.runId || "",
        imagePath: s.imagePath || "",
        thumbPath: s.thumbPath || "",
        remoteUrl: s.remoteUrl || "",
        error: s.error || "",
      })),
      mockupAspect: st.mockupAspect,
      mockupBackdrop: st.mockupBackdrop,
      mockupDisplayMode: st.mockupDisplayMode,
      mockupPath: st.mockupPath,
      mockupUrl: st.mockupUrl,
      aiMockupPath: st.aiMockupPath,
      aiMockupStatus: st.aiMockupStatus,
      aiMockupRunId: st.aiMockupRunId,
      aiMockupImageId: st.aiMockupImageId,
      exactResize: st.exactResize !== false,
      includeMockup: st.includeMockup !== false,
      modelRef: st.modelRef,
    };
  }

  function hydrateSuiteFromDoc(doc) {
    const base = createInitialSuiteState();
    if (!doc) {
      base.modelRef = resolveDefaultModelRef(modRes);
      return base;
    }
    let parsed = doc.data;
    if (typeof parsed === "string") {
      try {
        parsed = JSON.parse(parsed);
      } catch {
        parsed = {};
      }
    }
    const d = parsed && typeof parsed === "object" ? parsed : {};
    const merged = {
      ...base,
      ...d,
      docId: String(doc.id || ""),
      suiteName: String(doc.name || d.suiteName || base.suiteName).trim() || base.suiteName,
      samples: Array.isArray(d.samples) ? d.samples : [],
      slots: Array.isArray(d.slots) && d.slots.length ? d.slots : clonePresetSlots(d.packPresetId || "classic"),
      modelRef: resolveDefaultModelRef(modRes, d.modelRef),
      activeStep: d.masterImagePath ? 2 : 1,
    };
    return merged;
  }

  async function saveSuiteNow({ silent = true } = {}) {
    if (disposed) return;
    if (saveTimer) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    if (savingNow) {
      pendingSave = true;
      return activeSavePromise;
    }
    savingNow = true;
    const myEpoch = suiteEpoch;
    const runSave = (async () => {
      try {
        const targetId = st.docId || "new";
        const res = await api("PUT", `/api/docs/wallpaper_suite/${encodeURIComponent(targetId)}`, {
          name: String(st.suiteName || "我的壁纸五件套").trim() || "我的壁纸五件套",
          data: serializeSuiteForSave(),
        });
        if (myEpoch === suiteEpoch && res?.doc?.id) {
          st.docId = res.doc.id;
          const idx = savedSuites.findIndex((d) => d.id === res.doc.id);
          if (idx >= 0) savedSuites[idx] = res.doc;
          else savedSuites.unshift(res.doc);
          saveStateText = "已自动保存";
          updateSaveIndicatorOnly();
          if (!silent) inkFeedback("已保存当前壁纸套装");
        }
      } catch {
        if (myEpoch === suiteEpoch) saveStateText = "";
      } finally {
        savingNow = false;
        activeSavePromise = null;
      }
      if (pendingSave && !disposed) {
        pendingSave = false;
        await saveSuiteNow({ silent: true });
      }
    })();
    activeSavePromise = runSave;
    return runSave;
  }

  function scheduleSave(delayMs = 800) {
    if (disposed) return;
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      saveTimer = null;
      void saveSuiteNow({ silent: true });
    }, delayMs);
  }

  function updateSaveIndicatorOnly() {
    const node = headerHost.querySelector(".wp-save-indicator");
    if (node) node.textContent = saveStateText;
  }

  async function refreshEconomyState() {
    if (!isLoggedIn()) {
      economyState = null;
      return;
    }
    try {
      const bal = await api("GET", "/api/account/balance", null, { skipAuthGate: true });
      if (!disposed) economyState = parseEconomy({ ...bal, loggedIn: true });
    } catch {}
  }

  async function refreshStep1Quote() {
    const mySeq = ++quoteStep1Seq;
    const count = Math.max(1, Math.min(4, Number(st.sampleCount) || 2));
    if (String(st.modelRef || "").startsWith("site:") && !isLoggedIn()) {
      quoteStep1Text = "登录后可享免额估算";
      quoteStep1Free = false;
      updateQuoteBadges();
      return;
    }
    try {
      const res = await api("POST", "/api/quote", {
        modelRef: st.modelRef,
        resolution: st.sampleResolution || "1k",
        quality: "standard",
        count,
      }, { skipAuthGate: true });
      if (disposed || mySeq !== quoteStep1Seq) return;
      const formatted = formatWallpaperQuoteLabel(res, {
        count,
        resolution: st.sampleResolution || "1k",
        economy: economyState,
        modelRef: st.modelRef,
      });
      quoteStep1Text = formatted.text;
      quoteStep1Free = formatted.isFree;
      updateQuoteBadges();
    } catch {
      if (disposed || mySeq !== quoteStep1Seq) return;
      quoteStep1Text = "";
      quoteStep1Free = false;
      updateQuoteBadges();
    }
  }

  async function refreshStep2Quote() {
    const mySeq = ++quoteStep2Seq;
    const count = enabledSlots().length;
    if (count <= 0) {
      quoteStep2Text = "请先勾选设备";
      quoteStep2Free = false;
      updateQuoteBadges();
      return;
    }
    if (String(st.modelRef || "").startsWith("site:") && !isLoggedIn()) {
      quoteStep2Text = "登录后可享免额估算";
      quoteStep2Free = false;
      updateQuoteBadges();
      return;
    }
    try {
      const res = await api("POST", "/api/quote", {
        modelRef: st.modelRef,
        resolution: st.finalResolution || "2k",
        quality: "standard",
        count,
      }, { skipAuthGate: true });
      if (disposed || mySeq !== quoteStep2Seq) return;
      const formatted = formatWallpaperQuoteLabel(res, {
        count,
        resolution: st.finalResolution || "2k",
        economy: economyState,
        modelRef: st.modelRef,
      });
      quoteStep2Text = formatted.text;
      quoteStep2Free = formatted.isFree;
      updateQuoteBadges();
    } catch {
      if (disposed || mySeq !== quoteStep2Seq) return;
      quoteStep2Text = "";
      quoteStep2Free = false;
      updateQuoteBadges();
    }
  }

  function updateQuoteBadges() {
    const b1 = step1Host.querySelector("[data-quote='step1']");
    if (b1) {
      b1.textContent = quoteStep1Text || `${st.sampleCount} 张 · ${String(st.sampleResolution || "1k").toUpperCase()}`;
      b1.classList.toggle("is-free", quoteStep1Free);
    }
    const b2 = step2Host.querySelector("[data-quote='step2']");
    if (b2) {
      const cnt = enabledSlots().length;
      b2.textContent = quoteStep2Text || `${cnt} 张 · ${String(st.finalResolution || "2k").toUpperCase()}`;
      b2.classList.toggle("is-free", quoteStep2Free);
    }
  }

  async function refreshMockup({ silent = false } = {}) {
    const payload = buildWallpaperMockupPayload(st);
    if (!payload.slots.length && !payload.masterImagePath) {
      if (!silent) toast("请先生成至少 1 张壁纸或定稿主图");
      return;
    }
    const mySeq = ++mockupSeq;
    mockupLoading = true;
    renderStep2();
    try {
      const res = await api("POST", "/api/wallpaper/mockup", payload);
      if (disposed || mySeq !== mockupSeq) return;
      if (res?.path) {
        st.mockupPath = String(res.path);
        st.mockupUrl = String(res.url || "");
        st.mockupRev = Date.now();
        scheduleSave(500);
        if (!silent) inkFeedback("多设备样机首图已更新");
      }
    } catch (err) {
      if (disposed || mySeq !== mockupSeq) return;
      if (!silent) toast(err?.message || "生成多设备样机失败");
    } finally {
      if (!disposed && mySeq === mockupSeq) {
        mockupLoading = false;
        renderStep2();
        renderDeliveryBar();
      }
    }
  }

  function scheduleAutoMockup(delayMs = 260) {
    if (mockupDebounce) clearTimeout(mockupDebounce);
    mockupDebounce = setTimeout(() => {
      mockupDebounce = null;
      if (!disposed) void refreshMockup({ silent: true });
    }, delayMs);
  }

  async function uploadLocalImageFile(file, { lockAsMaster = false } = {}) {
    if (!file) return;
    try {
      const fd = new FormData();
      fd.append("file", file);
      const res = await api("POST", "/api/images/import", fd);
      const uploadedPath = String(res?.path || "").trim();
      if (!uploadedPath) {
        toast("上传图片失败：未返回本地路径");
        return;
      }
      st.step1RefPath = uploadedPath;
      if (lockAsMaster) {
        lockMasterImage(uploadedPath, "local", { scrollToStep2: true });
      } else {
        scheduleSave();
        renderAll();
        toast("已导入本地参考图，可用于试样参考或直接设为定稿");
      }
    } catch (err) {
      toast(err?.message || "导入本地图片失败");
    }
  }

  function lockMasterImage(imagePath, source = "sample", { scrollToStep2 = true, sampleImageId = "" } = {}) {
    const cleanPath = String(imagePath || "").trim();
    if (!cleanPath) return;
    st.masterImagePath = cleanPath;
    st.masterSampleImageId = source === "sample" ? String(sampleImageId || "") : "";
    st.masterSource = source;
    st.activeStep = 2;
    scheduleSave(300);
    renderAll();
    void refreshStep2Quote();
    inkFeedback("已锁定定稿主图，可一键出五件套");
    if (source === "local" || !st.mockupPath || doneSlots().length === 0) {
      scheduleAutoMockup(120);
    }
    if (scrollToStep2) {
      requestAnimationFrame(() => scrollToSection(step2Host));
    }
  }

  async function submitGenerateWithPreflight(
    payload,
    { actionLabel = "开始生成", resolution = "1k", onSwitchTo1k = null, onRetry = null } = {}
  ) {
    const blocked = preflightGeneratePermissions({
      modelRef: payload.modelRef,
      items: payload.items,
      styleIds: st.style ? [st.style] : [],
      styles,
      actionLabel,
      resolution,
      imageCount: payload.items.length,
      onReady: onRetry,
      onUnlocked: onRetry,
    });
    if (blocked) return null;

    const sendReq = async (reqPayload) => {
      const res = await api("POST", "/api/generate", reqPayload);
      if (res?.needConfirm) {
        const cnt = res.count || reqPayload.items.length;
        const confirmed = await confirmModal({
          title: "确认生成费用",
          message: `本次预计生成 ${cnt} 张图片，超出单次提醒阈值，确认后开始绘制。`,
          rows: [
            { label: "生成张数", value: `${cnt} 张` },
            { label: "预计费用", value: money(res.totalCents || 0), accent: true },
            { label: "免额抵扣", value: `${Number(res.freeCount || 0)} 张` },
            { label: "单次提醒阈值", value: money(res.limitCents || 0) },
          ],
          tone: "billing",
          confirmText: "确认生成",
        });
        if (!confirmed) return null;
        return api("POST", "/api/generate", { ...reqPayload, confirmed: true });
      }
      return res;
    };

    try {
      return await sendReq(payload);
    } catch (err) {
      const handled = maybeHandleGenerationPermissionError(err, {
        styles,
        actionLabel,
        resolution,
        onRetry,
        onSwitchTo1k,
      });
      if (!handled) {
        toast(err?.message || "提交生成失败");
      }
      return null;
    }
  }

  async function handleGenerateSamples() {
    if (sampleSubmitting) return;
    const cleanTheme = String(st.theme || "").trim();
    if (!cleanTheme && !st.step1RefPath) {
      toast("请先输入壁纸画面主题，或点击上方灵感词 / 上传本地参考图");
      return;
    }
    sampleSubmitting = true;
    renderStep1();
    try {
      const payload = buildSampleGeneratePayload(st);
      const res = await submitGenerateWithPreflight(payload, {
        actionLabel: "生成试样图",
        resolution: st.sampleResolution || "1k",
        onRetry: () => void handleGenerateSamples(),
        onSwitchTo1k: () => {
          st.sampleResolution = "1k";
          renderStep1();
          void refreshStep1Quote();
        },
      });
      if (!res?.run?.id) return;
      const runId = String(res.run.id);
      const imgs = Array.isArray(res.images) ? res.images : (res.run.images || []);
      const newSamples = imgs.map((im) => ({
        imageId: String(im.id || ""),
        runId,
        status: String(im.status || "queued"),
        path: String(im.path || ""),
        thumb: String(im.thumb || ""),
        error: String(im.error || ""),
      }));
      st.samples = [...newSamples, ...(st.samples || [])].slice(0, 12);
      scheduleSave(300);
      renderStep1();
      void syncRunFromServer(runId);
    } finally {
      sampleSubmitting = false;
      renderStep1();
    }
  }

  async function handleBatchGenerate(targetSlots = null) {
    if (batchSubmitting) return;
    if (!st.masterImagePath) {
      toast("请先在步骤 ① 选定一张定稿主图，或上传本地图直接定稿");
      return;
    }
    const chosen = Array.isArray(targetSlots) && targetSlots.length ? targetSlots : enabledSlots();
    if (!chosen.length) {
      toast("请至少勾选 1 个目标设备槽位");
      return;
    }
    batchSubmitting = true;
    renderStep2();
    try {
      const payload = buildWallpaperBatchGeneratePayload({
        suiteName: st.suiteName,
        theme: st.theme,
        style: st.style,
        modelRef: st.modelRef,
        resolution: st.finalResolution,
        masterImagePath: st.masterImagePath,
        slots: chosen,
        groupId: st.docId || "",
      });
      const res = await submitGenerateWithPreflight(payload, {
        actionLabel: chosen.length === 1 ? `重绘「${chosen[0].label}」` : `批量生成 ${chosen.length} 张壁纸`,
        resolution: st.finalResolution,
        onRetry: () => void handleBatchGenerate(targetSlots),
        onSwitchTo1k: () => {
          st.finalResolution = "1k";
          renderStep2();
          void refreshStep2Quote();
        },
      });
      if (!res?.run?.id) return;
      const runId = String(res.run.id);
      const imgs = Array.isArray(res.images) ? res.images : (res.run.images || []);
      chosen.forEach((slot, idx) => {
        const im = imgs[idx];
        if (!im) return;
        if (slot.imagePath) {
          slot.prevImagePath = slot.imagePath;
          slot.prevThumbPath = slot.thumbPath || "";
          slot.prevImageId = slot.imageId || "";
          slot.prevRunId = slot.runId || "";
        }
        slot.status = String(im.status || "queued");
        slot.runId = runId;
        slot.imageId = String(im.id || "");
        slot.error = "";
      });
      st.activeStep = 2;
      scheduleSave(300);
      renderHeader();
      renderStep2();
      renderDeliveryBar();
      void syncRunFromServer(runId);
    } finally {
      batchSubmitting = false;
      renderStep2();
    }
  }

  async function handleGenerateAiMockup() {
    if (aiMockupSubmitting) return;
    if (!st.mockupPath && !st.masterImagePath) {
      toast("请先生成精准样机首图或锁定定稿主图");
      return;
    }
    aiMockupSubmitting = true;
    st.mockupDisplayMode = "ai";
    st.aiMockupStatus = "running";
    st.aiMockupError = "";
    renderStep2();
    try {
      const payload = buildAiMockupGeneratePayload(st);
      const res = await submitGenerateWithPreflight(payload, {
        actionLabel: "生成 AI 实景桌搭样机",
        resolution: payload.resolution,
        onRetry: () => void handleGenerateAiMockup(),
      });
      if (!res?.run?.id) {
        st.aiMockupStatus = st.aiMockupPath ? "done" : "idle";
        renderStep2();
        return;
      }
      const runId = String(res.run.id);
      const im = (Array.isArray(res.images) ? res.images : (res.run.images || []))[0];
      st.aiMockupRunId = runId;
      st.aiMockupImageId = String(im?.id || "");
      st.aiMockupStatus = String(im?.status || "queued");
      scheduleSave(300);
      renderStep2();
      void syncRunFromServer(runId);
    } finally {
      aiMockupSubmitting = false;
      renderStep2();
    }
  }

  function isTrackedRunId(runId) {
    if (!runId) return false;
    if ((st.samples || []).some((s) => s.runId === runId)) return true;
    if ((st.slots || []).some((s) => s.runId === runId)) return true;
    if (st.aiMockupRunId === runId) return true;
    return false;
  }

  async function syncRunFromServer(runId) {
    if (!runId || disposed || !root.isConnected) return;
    try {
      const detail = await api("GET", `/api/works/${encodeURIComponent(runId)}?fast=1`);
      const run = detail?.run;
      if (!run || disposed || !root.isConnected) return;
      const imgs = Array.isArray(run.images) ? run.images : [];
      const byId = new Map(imgs.map((im) => [String(im.id), im]));

      let touchedStep1 = false;
      let touchedStep2 = false;
      let newlyCompletedSlot = false;

      for (const sample of st.samples || []) {
        if (sample.runId !== runId) continue;
        const im = byId.get(String(sample.imageId));
        if (!im) continue;
        const prevPath = String(sample.path || "");
        const nextStatus = String(im.status || sample.status);
        const nextPath = String(im.path || "");
        const nextThumb = String(im.thumb || "");
        const nextErr = String(im.error || "");
        if (
          sample.status !== nextStatus ||
          sample.path !== nextPath ||
          sample.thumb !== nextThumb ||
          sample.error !== nextErr
        ) {
          sample.status = nextStatus;
          sample.path = nextPath;
          sample.thumb = nextThumb;
          sample.error = nextErr;
          touchedStep1 = true;
          // Sync Stage-2 lossless original upgrade onto locked masterImagePath (#994)
          if (
            nextPath &&
            nextPath !== prevPath &&
            ((st.masterImagePath && prevPath && st.masterImagePath === prevPath) ||
              (st.masterSampleImageId && st.masterSampleImageId === String(sample.imageId)))
          ) {
            st.masterImagePath = nextPath;
            touchedStep2 = true;
            if (doneSlots().length === 0) newlyCompletedSlot = true;
          }
        }
      }

      for (const slot of st.slots || []) {
        if (slot.runId !== runId) continue;
        const im = byId.get(String(slot.imageId));
        if (!im) continue;
        const prevDone = slot.status === "done" && Boolean(slot.imagePath);
        const prevSlotPath = String(slot.imagePath || "");
        const wasRedraw = Boolean(slot.prevImagePath);
        const nextStatus = String(im.status || slot.status);
        const nextPath = String(im.path || "");
        const nextThumb = String(im.thumb || "");
        const nextErr = String(im.error || "");

        if ((nextStatus === "failed" || nextStatus === "canceled") && slot.prevImagePath) {
          slot.imagePath = slot.prevImagePath;
          slot.thumbPath = slot.prevThumbPath || "";
          slot.imageId = slot.prevImageId || "";
          slot.runId = slot.prevRunId || "";
          slot.prevImagePath = "";
          slot.prevThumbPath = "";
          slot.prevImageId = "";
          slot.prevRunId = "";
          slot.status = "done";
          slot.error = "";
          touchedStep2 = true;
          toast(`「${slot.label}」重绘未成功，已保留上一张成品${nextErr ? `：${nextErr.slice(0, 60)}` : ""}`);
          continue;
        }

        const effectivePath = nextStatus === "queued" || nextStatus === "running"
          ? (nextPath || slot.imagePath || "")
          : nextPath;
        const effectiveThumb = nextStatus === "queued" || nextStatus === "running"
          ? (nextThumb || slot.thumbPath || "")
          : nextThumb;

        if (
          slot.status !== nextStatus ||
          slot.imagePath !== effectivePath ||
          slot.thumbPath !== effectiveThumb ||
          slot.error !== nextErr
        ) {
          slot.status = nextStatus;
          slot.imagePath = effectivePath;
          slot.thumbPath = effectiveThumb;
          slot.error = nextErr;
          if (nextStatus === "done" && effectivePath) {
            slot.prevImagePath = "";
            slot.prevThumbPath = "";
            slot.prevImageId = "";
            slot.prevRunId = "";
          }
          touchedStep2 = true;
          if ((!prevDone || wasRedraw || prevSlotPath !== effectivePath) && nextStatus === "done" && effectivePath) {
            newlyCompletedSlot = true;
          }
        }
      }

      if (st.aiMockupRunId === runId) {
        const im = byId.get(String(st.aiMockupImageId)) || imgs[0];
        if (im) {
          const nextStatus = String(im.status || st.aiMockupStatus);
          const nextPath = String(im.path || "");
          const nextErr = String(im.error || "");
          if (
            st.aiMockupStatus !== nextStatus ||
            (nextPath && st.aiMockupPath !== nextPath) ||
            st.aiMockupError !== nextErr
          ) {
            st.aiMockupStatus = nextStatus;
            if (nextPath) st.aiMockupPath = nextPath;
            st.aiMockupError = nextErr;
            touchedStep2 = true;
          }
        }
      }

      if (touchedStep1) renderStep1();
      if (touchedStep2) {
        renderStep2();
        renderDeliveryBar();
      }
      if (touchedStep1 || touchedStep2) scheduleSave(400);
      if (newlyCompletedSlot) scheduleAutoMockup(260);
    } catch {}
  }

  function scheduleRunSync(runId) {
    if (!runId || pendingRunSync.has(runId)) return;
    pendingRunSync.set(
      runId,
      setTimeout(() => {
        pendingRunSync.delete(runId);
        void syncRunFromServer(runId);
      }, 140)
    );
  }

  async function handleExport(mode) {
    const ready = doneSlots();
    if (!ready.length) {
      toast("还没有生成完成的壁纸，请先在步骤 ② 生成壁纸");
      return;
    }
    const reqPayload = buildWallpaperExportPayload(st, {
      mode,
      exactResize: st.exactResize,
      includeMockup: st.includeMockup,
      reveal: mode === "pick_dir",
    });

    let res = null;
    try {
      res = await api("POST", "/api/wallpaper/export", reqPayload);
    } catch (err) {
      const code = err?.data?.code || err?.code || "";
      if (mode === "pick_dir" && code === "pick_dir_unsupported") {
        toast("浏览器环境已自动切换为打包 ZIP 下载");
        try {
          res = await api("POST", "/api/wallpaper/export", { ...reqPayload, mode: "zip", reveal: false });
        } catch (e2) {
          toast(e2?.message || "导出壁纸套装失败");
          return;
        }
      } else {
        toast(err?.message || "导出壁纸套装失败");
        return;
      }
    }
    if (!res || res.canceled) return;
    if (res.downloadUrl) {
      triggerBrowserDownload(res.downloadUrl, res.fileName || `${sanitizeFileToken(st.suiteName, "wallpaper")}.zip`);
      inkFeedback(`已打包 ${res.count || ready.length} 张壁纸 ZIP`);
      return;
    }
    inkFeedback(`已导出 ${res.count || ready.length} 张高清壁纸到文件夹`);
  }

  async function handleOpenPublish() {
    const ready = doneSlots();
    const activeMockup = st.mockupDisplayMode === "ai" && st.aiMockupPath ? st.aiMockupPath : (st.mockupPath || st.aiMockupPath);
    if (!ready.length && !activeMockup) {
      toast("请先生成至少一张壁纸后再发布");
      return;
    }
    const media = [];
    if (activeMockup) {
      media.push({
        path: activeMockup,
        role: "cover",
        ratio: st.mockupAspect || "4:3",
        caption: `${st.suiteName || "壁纸五件套"} 多设备展示首图`,
      });
    }
    for (const s of ready) {
      if (!s.imagePath) continue;
      const px = buildWallpaperTargetPixels(s, st.finalResolution);
      media.push({
        path: s.imagePath,
        role: media.length === 0 ? "cover" : "image",
        ratio: s.ratio,
        caption: `${s.label}（${s.ratio} · ${px.label}）`,
      });
    }
    const deviceSummary = ready
      .map((s) => `${s.label}（${s.ratio} · ${buildWallpaperTargetPixels(s, st.finalResolution).label}）`)
      .join(" / ");
    const styleObj = findStyleObj(st.style);
    const styleTag = styleObj ? resourceName(styleObj) : st.style;
    const plainLines = [
      `一套全端适配的高清壁纸五件套来啦～`,
      st.theme ? `画面主题：${st.theme}` : "",
      styleTag ? `视觉风格：${styleTag}` : "",
      deviceSummary ? `包含尺寸：${deviceSummary}` : "",
      `每一端都按屏幕比例自然重绘延展，锁屏不挡时间，原图无压缩，喜欢哪一端欢迎抱走！`,
    ].filter(Boolean);

    await openPublishModal({
      source: "post",
      title: `${st.suiteName || "壁纸五件套"}｜${ready.length}端高清壁纸套图`,
      plainText: plainLines.join("\n"),
      tags: ["壁纸", "手机壁纸", "电脑壁纸", "高清壁纸", "全端壁纸"],
      media,
    });
  }

  function openModelPickerModal() {
    const all = getAllImageModels(modRes);
    const listEl = el("div", { class: "wp-modal-list" });
    if (!all.length) {
      listEl.appendChild(el("p", { class: "muted" }, "暂无可用生图模型，请先在设置中登录或配置接口。"));
    } else {
      for (const m of all) {
        const active = m.ref === st.modelRef;
        listEl.appendChild(
          el("div", { class: "wp-modal-row" + (active ? " is-active" : "") },
            el("div", { class: "wp-modal-info" },
              el("span", { class: "wp-modal-name" }, m.label),
              el("span", { class: "wp-modal-meta" }, `${m.source}${m.supportsFreeQuota ? " · 支持 1K 免额" : ""}`)
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm" + (active ? " btn-primary" : ""),
              onClick: () => {
                st.modelRef = m.ref;
                writeModelPref("studio", "image", m.ref);
                scheduleSave();
                closeModal();
                renderAll();
                void refreshStep1Quote();
                void refreshStep2Quote();
              },
            }, active ? "当前已选" : "选用")
          )
        );
      }
    }
    showModal("选择生图模型", listEl, [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "关闭"),
    ]);
  }

  function openHistorySuitesModal() {
    const body = el("div", { class: "col", style: { gap: "10px" } });
    const listEl = el("div", { class: "wp-modal-list" });

    const paintList = () => {
      clear(listEl);
      if (!savedSuites.length) {
        listEl.appendChild(el("p", { class: "muted", style: { textAlign: "center", padding: "20px 0" } }, "还没有保存过的壁纸套装"));
        return;
      }
      for (const doc of savedSuites) {
        let parsed = doc.data;
        if (typeof parsed === "string") {
          try { parsed = JSON.parse(parsed); } catch { parsed = {}; }
        }
        const d = parsed && typeof parsed === "object" ? parsed : {};
        const thumb = d.mockupPath || d.masterImagePath || "";
        const doneCount = Array.isArray(d.slots) ? d.slots.filter((s) => s.status === "done" && s.imagePath).length : 0;
        const isCurrent = doc.id === st.docId;

        listEl.appendChild(
          el("div", { class: "wp-modal-row" + (isCurrent ? " is-active" : "") },
            thumb
              ? el("img", { class: "wp-modal-thumb", src: localImg(thumb, 120), alt: "" })
              : el("div", { class: "wp-modal-thumb", style: { display: "grid", placeItems: "center", fontSize: "16px" } }, "🖼️"),
            el("div", { class: "wp-modal-info" },
              el("span", { class: "wp-modal-name" }, `${doc.name || "未命名壁纸套装"}${isCurrent ? "（当前）" : ""}`),
              el("span", { class: "wp-modal-meta" }, `已出 ${doneCount} 张壁纸 · 更新于 ${formatRelTime(doc.updatedAt)}`)
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: async () => {
                  try {
                    const got = await api("GET", `/api/docs/wallpaper_suite/${encodeURIComponent(doc.id)}`);
                    suiteEpoch++;
                    pendingSave = false;
                    if (saveTimer) {
                      clearTimeout(saveTimer);
                      saveTimer = null;
                    }
                    st = hydrateSuiteFromDoc(got?.doc || doc);
                    closeModal();
                    renderAll();
                    void refreshStep1Quote();
                    void refreshStep2Quote();
                    toast(`已载入套装「${st.suiteName}」`);
                  } catch (e) {
                    toast(e?.message || "载入套装失败");
                  }
                },
              }, "加载"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  const yes = await confirmModal({
                    title: "删除历史套装",
                    message: `确定删除壁纸套装「${doc.name || doc.id}」的记录吗？`,
                    detail: "仅删除此套装工作记录，已生成的本地高清原图文件会保留在硬盘中。",
                    tone: "danger",
                    confirmText: "确认删除",
                  });
                  if (!yes) return;
                  try {
                    await api("DELETE", `/api/docs/wallpaper_suite/${encodeURIComponent(doc.id)}`);
                    savedSuites = savedSuites.filter((x) => x.id !== doc.id);
                    if (st.docId === doc.id) st.docId = "";
                    paintList();
                    renderHeader();
                    toast("已删除历史套装记录");
                  } catch (e) {
                    toast(e?.message || "删除失败");
                  }
                },
              }, "删除")
            )
          )
        );
      }
    };
    paintList();
    body.append(listEl);

    showModal("📂 历史壁纸套装", body, [
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          await saveSuiteNow({ silent: true });
          suiteEpoch++;
          pendingSave = false;
          const next = createInitialSuiteState();
          next.modelRef = st.modelRef || resolveDefaultModelRef(modRes);
          st = next;
          closeModal();
          renderAll();
          void refreshStep1Quote();
          void refreshStep2Quote();
          toast("已新建空白壁纸套装");
        },
      }, "＋ 新建空白套装"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "关闭"),
    ]);
  }

  function openTemplatesModal() {
    const listEl = el("div", { class: "wp-modal-list" });
    const paintList = () => {
      clear(listEl);
      if (!savedTemplates.length) {
        listEl.appendChild(
          el("p", { class: "muted", style: { textAlign: "center", padding: "20px 0" } },
            "还没有保存的壁纸模板。配置好喜欢的画风、设备清单与清晰度后，点击右上角「💾 存为模板」即可一键复用。"
          )
        );
        return;
      }
      for (const doc of savedTemplates) {
        let parsed = doc.data;
        if (typeof parsed === "string") {
          try { parsed = JSON.parse(parsed); } catch { parsed = {}; }
        }
        const d = parsed && typeof parsed === "object" ? parsed : {};
        const slotCnt = Array.isArray(d.slots) ? d.slots.filter((s) => s.enabled !== false).length : 0;
        const isCurrent = doc.id && doc.id === st.activeTemplateId;
        listEl.appendChild(
          el("div", { class: "wp-modal-row" + (isCurrent ? " is-active" : "") },
            el("div", { class: "wp-modal-info" },
              el("span", { class: "wp-modal-name" }, `📋 ${doc.name || "未命名模板"}`),
              el("span", { class: "wp-modal-meta" },
                `${slotCnt} 个设备 · ${String(d.finalResolution || "2k").toUpperCase()}${d.style ? ` · 画风 ${d.style}` : ""} · 更新于 ${formatRelTime(doc.updatedAt)}`
              )
            ),
            el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => {
                  st = applyWallpaperTemplateDoc(st, doc);
                  scheduleSave();
                  closeModal();
                  renderAll();
                  void refreshStep1Quote();
                  void refreshStep2Quote();
                  inkFeedback(`已套用模板「${st.activeTemplateName}」`);
                },
              }, "套用"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  const yes = await confirmModal({
                    title: "删除壁纸模板",
                    message: `确定删除壁纸模板「${doc.name || doc.id}」吗？`,
                    detail: "删除后不可恢复，但不影响已生成的壁纸作品。",
                    tone: "danger",
                    confirmText: "确认删除",
                  });
                  if (!yes) return;
                  try {
                    await api("DELETE", `/api/docs/wallpaper_template/${encodeURIComponent(doc.id)}`);
                    savedTemplates = savedTemplates.filter((x) => x.id !== doc.id);
                    const wasActive =
                      (st.activeTemplateId && st.activeTemplateId === doc.id) ||
                      (doc.name && st.activeTemplateName === doc.name);
                    if (wasActive) {
                      st.activeTemplateId = "";
                      st.activeTemplateName = "自定义配置";
                      scheduleSave(200);
                    }
                    paintList();
                    renderHeader();
                    renderStep2();
                    toast("已删除模板");
                  } catch (e) {
                    toast(e?.message || "删除模板失败");
                  }
                },
              }, "删除")
            )
          )
        );
      }
    };
    paintList();
    showModal("📋 我的壁纸模板", listEl, [
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          closeModal();
          openSaveTemplateModal();
        },
      }, "💾 存当前配置为新模板"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "关闭"),
    ]);
  }

  function openSaveTemplateModal() {
    const defaultName =
      st.activeTemplateId && st.activeTemplateName
        ? st.activeTemplateName
        : `${st.suiteName || "壁纸五件套"}模板`;
    const nameInput = el("input", {
      type: "text",
      class: "input",
      value: defaultName,
      placeholder: "例如：小红书极简五件套 4K 模板",
      style: { width: "100%" },
    });
    const doSave = async () => {
      const cleanName = String(nameInput.value || "").trim();
      if (!cleanName) {
        toast("请输入模板名称");
        return;
      }
      const docPayload = buildWallpaperTemplateDoc(st, cleanName);
      try {
        const res = await api("PUT", "/api/docs/wallpaper_template/new", docPayload);
        if (res?.doc) {
          savedTemplates.unshift(res.doc);
          st.activeTemplateId = res.doc.id;
          st.activeTemplateName = res.doc.name || cleanName;
          scheduleSave();
          renderHeader();
          renderStep2();
        }
        closeModal();
        inkFeedback(`已保存模板「${cleanName}」`);
      } catch (e) {
        toast(e?.message || "保存模板失败");
      }
    };
    nameInput.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        void doSave();
      }
    });

    const summary = `将保存当前画风、${enabledSlots().length} 个设备槽位、${String(st.finalResolution || "2k").toUpperCase()} 清晰度与样机设置，下次定稿后一键套用。`;
    showModal(
      "💾 保存为我的壁纸模板",
      el("div", { class: "col", style: { gap: "10px", minWidth: "min(400px, 84vw)" } },
        el("p", { class: "muted", style: { margin: 0 } }, summary),
        el("label", { class: "col", style: { gap: "5px" } },
          el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "模板名称"),
          nameInput
        )
      ),
      [
        el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void doSave() }, "确认保存"),
      ]
    );
    requestAnimationFrame(() => {
      try { nameInput.focus({ preventScroll: true }); } catch {}
    });
  }

  function openAddCustomSlotModal() {
    let customName = "竖屏副屏";
    let customRatio = "9:16";
    let customDevice = "phone";

    const nameIn = el("input", {
      type: "text",
      class: "input",
      value: customName,
      placeholder: "例如：竖屏副屏、方形头像、车载屏",
      style: { width: "100%" },
    });
    nameIn.addEventListener("input", () => {
      customName = nameIn.value;
    });

    const ratioRow = el("div", { class: "wp-pills" });
    const deviceRow = el("div", { class: "wp-pills" });

    const quickChoices = [
      { label: "竖屏副屏 9:16", name: "竖屏副屏", ratio: "9:16", device: "phone", icon: "📱" },
      { label: "带鱼屏 21:9", name: "带鱼屏", ratio: "21:9", device: "pc", icon: "🎞️" },
      { label: "方形头像 1:1", name: "方形头像", ratio: "1:1", device: "watch", icon: "🟩" },
      { label: "平板竖屏 3:4", name: "平板竖屏", ratio: "3:4", device: "pad", icon: "📲" },
    ];

    const ratioOpts = ["16:9", "21:9", "3:2", "4:3", "3:4", "9:16", "4:5", "1:1"];
    const deviceOpts = [
      { id: "pc", label: "电脑屏", icon: "🖥️" },
      { id: "laptop", label: "笔记本", icon: "💻" },
      { id: "pad", label: "平板", icon: "📲" },
      { id: "phone", label: "手机", icon: "📱" },
      { id: "watch", label: "手表", icon: "⌚" },
    ];

    const repaintPills = () => {
      clear(ratioRow);
      for (const r of ratioOpts) {
        ratioRow.appendChild(
          el("button", {
            type: "button",
            class: "wp-pill wp-pill-sm" + (customRatio === r ? " is-active" : ""),
            "aria-pressed": String(customRatio === r),
            onClick: () => {
              customRatio = r;
              repaintPills();
            },
          }, r)
        );
      }
      clear(deviceRow);
      for (const d of deviceOpts) {
        deviceRow.appendChild(
          el("button", {
            type: "button",
            class: "wp-pill wp-pill-sm" + (customDevice === d.id ? " is-active" : ""),
            "aria-pressed": String(customDevice === d.id),
            onClick: () => {
              customDevice = d.id;
              repaintPills();
            },
          }, `${d.icon} ${d.label}`)
        );
      }
    };
    repaintPills();

    const addSlot = () => {
      const cleanLabel = String(customName || "").trim() || "自定义设备";
      const iconObj = deviceOpts.find((d) => d.id === customDevice);
      st.slots.push({
        id: `custom_${Date.now().toString(36)}`,
        device: customDevice,
        icon: iconObj?.icon || "🖼️",
        label: cleanLabel,
        ratio: customRatio,
        enabled: true,
        custom: true,
        hint: "",
        status: "idle",
        imageId: "",
        runId: "",
        imagePath: "",
        thumbPath: "",
        remoteUrl: "",
        error: "",
      });
      st.activeTemplateName = "自定义配置";
      scheduleSave();
      closeModal();
      renderStep2();
      void refreshStep2Quote();
    };

    nameIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        addSlot();
      }
    });

    showModal(
      "＋ 添加自定义设备槽位",
      el("div", { class: "col", style: { gap: "12px", minWidth: "min(420px, 84vw)" } },
        el("div", { class: "wp-starter-chips" },
          el("span", { class: "wp-starter-label" }, "常用快捷："),
          ...quickChoices.map((qc) =>
            el("button", {
              type: "button",
              class: "wp-chip",
              onClick: () => {
                customName = qc.name;
                customRatio = qc.ratio;
                customDevice = qc.device;
                nameIn.value = qc.name;
                repaintPills();
              },
            }, qc.label)
          )
        ),
        el("label", { class: "col", style: { gap: "4px" } },
          el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "设备名称"),
          nameIn
        ),
        el("div", { class: "col", style: { gap: "5px" } },
          el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "画面比例"),
          ratioRow
        ),
        el("div", { class: "col", style: { gap: "5px" } },
          el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "样机归类"),
          deviceRow
        )
      ),
      [
        el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: addSlot }, "添加到清单"),
      ]
    );
    requestAnimationFrame(() => {
      try { nameIn.focus({ preventScroll: true }); } catch {}
    });
  }

  function renderHeader() {
    clear(headerHost);
    const nameInput = el("input", {
      type: "text",
      class: "wp-suite-name-input",
      value: st.suiteName,
      placeholder: "给这套壁纸起个名字…",
      "aria-label": "壁纸套装名称",
    });
    nameInput.value = st.suiteName;
    nameInput.addEventListener("input", () => {
      st.suiteName = nameInput.value;
      scheduleSave(900);
    });
    nameInput.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") {
        e.preventDefault();
        nameInput.blur();
        void saveSuiteNow({ silent: true });
      }
    });

    const step1Done = Boolean(st.masterImagePath);
    const step2Done = doneSlots().length > 0;

    headerHost.append(
      el("div", { class: "wp-header-left" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => ctx?.go?.("canvas"),
        }, "← 返回画布"),
        el("h1", { class: "wp-page-title" }, "壁纸五件套工作台"),
        el("span", { class: "wp-title-sep", "aria-hidden": "true" }, "/"),
        nameInput,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openHistorySuitesModal(),
        }, `📂 历史套装${savedSuites.length ? ` (${savedSuites.length})` : ""}`),
        el("span", { class: "wp-save-indicator" }, saveStateText)
      ),
      el("div", { class: "wp-header-right" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openTemplatesModal(),
        }, `📋 我的壁纸模板${savedTemplates.length ? ` (${savedTemplates.length})` : ""}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openSaveTemplateModal(),
        }, "💾 存为模板"),
        el("nav", { class: "wp-stepper", "aria-label": "创作步骤" },
          el("button", {
            type: "button",
            class: "wp-step-pill" + (st.activeStep === 1 ? " is-active" : "") + (step1Done ? " is-done" : ""),
            onClick: () => {
              st.activeStep = 1;
              renderHeader();
              scrollToSection(step1Host);
            },
          }, step1Done ? "✓ ① 试样定稿" : "① 试样定稿"),
          el("span", { class: "wp-step-arrow", "aria-hidden": "true" }, "→"),
          el("button", {
            type: "button",
            class: "wp-step-pill" + (st.activeStep === 2 ? " is-active" : "") + (step2Done ? " is-done" : ""),
            onClick: () => {
              st.activeStep = 2;
              renderHeader();
              scrollToSection(step2Host);
            },
          }, step2Done ? "✓ ② 批量出五件套" : "② 批量出五件套")
        )
      )
    );
  }

  function renderStep1() {
    const savedScrollTop = scrollHost.scrollTop;
    clear(step1Host);

    const themeTa = el("textarea", {
      class: "wp-theme-textarea",
      rows: "3",
      placeholder: "描述你想做的壁纸画面、光影与氛围，例如：秋日午后洒满阳光的木质书房窗台，一只橘猫蜷缩打盹，窗外银杏落叶飘落，柔和电影光影…",
      "aria-label": "壁纸画面主题",
    });
    themeTa.value = st.theme || "";
    themeTa.addEventListener("input", () => {
      st.theme = themeTa.value;
      scheduleSave(900);
    });
    themeTa.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        e.preventDefault();
        void handleGenerateSamples();
      }
    });

    const starterRow = el("div", { class: "wp-starter-chips" },
      el("span", { class: "wp-starter-label" }, "一键灵感："),
      ...STARTER_THEMES.map((t) =>
        el("button", {
          type: "button",
          class: "wp-chip",
          onClick: () => {
            st.theme = t;
            if (st.suiteName === "我的壁纸五件套") {
              st.suiteName = t.slice(0, 12);
              renderHeader();
            }
            themeTa.value = t;
            scheduleSave();
          },
        }, t)
      )
    );

    // Style Visual Button
    const styleObj = findStyleObj(st.style);
    const thumbSrc = styleThumbSrc(styleObj);
    const styleTrigger = el("button", {
      type: "button",
      class: "wp-style-trigger",
      onClick: () => {
        openResourceDialog({
          title: "壁纸画风",
          items: styles,
          selected: st.style || "",
          allowRandom: true,
          createKind: "style",
          empty: "不指定画风（自由风格）",
          onPick: (picked) => {
            st.style = String(picked || "").trim();
            scheduleSave();
            renderStep1();
            void refreshStep1Quote();
            void refreshStep2Quote();
          },
        });
      },
    },
      thumbSrc
        ? el("img", { class: "wp-style-thumb", src: thumbSrc, alt: "" })
        : el("div", { class: "wp-style-thumb-empty", "aria-hidden": "true" }, "🎨"),
      el("div", { class: "wp-style-meta" },
        el("span", { class: "wp-style-name" }, styleObj ? resourceName(styleObj) : (st.style || "不指定画风（自由风格）")),
        el("span", { class: "wp-style-code mono" }, styleObj ? `${resourceId(styleObj)} · 点击打开画风图鉴` : "点击打开画风画廊选择缩略图")
      ),
      el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "切换 ▾")
    );

    const styleSubCard = el("div", { class: "wp-subcard" },
      el("div", { class: "wp-field-label" },
        el("span", null, "画风选择"),
        st.style
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                st.style = "";
                scheduleSave();
                renderStep1();
              },
            }, "清除")
          : null
      ),
      styleTrigger
    );

    // Local reference / direct master upload
    const refInput = el("input", { type: "file", accept: "image/*", hidden: true });
    let pendingDirectLock = false;
    refInput.addEventListener("change", () => {
      const f = refInput.files?.[0];
      refInput.value = "";
      if (f) {
        const lockNow = pendingDirectLock;
        pendingDirectLock = false;
        void uploadLocalImageFile(f, { lockAsMaster: lockNow });
      }
    });

    const refDropBox = el("div", { class: "wp-ref-box" },
      st.step1RefPath
        ? el("img", {
            class: "wp-ref-thumb",
            src: localImg(st.step1RefPath, 160),
            alt: "已导入本地图",
            onClick: () => openMediaLightbox({ items: [{ path: st.step1RefPath, title: "本地参考图" }], index: 0 }),
          })
        : el("div", { class: "wp-style-thumb-empty", "aria-hidden": "true" }, "📤"),
      el("div", { class: "wp-ref-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            pendingDirectLock = false;
            refInput.click();
          },
        }, st.step1RefPath ? "更换参考图" : "上传参考图"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "跳过试样步骤，直接用本地图片作为定稿主图批量延展五件套",
          onClick: () => {
            if (st.step1RefPath) {
              lockMasterImage(st.step1RefPath, "local", { scrollToStep2: true });
            } else {
              pendingDirectLock = true;
              refInput.click();
            }
          },
        }, "直接使用本地图定稿"),
        st.step1RefPath
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                st.step1RefPath = "";
                scheduleSave();
                renderStep1();
              },
            }, "移除")
          : null
      )
    );
    refDropBox.addEventListener("dragover", (e) => {
      e.preventDefault();
      refDropBox.classList.add("is-dragover");
    });
    refDropBox.addEventListener("dragleave", () => {
      refDropBox.classList.remove("is-dragover");
    });
    refDropBox.addEventListener("drop", (e) => {
      e.preventDefault();
      refDropBox.classList.remove("is-dragover");
      const f = e.dataTransfer?.files?.[0];
      if (f && f.type.startsWith("image/")) {
        void uploadLocalImageFile(f, { lockAsMaster: false });
      }
    });

    const refSubCard = el("div", { class: "wp-subcard" },
      refInput,
      el("div", { class: "wp-field-label" },
        el("span", null, "参考图 / 本地直接定稿"),
        el("span", { class: "muted", style: { fontWeight: "400" } }, "支持拖拽或 Ctrl+V 粘贴")
      ),
      refDropBox
    );

    // Step 1 Params Bar
    const ratioPills = el("div", { class: "wp-pills", role: "group", "aria-label": "试样比例" },
      ...SAMPLE_RATIOS.map((opt) =>
        el("button", {
          type: "button",
          class: "wp-pill" + (st.sampleRatio === opt.id ? " is-active" : ""),
          "aria-pressed": String(st.sampleRatio === opt.id),
          onClick: () => {
            st.sampleRatio = opt.id;
            scheduleSave();
            renderStep1();
          },
        }, opt.label)
      )
    );

    const countPills = el("div", { class: "wp-pills", role: "group", "aria-label": "试样张数" },
      ...SAMPLE_COUNTS.map((opt) =>
        el("button", {
          type: "button",
          class: "wp-pill" + (st.sampleCount === opt.value ? " is-active" : ""),
          "aria-pressed": String(st.sampleCount === opt.value),
          onClick: () => {
            st.sampleCount = opt.value;
            scheduleSave();
            renderStep1();
            void refreshStep1Quote();
          },
        }, opt.label)
      )
    );

    const resPills = el("div", { class: "wp-pills", role: "group", "aria-label": "试样清晰度" },
      ...SAMPLE_RESOLUTIONS.map((opt) =>
        el("button", {
          type: "button",
          class: "wp-pill" + (st.sampleResolution === opt.id ? " is-active" : ""),
          "aria-pressed": String(st.sampleResolution === opt.id),
          onClick: () => {
            st.sampleResolution = opt.id;
            scheduleSave();
            renderStep1();
            void refreshStep1Quote();
          },
        }, opt.label)
      )
    );

    const anySampleRunning = (st.samples || []).some((s) => s.status === "queued" || s.status === "running");
    const genBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: sampleSubmitting,
      onClick: () => void handleGenerateSamples(),
    }, sampleSubmitting ? "正在提交试样…" : (anySampleRunning ? "🎨 继续生成试样图" : "🎨 生成试样图"));

    const paramsBar = el("div", { class: "wp-params-bar" },
      el("div", { class: "wp-param-groups" },
        el("div", { class: "wp-param-group" }, el("span", { class: "wp-param-label" }, "比例"), ratioPills),
        el("div", { class: "wp-param-group" }, el("span", { class: "wp-param-label" }, "张数"), countPills),
        el("div", { class: "wp-param-group" }, el("span", { class: "wp-param-label" }, "清晰度"), resPills),
        el("button", {
          type: "button",
          class: "wp-pill",
          title: "点击切换生图模型",
          onClick: () => openModelPickerModal(),
        }, `模型：${findModelLabel(st.modelRef)} ▾`)
      ),
      el("div", { class: "wp-cta-cluster" },
        el("span", {
          class: "wp-quote-badge" + (quoteStep1Free ? " is-free" : ""),
          dataset: { quote: "step1" },
        }, quoteStep1Text || `${st.sampleCount} 张 · ${String(st.sampleResolution || "1k").toUpperCase()}`),
        genBtn
      )
    );

    // Sample Results Gallery
    let samplesSection = null;
    if ((st.samples || []).length > 0) {
      const doneSamples = st.samples.filter((s) => s.status === "done" && s.path);
      const grid = el("div", { class: "wp-samples-grid" });
      st.samples.forEach((sample, idx) => {
        const isMaster = Boolean(sample.path && sample.path === st.masterImagePath);
        let mediaContent = null;
        if (sample.status === "done" && sample.path) {
          const imgNode = el("img", {
            src: localImg(sample.thumb || sample.path, 560),
            alt: `试样图 ${idx + 1}`,
            loading: "lazy",
            onClick: () => {
              const items = doneSamples.map((ds, i) => ({ path: ds.path, title: `试样图 ${i + 1}`, imageId: ds.imageId, runId: ds.runId }));
              const startIdx = Math.max(0, doneSamples.findIndex((ds) => ds.path === sample.path));
              openMediaLightbox({ items, index: startIdx });
            },
          });
          mediaContent = el("div", { class: "wp-sample-media" },
            imgNode,
            isMaster ? el("span", { class: "wp-master-badge" }, "✓ 已定稿主图") : null
          );
        } else if (sample.status === "failed" || sample.status === "canceled") {
          mediaContent = el("div", { class: "wp-sample-media" },
            el("div", { class: "wp-error-box" },
              el("strong", null, "试样生成未完成"),
              el("span", null, (sample.error || "请稍后重试").slice(0, 72))
            )
          );
        } else {
          mediaContent = el("div", { class: "wp-sample-media" },
            el("div", { class: "wp-progress-box" },
              el("div", { class: "wp-breath-ring", "aria-hidden": "true" }),
              el("span", null, sample.status === "running" ? "正在细绘试样图…" : "排队绘制中…")
            )
          );
        }

        const foot = el("div", { class: "wp-sample-foot" },
          el("span", { class: "muted" }, `试样 #${idx + 1}`),
          el("div", { class: "row", style: { gap: "6px" } },
            sample.status === "done" && sample.path
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    const items = doneSamples.map((ds, i) => ({ path: ds.path, title: `试样图 ${i + 1}`, imageId: ds.imageId, runId: ds.runId }));
                    const startIdx = Math.max(0, doneSamples.findIndex((ds) => ds.path === sample.path));
                    openMediaLightbox({ items, index: startIdx });
                  },
                }, "🔍 大图")
              : null,
            sample.status === "done" && sample.path
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm" + (isMaster ? "" : " btn-primary"),
                  onClick: () =>
                    lockMasterImage(sample.path, "sample", {
                      scrollToStep2: true,
                      sampleImageId: sample.imageId,
                    }),
                }, isMaster ? "✓ 当前定稿" : "✅ 设为定稿")
              : null
          )
        );
        grid.appendChild(el("article", { class: "wp-sample-card" + (isMaster ? " is-master" : "") }, mediaContent, foot));
      });

      samplesSection = el("div", { class: "wp-field-block" },
        el("div", { class: "wp-field-label" },
          el("span", null, `试样结果画廊（${doneSamples.length}/${st.samples.length} 张已就绪）`),
          el("span", { class: "muted", style: { fontWeight: "400" } }, "挑中满意的一张点「✅ 设为定稿」即可解锁五件套批量生成")
        ),
        grid
      );
    }

    const card = el("div", { class: "wp-card" },
      el("div", { class: "wp-section-head" },
        el("div", { class: "wp-section-title-row" },
          el("span", { class: "wp-step-badge" + (st.masterImagePath ? " is-done" : "") }, st.masterImagePath ? "✓" : "1"),
          el("div", null,
            el("h2", { class: "wp-section-title" }, "试样定稿（默认 1K 低成本试风格）"),
            el("p", { class: "wp-section-sub" }, "先低成本快速确定喜欢的构图与画风，也可直接导入本地图跳过试样进入第二步。")
          )
        )
      ),
      el("div", { class: "wp-field-block" },
        el("div", { class: "wp-field-label" }, el("span", null, "壁纸画面主题")),
        themeTa,
        starterRow
      ),
      el("div", { class: "wp-setup-grid" }, styleSubCard, refSubCard),
      paramsBar,
      samplesSection
    );

    step1Host.append(card);
    scrollHost.scrollTop = savedScrollTop;
  }

  function renderStep2() {
    const savedScrollTop = scrollHost.scrollTop;
    clear(step2Host);
    const hasMaster = Boolean(st.masterImagePath);
    const activeSlots = enabledSlots();
    const readySlots = doneSlots();

    // Hidden local master swap file input
    const masterSwapIn = el("input", { type: "file", accept: "image/*", hidden: true });
    masterSwapIn.addEventListener("change", () => {
      const f = masterSwapIn.files?.[0];
      masterSwapIn.value = "";
      if (f) void uploadLocalImageFile(f, { lockAsMaster: true });
    });

    // Top Master Lock Bar
    const lockBar = el("div", { class: "wp-master-lockbar" + (hasMaster ? " is-locked" : "") },
      masterSwapIn,
      el("div", { class: "wp-master-lock-left" },
        hasMaster
          ? el("img", {
              class: "wp-master-mini",
              src: localImg(st.masterImagePath, 160),
              alt: "已定稿主图",
              onClick: () => openMediaLightbox({ items: [{ path: st.masterImagePath, title: "定稿主图" }], index: 0 }),
            })
          : el("div", { class: "wp-master-mini-empty", "aria-hidden": "true" }, "🖼️"),
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "13px" } }, hasMaster ? "✅ 已锁定定稿主图" : "尚未锁定定稿主图"),
          el("span", { class: "muted" }, hasMaster
            ? (st.masterSource === "local" ? "来源：本地导入原图 · 全端设备将严格延用此图画风与色调" : "来源：步骤 ① 试样选定 · 可随时返回重选")
            : "请先在步骤 ① 生成并选定样图，或点右侧直接导入本地图定稿")
        ),
        hasMaster
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                st.activeStep = 1;
                renderHeader();
                scrollToSection(step1Host);
              },
            }, "↺ 重选样图")
          : null,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => masterSwapIn.click(),
        }, hasMaster ? "更换本地图" : "📤 导入本地图定稿")
      ),
      el("div", { class: "wp-master-lock-right" },
        el("button", {
          type: "button",
          class: "wp-tpl-pill-btn",
          title: "点击切换已保存的壁纸模板",
          onClick: () => openTemplatesModal(),
        }, `📋 当前模板：${st.activeTemplateName || "经典五件套"} ▾`)
      )
    );

    // Pack Presets + Final Resolution Bar
    const packPills = el("div", { class: "wp-pills", role: "group", "aria-label": "快捷五件套预设" },
      ...WALLPAPER_PACK_PRESETS.map((preset) => {
        const active = st.packPresetId === preset.id && !st.activeTemplateId;
        return el("button", {
          type: "button",
          class: "wp-pill" + (active ? " is-active" : ""),
          "aria-pressed": String(active),
          title: preset.desc,
          onClick: () => {
            const prevById = new Map((st.slots || []).map((s) => [s.id, s]));
            st.packPresetId = preset.id;
            st.activeTemplateId = "";
            st.activeTemplateName = preset.label;
            st.slots = preset.slots.map((ps) => {
              const prev = prevById.get(ps.id);
              return {
                ...ps,
                status: prev?.ratio === ps.ratio ? (prev.status || "idle") : "idle",
                imageId: prev?.ratio === ps.ratio ? (prev.imageId || "") : "",
                runId: prev?.ratio === ps.ratio ? (prev.runId || "") : "",
                imagePath: prev?.ratio === ps.ratio ? (prev.imagePath || "") : "",
                thumbPath: prev?.ratio === ps.ratio ? (prev.thumbPath || "") : "",
                remoteUrl: prev?.ratio === ps.ratio ? (prev.remoteUrl || "") : "",
                error: "",
              };
            });
            scheduleSave();
            renderStep2();
            void refreshStep2Quote();
          },
        }, preset.id === "classic" ? `${preset.label}（默认）` : preset.label);
      })
    );

    const finalResPills = el("div", { class: "wp-pills", role: "group", "aria-label": "成品分辨率档位" },
      ...FINAL_RESOLUTIONS.map((opt) =>
        el("button", {
          type: "button",
          class: "wp-pill" + (st.finalResolution === opt.id ? " is-active" : ""),
          "aria-pressed": String(st.finalResolution === opt.id),
          onClick: () => {
            st.finalResolution = opt.id;
            scheduleSave();
            renderStep2();
            void refreshStep2Quote();
          },
        }, opt.label)
      )
    );

    // Editable Device Slot Rows
    const slotRowsWrap = el("div", { class: "wp-slot-rows" });
    (st.slots || []).forEach((slot, idx) => {
      const check = el("input", {
        type: "checkbox",
        class: "wp-slot-check",
        checked: slot.enabled !== false,
        "aria-label": `启用 ${slot.label}`,
      });
      check.checked = slot.enabled !== false;
      check.addEventListener("change", () => {
        slot.enabled = check.checked;
        scheduleSave();
        renderStep2();
        renderDeliveryBar();
        void refreshStep2Quote();
      });

      const nameIn = el("input", {
        type: "text",
        class: "wp-slot-name-input",
        value: slot.label,
        "aria-label": `设备名称 ${idx + 1}`,
      });
      nameIn.value = slot.label;
      nameIn.addEventListener("input", () => {
        slot.label = nameIn.value;
        scheduleSave(900);
      });
      nameIn.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          nameIn.blur();
        }
      });

      const baseRatios = DEVICE_RATIO_OPTIONS[slot.custom ? "custom" : slot.device] || DEVICE_RATIO_OPTIONS.custom;
      const ratioChoices = baseRatios.includes(slot.ratio) ? baseRatios : [slot.ratio, ...baseRatios.slice(0, 3)];
      const ratioPillGroup = el("div", { class: "wp-pills", role: "group", "aria-label": `${slot.label} 比例` },
        ...ratioChoices.map((r) =>
          el("button", {
            type: "button",
            class: "wp-pill wp-pill-sm" + (slot.ratio === r ? " is-active" : ""),
            "aria-pressed": String(slot.ratio === r),
            onClick: () => {
              slot.ratio = r;
              scheduleSave();
              renderStep2();
            },
          }, r)
        )
      );

      const px = buildWallpaperTargetPixels(slot, st.finalResolution);
      const delBtn = el("button", {
        type: "button",
        class: "wp-slot-del-btn",
        disabled: st.slots.length <= 1,
        title: st.slots.length <= 1 ? "至少保留 1 个设备槽位" : `移除「${slot.label}」`,
        "aria-label": `移除 ${slot.label}`,
        onClick: () => {
          if (st.slots.length <= 1) return;
          st.slots = st.slots.filter((x) => x.id !== slot.id);
          scheduleSave();
          renderStep2();
          renderDeliveryBar();
          void refreshStep2Quote();
        },
      }, "✕");

      slotRowsWrap.appendChild(
        el("div", { class: "wp-slot-row" + (slot.enabled === false ? " is-disabled" : "") },
          el("div", { class: "wp-slot-row-left" }, check, el("span", { class: "wp-slot-icon", "aria-hidden": "true" }, slot.icon || "🖼️"), nameIn),
          el("div", { class: "wp-slot-row-mid" }, ratioPillGroup),
          el("div", { class: "wp-slot-row-right" },
            el("span", { class: "wp-pixel-tag", title: `按 ${String(st.finalResolution).toUpperCase()} 档位精确导出像素` }, px.label),
            delBtn
          )
        )
      );
    });

    const batchDisabledReason = !hasMaster
      ? "请先在步骤 ① 选定定稿主图（或直接导入本地图定稿）"
      : activeSlots.length === 0
        ? "请至少勾选 1 个目标设备"
        : "";

    const batchCtaBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: batchSubmitting || Boolean(batchDisabledReason),
      onClick: () => void handleBatchGenerate(),
    }, batchSubmitting ? "正在提交批量任务…" : `🚀 套模板批量生成（${activeSlots.length} 张真实壁纸）`);

    const configCard = el("div", { class: "wp-card" },
      el("div", { class: "wp-section-head" },
        el("div", { class: "wp-section-title-row" },
          el("span", { class: "wp-step-badge" + (readySlots.length > 0 ? " is-done" : "") }, readySlots.length > 0 ? "✓" : "2"),
          el("div", null,
            el("h2", { class: "wp-section-title" }, "定稿套模板，一键批量出五件套 + 多设备展示首图"),
            el("p", { class: "wp-section-sub" }, "按各终端屏幕比例自然重绘延展，完成后自动零成本合成多设备展示首图。")
          )
        )
      ),
      lockBar,
      el("div", { class: "wp-params-bar" },
        el("div", { class: "wp-param-groups" },
          el("div", { class: "wp-param-group" }, el("span", { class: "wp-param-label" }, "快捷套餐"), packPills),
          el("div", { class: "wp-param-group" }, el("span", { class: "wp-param-label" }, "成品清晰度"), finalResPills)
        ),
        el("span", {
          class: "wp-quote-badge" + (quoteStep2Free ? " is-free" : ""),
          dataset: { quote: "step2" },
        }, quoteStep2Text || `${activeSlots.length} 张 · ${String(st.finalResolution || "2k").toUpperCase()}`)
      ),
      slotRowsWrap,
      el("div", { class: "wp-batch-cta-bar" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openAddCustomSlotModal(),
        }, "＋ 添加自定义设备"),
        el("div", { class: "wp-cta-cluster" },
          batchDisabledReason ? el("span", { class: "wp-disabled-hint" }, batchDisabledReason) : null,
          batchCtaBtn
        )
      )
    );

    // Output Hero: Multi-Device Mockup Card
    const isAiMode = st.mockupDisplayMode === "ai";
    const activeHeroPath = isAiMode ? st.aiMockupPath : st.mockupPath;
    const activeHeroSrc = activeHeroPath
      ? localImg(activeHeroPath, 1280, String(st.mockupRev || imgCacheKey(activeHeroPath) || ""))
      : "";

    let heroStageInner = null;
    if (mockupLoading && !isAiMode) {
      heroStageInner = el("div", { class: "wp-progress-box" },
        el("div", { class: "wp-breath-ring", "aria-hidden": "true" }),
        el("span", null, "正在合成多设备展示首图（<1 秒）…")
      );
    } else if (isAiMode && (st.aiMockupStatus === "queued" || st.aiMockupStatus === "running")) {
      heroStageInner = el("div", { class: "wp-progress-box" },
        el("div", { class: "wp-breath-ring", "aria-hidden": "true" }),
        el("span", null, "正在生成 AI 实景桌搭光影展示图…")
      );
    } else if (activeHeroPath) {
      heroStageInner = el("img", {
        src: activeHeroSrc,
        alt: "首页多设备展示样图",
        onClick: () => {
          const heroItems = [
            st.mockupPath ? { path: st.mockupPath, title: "精准多设备合成样机" } : null,
            st.aiMockupPath ? { path: st.aiMockupPath, title: "AI 实景桌搭样机" } : null,
          ].filter(Boolean);
          const idx = Math.max(0, heroItems.findIndex((x) => x.path === activeHeroPath));
          openMediaLightbox({ items: heroItems, index: idx });
        },
      });
    } else if (isAiMode) {
      heroStageInner = el("div", { class: "wp-hero-empty" },
        el("strong", null, "✨ AI 实景桌搭样机"),
        el("span", null, "以精准样机布局 + 定稿原图为高保真参考，生成真实桌面光影棚拍效果，两张样机均可保留切换。"),
        st.aiMockupError ? el("span", { style: { color: "var(--err)" } }, st.aiMockupError) : null,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: aiMockupSubmitting || (!st.mockupPath && !st.masterImagePath),
          onClick: () => void handleGenerateAiMockup(),
        }, aiMockupSubmitting ? "提交中…" : "✨ 生成 AI 实景桌搭样机")
      );
    } else {
      heroStageInner = el("div", { class: "wp-hero-empty" },
        el("strong", null, "🖼️ 首页多设备展示样图（电脑屏 + 笔记本 + Pad 屏 + 手机屏 + 手表屏）"),
        el("span", null, "任意设备壁纸生成完成后将自动零成本渲染合集样机首图；也可先用定稿主图立即预览。"),
        hasMaster
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => void refreshMockup({ silent: false }),
            }, "📐 立即预览样机首图")
          : null
      );
    }

    const heroControls = el("div", { class: "wp-hero-controls" },
      el("div", { class: "wp-param-group" },
        el("span", { class: "wp-param-label" }, "展示模式"),
        el("div", { class: "wp-pills", role: "group", "aria-label": "样机展示模式" },
          el("button", {
            type: "button",
            class: "wp-pill wp-pill-sm" + (!isAiMode ? " is-active" : ""),
            "aria-pressed": String(!isAiMode),
            onClick: () => {
              if (st.mockupDisplayMode === "precise") return;
              st.mockupDisplayMode = "precise";
              scheduleSave();
              renderStep2();
            },
          }, "📐 精准样机合成（0成本）"),
          el("button", {
            type: "button",
            class: "wp-pill wp-pill-sm" + (isAiMode ? " is-active" : ""),
            "aria-pressed": String(isAiMode),
            onClick: () => {
              if (st.mockupDisplayMode === "ai") return;
              st.mockupDisplayMode = "ai";
              scheduleSave();
              renderStep2();
            },
          }, "✨ AI 实景桌搭样机")
        )
      ),
      el("div", { class: "wp-param-group" },
        el("span", { class: "wp-param-label" }, "封面比例"),
        el("div", { class: "wp-pills", role: "group", "aria-label": "样机封面比例" },
          ...MOCKUP_ASPECTS.map((opt) =>
            el("button", {
              type: "button",
              class: "wp-pill wp-pill-sm" + (st.mockupAspect === opt.id ? " is-active" : ""),
              "aria-pressed": String(st.mockupAspect === opt.id),
              onClick: () => {
                if (st.mockupAspect === opt.id) return;
                st.mockupAspect = opt.id;
                scheduleSave();
                if (!isAiMode && (readySlots.length || hasMaster)) {
                  void refreshMockup({ silent: false });
                } else {
                  renderStep2();
                }
              },
            }, opt.label)
          )
        )
      ),
      el("div", { class: "wp-param-group" },
        el("span", { class: "wp-param-label" }, "棚拍底板"),
        el("div", { class: "wp-pills", role: "group", "aria-label": "棚拍底板颜色" },
          ...MOCKUP_BACKDROPS.map((opt) =>
            el("button", {
              type: "button",
              class: "wp-pill wp-pill-sm" + (st.mockupBackdrop === opt.id ? " is-active" : ""),
              "aria-pressed": String(st.mockupBackdrop === opt.id),
              onClick: () => {
                if (st.mockupBackdrop === opt.id) return;
                st.mockupBackdrop = opt.id;
                scheduleSave();
                if (!isAiMode && (readySlots.length || hasMaster)) {
                  void refreshMockup({ silent: false });
                } else {
                  renderStep2();
                }
              },
            }, opt.label)
          )
        )
      )
    );

    const heroCard = el("div", { class: "wp-hero-card" },
      el("div", { class: "wp-section-head" },
        el("div", null,
          el("h3", { class: "wp-section-title", style: { fontSize: "15px" } }, "🖼️ 首页多设备展示样图"),
          el("p", { class: "wp-section-sub" }, "电脑屏 + 笔记本 + 平板 + 手机 + 手表一图同框，适合小红书 / 公众号展示首图")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          isAiMode
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: aiMockupSubmitting || (!st.mockupPath && !st.masterImagePath),
                onClick: () => void handleGenerateAiMockup(),
              }, st.aiMockupPath ? "✨ 重新生成 AI 实景桌搭" : "✨ 生成 AI 实景桌搭样机")
            : el("button", {
                type: "button",
                class: "btn btn-sm",
                disabled: mockupLoading || (!readySlots.length && !hasMaster),
                onClick: () => void refreshMockup({ silent: false }),
              }, "↻ 刷新样机"),
          activeHeroPath
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => openMediaLightbox({ items: [{ path: activeHeroPath, title: isAiMode ? "AI 实景桌搭样机" : "多设备展示首图" }], index: 0 }),
              }, "🔍 查看大图")
            : null,
          activeHeroPath
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => void saveImageFile({ path: activeHeroPath, title: `${st.suiteName || "壁纸五件套"}_多设备首图` }),
              }, "⬇️ 保存首图")
            : null
        )
      ),
      heroControls,
      el("div", { class: "wp-hero-stage" }, heroStageInner)
    );

    // 5-Device Wallpapers Grid
    const deviceGrid = el("div", { class: "wp-device-grid" });
    const allDoneItemsForLightbox = readySlots.map((rs) => ({
      path: rs.imagePath,
      title: `${rs.label}（${rs.ratio} · ${buildWallpaperTargetPixels(rs, st.finalResolution).label}）`,
      imageId: rs.imageId,
      runId: rs.runId,
    }));

    activeSlots.forEach((slot) => {
      const px = buildWallpaperTargetPixels(slot, st.finalResolution);
      const isDone = slot.status === "done" && Boolean(slot.imagePath);
      const isRunning = slot.status === "queued" || slot.status === "running";
      const isFailed = slot.status === "failed" || slot.status === "canceled";

      const statusText = isDone ? "已完成" : isRunning ? "绘制中…" : isFailed ? "失败" : "待生成";
      const statusCls = isDone ? "is-done" : isRunning ? "is-running" : isFailed ? "is-failed" : "";

      let mediaChildren = [];
      if (isDone) {
        mediaChildren = [
          el("img", {
            src: localImg(slot.thumbPath || slot.imagePath, 640),
            alt: `${slot.label}壁纸`,
            loading: "lazy",
            onClick: () => {
              const idx = Math.max(0, allDoneItemsForLightbox.findIndex((it) => it.path === slot.imagePath));
              openMediaLightbox({ items: allDoneItemsForLightbox, index: idx });
            },
          }),
        ];
      } else if (isRunning && slot.imagePath) {
        mediaChildren = [
          el("img", {
            src: localImg(slot.thumbPath || slot.imagePath, 640),
            alt: `${slot.label}壁纸（重绘中）`,
            loading: "lazy",
          }),
          el("div", { class: "wp-device-redraw-overlay" },
            el("div", { class: "wp-breath-ring", "aria-hidden": "true" }),
            el("span", null, `正在重绘 ${slot.label}…`)
          ),
        ];
      } else if (isRunning) {
        mediaChildren = [
          el("div", { class: "wp-progress-box" },
            el("div", { class: "wp-breath-ring", "aria-hidden": "true" }),
            el("span", null, `正在绘制 ${slot.label}（${slot.ratio}）…`)
          ),
        ];
      } else if (isFailed) {
        mediaChildren = [
          el("div", { class: "wp-error-box" },
            el("strong", null, "生成未完成"),
            el("span", null, (slot.error || "请点击下方单独重绘").slice(0, 72))
          ),
        ];
      } else {
        mediaChildren = [
          el("div", { class: "wp-progress-box" },
            el("span", { style: { fontSize: "24px", opacity: "0.5" }, "aria-hidden": "true" }, slot.icon || "🖼️"),
            el("span", null, `${slot.ratio} · ${px.label}`)
          ),
        ];
      }

      deviceGrid.appendChild(
        el("article", { class: "wp-device-card" },
          el("div", { class: "wp-device-card-head" },
            el("div", { class: "wp-device-card-title" },
              el("span", { "aria-hidden": "true" }, slot.icon || "🖼️"),
              el("span", null, slot.label)
            ),
            el("span", { class: `wp-status-pill ${statusCls}`.trim() }, statusText)
          ),
          el("div", { class: "wp-device-media" }, ...mediaChildren),
          el("div", { class: "wp-device-card-foot" },
            el("span", { class: "wp-device-meta-sub" }, `${slot.ratio} · ${px.label}`),
            el("div", { class: "row", style: { gap: "4px" } },
              el("button", {
                type: "button",
                class: "btn btn-sm",
                disabled: batchSubmitting || !hasMaster || isRunning,
                title: `只重绘「${slot.label}」，完成后自动刷新多设备首图`,
                onClick: () => void handleBatchGenerate([slot]),
              }, "↻ 重绘"),
              isDone
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    title: "查看大图",
                    onClick: () => {
                      const idx = Math.max(0, allDoneItemsForLightbox.findIndex((it) => it.path === slot.imagePath));
                      openMediaLightbox({ items: allDoneItemsForLightbox, index: idx });
                    },
                  }, "🔍")
                : null,
              isDone
                ? el("button", {
                    type: "button",
                    class: "btn btn-sm",
                    title: "下载此端壁纸",
                    onClick: () =>
                      void saveImageFile({
                        imageId: slot.imageId,
                        path: slot.imagePath,
                        title: `${st.suiteName || "壁纸五件套"}_${slot.label}_${px.label}`,
                      }),
                  }, "⬇️")
                : null
            )
          )
        )
      );
    });

    const gridSection = el("div", { class: "wp-field-block" },
      el("div", { class: "wp-field-label" },
        el("span", null, `真实壁纸成品（${readySlots.length}/${activeSlots.length} 张已完成）`),
        el("span", { class: "muted", style: { fontWeight: "400" } }, "支持单端独立重绘，完成后自动更新上方多设备展示首图")
      ),
      deviceGrid
    );

    step2Host.append(configCard, heroCard, gridSection);
    scrollHost.scrollTop = savedScrollTop;
  }

  function renderDeliveryBar() {
    clear(deliveryHost);
    const readyCnt = doneSlots().length;
    const exactCb = el("input", { type: "checkbox", checked: st.exactResize !== false });
    exactCb.checked = st.exactResize !== false;
    exactCb.addEventListener("change", () => {
      st.exactResize = exactCb.checked;
      scheduleSave();
    });

    const mockupCb = el("input", { type: "checkbox", checked: st.includeMockup !== false });
    mockupCb.checked = st.includeMockup !== false;
    mockupCb.addEventListener("change", () => {
      st.includeMockup = mockupCb.checked;
      scheduleSave();
    });

    deliveryHost.append(
      el("div", { class: "wp-delivery-opts" },
        el("label", { class: "wp-check-label" }, exactCb, el("span", null, "按各设备标准像素精确裁切导出")),
        el("label", { class: "wp-check-label" }, mockupCb, el("span", null, "一并打包首页多设备展示样图"))
      ),
      el("div", { class: "wp-delivery-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: readyCnt === 0,
          onClick: () => void handleExport("zip"),
        }, `📦 打包下载 ZIP${readyCnt ? ` (${readyCnt})` : ""}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: readyCnt === 0,
          onClick: () => void handleExport("pick_dir"),
        }, "📁 存到指定文件夹"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: readyCnt === 0 && !st.mockupPath && !st.aiMockupPath,
          onClick: () => void handleOpenPublish(),
        }, "🚀 一键发布到平台")
      )
    );
  }

  function renderAll() {
    if (disposed) return;
    renderHeader();
    renderStep1();
    renderStep2();
    renderDeliveryBar();
  }

  // Paste image anywhere in the workspace to import reference image
  const onPaste = (ev) => {
    if (disposed || !root.isConnected) return;
    const items = ev.clipboardData?.items;
    if (!items) return;
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      if (it.kind === "file" && it.type.startsWith("image/")) {
        const f = it.getAsFile();
        if (f) {
          ev.preventDefault();
          void uploadLocalImageFile(f, { lockAsMaster: false });
          return;
        }
      }
    }
  };
  root.addEventListener("paste", onPaste);

  // Real-time SSE sync
  const unsubEvents = onEvent((msg) => {
    if (disposed || !root.isConnected) {
      unsubEvents();
      return;
    }
    if (msg.type === "sse_reconnected") {
      const activeRuns = new Set();
      (st.samples || []).forEach((s) => {
        if ((s.status === "queued" || s.status === "running") && s.runId) activeRuns.add(s.runId);
      });
      (st.slots || []).forEach((s) => {
        if ((s.status === "queued" || s.status === "running") && s.runId) activeRuns.add(s.runId);
      });
      if ((st.aiMockupStatus === "queued" || st.aiMockupStatus === "running") && st.aiMockupRunId) {
        activeRuns.add(st.aiMockupRunId);
      }
      activeRuns.forEach((rid) => scheduleRunSync(rid));
      return;
    }
    if (
      msg.type === "account" ||
      msg.type === "balance" ||
      (msg.type === "job" && msg.data?.type === "balance")
    ) {
      void refreshEconomyState().then(() => {
        void refreshStep1Quote();
        void refreshStep2Quote();
      });
      return;
    }
    if (msg.type !== "job" && msg.type !== "run") return;
    const rid = msg.data?.runId || msg.data?.id;
    if (rid && isTrackedRunId(rid)) {
      scheduleRunSync(rid);
    }
  });

  ctx?.setViewLifecycle?.(root, {
    beforeLeave: async () => {
      if (saveTimer || savingNow || pendingSave) {
        await saveSuiteNow({ silent: true });
      }
    },
    onUnmount: () => {
      disposed = true;
      unsubEvents();
      root.removeEventListener("paste", onPaste);
      if (saveTimer) clearTimeout(saveTimer);
      if (mockupDebounce) clearTimeout(mockupDebounce);
      pendingRunSync.forEach((t) => clearTimeout(t));
      pendingRunSync.clear();
    },
  });

  // Initial paint immediately, then hydrate from backend in parallel
  renderAll();

  const [stylesRes, modelsRes, suitesRes, templatesRes] = await Promise.all([
    api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
    api("GET", "/api/models").catch(() => ({})),
    api("GET", "/api/docs/wallpaper_suite").catch(() => ({ items: [] })),
    api("GET", "/api/docs/wallpaper_template").catch(() => ({ items: [] })),
    refreshEconomyState(),
  ]);
  if (disposed || !root.isConnected) return;

  styles = Array.isArray(stylesRes?.items) ? stylesRes.items : (Array.isArray(stylesRes?.styles) ? stylesRes.styles : []);
  modRes = modelsRes || {};
  savedSuites = Array.isArray(suitesRes?.items) ? suitesRes.items : [];
  savedTemplates = Array.isArray(templatesRes?.items) ? templatesRes.items : [];

  if (!params?.fresh && savedSuites.length > 0) {
    const latest = savedSuites[0];
    try {
      const got = await api("GET", `/api/docs/wallpaper_suite/${encodeURIComponent(latest.id)}`);
      if (!disposed) st = hydrateSuiteFromDoc(got?.doc || latest);
    } catch {
      st = hydrateSuiteFromDoc(latest);
    }
  } else {
    st.modelRef = resolveDefaultModelRef(modRes);
  }

  if (params?.theme) st.theme = String(params.theme);
  if (params?.style) st.style = String(params.style);
  if (disposed || !root.isConnected) return;

  renderAll();
  void refreshStep1Quote();
  void refreshStep2Quote();

  // Resume any in-flight jobs if the user reloaded while generating
  const resumeRuns = new Set();
  (st.samples || []).forEach((s) => {
    if ((s.status === "queued" || s.status === "running") && s.runId) resumeRuns.add(s.runId);
  });
  (st.slots || []).forEach((s) => {
    if ((s.status === "queued" || s.status === "running") && s.runId) resumeRuns.add(s.runId);
  });
  if ((st.aiMockupStatus === "queued" || st.aiMockupStatus === "running") && st.aiMockupRunId) {
    resumeRuns.add(st.aiMockupRunId);
  }
  resumeRuns.forEach((rid) => void syncRunFromServer(rid));
}
