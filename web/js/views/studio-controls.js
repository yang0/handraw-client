import { api, clear, closeDialogModal, closeModal, el, galleryImg, inkFeedback, localImg, openDialogModal, packImg, pulseAnchor, showModal, toast } from "../api.js";
import { isResourceLockedItem, RESOURCES_UNLOCKED_EVENT, unlockSingleAssetWithGuide } from "../economy.js";
import { masonry } from "../masonry.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";

const activeResourcePickers = new Set();
if (typeof window !== "undefined") {
  window.addEventListener(RESOURCES_UNLOCKED_EVENT, (ev) => {
    const codes = new Set((ev?.detail?.codes || []).map((c) => String(c || "").trim().toUpperCase()).filter(Boolean));
    for (const entry of Array.from(activeResourcePickers)) {
      if (!entry.wrap?.isConnected) {
        activeResourcePickers.delete(entry);
        continue;
      }
      if (codes.size && Array.isArray(entry.items)) {
        for (const it of entry.items) {
          const rid = String(resourceId(it) || "").trim().toUpperCase();
          const cc = String(it?.communityCode || "").trim().toUpperCase();
          if (codes.has(rid) || (cc && codes.has(cc))) {
            it.unlocked = true;
          }
        }
      }
      entry.sync();
    }
  });
}

const css = el("link", { rel: "stylesheet", href: new URL("../../css/studio.css", import.meta.url).href });
document.head.appendChild(css);

const sessions = new Map();
let fieldSequence = 0;

const MODEL_PREF_KEYS = {
  "studio:image": "handraw_studio_image_model",
  "studio:text": "handraw_studio_text_model",
  "canvas:image": "handraw_canvas_image_model",
  "canvas:text": "handraw_canvas_text_model",
};

/** Read persisted model selection preference for studio or canvas (#457). */
export function readModelPref(scope, kind) {
  const key = MODEL_PREF_KEYS[`${scope}:${kind}`];
  if (!key) return "";
  try {
    return String(localStorage.getItem(key) || "").trim();
  } catch {
    return "";
  }
}

/** Persist user's explicit model selection preference for studio or canvas (#457). */
export function writeModelPref(scope, kind, value) {
  const key = MODEL_PREF_KEYS[`${scope}:${kind}`];
  if (!key) return;
  const clean = String(value || "").trim();
  if (!clean) return;
  try {
    localStorage.setItem(key, clean);
  } catch {}
}

export const RATIOS = [
  ["3:4", "小红书"], ["1:1", "方图"], ["4:3", "横版"],
  ["16:9", "横屏视频"], ["9:16", "竖屏短视频"], ["2.35:1", "公众号封面"],
  ["3:2", "笔记本"], ["4:5", "手表"], ["21:9", "带鱼屏"],
];

export const DEFAULT_MOODS = ["治愈", "温暖", "清新", "幽默", "故事感", "极简", "戏剧张力", "怀旧"];

export const WHITESPACE_OPTIONS = [
  ["", "不限"], ["normal", "正常"], ["moderate", "适中"], ["high", "大量"],
];

export const SC021_PLAYSTYLES = ["标准四格漫画", "反转三格漫画", "对比双格漫画", "对话分格故事", "人物成长四步"];

const CATEGORY_LABELS = {
  community: "社区共享",
  infographic: "信息图",
  storyboard: "分镜剧场",
  "comic-storyboard": "漫画分镜",
  sketchbook: "手账/笔记",
  comic: "漫画分格",
  card: "社媒卡",
  social_card: "社媒卡",
  "social-card": "社媒卡",
  "ip-character": "IP 设计",
  ip_character: "IP 设计",
  "ip-design": "IP 设计",
  ip_design: "IP 设计",
  editorial: "杂志社论",
  ecommerce: "电商海报",
  logo: "Logo 设计",
};

export function isLogoLayout(layoutIdOrItem, layouts = null) {
  if (!layoutIdOrItem) return false;
  if (typeof layoutIdOrItem === "object") {
    const id = String(layoutIdOrItem.id || layoutIdOrItem.layoutId || "").trim();
    const cat = String(layoutIdOrItem.category || layoutIdOrItem.group || "").trim().toLowerCase();
    return cat === "logo" || /^LG-/i.test(id);
  }
  const code = String(layoutIdOrItem || "").trim();
  if (!code) return false;
  if (/^LG-/i.test(code)) return true;
  if (Array.isArray(layouts)) {
    const found = layouts.find((x) => resourceId(x) === code);
    if (found && String(found.category || found.group || "").trim().toLowerCase() === "logo") return true;
  }
  return false;
}

export function isComicStoryboardLayout(layoutIdOrItem, layouts = null) {
  if (!layoutIdOrItem) return false;
  if (typeof layoutIdOrItem === "object") {
    const id = String(layoutIdOrItem.id || layoutIdOrItem.layoutId || layoutIdOrItem.number || "").trim();
    const cat = String(layoutIdOrItem.category || layoutIdOrItem.group || "").trim().toLowerCase();
    return cat === "comic-storyboard" || cat === "comic" || cat === "storyboard" || /^SB-/i.test(id);
  }
  const code = String(layoutIdOrItem || "").trim();
  if (!code) return false;
  if (/^SB-/i.test(code)) return true;
  if (Array.isArray(layouts)) {
    const found = layouts.find((x) => resourceId(x) === code);
    const cat = String(found?.category || found?.group || "").trim().toLowerCase();
    if (cat === "comic-storyboard" || cat === "comic" || cat === "storyboard") return true;
  }
  return false;
}

export function studioMount(host) {
  clear(host);
  const mount = el("div", { class: "studio-mount" });
  host.appendChild(mount);
  return mount;
}

// Each entrance owns a separate draft and detached DOM. No shared form state.
export function studioSession(host, kind, defaults) {
  clear(host);
  const root = el("div", { class: `creation-page creation-${kind}` });
  host.appendChild(root);
  let saved = sessions.get(kind);
  if (!saved) {
    try { saved = JSON.parse(sessionStorage.getItem(`studio-draft:${kind}`) || "null"); } catch {}
  }
  // One-time migration: upgrade cached session drafts from legacy site:gpt-image-2.5
  // to the new site:gpt-image-2.6 default while preserving any subsequent manual choice (#309).
  const migKey = `handraw-default-model-mig-26-v1:${kind}`;
  let migrated = false;
  try { migrated = localStorage.getItem(migKey) === "1"; } catch {}
  if (!migrated) {
    if (saved && typeof saved === "object" && String(saved.modelRef || "").trim().toLowerCase() === "site:gpt-image-2.5") {
      saved.modelRef = defaults?.modelRef || "site:gpt-image-2.6";
    }
    try { localStorage.setItem(migKey, "1"); } catch {}
  }
  const state = Object.assign({}, defaults, saved || {});
  sessions.set(kind, state);
  let persistTimer = null;
  const flushPersist = () => {
    if (persistTimer) {
      clearTimeout(persistTimer);
      persistTimer = null;
    }
    try { sessionStorage.setItem(`studio-draft:${kind}`, JSON.stringify(state)); } catch {}
  };
  const persist = (opts) => {
    if (opts && opts.immediate) {
      flushPersist();
      return;
    }
    if (persistTimer) clearTimeout(persistTimer);
    persistTimer = setTimeout(flushPersist, 240);
  };
  if (!migrated && saved) flushPersist();
  for (const name of ["input", "change", "click"]) root.addEventListener(name, () => persist());
  if (typeof window !== "undefined") {
    const onHide = () => { if (persistTimer) flushPersist(); };
    window.addEventListener("pagehide", onHide, { passive: true });
    window.addEventListener("beforeunload", onHide, { passive: true });
  }
  return { root, state, persist };
}

export function field(label, control, hint = "") {
  if (!control.id) control.id = `studio-field-${++fieldSequence}`;
  if (!control.name) control.name = control.id;
  const help = hint ? el("span", { class: "muted", id: `${control.id}-hint` }, hint) : null;
  if (help) control.setAttribute("aria-describedby", help.id);
  return el("div", { class: "field" }, el("label", { for: control.id }, label), control, help);
}

export function choices(label, options, value, onChange, { inline = false, allowEmpty = false } = {}) {
  const name = `studio-choice-${++fieldSequence}`;
  const legend = el("legend", null, label);
  const itemsWrap = el("div", { class: "studio-choices-items" });
  const box = el("fieldset", { class: "studio-choices" + (inline ? " is-inline" : "") }, legend, itemsWrap);
  let current = value || "";
  options.forEach(([id, text]) => {
    const input = el("input", { type: "radio", name, value: id, checked: id === current });
    const item = el("label", { class: "studio-choice" }, input, el("span", null, text));
    if (allowEmpty) {
      input.addEventListener("click", () => {
        if (current === id) {
          input.checked = false;
          current = "";
          onChange("");
        } else {
          current = id;
          onChange(id);
        }
      });
    } else {
      input.addEventListener("change", () => {
        if (input.checked) {
          current = id;
          onChange(id);
        }
      });
    }
    itemsWrap.appendChild(item);
  });
  box.sync = (next) => {
    current = next || "";
    itemsWrap.querySelectorAll("input").forEach((input) => { input.checked = input.value === current; });
  };
  return box;
}

export function validRatio(value) {
  return /^\d+(?:\.\d+)?:\d+(?:\.\d+)?$/.test(value) && value.split(":").every((v) => Number(v) > 0);
}

export function ratioToCss(ratio) {
  const parts = String(ratio || "3:4").split(":").map(Number);
  if (parts.length === 2 && parts.every((n) => Number.isFinite(n) && n > 0)) {
    return `${parts[0]} / ${parts[1]}`;
  }
  return "3 / 4";
}

export function ratioControl(label, value, onChange, { compact = false } = {}) {
  const input = el("input", {
    class: "input studio-ratio-input", value: value || "3:4", placeholder: "宽:高", required: true,
    pattern: "[0-9]+(?:\\.[0-9]+)?:[0-9]+(?:\\.[0-9]+)?", spellcheck: "false",
    "aria-label": `${label}自定义比例`,
  });
  const presetList = compact ? RATIOS.slice(0, 4) : RATIOS;
  const presetsWrap = el("div", { class: "studio-ratio-presets", role: "group", "aria-label": `${label}常用比例` });
  const syncButtons = (val) => {
    presetsWrap.querySelectorAll("button").forEach((btn) => {
      const matched = btn.dataset.ratio === val;
      btn.className = "btn btn-sm" + (matched ? " btn-primary is-active" : "");
      btn.setAttribute("aria-pressed", String(matched));
    });
  };
  presetList.forEach(([val, name]) => {
    const btn = el("button", {
      type: "button",
      class: "btn btn-sm" + (val === value ? " btn-primary is-active" : ""),
      dataset: { ratio: val },
      "aria-pressed": String(val === value),
      onClick: () => {
        input.value = val;
        input.setCustomValidity("");
        syncButtons(val);
        onChange(val);
      },
    }, `${name} ${val}`);
    presetsWrap.appendChild(btn);
  });
  input.addEventListener("input", () => {
    input.setCustomValidity("");
    const v = input.value.trim();
    if (validRatio(v)) {
      syncButtons(v);
      onChange(v);
    }
  });
  const validate = () => {
    input.setCustomValidity(validRatio(input.value.trim()) ? "" : "请填写有效的宽:高，例如 3:4 或 2.35:1");
    return input.reportValidity();
  };
  input.addEventListener("blur", validate);
  const labelNode = label ? el("span", { class: "studio-row-label" }, label) : null;
  const row = el("div", { class: "studio-ratio-row" + (compact ? " is-compact" : "") },
    labelNode,
    el("div", { class: "studio-ratio-controls" }, presetsWrap, input)
  );
  row.sync = (v) => {
    input.value = v || "3:4";
    input.setCustomValidity("");
    syncButtons(input.value);
  };
  row.validate = validate;
  return row;
}

export function resourceId(item) { return item?.number || item?.id || ""; }
function listFreeStyleCodes(styles) {
  const list = Array.isArray(styles) ? styles : [];
  const seen = new Set();
  const codes = [];
  for (const s of list) {
    if (!s || s.promptHidden || s.siteModelOnly || s.source === "community" || s.source === "exclusive") continue;
    const code = String(s.number || s.id || "").trim();
    if (!code) continue;
    const key = code.toUpperCase();
    if (seen.has(key)) continue;
    seen.add(key);
    codes.push(code);
  }
  return codes;
}
function normalizeExcludedStyleCodes(exclude) {
  return new Set(
    (Array.isArray(exclude) ? exclude : [exclude])
      .map((v) => String(typeof v === "object" && v ? (v.style1 || v.number || v.id || "") : (v || "")).trim().toUpperCase())
      .filter(Boolean)
  );
}
export function defaultFreeStyleCode(styles, fallback = "FA-002") {
  const codes = listFreeStyleCodes(styles);
  return codes.length ? codes[0] : fallback;
}
export function randomFreeStyleCode(styles, exclude = [], fallback = "FA-002") {
  const codes = listFreeStyleCodes(styles);
  if (!codes.length) return fallback;
  const blocked = normalizeExcludedStyleCodes(exclude);
  const pool = codes.filter((c) => !blocked.has(c.toUpperCase()));
  const pickFrom = pool.length ? pool : codes;
  return pickFrom[Math.floor(Math.random() * pickFrom.length)];
}
export function randomFreeStyleCodes(styles, count = 1, exclude = [], fallback = "FA-002") {
  const n = Math.max(1, Math.floor(Number(count) || 1));
  const codes = listFreeStyleCodes(styles);
  if (!codes.length) return Array.from({ length: n }, () => fallback);
  const blocked = normalizeExcludedStyleCodes(exclude);
  const shuffle = (arr) => {
    const out = [...arr];
    for (let i = out.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [out[i], out[j]] = [out[j], out[i]];
    }
    return out;
  };
  const preferred = shuffle(codes.filter((c) => !blocked.has(c.toUpperCase())));
  const remaining = shuffle(codes.filter((c) => blocked.has(c.toUpperCase())));
  const ordered = [...preferred, ...remaining];
  const out = [];
  for (let i = 0; i < n; i++) {
    out.push(ordered[i % ordered.length]);
  }
  return out;
}
const RAW_RESOURCE_UUID_RE = /^(?:mine:)?[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const RAW_USER_HASH_CODE_RE = /^USR-[A-Z]-?[0-9A-F]{6,}$/i;

export function isRawResourceUuid(val) {
  return RAW_RESOURCE_UUID_RE.test(String(val || "").trim());
}

export function isRawUserHashCode(val) {
  return RAW_USER_HASH_CODE_RE.test(String(val || "").trim());
}

export function isPrivateOrMineResource(item) {
  return Boolean(item && (item.source === "mine" || item._mine || item.isMine || item.isPrivate || item.category === "mine"));
}

function inferResourceKind(item, explicitKind = "") {
  if (explicitKind === "layout" || explicitKind === "style" || explicitKind === "color" || explicitKind === "tone") {
    return explicitKind;
  }
  if (!item || typeof item !== "object") return "style";
  const id = String(item.id || item.layoutId || item.number || "").trim();
  if (item.prompt_zh !== undefined || item.layoutId || /^(?:MY-L|USR-L|SC|IG|SB|IP|EC|LG)-/i.test(id)) {
    return "layout";
  }
  return "style";
}

function cleanNonUuidLabel(val) {
  const s = String(val || "").trim();
  return s && !isRawResourceUuid(s) && !isRawUserHashCode(s) ? s : "";
}

export function resourceSafeAlt(item, kind = "") {
  const k = inferResourceKind(item, kind);
  if (isPrivateOrMineResource(item)) {
    return (
      cleanNonUuidLabel(item?.nameZh) ||
      cleanNonUuidLabel(item?.generation_name) ||
      cleanNonUuidLabel(item?.name) ||
      cleanNonUuidLabel(item?.name_zh) ||
      (k === "layout" ? "自建图型" : "自建画风")
    );
  }
  return (
    cleanNonUuidLabel(item?.nameZh) ||
    cleanNonUuidLabel(item?.name_zh) ||
    cleanNonUuidLabel(item?.generation_name) ||
    cleanNonUuidLabel(item?.name) ||
    cleanNonUuidLabel(item?.name_en) ||
    cleanNonUuidLabel(resourceId(item)) ||
    (k === "layout" ? "图型预览" : "画风预览")
  );
}

export function makeResourceEmptyCover(item, {
  kind = "",
  label = "待补封面",
  className = "",
  style = undefined,
  onClick = null,
  title = "",
} = {}) {
  const k = inferResourceKind(item, kind);
  const icon = k === "layout" ? "📐" : "🎨";
  const classes = [className, "hd-img-fallback", "is-empty-cover"].filter(Boolean).join(" ");
  const interactive = typeof onClick === "function";
  return el("div", {
    class: classes,
    style,
    title: title || (interactive ? `${label} · 点击补充` : label),
    ...(interactive ? {
      role: "button",
      tabindex: "0",
      onClick,
      onKeydown: (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onClick(e);
        }
      },
    } : {}),
  },
    el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, icon),
    el("span", { class: "hd-img-fallback-txt" }, label)
  );
}

export function resourceName(item) {
  if (!item || typeof item !== "object") return "";
  const named =
    cleanNonUuidLabel(item?.nameZh) ||
    cleanNonUuidLabel(item?.name_zh) ||
    cleanNonUuidLabel(item?.name) ||
    cleanNonUuidLabel(item?.generation_name) ||
    cleanNonUuidLabel(item?.name_en);
  if (named) return named;
  const id = String(resourceId(item) || "").trim();
  if (!id || isRawResourceUuid(id)) {
    return inferResourceKind(item) === "layout" ? "自建图型" : "自建画风";
  }
  if (isRawUserHashCode(id)) {
    return inferResourceKind(item) === "layout" || /^USR-L/i.test(id) ? "个人图型" : "个人画风";
  }
  return id;
}
export function resourceThumbUrl(item) {
  const raw = String(item?.image || "").trim();
  if (!raw || (isPrivateOrMineResource(item) && raw === "/img/logo.svg")) {
    const remote = String(item?.remoteImageUrl || "").trim();
    return remote && remote !== "/img/logo.svg" ? galleryImg(remote, 480) : "";
  }
  if (raw.startsWith("http://") || raw.startsWith("https://") || raw.startsWith("/files/") || raw.startsWith("data:")) {
    return raw;
  }
  if (raw.startsWith("/api/") || raw.startsWith("/uploads/") || raw.startsWith("/images/")) {
    return galleryImg(raw, 480);
  }
  if (isPrivateOrMineResource(item) || /^[a-zA-Z]:[\\/]/.test(raw) || raw.startsWith("/") || raw.includes("\\")) {
    return localImg(raw);
  }
  return packImg(raw);
}
export function resourceCategory(item) {
  const raw = item?.groupZh || item?.category_zh || item?.group || item?.category || "";
  return CATEGORY_LABELS[raw] || raw;
}

function itemCategories(item) {
  const primary = resourceCategory(item);
  const cats = primary ? [primary] : [];
  if (item?.communityCode && primary !== CATEGORY_LABELS.community) {
    cats.push(CATEGORY_LABELS.community);
  }
  return cats;
}

export function resourceDisplayCode(item) {
  const raw = String(item?.communityCode || item?.published?.code || resourceId(item) || "").trim();
  if (isRawResourceUuid(raw)) {
    return inferResourceKind(item) === "layout" ? "自建图型" : "自建画风";
  }
  if (isRawUserHashCode(raw)) {
    return inferResourceKind(item) === "layout" || /^USR-L/i.test(raw) ? "个人图型" : "个人画风";
  }
  return raw;
}

function resourceCardLabel(item) {
  const code = resourceDisplayCode(item);
  const privateItem = item?.source === "mine" && !item.communityCode &&
    !item.published?.code && item.published?.status !== "approved";
  if (!privateItem) return code;
  return code ? `${code} · 🔒 私密` : "🔒 私密";
}

// Keep speculative image loads below the WebView connection limit so controls
// and foreground requests still have room, including on a cold disk cache.
const thumbQueue = [];
const pendingThumbs = new Set();
const readyThumbs = new Map();
let loadingThumbs = 0;

function pumpThumbs() {
  while (loadingThumbs < 3 && thumbQueue.length) {
    const url = thumbQueue.shift();
    loadingThumbs++;
    const img = new Image();
    img.decoding = "async";
    img.fetchPriority = "low";
    img.onload = img.onerror = () => {
      img.onload = img.onerror = null;
      pendingThumbs.delete(url);
      if (img.naturalWidth) {
        readyThumbs.set(url, img);
        if (readyThumbs.size > 64) readyThumbs.delete(readyThumbs.keys().next().value);
      }
      loadingThumbs--;
      pumpThumbs();
    };
    img.src = url;
  }
}

export function warmResourceThumbs(items, limit = 24, urlFor = resourceThumbUrl) {
  if (!Array.isArray(items) || typeof Image === "undefined") return;
  for (const item of items.slice(0, limit)) {
    const url = urlFor(item);
    if (!url || readyThumbs.has(url) || pendingThumbs.has(url)) continue;
    pendingThumbs.add(url);
    thumbQueue.push(url);
  }
  pumpThumbs();
}

// ---- Shared 推荐 order (#168, handraw-web#548) ------------------------------
// The website ranks styles / layouts once (buyer reviews, generation success,
// recent engagement) for its channel and pickers; the client proxies the same
// order so the picker matches the website. Offline: original order.
const RANKING_TTL_MS = 5 * 60 * 1000;
const _rankingCache = new Map();

export function loadResourceRanking(kind) {
  const k = kind === "layout" ? "layout" : "style";
  const hit = _rankingCache.get(k);
  if (hit && (hit.pending || Date.now() - hit.at < RANKING_TTL_MS)) return hit.pending || Promise.resolve(hit.data);
  const pending = api("GET", `/api/resources/ranking?kind=${k}`)
    .then((data) => {
      const clean = { order: Array.isArray(data?.order) ? data.order : [], quality: data?.quality || {} };
      _rankingCache.set(k, { at: Date.now(), data: clean });
      return clean;
    })
    .catch(() => {
      _rankingCache.delete(k);
      return { order: [], quality: {} };
    });
  _rankingCache.set(k, { at: Date.now(), pending });
  return pending;
}

function cachedRanking(kind) {
  const hit = _rankingCache.get(kind === "layout" ? "layout" : "style");
  return hit && hit.data ? hit.data : null;
}

function isMineResource(item) {
  return Boolean(item && (item.source === "mine" || item.isMine));
}

/** My own resources first, then the website's 推荐 order, then the rest as-is. */
export function rankResourceItems(items, ranking) {
  const list = Array.isArray(items) ? items : [];
  const order = ranking && Array.isArray(ranking.order) ? ranking.order : [];
  const pos = new Map(order.map((code, i) => [String(code).toUpperCase(), i]));
  return list
    .map((it, i) => {
      const p = pos.get(String(resourceId(it)).toUpperCase());
      return { it, i, m: isMineResource(it) ? 0 : 1, r: p === undefined ? Number.MAX_SAFE_INTEGER : p };
    })
    .sort((a, b) => (a.m - b.m) || (a.r - b.r) || (a.i - b.i))
    .map((x) => x.it);
}

export function qualityChip(ranking, id) {
  const q = ranking && ranking.quality ? ranking.quality[id] || ranking.quality[String(id).toUpperCase()] : null;
  if (!q) return null;
  const parts = [];
  const badges = Array.isArray(q.b) ? q.b : [];
  if (badges.includes("top_rated")) parts.push(el("span", { class: "hrq-badge" }, "🏅 口碑之选"));
  else if (badges.includes("rising")) parts.push(el("span", { class: "hrq-badge is-rising" }, "✨ 新星"));
  if (Number(q.n) > 0 && typeof q.p === "number") parts.push(el("span", { class: "hrq-chip", title: `${Number(q.n)} 位付费买家评价` }, `👍 ${q.p}% 好评`));
  if (typeof q.s === "number") parts.push(el("span", { class: "hrq-chip is-muted", title: "基于官网生图记录" }, `出图 ${q.s}%`));
  return parts.length ? el("span", { class: "hrq-row" }, ...parts) : null;
}

export function openResourceDialog(title, items, selected, onSelect, opts = {}) {
  if (title && typeof title === "object") {
    const cfg = title;
    title = cfg.title || "选择资源";
    items = Array.isArray(cfg.items) ? cfg.items : [];
    selected = cfg.selected || "";
    onSelect = cfg.onSelect || cfg.onPick || (() => {});
    opts = {
      empty: cfg.empty !== undefined ? cfg.empty : (cfg.allowEmpty ? "纯视觉（不套图型）" : ""),
      allowRandom: cfg.allowRandom ?? false,
      createKind: cfg.createKind || "",
      kind: cfg.kind || (items[0]?.number ? "style" : (items[0]?.prompt_zh !== undefined || items[0]?.name_en !== undefined ? "layout" : "")),
    };
  }
  const { empty = "不指定", allowRandom = true, createKind = "", kind = "" } = opts || {};
  const search = el("input", { class: "input", type: "search", placeholder: "搜索编号、名称或关键词…", autofocus: true });
  const catBar = el("div", { class: "studio-cat-tabs", role: "group", "aria-label": `${title}分类` });
  // Styles / layouts get the website's 推荐 order and a waterfall layout (#168).
  const rankKind = kind || (createKind === "style" || createKind === "layout" ? createKind : "");
  const waterfall = Boolean(rankKind);
  const scroller = el("div", { class: "studio-resource-grid" + (waterfall ? " is-waterfall" : "") });
  const grid = waterfall ? masonry({ class: "studio-resource-masonry", dataset: { cardSize: "1x" } }) : scroller;
  if (waterfall) scroller.appendChild(grid);
  let ranking = waterfall ? cachedRanking(rankKind) : null;
  // Work on a copy so caller catalog arrays keep their reference, while still
  // syncing newly created items back into sourceItems (#168).
  const sourceItems = items;
  items = waterfall ? rankResourceItems(items, ranking) : items;
  const selectedKey = String(selected || "").trim().toUpperCase();
  const isSelectedItem = (item) => {
    if (!selectedKey || !item) return false;
    const rid = String(resourceId(item) || "").trim().toUpperCase();
    const ccode = String(item.communityCode || "").trim().toUpperCase();
    return rid === selectedKey || (ccode !== "" && ccode === selectedKey);
  };
  const selectedItemObj = selectedKey ? (items.find((x) => isSelectedItem(x)) || null) : null;
  const count = el("p", { class: "muted", role: "status", style: { margin: "0" } });

  let activeCat = "";
  let currentVisible = items.slice();
  let userManuallyScrolled = false;
  let pinSelectedUntil = 0;
  let locateTimer = null;
  const markManualScroll = () => {
    userManuallyScrolled = true;
    pinSelectedUntil = 0;
  };
  scroller.addEventListener("wheel", markManualScroll, { passive: true });
  scroller.addEventListener("pointerdown", markManualScroll, { passive: true });
  scroller.addEventListener("touchstart", markManualScroll, { passive: true });
  scroller.addEventListener("keydown", markManualScroll, { passive: true });

  const catCounts = new Map();
  const itemCatList = items.map((item) => {
    const cats = itemCategories(item);
    for (const c of cats) {
      catCounts.set(c, (catCounts.get(c) || 0) + 1);
    }
    return cats;
  });
  const searchIndex = items.map((item, idx) =>
    `${resourceId(item)} ${item.communityCode || ""} ${resourceName(item)} ${item.traits || ""} ${item.prompt_zh || ""} ${itemCatList[idx].join(" ")}`.toLowerCase()
  );

  let closeCurrent = closeModal;
  let batchObserver = null;
  let searchTimer = null;
  const cleanupGrid = () => {
    if (batchObserver) {
      batchObserver.disconnect();
      batchObserver = null;
    }
    if (locateTimer) {
      clearTimeout(locateTimer);
      locateTimer = null;
    }
    pinSelectedUntil = 0;
    if (waterfall) grid.onLayout = null;
  };
  const choose = (id) => {
    cleanupGrid();
    onSelect(id);
    closeCurrent();
  };

  const prefersReducedMotion = () =>
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  const scrollToSelectedCard = ({ smooth = false, pulse = true, skipRelayout = false, pinMs = 0 } = {}) => {
    const target = grid.querySelector('.studio-resource-option[aria-pressed="true"]');
    if (!target || !scroller.isConnected) return false;
    if (!skipRelayout) grid.layoutNow?.();
    const scRect = scroller.getBoundingClientRect();
    const elRect = target.getBoundingClientRect();
    if (scRect.height <= 0 || elRect.height <= 0) return false;
    const desiredOffset = Math.max(18, (scRect.height - elRect.height) / 2);
    const nextTop = Math.max(0, scroller.scrollTop + (elRect.top - scRect.top) - desiredOffset);
    if (typeof scroller.scrollTo === "function") {
      scroller.scrollTo({
        top: nextTop,
        behavior: smooth && !prefersReducedMotion() ? "smooth" : "auto",
      });
    } else {
      scroller.scrollTop = nextTop;
    }
    if (pinMs > 0) {
      pinSelectedUntil = performance.now() + pinMs;
    }
    if (pulse && !prefersReducedMotion()) {
      target.classList.remove("is-locate-pulse");
      void target.offsetWidth;
      target.classList.add("is-locate-pulse");
    }
    return true;
  };

  const renderCats = () => {
    clear(catBar);
    if (catCounts.size <= 1) { catBar.classList.add("hidden"); return; }
    catBar.classList.remove("hidden");
    const sortedCats = Array.from(catCounts.entries()).sort(([a], [b]) => {
      const aMine = a === "我的画风" || a === "我的图型" || a === "mine";
      const bMine = b === "我的画风" || b === "我的图型" || b === "mine";
      if (aMine !== bMine) return aMine ? -1 : 1;
      return 0;
    });
    const entries = [["", `全部 (${items.length})`], ...sortedCats.map(([k, n]) => [k, `${k} (${n})`])];
    entries.forEach(([k, label]) => {
      catBar.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm" + (activeCat === k ? " btn-primary" : ""),
        "aria-pressed": String(activeCat === k),
        onClick: () => { activeCat = k; renderCats(); renderGrid(); },
      }, label));
    });
  };

  const buildOptionCard = (item, idx) => {
    const id = resourceId(item);
    const isCur = isSelectedItem(item);
    const safeAlt = resourceSafeAlt(item, rankKind);
    let mediaNode;
    const thumbUrl = resourceThumbUrl(item);
    if (thumbUrl) {
      const wrap = el("div", { class: "studio-resource-thumb-wrap", dataset: { fallback: "待补封面" } });
      if (waterfall) wrap.style.aspectRatio = "3 / 4";
      const remoteFallback = item?.remoteImageUrl ? galleryImg(item.remoteImageUrl, 480) : "";
      const img = el("img", {
        src: thumbUrl,
        alt: safeAlt,
        decoding: "async",
        loading: (idx < 18 || isCur) ? "eager" : "lazy",
        ...(thumbUrl.startsWith("/files/local") ? { "data-local-fallback": "1" } : {}),
        ...((idx < 10 || isCur) ? { fetchpriority: "high" } : {}),
      });
      const adoptRatio = () => {
        // Waterfall: the card takes the image's natural shape (#168).
        if (waterfall && img.naturalWidth > 0 && img.naturalHeight > 0) {
          wrap.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
        }
      };
      img.addEventListener("load", () => {
        img.classList.remove("is-error");
        img.classList.add("is-loaded");
        wrap.classList.remove("is-error");
        adoptRatio();
      });
      let triedRemote = false;
      img.addEventListener("error", () => {
        if (!triedRemote && remoteFallback && remoteFallback !== img.getAttribute("src")) {
          triedRemote = true;
          img.src = remoteFallback;
          return;
        }
        if (isPrivateOrMineResource(item) && wrap.isConnected) {
          wrap.replaceWith(makeResourceEmptyCover(item, {
            kind: rankKind,
            className: "studio-resource-option-empty",
          }));
          return;
        }
        img.classList.remove("is-loaded", "is-instant");
        img.classList.add("is-error");
        wrap.classList.add("is-error");
      });
      if (img.complete && img.naturalWidth > 0) {
        img.classList.add("is-loaded", "is-instant");
        adoptRatio();
      }
      wrap.appendChild(img);
      mediaNode = wrap;
    } else {
      mediaNode = makeResourceEmptyCover(item, {
        kind: rankKind,
        className: "studio-resource-option-empty",
      });
    }
    const displayId = resourceCardLabel(item);
    const isProtected = Boolean(item.promptHidden || item.siteModelOnly || item.source === "community" || item.source === "exclusive");
    const subTag = isProtected
      ? (item.unlocked || item.isMine ? `${displayId} · ☁ 网站模型` : `${displayId} · 🔒 ${Math.max(1, Number(item.unlockCost || 1))}分`)
      : displayId;
    return el("button", {
      type: "button",
      class: "studio-resource-option" + (isCur ? " is-current-selected" : ""),
      "aria-pressed": String(isCur),
      dataset: { resourceId: id },
      onClick: () => choose(id),
    },
    isCur ? el("span", { class: "studio-resource-current-badge", "aria-hidden": "true" }, "✓ 当前已选") : null,
    mediaNode,
    el("small", { class: "mono" }, subTag),
    el("strong", null, resourceName(item)),
    waterfall ? qualityChip(ranking, id) : null);
  };

  const renderGrid = ({ locateSelected = false, smooth = false } = {}) => {
    cleanupGrid();
    clear(grid);
    scroller.querySelectorAll(":scope > .studio-resource-sentinel").forEach((n) => n.remove());
    scroller.scrollTop = 0;
    const q = search.value.trim().toLowerCase();
    const visible = [];
    for (let i = 0; i < items.length; i++) {
      const x = items[i];
      if (activeCat && !itemCatList[i].includes(activeCat)) continue;
      if (q && !searchIndex[i].includes(q)) continue;
      visible.push(x);
    }
    currentVisible = visible;
    count.textContent = `共 ${visible.length} 项`;
    if (randomBtn) randomBtn.disabled = visible.length === 0;
    if (!visible.length) {
      grid.appendChild(el("p", { class: "muted", style: { gridColumn: "1 / -1", textAlign: "center", padding: "24px 0" } }, "没有匹配的条目"));
      return;
    }

    const INITIAL_BATCH = 36;
    const NEXT_BATCH = 40;
    const selectedIdx = locateSelected && selectedKey ? visible.findIndex((x) => isSelectedItem(x)) : -1;
    const firstBatchSize = selectedIdx >= 0
      ? Math.max(INITIAL_BATCH, Math.min(visible.length, selectedIdx + 24))
      : INITIAL_BATCH;
    let cursor = 0;
    let sentinel = null;

    const appendBatch = (size) => {
      if (cursor >= visible.length) {
        cleanupGrid();
        sentinel?.remove();
        sentinel = null;
        return;
      }
      const frag = document.createDocumentFragment();
      const end = Math.min(visible.length, cursor + size);
      for (let i = cursor; i < end; i++) {
        frag.appendChild(buildOptionCard(visible[i], i));
      }
      cursor = end;
      if (sentinel && sentinel.parentNode === grid) {
        grid.insertBefore(frag, sentinel);
      } else {
        grid.appendChild(frag);
      }
      grid.relayout?.();
      if (cursor >= visible.length) {
        cleanupGrid();
        sentinel?.remove();
        sentinel = null;
      }
    };

    appendBatch(firstBatchSize);

    if (cursor < visible.length) {
      sentinel = el("div", { class: "studio-resource-sentinel", "aria-hidden": "true" });
      // Waterfall cards are absolutely positioned, so the sentinel sits after
      // the masonry grid inside the scroller instead of among the cards.
      (waterfall ? scroller : grid).appendChild(sentinel);
      if (typeof IntersectionObserver !== "undefined") {
        batchObserver = new IntersectionObserver((entries) => {
          if (entries.some((en) => en.isIntersecting)) {
            appendBatch(NEXT_BATCH);
          }
        }, { root: scroller, rootMargin: "480px 0px" });
        batchObserver.observe(sentinel);
      } else {
        appendBatch(visible.length - cursor);
      }
    }

    if (selectedIdx >= 0) {
      if (waterfall) {
        grid.onLayout = () => {
          if (!scroller.isConnected || userManuallyScrolled) return;
          if (performance.now() <= pinSelectedUntil) {
            scrollToSelectedCard({ smooth: false, pulse: false, skipRelayout: true });
          }
        };
      }
      requestAnimationFrame(() => {
        if (!scroller.isConnected || userManuallyScrolled) return;
        scrollToSelectedCard({ smooth, pulse: true, pinMs: waterfall ? 1200 : 0 });
      });
    }
  };

  const pickRandom = () => {
    const src = currentVisible.length ? currentVisible : items;
    if (!src.length) {
      toast("当前没有可随机选择的条目");
      return;
    }
    const candidates = src.length > 1 ? src.filter((x) => resourceId(x) !== selected) : src;
    const pool = candidates.length ? candidates : src;
    const picked = pool[Math.floor(Math.random() * pool.length)];
    const id = resourceId(picked);
    choose(id);
    pulseAnchor();
  };

  const randomBtn = allowRandom && items.length > 1
    ? el("button", {
        type: "button",
        class: "btn btn-sm studio-picker-random-btn",
        title: `从当前筛选结果中随机选择一个${title}`,
        onClick: pickRandom,
      }, "🎲 随机选择")
    : null;

  const createBtn = (createKind === "style" || createKind === "layout")
    ? el("button", {
        type: "button",
        class: "btn btn-sm btn-primary studio-picker-create-btn",
        title: createKind === "layout" ? "新建自己的图型并立即选用" : "新建自己的画风并立即选用",
        onClick: () => {
          const openEditor = createKind === "layout" ? openLayoutEditorModal : openStyleEditorModal;
          openEditor({}, (saved) => {
            if (!saved) return;
            const newId = resourceId(saved);
            if (newId) {
              const existIdx = items.findIndex((x) => resourceId(x) === newId);
              if (existIdx >= 0) items[existIdx] = saved;
              else items.unshift(saved);
              if (sourceItems !== items && Array.isArray(sourceItems)) {
                const srcIdx = sourceItems.findIndex((x) => resourceId(x) === newId);
                if (srcIdx >= 0) sourceItems[srcIdx] = saved;
                else sourceItems.unshift(saved);
              }
              choose(newId);
            }
          }, { stacked: true });
        },
      }, createKind === "layout" ? "＋ 新建图型" : "＋ 新建画风")
    : null;

  const locateThumbUrl = selectedItemObj ? resourceThumbUrl(selectedItemObj) : "";
  const locateThumbNode = locateThumbUrl
    ? (() => {
        const lImg = el("img", {
          class: "studio-picker-locate-thumb",
          src: locateThumbUrl,
          alt: resourceSafeAlt(selectedItemObj, rankKind),
        });
        lImg.addEventListener("error", () => {
          lImg.replaceWith(el("span", { "aria-hidden": "true" }, rankKind === "layout" ? "📐" : "🎨"));
        });
        return lImg;
      })()
    : el("span", { "aria-hidden": "true" }, selectedItemObj && isPrivateOrMineResource(selectedItemObj) ? (rankKind === "layout" ? "📐" : "🎨") : "📍");

  const locateCurrentBtn = selectedItemObj
    ? el("button", {
        type: "button",
        class: "studio-picker-locate-btn",
        title: `定位到当前已选：${resourceDisplayCode(selectedItemObj)} ${resourceName(selectedItemObj)}`,
        onClick: () => {
          userManuallyScrolled = false;
          const needResetFilter = Boolean(search.value.trim()) || Boolean(activeCat && !itemCategories(selectedItemObj).includes(activeCat));
          if (needResetFilter) {
            search.value = "";
            activeCat = "";
            renderCats();
            renderGrid({ locateSelected: true, smooth: true });
          } else if (!scrollToSelectedCard({ smooth: true, pulse: true, pinMs: waterfall ? 1000 : 0 })) {
            renderGrid({ locateSelected: true, smooth: true });
          }
        },
      },
        locateThumbNode,
        el("span", { class: "studio-picker-locate-text" }, `当前：${resourceDisplayCode(selectedItemObj)} ${resourceName(selectedItemObj)}`),
        el("span", { class: "studio-picker-locate-action" }, "定位")
      )
    : null;

  const metaRow = el("div", { class: "studio-picker-meta-row" }, count, locateCurrentBtn);

  search.addEventListener("input", () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => renderGrid({ locateSelected: false }), 60);
  });
  const body = el("div", { class: "studio-picker-dialog-body" },
    el("search", { class: "studio-picker-search-row" },
      el("div", { style: { flex: "1 1 auto", minWidth: 0 } }, field("筛选", search)),
      randomBtn,
      createBtn
    ),
    catBar,
    metaRow,
    scroller
  );
  const footer = [
    empty ? el("button", { type: "button", class: "btn", onClick: () => choose("") }, empty) : null,
    el("button", { type: "button", class: "btn", onClick: () => closeCurrent() }, "取消"),
  ].filter(Boolean);

  // If #app-dialog is already open (e.g. inside slot prompt or settings dialog),
  // stack a dedicated native top-layer <dialog> instead of overwriting it.
  let activeDialog = null;
  const appDialogEl = document.getElementById("app-dialog");
  if (appDialogEl?.open || appDialogEl?.hasAttribute?.("open")) {
    const titleId = `nested-dlg-title-${++fieldSequence}`;
    const nested = el("dialog", { class: "modal modal-picker", closedby: "any", "aria-labelledby": titleId },
      el("div", { class: "modal-inner" },
        el("div", { class: "modal-head" },
          el("h2", { id: titleId, class: "modal-title" }, `选择${title}`),
          el("form", { method: "dialog" },
            el("button", { class: "icon-btn", value: "close", "aria-label": "关闭" }, "✕")
          )
        ),
        el("div", { class: "modal-body" }, body),
        el("div", { class: "modal-foot" }, ...footer)
      )
    );
    closeCurrent = () => closeDialogModal(nested, "");
    nested.addEventListener("close", () => { cleanupGrid(); clearTimeout(searchTimer); nested.remove(); });
    document.body.appendChild(nested);
    openDialogModal(nested);
    activeDialog = nested;
  } else {
    activeDialog = showModal(`选择${title}`, body, footer);
    activeDialog?.classList.add("modal-picker");
    activeDialog?.addEventListener("close", () => {
      cleanupGrid();
      clearTimeout(searchTimer);
      activeDialog.classList.remove("modal-picker");
    }, { once: true });
  }
  renderCats();
  renderGrid({ locateSelected: Boolean(selectedItemObj), smooth: false });
  requestAnimationFrame(() => search.focus({ preventScroll: true }));
  if (selectedItemObj) {
    locateTimer = setTimeout(() => {
      if (scroller.isConnected && !userManuallyScrolled) {
        scrollToSelectedCard({ smooth: false, pulse: true, pinMs: waterfall ? 1200 : 0 });
      }
    }, 160);
  }
  if (waterfall) {
    loadResourceRanking(rankKind).then((fresh) => {
      if (!fresh || !fresh.order.length || fresh === ranking || !scroller.isConnected) return;
      ranking = fresh;
      const reordered = rankResourceItems(items, ranking);
      items.splice(0, items.length, ...reordered);
      itemCatList.splice(0, itemCatList.length, ...items.map((item) => itemCategories(item)));
      searchIndex.splice(0, searchIndex.length, ...items.map((item, idx) =>
        `${resourceId(item)} ${item.communityCode || ""} ${resourceName(item)} ${item.traits || ""} ${item.prompt_zh || ""} ${itemCatList[idx].join(" ")}`.toLowerCase()
      ));
      if (!userManuallyScrolled) {
        renderGrid({ locateSelected: Boolean(selectedItemObj) && !search.value.trim(), smooth: false });
      }
    });
  }
}

export function resourcePicker(label, items, value, onChange, empty = "不指定", { allowClear = true, createKind = "", kind = "", toggle = null } = {}) {
  let selected = value;
  let caption = label;
  let recommended = "";
  let recommendedHint = "";
  const hasToggle = Boolean(toggle && typeof toggle.onToggle === "function");
  const isEnabled = () => (!hasToggle ? true : (typeof toggle.enabled === "function" ? toggle.enabled() !== false : toggle.enabled !== false));

  const wrap = el("div", { class: "studio-picker-wrap" + (hasToggle ? " has-toggle" : "") });
  const button = el("button", { type: "button", class: "make-image-picker-card" + (hasToggle ? " has-toggle" : "") });
  const clearBtn = el("button", {
    type: "button",
    class: "make-image-picker-clear",
    title: `清除${label}`,
    "aria-label": `清除${label}`,
    onClick: (e) => {
      e.stopPropagation();
      if (!isEnabled()) return;
      sync("");
      onChange("");
    },
  }, "×");

  const toggleBtn = hasToggle
    ? el("button", {
        type: "button",
        class: "make-image-picker-toggle-btn",
        role: "switch",
        "aria-checked": "true",
        onClick: (e) => {
          e.stopPropagation();
          toggle.onToggle(!isEnabled());
        },
      }, el("span", { class: "make-image-picker-toggle-knob", "aria-hidden": "true" }))
    : null;

  const topActions = hasToggle
    ? el("div", { class: "make-image-picker-top-actions" }, clearBtn, toggleBtn)
    : null;

  let currentLockedItem = null;
  const quickUnlockBtn = el("button", {
    type: "button",
    class: "make-image-picker-unlock-btn hidden",
    title: `立即解锁所选${label}`,
    onClick: (e) => {
      e.stopPropagation();
      if (!isEnabled() || !currentLockedItem) return;
      const pickerKind = kind || createKind || inferResourceKind(currentLockedItem);
      const target = currentLockedItem;
      unlockSingleAssetWithGuide(target, {
        stacked: true,
        kind: pickerKind,
        styles: pickerKind === "layout" ? [] : items,
        layouts: pickerKind === "layout" ? items : [],
        actionLabel: `使用该${pickerKind === "layout" ? "图型" : "画风"}`,
        onUnlocked: () => {
          target.unlocked = true;
          sync();
        },
      });
    },
  }, "解锁");

  const sync = (v = selected, nextLabel = caption, opts = null) => {
    selected = v;
    caption = nextLabel;
    if (opts && typeof opts === "object") {
      if ("recommended" in opts) recommended = String(opts.recommended || "").trim();
      if ("recommendedHint" in opts) recommendedHint = String(opts.recommendedHint || "").trim();
    }
    const enabled = isEnabled();
    const item = items.find((x) => resourceId(x) === selected);
    const hasItem = Boolean(item);
    const recItem = !hasItem && recommended
      ? (items.find((x) => resourceId(x) === recommended) || { id: recommended, name: recommended })
      : null;
    const isAiRec = Boolean(!hasItem && recItem && enabled);
    const displayItem = item || recItem;
    const lockedItem = Boolean(enabled && item && isResourceLockedItem(item)) ? item : null;
    currentLockedItem = lockedItem;
    const lockCost = lockedItem ? Math.max(1, Math.round(Number(lockedItem.unlockCost || 5))) : 0;
    wrap.classList.toggle("is-disabled", !enabled);
    wrap.classList.toggle("is-locked", Boolean(lockedItem));
    quickUnlockBtn.classList.toggle("hidden", !lockedItem);
    button.disabled = !enabled;
    button.className = "make-image-picker-card"
      + (hasToggle ? " has-toggle" : "")
      + (hasItem && enabled ? " is-selected" : "")
      + (lockedItem ? " is-locked" : "")
      + (isAiRec ? " is-ai-recommended" : "")
      + (!enabled ? " is-disabled" : "");
    button.setAttribute(
      "aria-label",
      enabled
        ? `选择${caption}${item ? `，当前 ${resourceDisplayCode(item)} ${resourceName(item)}${lockedItem ? `（未解锁，需 ${lockCost} 积分）` : ""}` : (isAiRec ? `，AI 推荐 ${resourceDisplayCode(recItem)} ${resourceName(recItem)}` : "")}`
        : `${caption}已关闭，Skill 推荐将跳过${caption}`
    );
    clear(button);
    if (!enabled) {
      button.append(
        el("div", { class: "make-image-picker-thumb" },
          el("span", { class: "make-image-picker-placeholder", "aria-hidden": "true" }, "—")),
        el("div", { class: "make-image-picker-info" },
          el("span", { class: "make-image-picker-badge" }, caption),
          el("strong", { class: "make-image-picker-name" }, toggle.disabledName || `已关闭${caption}`),
          el("span", { class: "make-image-picker-hint" }, toggle.disabledHint || `Skill 推荐将跳过${caption}`))
      );
    } else {
      const pickerKind = kind || createKind;
      const thumbUrl = displayItem ? resourceThumbUrl(displayItem) : "";
      let thumbChild;
      if (thumbUrl) {
        const tImg = el("img", {
          src: thumbUrl,
          alt: resourceSafeAlt(displayItem, pickerKind),
          ...(thumbUrl.startsWith("/files/local") ? { "data-local-fallback": "1" } : {}),
        });
        tImg.addEventListener("error", () => {
          const fallbackIcon = inferResourceKind(displayItem, pickerKind) === "layout" ? "📐" : "🎨";
          tImg.replaceWith(el("span", { class: "make-image-picker-placeholder", title: "待补封面", "aria-hidden": "true" }, fallbackIcon));
        });
        thumbChild = tImg;
      } else if (displayItem && isPrivateOrMineResource(displayItem)) {
        const fallbackIcon = inferResourceKind(displayItem, pickerKind) === "layout" ? "📐" : "🎨";
        thumbChild = el("span", { class: "make-image-picker-placeholder", title: "待补封面", "aria-hidden": "true" }, fallbackIcon);
      } else {
        thumbChild = el("span", { class: "make-image-picker-placeholder", "aria-hidden": "true" }, isAiRec ? "✨" : "＋");
      }
      const badgeText = item
        ? `${caption} · ${resourceCardLabel(item)}`
        : (isAiRec ? `✨ AI 推荐 · ${resourceDisplayCode(recItem)}` : caption);
      const nameText = displayItem ? resourceName(displayItem) : empty;
      const hintText = item
        ? (lockedItem ? `需先解锁后生图 · 点击更换` : (!thumbUrl && isPrivateOrMineResource(item) ? "待补封面 · 点击更换" : "点击更换"))
        : (isAiRec ? (recommendedHint || "本次自动搭配 · 点击更换") : "点击选择");
      button.append(
        el("div", { class: "make-image-picker-thumb" }, thumbChild),
        el("div", { class: "make-image-picker-info" },
          el("div", { class: "make-image-picker-badge-row" },
            el("span", { class: "make-image-picker-badge" }, badgeText),
            lockedItem ? el("span", { class: "make-image-picker-lock-badge" }, `🔒 ${lockCost}积分`) : null
          ),
          el("strong", { class: "make-image-picker-name" }, nameText),
          el("span", { class: "make-image-picker-hint" }, hintText))
      );
    }
    clearBtn.classList.toggle("hidden", !(allowClear && hasItem && enabled));
    if (toggleBtn) {
      toggleBtn.classList.toggle("is-on", enabled);
      toggleBtn.setAttribute("aria-checked", enabled ? "true" : "false");
      toggleBtn.setAttribute("aria-label", enabled ? `关闭${caption}` : `启用${caption}`);
      toggleBtn.title = enabled ? `点击关闭${caption}（Skill 推荐将跳过${caption}）` : `点击启用${caption}`;
    }
  };

  const quickNewBtn = (createKind === "style" || createKind === "layout")
    ? el("button", {
        type: "button",
        class: "make-image-picker-create",
        title: createKind === "layout" ? "直接新建自己的图型并选中" : "直接新建自己的画风并选中",
        "aria-label": createKind === "layout" ? "新建我的图型" : "新建我的画风",
        onClick: (e) => {
          e.stopPropagation();
          const openEditor = createKind === "layout" ? openLayoutEditorModal : openStyleEditorModal;
          openEditor({}, (saved) => {
            if (!saved) return;
            const newId = resourceId(saved);
            if (newId) {
              const existIdx = items.findIndex((x) => resourceId(x) === newId);
              if (existIdx >= 0) items[existIdx] = saved;
              else items.unshift(saved);
              sync(newId);
              onChange(newId);
            }
          });
        },
      }, "＋ 自建")
    : null;

  button.addEventListener("click", () => {
    if (!isEnabled()) return;
    const rankKind = kind || (createKind === "style" || createKind === "layout" ? createKind : "");
    openResourceDialog(caption, items, selected || recommended, (id) => {
      sync(id);
      onChange(id);
    }, { empty: allowClear ? empty : "", createKind, kind: rankKind });
  });

  sync();
  wrap.append(...[button, quickUnlockBtn, quickNewBtn, topActions || clearBtn].filter(Boolean));
  activeResourcePickers.add({ wrap, sync, items });
  wrap.sync = sync;
  return wrap;
}

export function extraInstructions(state) {
  const parts = [];
  if (state.layout === "SC-021" && state.sc021Type) {
    parts.push(`SC-021 分格玩法：${state.sc021Type}`);
  }
  if (state.layout === "SC-022" && (state.sc022Name?.trim() || state.sc022Pinyin?.trim())) {
    const nm = [state.sc022Name?.trim(), state.sc022Pinyin?.trim()].filter(Boolean).join(" / ");
    parts.push(`人物卡姓名标识：${nm}`);
  }
  if (state.whitespace) {
    parts.push(`留白程度：${({ normal: "正常", moderate: "适中", high: "大量" })[state.whitespace] || state.whitespace}`);
  }
  if (state.audience?.trim()) parts.push(`目标受众：${state.audience.trim()}`);
  if (state.businessScene?.trim()) parts.push(`业务场景：${state.businessScene.trim()}`);
  if (state.mode === "poster") parts.push("海报设计，文字参与构图，突出主标题与视觉层级。");
  if (state.extra?.trim()) parts.push(state.extra.trim());
  return parts.filter(Boolean).join("\n");
}

function moodTokens(raw) {
  return String(raw || "")
    .split(/[,，、\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

// Shared website-parity form controls across Single, Series, and Article.
export function recipeControls(state, catalog, onChange = () => {}, { article = false, layout = true, hasDefaultStyle = true, colorToggle = false } = {}) {
  state.mode = state.mode === "pure" ? "pure-image" : (state.mode || "");
  state.fusion = state.fusion ?? Boolean(state.style2);
  if (state.comicNarration === undefined) state.comicNarration = true;
  if (state.comicBubble === undefined) state.comicBubble = true;
  if (colorToggle && state.colorEnabled === undefined) {
    state.colorEnabled = true;
  }
  const change = () => onChange();

  const isLogoSelected = () => isLogoLayout(state.layout, catalog.layouts || []);
  if (isLogoSelected()) {
    state.mode = "pure-image";
  }

  const modes = choices("生成方式", [["graphic-text", "图文"], ["pure-image", "纯图"], ["poster", "海报"]], state.mode, (v) => {
    if (isLogoSelected() && v !== "pure-image") {
      state.mode = "pure-image";
      modes.sync("pure-image");
      inkFeedback("Logo 图型已切纯图", { icon: "spark" });
      change();
      return;
    }
    state.mode = v;
    if (!article && v) {
      state.ratio = v === "poster" ? "9:16" : "3:4";
      ratio.sync(state.ratio);
    }
    change();
  }, { inline: true, allowEmpty: true });

  const fusion = choices("画风模式", [["single", "单画风"], ["fusion", "双画风融合"]], state.fusion ? "fusion" : "single", (v) => {
    state.fusion = v === "fusion";
    sync();
    change();
  }, { inline: true });

  const topRow = el("div", { class: "make-image-top-row" }, modes, fusion);

  const primary = resourcePicker("画风", catalog.styles || [], state.style, (v) => { state.style = v; change(); }, hasDefaultStyle ? "选择画风" : "AI 推荐", { allowClear: !hasDefaultStyle, createKind: "style" });
  const secondary = resourcePicker("场景画风", catalog.styles || [], state.style2, (v) => { state.style2 = v; change(); }, "选择场景画风", { allowClear: true, createKind: "style" });
  const layoutPicker = resourcePicker("图型", catalog.layouts || [], state.layout, (v) => {
    state.layout = v;
    if (isLogoLayout(v, catalog.layouts || []) && state.mode !== "pure-image") {
      state.mode = "pure-image";
      modes.sync("pure-image");
      inkFeedback("Logo 图型已切纯图", { icon: "spark" });
    }
    syncSpecialLayoutFields();
    change();
  }, "自由构图", { allowClear: true, createKind: "layout" });
  const color = resourcePicker("主题色", catalog.colors || [], state.color, (v) => { state.color = v; change(); }, "随画风", {
    allowClear: true,
    toggle: colorToggle
      ? {
          enabled: () => state.colorEnabled !== false,
          onToggle: (next) => {
            state.colorEnabled = Boolean(next);
            color.sync(state.color);
            change();
          },
          disabledName: "已关闭主题色",
          disabledHint: "Skill 推荐将跳过主题色",
        }
      : null,
  });
  // Preload the shared website 推荐 ranking so opening the picker is already ordered (#168).
  loadResourceRanking("style");
  loadResourceRanking("layout");
  warmResourceThumbs(catalog.styles || [], 24);
  warmResourceThumbs(catalog.layouts || [], 24);

  const pickersRow = el("div", { class: "make-image-pickers-row" },
    primary, secondary, layout ? layoutPicker : null, color
  );
  const note = el("div", { class: "make-image-style-note" }, "角色画风决定人物与主体的画法，场景画风决定背景与环境");

  // Conditional SC-021 / SC-022 fields
  const sc021Wrap = el("div", { class: "studio-special-row hidden" });
  const sc021Btns = el("div", { class: "studio-chip-row" });
  SC021_PLAYSTYLES.forEach((play) => {
    sc021Btns.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm",
      dataset: { sc021: play },
      onClick: () => { state.sc021Type = play; syncSpecialLayoutFields(); change(); },
    }, play));
  });
  sc021Wrap.append(el("span", { class: "studio-row-label" }, "SC-021 玩法"), sc021Btns);

  const sc022NameIn = el("input", { class: "input", value: state.sc022Name || "", placeholder: "如：林小满" });
  const sc022PinyinIn = el("input", { class: "input", value: state.sc022Pinyin || "", placeholder: "如：Lin Xiaoman" });
  sc022NameIn.addEventListener("input", () => { state.sc022Name = sc022NameIn.value; change(); });
  sc022PinyinIn.addEventListener("input", () => { state.sc022Pinyin = sc022PinyinIn.value; change(); });
  const sc022Wrap = el("div", { class: "studio-special-row hidden" },
    field("SC-022 姓名", sc022NameIn),
    field("SC-022 拼音", sc022PinyinIn)
  );

  const comicNarrationChk = el("input", { type: "checkbox", checked: state.comicNarration !== false });
  const comicBubbleChk = el("input", { type: "checkbox", checked: state.comicBubble !== false });
  comicNarrationChk.addEventListener("change", () => {
    state.comicNarration = comicNarrationChk.checked;
    change();
  });
  comicBubbleChk.addEventListener("change", () => {
    state.comicBubble = comicBubbleChk.checked;
    change();
  });
  const comicWrap = el("div", { class: "studio-special-row hidden" },
    el("span", { class: "studio-row-label" }, "漫画分镜参数"),
    el("div", { class: "studio-chip-row", style: { gap: "14px", alignItems: "center" } },
      el("label", {
        class: "row",
        style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer", userSelect: "none" },
        title: "勾选后拼接关键词：【在图片上方或底部有清晰的旁白陈述】",
      }, comicNarrationChk, el("span", null, "旁白（上方/底部旁白陈述）")),
      el("label", {
        class: "row",
        style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer", userSelect: "none" },
        title: "勾选后拼接关键词：【气泡文字清晰】",
      }, comicBubbleChk, el("span", null, "气泡文字（气泡文字清晰）"))
    )
  );

  function syncSpecialLayoutFields() {
    sc021Wrap.classList.toggle("hidden", state.layout !== "SC-021");
    sc022Wrap.classList.toggle("hidden", state.layout !== "SC-022");
    const comicSelected = isComicStoryboardLayout(state.layout, catalog.layouts || []);
    comicWrap.classList.toggle("hidden", !comicSelected);
    if (comicSelected) {
      if (state.comicNarration === undefined) state.comicNarration = true;
      if (state.comicBubble === undefined) state.comicBubble = true;
      comicNarrationChk.checked = state.comicNarration !== false;
      comicBubbleChk.checked = state.comicBubble !== false;
    }
    if (state.layout === "SC-021") {
      if (!state.sc021Type) state.sc021Type = SC021_PLAYSTYLES[0];
      sc021Btns.querySelectorAll("button").forEach((b) => {
        const on = b.dataset.sc021 === state.sc021Type;
        b.className = "btn btn-sm" + (on ? " btn-primary" : "");
        b.setAttribute("aria-pressed", String(on));
      });
    }
  }

  const ratio = ratioControl("画幅", state.ratio || "3:4", (v) => { state.ratio = v; change(); });

  // More settings: tone picker, mood chips + input, whitespace, audience, business scene, extra
  const tone = resourcePicker("影调", catalog.tones || [], state.tone, (v) => { state.tone = v; change(); }, "自然影调", { allowClear: true });
  const moodInput = el("input", { class: "input", value: state.mood || "", placeholder: "情绪词用中文逗号分隔，如：治愈，诗意" });
  const moodChipsWrap = el("div", { class: "studio-chip-row" });
  DEFAULT_MOODS.forEach((m) => {
    moodChipsWrap.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm studio-chip-btn",
      dataset: { mood: m },
      onClick: () => {
        const cur = moodTokens(state.mood);
        const next = cur.includes(m) ? cur.filter((x) => x !== m) : [...cur, m];
        state.mood = next.join("，");
        moodInput.value = state.mood;
        syncMoodChips();
        change();
      },
    }, m));
  });
  function syncMoodChips() {
    const cur = new Set(moodTokens(state.mood));
    moodChipsWrap.querySelectorAll("button").forEach((b) => {
      const on = cur.has(b.dataset.mood);
      b.className = "btn btn-sm studio-chip-btn" + (on ? " btn-primary" : "");
      b.setAttribute("aria-pressed", String(on));
    });
  }
  moodInput.addEventListener("input", () => {
    state.mood = moodInput.value;
    syncMoodChips();
    change();
  });

  const whitespace = choices("留白", WHITESPACE_OPTIONS, state.whitespace || "", (v) => { state.whitespace = v; change(); }, { inline: true });
  const audience = el("input", { class: "input", value: state.audience || "", placeholder: "例如：手账爱好者、都市白领" });
  const business = el("input", { class: "input", value: state.businessScene || "", placeholder: "例如：小红书图文封面" });
  const extra = el("textarea", { class: "textarea", rows: "2", value: state.extra || "", placeholder: "需要保留或避免的画面细节" });
  for (const [input, key] of [[audience, "audience"], [business, "businessScene"], [extra, "extra"]]) {
    input.addEventListener("input", () => { state[key] = input.value; change(); });
  }

  function hasNonDefaultMoreSettings() {
    return Boolean(
      String(state.tone || "").trim()
      || String(state.mood || "").trim()
      || String(state.whitespace || "").trim()
      || String(state.audience || "").trim()
      || String(state.businessScene || "").trim()
      || String(state.extra || "").trim()
    );
  }

  let moreUserCollapsed = false;
  let lastHasNonDefaultMore = hasNonDefaultMoreSettings();
  let syncingMoreOpen = false;

  const more = el("details", { class: "studio-more-card", open: Boolean(state.moreOpen || lastHasNonDefaultMore) },
    el("summary", { class: "studio-more-summary" },
      el("span", null, "更多设置 · 影调、情绪、留白与受众"),
      el("span", { class: "studio-more-chevron", "aria-hidden": "true" })
    ),
    el("div", { class: "studio-more-body" },
      el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "影调"), tone),
      el("div", { class: "col", style: { gap: "6px" } },
        el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "情绪"), moodInput),
        moodChipsWrap
      ),
      whitespace,
      el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "目标受众"), audience),
      el("div", { class: "studio-more-row" }, el("span", { class: "studio-row-label" }, "业务场景"), business),
      field("补充要求", extra)
    )
  );
  more.addEventListener("toggle", () => {
    if (syncingMoreOpen) return;
    state.moreOpen = more.open;
    moreUserCollapsed = !more.open && hasNonDefaultMoreSettings();
    change();
  });

  function syncMoreDrawerOpen() {
    const hasNonDefault = hasNonDefaultMoreSettings();
    if (!hasNonDefault) {
      moreUserCollapsed = false;
    } else if (!lastHasNonDefaultMore) {
      // Newly acquired non-default values (e.g. loading a recipe/work) -> auto-expand (#204).
      moreUserCollapsed = false;
    }
    lastHasNonDefaultMore = hasNonDefault;
    const wantOpen = hasNonDefault ? !moreUserCollapsed : Boolean(state.moreOpen);
    if (more.open !== wantOpen) {
      syncingMoreOpen = true;
      more.open = wantOpen;
      syncingMoreOpen = false;
    }
    state.moreOpen = more.open;
  }

  function resetMoreCollapse() {
    moreUserCollapsed = false;
    lastHasNonDefaultMore = false;
    state.moreOpen = false;
    syncingMoreOpen = true;
    more.open = false;
    syncingMoreOpen = false;
  }

  const node = el("section", { class: "studio-recipe-controls", "aria-label": "配图设置" },
    topRow, pickersRow, note, sc021Wrap, sc022Wrap, comicWrap, article ? null : ratio, more
  );

  let directMode = false;
  let recPreview = { style1: "", style2: "", layout: "", layoutHint: "", color: "" };

  function applyDirectVisibility() {
    topRow.classList.toggle("hidden", directMode);
    pickersRow.classList.toggle("hidden", directMode);
    more.classList.toggle("hidden", directMode);
    if (directMode) {
      note.classList.add("hidden");
      sc021Wrap.classList.add("hidden");
      sc022Wrap.classList.add("hidden");
      comicWrap.classList.add("hidden");
    } else {
      note.classList.toggle("hidden", !state.fusion);
      syncSpecialLayoutFields();
    }
  }

  function sync() {
    if (isLogoSelected()) state.mode = "pure-image";
    modes.sync(state.mode);
    fusion.sync(state.fusion ? "fusion" : "single");
    primary.sync(state.style, state.fusion ? "角色画风" : "画风", {
      recommended: recPreview.style1,
      recommendedHint: "本次 AI 搭配 · 点击更换或锁定",
    });
    secondary.sync(state.style2, "场景画风", {
      recommended: recPreview.style2,
      recommendedHint: "本次 AI 搭配 · 点击更换",
    });
    secondary.classList.toggle("hidden", !state.fusion);
    pickersRow.classList.toggle("has-style2", Boolean(state.fusion));
    note.classList.toggle("hidden", !state.fusion);
    color.sync(state.color, "主题色", {
      recommended: recPreview.color,
      recommendedHint: "本次 AI 搭配 · 点击更换或锁定",
    });
    layoutPicker.sync(state.layout, "图型", {
      recommended: recPreview.layout,
      recommendedHint: recPreview.layoutHint || "本次 AI 搭配 · 点击全局覆盖",
    });
    tone.sync(state.tone);
    ratio.sync(state.ratio || "3:4");
    moodInput.value = state.mood || "";
    syncMoodChips();
    syncSpecialLayoutFields();
    sc022NameIn.value = state.sc022Name || "";
    sc022PinyinIn.value = state.sc022Pinyin || "";
    audience.value = state.audience || "";
    business.value = state.businessScene || "";
    extra.value = state.extra || "";
    whitespace.sync(state.whitespace || "");
    syncMoreDrawerOpen();
    applyDirectVisibility();
  }

  function setRecommended(next = {}) {
    recPreview = {
      style1: String(next?.style1 || "").trim(),
      style2: String(next?.style2 || "").trim(),
      layout: String(next?.layout || "").trim(),
      layoutHint: String(next?.layoutHint || "").trim(),
      color: String(next?.color || "").trim(),
    };
    primary.sync(state.style, state.fusion ? "角色画风" : "画风", {
      recommended: recPreview.style1,
      recommendedHint: "本次 AI 搭配 · 点击更换或锁定",
    });
    secondary.sync(state.style2, "场景画风", {
      recommended: recPreview.style2,
      recommendedHint: "本次 AI 搭配 · 点击更换",
    });
    color.sync(state.color, "主题色", {
      recommended: recPreview.color,
      recommendedHint: "本次 AI 搭配 · 点击更换或锁定",
    });
    layoutPicker.sync(state.layout, "图型", {
      recommended: recPreview.layout,
      recommendedHint: recPreview.layoutHint || "本次 AI 搭配 · 点击全局覆盖",
    });
  }

  function setDirectMode(on) {
    directMode = Boolean(on);
    applyDirectVisibility();
  }

  sync();
  return {
    node,
    sync,
    setRecommended,
    setDirectMode,
    resetMoreCollapse,
    validate: () => (article || ratio.validate()) && (directMode || !state.fusion || Boolean(state.style && state.style2)),
    layoutPicker,
    pickersRow,
  };
}

/**
 * Inline adaptive visual resource gallery used by the redesigned Create Studio sidebar (#456).
 * Renders cards directly in a responsive auto-fill grid without opening a modal dialog,
 * reusing website ranking, search, category filtering, incremental rendering, and self-creation.
 */
export function createInlineResourceBrowser(opts = {}) {
  const {
    title = "资源",
    kind = "",
    createKind = "",
    items: sourceItems = [],
    getSelection = () => ({ primary: "", secondary: "", activeSlot: "primary", recommended: "", recommended2: "", disabled: false }),
    onSelect = () => {},
    allowRandom = false,
    compact = false,
    showSearch = true,
    showCategories = true,
    toolbarExtra = null,
    subHeader = null,
    emptyText = "没有匹配的条目",
    thumbRatio = "",
  } = opts;

  const rankKind = (kind === "style" || kind === "layout") ? kind : "";
  let ranking = rankKind ? cachedRanking(rankKind) : null;
  let items = rankKind ? rankResourceItems(sourceItems, ranking) : (Array.isArray(sourceItems) ? sourceItems.slice() : []);

  let activeCat = "";
  let searchTimer = null;
  let batchObserver = null;
  let currentVisible = items.slice();
  let renderedCursor = 0;
  let sentinel = null;
  let scrollContainer = null;
  const cardById = new Map();
  const catCounts = new Map();
  let itemCatList = [];
  let searchIndex = [];

  function rebuildIndex() {
    catCounts.clear();
    itemCatList = items.map((item) => {
      const cats = itemCategories(item);
      for (const c of cats) {
        catCounts.set(c, (catCounts.get(c) || 0) + 1);
      }
      return cats;
    });
    searchIndex = items.map((item, idx) =>
      `${resourceId(item)} ${item.communityCode || ""} ${resourceName(item)} ${item.traits || ""} ${item.desc_zh || ""} ${item.quote_zh || ""} ${item.prompt_zh || ""} ${itemCatList[idx].join(" ")}`.toLowerCase()
    );
  }
  rebuildIndex();

  const searchInput = showSearch
    ? el("input", {
        class: "input sc-inline-search",
        type: "search",
        placeholder: `搜索${title}编号或名称…`,
        "aria-label": `搜索${title}`,
      })
    : null;

  const randomBtn = allowRandom && items.length > 1
    ? el("button", {
        type: "button",
        class: "btn btn-sm sc-inline-icon-btn",
        title: `随机选择一个${title}`,
        "aria-label": `随机选择${title}`,
        onClick: () => {
          const sel = getSelection() || {};
          if (sel.disabled) return;
          const poolBase = currentVisible.length ? currentVisible : items;
          if (!poolBase.length) return;
          const activeId = sel.activeSlot === "secondary" ? sel.secondary : sel.primary;
          const candidates = poolBase.length > 1 ? poolBase.filter((x) => resourceId(x) !== activeId) : poolBase;
          const pool = candidates.length ? candidates : poolBase;
          const picked = pool[Math.floor(Math.random() * pool.length)];
          const id = resourceId(picked);
          onSelect(id, picked);
          pulseAnchor();
        },
      }, "🎲")
    : null;

  const createBtn = (createKind === "style" || createKind === "layout")
    ? el("button", {
        type: "button",
        class: "btn btn-sm sc-inline-icon-btn sc-inline-create-btn",
        title: createKind === "layout" ? "新建自己的图型并立即选用" : "新建自己的画风并立即选用",
        "aria-label": createKind === "layout" ? "新建图型" : "新建画风",
        onClick: () => {
          const openEditor = createKind === "layout" ? openLayoutEditorModal : openStyleEditorModal;
          openEditor({}, (saved) => {
            if (!saved) return;
            const newId = resourceId(saved);
            if (!newId) return;
            const existIdx = items.findIndex((x) => resourceId(x) === newId);
            if (existIdx >= 0) items[existIdx] = saved;
            else items.unshift(saved);
            if (Array.isArray(sourceItems)) {
              const srcIdx = sourceItems.findIndex((x) => resourceId(x) === newId);
              if (srcIdx >= 0) sourceItems[srcIdx] = saved;
              else sourceItems.unshift(saved);
            }
            rebuildIndex();
            renderCats();
            renderGrid();
            onSelect(newId, saved);
          });
        },
      }, "＋ 自建")
    : null;

  const toolbarRow = (searchInput || toolbarExtra || randomBtn || createBtn)
    ? el("div", { class: "sc-inline-toolbar" },
        searchInput,
        toolbarExtra,
        randomBtn,
        createBtn
      )
    : null;

  const catBar = showCategories
    ? el("div", { class: "sc-inline-cats", role: "group", "aria-label": `${title}分类` })
    : null;

  const grid = el("div", {
    class: "sc-inline-grid" + (compact ? " is-compact" : "") + (kind ? ` is-kind-${kind}` : ""),
  });

  const disabledMask = el("div", { class: "sc-inline-disabled-mask hidden" });
  const gridWrap = el("div", { class: "sc-inline-grid-wrap" }, grid, disabledMask);

  const rootNode = el("div", { class: "sc-inline-browser" + (compact ? " is-compact" : "") },
    toolbarRow,
    subHeader,
    catBar,
    gridWrap
  );

  function cleanupObserver() {
    if (batchObserver) {
      batchObserver.disconnect();
      batchObserver = null;
    }
  }

  function applyCardSelectionVisual(card, id, sel) {
    const isPrimary = Boolean(sel.primary && id === sel.primary);
    const isSecondary = Boolean(sel.secondary && id === sel.secondary);
    const isSelected = isPrimary || isSecondary;
    const isAiRec = !sel.primary && Boolean(sel.recommended && id === sel.recommended)
      || (!sel.secondary && Boolean(sel.recommended2 && id === sel.recommended2));
    card.classList.toggle("is-selected", isSelected);
    card.classList.toggle("is-primary", isPrimary);
    card.classList.toggle("is-secondary", isSecondary);
    card.classList.toggle("is-ai-rec", !isSelected && isAiRec);
    card.setAttribute("aria-pressed", String(isSelected));
    const badge = card.querySelector(".sc-inline-card-check");
    if (badge) {
      if (isPrimary && isSecondary) badge.textContent = "主+景";
      else if (isPrimary && sel.fusion) badge.textContent = "角色";
      else if (isSecondary && sel.fusion) badge.textContent = "场景";
      else if (isSelected) badge.textContent = "✓";
      else if (isAiRec) badge.textContent = "AI";
      else badge.textContent = "";
    }
  }

  function buildCard(item, idx, sel) {
    const id = resourceId(item);
    const codeForTitle = resourceDisplayCode(item);
    const displayId = resourceCardLabel(item);
    const name = resourceName(item);
    const safeAlt = resourceSafeAlt(item, rankKind);
    const isProtected = Boolean(item.promptHidden || item.siteModelOnly || item.source === "community" || item.source === "exclusive");
    const subTag = isProtected
      ? (item.unlocked || item.isMine ? `${displayId} · ☁` : `${displayId} · 🔒${Math.max(1, Number(item.unlockCost || 1))}`)
      : displayId;

    let mediaNode;
    const isNaturalRatio = thumbRatio === "auto";
    const ratioStyle = (!isNaturalRatio && thumbRatio) ? { aspectRatio: thumbRatio } : undefined;
    const thumbUrl = resourceThumbUrl(item);
    if (thumbUrl) {
      const remoteFallback = item?.remoteImageUrl ? galleryImg(item.remoteImageUrl, 480) : "";
      const wrap = el("div", {
        class: "sc-inline-thumb-wrap" + (isNaturalRatio ? " is-natural" : ""),
        style: ratioStyle,
        dataset: { fallback: "待补封面" },
      });
      const img = el("img", {
        src: thumbUrl,
        alt: safeAlt,
        decoding: "async",
        loading: idx < 16 ? "eager" : "lazy",
        ...(thumbUrl.startsWith("/files/local") ? { "data-local-fallback": "1" } : {}),
        ...(idx < 8 ? { fetchpriority: "high" } : {}),
      });
      img.addEventListener("load", () => {
        img.classList.remove("is-error");
        img.classList.add("is-loaded");
        wrap.classList.remove("is-error");
        wrap.classList.add("is-loaded");
      });
      let triedRemote = false;
      img.addEventListener("error", () => {
        if (!triedRemote && remoteFallback && remoteFallback !== img.getAttribute("src")) {
          triedRemote = true;
          img.src = remoteFallback;
          return;
        }
        if (isPrivateOrMineResource(item) && wrap.isConnected) {
          wrap.replaceWith(makeResourceEmptyCover(item, {
            kind: rankKind,
            className: "sc-inline-thumb-empty",
            style: ratioStyle,
          }));
          return;
        }
        img.classList.remove("is-loaded", "is-instant");
        img.classList.add("is-error");
        wrap.classList.add("is-error");
      });
      if (img.complete && img.naturalWidth > 0) {
        img.classList.add("is-loaded", "is-instant");
        wrap.classList.add("is-loaded");
      }
      wrap.appendChild(img);
      mediaNode = wrap;
    } else {
      mediaNode = makeResourceEmptyCover(item, {
        kind: rankKind,
        className: "sc-inline-thumb-empty",
        style: ratioStyle,
      });
    }

    const checkBadge = el("span", { class: "sc-inline-card-check", "aria-hidden": "true" }, "");
    const qChip = rankKind ? qualityChip(ranking, id) : null;
    const card = el("button", {
      type: "button",
      class: "sc-inline-card",
      dataset: { resourceId: id },
      title: `${name}${codeForTitle && codeForTitle !== name ? ` (${codeForTitle})` : ""}${item.traits ? ` · ${item.traits}` : ""}`,
      onClick: () => {
        const curSel = getSelection() || {};
        if (curSel.disabled) return;
        onSelect(id, item);
      },
    },
      el("div", { class: "sc-inline-media" }, mediaNode, checkBadge),
      el("div", { class: "sc-inline-meta" },
        el("strong", { class: "sc-inline-name" }, name),
        el("span", { class: "sc-inline-code mono" }, subTag),
        qChip
      )
    );
    applyCardSelectionVisual(card, id, sel);
    cardById.set(id, card);
    return card;
  }

  function renderCats() {
    if (!catBar) return;
    clear(catBar);
    if (catCounts.size <= 1) {
      catBar.classList.add("hidden");
      return;
    }
    catBar.classList.remove("hidden");
    const sortedCats = Array.from(catCounts.entries()).sort(([a], [b]) => {
      const aMine = a === "我的画风" || a === "我的图型" || a === "mine";
      const bMine = b === "我的画风" || b === "我的图型" || b === "mine";
      if (aMine !== bMine) return aMine ? -1 : 1;
      return 0;
    });
    const entries = [["", `全部 (${items.length})`], ...sortedCats.map(([k, n]) => [k, `${k} ${n}`])];
    entries.forEach(([k, label]) => {
      catBar.appendChild(el("button", {
        type: "button",
        class: "sc-inline-cat-pill" + (activeCat === k ? " is-active" : ""),
        "aria-pressed": String(activeCat === k),
        onClick: () => {
          activeCat = k;
          renderCats();
          renderGrid();
        },
      }, label));
    });
  }

  function appendBatch(size) {
    if (renderedCursor >= currentVisible.length) {
      cleanupObserver();
      sentinel?.remove();
      sentinel = null;
      return;
    }
    const sel = getSelection() || {};
    const frag = document.createDocumentFragment();
    const end = Math.min(currentVisible.length, renderedCursor + size);
    for (let i = renderedCursor; i < end; i++) {
      frag.appendChild(buildCard(currentVisible[i], i, sel));
    }
    renderedCursor = end;
    if (sentinel && sentinel.parentNode === grid) {
      grid.insertBefore(frag, sentinel);
    } else {
      grid.appendChild(frag);
    }
    if (renderedCursor >= currentVisible.length) {
      cleanupObserver();
      sentinel?.remove();
      sentinel = null;
    }
  }

  function renderGrid() {
    cleanupObserver();
    clear(grid);
    cardById.clear();
    renderedCursor = 0;
    sentinel = null;

    const q = searchInput ? searchInput.value.trim().toLowerCase() : "";
    const visible = [];
    for (let i = 0; i < items.length; i++) {
      const x = items[i];
      if (activeCat && !itemCatList[i].includes(activeCat)) continue;
      if (q && !searchIndex[i].includes(q)) continue;
      visible.push(x);
    }
    currentVisible = visible;
    if (randomBtn) randomBtn.disabled = visible.length === 0;

    if (!visible.length) {
      grid.appendChild(el("p", { class: "muted sc-inline-empty" }, emptyText));
      return;
    }

    const INITIAL_BATCH = compact ? 32 : 24;
    const NEXT_BATCH = 24;
    appendBatch(INITIAL_BATCH);

    if (renderedCursor < visible.length) {
      sentinel = el("div", { class: "sc-inline-sentinel", "aria-hidden": "true" });
      grid.appendChild(sentinel);
      if (typeof IntersectionObserver !== "undefined") {
        const obsRoot = scrollContainer || rootNode.closest(".sc-side-body") || null;
        batchObserver = new IntersectionObserver((entries) => {
          if (entries.some((en) => en.isIntersecting)) {
            appendBatch(NEXT_BATCH);
          }
        }, { root: obsRoot, rootMargin: "360px 0px" });
        batchObserver.observe(sentinel);
      } else {
        appendBatch(visible.length - renderedCursor);
      }
    }
  }

  function syncSelection() {
    const sel = getSelection() || {};
    gridWrap.classList.toggle("is-disabled", Boolean(sel.disabled));
    if (sel.disabled && sel.disabledMessage) {
      disabledMask.textContent = sel.disabledMessage;
      disabledMask.classList.remove("hidden");
    } else {
      disabledMask.classList.add("hidden");
    }
    cardById.forEach((card, id) => {
      applyCardSelectionVisual(card, id, sel);
    });
  }

  function scrollToItem(targetId) {
    const id = String(targetId || "").trim();
    if (!id) return;
    let idx = currentVisible.findIndex((x) => resourceId(x) === id);
    if (idx < 0) {
      // Reset filters so the target item becomes visible before scrolling
      if (activeCat || (searchInput && searchInput.value.trim())) {
        activeCat = "";
        if (searchInput) searchInput.value = "";
        renderCats();
        renderGrid();
        idx = currentVisible.findIndex((x) => resourceId(x) === id);
      }
    }
    if (idx < 0) return;
    if (idx >= renderedCursor) {
      appendBatch(idx - renderedCursor + 8);
    }
    const card = cardById.get(id);
    if (card) {
      card.scrollIntoView({ block: "nearest", behavior: "smooth" });
      card.classList.remove("is-flash");
      void card.offsetWidth;
      card.classList.add("is-flash");
      setTimeout(() => card.classList.remove("is-flash"), 900);
    }
  }

  if (searchInput) {
    searchInput.addEventListener("input", () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(renderGrid, 60);
    });
  }

  renderCats();
  renderGrid();

  if (rankKind) {
    warmResourceThumbs(items, 20);
    loadResourceRanking(rankKind).then((fresh) => {
      if (!fresh || !fresh.order.length || fresh === ranking || !rootNode.isConnected) return;
      const bodyScroller = scrollContainer || rootNode.closest(".sc-side-body");
      const userScrolled = bodyScroller ? bodyScroller.scrollTop > 40 : false;
      ranking = fresh;
      items = rankResourceItems(sourceItems, ranking);
      rebuildIndex();
      if (!userScrolled) {
        renderCats();
        renderGrid();
      }
    });
  }

  return {
    node: rootNode,
    syncSelection,
    scrollToItem,
    setScrollRoot: (elRoot) => {
      scrollContainer = elRoot || null;
      if (sentinel && renderedCursor < currentVisible.length) {
        renderGrid();
      }
    },
    refresh: () => {
      items = rankKind ? rankResourceItems(sourceItems, ranking) : (Array.isArray(sourceItems) ? sourceItems.slice() : []);
      rebuildIndex();
      renderCats();
      renderGrid();
    },
    destroy: () => {
      cleanupObserver();
      clearTimeout(searchTimer);
    },
  };
}

export const XHS_PAGE_MIN = 2;
export const XHS_PAGE_MAX = 18;
const XHS_PAGE_PRESETS = [
  { val: 4, label: "4 页" },
  { val: 6, label: "6 页" },
  { val: 8, label: "8 页" },
  { val: 9, label: "9 宫格" },
];

export function clampXhsPageCount(raw, fallback = 4) {
  const n = Math.round(Number(raw));
  if (!Number.isFinite(n) || n <= 0) return fallback;
  return Math.max(XHS_PAGE_MIN, Math.min(XHS_PAGE_MAX, n));
}

/**
 * Shared preset pills + inline custom stepper (2..18 pages) for Xiaohongshu card suites (#500).
 */
export function createXhsPageCountControl({ value = 4, compact = false, onChange = () => {} } = {}) {
  let current = clampXhsPageCount(value);
  const wrap = el("div", { class: "sc-xhs-page-pills" + (compact ? " is-compact" : "") });
  const presetBtns = new Map();

  const numInput = el("input", {
    type: "number",
    class: "sc-xhs-page-num-input",
    min: String(XHS_PAGE_MIN),
    max: String(XHS_PAGE_MAX),
    step: "1",
    value: String(current),
    "aria-label": `自定义套图张数（${XHS_PAGE_MIN} 到 ${XHS_PAGE_MAX} 张）`,
    title: `直接输入自定义张数（${XHS_PAGE_MIN}–${XHS_PAGE_MAX}）`,
  });
  const decBtn = el("button", {
    type: "button",
    class: "sc-xhs-page-step",
    "aria-label": "减少 1 张",
    title: "减少 1 张",
  }, "−");
  const incBtn = el("button", {
    type: "button",
    class: "sc-xhs-page-step",
    "aria-label": "增加 1 张",
    title: "增加 1 张",
  }, "+");
  const customWrap = el("div", { class: "sc-xhs-page-custom" },
    decBtn,
    numInput,
    incBtn,
    el("span", { class: "sc-xhs-page-unit" }, "张")
  );

  function sync(nextVal, { preserveInputText = false } = {}) {
    current = clampXhsPageCount(nextVal, current);
    const isPreset = XHS_PAGE_PRESETS.some((p) => p.val === current);
    presetBtns.forEach((btn, val) => {
      const active = val === current;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-pressed", String(active));
    });
    customWrap.classList.toggle("is-active", !isPreset);
    if (!preserveInputText || document.activeElement !== numInput) {
      numInput.value = String(current);
    }
    decBtn.disabled = current <= XHS_PAGE_MIN;
    incBtn.disabled = current >= XHS_PAGE_MAX;
  }

  function commit(nextVal, { forceRenderInput = true } = {}) {
    const clamped = clampXhsPageCount(nextVal, current);
    const changed = clamped !== current;
    sync(clamped, { preserveInputText: !forceRenderInput });
    if (changed) onChange(clamped);
  }

  XHS_PAGE_PRESETS.forEach((opt) => {
    const btn = el("button", {
      type: "button",
      class: "sc-xhs-page-pill",
      onClick: () => commit(opt.val),
    }, opt.label);
    presetBtns.set(opt.val, btn);
    wrap.appendChild(btn);
  });

  decBtn.addEventListener("click", () => commit(current - 1));
  incBtn.addEventListener("click", () => commit(current + 1));
  numInput.addEventListener("input", () => {
    const raw = numInput.value.trim();
    if (!raw) return;
    const n = Number(raw);
    if (Number.isFinite(n) && n >= XHS_PAGE_MIN && n <= XHS_PAGE_MAX) {
      commit(n, { forceRenderInput: false });
    }
  });
  numInput.addEventListener("change", () => commit(numInput.value));
  numInput.addEventListener("blur", () => commit(numInput.value));
  numInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      commit(numInput.value);
      numInput.blur();
    }
  });

  wrap.appendChild(customWrap);
  sync(current);
  return { el: wrap, sync: (v) => sync(v) };
}
