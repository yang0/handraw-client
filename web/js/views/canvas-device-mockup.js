import {
  api as defaultApi,
  clear as defaultClear,
  el as defaultEl,
  localImg,
  onEvent,
  toast as defaultToast,
} from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { openPublishModal as defaultOpenPublishModal } from "./publish-modal.js";

const MOCKUP_ASPECTS = [
  { id: "4:3", label: "4:3" },
  { id: "3:4", label: "3:4" },
  { id: "16:9", label: "16:9" },
];

const MOCKUP_BACKDROPS = [
  { id: "auto", label: "自动" },
  { id: "light", label: "浅色" },
  { id: "dark", label: "深色" },
];

const RESOLUTION_TIERS = [
  { id: "1k", label: "1K" },
  { id: "2k", label: "2K" },
  { id: "4k", label: "4K" },
];

const VALID_MOCKUP_DEVICES = new Set(["pc", "laptop", "pad", "phone", "watch"]);

const WALLPAPER_PACK_PRESETS_DATA = {
  classic: {
    id: "classic",
    label: "经典五端",
    desc: "台式宽屏 + 笔记本 + 平板 + 手机 + 手表",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "台式宽屏",
        ratio: "16:9",
        fileName: "01_台式宽屏_16x9",
        hint: "横屏大视野全景延展构图，左右舒展平衡，适合桌面宽屏壁纸",
      },
      {
        id: "laptop",
        device: "laptop",
        icon: "💻",
        label: "笔记本",
        ratio: "3:2",
        fileName: "02_笔记本_3x2",
        hint: "3:2 均衡构图，底部预留清爽 Dock 呼吸空间，主体清晰舒展",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        fileName: "03_平板Pad_4x3",
        hint: "4:3 均衡构图，主体稳定居中偏下，适配平板桌面与分屏视野",
      },
      {
        id: "phone",
        device: "phone",
        icon: "📱",
        label: "手机",
        ratio: "9:16",
        fileName: "04_手机_9x16",
        hint: "竖屏构图，顶部 22% 留出干净纯背景作为锁屏时钟区，主体位于画面中下部",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "4:5",
        fileName: "05_手表_4x5",
        hint: "表盘极简微距构图，核心视觉主体居中突出，边缘干净低干扰",
      },
    ],
  },
  creator: {
    id: "creator",
    label: "双手机创作者",
    desc: "PC 桌面 + 手机锁屏 + 手机主屏 + 平板 + 手表",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "PC 桌面",
        ratio: "16:9",
        fileName: "01_PC桌面_16x9",
        hint: "横屏大视野桌面壁纸，左侧略留简洁呼吸空间方便摆放图标",
      },
      {
        id: "phone_lock",
        device: "phone",
        icon: "🔒",
        label: "手机锁屏",
        ratio: "9:16",
        fileName: "02_手机锁屏_9x16",
        hint: "手机锁屏壁纸，顶部 25% 保持干净留白便于清晰展示时间日期，核心主体位于中下部",
      },
      {
        id: "phone_home",
        device: "phone",
        icon: "📱",
        label: "手机主屏",
        ratio: "9:16",
        fileName: "03_手机主屏_9x16",
        hint: "手机主屏壁纸，整体极简通透留白充足，低对比不抢眼，方便摆放应用图标",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        fileName: "04_平板Pad_4x3",
        hint: "平板桌面均衡构图，边缘干净，横竖展示俱佳",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "4:5",
        fileName: "05_手表_4x5",
        hint: "表盘极简居中构图，提炼最具代表性的核心元素，边缘干净清爽",
      },
    ],
  },
  ultrawide: {
    id: "ultrawide",
    label: "带鱼屏五件套",
    desc: "PC 桌面 + 带鱼屏 21:9 + 平板 + 手机 + 手表 1:1",
    slots: [
      {
        id: "pc",
        device: "pc",
        icon: "🖥️",
        label: "PC 桌面",
        ratio: "16:9",
        fileName: "01_PC桌面_16x9",
        hint: "标准 16:9 宽屏桌面延展构图，画面完整舒展",
      },
      {
        id: "ultrawide",
        device: "pc",
        icon: "🎞️",
        label: "带鱼屏",
        ratio: "21:9",
        fileName: "02_带鱼屏_21x9",
        hint: "21:9 超宽电影画幅全景横向延展，左右自然拓展景深与环境氛围，严禁拉伸变形",
      },
      {
        id: "pad",
        device: "pad",
        icon: "📲",
        label: "平板 Pad",
        ratio: "4:3",
        fileName: "03_平板Pad_4x3",
        hint: "4:3 均衡构图，主体稳定完整",
      },
      {
        id: "phone",
        device: "phone",
        icon: "📱",
        label: "手机",
        ratio: "9:16",
        fileName: "04_手机_9x16",
        hint: "竖屏 9:16 构图，顶部 22% 干净留白供锁屏时钟使用，主体位于中下部",
      },
      {
        id: "watch",
        device: "watch",
        icon: "⌚",
        label: "手表",
        ratio: "1:1",
        fileName: "05_手表_1x1",
        hint: "1:1 方形表盘极简居中构图，聚焦单一核心视觉元素，四周干净",
      },
    ],
  },
};

// Runtime-only controller state keyed by node.id (never persisted to doc JSON).
const mockupRuntimeMap = new Map();

function getMockupRuntime(nodeId) {
  const key = String(nodeId || "default");
  let rt = mockupRuntimeMap.get(key);
  if (!rt) {
    rt = {
      timer: null,
      seq: 0,
      inFlightSig: "",
      loadingMockup: false,
      error: "",
      exportingMode: "",
      aiLoading: false,
      aiRunId: "",
      aiImageId: "",
      aiPollTimer: null,
      unsubEvent: null,
    };
    mockupRuntimeMap.set(key, rt);
  }
  return rt;
}

/**
 * Returns the 3 built-in multi-device wallpaper pack presets keyed by id
 * (`classic`, `creator`, `ultrawide`), cloned cleanly so callers cannot mutate shared state.
 */
export function getWallpaperPackPresets() {
  const out = {};
  for (const [k, pack] of Object.entries(WALLPAPER_PACK_PRESETS_DATA)) {
    out[k] = {
      ...pack,
      slots: pack.slots.map((s) => ({ ...s })),
    };
  }
  return out;
}

function normalizeResolutionTier(raw = "2k") {
  const s = String(raw || "2k").trim().toLowerCase();
  if (s === "1k" || s === "2k" || s === "4k") return s;
  return "2k";
}

function normalizeAspect(raw = "4:3") {
  const s = String(raw || "4:3").trim();
  if (s === "3:4" || s === "16:9") return s;
  return "4:3";
}

function normalizeBackdrop(raw = "auto") {
  const s = String(raw || "auto").trim().toLowerCase();
  if (s === "light" || s === "dark") return s;
  return "auto";
}

function normalizePackId(raw = "classic") {
  const s = String(raw || "classic").trim().toLowerCase();
  if (WALLPAPER_PACK_PRESETS_DATA[s]) return s;
  return "classic";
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

function extractBaseName(p = "") {
  const s = String(p || "").trim();
  if (!s) return "";
  const segs = s.split(/[\\/]/);
  return segs[segs.length - 1] || "";
}

function inferRatioFromDims(w, h) {
  const wf = Number(w || 0);
  const hf = Number(h || 0);
  if (!(wf > 0 && hf > 0)) return "";
  const r = wf / hf;
  const known = [
    ["21:9", 21 / 9],
    ["16:9", 16 / 9],
    ["3:2", 3 / 2],
    ["4:3", 4 / 3],
    ["1:1", 1],
    ["4:5", 4 / 5],
    ["3:4", 3 / 4],
    ["9:16", 9 / 16],
  ];
  let best = "";
  let bestDiff = 0.08;
  for (const [label, val] of known) {
    const diff = Math.abs(r - val) / val;
    if (diff < bestDiff) {
      bestDiff = diff;
      best = label;
    }
  }
  return best;
}

function normalizeUpstreamImage(raw, idx = 0) {
  if (!raw) return null;
  if (typeof raw === "string") {
    const p = raw.trim();
    if (!p) return null;
    return {
      path: p,
      remoteUrl: "",
      fileName: extractBaseName(p),
      ratio: "",
      label: "",
      device: "",
      theme: "",
      idx,
    };
  }
  if (typeof raw === "object") {
    const status = String(raw.status || "").trim().toLowerCase();
    if (status && status !== "done" && status !== "completed" && status !== "success") {
      return null;
    }
    const p = String(raw.path || raw.imagePath || raw.localPath || raw.thumb || "").trim();
    const remoteUrl = String(raw.remoteUrl || raw.url || "").trim();
    if (!p && !remoteUrl) return null;
    const fileName = String(raw.fileName || raw.filename || raw.name || extractBaseName(p)).trim();
    const ratio = String(raw.ratio || inferRatioFromDims(raw.width, raw.height) || "").trim();
    return {
      path: p,
      remoteUrl,
      fileName,
      ratio,
      label: String(raw.label || raw.title || "").trim(),
      device: String(raw.device || raw.slotId || "").trim().toLowerCase(),
      theme: String(raw.theme || raw.prompt || "").trim(),
      idx,
    };
  }
  return null;
}

function normalizeMasterImage(raw) {
  if (!raw) return { path: "", remoteUrl: "" };
  if (typeof raw === "string") return { path: raw.trim(), remoteUrl: "" };
  if (typeof raw === "object") {
    return {
      path: String(raw.path || raw.imagePath || raw.localPath || raw.thumb || "").trim(),
      remoteUrl: String(raw.remoteUrl || raw.url || "").trim(),
    };
  }
  return { path: "", remoteUrl: "" };
}

function scoreImageForSlot(img, slot) {
  const hay = `${img.fileName} ${img.label} ${img.device} ${img.theme}`.toLowerCase();
  const slotId = String(slot.id || "").toLowerCase();
  const slotDev = String(slot.device || "").toLowerCase();
  const slotFile = String(slot.fileName || "").toLowerCase();
  const slotLabel = String(slot.label || "").toLowerCase();
  const ratioSlug = String(slot.ratio || "").replace(":", "x").toLowerCase();

  let score = 0;
  if (slotFile && img.fileName.toLowerCase().includes(slotFile)) score += 100;
  if (img.device && img.device === slotId) score += 90;
  if (slotId === "phone_lock" && (hay.includes("锁屏") || hay.includes("phone_lock"))) score += 85;
  if (slotId === "phone_home" && (hay.includes("主屏") || hay.includes("phone_home"))) score += 85;
  if (slotId === "ultrawide" && (hay.includes("带鱼屏") || hay.includes("ultrawide") || hay.includes("21x9") || hay.includes("21:9"))) score += 85;
  if (slotLabel && hay.includes(slotLabel)) score += 70;

  const devKeywords = {
    pc: ["台式", "pc", "desktop", "monitor", "桌面"],
    laptop: ["笔记本", "laptop", "macbook", "notebook"],
    pad: ["平板", "pad", "ipad", "tablet"],
    phone: ["手机", "phone", "iphone", "mobile"],
    watch: ["手表", "表盘", "watch"],
  };
  if (img.device && img.device === slotDev) score += 45;
  const kws = devKeywords[slotDev] || [];
  if (kws.some((kw) => hay.includes(kw))) score += 40;

  if (img.ratio && img.ratio === slot.ratio) score += 35;
  if (ratioSlug && hay.includes(ratioSlug)) score += 30;
  if (slot.ratio && hay.includes(slot.ratio.toLowerCase())) score += 25;

  return score;
}

function mapUpstreamImagesToSlots(pack, upstreamImages, master) {
  const slots = pack.slots.map((s) => ({ ...s }));
  const pool = (Array.isArray(upstreamImages) ? upstreamImages : [])
    .map((raw, idx) => normalizeUpstreamImage(raw, idx))
    .filter(Boolean);
  const used = new Set();
  const assigned = slots.map((s) => ({
    ...s,
    imagePath: "",
    remoteUrl: "",
    isFallback: false,
  }));

  // Pass 1: greedy best-score match (explicit filename / device / label / ratio hints)
  const pairs = [];
  assigned.forEach((slot, sIdx) => {
    pool.forEach((img, iIdx) => {
      const sc = scoreImageForSlot(img, slot);
      if (sc > 0) pairs.push({ sIdx, iIdx, sc });
    });
  });
  pairs.sort((a, b) => b.sc - a.sc || a.sIdx - b.sIdx || a.iIdx - b.iIdx);
  const filledSlot = new Set();
  for (const p of pairs) {
    if (filledSlot.has(p.sIdx) || used.has(p.iIdx)) continue;
    filledSlot.add(p.sIdx);
    used.add(p.iIdx);
    assigned[p.sIdx].imagePath = pool[p.iIdx].path;
    assigned[p.sIdx].remoteUrl = pool[p.iIdx].remoteUrl;
  }

  // Pass 2: assign any remaining unused upstream images in order
  let cursor = 0;
  for (let sIdx = 0; sIdx < assigned.length; sIdx++) {
    if (filledSlot.has(sIdx)) continue;
    while (cursor < pool.length && used.has(cursor)) cursor++;
    if (cursor >= pool.length) break;
    used.add(cursor);
    filledSlot.add(sIdx);
    assigned[sIdx].imagePath = pool[cursor].path;
    assigned[sIdx].remoteUrl = pool[cursor].remoteUrl;
    cursor++;
  }

  // Pass 3: fill any remaining empty slots with upstream master fallback
  const masterPath = master?.path || "";
  const masterRemote = master?.remoteUrl || "";
  if (masterPath || masterRemote) {
    for (let sIdx = 0; sIdx < assigned.length; sIdx++) {
      if (filledSlot.has(sIdx)) continue;
      assigned[sIdx].imagePath = masterPath;
      assigned[sIdx].remoteUrl = masterRemote;
      assigned[sIdx].isFallback = true;
    }
  }

  return { mappedSlots: assigned, upstreamPool: pool };
}

function sanitizeFileToken(raw = "", fallback = "wallpaper") {
  const clean = String(raw || "")
    .trim()
    .replace(/[\\/:*?"<>|\s]+/g, "_")
    .replace(/_+/g, "_")
    .replace(/^_+|_+$/g, "");
  return clean ? clean.slice(0, 48) : fallback;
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

function openNodeLightbox(ctx, path, title, items = null) {
  if (!path) return;
  const list = Array.isArray(items) && items.length
    ? items
    : [{ path, title: title || "大图预览" }];
  const idx = Math.max(0, list.findIndex((it) => it.path === path));
  if (typeof ctx?.openLightbox === "function") {
    if (ctx.openLightbox.length >= 2) {
      ctx.openLightbox(path, title || "大图预览");
      return;
    }
    ctx.openLightbox({ items: list, index: idx, title: title || "大图预览" });
    return;
  }
  openMediaLightbox({ items: list, index: idx, title: title || "大图预览" });
}

/**
 * Collects ordered output image paths for downstream nodes (e.g. `device_mockup -> post`).
 * Places active showcase cover (`node.mockupPath` / `node.aiDeskPath`) first,
 * followed by unique upstream device wallpaper paths.
 */
export function collectDeviceMockupOutputImages(node, upstreamImages = null) {
  if (!node || typeof node !== "object") return [];
  const out = [];
  const seen = new Set();
  const push = (raw) => {
    const p = typeof raw === "string"
      ? raw.trim()
      : String(raw?.path || raw?.imagePath || raw?.localPath || "").trim();
    if (!p || seen.has(p)) return;
    seen.add(p);
    out.push(p);
  };

  if (node.previewMode === "ai" && node.aiDeskPath) {
    push(node.aiDeskPath);
    push(node.mockupPath);
  } else {
    push(node.mockupPath);
    push(node.aiDeskPath);
  }

  const extras = Array.isArray(upstreamImages) && upstreamImages.length
    ? upstreamImages
    : (Array.isArray(node.slotImagePaths) ? node.slotImagePaths : []);
  for (const item of extras) push(item);
  return out;
}

function buildAiDeskGeneratePayload(node, suiteTitle, masterPath) {
  const refs = [];
  const refSpecs = [];
  if (node.mockupPath) {
    refs.push(node.mockupPath);
    refSpecs.push({
      path: node.mockupPath,
      localPath: node.mockupPath,
      role: "构图姿势",
      label: "多设备布局图",
      fidelity: "high",
      note: "严格遵循该图的多设备排布与每个设备屏幕内展示的壁纸画面内容，将台式显示器、笔记本电脑、平板电脑、智能手机与智能手表真实自然地置于柔和光影的极简高质感实景桌面棚拍环境中",
    });
  }
  if (masterPath) {
    refs.push(masterPath);
    refSpecs.push({
      path: masterPath,
      localPath: masterPath,
      role: "画风质感",
      label: "定稿原图",
      fidelity: "high",
      note: "确保各个设备屏幕中显示的壁纸画风、色彩与主体细节和定稿原图保持高度一致",
    });
  }
  const backdropCue =
    node.backdrop === "dark"
      ? "深色调高级暗光书桌环境，屏幕发出柔和微光"
      : node.backdrop === "light"
        ? "明亮清爽原木浅色桌面，自然晨光柔和洒落"
        : "与壁纸主色和谐呼应的高级极简美学桌面实景棚拍，柔和自然光影";

  return {
    mode: "single",
    title: `${suiteTitle || "壁纸五件套"} · 实景桌搭样机`,
    originalRequest: `${suiteTitle || "壁纸五件套"} 多设备实景桌搭展示图`,
    resolution: normalizeResolutionTier(node.resolutionTier) === "1k" ? "1k" : "2k",
    quality: "standard",
    directPrompt: false,
    suppressGraphicTextSuffix: true,
    items: [
      {
        theme: `高质感多设备数码桌搭实景展示摄影：桌面上整齐陈列台式显示器、笔记本电脑、平板、手机与智能手表，各设备屏幕清晰亮屏展示同套壁纸作品，${backdropCue}，浅景深商业级产品摄影，画面干净无额外水印或杂乱文字`,
        style: "",
        layout: "",
        ratio: normalizeAspect(node.aspect),
        mode: "pure-image",
        suppressGraphicTextSuffix: true,
        refs,
        refSpecs,
      },
    ],
  };
}

/**
 * Renders the generic `device_mockup` Canvas node body.
 */
export function renderDeviceMockupNode(node, body, ctx = {}) {
  const apiFn = ctx.api || defaultApi;
  const el = ctx.el || defaultEl;
  const clear = ctx.clear || defaultClear;
  const toast = ctx.toast || defaultToast;
  const openPublishModal = ctx.openPublishModal || defaultOpenPublishModal;

  node.packPreset = normalizePackId(node.packPreset);
  node.aspect = normalizeAspect(node.aspect);
  node.backdrop = normalizeBackdrop(node.backdrop);
  node.resolutionTier = normalizeResolutionTier(node.resolutionTier);
  if (node.previewMode !== "ai" && node.previewMode !== "precise") {
    node.previewMode = "precise";
  }

  const presets = getWallpaperPackPresets();
  const pack = presets[node.packPreset] || presets.classic;
  const rawUpstream = typeof ctx.getUpstreamImages === "function" ? ctx.getUpstreamImages(node.id) : [];
  const rawMaster = typeof ctx.getUpstreamMasterImage === "function" ? ctx.getUpstreamMasterImage(node.id) : "";
  const master = normalizeMasterImage(rawMaster);
  const { mappedSlots, upstreamPool } = mapUpstreamImagesToSlots(pack, rawUpstream, master);

  // Cache concrete upstream device paths on node so collectDeviceMockupOutputImages(node) works standalone.
  const concretePaths = [];
  const seenP = new Set();
  for (const s of mappedSlots) {
    if (!s.isFallback && s.imagePath && !seenP.has(s.imagePath)) {
      seenP.add(s.imagePath);
      concretePaths.push(s.imagePath);
    }
  }
  if (!concretePaths.length && master.path) {
    concretePaths.push(master.path);
  }
  node.slotImagePaths = concretePaths;

  const filledRealCount = mappedSlots.filter((s) => !s.isFallback && (s.imagePath || s.remoteUrl)).length;
  const filledAnyCount = mappedSlots.filter((s) => s.imagePath || s.remoteUrl).length;
  const hasAnyImage = filledAnyCount > 0 || Boolean(master.path || master.remoteUrl);
  const suiteTitle = String(ctx.doc?.name || node.title || "壁纸五件套").trim() || "壁纸五件套";

  const slotSig = [
    node.packPreset,
    node.aspect,
    node.backdrop,
    master.path,
    ...mappedSlots.map((s) => `${s.id}:${s.device}:${s.imagePath}:${s.remoteUrl}`),
  ].join("|");

  const rt = getMockupRuntime(node.id);

  async function requestMockupRender({ force = false, silent = true } = {}) {
    if (!hasAnyImage) {
      if (!silent) toast("请先连接上游出图或定稿参考图节点");
      return;
    }
    if (!force && rt.inFlightSig === slotSig) return;
    if (rt.timer) {
      clearTimeout(rt.timer);
      rt.timer = null;
    }
    const seq = ++rt.seq;
    rt.inFlightSig = slotSig;
    rt.loadingMockup = true;
    rt.error = "";
    paintStage();

    try {
      const payload = {
        suiteId: String(ctx.doc?.id || node.id || "canvas_mockup").trim() || "canvas_mockup",
        title: suiteTitle,
        aspect: node.aspect,
        backdrop: node.backdrop,
        masterImagePath: master.path || "",
        slots: mappedSlots
          .filter((s) => s.imagePath || s.remoteUrl)
          .map((s) => ({
            id: s.id,
            device: inferMockupDevice(s),
            label: s.label,
            imagePath: s.imagePath || "",
            remoteUrl: s.remoteUrl || "",
          })),
      };
      const res = await apiFn("POST", "/api/wallpaper/mockup", payload);
      if (seq !== rt.seq) return;
      if (res && res.path) {
        node.mockupPath = String(res.path);
        node.mockupUrl = String(res.url || "");
        node.mockupWidth = Number(res.width || 0);
        node.mockupHeight = Number(res.height || 0);
        node.mockupDeviceCount = Number(res.deviceCount || filledAnyCount);
        node.mockupRev = (Number(node.mockupRev || 0)) + 1;
        node._mockupSig = slotSig;
        ctx.save?.();
        if (!silent) toast("多设备样机首图已刷新");
        if (typeof ctx.redraw === "function") {
          ctx.redraw();
          return;
        }
      }
    } catch (err) {
      if (seq !== rt.seq) return;
      rt.error = err?.message || "样机合成失败";
      if (!silent) toast(rt.error);
    } finally {
      if (seq === rt.seq) {
        rt.loadingMockup = false;
        rt.inFlightSig = "";
        paintStage();
      }
    }
  }

  function scheduleAutoMockup() {
    if (!hasAnyImage) return;
    if (node._mockupSig === slotSig && node.mockupPath) return;
    if (rt.inFlightSig === slotSig) return;
    if (rt.timer) clearTimeout(rt.timer);
    rt.timer = setTimeout(() => {
      rt.timer = null;
      void requestMockupRender({ force: false, silent: true });
    }, 300);
  }

  function stopAiPolling() {
    if (rt.aiPollTimer) {
      clearTimeout(rt.aiPollTimer);
      rt.aiPollTimer = null;
    }
    if (typeof rt.unsubEvent === "function") {
      try { rt.unsubEvent(); } catch {}
      rt.unsubEvent = null;
    }
  }

  async function pollAiDeskRun(runId, imageId) {
    if (!runId) return;
    try {
      const detail = await apiFn("GET", `/api/works/${encodeURIComponent(runId)}?fast=1`);
      const imgs = Array.isArray(detail?.run?.images) ? detail.run.images : [];
      const im = (imageId ? imgs.find((x) => String(x.id) === String(imageId)) : null) || imgs[0];
      if (!im) return;
      const st = String(im.status || "").toLowerCase();
      if (st === "done" && im.path) {
        stopAiPolling();
        rt.aiLoading = false;
        rt.aiRunId = "";
        rt.aiImageId = "";
        node.aiDeskPath = String(im.path);
        node.previewMode = "ai";
        ctx.save?.();
        toast("AI 实景桌搭首图已生成");
        if (typeof ctx.redraw === "function") ctx.redraw();
        else paintStage();
        return;
      }
      if (st === "failed" || st === "canceled") {
        stopAiPolling();
        rt.aiLoading = false;
        rt.aiRunId = "";
        rt.aiImageId = "";
        toast(im.error || "AI 实景桌搭生成未完成");
        paintStage();
        return;
      }
      rt.aiPollTimer = setTimeout(() => {
        void pollAiDeskRun(runId, imageId);
      }, 2200);
    } catch {
      rt.aiPollTimer = setTimeout(() => {
        void pollAiDeskRun(runId, imageId);
      }, 3000);
    }
  }

  async function handleGenerateAiDesk(btn) {
    if (rt.aiLoading) return;
    if (!node.mockupPath && !master.path) {
      toast("请先完成多设备样机或锁定定稿主图");
      return;
    }
    rt.aiLoading = true;
    const origText = btn ? btn.textContent : "";
    if (btn) {
      btn.disabled = true;
      btn.textContent = "⏳ 正在生成 AI 实景桌搭…";
    }
    paintStage();
    try {
      const payload = buildAiDeskGeneratePayload(node, suiteTitle, master.path);
      const res = await apiFn("POST", "/api/generate", payload);
      const runId = String(res?.run?.id || "");
      const imgs = Array.isArray(res?.images) ? res.images : (Array.isArray(res?.run?.images) ? res.run.images : []);
      const firstIm = imgs[0];
      if (!runId) {
        rt.aiLoading = false;
        toast("未创建生成任务，请检查生图模型配置");
        return;
      }
      rt.aiRunId = runId;
      rt.aiImageId = String(firstIm?.id || "");
      node.previewMode = "ai";
      stopAiPolling();
      if (typeof onEvent === "function") {
        rt.unsubEvent = onEvent((msg) => {
          if (!msg || (msg.type !== "job" && msg.type !== "run")) return;
          const rid = String(msg.data?.runId || msg.data?.id || "");
          if (rid && rid === rt.aiRunId) {
            void pollAiDeskRun(rt.aiRunId, rt.aiImageId);
          }
        });
      }
      toast("已提交 AI 实景桌搭任务，完成后自动切入预览");
      void pollAiDeskRun(runId, rt.aiImageId);
    } catch (err) {
      rt.aiLoading = false;
      toast(err?.message || "AI 实景桌搭提交失败");
    } finally {
      if (btn && !rt.aiLoading) {
        btn.disabled = false;
        btn.textContent = origText;
      }
      paintStage();
    }
  }

  async function handleExport(mode, btn) {
    if (rt.exportingMode) return;
    const exportSlots = mappedSlots.filter((s) => s.imagePath || s.remoteUrl);
    if (!exportSlots.length && !node.mockupPath && !node.aiDeskPath) {
      toast("当前暂无可导出的壁纸或样机图");
      return;
    }
    rt.exportingMode = mode;
    const origText = btn ? btn.textContent : "";
    if (btn) {
      btn.disabled = true;
      btn.textContent = mode === "zip" ? "⏳ 打包中…" : "⏳ 导出中…";
    }
    try {
      const reqPayload = {
        suiteName: suiteTitle,
        mode,
        exactResize: true,
        includeMockup: true,
        mockupPath: String(node.mockupPath || ""),
        aiMockupPath: String(node.aiDeskPath || ""),
        reveal: mode === "pick_dir",
        items: exportSlots.map((s) => {
          const px = buildWallpaperTargetPixels(s, node.resolutionTier);
          return {
            id: s.id,
            label: s.label,
            imagePath: s.imagePath || "",
            remoteUrl: s.remoteUrl || "",
            targetWidth: px.width,
            targetHeight: px.height,
          };
        }),
      };

      let res = null;
      try {
        res = await apiFn("POST", "/api/wallpaper/export", reqPayload);
      } catch (err) {
        const code = err?.data?.code || err?.code || "";
        if (mode === "pick_dir" && code === "pick_dir_unsupported") {
          toast("浏览器模式不支持选择目录，已自动切换为 ZIP 打包");
          res = await apiFn("POST", "/api/wallpaper/export", { ...reqPayload, mode: "zip", reveal: false });
        } else {
          throw err;
        }
      }
      if (!res || res.canceled) return;
      if (res.downloadUrl) {
        triggerBrowserDownload(res.downloadUrl, res.fileName || `${sanitizeFileToken(suiteTitle, "wallpaper")}.zip`);
        toast(`已打包导出 ${res.count || exportSlots.length} 个精准像素文件`);
      } else {
        toast(`已导出 ${res.count || exportSlots.length} 个文件到指定目录`);
      }
    } catch (err) {
      toast(err?.message || "导出失败");
    } finally {
      rt.exportingMode = "";
      if (btn) {
        btn.disabled = false;
        btn.textContent = origText;
      }
    }
  }

  async function handlePublish(btn) {
    const activeCover = node.previewMode === "ai" && node.aiDeskPath
      ? node.aiDeskPath
      : (node.mockupPath || node.aiDeskPath || "");
    const readySlots = mappedSlots.filter((s) => !s.isFallback && s.imagePath);
    if (!activeCover && !readySlots.length) {
      toast("请先生成至少一张壁纸或样机首图后再发布");
      return;
    }
    const origText = btn ? btn.textContent : "";
    if (btn) {
      btn.disabled = true;
      btn.textContent = "⏳ 打开中…";
    }
    try {
      const media = [];
      if (activeCover) {
        media.push({
          path: activeCover,
          role: "cover",
          ratio: node.aspect,
          caption: `${suiteTitle} 多设备展示首图`,
        });
      }
      for (const s of readySlots) {
        const px = buildWallpaperTargetPixels(s, node.resolutionTier);
        media.push({
          path: s.imagePath,
          role: media.length === 0 ? "cover" : "image",
          ratio: s.ratio,
          caption: `${s.label}（${s.ratio} · ${px.label}）`,
        });
      }
      const summary = readySlots
        .map((s) => `${s.label}（${s.ratio} · ${buildWallpaperTargetPixels(s, node.resolutionTier).label}）`)
        .join(" / ");
      const plainText = [
        "一套全端适配的高清壁纸五件套分享～",
        summary ? `包含规格：${summary}` : "",
        "按各设备屏幕比例自然延展重绘，原图精准像素无压缩。",
      ].filter(Boolean).join("\n");

      await openPublishModal({
        source: "post",
        draftKey: `device_mockup:${node.id}`,
        title: `${suiteTitle}｜${readySlots.length || pack.slots.length}端高清壁纸套图`,
        plainText,
        tags: ["壁纸", "手机壁纸", "电脑壁纸", "高清壁纸", "全端壁纸"],
        media,
      });
    } catch (err) {
      toast(err?.message || "打开发布弹窗失败");
    } finally {
      if (btn) {
        btn.disabled = false;
        btn.textContent = origText;
      }
    }
  }

  // ---- Build DOM ----
  clear(body);
  const root = el("div", { class: "cn-mockup-root" });

  // Live preview stage container (updated independently without resetting whole node)
  const stageEl = el("div", { class: "cn-mockup-stage" });

  function paintStage() {
    clear(stageEl);
    const activeMode = node.previewMode === "ai" && (node.aiDeskPath || rt.aiLoading) ? "ai" : "precise";
    const activePath = activeMode === "ai" ? node.aiDeskPath : node.mockupPath;
    const allLightboxItems = [];
    if (node.mockupPath) allLightboxItems.push({ path: node.mockupPath, title: `${suiteTitle} · 0 成本多设备样机` });
    if (node.aiDeskPath) allLightboxItems.push({ path: node.aiDeskPath, title: `${suiteTitle} · AI 实景桌搭` });
    for (const s of mappedSlots) {
      if (!s.isFallback && s.imagePath) {
        const px = buildWallpaperTargetPixels(s, node.resolutionTier);
        allLightboxItems.push({ path: s.imagePath, title: `${s.label}（${s.ratio} · ${px.label}）` });
      }
    }

    // Mode switch bar when AI desk shot exists or is running
    if (node.aiDeskPath || rt.aiLoading) {
      const toggleBar = el("div", { class: "cn-mockup-mode-tabs" },
        el("button", {
          type: "button",
          class: "cn-mockup-chip" + (activeMode === "precise" ? " is-active" : ""),
          "aria-pressed": activeMode === "precise" ? "true" : "false",
          onClick: () => {
            node.previewMode = "precise";
            ctx.save?.();
            paintStage();
          },
        }, "0 成本样机"),
        el("button", {
          type: "button",
          class: "cn-mockup-chip" + (activeMode === "ai" ? " is-active" : ""),
          "aria-pressed": activeMode === "ai" ? "true" : "false",
          onClick: () => {
            node.previewMode = "ai";
            ctx.save?.();
            paintStage();
          },
        }, rt.aiLoading ? "⏳ AI 桌搭生成中" : "✨ AI 实景桌搭")
      );
      stageEl.appendChild(toggleBar);
    }

    const frame = el("div", { class: "cn-mockup-frame", dataset: { aspect: node.aspect } });
    if (activePath) {
      const rev = node.mockupRev || 1;
      const img = el("img", {
        class: "cn-mockup-img",
        src: localImg(activePath, 760, String(rev)),
        alt: activeMode === "ai" ? "AI 实景桌搭预览" : "多设备样机预览",
        title: "点击查看大图",
        onClick: () => openNodeLightbox(ctx, activePath, activeMode === "ai" ? "AI 实景桌搭" : "多设备样机首图", allLightboxItems),
      });
      frame.appendChild(img);
    } else if (rt.aiLoading && activeMode === "ai") {
      frame.appendChild(el("div", { class: "cn-mockup-empty" },
        el("span", { class: "cn-mockup-spinner", "aria-hidden": "true" }),
        el("span", {}, "正在生成 AI 实景桌搭，请稍候…")
      ));
    } else if (!hasAnyImage) {
      frame.appendChild(el("div", { class: "cn-mockup-empty" },
        el("span", { class: "cn-mockup-empty-ico", "aria-hidden": "true" }, "📱"),
        el("span", {}, "连入上游出图或定稿图后自动合成五端样机")
      ));
    } else if (rt.error) {
      frame.appendChild(el("div", { class: "cn-mockup-empty is-err" },
        el("span", {}, rt.error)
      ));
    } else {
      frame.appendChild(el("div", { class: "cn-mockup-empty" },
        el("span", { class: "cn-mockup-spinner", "aria-hidden": "true" }),
        el("span", {}, "正在合成多设备样机首图…")
      ));
    }

    if (rt.loadingMockup) {
      frame.appendChild(el("div", { class: "cn-mockup-loading-badge" }, "⏳ 合成中…"));
    } else if (activeMode === "precise" && node.mockupWidth && node.mockupHeight) {
      frame.appendChild(el("div", { class: "cn-mockup-dim-badge" }, `${node.mockupWidth}×${node.mockupHeight} · 0 成本`));
    }
    stageEl.appendChild(frame);
  }

  paintStage();

  // Helper to build compact chip row (HP-001: never <select> for <=6 options)
  function makeChipRow(labelText, options, currentVal, onSelect, extraNode = null) {
    const chipsWrap = el("div", { class: "cn-mockup-chips" },
      ...options.map((opt) => {
        const active = opt.id === currentVal;
        return el("button", {
          type: "button",
          class: "cn-mockup-chip" + (active ? " is-active" : ""),
          "aria-pressed": active ? "true" : "false",
          onClick: () => {
            if (opt.id === currentVal) return;
            onSelect(opt.id);
          },
        }, opt.label);
      })
    );
    if (extraNode) chipsWrap.appendChild(extraNode);
    return el("div", { class: "cn-mockup-ctrl-row" },
      el("span", { class: "cn-mockup-ctrl-lbl" }, labelText),
      chipsWrap
    );
  }

  const refreshBtn = el("button", {
    type: "button",
    class: "cn-mockup-chip cn-mockup-refresh-btn",
    title: "立即重新合成多设备样机",
    onClick: async () => {
      const orig = refreshBtn.textContent;
      refreshBtn.disabled = true;
      refreshBtn.textContent = "⏳";
      try {
        await requestMockupRender({ force: true, silent: false });
      } finally {
        refreshBtn.disabled = false;
        refreshBtn.textContent = orig;
      }
    },
  }, "↻ 刷新");

  const controlsBox = el("div", { class: "cn-mockup-controls" },
    makeChipRow(
      "套装",
      Object.values(presets).map((p) => ({ id: p.id, label: p.label })),
      node.packPreset,
      (val) => {
        node.packPreset = val;
        node._mockupSig = "";
        ctx.save?.();
        if (typeof ctx.redraw === "function") ctx.redraw();
        else renderDeviceMockupNode(node, body, ctx);
      }
    ),
    makeChipRow("画幅", MOCKUP_ASPECTS, node.aspect, (val) => {
      node.aspect = val;
      node._mockupSig = "";
      ctx.save?.();
      if (typeof ctx.redraw === "function") ctx.redraw();
      else renderDeviceMockupNode(node, body, ctx);
    }, refreshBtn),
    makeChipRow("背景", MOCKUP_BACKDROPS, node.backdrop, (val) => {
      node.backdrop = val;
      node._mockupSig = "";
      ctx.save?.();
      if (typeof ctx.redraw === "function") ctx.redraw();
      else renderDeviceMockupNode(node, body, ctx);
    }),
    makeChipRow("像素", RESOLUTION_TIERS, node.resolutionTier, (val) => {
      node.resolutionTier = val;
      ctx.save?.();
      if (typeof ctx.redraw === "function") ctx.redraw();
      else renderDeviceMockupNode(node, body, ctx);
    })
  );

  // Compact device slot mapping strip
  const slotsBox = el("div", { class: "cn-mockup-slots" },
    ...mappedSlots.map((s) => {
      const px = buildWallpaperTargetPixels(s, node.resolutionTier);
      const stateCls = s.imagePath || s.remoteUrl
        ? (s.isFallback ? " is-fallback" : " is-ready")
        : " is-empty";
      const statusTitle = s.isFallback
        ? `${s.label}（暂用定稿主图占位 · 导出 ${px.label}）`
        : (s.imagePath ? `${s.label}（已就绪 · 导出 ${px.label}，点击预览）` : `${s.label}（等待上游出图 · ${px.label}）`);
      return el("button", {
        type: "button",
        class: "cn-mockup-slot-pill" + stateCls,
        title: statusTitle,
        disabled: !s.imagePath,
        onClick: () => {
          if (s.imagePath) openNodeLightbox(ctx, s.imagePath, `${s.label}（${s.ratio} · ${px.label}）`);
        },
      },
        el("span", { class: "cn-mockup-slot-dot", "aria-hidden": "true" }),
        el("span", { class: "cn-mockup-slot-name" }, `${s.icon} ${s.label}`),
        el("span", { class: "cn-mockup-slot-px" }, px.label)
      );
    })
  );

  const aiDeskBtn = el("button", {
    type: "button",
    class: "btn btn-sm cn-mockup-ai-btn",
    disabled: rt.aiLoading || (!node.mockupPath && !master.path),
    onClick: () => void handleGenerateAiDesk(aiDeskBtn),
  }, rt.aiLoading ? "⏳ 正在生成 AI 实景桌搭…" : (node.aiDeskPath ? "✨ 重新生成 AI 实景桌搭" : "✨ 生成 AI 实景桌搭"));

  const zipBtn = el("button", {
    type: "button",
    class: "btn btn-sm cn-mockup-act-btn",
    disabled: !hasAnyImage && !node.mockupPath,
    onClick: () => void handleExport("zip", zipBtn),
  }, "📦 导出精准像素 ZIP");

  const dirBtn = el("button", {
    type: "button",
    class: "btn btn-sm cn-mockup-act-btn",
    disabled: !hasAnyImage && !node.mockupPath,
    onClick: () => void handleExport("pick_dir", dirBtn),
  }, "📂 导出到目录");

  const pubBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary cn-mockup-act-btn",
    disabled: !hasAnyImage && !node.mockupPath && !node.aiDeskPath,
    onClick: () => void handlePublish(pubBtn),
  }, "🚀 一键发布");

  const statusLine = el("div", { class: "cn-mockup-status" },
    `已匹配 ${filledRealCount}/${pack.slots.length} 端成图` +
      (upstreamPool.length > 0 ? ` · 上游共 ${upstreamPool.length} 张` : "") +
      (filledRealCount < pack.slots.length && master.path ? " · 空缺位已用定稿图补位" : "")
  );

  const actionsBar = el("div", { class: "cn-mockup-actions" },
    aiDeskBtn,
    el("div", { class: "cn-mockup-export-row" }, zipBtn, dirBtn),
    pubBtn
  );

  root.append(stageEl, statusLine, controlsBox, slotsBox, actionsBar);
  body.appendChild(root);

  // Trigger debounced auto-mockup synthesis when slot signature changes
  scheduleAutoMockup();
}
