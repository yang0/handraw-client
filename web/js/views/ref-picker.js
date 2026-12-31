import { api, bindLocalImgFallback, clear, closeModal, el, galleryImg, getCachedApi, localImg, onEvent, pulseAnchor, remoteThumb, showModal, showStackedModal, toast } from "../api.js";
import {
  ASSET_KIT_IMAGE_KINDS,
  ASSET_KIT_KIND_LABELS,
  ASSET_LIBRARY_SECTIONS,
  OFFICIAL_GALLERY_CHOICES,
  OFFICIAL_GALLERY_KINDS,
  fetchExtensionGalleries,
  fetchOfficialGalleryItems,
  fetchPersonalAssetLibrary,
  getCachedPersonalAssetLibrary,
  matchesOfficialChoice,
  mergeExtensionGalleries,
  normalizeOfficialItems,
  resolveOfficialOriginalImage,
  saveImageDataUrlToAssetKit,
} from "./asset-library-sections.js";

export const MAX_REF_IMAGES = 6;

export function confirmGalleryDelete({ asset, category, batch, count = 0, selected = false }) {
  const title = batch ? "批量删除参考图" : asset ? "删除参考图" : "删除分类";
  const name = batch ? `确定删除这 ${batch.length} 张参考图？` : asset ? asset.name || asset.id : category.label;
  const description = batch
    ? batch.slice(0, 3).map(a => a.name || a.id).join("、") + (batch.length > 3 ? " 等" : "") + "。同步时也会删除云端副本。"
    : asset
    ? (selected ? "将从自建图库和本次已选列表中移除这张图片。" : "将从自建图库中删除这张图片。") + "同步时也会删除云端副本。"
    : count ? `分类中的 ${count} 张图片将移至「其他」，图片会保留。` : "将从自建图库中移除此空分类。";
  return new Promise(resolve => {
    let confirmed = false;
    const cancel = el("button", { type: "button", class: "btn", onClick: () => dialog._closeSelf() }, "取消");
    const dialog = showStackedModal(title,
      el("div", { class: "gallery-delete-summary" },
        asset?.image ? bindLocalImgFallback(el("img", { src: localImg(asset.thumb || asset.image), alt: "" }), { compact: true }) : null,
        el("div", null, el("strong", null, name), el("p", { class: "muted" }, description))
      ),
      [cancel, el("button", { type: "button", class: "btn btn-danger", onClick: () => {
        confirmed = true;
        dialog._closeSelf();
      } }, "确认删除")],
      { className: "modal-gallery-delete", onClose: () => resolve(confirmed) }
    );
    dialog.setAttribute("aria-label", title);
    cancel.focus();
  });
}

// Keep destructive selection independent from the references being picked.
export function createGalleryBatch(grid, redraw, removeDeleted) {
  let active = false;
  let busy = false;
  const picked = new Set();
  function reset() {
    active = false;
    picked.clear();
  }
  function render(host, visible) {
    const available = visible.filter(a => a.id && a.source !== "skill" && a.source !== "official");
    const ids = new Set(available.map(a => a.id));
    for (const id of picked) if (!ids.has(id)) picked.delete(id);
    const button = (label, action, danger = false) => el("button", {
      type: "button", class: "btn btn-sm" + (danger ? " btn-danger" : ""), onClick: action,
    }, label);
    if (!active) {
      if (available.length) host.append(button("批量删除", () => { active = true; redraw(); }));
      return false;
    }
    clear(host);
    const cards = new Map();
    const all = button("全选当前结果", () => {
      if (picked.size === available.length) picked.clear();
      else for (const id of ids) picked.add(id);
      update();
    });
    const cancel = button("取消", () => { reset(); redraw(); });
    const submit = button("", async () => {
      const batch = available.filter(a => picked.has(a.id));
      if (busy || !batch.length || !await confirmGalleryDelete({ batch })) return;
      busy = true;
      update();
      try {
        const res = await api("POST", "/api/mine/assets/batch-delete", { ids: batch.map(a => a.id) });
        const deleted = new Set(res.deleted);
        const removed = batch.filter(a => deleted.has(a.id));
        for (const a of removed) picked.delete(a.id);
        removeDeleted(removed);
        const failed = batch.length - removed.length;
        if (!failed) reset();
        if (failed) toast(`已删除 ${removed.length} 张，${failed} 张未删除，请重试`);
        else pulseAnchor(null, "muted");
      } catch (err) {
        toast(err?.message || "批量删除失败，请重试");
      } finally {
        busy = false;
        redraw();
      }
    }, true);
    host.append(el("div", { class: "gallery-batch-bar" },
      el("strong", null, `可删除 ${available.length} 张`), all, cancel, submit));
    for (const a of available) {
      const card = el("button", {
        type: "button", class: "gallery-batch-card", title: a.name || a.id,
        onClick: () => {
          if (picked.has(a.id)) picked.delete(a.id);
          else picked.add(a.id);
          update();
        },
      }, bindLocalImgFallback(el("img", { src: localImg(a.thumb || a.image), loading: "lazy", alt: "" }), { compact: true }),
      el("span", null, a.name || a.id));
      cards.set(a.id, card);
      grid.append(card);
    }
    function update() {
      for (const [id, card] of cards) {
        card.disabled = busy;
        card.setAttribute("aria-pressed", String(picked.has(id)));
      }
      all.textContent = picked.size && picked.size === available.length ? "取消全选" : "全选当前结果";
      all.disabled = busy || !available.length;
      cancel.disabled = busy;
      submit.disabled = busy || !picked.size;
      submit.textContent = busy ? "正在删除…" : `删除所选（${picked.size}）`;
    }
    update();
    return true;
  }
  return { render, reset, get managing() { return active || busy; } };
}

export const BUILTIN_ASSET_CATEGORIES = [
  { key: "character", label: "角色", builtin: true },
  { key: "prop", label: "道具", builtin: true },
  { key: "scene", label: "场景", builtin: true },
  { key: "other", label: "其他", builtin: true },
];

export async function fetchAssetCategories() {
  try {
    const res = await api("GET", "/api/mine/asset-categories");
    if (Array.isArray(res?.items) && res.items.length) {
      return res.items;
    }
  } catch {}
  return BUILTIN_ASSET_CATEGORIES.map((c) => ({ ...c }));
}

export async function saveAssetCategory({ key = "", label = "" } = {}) {
  return api("POST", "/api/mine/asset-categories", { key, label });
}

export async function deleteAssetCategory(key) {
  return api("DELETE", `/api/mine/asset-categories/${encodeURIComponent(key)}`);
}

export function assetCategoryLabel(kind, categories = BUILTIN_ASSET_CATEGORIES) {
  const k = String(kind || "").trim();
  const hit = (categories || []).find((c) => c.key === k);
  if (hit) return hit.label;
  const fallback = BUILTIN_ASSET_CATEGORIES.find((c) => c.key === k);
  if (fallback) return fallback.label;
  return k || "其他";
}

function defaultPasteName(idx = 0) {
  const now = new Date();
  const pad = (n) => String(n).padStart(2, "0");
  const stamp = `${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`;
  return idx > 0 ? `粘贴参考图 ${stamp}-${idx + 1}` : `粘贴参考图 ${stamp}`;
}

export function fileDisplayName(file, customName, idx, total) {
  const cleanCustom = String(customName || "").trim();
  if (cleanCustom) {
    return total > 1 ? `${cleanCustom} ${idx + 1}` : cleanCustom;
  }
  const raw = String(file?.name || "").replace(/\.[^.]+$/, "").trim();
  if (!raw || /^image$/i.test(raw) || /^blob$/i.test(raw)) {
    return defaultPasteName(idx);
  }
  return raw;
}

export function fileToDataUrl(file) {
  return new Promise((resolve, reject) => {
    const rd = new FileReader();
    rd.onerror = () => reject(new Error("读取图片失败，请重试"));
    rd.onload = () => resolve(String(rd.result || ""));
    rd.readAsDataURL(file);
  });
}

/**
 * Extract all image File objects from a ClipboardEvent (items + files fallback).
 */
export function extractClipboardImageFiles(event) {
  const cd = event?.clipboardData;
  if (!cd) return [];
  const out = [];
  const seen = new Set();
  const pushFile = (f) => {
    if (!f) return;
    const type = String(f.type || "").toLowerCase();
    const isImg = type.startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(f.name || "");
    if (!isImg) return;
    const sig = `${f.name || ""}:${f.size || 0}:${type}`;
    if (seen.has(sig) && f.size > 0) return;
    seen.add(sig);
    out.push(f);
  };
  for (const it of Array.from(cd.items || [])) {
    if (it.kind === "file" && (!it.type || it.type.startsWith("image/"))) {
      pushFile(it.getAsFile());
    }
  }
  if (!out.length) {
    for (const f of Array.from(cd.files || [])) {
      pushFile(f);
    }
  }
  return out;
}

export function bindPageImagePaste(scopeEl, onFiles) {
  const onDocPaste = async (e) => {
    if (!scopeEl?.isConnected) {
      document.removeEventListener("paste", onDocPaste);
      return;
    }
    if (e.defaultPrevented) return;
    if (document.querySelector("dialog[open]")) return;
    const target = e.target;
    if (target instanceof HTMLElement && !scopeEl.contains(target) && target.closest("input, textarea, [contenteditable]")) {
      return;
    }
    const files = extractClipboardImageFiles(e);
    if (!files.length) return;
    e.preventDefault();
    await onFiles(files);
  };
  document.addEventListener("paste", onDocPaste);
  return () => document.removeEventListener("paste", onDocPaste);
}

export async function readClipboardImagesViaApi() {
  if (!navigator.clipboard || typeof navigator.clipboard.read !== "function") {
    return { supported: false, files: [] };
  }
  const items = await navigator.clipboard.read();
  const files = [];
  for (const item of items) {
    const imgType = (item.types || []).find((t) => t.startsWith("image/"));
    if (!imgType) continue;
    const blob = await item.getType(imgType);
    const ext = imgType.split("/")[1]?.replace("jpeg", "jpg") || "png";
    files.push(new File([blob], `clipboard.${ext}`, { type: imgType }));
  }
  return { supported: true, files };
}

/**
 * Import a single image File as a temporary reference via /api/images/import.
 */
export async function importTempReferenceFile(file) {
  const fd = new FormData();
  fd.append("file", file);
  const res = await api("POST", "/api/images/import", fd);
  if (!res?.path) throw new Error("导入参考图失败");
  return res.path;
}

/**
 * Upload an image File into the user's self-built asset library via /api/mine/assets.
 */
export async function saveReferenceToAssetLibrary(file, { kind = "", name = "" } = {}) {
  const cleanKind = String(kind || "").trim();
  if (!cleanKind) throw new Error("请先选择图片所属类目后再存入自建图库");
  const dataUrl = await fileToDataUrl(file);
  const res = await api("POST", "/api/mine/assets", {
    kind: cleanKind,
    name: name || defaultPasteName(),
    dataUrl,
  });
  const asset = res?.asset;
  if (!asset?.image) throw new Error("保存到自建图库失败");
  return asset;
}

function galleryIcon(g) {
  const id = String(g?.id || "").toLowerCase();
  if (g?.multiVariant || id.includes("pose")) return "🧍";
  if (id.includes("costume") || id.includes("outfit")) return "👗";
  if (id.includes("face") || id.includes("portrait")) return "👩";
  return "🗂️";
}

/**
 * Studio 3-Zone Reference Image Picker Modal (#110, #840):
 * - Left Rail (flat 1st-level menu): 本地上传/粘贴 (top, default), 资产库 ▸ (synced dynamically with Asset Library sections: 我的资产库 / 官方图库 / 扩展图库), 我的作品, 灵感库
 * - Center Canvas: Dynamic sub-filter strip + single compact toolbar + image-first card grid / upload dropzone
 * - Right Dock: Live high-res preview & 5-angle visual picker + readable 已选参考图 list
 * - Global drag-and-drop overlay & Ctrl/⌘ + V clipboard paste anywhere in modal
 */
export function openReferencePickerModal({
  currentRefs = [],
  maxCount = MAX_REF_IMAGES,
  title = "选择参考图",
  initialTab = "upload",
  initialAssetKind = "ALL",
  stacked = false,
  confirmLabel = "✓ 确认选用",
  requireSelection = false,
  quickConfirmOnDblClick = false,
  onConfirm,
} = {}) {
  const limit = Math.max(1, Number(maxCount) || MAX_REF_IMAGES);
  let selectedRefs = [];
  for (const r of Array.isArray(currentRefs) ? currentRefs : []) {
    const p = String(r || "").trim();
    if (p && !selectedRefs.includes(p)) selectedRefs.push(p);
  }

  function resolveInitialState(raw) {
    const t = String(raw || "").trim();
    if (!t || t === "upload") return { tab: "upload", extId: "" };
    if (t === "works") return { tab: "works", extId: "" };
    if (t === "inspirations") return { tab: "inspirations", extId: "" };
    if (t === "mine" || t === "assets" || t === "asset:mine") return { tab: "asset:mine", extId: "" };
    if (t === "official" || t === "asset:official") return { tab: "asset:official", extId: "" };
    if (t === "extensions" || t === "asset:extensions") return { tab: "asset:extensions", extId: "" };
    if (t.startsWith("ext:")) return { tab: "asset:extensions", extId: t.slice(4) };
    return { tab: "upload", extId: "" };
  }

  const init = resolveInitialState(initialTab);

  // Synced Asset Library data
  let personalKits = [];
  let defaultKitId = "kit_default";
  let personalItems = [];
  let officialItems = [];
  let extGalleries = [];
  let workItems = [];
  let workOrgFacets = { smart: {}, collections: [], tags: [] };
  let workFetchSeq = 0;
  let inspItems = [];
  let inspFolders = []; // dynamically synced from /api/inspirations folderItems/folders

  const extItemsCache = new Map();
  const extItemsMeta = new Map();
  const extLoadingSet = new Set();
  const extInstallingSet = new Set();
  const extKeyToPath = new Map();
  const itemByPath = new Map();

  let loadingPersonal = true;
  let loadingOfficial = true;

  // Navigation & filter state
  let activeTab = init.tab; // "upload" | "asset:mine" | "asset:official" | "asset:extensions" | "works" | "inspirations"
  let lastAssetTab = activeTab.startsWith("asset:") ? activeTab : "asset:mine";
  let assetsExpanded = true;
  let mineExpanded = activeTab === "asset:mine";
  let extExpanded = activeTab === "asset:extensions";
  let worksExpanded = activeTab === "works";
  let inspExpanded = activeTab === "inspirations";

  let activeKitId = "ALL"; // "ALL" or specific kit.id
  let activeAssetKind = String(initialAssetKind || "ALL").trim() || "ALL"; // "ALL" | "character" | "prop" | "scene" | "ref"
  let activeOfficialFilter = ""; // "" | "brand" | "character" | "prop" | "scene"
  let activeWorkCollection = ""; // "" | "__starred__" | "__unorganized__" | col_xxx
  let activeWorkTag = "";
  let activeInspFolder = ""; // "" = all | "__ungrouped__" | folder name

  let activeExtId = init.extId || "";
  let extSeries = "";
  let extCategory = "ALL";
  let extAngle = "front";
  let extPageLimit = 48;

  // Right inspector state: { mode: "ext"|"asset", gal?, item, angleKey? }
  let inspected = null;
  let inspectStageSeq = 0;
  let materializingKey = "";

  // Upload panel state (default: temp-only, never auto-saves to Asset Library)
  let saveToAssetKit = false;
  let uploadKitId = defaultKitId;
  let uploadAssetKind = "ref";
  let isUploading = false;
  let searchQuery = "";
  let newlyAddedPath = "";

  const willSaveToLibrary = () => activeTab === "upload" && saveToAssetKit;

  function activeKitName(id) {
    const hit = personalKits.find((k) => k.id === id);
    return hit?.name || (id === "kit_default" ? "默认资料库" : id || "默认资料库");
  }

  function activeExtGallery() {
    if (activeTab !== "asset:extensions" || !extGalleries.length) return null;
    if (activeExtId) {
      const hit = extGalleries.find((g) => g.id === activeExtId);
      if (hit) return hit;
    }
    const fallback = extGalleries.find((g) => g.installed) || extGalleries[0] || null;
    if (fallback) activeExtId = fallback.id;
    return fallback;
  }

  // DOM shells
  const localFileInput = el("input", {
    type: "file",
    accept: "image/*",
    multiple: true,
    class: "hidden",
  });

  const leftRail = el("aside", { class: "rp-rail is-flat-rail", "aria-label": "参考图来源与资产库" });
  const toolbarEl = el("div", { class: "rp-toolbar" });
  const searchInput = el("input", {
    type: "search",
    class: "input rp-search-input",
    placeholder: "搜索编号、名称、角度或分类…",
    "aria-label": "搜索参考图",
  });
  const toolbarExtras = el("div", { class: "rp-toolbar-extras" });
  const statusStrip = el("div", { class: "rp-status-strip muted", role: "status" }, "");

  const grid = el("div", { class: "rp-grid" });
  const uploadHost = el("div", { class: "rp-upload-host hidden" });
  const centerPane = el("section", { class: "rp-center", "aria-label": "参考图画布" },
    toolbarEl,
    statusStrip,
    uploadHost,
    grid
  );

  const inspectorHost = el("div", { class: "rp-inspector hidden", "aria-label": "实时预览与角度选择" });
  const selectedDock = el("div", { class: "rp-selected-dock", "aria-label": "当前已选参考图" });
  const rightDock = el("aside", { class: "rp-dock" }, inspectorHost, selectedDock);

  const dropOverlayTitle = el("strong", null, "松开鼠标即可添加为本次临时参考图");
  const dropOverlaySub = el("span", { class: "muted", style: { fontSize: "12px" } }, "仅用于本次创作，不会存入资产库");
  const dropOverlay = el("div", { class: "rp-drop-overlay hidden", "aria-hidden": "true" },
    el("div", { class: "rp-drop-overlay-box" },
      el("span", { style: { fontSize: "26px" } }, "📥"),
      dropOverlayTitle,
      dropOverlaySub
    )
  );

  const syncDropOverlayCopy = () => {
    if (willSaveToLibrary()) {
      const kitLbl = activeKitName(uploadKitId);
      const kindLbl = ASSET_KIT_KIND_LABELS[uploadAssetKind] || "参考图";
      dropOverlayTitle.textContent = `松开即添加，并存入资产库 ·「${kitLbl} / ${kindLbl}」`;
      dropOverlaySub.textContent = `将自动归类到「${kitLbl}」的「${kindLbl}」便于后续复用`;
    } else {
      dropOverlayTitle.textContent = "松开鼠标即可添加为本次临时参考图";
      dropOverlaySub.textContent = "仅用于本次创作，不会存入资产库";
    }
  };

  const workspace = el("div", { class: "rp-workspace" },
    leftRail,
    centerPane,
    rightDock,
    dropOverlay
  );

  const clearBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      selectedRefs = [];
      syncSelectionUI();
    },
  }, "清空已选");

  let closeThisModal = () => closeModal();

  const cancelBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: () => closeThisModal(),
  }, "取消");

  function formatConfirmText() {
    if (limit === 1) {
      return selectedRefs.length > 0 ? confirmLabel : `${confirmLabel} (未选)`;
    }
    return `${confirmLabel} (${selectedRefs.length}/${limit})`;
  }

  function resolveCharacterRefNote(meta, pathStr) {
    if (!meta) return "";
    const direct = String(meta.appearance || meta.baseFeatures || meta.note || "").trim();
    if (direct) return direct;
    if (meta.kind !== "character" || !meta.kitId) return "";
    const detail = getCachedApi(`/api/asset-kits/${encodeURIComponent(meta.kitId)}`);
    const chars = Array.isArray(detail?.kit?.characters) ? detail.kit.characters : [];
    const targetId = String(meta.rawId || meta.id || "").trim();
    const cleanPath = String(pathStr || "").trim();
    let ch = chars.find((c) => c && String(c.id || "").trim() === targetId);
    if (!ch && cleanPath) {
      ch = chars.find((c) => {
        if (!c) return false;
        const specs = [
          ...(Array.isArray(c.refSpecs) ? c.refSpecs : []),
          ...((Array.isArray(c.looks) ? c.looks : []).flatMap((lk) => Array.isArray(lk?.refSpecs) ? lk.refSpecs : [])),
        ];
        return specs.some((rs) => String(rs?.path || rs?.localPath || "").trim() === cleanPath);
      });
    }
    if (!ch) return "";
    const looks = Array.isArray(ch.looks) ? ch.looks : [];
    const matchedLook = cleanPath
      ? looks.find((lk) => Array.isArray(lk?.refSpecs) && lk.refSpecs.some((rs) => String(rs?.path || rs?.localPath || "").trim() === cleanPath))
      : null;
    return String(matchedLook?.appearance || ch.appearance || ch.baseFeatures || "").trim();
  }

  function triggerConfirm() {
    if (requireSelection && selectedRefs.length === 0) {
      toast("请先点击选择图片，或在左侧「本地上传 / 粘贴」导入");
      return;
    }
    const result = [...selectedRefs];
    const resultMeta = result.map((p, idx) => {
      const meta = itemByPath.get(p);
      if (meta?.source === "gallery" && meta.galleryId && meta.itemId) {
        return {
          index: idx + 1,
          source: "gallery",
          galleryId: meta.galleryId,
          itemId: meta.itemId,
          variant: meta.variant || "",
          label: meta.name || meta.itemId,
          localPath: p,
        };
      }
      if (meta?.source === "official") {
        const isChar = meta.kind === "character";
        const charNote = isChar ? String(meta.appearance || meta.baseFeatures || meta.description || meta.note || "").trim() : "";
        return {
          index: idx + 1,
          source: "official",
          id: meta.id || "",
          kind: meta.kind || "",
          label: meta.name || "",
          ...(isChar ? { role: "角色长相", ...(charNote ? { note: charNote } : {}) } : {}),
          localPath: p,
        };
      }
      if (meta?.source === "work" || meta?.source === "inspiration") {
        return {
          index: idx + 1,
          source: meta.source,
          id: meta.id || "",
          label: meta.name || "",
          prompt: meta.prompt || "",
          promptZh: meta.promptZh || "",
          localPath: p,
        };
      }
      if (meta?.source === "asset" || meta?.id) {
        const isChar = meta.kind === "character";
        const charNote = isChar ? resolveCharacterRefNote(meta, p) : String(meta.note || "").trim();
        return {
          index: idx + 1,
          source: "asset",
          assetId: meta.rawId || meta.id || "",
          kitId: meta.kitId || "",
          kind: meta.kind || "",
          label: meta.name || "",
          ...(isChar ? { role: "角色长相", ...(charNote ? { note: charNote } : {}) } : (charNote ? { note: charNote } : {})),
          localPath: p,
        };
      }
      return {
        index: idx + 1,
        source: "upload",
        label: meta?.name || "",
        localPath: p,
      };
    });
    closeThisModal();
    if (typeof onConfirm === "function") onConfirm(result, resultMeta);
  }

  const confirmBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: triggerConfirm,
  }, formatConfirmText());

  const uploadNameInput = el("input", {
    type: "text",
    class: "input",
    placeholder: "资产名称（选填，留空默认使用文件名或时间戳）",
    "aria-label": "资产名称",
  });

  function indexItems() {
    for (const it of [...personalItems, ...workItems, ...inspItems]) {
      if (it?.image) itemByPath.set(it.image, it);
    }
    for (const it of officialItems) {
      if (it?.localPath) itemByPath.set(it.localPath, { ...it, image: it.localPath });
    }
  }

  function itemSelectedPath(it) {
    if (!it) return "";
    if (it.source === "official") return it.localPath || "";
    return it.image || "";
  }

  async function selectGridItem(it) {
    if (!it) return;
    if (it.source === "official") {
      if (it.localPath) {
        toggleSelectPath(it.localPath);
        inspected = { mode: "asset", item: it };
        renderInspector();
        return;
      }
      if (materializingKey) return;
      materializingKey = `official:${it.id}`;
      renderGrid();
      renderInspector();
      try {
        const localPath = await resolveOfficialOriginalImage(it.id);
        it.localPath = localPath;
        itemByPath.set(localPath, { ...it, image: localPath });
        toggleSelectPath(localPath);
        inspected = { mode: "asset", item: it };
      } catch (e) {
        toast(e?.message || "官方原图加载失败");
      } finally {
        materializingKey = "";
        renderGrid();
        renderInspector();
      }
      return;
    }

    if (it.image) {
      toggleSelectPath(it.image);
      inspected = { mode: "asset", item: it };
      renderInspector();
      return;
    }
    if (it.remoteUrl) {
      if (materializingKey) return;
      materializingKey = `insp:${it.id}`;
      renderGrid();
      try {
        const up = await api("POST", "/api/mine/upload", { url: it.remoteUrl, name: it.name || "inspiration" });
        if (!up?.path) throw new Error("下载灵感图失败");
        it.image = up.path;
        itemByPath.set(up.path, it);
        toggleSelectPath(up.path);
        inspected = { mode: "asset", item: it };
      } catch (e) {
        toast(e?.message || "加载灵感图片失败");
      } finally {
        materializingKey = "";
        renderGrid();
        renderInspector();
      }
    }
  }

  function getExtMeta(gal) {
    if (!gal) {
      return {
        hiddenSensitiveCount: 0,
        hiddenSensitiveVariantCount: 0,
        knownSensitiveCount: 0,
        knownSensitiveVariantCount: 0,
        attribution: "",
        includeSensitive: false,
      };
    }
    const stored = extItemsMeta.get(gal.id);
    if (stored) return stored;
    return {
      hiddenSensitiveCount: Number(gal.hiddenSensitiveCount || 0),
      hiddenSensitiveVariantCount: Number(gal.hiddenSensitiveVariantCount || 0),
      knownSensitiveCount: Number(gal.hiddenSensitiveCount || 0),
      knownSensitiveVariantCount: Number(gal.hiddenSensitiveVariantCount || 0),
      attribution: String(gal.attribution || "").trim(),
      includeSensitive: false,
    };
  }

  function ensureExtItemsLoaded(gal, force = false, includeSensitive = null) {
    if (!gal || !gal.installed) return;
    const prevMeta = getExtMeta(gal);
    const wantSensitive = includeSensitive === null ? Boolean(prevMeta.includeSensitive) : Boolean(includeSensitive);
    if (!force && includeSensitive === null && (extItemsCache.has(gal.id) || extLoadingSet.has(gal.id))) return;
    if (extLoadingSet.has(gal.id)) return;
    const prevGridScroll = grid.scrollTop;
    const prevCenterScroll = centerPane.scrollTop;
    extLoadingSet.add(gal.id);
    if (force && includeSensitive !== null && activeTab === "asset:extensions" && activeExtId === gal.id) {
      renderToolbar();
    }
    const qs = wantSensitive ? "?includeSensitive=1" : "";
    api("GET", `/api/galleries/${encodeURIComponent(gal.id)}/items${qs}`)
      .then((res) => {
        const list = Array.isArray(res?.items) ? res.items : [];
        const hiddenItems = Number(res?.hiddenSensitiveCount || 0);
        const hiddenVars = Number(res?.hiddenSensitiveVariantCount || 0);
        const attribution = String(res?.attribution || prevMeta.attribution || gal.attribution || "").trim();
        const knownItems = wantSensitive
          ? (prevMeta.knownSensitiveCount || list.filter((it) => Boolean(it.sensitive)).length)
          : hiddenItems;
        const knownVars = wantSensitive ? prevMeta.knownSensitiveVariantCount : hiddenVars;
        extItemsCache.set(gal.id, list);
        extItemsMeta.set(gal.id, {
          hiddenSensitiveCount: hiddenItems,
          hiddenSensitiveVariantCount: hiddenVars,
          knownSensitiveCount: knownItems,
          knownSensitiveVariantCount: knownVars,
          attribution,
          includeSensitive: wantSensitive,
        });
        if (inspected?.mode === "ext" && inspected.gal?.id === gal.id && inspected.item) {
          const freshItem = list.find((it) => it.id === inspected.item.id);
          if (!freshItem) {
            inspected = gal.multiVariant && list.length
              ? { mode: "ext", gal, item: list[0], angleKey: extAngle }
              : null;
          } else {
            const freshVars = Array.isArray(freshItem.variants) ? freshItem.variants : [];
            const nextAngle = freshVars.length
              ? (freshVars.some((v) => v.key === inspected.angleKey) ? inspected.angleKey : freshVars[0].key)
              : "";
            inspected = { ...inspected, gal, item: freshItem, angleKey: nextAngle };
          }
        }
        if (activeTab === "asset:extensions" && activeExtId === gal.id && gal.multiVariant && list.length && (!inspected || inspected.gal?.id !== gal.id)) {
          inspected = { mode: "ext", gal, item: list[0], angleKey: extAngle };
        }
      })
      .catch((e) => {
        if (!extItemsCache.has(gal.id)) {
          extItemsCache.set(gal.id, []);
        }
        if (includeSensitive !== null) {
          toast(e?.message || "切换敏感素材显示失败");
        }
      })
      .finally(() => {
        extLoadingSet.delete(gal.id);
        if (activeTab === "asset:extensions" && activeExtId === gal.id && dlg?.open) {
          renderToolbar();
          renderExtGrid();
          renderInspector();
          grid.scrollTop = prevGridScroll;
          centerPane.scrollTop = prevCenterScroll;
          requestAnimationFrame(() => {
            if (!dlg?.open) return;
            grid.scrollTop = prevGridScroll;
            centerPane.scrollTop = prevCenterScroll;
          });
        }
      });
  }

  async function installPackInline(gal) {
    if (!gal || extInstallingSet.has(gal.id)) return;
    extInstallingSet.add(gal.id);
    renderCenter();
    try {
      await api("POST", "/api/galleries/packs/install", { id: gal.id, mirror: "atomgit" });
      toast(`已安装「${gal.name}」到本地`);
      await refreshExtensionGalleries(true);
      const updated = extGalleries.find((g) => g.id === gal.id);
      if (updated) ensureExtItemsLoaded(updated, true);
    } catch (e) {
      toast(e?.message || `安装「${gal.name}」失败`);
    } finally {
      extInstallingSet.delete(gal.id);
      if (dlg?.open) renderAll();
    }
  }

  async function toggleExtGalleryItem(gal, item, variantObj = null) {
    const vKey = variantObj?.key || "";
    const compKey = `${gal.id}:${item.id}:${vKey}`;
    const knownPath = extKeyToPath.get(compKey);
    if (knownPath && selectedRefs.includes(knownPath)) {
      toggleSelectPath(knownPath);
      return;
    }
    if (selectedRefs.length >= limit && limit > 1) {
      toast(`最多选用 ${limit} 张参考图，请先取消一张`);
      return;
    }
    if (materializingKey) return;
    materializingKey = compKey;
    renderInspector();
    if (activeTab === "asset:extensions") renderExtGrid();
    try {
      const res = await api("POST", `/api/galleries/${encodeURIComponent(gal.id)}/items/${encodeURIComponent(item.id)}/materialize`, {
        variant: vKey,
      });
      if (!res?.path) throw new Error("缓存参考图失败");
      extKeyToPath.set(compKey, res.path);
      itemByPath.set(res.path, {
        name: res.name || (variantObj ? `${item.name} · ${variantObj.label}` : item.name),
        image: res.path,
        source: "gallery",
        galleryId: gal.id,
        itemId: item.id,
        variant: res.variant || vKey || "",
        sourceLabel: gal.name || gal.id,
        angleLabel: variantObj?.label || "",
        localOnly: Boolean(gal.localOnly),
      });
      if (limit === 1) {
        selectedRefs = [res.path];
      } else if (!selectedRefs.includes(res.path)) {
        selectedRefs.push(res.path);
      }
      syncSelectionUI();
    } catch (e) {
      toast(e?.message || "加载参考图失败");
    } finally {
      materializingKey = "";
      renderInspector();
      if (activeTab === "asset:extensions") renderExtGrid();
    }
  }

  function toggleSelectPath(path) {
    if (!path) return;
    const idx = selectedRefs.indexOf(path);
    if (idx >= 0) {
      selectedRefs.splice(idx, 1);
      syncSelectionUI();
      return;
    }
    if (limit === 1) {
      selectedRefs = [path];
      syncSelectionUI();
      return;
    }
    if (selectedRefs.length >= limit) {
      toast(`最多选用 ${limit} 张参考图，请先取消一张`);
      return;
    }
    selectedRefs.push(path);
    syncSelectionUI();
  }

  function switchTab(nextTab) {
    if (activeTab === nextTab) return;
    // Always reset archive opt-in when leaving upload tab to prevent accidental cross-tab saves (#627).
    if (activeTab === "upload" && nextTab !== "upload") {
      saveToAssetKit = false;
    }
    activeTab = nextTab;
    if (nextTab.startsWith("asset:")) {
      lastAssetTab = nextTab;
      assetsExpanded = true;
    }
    if (nextTab === "asset:mine") {
      mineExpanded = true;
    } else if (nextTab === "asset:extensions") {
      extExpanded = true;
    }
    extPageLimit = 48;
    if (nextTab === "asset:extensions") {
      const gal = activeExtGallery();
      if (gal) {
        ensureExtItemsLoaded(gal);
        const cached = extItemsCache.get(gal.id);
        if (gal.multiVariant && cached?.length) {
          inspected = { mode: "ext", gal, item: cached[0], angleKey: extAngle };
        } else {
          inspected = null;
        }
      } else {
        inspected = null;
      }
    } else {
      inspected = null;
    }
    renderAll();
  }

  function selectKitLeaf(kitId) {
    if (activeTab === "upload") saveToAssetKit = false;
    activeTab = "asset:mine";
    lastAssetTab = "asset:mine";
    assetsExpanded = true;
    mineExpanded = true;
    activeKitId = kitId || "ALL";
    activeAssetKind = "ALL";
    inspected = null;
    renderAll();
  }

  function selectExtLeaf(gal) {
    if (!gal) return;
    if (activeTab === "upload") saveToAssetKit = false;
    activeTab = "asset:extensions";
    lastAssetTab = "asset:extensions";
    assetsExpanded = true;
    extExpanded = true;
    if (activeExtId !== gal.id) {
      activeExtId = gal.id;
      extSeries = "";
      extCategory = "ALL";
      extPageLimit = 48;
    }
    ensureExtItemsLoaded(gal);
    const cached = extItemsCache.get(gal.id);
    inspected = (gal.multiVariant && cached?.length)
      ? { mode: "ext", gal, item: cached[0], angleKey: extAngle }
      : null;
    renderAll();
  }

  // ---------- Left Navigation Rail (Flat 1st-Level Menu + Synced Asset Library Tree) ----------

  function renderRail() {
    const prevScroll = leftRail.scrollTop;
    clear(leftRail);

    const makePrimaryBtn = (id, ico, label, countText, opts = {}) => {
      const active = Boolean(opts.isActive ?? (activeTab === id));
      const collapsible = Boolean(opts.collapsible);
      const expanded = collapsible && Boolean(opts.expanded);
      const attrs = {
        type: "button",
        role: "tab",
        class: "rp-rail-item" + (active ? " is-active" : "") + (expanded ? " is-expanded" : ""),
        "aria-selected": String(active),
        "data-ref-tab": id,
        onClick: opts.onClick || (() => switchTab(id)),
      };
      if (collapsible) attrs["aria-expanded"] = String(expanded);
      return el("button", attrs,
        el("span", { class: "rp-rail-ico", "aria-hidden": "true" }, ico),
        el("span", { class: "rp-rail-label" }, label),
        countText !== "" && countText !== null && countText !== undefined
          ? el("span", { class: "rp-rail-count" }, String(countText))
          : null,
        collapsible ? el("span", { class: "rp-rail-caret", "aria-hidden": "true" }, "▸") : null
      );
    };

    // 1. 本地上传 / 粘贴 (1st-level, top-most & default)
    leftRail.appendChild(makePrimaryBtn("upload", "📤", "本地上传 / 粘贴", ""));

    // 2. 资产库 (1st-level, expandable; tree synced dynamically with ASSET_LIBRARY_SECTIONS)
    const isAssetActive = activeTab.startsWith("asset:");
    leftRail.appendChild(makePrimaryBtn("assets", "📦", "资产库", "", {
      isActive: isAssetActive,
      collapsible: true,
      expanded: assetsExpanded,
      onClick: () => {
        if (isAssetActive) {
          assetsExpanded = !assetsExpanded;
          renderRail();
        } else {
          assetsExpanded = true;
          switchTab(lastAssetTab || "asset:mine");
        }
      },
    }));

    if (assetsExpanded) {
      const subList = el("div", { class: "rp-rail-sublist", role: "group", "aria-label": "资产库栏目" });
      const installedExtCount = extGalleries.filter((g) => g.installed).length;
      const curGal = activeTab === "asset:extensions" ? activeExtGallery() : null;

      for (const sec of ASSET_LIBRARY_SECTIONS) {
        const subTabId = `asset:${sec.id}`;

        if (sec.id === "mine") {
          const isExactActive = activeTab === "asset:mine" && activeKitId === "ALL";
          const isAncestor = activeTab === "asset:mine" && activeKitId !== "ALL";
          const hasChildren = personalKits.length > 0;
          const caretBtn = hasChildren
            ? el("span", {
                class: "rp-tree-caret" + (mineExpanded ? " is-expanded" : ""),
                role: "button",
                tabindex: "-1",
                title: mineExpanded ? "收起资料库列表" : "展开资料库列表",
                "aria-label": mineExpanded ? "收起资料库列表" : "展开资料库列表",
                onClick: (e) => {
                  e.stopPropagation();
                  mineExpanded = !mineExpanded;
                  renderRail();
                },
              }, "▸")
            : null;

          subList.appendChild(el("button", {
            type: "button",
            class: "rp-rail-sub" + (isExactActive ? " is-active" : "") + (isAncestor ? " is-ancestor" : "") + (mineExpanded ? " is-expanded" : ""),
            "data-ref-tab": subTabId,
            "aria-expanded": hasChildren ? String(mineExpanded) : undefined,
            "aria-current": isExactActive ? "page" : "false",
            onClick: () => {
              if (activeTab === "asset:mine" && activeKitId === "ALL") {
                mineExpanded = !mineExpanded;
                renderRail();
              } else {
                selectKitLeaf("ALL");
              }
            },
          },
            el("span", { class: "rp-rail-sub-left" },
              el("span", { class: "rp-rail-sub-ico", "aria-hidden": "true" }, sec.emoji || "📁"),
              el("span", null, sec.label)
            ),
            el("span", { class: "rp-rail-sub-right" },
              el("span", { class: "rp-rail-count" }, String(personalItems.length)),
              caretBtn
            )
          ));

          if (mineExpanded && hasChildren) {
            const kitTree = el("div", { class: "rp-rail-sublist is-level-3", role: "group", "aria-label": "我的资产库资料库列表" });
            for (const k of personalKits) {
              const kitActive = activeTab === "asset:mine" && activeKitId === k.id;
              kitTree.appendChild(el("button", {
                type: "button",
                class: "rp-rail-leaf" + (kitActive ? " is-active" : ""),
                "data-ref-kit": k.id,
                "aria-current": kitActive ? "page" : "false",
                title: k.name,
                onClick: () => selectKitLeaf(k.id),
              },
                el("span", { class: "rp-rail-leaf-label" }, k.name),
                el("span", { class: "rp-rail-count" }, String(k.imageCount || 0))
              ));
            }
            subList.appendChild(kitTree);
          }
          continue;
        }

        if (sec.id === "extensions") {
          const isAncestor = activeTab === "asset:extensions" && Boolean(curGal);
          const isExactActive = activeTab === "asset:extensions" && !curGal;
          const hasChildren = extGalleries.length > 0;
          const countText = installedExtCount > 0 ? String(installedExtCount) : (extGalleries.length > 0 ? "可装" : "0");
          const caretBtn = hasChildren
            ? el("span", {
                class: "rp-tree-caret" + (extExpanded ? " is-expanded" : ""),
                role: "button",
                tabindex: "-1",
                title: extExpanded ? "收起扩展图库列表" : "展开扩展图库列表",
                "aria-label": extExpanded ? "收起扩展图库列表" : "展开扩展图库列表",
                onClick: (e) => {
                  e.stopPropagation();
                  extExpanded = !extExpanded;
                  renderRail();
                },
              }, "▸")
            : null;

          subList.appendChild(el("button", {
            type: "button",
            class: "rp-rail-sub" + (isExactActive ? " is-active" : "") + (isAncestor ? " is-ancestor" : "") + (extExpanded ? " is-expanded" : ""),
            "data-ref-tab": subTabId,
            "aria-expanded": hasChildren ? String(extExpanded) : undefined,
            "aria-current": isExactActive ? "page" : "false",
            onClick: () => {
              if (activeTab === "asset:extensions") {
                extExpanded = !extExpanded;
                renderRail();
              } else {
                extExpanded = true;
                switchTab(subTabId);
              }
            },
          },
            el("span", { class: "rp-rail-sub-left" },
              el("span", { class: "rp-rail-sub-ico", "aria-hidden": "true" }, sec.emoji || "🖼️"),
              el("span", null, sec.label)
            ),
            el("span", { class: "rp-rail-sub-right" },
              el("span", { class: "rp-rail-count" }, countText),
              caretBtn
            )
          ));

          if (extExpanded && hasChildren) {
            const extTree = el("div", { class: "rp-rail-sublist is-level-3", role: "group", "aria-label": "扩展图库列表" });
            for (const g of extGalleries) {
              const leafActive = activeTab === "asset:extensions" && curGal?.id === g.id;
              const cntTxt = g.installed ? String(g.count || 0) : "未装";
              extTree.appendChild(el("button", {
                type: "button",
                class: "rp-rail-leaf" + (leafActive ? " is-active" : ""),
                "data-ref-ext": g.id,
                "aria-current": leafActive ? "page" : "false",
                title: `${g.name || g.id}（仅存本机）`,
                onClick: () => selectExtLeaf(g),
              },
                el("span", { class: "rp-rail-sub-left" },
                  el("span", { class: "rp-rail-leaf-ico", "aria-hidden": "true" }, galleryIcon(g)),
                  el("span", { class: "rp-rail-leaf-label" }, g.name || g.id)
                ),
                el("span", { class: "rp-rail-count" }, cntTxt)
              ));
            }
            subList.appendChild(extTree);
          }
          continue;
        }

        // Default section (e.g. 官方图库 or any future section added to ASSET_LIBRARY_SECTIONS)
        const countText = sec.id === "official" ? String(officialItems.length) : "";
        subList.appendChild(el("button", {
          type: "button",
          class: "rp-rail-sub" + (activeTab === subTabId ? " is-active" : ""),
          "data-ref-tab": subTabId,
          "aria-current": activeTab === subTabId ? "page" : "false",
          onClick: () => switchTab(subTabId),
        },
          el("span", { class: "rp-rail-sub-left" },
            el("span", { class: "rp-rail-sub-ico", "aria-hidden": "true" }, sec.emoji || "⭐"),
            el("span", null, sec.label)
          ),
          countText !== "" ? el("span", { class: "rp-rail-count" }, countText) : null
        ));
      }
      leftRail.appendChild(subList);
    }

    // 3. 我的作品 (1st-level, expandable tree synced with /api/works/org)
    const workCols = Array.isArray(workOrgFacets?.collections) ? workOrgFacets.collections : [];
    const workSubEntries = [
      ...(Number(workOrgFacets?.smart?.starred || 0) > 0
        ? [{ key: "__starred__", icon: "★", label: "星标精选", count: workOrgFacets.smart.starred }]
        : []),
      ...(Number(workOrgFacets?.smart?.unorganized || 0) > 0 && workCols.length > 0
        ? [{ key: "__unorganized__", icon: "📥", label: "未归类", count: workOrgFacets.smart.unorganized }]
        : []),
      ...workCols.map((c) => ({
        key: c.id,
        icon: c.icon || "📁",
        label: c.name,
        color: c.color || "#B74227",
        count: c.runCount || 0,
      })),
    ];
    const hasWorkSubs = workSubEntries.length > 0;
    const isWorksExactActive = activeTab === "works" && !activeWorkCollection;
    const isWorksAncestor = activeTab === "works" && Boolean(activeWorkCollection);
    const worksCaret = hasWorkSubs
      ? el("span", {
          class: "rp-rail-caret",
          role: "button",
          tabindex: "-1",
          title: worksExpanded ? "收起作品集" : "展开作品集",
          "aria-label": worksExpanded ? "收起作品集" : "展开作品集",
          onClick: (e) => {
            e.stopPropagation();
            worksExpanded = !worksExpanded;
            renderRail();
          },
        }, "▸")
      : null;

    leftRail.appendChild(el("button", {
      type: "button",
      role: "tab",
      class: "rp-rail-item"
        + (isWorksExactActive ? " is-active" : "")
        + (isWorksAncestor ? " is-ancestor" : "")
        + (hasWorkSubs && worksExpanded ? " is-expanded" : ""),
      "aria-selected": String(activeTab === "works"),
      "aria-expanded": hasWorkSubs ? String(worksExpanded) : undefined,
      "data-ref-tab": "works",
      onClick: () => {
        if (activeTab === "works" && !activeWorkCollection) {
          if (hasWorkSubs) {
            worksExpanded = !worksExpanded;
            renderRail();
          }
        } else {
          if (activeTab === "upload") saveToAssetKit = false;
          activeTab = "works";
          activeWorkCollection = "";
          activeWorkTag = "";
          if (hasWorkSubs) worksExpanded = true;
          inspected = null;
          renderAll();
          void fetchFilteredWorks();
        }
      },
    },
      el("span", { class: "rp-rail-ico", "aria-hidden": "true" }, "🎨"),
      el("span", { class: "rp-rail-label" }, "我的作品"),
      el("span", { class: "rp-rail-count" }, String(workOrgFacets?.smart?.all || workItems.length)),
      worksCaret
    ));

    if (hasWorkSubs && worksExpanded) {
      const workTree = el("div", { class: "rp-rail-sublist", role: "group", "aria-label": "我的作品集" });
      for (const f of workSubEntries) {
        const fActive = activeTab === "works" && activeWorkCollection === f.key;
        workTree.appendChild(el("button", {
          type: "button",
          class: "rp-rail-sub" + (fActive ? " is-active" : ""),
          "data-ref-work-col": f.key,
          "aria-current": fActive ? "page" : "false",
          title: f.label,
          onClick: () => {
            if (activeTab === "upload") saveToAssetKit = false;
            activeTab = "works";
            activeWorkCollection = f.key;
            worksExpanded = true;
            inspected = null;
            renderAll();
            void fetchFilteredWorks();
          },
        },
          el("span", { class: "rp-rail-sub-left" },
            f.color
              ? el("span", { class: "wk-col-dot", style: { background: f.color, width: "8px", height: "8px", borderRadius: "50%", display: "inline-block", flexShrink: "0" } })
              : el("span", { class: "rp-rail-sub-ico", "aria-hidden": "true" }, f.icon),
            el("span", null, f.label)
          ),
          el("span", { class: "rp-rail-count" }, String(f.count))
        ));
      }
      leftRail.appendChild(workTree);
    }

    // 4. 灵感库 (1st-level, expandable tree dynamically synced with /api/inspirations folders)
    const hasInspFolders = inspFolders.length > 0;
    const isInspExactActive = activeTab === "inspirations" && activeInspFolder === "";
    const isInspAncestor = activeTab === "inspirations" && activeInspFolder !== "";
    const inspCaret = hasInspFolders
      ? el("span", {
          class: "rp-rail-caret",
          role: "button",
          tabindex: "-1",
          title: inspExpanded ? "收起灵感库分类" : "展开灵感库分类",
          "aria-label": inspExpanded ? "收起灵感库分类" : "展开灵感库分类",
          onClick: (e) => {
            e.stopPropagation();
            inspExpanded = !inspExpanded;
            renderRail();
          },
        }, "▸")
      : null;

    leftRail.appendChild(el("button", {
      type: "button",
      role: "tab",
      class: "rp-rail-item"
        + (isInspExactActive ? " is-active" : "")
        + (isInspAncestor ? " is-ancestor" : "")
        + (hasInspFolders && inspExpanded ? " is-expanded" : ""),
      "aria-selected": String(activeTab === "inspirations"),
      "aria-expanded": hasInspFolders ? String(inspExpanded) : undefined,
      "data-ref-tab": "inspirations",
      onClick: () => {
        if (activeTab === "inspirations" && activeInspFolder === "") {
          if (hasInspFolders) {
            inspExpanded = !inspExpanded;
            renderRail();
          }
        } else {
          if (activeTab === "upload") saveToAssetKit = false;
          activeTab = "inspirations";
          activeInspFolder = "";
          if (hasInspFolders) inspExpanded = true;
          inspected = null;
          renderAll();
        }
      },
    },
      el("span", { class: "rp-rail-ico", "aria-hidden": "true" }, "💡"),
      el("span", { class: "rp-rail-label" }, "灵感库"),
      el("span", { class: "rp-rail-count" }, String(inspItems.length)),
      inspCaret
    ));

    if (hasInspFolders && inspExpanded) {
      const inspTree = el("div", { class: "rp-rail-sublist", role: "group", "aria-label": "灵感库分类" });
      for (const f of inspFolders) {
        const fActive = activeTab === "inspirations" && activeInspFolder === f.key;
        inspTree.appendChild(el("button", {
          type: "button",
          class: "rp-rail-sub" + (fActive ? " is-active" : ""),
          "data-ref-insp-folder": f.key,
          "aria-current": fActive ? "page" : "false",
          title: f.label,
          onClick: () => {
            if (activeTab === "upload") saveToAssetKit = false;
            activeTab = "inspirations";
            activeInspFolder = f.key;
            inspExpanded = true;
            inspected = null;
            renderAll();
          },
        },
          el("span", { class: "rp-rail-sub-left" },
            el("span", { class: "rp-rail-sub-ico", "aria-hidden": "true" }, f.key === "__ungrouped__" ? "📄" : "📂"),
            el("span", null, f.label)
          ),
          el("span", { class: "rp-rail-count" }, String(f.count))
        ));
      }
      leftRail.appendChild(inspTree);
    }

    leftRail.scrollTop = prevScroll;
    requestAnimationFrame(() => { leftRail.scrollTop = prevScroll; });
  }

  // ---------- Center Top Toolbar (Single Clean Row — Tree Navigation Lives in Left Rail) ----------

  function renderToolbar() {
    clear(toolbarEl);
    clear(toolbarExtras);
    const isUpload = activeTab === "upload";
    toolbarEl.classList.toggle("hidden", isUpload);
    statusStrip.classList.toggle("hidden", isUpload);
    if (isUpload) return;

    if (activeTab === "asset:mine") {
      if (activeKitId !== "ALL" && !personalKits.some((k) => k.id === activeKitId)) {
        activeKitId = "ALL";
      }
      const scoped = activeKitId === "ALL"
        ? personalItems
        : personalItems.filter((it) => it.kitId === activeKitId);
      const kindEntries = ASSET_KIT_IMAGE_KINDS.map((k) => ({
        key: k.key,
        label: k.label,
        count: scoped.filter((it) => it.kind === k.key).length,
      })).filter((k) => k.count > 0);
      if (!loadingPersonal && activeAssetKind !== "ALL" && !kindEntries.some((k) => k.key === activeAssetKind)) {
        activeAssetKind = "ALL";
      }
      if (kindEntries.length > 1) {
        const kindSel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按资产类型筛选",
          onChange: () => {
            activeAssetKind = kindSel.value;
            renderGrid();
          },
        },
          el("option", { value: "ALL", selected: activeAssetKind === "ALL" }, `全部类型 (${scoped.length})`),
          ...kindEntries.map((k) =>
            el("option", { value: k.key, selected: activeAssetKind === k.key }, `${k.label} (${k.count})`)
          )
        );
        toolbarExtras.appendChild(kindSel);
      }
    } else if (activeTab === "asset:official") {
      const choices = OFFICIAL_GALLERY_CHOICES.filter(([k]) => !k || officialItems.some((a) => matchesOfficialChoice(a, k)));
      if (!choices.some(([k]) => k === activeOfficialFilter)) activeOfficialFilter = "";
      if (choices.length > 1) {
        const offSel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按官方图库分类筛选",
          onChange: () => {
            activeOfficialFilter = offSel.value;
            renderGrid();
          },
        },
          ...choices.map(([k, label]) => {
            const cnt = officialItems.filter((a) => matchesOfficialChoice(a, k)).length;
            return el("option", { value: k, selected: activeOfficialFilter === k }, `${label} (${cnt})`);
          })
        );
        toolbarExtras.appendChild(offSel);
      }
    } else if (activeTab === "works") {
      const topTags = (Array.isArray(workOrgFacets?.tags) ? workOrgFacets.tags : []).slice(0, 10);
      if (topTags.length > 0) {
        const tagSel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按作品标签筛选",
          onChange: () => {
            activeWorkTag = tagSel.value;
            renderGrid();
            void fetchFilteredWorks();
          },
        },
          el("option", { value: "", selected: !activeWorkTag }, "全部标签"),
          ...topTags.map((t) =>
            el("option", { value: t.tag, selected: activeWorkTag === t.tag }, `#${t.tag} (${t.count || 0})`)
          )
        );
        toolbarExtras.appendChild(tagSel);
      }
    }

    const gal = activeExtGallery();
    if (gal && gal.installed && extItemsCache.has(gal.id)) {
      const items = extItemsCache.get(gal.id) || [];
      if (gal.multiVariant) {
        const angles = [];
        const seen = new Set();
        for (const it of items) {
          for (const v of (it.variants || [])) {
            if (!v?.key || seen.has(v.key)) continue;
            seen.add(v.key);
            angles.push({ key: v.key, label: v.label || v.key });
          }
          if (angles.length >= 5) break;
        }
        if (angles.length) {
          if (!angles.some((a) => a.key === extAngle)) extAngle = angles[0].key;
          const seg = el("div", { class: "rp-angle-seg", role: "group", "aria-label": "列表预览视角" },
            ...angles.map((a) => el("button", {
              type: "button",
              class: "rp-angle-btn" + (extAngle === a.key ? " is-active" : ""),
              onClick: () => {
                extAngle = a.key;
                if (inspected?.mode === "ext" && inspected.gal?.id === gal.id) {
                  inspected.angleKey = a.key;
                }
                renderToolbar();
                renderExtGrid();
                renderInspector();
              },
            }, a.label))
          );
          toolbarExtras.appendChild(seg);
        }
      }

      // Dynamic series selector if multiple series exist
      const sMap = new Map();
      items.forEach((it) => {
        const sk = it.meta?.series;
        if (!sk) return;
        if (!sMap.has(sk)) sMap.set(sk, { key: sk, label: it.meta?.seriesShort || sk, count: 0 });
        sMap.get(sk).count++;
      });
      if (extSeries && !sMap.has(extSeries)) extSeries = "";
      if (sMap.size > 1) {
        const sSel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按系列筛选",
          onChange: () => {
            extSeries = sSel.value;
            extCategory = "ALL";
            extPageLimit = 48;
            renderToolbar();
            renderExtGrid();
          },
        },
          el("option", { value: "", selected: extSeries === "" }, `全部系列 (${items.length})`),
          ...Array.from(sMap.values()).map((s) =>
            el("option", { value: s.key, selected: extSeries === s.key }, `${s.label} (${s.count})`)
          )
        );
        toolbarExtras.appendChild(sSel);
      }

      // Dynamic sub-category selector
      const basePool = extSeries ? items.filter((it) => (it.meta?.series || "") === extSeries) : items;
      const cMap = new Map();
      basePool.forEach((it) => {
        const ck = it.category || "other";
        if (!cMap.has(ck)) cMap.set(ck, { key: ck, label: it.categoryName || ck, count: 0 });
        cMap.get(ck).count++;
      });
      if (extCategory !== "ALL" && !cMap.has(extCategory)) extCategory = "ALL";
      if (cMap.size > 1) {
        const cSel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按细分分类筛选",
          onChange: () => {
            extCategory = cSel.value;
            extPageLimit = 48;
            renderExtGrid();
          },
        },
          el("option", { value: "ALL", selected: extCategory === "ALL" }, `全部分类 (${basePool.length})`),
          ...Array.from(cMap.values()).map((c) =>
            el("option", { value: c.key, selected: extCategory === c.key }, `${c.label} (${c.count})`)
          )
        );
        toolbarExtras.appendChild(cSel);
      }

      const extMeta = getExtMeta(gal);
      const hasSensitive = extMeta.hiddenSensitiveCount > 0 || extMeta.hiddenSensitiveVariantCount > 0 ||
        extMeta.knownSensitiveCount > 0 || extMeta.knownSensitiveVariantCount > 0 || extMeta.includeSensitive;
      if (hasSensitive) {
        const isBusy = extLoadingSet.has(gal.id);
        const hiddenItems = extMeta.includeSensitive ? extMeta.knownSensitiveCount : extMeta.hiddenSensitiveCount;
        const hiddenVars = extMeta.includeSensitive ? extMeta.knownSensitiveVariantCount : extMeta.hiddenSensitiveVariantCount;
        const label = isBusy
          ? "切换中…"
          : extMeta.includeSensitive
            ? "隐藏敏感素材"
            : (hiddenItems > 0
                ? `已隐藏 ${hiddenItems} 张敏感素材 · 显示`
                : `已隐藏 ${hiddenVars} 个敏感视角 · 显示`);
        toolbarExtras.appendChild(el("button", {
          type: "button",
          class: "pill-btn gal-sensitive-toggle" + (extMeta.includeSensitive ? " pill-accent" : ""),
          disabled: isBusy,
          "aria-pressed": String(Boolean(extMeta.includeSensitive)),
          onClick: () => ensureExtItemsLoaded(gal, true, !extMeta.includeSensitive),
        }, label));
      }
    }

    toolbarEl.append(searchInput, toolbarExtras);
  }

  // ---------- Center Grid (我的资产库 / 官方图库 / 我的作品 / 灵感库) ----------

  function renderGrid() {
    clear(grid);
    grid.classList.remove("is-ext-grid");

    if (activeTab === "asset:mine" && loadingPersonal) {
      statusStrip.textContent = "正在加载我的资产库…";
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "正在加载我的资产库…"));
      return;
    }
    if (activeTab === "asset:official" && loadingOfficial) {
      statusStrip.textContent = "正在加载官方图库…";
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "正在加载官方图库…"));
      return;
    }

    let pool = [];
    if (activeTab === "asset:mine") pool = personalItems;
    else if (activeTab === "asset:official") pool = officialItems;
    else if (activeTab === "works") pool = workItems;
    else if (activeTab === "inspirations") pool = inspItems;

    const q = searchQuery.trim().toLowerCase();
    const visible = pool.filter((it) => {
      if (activeTab === "asset:mine") {
        if (activeKitId !== "ALL" && it.kitId !== activeKitId) return false;
        if (activeAssetKind !== "ALL" && it.kind !== activeAssetKind) return false;
      } else if (activeTab === "asset:official") {
        if (!matchesOfficialChoice(it, activeOfficialFilter)) return false;
      } else if (activeTab === "works") {
        if (activeWorkCollection === "__starred__" && !it.starred) return false;
        else if (activeWorkCollection === "__unorganized__" && Array.isArray(it.collectionIds) && it.collectionIds.length > 0) return false;
        else if (activeWorkCollection && activeWorkCollection !== "__starred__" && activeWorkCollection !== "__unorganized__") {
          if (!Array.isArray(it.collectionIds) || !it.collectionIds.includes(activeWorkCollection)) return false;
        }
        if (activeWorkTag && !(Array.isArray(it.tags) && it.tags.some((t) => String(t).toLowerCase() === activeWorkTag.toLowerCase()))) {
          return false;
        }
      } else if (activeTab === "inspirations" && activeInspFolder) {
        if (activeInspFolder === "__ungrouped__") {
          if (it.rawFolder) return false;
        } else if (it.rawFolder !== activeInspFolder) {
          return false;
        }
      }
      if (!q) return true;
      const hay = `${it.id || ""} ${it.name || ""} ${it.nameEn || ""} ${it.brand || ""} ${it.kitName || ""} ${it.kindLabel || ""} ${it.subLabel || ""} ${it.folder || ""} ${it.prompt || ""} ${(it.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(q);
    });

    statusStrip.textContent = quickConfirmOnDblClick
      ? `共 ${visible.length} 项 · 单击选中、双击直接插入，也可拖入文件或按 Ctrl/⌘ + V 粘贴`
      : `共 ${visible.length} 项 · 单击图片直接选用/取消，也可拖入文件或按 Ctrl/⌘ + V 粘贴`;

    if (!pool.length) {
      if (activeTab === "asset:mine") {
        grid.appendChild(el("div", { class: "ref-picker-empty" },
          el("strong", null, "我的资产库还没有带图资产"),
          el("p", { class: "muted" }, "可直接切换到「本地上传 / 粘贴」拖入或粘贴图片，也可以从「我的作品 / 灵感库 / 官方图库 / 扩展图库」选图。"),
          el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
            el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => switchTab("upload") }, "📤 本地上传 / 粘贴"),
            workItems.length > 0
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => switchTab("works") }, `🎨 从我的作品选 (${workItems.length})`)
              : null
          )
        ));
        return;
      }
      if (activeTab === "asset:official") {
        grid.appendChild(el("div", { class: "ref-picker-empty" },
          el("strong", null, "暂无官方图库素材"),
          el("p", { class: "muted" }, "可以先使用「本地上传 / 粘贴」或切换其他资产库栏目。")
        ));
        return;
      }
      if (activeTab === "works" || activeTab === "inspirations") {
        grid.appendChild(el("div", { class: "ref-picker-empty" },
          el("strong", null, activeTab === "works" ? "还没有本地作品图片" : "灵感库里还没有带图条目"),
          el("p", { class: "muted" }, "可以切换到「本地上传 / 粘贴」直接拖入或 Ctrl/⌘ + V 粘贴图片。"),
          el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => switchTab("upload") }, "📤 本地上传 / 粘贴")
        ));
        return;
      }
    }

    if (!visible.length) {
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "当前筛选条件下没有匹配的参考图"));
      return;
    }

    visible.forEach((it, idx) => {
      const selPath = itemSelectedPath(it);
      const isSel = Boolean(selPath && selectedRefs.includes(selPath));
      const isBusy = materializingKey === `insp:${it.id}` || materializingKey === `official:${it.id}`;
      let thumbSrc = "";
      if (it.source === "official") {
        thumbSrc = it.localPath ? localImg(it.localPath) : (it.officialImage ? localImg(it.officialImage, 480) : "");
      } else {
        thumbSrc = it.image ? localImg(it.thumb || it.image) : (it.remoteUrl ? remoteThumb(it.remoteUrl) : "");
      }
      const isFullFrame = activeTab === "works" || activeTab === "inspirations";
      const wrap = el("div", { class: "rp-thumb-wrap" + (isFullFrame ? " is-contain-thumb" : ""), dataset: { fallback: it.id || "图" } });
      const img = el("img", {
        src: thumbSrc,
        alt: it.name || it.id || "参考图",
        decoding: "async",
        loading: idx < 18 ? "eager" : "lazy",
        ...(thumbSrc.startsWith("/files/local") ? { "data-local-fallback": "1" } : {}),
      });
      img.addEventListener("load", () => { img.classList.add("is-loaded"); wrap.classList.remove("is-error"); });
      img.addEventListener("error", () => { img.classList.add("is-error"); wrap.classList.add("is-error"); });
      if (img.complete && img.naturalWidth > 0) img.classList.add("is-loaded", "is-instant");

      const checkBadge = el("span", { class: "rp-check-badge", "aria-hidden": "true" }, isBusy ? "准备中…" : (isSel ? "✓ 已选" : ""));
      const previewBtn = el("button", {
        type: "button",
        class: "rp-card-quick-btn",
        title: "在右侧大图预览",
        onClick: (e) => {
          e.stopPropagation();
          inspected = { mode: "asset", item: it };
          renderInspector();
        },
      }, "预览");
      wrap.append(img, checkBadge, previewBtn);

      let metaSub = "";
      if (activeTab === "works") {
        metaSub = it.subLabel || "我的作品";
      } else if (activeTab === "inspirations") {
        metaSub = it.folder || "灵感库";
      } else if (activeTab === "asset:official") {
        metaSub = it.brand ? `品牌合作 · ${it.brand}` : (OFFICIAL_GALLERY_KINDS[it.kind] || "官方精选");
      } else {
        metaSub = activeKitId === "ALL"
          ? `${it.kitName || "资产库"} · ${it.kindLabel || "参考图"}`
          : (it.kindLabel || "参考图");
      }

      const card = el("div", {
        role: "button",
        tabindex: "0",
        class: "rp-card" + (isSel ? " is-selected" : "") + (newlyAddedPath && selPath === newlyAddedPath ? " is-just-added" : ""),
        "aria-pressed": String(isSel),
        dataset: { refPath: selPath || "", assetId: it.id || "" },
        onClick: () => { void selectGridItem(it); },
        onDblclick: async (e) => {
          if (!quickConfirmOnDblClick) return;
          e.preventDefault();
          if (!itemSelectedPath(it)) {
            await selectGridItem(it);
          }
          const finalPath = itemSelectedPath(it);
          if (finalPath) {
            if (limit === 1) {
              selectedRefs = [finalPath];
            } else if (!selectedRefs.includes(finalPath) && selectedRefs.length < limit) {
              selectedRefs.push(finalPath);
            }
            triggerConfirm();
          }
        },
        onKeydown: (e) => {
          if (e.target !== e.currentTarget) return;
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            void selectGridItem(it);
          }
        },
      },
        wrap,
        el("div", { class: "rp-card-meta" },
          el("small", { class: "mono" }, metaSub),
          el("strong", null, isBusy ? "正在加载…" : (it.name || it.id || "参考图"))
        )
      );
      grid.appendChild(card);
    });
    if (newlyAddedPath) {
      const target = newlyAddedPath;
      newlyAddedPath = "";
      setTimeout(() => {
        grid.querySelectorAll(".rp-card.is-just-added").forEach((c) => {
          if (c.dataset.refPath === target) c.classList.remove("is-just-added");
        });
      }, 1500);
    }
  }

  // ---------- Center Grid (扩展图库: 姿态 / 衣装 / 人像 / 自定义扩展图库) ----------

  function renderExtGrid() {
    clear(grid);
    grid.classList.add("is-ext-grid");
    const gal = activeExtGallery();
    if (!gal) {
      statusStrip.textContent = "暂无可用的扩展图库";
      grid.appendChild(el("div", { class: "ref-picker-empty" },
        el("strong", null, "暂无扩展图库"),
        el("p", { class: "muted" }, "可在「资产库 → 扩展图库」安装姿态、衣装、人像等视觉参考图库。")
      ));
      return;
    }

    if (!gal.installed) {
      const installing = extInstallingSet.has(gal.id);
      statusStrip.textContent = `${gal.name} · 🔒 仅存本机，不同步至网站`;
      grid.appendChild(el("div", { class: "ref-picker-empty" },
        el("div", { style: { fontSize: "28px" } }, galleryIcon(gal)),
        el("strong", null, installing ? `正在安装「${gal.name}」索引…` : `「${gal.name}」尚未安装到本地`),
        el("p", { class: "muted" }, gal.description || "由客户端直接从 AtomGit 国内镜像安装轻量索引（约 1 秒完成），图片按需缓存在本机，绝不上传或同步到网站。"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: installing,
          onClick: () => installPackInline(gal),
        }, installing ? "正在从 AtomGit 安装…" : `⚡ 一键安装「${gal.name}」`)
      ));
      return;
    }

    if (extLoadingSet.has(gal.id) || !extItemsCache.has(gal.id)) {
      statusStrip.textContent = `正在加载 ${gal.name || gal.id}…`;
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, `正在加载 ${gal.name || gal.id}…`));
      return;
    }

    const items = extItemsCache.get(gal.id) || [];
    const q = searchQuery.trim().toLowerCase();
    const visible = items.filter((it) => {
      if (extSeries && (it.meta?.series || "") !== extSeries) return false;
      if (extCategory !== "ALL" && (it.category || "other") !== extCategory) return false;
      if (!q) return true;
      const hay = `${it.id || ""} ${it.name || ""} ${it.nameEn || ""} ${it.categoryName || ""} ${it.traits || ""} ${(it.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(q);
    });

    const extMeta = getExtMeta(gal);
    statusStrip.title = extMeta.attribution ? `署名说明：${extMeta.attribution}` : "";
    statusStrip.textContent = gal.multiVariant
      ? `共 ${visible.length} 组姿态 · 点击卡片在右侧对比 5 视角，或直接点卡片右下「＋ 选视角」快速添加 · 🔒 仅本机`
      : `共 ${visible.length} 项 · 单击卡片直接选用/取消 · 🔒 仅本机参考，不同步至网站`;

    if (!visible.length) {
      const canReveal = !extMeta.includeSensitive && (extMeta.hiddenSensitiveCount > 0 || extMeta.hiddenSensitiveVariantCount > 0);
      if (canReveal) {
        grid.appendChild(el("div", { class: "ref-picker-empty" },
          el("p", { class: "muted" },
            `当前筛选条件下没有可见条目，另有 ${extMeta.hiddenSensitiveCount > 0 ? `${extMeta.hiddenSensitiveCount} 张敏感素材` : `${extMeta.hiddenSensitiveVariantCount} 个敏感视角`}已默认隐藏。`
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => ensureExtItemsLoaded(gal, true, true),
          }, extMeta.hiddenSensitiveCount > 0 ? `显示已隐藏的 ${extMeta.hiddenSensitiveCount} 张敏感素材` : `显示已隐藏的 ${extMeta.hiddenSensitiveVariantCount} 个敏感视角`)
        ));
      } else {
        grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "当前筛选条件下没有匹配条目"));
      }
      return;
    }

    if (gal.multiVariant && (!inspected || inspected.gal?.id !== gal.id)) {
      inspected = { mode: "ext", gal, item: visible[0], angleKey: extAngle };
      renderInspector();
    }

    const slice = visible.slice(0, extPageLimit);
    slice.forEach((it, idx) => {
      const vars = Array.isArray(it.variants) ? it.variants : [];
      const activeVar = vars.length ? (vars.find((v) => v.key === extAngle) || vars[0]) : null;
      const thumbSrc = activeVar
        ? galleryImg(activeVar.thumbUrl || activeVar.imageUrl || "")
        : galleryImg(it.thumbUrl || it.imageUrl || "");

      const pickedAngles = vars.length
        ? vars.filter((v) => {
            const p = extKeyToPath.get(`${gal.id}:${it.id}:${v.key}`);
            return Boolean(p && selectedRefs.includes(p));
          })
        : [];
      const singlePath = !vars.length ? extKeyToPath.get(`${gal.id}:${it.id}:`) : "";
      const isSel = vars.length ? pickedAngles.length > 0 : Boolean(singlePath && selectedRefs.includes(singlePath));
      const isFocused = inspected?.mode === "ext" && inspected.gal?.id === gal.id && inspected.item?.id === it.id;

      const curAngleKey = activeVar?.key || "";
      const curAnglePath = extKeyToPath.get(`${gal.id}:${it.id}:${curAngleKey}`);
      const isCurAngleSel = Boolean(curAnglePath && selectedRefs.includes(curAnglePath));
      const isBusy = materializingKey === `${gal.id}:${it.id}:${curAngleKey}`;

      const wrap = el("div", { class: "rp-thumb-wrap is-ext-thumb", dataset: { fallback: it.id || "图" } });
      const img = el("img", {
        src: thumbSrc,
        alt: it.name || it.id,
        decoding: "async",
        loading: idx < 18 ? "eager" : "lazy",
      });
      img.addEventListener("load", () => { img.classList.add("is-loaded"); wrap.classList.remove("is-error"); });
      img.addEventListener("error", () => { img.classList.add("is-error"); wrap.classList.add("is-error"); });
      if (img.complete && img.naturalWidth > 0) img.classList.add("is-loaded", "is-instant");

      const badgeText = isSel
        ? (pickedAngles.length ? `✓ ${pickedAngles.map((v) => v.label).join("/")}` : "✓ 已选")
        : "";
      const checkBadge = el("span", { class: "rp-check-badge", "aria-hidden": "true" }, badgeText);
      const anglePill = (!isSel && vars.length > 1)
        ? el("span", { class: "rp-angle-pill", "aria-hidden": "true" }, `${vars.length}视角`)
        : null;

      const quickAction = vars.length > 1
        ? el("button", {
            type: "button",
            class: "rp-card-quick-btn" + (isCurAngleSel ? " is-picked" : ""),
            dataset: { quickPickPose: it.id },
            title: isCurAngleSel ? `取消已选「${activeVar.label}」` : `一键选用当前「${activeVar.label}」视角`,
            onClick: (e) => {
              e.stopPropagation();
              inspected = { mode: "ext", gal, item: it, angleKey: activeVar.key };
              toggleExtGalleryItem(gal, it, activeVar);
            },
          }, isBusy ? "缓存中…" : (isCurAngleSel ? `✓ ${activeVar.label}` : `＋ 选${activeVar.label}`))
        : el("button", {
            type: "button",
            class: "rp-card-quick-btn",
            title: "在右侧查看大图",
            onClick: (e) => {
              e.stopPropagation();
              inspected = { mode: "ext", gal, item: it, angleKey: "" };
              renderInspector();
            },
          }, "大图");

      wrap.append(img, anglePill, checkBadge, quickAction);

      const card = el("div", {
        role: "button",
        tabindex: "0",
        class: "rp-card is-ext-card" + (isSel ? " is-selected" : "") + (isFocused ? " is-focused" : ""),
        "aria-pressed": String(isSel),
        dataset: { extKind: gal.id, assetId: it.id || "" },
        onClick: () => {
          if (vars.length > 1) {
            inspected = { mode: "ext", gal, item: it, angleKey: activeVar?.key || vars[0].key };
            renderInspector();
            grid.querySelectorAll(".rp-card.is-focused").forEach((c) => c.classList.remove("is-focused"));
            card.classList.add("is-focused");
          } else {
            inspected = { mode: "ext", gal, item: it, angleKey: "" };
            toggleExtGalleryItem(gal, it, null);
          }
        },
        onKeydown: (e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            card.click();
          }
        },
      },
        wrap,
        el("div", { class: "rp-card-meta" },
          el("small", { class: "mono" }, vars.length > 1
            ? `${it.meta?.no || it.id} · ${it.categoryName || ""}`
            : `${it.id} · ${it.categoryName || ""}`),
          el("div", { class: "row", style: { gap: "4px", alignItems: "center", minWidth: 0 } },
            el("strong", { style: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, isBusy ? "正在缓存…" : (it.name || it.id)),
            it.sensitive ? el("span", { class: "badge gal-sensitive-badge", style: { flexShrink: 0 } }, "敏感素材") : null
          )
        )
      );
      grid.appendChild(card);
    });

    if (visible.length > extPageLimit) {
      grid.appendChild(el("div", { style: { gridColumn: "1 / -1", textAlign: "center", padding: "12px 0 4px" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { extPageLimit += 48; renderExtGrid(); },
        }, `加载更多（已显示 ${slice.length} / ${visible.length}）`)
      ));
    }
  }

  // ---------- Right Inspector ----------

  function renderInspector() {
    clear(inspectorHost);
    if (!inspected || !inspected.item) {
      inspectorHost.classList.add("hidden");
      return;
    }
    inspectorHost.classList.remove("hidden");

    if (inspected.mode === "ext") {
      const { gal, item } = inspected;
      const vars = Array.isArray(item.variants) ? item.variants : [];
      const isPose = vars.length > 1;
      const activeVar = isPose
        ? (vars.find((v) => v.key === inspected.angleKey) || vars.find((v) => v.key === extAngle) || vars[0])
        : null;
      if (activeVar) inspected.angleKey = activeVar.key;

      const compKey = `${gal.id}:${item.id}:${activeVar?.key || ""}`;
      const curPath = extKeyToPath.get(compKey);
      const isCurSel = Boolean(curPath && selectedRefs.includes(curPath));
      const isBusy = materializingKey === compKey;

      const thumbSrc = activeVar
        ? galleryImg(activeVar.thumbUrl || activeVar.imageUrl || "", 480)
        : galleryImg(item.thumbUrl || item.imageUrl || "", 480);
      const fullSrc = activeVar
        ? galleryImg(activeVar.imageUrl || activeVar.thumbUrl || "", 960)
        : galleryImg(item.imageUrl || item.thumbUrl || "", 960);

      const stageImg = el("img", { src: thumbSrc, alt: item.name || item.id });
      const seq = ++inspectStageSeq;
      if (fullSrc && fullSrc !== thumbSrc) {
        const pre = new Image();
        pre.onload = () => { if (seq === inspectStageSeq) stageImg.src = fullSrc; };
        pre.src = fullSrc;
      }

      const stepAngle = (delta) => {
        if (!isPose) return;
        const idx = vars.findIndex((v) => v.key === activeVar?.key);
        const nextIdx = (idx + delta + vars.length) % vars.length;
        inspected.angleKey = vars[nextIdx].key;
        renderInspector();
      };

      const stageBox = el("div", { class: "rp-inspect-stage" },
        stageImg,
        isPose
          ? el("button", {
              type: "button",
              class: "rp-stage-nav is-prev",
              title: "上一个视角 (←)",
              "aria-label": "上一个视角",
              onClick: () => stepAngle(-1),
            }, "‹")
          : null,
        isPose
          ? el("button", {
              type: "button",
              class: "rp-stage-nav is-next",
              title: "下一个视角 (→)",
              "aria-label": "下一个视角",
              onClick: () => stepAngle(1),
            }, "›")
          : null,
        activeVar ? el("span", { class: "rp-stage-angle-tag" }, activeVar.label) : null
      );

      let strip = null;
      if (isPose) {
        strip = el("div", { class: "rp-angle-strip", role: "listbox", "aria-label": "选择姿态视角" });
        vars.forEach((v) => {
          const vk = `${gal.id}:${item.id}:${v.key}`;
          const vp = extKeyToPath.get(vk);
          const vSel = Boolean(vp && selectedRefs.includes(vp));
          const vActive = activeVar && activeVar.key === v.key;
          const vBusy = materializingKey === vk;
          strip.appendChild(el("div", {
            role: "option",
            tabindex: "0",
            "aria-selected": String(vActive),
            class: "rp-angle-tile" + (vActive ? " is-active" : "") + (vSel ? " is-picked" : ""),
            dataset: { poseAnglePick: v.key },
            onClick: () => {
              inspected.angleKey = v.key;
              renderInspector();
            },
            onKeydown: (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                toggleExtGalleryItem(gal, item, v);
              }
            },
          },
            el("img", { src: galleryImg(v.thumbUrl || v.imageUrl || ""), alt: v.label, loading: "eager" }),
            el("button", {
              type: "button",
              class: "rp-angle-tile-pick" + (vSel ? " is-picked" : ""),
              title: vSel ? `取消已选「${v.label}」` : `直接选用「${v.label}」`,
              dataset: { poseAngleToggle: v.key },
              onClick: (e) => {
                e.stopPropagation();
                inspected.angleKey = v.key;
                toggleExtGalleryItem(gal, item, v);
              },
            }, vBusy ? "…" : (vSel ? "✓" : "＋")),
            el("span", { class: "rp-angle-tile-label" }, v.label)
          ));
        });
      }

      const ctaBtn = el("button", {
        type: "button",
        class: "btn btn-sm rp-inspect-cta" + (isCurSel ? "" : " btn-primary"),
        dataset: { role: "rp-inspect-toggle" },
        disabled: Boolean(materializingKey && !isBusy),
        onClick: () => toggleExtGalleryItem(gal, item, activeVar),
      }, isBusy
        ? "正在缓存到本地…"
        : isPose
          ? (isCurSel ? `✓ 已选「${activeVar.label}」（点击取消）` : `＋ 选用「${activeVar.label}」视角`)
          : (isCurSel ? "✓ 已选用（点击取消）" : "＋ 选用为参考图")
      );

      const extMeta = getExtMeta(gal);
      const attributionText = String(extMeta.attribution || gal.attribution || "").trim();
      inspectorHost.append(...[
        el("div", { class: "rp-inspect-head" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { class: "rp-inspect-title", title: item.name || item.id }, item.name || item.id),
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              `${item.meta?.no || item.id} · ${item.categoryName || gal.name}`
            )
          ),
          el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexShrink: 0 } },
            item.sensitive ? el("span", { class: "badge gal-sensitive-badge", style: { fontSize: "10.5px" } }, "敏感素材") : null,
            !isPose
              ? el("button", {
                  type: "button",
                  class: "icon-btn rp-inspect-close",
                  title: "收起预览",
                  "aria-label": "收起预览",
                  onClick: () => { inspected = null; renderInspector(); },
                }, "✕")
              : el("span", { class: "badge", style: { fontSize: "10.5px", flexShrink: 0 } }, "🔒 仅本机")
          )
        ),
        stageBox,
        strip,
        ctaBtn,
        attributionText ? el("p", { class: "muted rp-inspect-attrib", title: attributionText }, `署名说明：${attributionText}`) : null,
      ].filter(Boolean));
      return;
    }

    const item = inspected.item;
    const selPath = itemSelectedPath(item);
    const isSel = Boolean(selPath && selectedRefs.includes(selPath));
    const isBusy = materializingKey === `official:${item.id}` || materializingKey === `insp:${item.id}`;
    const stageSrc = item.source === "official"
      ? (item.localPath ? localImg(item.localPath) : (item.officialImage ? localImg(item.officialImage, 960) : ""))
      : (item.image ? localImg(item.image) : (item.remoteUrl ? remoteThumb(item.remoteUrl) : ""));
    const subMeta = item.source === "work"
      ? (item.subLabel || "我的作品")
      : (item.source === "inspiration"
        ? (item.folder || "灵感库")
        : (item.sourceLabel || item.kindLabel || "资产库"));
    inspectorHost.append(
      el("div", { class: "rp-inspect-head" },
        el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
          el("strong", { class: "rp-inspect-title" }, item.name || item.id || "参考图"),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, subMeta)
        ),
        el("button", {
          type: "button",
          class: "icon-btn rp-inspect-close",
          title: "收起预览",
          "aria-label": "收起预览",
          onClick: () => { inspected = null; renderInspector(); },
        }, "✕")
      ),
      el("div", { class: "rp-inspect-stage" },
        stageSrc.startsWith("/files/local")
          ? bindLocalImgFallback(el("img", { src: stageSrc, alt: item.name || "参考图" }))
          : el("img", { src: stageSrc, alt: item.name || "参考图" })
      ),
      el("button", {
        type: "button",
        class: "btn btn-sm rp-inspect-cta" + (isSel ? "" : " btn-primary"),
        disabled: isBusy,
        onClick: () => { void selectGridItem(item); },
      }, isBusy ? "准备原图…" : (isSel ? "✓ 已选用（点击取消）" : "＋ 选用为参考图"))
    );
  }

  // ---------- Right Selected References Dock ----------

  function renderSelectedDock() {
    clear(selectedDock);
    selectedDock.appendChild(
      el("div", { class: "rp-selected-head" },
        el("strong", { style: { fontSize: "12.5px" } }, `已选参考图 (${selectedRefs.length}/${limit})`),
        selectedRefs.length > 0
          ? el("button", {
              type: "button",
              class: "rp-link-btn",
              onClick: () => { selectedRefs = []; syncSelectionUI(); },
            }, "清空")
          : null
      )
    );

    if (!selectedRefs.length) {
      selectedDock.appendChild(
        el("div", { class: "rp-selected-empty muted" },
          "暂未选择参考图。可直接拖入/粘贴本地图片，或在左侧切换到资产库、我的作品、灵感库点选。"
        )
      );
      return;
    }

    const list = el("div", { class: "rp-selected-list" });
    selectedRefs.forEach((rp, idx) => {
      const meta = itemByPath.get(rp);
      const label = meta?.name || `参考图 ${idx + 1}`;
      const sub = meta?.sourceLabel || meta?.kindLabel || "本次临时参考图";
      list.appendChild(el("div", { class: "rp-selected-row" },
        bindLocalImgFallback(el("img", { class: "rp-selected-thumb", src: localImg(rp), alt: label }), { compact: true }),
        el("div", { class: "rp-selected-meta" },
          el("strong", { title: label }, label),
          el("span", { class: "muted" }, sub)
        ),
        el("button", {
          type: "button",
          class: "rp-selected-rm",
          title: `移除 ${label}`,
          "aria-label": `移除参考图 ${label}`,
          onClick: () => {
            selectedRefs.splice(idx, 1);
            syncSelectionUI();
          },
        }, "×")
      ));
    });
    selectedDock.appendChild(list);
  }

  function syncSelectionUI() {
    confirmBtn.textContent = formatConfirmText();
    confirmBtn.disabled = requireSelection && !selectedRefs.length;
    clearBtn.disabled = selectedRefs.length === 0;
    renderSelectedDock();
    renderInspector();
    if (activeTab === "asset:extensions") {
      renderExtGrid();
    } else if (activeTab !== "upload") {
      grid.querySelectorAll(".rp-card").forEach((card) => {
        const p = card.dataset.refPath || "";
        const isSel = Boolean(p && selectedRefs.includes(p));
        card.classList.toggle("is-selected", isSel);
        card.setAttribute("aria-pressed", String(isSel));
        const badge = card.querySelector(".rp-check-badge");
        if (badge) badge.textContent = isSel ? "✓ 已选" : "";
      });
    }
  }

  // ---------- Local Upload / Clipboard Panel ----------

  let uploadDestBar = null;
  let uploadDropBtn = null;
  let uploadPasteBtn = null;
  let uploadStatusText = null;

  function syncUploadMetaVisibility() {
    const saving = willSaveToLibrary();
    const kitLbl = activeKitName(uploadKitId);
    const kindLbl = ASSET_KIT_KIND_LABELS[uploadAssetKind] || "参考图";
    if (uploadDestBar) {
      uploadDestBar.classList.toggle("is-saving", saving);
      clear(uploadDestBar);
      if (saving) {
        uploadDestBar.append(
          el("div", { class: "rp-upload-dest-copy" },
            el("span", { "aria-hidden": "true" }, "📁"),
            el("strong", null, `将同时存入资产库 ·「${kitLbl} / ${kindLbl}」`),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "后续创作可随时复用")
          ),
          el("button", {
            type: "button",
            class: "rp-upload-dest-clear",
            onClick: () => {
              saveToAssetKit = false;
              renderUploadPanel();
            },
          }, "取消入库")
        );
      } else {
        uploadDestBar.append(
          el("div", { class: "rp-upload-dest-copy" },
            el("span", { "aria-hidden": "true" }, "🍃"),
            el("strong", null, "仅本次使用 · 不会存入资产库"),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "临时导入，用完不占资产库")
          )
        );
      }
    }
    if (!isUploading && uploadStatusText) {
      uploadStatusText.textContent = saving
        ? `上传或粘贴后将存入「${kitLbl} · ${kindLbl}」并勾选为本次参考图`
        : "直接上传、拖拽或 Ctrl/⌘ + V 粘贴即可；如需同步收藏，可勾选下方「同时存入资产库」";
    }
    syncDropOverlayCopy();
  }

  function setUploadingState(busy, message = "") {
    isUploading = busy;
    if (uploadDropBtn) {
      uploadDropBtn.disabled = busy;
      uploadDropBtn.textContent = busy ? "正在处理图片…" : "＋ 选择本地图片";
    }
    if (uploadPasteBtn) {
      uploadPasteBtn.disabled = busy;
    }
    if (uploadStatusText) {
      const saving = willSaveToLibrary();
      const kitLbl = activeKitName(uploadKitId);
      const kindLbl = ASSET_KIT_KIND_LABELS[uploadAssetKind] || "参考图";
      uploadStatusText.textContent = message || (saving
        ? `上传或粘贴后将存入「${kitLbl} · ${kindLbl}」并勾选为本次参考图`
        : "直接上传、拖拽或 Ctrl/⌘ + V 粘贴即可；如需同步收藏，可勾选下方「同时存入资产库」");
    }
  }

  async function processIncomingFiles(files, sourceLabel = "上传") {
    const imgFiles = Array.from(files || []).filter((f) => {
      const t = String(f?.type || "").toLowerCase();
      return t.startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(f?.name || "");
    });
    if (!imgFiles.length) return;
    if (isUploading) {
      toast("正在处理上一张图片，请稍候");
      return;
    }

    const shouldSave = willSaveToLibrary();
    const targetKit = uploadKitId || defaultKitId || "kit_default";
    const targetKind = uploadAssetKind || "ref";
    const targetKitLabel = activeKitName(targetKit);
    const targetKindLabel = ASSET_KIT_KIND_LABELS[targetKind] || "参考图";
    if (!shouldSave && limit > 1 && selectedRefs.length >= limit) {
      toast(`最多选用 ${limit} 张参考图，请先移除一张`);
      return;
    }

    setUploadingState(true, `正在${sourceLabel} ${imgFiles.length} 张图片…`);
    let addedToSelection = 0;
    let savedToLibCount = 0;
    let skippedByLimit = 0;
    const customName = uploadNameInput.value.trim();

    try {
      for (let i = 0; i < imgFiles.length; i++) {
        const f = imgFiles[i];
        if (shouldSave) {
          const name = fileDisplayName(f, customName, i, imgFiles.length);
          const dataUrl = await fileToDataUrl(f);
          const { item } = await saveImageDataUrlToAssetKit({
            kitId: targetKit,
            kind: targetKind,
            name,
            dataUrl,
          });
          personalItems = [item, ...personalItems.filter((x) => x.id !== item.id && x.image !== item.image)];
          const kitEntry = personalKits.find((k) => k.id === targetKit);
          if (kitEntry) kitEntry.imageCount = personalItems.filter((x) => x.kitId === targetKit).length;
          indexItems();
          savedToLibCount++;
          newlyAddedPath = item.image;
          if (limit === 1) {
            selectedRefs = [item.image];
            addedToSelection = 1;
          } else if (!selectedRefs.includes(item.image)) {
            if (selectedRefs.length < limit) {
              selectedRefs.push(item.image);
              addedToSelection++;
            } else {
              skippedByLimit++;
            }
          }
        } else {
          if (limit > 1 && selectedRefs.length >= limit) {
            skippedByLimit++;
            continue;
          }
          const path = await importTempReferenceFile(f);
          itemByPath.set(path, {
            name: fileDisplayName(f, customName, i, imgFiles.length),
            image: path,
            sourceLabel: `${sourceLabel}临时参考图`,
          });
          if (limit === 1) {
            selectedRefs = [path];
            addedToSelection = 1;
          } else if (!selectedRefs.includes(path)) {
            selectedRefs.push(path);
            addedToSelection++;
          }
        }
      }

      uploadNameInput.value = "";
      if (savedToLibCount > 0) {
        renderRail();
      }
      syncSelectionUI();

      if (savedToLibCount > 0) {
        toast(skippedByLimit > 0
          ? `已存入「${targetKitLabel} · ${targetKindLabel}」${savedToLibCount} 张（已达 ${limit} 张上限，部分未自动勾选）`
          : `已${sourceLabel} ${savedToLibCount} 张图片并存入资产库 ·「${targetKitLabel} / ${targetKindLabel}」`);
      } else if (addedToSelection > 0) {
        toast(skippedByLimit > 0
          ? `已添加 ${addedToSelection} 张临时参考图（最多 ${limit} 张，超出已忽略）`
          : `已${sourceLabel} ${addedToSelection} 张临时参考图（未存入资产库）`);
      }
    } catch (e) {
      toast(e?.message || `${sourceLabel}图片失败`);
    } finally {
      setUploadingState(false);
    }
  }

  localFileInput.addEventListener("change", async () => {
    const files = Array.from(localFileInput.files || []);
    localFileInput.value = "";
    if (files.length) await processIncomingFiles(files, "上传");
  });

  async function triggerClipboardPaste() {
    try {
      const res = await readClipboardImagesViaApi();
      if (!res.supported) {
        toast("请直接按 Ctrl/⌘ + V 粘贴剪贴板图片");
        return;
      }
      if (!res.files.length) {
        toast("剪贴板里当前没有图片，请先截图或复制图片后再试");
        return;
      }
      await processIncomingFiles(res.files, "粘贴");
    } catch {
      toast("请直接按 Ctrl/⌘ + V 粘贴剪贴板图片");
    }
  }

  function renderUploadPanel() {
    clear(uploadHost);
    if (personalKits.length && !personalKits.some((k) => k.id === uploadKitId)) {
      uploadKitId = defaultKitId || personalKits[0].id;
    }

    uploadDestBar = el("div", { class: "rp-upload-dest-bar", role: "status", "aria-live": "polite" });

    const archiveCheck = el("input", {
      type: "checkbox",
      checked: saveToAssetKit,
      onChange: () => {
        saveToAssetKit = archiveCheck.checked;
        renderUploadPanel();
      },
    });

    const kitOptions = personalKits.length
      ? personalKits.map((k) => el("option", { value: k.id, selected: k.id === uploadKitId }, k.name))
      : [el("option", { value: "kit_default", selected: true }, "默认资料库")];
    const kitSelect = el("select", {
      class: "select",
      "aria-label": "选择目标资产库",
      onChange: () => {
        uploadKitId = kitSelect.value;
        syncUploadMetaVisibility();
      },
    }, ...kitOptions);

    const kindPillsWrap = el("div", { class: "ref-picker-cat-pills", role: "group", "aria-label": "选择存入资产类型" },
      ...ASSET_KIT_IMAGE_KINDS.map((k) => {
        const active = uploadAssetKind === k.key;
        return el("button", {
          type: "button",
          class: "btn btn-sm ref-picker-cat-pill" + (active ? " btn-primary is-selected" : ""),
          "aria-pressed": String(active),
          onClick: () => {
            if (isUploading) return;
            uploadAssetKind = k.key;
            renderUploadPanel();
          },
        }, active ? `✓ ${k.label}` : k.label);
      })
    );

    const archiveFields = saveToAssetKit
      ? el("div", { class: "rp-upload-archive-fields" },
          el("div", { class: "rp-upload-archive-row" },
            el("span", { class: "ref-picker-field-label" }, "目标资料库"),
            kitSelect
          ),
          el("div", { class: "rp-upload-archive-row" },
            el("span", { class: "ref-picker-field-label" }, "资产类型"),
            kindPillsWrap
          ),
          el("div", { class: "ref-picker-upload-meta" },
            el("label", { class: "ref-picker-field-label" }, "资产名称"),
            uploadNameInput
          )
        )
      : null;

    const archiveBox = el("div", { class: "rp-upload-archive-box" },
      el("div", { class: "rp-upload-archive-head" },
        el("label", { class: "rp-upload-archive-toggle" },
          archiveCheck,
          el("span", null, "同时存入资产库（可选）")
        ),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "勾选后同步保存到所选资料库")
      ),
      archiveFields
    );

    uploadDropBtn = el("button", {
      type: "button",
      class: "btn btn-primary btn-sm",
      onClick: () => localFileInput.click(),
    }, "＋ 选择本地图片");

    uploadPasteBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => { void triggerClipboardPaste(); },
    }, "📋 读取剪贴板图片");

    uploadStatusText = el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "");

    const dropzone = el("div", { class: "ref-picker-dropzone" },
      el("div", { class: "ref-picker-dropzone-title" }, "选择本地图片、拖拽至此，或直接按 Ctrl/⌘ + V 粘贴图片"),
      el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
        uploadDropBtn,
        uploadPasteBtn
      ),
      uploadStatusText
    );

    uploadHost.appendChild(el("div", { class: "ref-picker-upload-card" },
      dropzone,
      uploadDestBar,
      archiveBox
    ));
    syncUploadMetaVisibility();
    setUploadingState(isUploading);
  }

  function renderCenter() {
    const isUpload = activeTab === "upload";
    const isExt = activeTab === "asset:extensions";
    renderToolbar();
    grid.classList.toggle("hidden", isUpload);
    uploadHost.classList.toggle("hidden", !isUpload);

    if (isUpload) {
      renderUploadPanel();
    } else if (isExt) {
      const gal = activeExtGallery();
      if (gal && gal.installed) ensureExtItemsLoaded(gal);
      renderExtGrid();
    } else {
      renderGrid();
    }
  }

  function renderAll() {
    renderRail();
    renderCenter();
    renderInspector();
    renderSelectedDock();
    confirmBtn.textContent = formatConfirmText();
    confirmBtn.disabled = requireSelection && !selectedRefs.length;
    clearBtn.disabled = selectedRefs.length === 0;
  }

  // Global drag-and-drop across the entire modal workspace
  let dragDepth = 0;
  workspace.addEventListener("dragenter", (e) => {
    if (!e.dataTransfer?.types?.includes("Files")) return;
    e.preventDefault();
    dragDepth++;
    syncDropOverlayCopy();
    dropOverlay.classList.remove("hidden");
  });
  workspace.addEventListener("dragover", (e) => {
    if (!e.dataTransfer?.types?.includes("Files")) return;
    e.preventDefault();
  });
  workspace.addEventListener("dragleave", (e) => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) dropOverlay.classList.add("hidden");
  });
  workspace.addEventListener("drop", async (e) => {
    dragDepth = 0;
    dropOverlay.classList.add("hidden");
    const files = Array.from(e.dataTransfer?.files || []);
    if (files.length) {
      e.preventDefault();
      await processIncomingFiles(files, "拖入");
    }
  });

  let searchTimer = null;
  searchInput.addEventListener("input", () => {
    searchQuery = searchInput.value;
    extPageLimit = 48;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      if (activeTab === "asset:extensions") renderExtGrid();
      else renderGrid();
    }, 60);
  });

  const onDialogPaste = async (e) => {
    if (e.defaultPrevented || !dlg?.open || !dlg.contains(e.target)) return;
    const files = extractClipboardImageFiles(e);
    if (!files.length) return;
    e.preventDefault();
    await processIncomingFiles(files, "粘贴");
  };

  const onDialogKeydown = (e) => {
    if (!dlg?.open) return;
    if (e.target instanceof HTMLElement && e.target.closest("input, textarea, select")) return;
    if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && inspected?.mode === "ext") {
      const vars = Array.isArray(inspected.item?.variants) ? inspected.item.variants : [];
      if (vars.length > 1) {
        e.preventDefault();
        const idx = vars.findIndex((v) => v.key === inspected.angleKey);
        const delta = e.key === "ArrowRight" ? 1 : -1;
        inspected.angleKey = vars[(idx + delta + vars.length) % vars.length].key;
        renderInspector();
      }
    }
  };

  const body = el("div", { class: "ref-picker-studio-body" }, localFileInput, workspace);

  async function refreshPersonalLibrary() {
    const res = await fetchPersonalAssetLibrary();
    personalKits = res.kits;
    defaultKitId = res.defaultKitId || "kit_default";
    if (!personalKits.some((k) => k.id === uploadKitId)) uploadKitId = defaultKitId;
    personalItems = res.items;
    loadingPersonal = false;
    indexItems();
    if (dlg?.open) renderAll();
  }

  async function refreshExtensionGalleries(reloadActiveExt = false) {
    extGalleries = await fetchExtensionGalleries();
    if (reloadActiveExt) {
      const curGal = activeExtGallery();
      if (curGal && curGal.installed) ensureExtItemsLoaded(curGal, true);
    }
    if (dlg?.open) {
      renderRail();
      if (activeTab === "asset:extensions") renderCenter();
    }
  }

  const unsubEvents = onEvent((ev) => {
    if (!dlg?.open) return;
    if (ev?.kind === "galleries") void refreshExtensionGalleries(true);
    if (ev?.kind === "asset-kits") void refreshPersonalLibrary();
    if (ev?.kind === "inspirations") {
      api("GET", "/api/inspirations?limit=150").then((inspRes) => {
        applyInspirationsHydration(inspRes);
        indexItems();
        if (dlg?.open) {
          renderRail();
          if (activeTab === "inspirations") renderCenter();
        }
      }).catch(() => {});
    }
  });

  const appDlg = document.getElementById("app-dialog");
  const useStacked = Boolean(stacked || appDlg?.open || appDlg?.hasAttribute?.("open"));
  const openModalFn = useStacked ? showStackedModal : showModal;
  const dlg = openModalFn(title, body, [cancelBtn, confirmBtn], {
    className: "modal-picker modal-ref-picker modal-ref-picker-studio",
    flush: true,
    onClose: () => {
      clearTimeout(searchTimer);
      unsubEvents?.();
      document.removeEventListener("paste", onDialogPaste);
      document.removeEventListener("keydown", onDialogKeydown);
    },
  });
  if (useStacked && dlg?._closeSelf) {
    closeThisModal = dlg._closeSelf;
  }
  document.addEventListener("paste", onDialogPaste);
  document.addEventListener("keydown", onDialogKeydown);

  const withTimeout = (promise, ms, fallback) =>
    Promise.race([
      promise,
      new Promise((resolve) => setTimeout(() => resolve(fallback), ms)),
    ]);

  function applyWorksHydration(worksRes) {
    const wSeen = new Set();
    workItems = [];
    for (const run of (Array.isArray(worksRes?.items) ? worksRes.items : [])) {
      const doneImgs = (Array.isArray(run?.images) ? run.images : []).filter((im) => im && im.status === "done" && im.path);
      doneImgs.forEach((im, idx) => {
        if (wSeen.has(im.path)) return;
        wSeen.add(im.path);
        const titleStr = run.title || im.subject || "本地作品";
        workItems.push({
          id: im.id || `${run.id}_${idx}`,
          runId: run.id || "",
          name: doneImgs.length > 1 ? `${titleStr} #${idx + 1}` : titleStr,
          image: im.path,
          thumb: im.thumb || im.path,
          kind: "work",
          collectionIds: Array.isArray(run.collectionIds) ? run.collectionIds : [],
          tags: Array.isArray(run.tags) ? run.tags : [],
          starred: Boolean(run.starred),
          subLabel: run.modelLabel || run.mode || "作品",
          sourceLabel: "我的作品",
          prompt: String(im.prompt || run.originalRequest || im.subject || "").trim(),
          promptZh: String(im.subject || run.originalRequest || "").trim(),
          source: "work",
        });
      });
    }
  }

  function applyInspirationsHydration(inspRes) {
    const iSeen = new Set();
    inspItems = [];
    for (const it of (Array.isArray(inspRes?.items) ? inspRes.items : [])) {
      const lp = String(it?.imagePath || "").trim();
      const ru = String(it?.imageUrl || "").trim();
      if (!lp && !ru) continue;
      const dedupKey = lp || ru;
      if (iSeen.has(dedupKey)) continue;
      iSeen.add(dedupKey);
      const rawFolder = String(it?.folder || "").trim();
      inspItems.push({
        id: it.id || dedupKey,
        name: it.title || it.name || "灵感参考",
        image: lp,
        remoteUrl: ru,
        kind: "inspiration",
        rawFolder,
        folder: rawFolder || it.category || "未分组",
        sourceLabel: rawFolder ? `灵感库 · ${rawFolder}` : "灵感库",
        tags: Array.isArray(it.tags) ? it.tags : [],
        prompt: String(it.prompt || it.promptZh || it.rawText || "").trim(),
        promptZh: String(it.promptZh || it.prompt || it.rawText || "").trim(),
        source: "inspiration",
      });
    }

    // Build dynamic folder list in exact order returned by /api/inspirations
    const folderOrder = [];
    const seenFolder = new Set();
    const pushFolderName = (raw) => {
      const clean = String(raw || "").trim();
      if (!clean || clean === "__ungrouped__" || seenFolder.has(clean)) return;
      seenFolder.add(clean);
      folderOrder.push(clean);
    };
    if (Array.isArray(inspRes?.folderItems)) {
      for (const f of inspRes.folderItems) pushFolderName(f?.name);
    } else if (Array.isArray(inspRes?.folders)) {
      for (const name of inspRes.folders) pushFolderName(name);
    }
    for (const it of inspItems) {
      if (it.rawFolder) pushFolderName(it.rawFolder);
    }

    const nextFolders = folderOrder.map((name) => ({
      key: name,
      label: name,
      count: inspItems.filter((it) => it.rawFolder === name).length,
    }));
    const ungroupedCount = inspItems.filter((it) => !it.rawFolder).length;
    if (nextFolders.length > 0 && ungroupedCount > 0) {
      nextFolders.push({ key: "__ungrouped__", label: "未分组", count: ungroupedCount });
    }
    inspFolders = nextFolders;
    if (activeInspFolder && !inspFolders.some((f) => f.key === activeInspFolder)) {
      activeInspFolder = "";
    }
  }

  // Synchronous SWR seed if cache is warm
  const cachedPersonal = getCachedPersonalAssetLibrary();
  if (cachedPersonal) {
    personalKits = cachedPersonal.kits;
    defaultKitId = cachedPersonal.defaultKitId || "kit_default";
    uploadKitId = defaultKitId;
    personalItems = cachedPersonal.items;
    loadingPersonal = false;
  }
  const cachedOfficialRes = getCachedApi("/api/resources/assets?official=1");
  if (cachedOfficialRes) {
    officialItems = normalizeOfficialItems(cachedOfficialRes.items || []);
    loadingOfficial = false;
  }
  const cachedWorksRes = getCachedApi("/api/works?hasImages=1&limit=80") || getCachedApi("/api/works?q=&mode=&starred=&published=&hasImages=1&limit=60");
  if (cachedWorksRes) applyWorksHydration(cachedWorksRes);
  const cachedInspRes = getCachedApi("/api/inspirations?limit=150") || getCachedApi("/api/inspirations");
  if (cachedInspRes) applyInspirationsHydration(cachedInspRes);
  const cachedGalRes = getCachedApi("/api/galleries");
  const cachedPacksRes = getCachedApi("/api/galleries/packs");
  if (cachedGalRes || cachedPacksRes) {
    extGalleries = mergeExtensionGalleries(cachedGalRes?.galleries || [], cachedPacksRes?.packs || []);
  }
  indexItems();
  renderAll();

  // Progressive background hydration (non-blocking — upload tab is immediately interactive!)
  withTimeout(fetchPersonalAssetLibrary(), 8000, null).then((res) => {
    if (res) {
      personalKits = res.kits;
      defaultKitId = res.defaultKitId || "kit_default";
      if (!personalKits.some((k) => k.id === uploadKitId)) uploadKitId = defaultKitId;
      personalItems = res.items;
    }
    loadingPersonal = false;
    indexItems();
    if (dlg.open) {
      renderRail();
      if (activeTab === "asset:mine" || activeTab === "upload") renderCenter();
    }
  });

  withTimeout(fetchOfficialGalleryItems(), 8000, null).then((items) => {
    if (items) officialItems = items;
    loadingOfficial = false;
    indexItems();
    if (dlg.open) {
      renderRail();
      if (activeTab === "asset:official") renderCenter();
    }
  });

  withTimeout(fetchExtensionGalleries(), 8000, null).then((gals) => {
    if (gals) extGalleries = gals;
    if (dlg.open) {
      renderRail();
      if (activeTab === "asset:extensions") renderCenter();
    }
  });

  function fetchFilteredWorks() {
    const seq = ++workFetchSeq;
    const qs = new URLSearchParams({ hasImages: "1", limit: "120" });
    if (activeWorkCollection === "__starred__") qs.set("starred", "1");
    else if (activeWorkCollection) qs.set("collectionId", activeWorkCollection);
    if (activeWorkTag) qs.set("tag", activeWorkTag);
    return withTimeout(api("GET", `/api/works?${qs.toString()}`).catch(() => ({ items: [] })), 8000, { items: [] })
      .then((worksRes) => {
        if (seq !== workFetchSeq) return;
        applyWorksHydration(worksRes);
        indexItems();
        if (dlg.open) {
          renderRail();
          if (activeTab === "works") {
            renderToolbar();
            renderGrid();
          }
        }
      });
  }

  withTimeout(api("GET", "/api/works/org").catch(() => null), 8000, null)
    .then((orgRes) => {
      if (orgRes?.facets) {
        workOrgFacets = orgRes.facets;
        if (dlg.open) {
          renderRail();
          if (activeTab === "works") renderToolbar();
        }
      }
    });

  void fetchFilteredWorks();

  withTimeout(api("GET", "/api/inspirations?limit=150").catch(() => ({ items: [] })), 8000, { items: [] })
    .then((inspRes) => {
      applyInspirationsHydration(inspRes);
      indexItems();
      if (dlg.open) {
        renderRail();
        if (activeTab === "inspirations") renderCenter();
      }
    });
}
