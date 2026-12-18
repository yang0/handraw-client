import { api, clear, closeModal, el, galleryImg, getCachedApi, localImg, onEvent, remoteThumb, showModal, showStackedModal, toast } from "../api.js";

const BUILTIN_EXT_IGNORE = new Set(["styles", "layouts", "colors", "tones", "assets", "characters", "props", "scenes"]);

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
        asset?.image ? el("img", { src: localImg(asset.thumb || asset.image), alt: "" }) : null,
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
        toast(failed ? `已删除 ${removed.length} 张，${failed} 张未删除，请重试` : `已删除 ${removed.length} 张参考图`);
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
      }, el("img", { src: localImg(a.thumb || a.image), loading: "lazy", alt: "" }),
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
 * Studio 3-Zone Reference Image Picker Modal (#110):
 * - Left Rail: Sources (自建图库, 官方图库, 本地上传/粘贴, 扩展视觉参考库) + nested series/categories
 * - Center Canvas: Single compact toolbar + generous image-first card grid
 * - Right Dock: Live high-res preview & 5-angle visual picker + readable 已选参考图 list
 * - Global drag-and-drop overlay & Ctrl/⌘ + V clipboard paste anywhere in modal
 */
export function openReferencePickerModal({
  currentRefs = [],
  maxCount = MAX_REF_IMAGES,
  title = "选择参考图",
  initialTab = "mine",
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

  let categories = BUILTIN_ASSET_CATEGORIES.map((c) => ({ ...c }));
  let mineItems = [];
  let workItems = [];
  let inspItems = [];
  let officialItems = [];
  let extGalleries = []; // merged installed galleries + catalog packs
  const extItemsCache = new Map();
  const extLoadingSet = new Set();
  const extInstallingSet = new Set();
  const extKeyToPath = new Map();
  const itemByPath = new Map();
  const deleting = new Set();

  let loading = true;
  let activeTab = initialTab || "mine"; // "mine" | "works" | "inspirations" | "official" | "ext:<kind>" | "upload"
  let activeCategory = "ALL";
  const expandedTabs = new Set([activeTab]);
  let extSeries = "";
  let extAngle = "front";
  let extPageLimit = 48;

  // Right inspector state: { mode: "ext"|"asset", gal?, item, angleKey? }
  let inspected = null;
  let inspectStageSeq = 0;

  let materializingKey = "";
  let uploadCategory = ""; // Empty = temporary reference only; only saved to gallery when user explicitly selects a category (#627)
  let showNewCatForm = false;
  let isUploading = false;
  let searchQuery = "";
  let newlyAddedPath = "";

  const willSaveToLibrary = () => activeTab === "upload" && Boolean(String(uploadCategory || "").trim());

  // DOM shells
  const localFileInput = el("input", {
    type: "file",
    accept: "image/*",
    multiple: true,
    class: "hidden",
  });

  const leftRail = el("aside", { class: "rp-rail", "aria-label": "参考图来源与分类" });
  const toolbarEl = el("div", { class: "rp-toolbar" });
  const searchInput = el("input", {
    type: "search",
    class: "input rp-search-input",
    placeholder: "搜索编号、名称、角度或分类…",
    "aria-label": "搜索参考图",
  });
  const quickUploadBtn = el("button", {
    type: "button",
    class: "btn btn-sm rp-upload-quick-btn",
    title: "从本机文件夹直接选择图片（仅作为本次临时参考图，不存入自建图库）",
    onClick: () => localFileInput.click(),
  }, "📁 本地图片");
  const quickPasteBtn = el("button", {
    type: "button",
    class: "btn btn-sm rp-paste-btn",
    title: "读取剪贴板图片（仅作为本次临时参考图，不存入自建图库；也可按 Ctrl/⌘ + V）",
  }, "📋 粘贴");
  const toolbarExtras = el("div", { class: "rp-toolbar-extras" });
  const statusStrip = el("div", { class: "rp-status-strip muted", role: "status" }, "正在加载图库…");

  const grid = el("div", { class: "rp-grid" });
  const batch = createGalleryBatch(grid, renderAll, removeReferences);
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
  const dropOverlaySub = el("span", { class: "muted", style: { fontSize: "12px" } }, "仅用于本次创作，不会存入自建图库");
  const dropOverlay = el("div", { class: "rp-drop-overlay hidden", "aria-hidden": "true" },
    el("div", { class: "rp-drop-overlay-box" },
      el("span", { style: { fontSize: "26px" } }, "📥"),
      dropOverlayTitle,
      dropOverlaySub
    )
  );
  const syncDropOverlayCopy = () => {
    if (willSaveToLibrary()) {
      const catLbl = assetCategoryLabel(uploadCategory, categories);
      dropOverlayTitle.textContent = `松开即添加，并存入自建图库 ·「${catLbl}」`;
      dropOverlaySub.textContent = `将自动归类到「${catLbl}」便于后续复用`;
    } else {
      dropOverlayTitle.textContent = "松开鼠标即可添加为本次临时参考图";
      dropOverlaySub.textContent = "仅用于本次创作，不会存入自建图库";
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

  function triggerConfirm() {
    if (deleting.size || batch.managing) return;
    if (requireSelection && selectedRefs.length === 0) {
      toast("请先点击选择图片，或点击「📁 本地图片」导入");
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
      if (meta?.id) {
        return {
          index: idx + 1,
          source: "asset",
          assetId: meta.id,
          label: meta.name || "",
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
    placeholder: "图参名称（选填，留空默认使用文件名或时间戳）",
    "aria-label": "图参名称",
  });

  function indexItems() {
    for (const it of [...mineItems, ...workItems, ...inspItems, ...officialItems]) {
      if (it?.image) itemByPath.set(it.image, it);
    }
  }

  function currentPool() {
    if (activeTab === "works") return workItems;
    if (activeTab === "inspirations") return inspItems;
    if (activeTab === "official") return officialItems;
    return mineItems;
  }

  async function selectGridItem(it) {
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

  function activeExtGallery() {
    if (!activeTab.startsWith("ext:")) return null;
    const id = activeTab.slice(4);
    return extGalleries.find((g) => g.id === id) || null;
  }

  function mergeExtGalleries(galList, packList) {
    const byId = new Map();
    for (const g of (galList || [])) {
      if (!g || !g.id || BUILTIN_EXT_IGNORE.has(g.id)) continue;
      if (!g.supportsRefImage) continue;
      byId.set(g.id, {
        ...g,
        installed: true,
        count: Number(g.count || 0),
      });
    }
    for (const p of (packList || [])) {
      if (!p || !p.id) continue;
      const existing = byId.get(p.id);
      if (existing) {
        existing.badge = p.badge || existing.badge;
        existing.description = p.description || existing.description;
        existing.multiVariant = Boolean(existing.multiVariant || p.multiVariant);
        existing.localOnly = true;
      } else {
        byId.set(p.id, {
          id: p.id,
          name: p.name || p.id,
          nameEn: p.nameEn || "",
          description: p.description || "",
          badge: p.badge || "",
          multiVariant: Boolean(p.multiVariant),
          localOnly: true,
          supportsRefImage: true,
          installed: Boolean(p.installed),
          count: Number(p.itemCount || 0),
        });
      }
    }
    // Keep RuiC packs in a stable intuitive order: poses -> costumes -> faces -> others
    const order = ["ruic-poses", "ruic-costumes", "ruic-faces"];
    return Array.from(byId.values()).sort((a, b) => {
      const ia = order.indexOf(a.id);
      const ib = order.indexOf(b.id);
      if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
      return String(a.name || a.id).localeCompare(String(b.name || b.id), "zh-CN");
    });
  }

  function ensureExtItemsLoaded(gal, force = false) {
    if (!gal || !gal.installed) return;
    if (!force && (extItemsCache.has(gal.id) || extLoadingSet.has(gal.id))) return;
    extLoadingSet.add(gal.id);
    api("GET", `/api/galleries/${encodeURIComponent(gal.id)}/items`)
      .then((res) => {
        const list = Array.isArray(res?.items) ? res.items : [];
        extItemsCache.set(gal.id, list);
        if (activeTab === `ext:${gal.id}` && gal.multiVariant && list.length && (!inspected || inspected.gal?.id !== gal.id)) {
          inspected = { mode: "ext", gal, item: list[0], angleKey: extAngle };
        }
      })
      .catch(() => {
        extItemsCache.set(gal.id, []);
      })
      .finally(() => {
        extLoadingSet.delete(gal.id);
        if (activeTab === `ext:${gal.id}`) renderAll();
      });
  }

  async function installPackInline(gal) {
    if (!gal || extInstallingSet.has(gal.id)) return;
    extInstallingSet.add(gal.id);
    renderCenter();
    try {
      await api("POST", "/api/galleries/packs/install", { id: gal.id, mirror: "gitee" });
      toast(`已安装「${gal.name}」到本地`);
      await refreshGalleryMetadata(true);
      const updated = extGalleries.find((g) => g.id === gal.id);
      if (updated) ensureExtItemsLoaded(updated, true);
    } catch (e) {
      toast(e?.message || `安装「${gal.name}」失败`);
    } finally {
      extInstallingSet.delete(gal.id);
      renderAll();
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
    if (activeTab === `ext:${gal.id}`) renderExtGrid();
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
      if (activeTab === `ext:${gal.id}`) renderExtGrid();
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

  function createInlineCategoryForm({ onCreated, onCancel }) {
    const nameIn = el("input", {
      type: "text",
      class: "input",
      placeholder: "输入新分类名…",
      maxlength: "24",
      style: { width: "100%", padding: "5px 8px", fontSize: "12px" },
    });
    const createBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "创建");
    const submit = async () => {
      const label = nameIn.value.trim();
      if (!label) return toast("请输入分类名称");
      createBtn.disabled = true;
      try {
        const res = await saveAssetCategory({ label });
        if (Array.isArray(res?.items) && res.items.length) categories = res.items;
        toast(`已创建分类「${label}」`);
        onCreated?.(res?.category);
      } catch (e) {
        createBtn.disabled = false;
        toast(e?.message || "创建分类失败");
      }
    };
    createBtn.addEventListener("click", submit);
    nameIn.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); submit(); }
      else if (e.key === "Escape") { e.preventDefault(); onCancel?.(); }
    });
    queueMicrotask(() => nameIn.focus());
    return el("div", { class: "rp-rail-newcat" },
      nameIn,
      el("div", { class: "row", style: { gap: "4px", justifyContent: "flex-end" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => onCancel?.() }, "取消"),
        createBtn
      )
    );
  }

  function switchTab(nextTab, { collapsible = false } = {}) {
    if (activeTab === nextTab) {
      if (collapsible) {
        if (expandedTabs.has(nextTab)) {
          expandedTabs.delete(nextTab);
        } else {
          expandedTabs.add(nextTab);
        }
        renderRail();
      }
      return;
    }
    batch.reset();
    // Always reset archive category when leaving upload tab to prevent accidental cross-tab saves (#627).
    if (activeTab === "upload" && nextTab !== "upload") {
      uploadCategory = "";
      showUploadNewCatForm = false;
    }
    activeTab = nextTab;
    expandedTabs.clear();
    expandedTabs.add(nextTab);
    activeCategory = "ALL";
    extSeries = "";
    extPageLimit = 48;
    showNewCatForm = false;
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
    renderAll();
  }

  // ---------- Left Navigation Rail ----------

  function renderRail() {
    const prevScroll = leftRail.scrollTop;
    clear(leftRail);

    const makeSourceBtn = (id, ico, label, countText, extraBadge = "", opts = {}) => {
      const active = activeTab === id;
      const collapsible = Boolean(opts.collapsible);
      const expanded = collapsible && active && expandedTabs.has(id);
      const attrs = {
        type: "button",
        role: "tab",
        class: "rp-rail-item" + (active ? " is-active" : "") + (expanded ? " is-expanded" : ""),
        "aria-selected": String(active),
        "data-ref-tab": id,
        onClick: () => switchTab(id, { collapsible }),
      };
      if (collapsible) attrs["aria-expanded"] = String(expanded);
      return el("button", attrs,
        el("span", { class: "rp-rail-ico", "aria-hidden": "true" }, ico),
        el("span", { class: "rp-rail-label" }, label),
        extraBadge ? el("span", { class: "rp-rail-tag" }, extraBadge) : null,
        countText !== "" ? el("span", { class: "rp-rail-count" }, String(countText)) : null,
        collapsible ? el("span", { class: "rp-rail-caret", "aria-hidden": "true" }, "▸") : null
      );
    };

    // Group 1: 我的素材
    const myGroup = el("div", { class: "rp-rail-group" },
      el("div", { class: "rp-rail-heading" }, "我的素材"),
      makeSourceBtn("mine", "📦", "资产库", mineItems.length, "", { collapsible: true })
    );

    // Nested categories when 自建图库 is active and expanded
    if (activeTab === "mine" && expandedTabs.has("mine")) {
      const subList = el("div", { class: "rp-rail-sublist", role: "group", "aria-label": "自建图库分类" });
      const known = new Set(categories.map((c) => c.key));
      const catEntries = [
        { key: "ALL", label: "全部", count: mineItems.length },
        ...categories.map((c) => ({
          key: c.key,
          label: c.label,
          count: mineItems.filter((x) => (x.kind || "other") === c.key).length,
        })),
      ];
      for (const it of mineItems) {
        const k = it.kind || "other";
        if (!known.has(k)) {
          known.add(k);
          catEntries.push({ key: k, label: k, count: mineItems.filter((x) => (x.kind || "other") === k).length });
        }
      }
      if (!catEntries.some((c) => c.key === activeCategory)) activeCategory = "ALL";
      catEntries.forEach((c) => {
        subList.appendChild(el("button", {
          type: "button",
          class: "rp-rail-sub" + (activeCategory === c.key ? " is-active" : ""),
          dataset: { subKey: c.key },
          onClick: () => {
            activeCategory = c.key;
            subList.querySelectorAll(".rp-rail-sub[data-sub-key]").forEach((b) => {
              b.classList.toggle("is-active", b.dataset.subKey === c.key);
            });
            renderGrid();
          },
        }, el("span", null, c.label), el("span", { class: "rp-rail-count" }, String(c.count))));
      });
      if (showNewCatForm) {
        subList.appendChild(createInlineCategoryForm({
          onCreated: (created) => {
            showNewCatForm = false;
            if (created?.key) { activeCategory = created.key; }
            renderRail();
            renderGrid();
          },
          onCancel: () => { showNewCatForm = false; renderRail(); },
        }));
      } else {
        subList.appendChild(el("button", {
          type: "button",
          class: "rp-rail-sub rp-rail-sub-add",
          onClick: () => { showNewCatForm = true; renderRail(); },
        }, "＋ 新建分类"));
      }
      myGroup.appendChild(subList);
    }

    myGroup.appendChild(makeSourceBtn("works", "🎨", "我的作品", workItems.length));
    myGroup.appendChild(makeSourceBtn("inspirations", "💡", "灵感库", inspItems.length));
    if (officialItems.length > 0) {
      myGroup.appendChild(makeSourceBtn("official", "✨", "官方图库", officialItems.length));
    }
    myGroup.appendChild(makeSourceBtn("upload", "📤", "本地上传 / 粘贴", ""));
    leftRail.appendChild(myGroup);

    // Group 2: 视觉参考库 (RuiC-PoseAtlas & any installed extension galleries)
    if (extGalleries.length > 0) {
      const extGroup = el("div", { class: "rp-rail-group" },
        el("div", { class: "rp-rail-heading" },
          el("span", null, "视觉参考库"),
          el("span", { class: "rp-rail-lock", title: "仅存本机，不同步至网站" }, "🔒 仅本机")
        )
      );
      extGalleries.forEach((g) => {
        const tabId = `ext:${g.id}`;
        const countDisplay = g.installed ? (g.count || "") : "未装";
        const cachedItems = g.installed && extItemsCache.has(g.id) ? (extItemsCache.get(g.id) || []) : null;
        let extSeriesMap = null;
        let extCatMap = null;
        let hasExtSub = false;
        if (cachedItems) {
          extSeriesMap = new Map();
          cachedItems.forEach((it) => {
            const sk = it.meta?.series;
            if (!sk) return;
            if (!extSeriesMap.has(sk)) extSeriesMap.set(sk, { key: sk, label: it.meta?.seriesShort || sk, count: 0 });
            extSeriesMap.get(sk).count++;
          });
          if (extSeriesMap.size > 1) {
            hasExtSub = true;
          } else {
            extCatMap = new Map();
            cachedItems.forEach((it) => {
              const ck = it.category || "other";
              if (!extCatMap.has(ck)) extCatMap.set(ck, { key: ck, label: it.categoryName || ck, count: 0 });
              extCatMap.get(ck).count++;
            });
            hasExtSub = extCatMap.size > 1 && extCatMap.size <= 12;
          }
        }
        extGroup.appendChild(makeSourceBtn(tabId, galleryIcon(g), g.name || g.id, countDisplay, g.multiVariant ? "5视角" : "", { collapsible: hasExtSub }));

        // Nested series or categories right underneath the active and expanded extension library
        if (activeTab === tabId && hasExtSub && expandedTabs.has(tabId)) {
          const items = cachedItems;
          const subList = el("div", { class: "rp-rail-sublist", role: "group", "aria-label": `${g.name} 筛选` });
          if (extSeriesMap && extSeriesMap.size > 1) {
            [{ key: "", label: "全部系列", count: items.length }, ...extSeriesMap.values()].forEach((s) => {
              subList.appendChild(el("button", {
                type: "button",
                class: "rp-rail-sub" + (extSeries === s.key ? " is-active" : ""),
                dataset: { subKey: s.key },
                onClick: () => {
                  extSeries = s.key;
                  activeCategory = "ALL";
                  extPageLimit = 48;
                  subList.querySelectorAll(".rp-rail-sub[data-sub-key]").forEach((b) => {
                    b.classList.toggle("is-active", b.dataset.subKey === s.key);
                  });
                  renderToolbar();
                  renderExtGrid();
                },
              }, el("span", null, s.label), el("span", { class: "rp-rail-count" }, String(s.count))));
            });
            extGroup.appendChild(subList);
          } else if (extCatMap) {
            [{ key: "ALL", label: "全部", count: items.length }, ...extCatMap.values()].forEach((c) => {
              subList.appendChild(el("button", {
                type: "button",
                class: "rp-rail-sub" + (activeCategory === c.key ? " is-active" : ""),
                dataset: { subKey: c.key },
                onClick: () => {
                  activeCategory = c.key;
                  extPageLimit = 48;
                  subList.querySelectorAll(".rp-rail-sub[data-sub-key]").forEach((b) => {
                    b.classList.toggle("is-active", b.dataset.subKey === c.key);
                  });
                  renderExtGrid();
                },
              }, el("span", null, c.label), el("span", { class: "rp-rail-count" }, String(c.count))));
            });
            extGroup.appendChild(subList);
          }
        }
      });
      leftRail.appendChild(extGroup);
    }
    leftRail.scrollTop = prevScroll;
    requestAnimationFrame(() => { leftRail.scrollTop = prevScroll; });
  }

  // ---------- Center Top Toolbar (Single Clean Row!) ----------

  function renderToolbar() {
    clear(toolbarEl);
    clear(toolbarExtras);
    const isUpload = activeTab === "upload";
    toolbarEl.classList.toggle("hidden", isUpload);
    statusStrip.classList.toggle("hidden", isUpload);
    if (isUpload) return;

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

      // Sub-category compact select when series exist in sidebar (e.g. poses 21 sub-categories) or > 12 categories
      const basePool = extSeries ? items.filter((it) => (it.meta?.series || "") === extSeries) : items;
      const hasSeriesInRail = new Set(items.map((it) => it.meta?.series).filter(Boolean)).size > 1;
      const cMap = new Map();
      basePool.forEach((it) => {
        const ck = it.category || "other";
        if (!cMap.has(ck)) cMap.set(ck, { key: ck, label: it.categoryName || ck, count: 0 });
        cMap.get(ck).count++;
      });
      if (activeCategory !== "ALL" && !cMap.has(activeCategory)) activeCategory = "ALL";
      if ((hasSeriesInRail && cMap.size > 1) || cMap.size > 12) {
        const sel = el("select", {
          class: "select rp-subcat-select",
          "aria-label": "按细分分类筛选",
          onChange: () => {
            activeCategory = sel.value;
            extPageLimit = 48;
            renderExtGrid();
          },
        },
          el("option", { value: "ALL", selected: activeCategory === "ALL" }, `全部分类 (${basePool.length})`),
          ...Array.from(cMap.values()).map((c) =>
            el("option", { value: c.key, selected: activeCategory === c.key }, `${c.label} (${c.count})`)
          )
        );
        toolbarExtras.appendChild(sel);
      }
    }

    toolbarEl.append(searchInput, toolbarExtras, quickUploadBtn, quickPasteBtn);
  }

  async function deleteReference(it, button) {
    if (deleting.has(it.id) || !await confirmGalleryDelete({ asset: it, selected: selectedRefs.includes(it.image) })) return;
    deleting.add(it.id);
    button.disabled = confirmBtn.disabled = true;
    try {
      await api("DELETE", `/api/mine/assets/${encodeURIComponent(it.id)}`);
    } catch (err) {
      button.disabled = false;
      toast(err?.message || "删除失败");
      return;
    } finally {
      deleting.delete(it.id);
      confirmBtn.disabled = batch.managing || deleting.size > 0 || (requireSelection && !selectedRefs.length);
    }
    removeReferences([it]);
    if (dlg.open) {
      renderAll();
      toast("已从自建图库删除");
    }
  }

  function removeReferences(removed) {
    const ids = new Set(removed.map(a => a.id));
    const paths = new Set(removed.map(a => a.image));
    mineItems = mineItems.filter(a => !ids.has(a.id));
    selectedRefs = selectedRefs.filter(path => !paths.has(path));
    if (removed.includes(inspected?.item)) inspected = null;
    for (const it of removed) {
      if (itemByPath.get(it.image) === it) itemByPath.delete(it.image);
    }
    indexItems();
  }

  // ---------- Center Grid (自建图库 / 官方图库) ----------

  function renderGrid() {
    clear(grid);
    grid.classList.remove("is-ext-grid");
    if (loading) {
      statusStrip.textContent = "正在加载图库…";
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "正在加载自建图库…"));
      return;
    }
    const pool = currentPool();
    const q = searchQuery.trim().toLowerCase();
    const visible = pool.filter((it) => {
      if (activeTab === "mine") {
        const k = it.kind || "other";
        if (activeCategory !== "ALL" && k !== activeCategory) return false;
      }
      if (!q) return true;
      const hay = `${it.id || ""} ${it.name || ""} ${it.nameEn || ""} ${it.subLabel || ""} ${it.folder || ""} ${it.prompt || ""} ${assetCategoryLabel(it.kind, categories)} ${(it.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(q);
    });

    statusStrip.textContent = quickConfirmOnDblClick
      ? `共 ${visible.length} 项 · 单击选中、双击直接插入，也可点右上「📁 本地图片」或按 Ctrl/⌘ + V 粘贴`
      : `共 ${visible.length} 项 · 单击图片直接选用/取消，也可拖入文件或按 Ctrl/⌘ + V 粘贴`;

    if (activeTab === "mine" && batch.render(statusStrip, visible)) return;
    if (!pool.length && activeTab === "mine") {
      grid.appendChild(el("div", { class: "ref-picker-empty" },
        el("strong", null, "自建图库还没有参考图"),
        el("p", { class: "muted" }, "可在左侧切换「我的作品 / 灵感库」或「姿态 / 衣装 / 人像图鉴」选图，或点下方上传/粘贴本地图片。"),
        el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-primary btn-sm",
            onClick: () => switchTab("upload"),
          }, "＋ 本地上传 / 粘贴图片"),
          workItems.length > 0
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => switchTab("works"),
              }, `🎨 从我的作品选 (${workItems.length})`)
            : null,
          inspItems.length > 0
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => switchTab("inspirations"),
              }, `💡 从灵感库选 (${inspItems.length})`)
            : null
        )
      ));
      return;
    }

    if (!pool.length && (activeTab === "works" || activeTab === "inspirations")) {
      grid.appendChild(el("div", { class: "ref-picker-empty" },
        el("strong", null, activeTab === "works" ? "还没有本地作品图片" : "灵感库里还没有带图条目"),
        el("p", { class: "muted" }, "可以切换到「本地上传 / 粘贴」直接拖入或 Ctrl/⌘ + V 粘贴图片。"),
        el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => switchTab("upload") }, "＋ 本地上传 / 粘贴图片")
      ));
      return;
    }

    if (!visible.length) {
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "当前筛选条件下没有匹配的参考图"));
      return;
    }

    visible.forEach((it, idx) => {
      const isSel = Boolean(it.image && selectedRefs.includes(it.image));
      const isBusy = materializingKey === `insp:${it.id}`;
      const thumbSrc = it.image ? localImg(it.thumb || it.image) : (it.remoteUrl ? remoteThumb(it.remoteUrl) : "");
      const isFullFrame = activeTab === "works" || activeTab === "inspirations";
      const wrap = el("div", { class: "rp-thumb-wrap" + (isFullFrame ? " is-contain-thumb" : ""), dataset: { fallback: it.id || "图" } });
      const img = el("img", {
        src: thumbSrc,
        alt: it.name || it.id || "参考图",
        decoding: "async",
        loading: idx < 18 ? "eager" : "lazy",
      });
      img.addEventListener("load", () => { img.classList.add("is-loaded"); wrap.classList.remove("is-error"); });
      img.addEventListener("error", () => { img.classList.add("is-error"); wrap.classList.add("is-error"); });
      if (img.complete && img.naturalWidth > 0) img.classList.add("is-loaded", "is-instant");

      const checkBadge = el("span", { class: "rp-check-badge", "aria-hidden": "true" }, isBusy ? "下载中…" : (isSel ? "✓ 已选" : ""));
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
      if (activeTab === "mine" && it.id && it.source !== "skill" && it.source !== "official") {
        wrap.classList.add("can-delete");
        const remove = el("button", {
          type: "button",
          class: "rp-card-quick-btn rp-delete",
          title: "从自建图库删除",
          "aria-label": `从自建图库删除 ${it.name || it.id}`,
          onClick: (e) => {
            e.stopPropagation();
            void deleteReference(it, remove);
          },
          onDblclick: (e) => e.stopPropagation(),
        });
        remove.innerHTML = '<svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7"/></svg>';
        wrap.append(remove);
      }

      const metaSub = activeTab === "works"
        ? (it.subLabel || "作品")
        : (activeTab === "inspirations" ? (it.folder || "灵感") : `${it.id || ""} · ${assetCategoryLabel(it.kind, categories)}`);

      const card = el("div", {
        role: "button",
        tabindex: "0",
        class: "rp-card" + (isSel ? " is-selected" : "") + (newlyAddedPath && it.image === newlyAddedPath ? " is-just-added" : ""),
        "aria-pressed": String(isSel),
        dataset: { refPath: it.image || "", assetId: it.id || "" },
        onClick: () => { void selectGridItem(it); },
        onDblclick: async (e) => {
          if (!quickConfirmOnDblClick) return;
          e.preventDefault();
          if (!it.image && it.remoteUrl) {
            await selectGridItem(it);
          }
          if (it.image) {
            if (limit === 1) {
              selectedRefs = [it.image];
            } else if (!selectedRefs.includes(it.image)) {
              if (selectedRefs.length < limit) selectedRefs.push(it.image);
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

  // ---------- Center Grid (Extension Visual Libraries: 姿态 / 衣装 / 人像) ----------

  function renderExtGrid() {
    const gal = activeExtGallery();
    if (!gal) return;
    clear(grid);
    grid.classList.add("is-ext-grid");

    if (!gal.installed) {
      const installing = extInstallingSet.has(gal.id);
      statusStrip.textContent = `${gal.name} · 🔒 仅存本机，不同步至网站`;
      grid.appendChild(el("div", { class: "ref-picker-empty" },
        el("div", { style: { fontSize: "28px" } }, galleryIcon(gal)),
        el("strong", null, installing ? `正在安装「${gal.name}」索引…` : `「${gal.name}」尚未安装到本地`),
        el("p", { class: "muted" }, gal.description || "由客户端直接从 Gitee 国内镜像安装轻量索引（约 1 秒完成），图片按需缓存在本机，绝不上传或同步到网站。"),
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          disabled: installing,
          onClick: () => installPackInline(gal),
        }, installing ? "正在从 Gitee 安装…" : `⚡ 一键安装「${gal.name}」`)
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
      if (activeCategory !== "ALL" && (it.category || "other") !== activeCategory) return false;
      if (!q) return true;
      const hay = `${it.id || ""} ${it.name || ""} ${it.nameEn || ""} ${it.categoryName || ""} ${it.traits || ""} ${(it.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(q);
    });

    statusStrip.textContent = gal.multiVariant
      ? `共 ${visible.length} 组姿态 · 点击卡片在右侧对比 5 视角，或直接点卡片右下「＋ 选视角」快速添加 · 🔒 仅本机`
      : `共 ${visible.length} 项 · 单击卡片直接选用/取消 · 🔒 仅本机参考，不同步至网站`;

    if (!visible.length) {
      grid.appendChild(el("p", { class: "muted rp-grid-msg" }, "当前筛选条件下没有匹配条目"));
      return;
    }

    // Auto-focus first visible pose in Right Inspector if nothing in this gallery is inspected yet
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

      // Hover quick action button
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
            // Highlight active card without resetting grid scroll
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
          el("strong", null, isBusy ? "正在缓存…" : (it.name || it.id))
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

  // ---------- Right Inspector (5-Angle Pose Picker / Large Preview) ----------

  function renderInspector() {
    clear(inspectorHost);
    if (!inspected || !inspected.item) {
      inspectorHost.classList.add("hidden");
      return;
    }
    inspectorHost.classList.remove("hidden");

    // Case A: Extension gallery item (5-angle pose OR costume/face preview)
    if (inspected.mode === "ext") {
      const { gal, item } = inspected;
      const vars = Array.isArray(item.variants) ? item.variants : [];
      const isPose = vars.length > 1;
      let activeVar = isPose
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
        activeVar
          ? el("span", { class: "rp-stage-angle-tag" }, activeVar.label)
          : null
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

      inspectorHost.append(
        el("div", { class: "rp-inspect-head" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { class: "rp-inspect-title", title: item.name || item.id }, item.name || item.id),
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              `${item.meta?.no || item.id} · ${item.categoryName || gal.name}`
            )
          ),
          !isPose
            ? el("button", {
                type: "button",
                class: "icon-btn rp-inspect-close",
                title: "收起预览",
                "aria-label": "收起预览",
                onClick: () => { inspected = null; renderInspector(); },
              }, "✕")
            : el("span", { class: "badge", style: { fontSize: "10.5px", flexShrink: 0 } }, "🔒 仅本机")
        ),
        stageBox,
        strip,
        ctaBtn
      );
      return;
    }

    // Case B: Personal / works / inspiration / official asset preview
    const item = inspected.item;
    const isSel = Boolean(item.image && selectedRefs.includes(item.image));
    const stageSrc = item.image ? localImg(item.image) : (item.remoteUrl ? remoteThumb(item.remoteUrl) : "");
    const subMeta = item.source === "work"
      ? (item.subLabel || "我的作品")
      : (item.source === "inspiration" ? (item.folder || "灵感库") : assetCategoryLabel(item.kind, categories));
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
        el("img", { src: stageSrc, alt: item.name || "参考图" })
      ),
      el("button", {
        type: "button",
        class: "btn btn-sm rp-inspect-cta" + (isSel ? "" : " btn-primary"),
        onClick: () => { void selectGridItem(item); },
      }, isSel ? "✓ 已选用（点击取消）" : "＋ 选用为参考图")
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
          "暂未选择参考图。点选左侧图片、直接拖入本地图片，或按 Ctrl/⌘ + V 粘贴。"
        )
      );
      return;
    }

    const list = el("div", { class: "rp-selected-list" });
    selectedRefs.forEach((rp, idx) => {
      const meta = itemByPath.get(rp);
      const label = meta?.name || `参考图 ${idx + 1}`;
      const sub = meta?.sourceLabel || (meta?.kind ? assetCategoryLabel(meta.kind, categories) : "本次临时参考图");
      list.appendChild(el("div", { class: "rp-selected-row" },
        el("img", { class: "rp-selected-thumb", src: localImg(rp), alt: label }),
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
    confirmBtn.disabled = batch.managing || deleting.size > 0 || (requireSelection && !selectedRefs.length);
    clearBtn.disabled = selectedRefs.length === 0;
    renderSelectedDock();
    renderInspector();
    if (activeExtGallery()) {
      renderExtGrid();
    } else if (activeTab !== "upload") {
      grid.querySelectorAll(".rp-card").forEach((card) => {
        const p = card.dataset.refPath || "";
        const isSel = selectedRefs.includes(p);
        card.classList.toggle("is-selected", isSel);
        card.setAttribute("aria-pressed", String(isSel));
        const badge = card.querySelector(".rp-check-badge");
        if (badge) badge.textContent = isSel ? "✓ 已选" : "";
      });
    }
  }

  // ---------- Local Upload / Clipboard Panel ----------

  let uploadMetaRow = null;
  let uploadCatFieldset = null;
  let uploadDestBar = null;
  let uploadDropBtn = null;
  let uploadStatusText = null;
  let showUploadNewCatForm = false;

  function syncUploadMetaVisibility() {
    const saving = willSaveToLibrary();
    const catLbl = saving ? assetCategoryLabel(uploadCategory, categories) : "";
    if (uploadMetaRow) uploadMetaRow.classList.toggle("hidden", !saving);
    if (uploadDestBar) {
      uploadDestBar.classList.toggle("is-saving", saving);
      clear(uploadDestBar);
      if (saving) {
        uploadDestBar.append(
          el("div", { class: "rp-upload-dest-copy" },
            el("span", { "aria-hidden": "true" }, "📁"),
            el("strong", null, `将同时存入自建图库 ·「${catLbl}」`),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "后续创作可随时复用")
          ),
          el("button", {
            type: "button",
            class: "rp-upload-dest-clear",
            onClick: () => {
              uploadCategory = "";
              renderUploadPanel();
            },
          }, "取消入库")
        );
      } else {
        uploadDestBar.append(
          el("div", { class: "rp-upload-dest-copy" },
            el("span", { "aria-hidden": "true" }, "🍃"),
            el("strong", null, "仅本次使用 · 不会存入自建图库"),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, "临时导入，用完不占图库")
          )
        );
      }
    }
    if (!isUploading && uploadStatusText) {
      uploadStatusText.textContent = saving
        ? `上传或粘贴后将存入自建图库「${catLbl}」并勾选为本次参考图`
        : "直接上传或粘贴即可；如需同时收藏到自建图库，请先在上方点选一个类目";
    }
    syncDropOverlayCopy();
  }

  function setUploadingState(busy, message = "") {
    isUploading = busy;
    quickUploadBtn.disabled = busy;
    quickPasteBtn.disabled = busy;
    if (uploadDropBtn) {
      uploadDropBtn.disabled = busy;
      uploadDropBtn.textContent = busy ? "正在处理图片…" : "＋ 选择本地图片";
    }
    if (uploadStatusText) {
      const saving = willSaveToLibrary();
      const catLbl = saving ? assetCategoryLabel(uploadCategory, categories) : "";
      uploadStatusText.textContent = message || (saving
        ? `上传或粘贴后将存入自建图库「${catLbl}」并勾选为本次参考图`
        : "直接上传或粘贴即可；如需同时收藏到自建图库，请先在上方点选一个类目");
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

    const targetKind = String(uploadCategory || "").trim();
    const shouldSave = activeTab === "upload" && Boolean(targetKind);
    const targetKindLabel = shouldSave ? assetCategoryLabel(targetKind, categories) : "";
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
          const asset = await saveReferenceToAssetLibrary(f, { kind: targetKind, name });
          mineItems = [asset, ...mineItems.filter((x) => x.id !== asset.id && x.image !== asset.image)];
          indexItems();
          savedToLibCount++;
          newlyAddedPath = asset.image;
          if (limit === 1) {
            selectedRefs = [asset.image];
            addedToSelection = 1;
          } else if (!selectedRefs.includes(asset.image)) {
            if (selectedRefs.length < limit) {
              selectedRefs.push(asset.image);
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
          itemByPath.set(path, { name: fileDisplayName(f, customName, i, imgFiles.length), image: path, sourceLabel: `${sourceLabel}临时参考图` });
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
        activeTab = "mine";
        activeCategory = targetKind;
        uploadCategory = "";
        showUploadNewCatForm = false;
        renderAll();
      } else {
        syncSelectionUI();
      }

      if (savedToLibCount > 0) {
        toast(skippedByLimit > 0
          ? `已存入自建图库「${targetKindLabel}」${savedToLibCount} 张（已达 ${limit} 张上限，部分未自动勾选）`
          : `已${sourceLabel} ${savedToLibCount} 张图片并存入自建图库 ·「${targetKindLabel}」`);
      } else if (addedToSelection > 0) {
        toast(skippedByLimit > 0
          ? `已添加 ${addedToSelection} 张临时参考图（最多 ${limit} 张，超出已忽略）`
          : `已${sourceLabel} ${addedToSelection} 张临时参考图（未存入自建图库）`);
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

  quickPasteBtn.addEventListener("click", async () => {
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
  });

  function renderUploadPanel() {
    clear(uploadHost);
    if (uploadCategory && !categories.some((c) => c.key === uploadCategory)) {
      uploadCategory = "";
    }
    const catPillsWrap = el("div", { class: "ref-picker-cat-pills", role: "group", "aria-label": "可选收藏类目（点选即同时存入自建图库）" });
    categories.forEach((c) => {
      const active = uploadCategory === c.key;
      const btn = el("button", {
        type: "button",
        class: "btn btn-sm ref-picker-cat-pill" + (active ? " btn-primary is-selected" : ""),
        dataset: { catKey: c.key },
        "aria-pressed": String(active),
        onClick: () => {
          if (isUploading) return;
          uploadCategory = uploadCategory === c.key ? "" : c.key;
          catPillsWrap.querySelectorAll(".ref-picker-cat-pill[data-cat-key]").forEach((p) => {
            const isSel = p.dataset.catKey === uploadCategory;
            p.classList.toggle("btn-primary", isSel);
            p.classList.toggle("is-selected", isSel);
            p.setAttribute("aria-pressed", String(isSel));
            const lblSpan = p.querySelector(".rp-cat-pill-lbl");
            if (lblSpan) lblSpan.textContent = isSel ? `✓ ${p.dataset.catLabel}` : p.dataset.catLabel;
          });
          syncUploadMetaVisibility();
        },
      }, el("span", { class: "rp-cat-pill-lbl" }, active ? `✓ ${c.label}` : c.label));
      btn.dataset.catLabel = c.label;
      catPillsWrap.appendChild(btn);
    });
    catPillsWrap.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm ref-picker-add-cat-btn",
      onClick: () => { showUploadNewCatForm = !showUploadNewCatForm; renderUploadPanel(); },
    }, "＋ 新建分类"));

    uploadDestBar = el("div", { class: "rp-upload-dest-bar", role: "status", "aria-live": "polite" });

    uploadMetaRow = el("div", { class: "ref-picker-upload-meta" },
      el("label", { class: "ref-picker-field-label" }, "图参名称"),
      uploadNameInput
    );

    uploadCatFieldset = el("div", { class: "rp-upload-archive-box" },
      el("div", { class: "rp-upload-archive-head" },
        el("span", { class: "rp-upload-archive-title" }, "收藏到自建图库（可选）"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "点选一个类目即同时入库，再点可取消")
      ),
      catPillsWrap,
      showUploadNewCatForm
        ? createInlineCategoryForm({
            onCreated: (created) => {
              showUploadNewCatForm = false;
              if (created?.key) uploadCategory = created.key;
              renderUploadPanel();
            },
            onCancel: () => { showUploadNewCatForm = false; renderUploadPanel(); },
          })
        : null,
      uploadMetaRow
    );

    uploadDropBtn = el("button", {
      type: "button",
      class: "btn btn-primary btn-sm",
      onClick: () => localFileInput.click(),
    }, "＋ 选择本地图片");

    const pasteNowBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => quickPasteBtn.click(),
    }, "📋 读取剪贴板图片");

    uploadStatusText = el("p", { class: "muted", style: { margin: 0, fontSize: "12px" } }, "");

    const dropzone = el("div", { class: "ref-picker-dropzone" },
      el("div", { class: "ref-picker-dropzone-title" }, "选择本地图片、拖拽至此，或直接按 Ctrl/⌘ + V 粘贴图片"),
      el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
        uploadDropBtn,
        pasteNowBtn
      ),
      uploadStatusText
    );

    uploadHost.appendChild(el("div", { class: "ref-picker-upload-card" },
      uploadDestBar,
      uploadCatFieldset,
      dropzone
    ));
    syncUploadMetaVisibility();
    setUploadingState(isUploading);
  }

  function renderCenter() {
    const isUpload = activeTab === "upload";
    const extGal = activeExtGallery();
    renderToolbar();
    grid.classList.toggle("hidden", isUpload);
    uploadHost.classList.toggle("hidden", !isUpload);

    if (isUpload) {
      renderUploadPanel();
    } else if (extGal) {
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
    confirmBtn.disabled = batch.managing || deleting.size > 0 || (requireSelection && !selectedRefs.length);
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
    if (!e.dataTransfer?.types?.includes("Files")) return;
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
      if (activeExtGallery()) renderExtGrid();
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

  const unsubEvents = onEvent((ev) => {
    if (ev?.kind === "galleries" && dlg?.open) {
      refreshGalleryMetadata(true);
    }
  });

  const openModalFn = stacked ? showStackedModal : showModal;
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
  if (stacked && dlg?._closeSelf) {
    closeThisModal = dlg._closeSelf;
  }
  document.addEventListener("paste", onDialogPaste);
  document.addEventListener("keydown", onDialogKeydown);

  async function refreshGalleryMetadata(reloadActiveExt = false) {
    const [galRes, packsRes] = await Promise.all([
      api("GET", "/api/galleries").catch(() => ({ galleries: [] })),
      api("GET", "/api/galleries/packs").catch(() => ({ packs: [] })),
    ]);
    extGalleries = mergeExtGalleries(galRes?.galleries || [], packsRes?.packs || []);
    if (reloadActiveExt) {
      const curGal = activeExtGallery();
      if (curGal && curGal.installed) ensureExtItemsLoaded(curGal, true);
    }
    renderRail();
    renderCenter();
  }

  renderAll();

  // Initial hydration: seed synchronously from SWR cache (when warm) so the modal
  // opens instantly without flashing "正在加载图库…", then silently refresh (#635).
  const withTimeout = (promise, ms, fallback) =>
    Promise.race([
      promise,
      new Promise((resolve) => setTimeout(() => resolve(fallback), ms)),
    ]);

  let mineIds = new Set();
  let mineImgs = new Set();
  let rawPackItems = [];
  let rawGalList = [];
  let rawPackList = [];

  function rebuildOfficialItems() {
    const oMap = new Map();
    for (const a of rawPackItems) {
      if (!a?.image) continue;
      if ((a.id && mineIds.has(a.id)) || mineImgs.has(a.image)) continue;
      const key = a.id || a.image;
      if (!oMap.has(key)) oMap.set(key, a);
    }
    officialItems = Array.from(oMap.values());
  }

  function applyPrimaryHydration(cats, mineRes, packRes) {
    if (Array.isArray(cats) && cats.length) categories = cats;
    const mMap = new Map();
    for (const a of (Array.isArray(mineRes?.items) ? mineRes.items : [])) {
      if (!a?.image) continue;
      const key = a.id || a.image;
      if (!mMap.has(key)) mMap.set(key, a);
    }
    mineItems = Array.from(mMap.values());
    mineIds = new Set(mineItems.map((x) => x.id).filter(Boolean));
    mineImgs = new Set(mineItems.map((x) => x.image).filter(Boolean));
    rawPackItems = Array.isArray(packRes?.items) ? packRes.items : [];
    rebuildOfficialItems();
  }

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
          name: doneImgs.length > 1 ? `${titleStr} #${idx + 1}` : titleStr,
          image: im.path,
          thumb: im.thumb || im.path,
          kind: "work",
          subLabel: run.modelLabel || run.mode || "作品",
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
      inspItems.push({
        id: it.id || dedupKey,
        name: it.title || it.name || "灵感参考",
        image: lp,
        remoteUrl: ru,
        kind: "inspiration",
        folder: it.folder || it.category || "灵感库",
        tags: Array.isArray(it.tags) ? it.tags : [],
        prompt: String(it.prompt || it.promptZh || it.rawText || "").trim(),
        promptZh: String(it.promptZh || it.prompt || it.rawText || "").trim(),
        source: "inspiration",
      });
    }
  }

  const cachedCatsRes = getCachedApi("/api/mine/asset-categories");
  const cachedMineRes = getCachedApi("/api/mine/assets");
  const cachedPackRes = getCachedApi("/api/resources/assets");
  if (cachedMineRes || cachedPackRes) {
    applyPrimaryHydration(
      Array.isArray(cachedCatsRes?.items) && cachedCatsRes.items.length ? cachedCatsRes.items : null,
      cachedMineRes || { items: [] },
      cachedPackRes || { items: [] }
    );
    loading = false;
  }
  const cachedWorksRes = getCachedApi("/api/works?hasImages=1&limit=80") || getCachedApi("/api/works?q=&mode=&starred=&published=&hasImages=1&limit=60");
  if (cachedWorksRes) applyWorksHydration(cachedWorksRes);
  const cachedInspRes = getCachedApi("/api/inspirations?limit=150") || getCachedApi("/api/inspirations");
  if (cachedInspRes) applyInspirationsHydration(cachedInspRes);
  const cachedGalRes = getCachedApi("/api/galleries");
  if (cachedGalRes) rawGalList = Array.isArray(cachedGalRes.galleries) ? cachedGalRes.galleries : [];
  const cachedPacksRes = getCachedApi("/api/galleries/packs");
  if (cachedPacksRes) rawPackList = Array.isArray(cachedPacksRes.packs) ? cachedPacksRes.packs : [];
  if (cachedGalRes || cachedPacksRes) extGalleries = mergeExtGalleries(rawGalList, rawPackList);
  if (!loading) {
    indexItems();
    renderAll();
  }

  Promise.allSettled([
    withTimeout(fetchAssetCategories(), 6000, BUILTIN_ASSET_CATEGORIES.map((c) => ({ ...c }))),
    withTimeout(api("GET", "/api/mine/assets").catch(() => ({ items: [] })), 8000, { items: [] }),
    withTimeout(api("GET", "/api/resources/assets").catch(() => ({ items: [] })), 8000, { items: [] }),
  ])
    .then(([catsRes, mineSettled, packSettled]) => {
      const cats = catsRes.status === "fulfilled" ? catsRes.value : null;
      const mineRes = mineSettled.status === "fulfilled" ? mineSettled.value : { items: [] };
      const packRes = packSettled.status === "fulfilled" ? packSettled.value : { items: [] };
      applyPrimaryHydration(cats, mineRes, packRes);
    })
    .catch(() => {})
    .finally(() => {
      loading = false;
      indexItems();
      if (dlg.open) renderAll();
    });

  // Hydrate characters/looks/props/scenes from all AssetKits into the picker (#651).
  withTimeout(api("GET", "/api/asset-kits").catch(() => ({ items: [] })), 6000, { items: [] })
    .then(async (kitsRes) => {
      const kitList = Array.isArray(kitsRes?.items) ? kitsRes.items : [];
      const details = await Promise.all(
        kitList.map((k) => api("GET", `/api/asset-kits/${encodeURIComponent(k.id)}`).catch(() => null))
      );
      const extra = [];
      for (const d of details) {
        const kit = d?.kit;
        if (!kit) continue;
        for (const ch of (kit.characters || [])) {
          const looks = Array.isArray(ch.looks) && ch.looks.length ? ch.looks : [{ id: "look_1", label: "默认常态", refSpecs: ch.refSpecs }];
          for (const lk of looks) {
            const img = lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath || "";
            if (!img) continue;
            extra.push({
              id: `${kit.id}:${ch.id}:${lk.id}`,
              kind: "character",
              name: looks.length > 1 ? `${ch.name} · ${lk.label}` : ch.name,
              image: img,
              tags: [kit.name, ch.roleTag, lk.styleId].filter(Boolean),
              source: "local",
            });
          }
        }
        for (const pr of (kit.props || [])) {
          const img = pr.refSpecs?.[0]?.path || pr.refSpecs?.[0]?.localPath || "";
          if (img) extra.push({ id: `${kit.id}:${pr.id}`, kind: "prop", name: pr.name, image: img, tags: [kit.name].filter(Boolean), source: "local" });
        }
        for (const sc of (kit.scenes || [])) {
          const img = sc.refSpecs?.[0]?.path || sc.refSpecs?.[0]?.localPath || "";
          if (img) extra.push({ id: `${kit.id}:${sc.id}`, kind: "scene", name: sc.name, image: img, tags: [kit.name].filter(Boolean), source: "local" });
        }
      }
      if (extra.length) {
        const seen = new Set(mineItems.map((x) => `${x.id}|${x.image}`));
        for (const it of extra) {
          const k = `${it.id}|${it.image}`;
          if (!seen.has(k)) {
            mineItems.push(it);
            seen.add(k);
          }
        }
        mineIds = new Set(mineItems.map((x) => x.id).filter(Boolean));
        mineImgs = new Set(mineItems.map((x) => x.image).filter(Boolean));
        rebuildOfficialItems();
        indexItems();
        if (dlg.open) renderAll();
      }
    });

  // Secondary feeds hydrate progressively without blocking 自建图库.
  withTimeout(api("GET", "/api/works?hasImages=1&limit=80").catch(() => ({ items: [] })), 8000, { items: [] })
    .then((worksRes) => {
      applyWorksHydration(worksRes);
      indexItems();
      if (dlg.open) renderAll();
    });

  withTimeout(api("GET", "/api/inspirations?limit=150").catch(() => ({ items: [] })), 8000, { items: [] })
    .then((inspRes) => {
      applyInspirationsHydration(inspRes);
      indexItems();
      if (dlg.open) renderAll();
    });

  withTimeout(api("GET", "/api/galleries").catch(() => ({ galleries: [] })), 8000, { galleries: [] })
    .then((galRes) => {
      rawGalList = Array.isArray(galRes?.galleries) ? galRes.galleries : [];
      extGalleries = mergeExtGalleries(rawGalList, rawPackList);
      indexItems();
      if (dlg.open) renderAll();
    });

  withTimeout(api("GET", "/api/galleries/packs").catch(() => ({ packs: [] })), 6000, { packs: [] })
    .then((packsRes) => {
      rawPackList = Array.isArray(packsRes?.packs) ? packsRes.packs : [];
      extGalleries = mergeExtGalleries(rawGalList, rawPackList);
      indexItems();
      if (dlg.open) renderAll();
    });
}
