// Unified image save helpers & Handraw Chinese image context menu (#873).
// Replaces non-functional macOS WKWebView native "Download Image" menu across
// Create, Works, Canvas, Lightbox, and all local /files/local rendered images.
// Strictly macOS 12 WebKit 15 compatible.
import { api, copyMediaToWeChat, el, inkFeedback, toast } from "./api.js";

async function revealImageLocation({ runId = "", path = "" } = {}) {
  try {
    if (runId) {
      await api("POST", `/api/works/${encodeURIComponent(runId)}/reveal`, { path: path || "" });
    } else if (path) {
      await api("POST", "/api/works/reveal-dir", { path });
    }
  } catch (err) {
    toast(err?.message || "打开目录失败");
  }
}

const MENU_ICONS = {
  save: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.2v7.6"/><path d="M4.8 6.8 8 10l3.2-3.2"/><path d="M2.6 11.4v1.4a1 1 0 0 0 1 1h8.8a1 1 0 0 0 1-1v-1.4"/></svg>`,
  folderDl: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.2 4.6a1.4 1.4 0 0 1 1.4-1.4h2.7l1.3 1.4h4.8a1.4 1.4 0 0 1 1.4 1.4v5.6a1.4 1.4 0 0 1-1.4 1.4H3.6a1.4 1.4 0 0 1-1.4-1.4V4.6Z"/><path d="M8 6.6v3.8M6.3 8.9 8 10.6l1.7-1.7"/></svg>`,
  copy: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M3.8 10.5H3.5a1.5 1.5 0 0 1-1.5-1.5V3.5A1.5 1.5 0 0 1 3.5 2H9a1.5 1.5 0 0 1 1.5 1.5v.3"/></svg>`,
  reveal: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.2 4.6a1.4 1.4 0 0 1 1.4-1.4h2.7l1.3 1.4h4.8a1.4 1.4 0 0 1 1.4 1.4v5.6a1.4 1.4 0 0 1-1.4 1.4H3.6a1.4 1.4 0 0 1-1.4-1.4V4.6Z"/></svg>`,
  ref: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M12.8 6.4A5 5 0 0 0 4 4.6L2.4 6.2"/><path d="M2.4 3.4v2.8h2.8"/><path d="M3.2 9.6A5 5 0 0 0 12 11.4l1.6-1.6"/><path d="M13.6 12.6V9.8h-2.8"/></svg>`,
  zoom: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="7.2" cy="7.2" r="4.6"/><path d="m10.7 10.7 3 3"/></svg>`,
};

function menuIco(name) {
  const s = el("span", { class: "hd-ctx-ico", "aria-hidden": "true" });
  s.innerHTML = MENU_ICONS[name] || "";
  return s;
}

export async function saveImageFile({ imageId = "", path = "", title = "", mode = "save_as" } = {}) {
  if (!imageId && !path) {
    toast("暂无可保存的本地图片");
    return null;
  }
  try {
    const res = await api("POST", "/api/images/save", {
      imageId: String(imageId || ""),
      path: String(path || ""),
      title: String(title || ""),
      mode: mode === "downloads" ? "downloads" : "save_as",
    });
    if (res?.canceled) return res;
    if (res?.saved) {
      if (mode === "downloads") {
        toast(`已保存到「下载」：${res.fileName || "图片"}`);
      } else {
        inkFeedback("已保存图片", { icon: "check" });
      }
    }
    return res;
  } catch (err) {
    toast(err?.message || "保存图片失败");
    return null;
  }
}

function triggerHiddenDownload(downloadUrl, fileName = "") {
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

export async function saveImagesBatch(items = [], opts = {}) {
  const {
    mode = "pick_dir",
    runIds = [],
    subfolder = "",
    groupByWork = false,
    reveal = true,
    onExported = null,
  } = opts || {};

  const cleanItems = (Array.isArray(items) ? items : [])
    .filter((it) => it && (it.imageId || it.path))
    .map((it) => ({
      imageId: String(it.imageId || ""),
      path: String(it.path || ""),
      title: String(it.title || ""),
      ...(it.group ? { group: String(it.group) } : {}),
    }));
  const cleanRunIds = (Array.isArray(runIds) ? runIds : [])
    .map((id) => String(id || "").trim())
    .filter(Boolean);

  if (!cleanItems.length && !cleanRunIds.length) {
    toast("暂无可导出的成品图片");
    return null;
  }

  let effectiveMode = (mode === "downloads" || mode === "zip") ? mode : "pick_dir";
  const postBatch = (targetMode) => api("POST", "/api/images/save-batch", {
    items: cleanItems,
    runIds: cleanRunIds,
    mode: targetMode,
    subfolder: String(subfolder || "").trim(),
    groupByWork: Boolean(groupByWork),
    reveal: Boolean(reveal),
  });

  let res = null;
  try {
    res = await postBatch(effectiveMode);
  } catch (err) {
    const errCode = err?.data?.code || err?.code || "";
    if (effectiveMode === "pick_dir" && errCode === "pick_dir_unsupported") {
      effectiveMode = "zip";
      toast("浏览器模式已自动切换为打包 ZIP 下载");
      try {
        res = await postBatch("zip");
      } catch (zipErr) {
        toast(zipErr?.message || "打包导出 ZIP 失败");
        return null;
      }
    } else {
      toast(err?.message || "批量导出图片失败");
      return null;
    }
  }

  if (res?.canceled) return res;

  if (effectiveMode === "zip" && res?.downloadUrl && !res?.revealed) {
    triggerHiddenDownload(res.downloadUrl, res.fileName || "handraw_export.zip");
  }

  const exportedCount = Number(res?.saved || res?.count || 0);
  const skippedCount = Number(res?.skipped || 0);
  if (exportedCount > 0) {
    const skippedSuffix = skippedCount > 0 ? `（跳过 ${skippedCount} 张缺失）` : "";
    const msg = effectiveMode === "zip"
      ? `✓ 已打包导出 ${exportedCount} 张图片 ZIP${res?.fileName ? `：${res.fileName}` : ""}${skippedSuffix}`
      : `✓ 已导出 ${exportedCount} 张原图到 ${res?.dir || "指定目录"}${skippedSuffix}`;
    if (res?.dir && !res?.revealed) {
      toast(msg, {
        actionLabel: "打开目录",
        onAction: () => revealImageLocation({ path: res.path || res.dir }),
      });
    } else {
      toast(msg);
    }
    try {
      onExported?.(res, effectiveMode);
    } catch {}
  }
  return res;
}

export async function copyImageTarget({ imageId = "", path = "", title = "" } = {}) {
  if (imageId) {
    try {
      await api("POST", `/api/images/${encodeURIComponent(imageId)}/copy`);
      inkFeedback("已复制图片", { icon: "copy" });
      return true;
    } catch (err) {
      toast(err?.message || "复制图片失败");
      return false;
    }
  }
  if (path) {
    return copyMediaToWeChat({ path, kind: "image", title });
  }
  toast("暂无可复制的本地图片");
  return false;
}

let activeMenuEl = null;
let activeCleanup = null;
let activePopoverEl = null;
let activePopoverAnchor = null;
let activePopoverCleanup = null;

export function closeBatchExportPopover() {
  if (activePopoverCleanup) {
    activePopoverCleanup();
    activePopoverCleanup = null;
  }
  if (activePopoverEl && activePopoverEl.parentNode) {
    activePopoverEl.parentNode.removeChild(activePopoverEl);
  }
  activePopoverEl = null;
  activePopoverAnchor = null;
}

export function closeImageContextMenu() {
  if (activeCleanup) {
    activeCleanup();
    activeCleanup = null;
  }
  if (activeMenuEl && activeMenuEl.parentNode) {
    activeMenuEl.parentNode.removeChild(activeMenuEl);
  }
  activeMenuEl = null;
}

export function openBatchExportPopover(anchorEl, opts = {}) {
  if (anchorEl && activePopoverEl && activePopoverAnchor === anchorEl) {
    closeBatchExportPopover();
    return null;
  }
  closeImageContextMenu();
  closeBatchExportPopover();

  const {
    items = [],
    runIds = [],
    count = 0,
    title = "",
    allowGroupByWork = false,
    defaultGroupByWork = false,
    extraActions = [],
    onBusyChange = null,
    onExported = null,
  } = opts || {};

  const cleanItems = (Array.isArray(items) ? items : [])
    .filter((it) => it && (it.imageId || it.path))
    .map((it) => ({
      imageId: String(it.imageId || ""),
      path: String(it.path || ""),
      title: String(it.title || ""),
      ...(it.group ? { group: String(it.group) } : {}),
    }));
  const cleanRunIds = (Array.isArray(runIds) ? runIds : [])
    .map((id) => String(id || "").trim())
    .filter(Boolean);
  const validExtras = (Array.isArray(extraActions) ? extraActions : [])
    .filter((act) => act && act.label && typeof act.onSelect === "function");

  const hasTargets = cleanItems.length > 0 || cleanRunIds.length > 0;
  if (!hasTargets && !validExtras.length) {
    toast("暂无可导出的成品图片");
    return null;
  }

  const displayCount = Math.max(0, Number(count) || cleanItems.length || cleanRunIds.length);
  let groupByWork = Boolean(allowGroupByWork && defaultGroupByWork);

  const pop = el("div", {
    class: "hd-batch-export-pop",
    role: "menu",
    "aria-label": "批量导出选项",
  });

  pop.appendChild(el("div", { class: "hd-bexp-head" },
    el("span", null, displayCount > 0 ? `批量导出 · 共 ${displayCount} 张` : "批量导出")
  ));

  if (allowGroupByWork && hasTargets) {
    const chk = el("input", {
      type: "checkbox",
      checked: groupByWork ? true : undefined,
      onChange: (ev) => {
        groupByWork = Boolean(ev.target.checked);
      },
    });
    chk.checked = groupByWork;
    pop.appendChild(el("label", {
      class: "hd-bexp-opt",
      onClick: (ev) => ev.stopPropagation(),
    }, chk, el("span", null, "按作品分文件夹存放")));
  }

  const runModeExport = async (targetMode) => {
    closeBatchExportPopover();
    try {
      onBusyChange?.(true);
      return await saveImagesBatch(cleanItems, {
        mode: targetMode,
        runIds: cleanRunIds,
        subfolder: String(title || "").trim(),
        groupByWork,
        reveal: true,
        onExported,
      });
    } finally {
      onBusyChange?.(false);
    }
  };

  const renderPopIcon = (icon) => {
    if (!icon) return null;
    if (Object.prototype.hasOwnProperty.call(MENU_ICONS, icon)) {
      return menuIco(icon);
    }
    return el("span", { class: "hd-ctx-ico hd-bexp-ico", "aria-hidden": "true" }, icon);
  };

  const addPopItem = ({ icon, label, hint, onSelect }) => {
    pop.appendChild(el("button", {
      type: "button",
      class: "hd-ctx-item",
      role: "menuitem",
      onClick: (ev) => {
        ev.stopPropagation();
        void onSelect();
      },
    },
      renderPopIcon(icon),
      el("span", { class: "hd-ctx-label" }, label),
      hint ? el("span", { class: "hd-ctx-hint" }, hint) : null
    ));
  };

  if (hasTargets) {
    addPopItem({
      icon: "📂",
      label: "导出原图到文件夹",
      hint: "选目录",
      onSelect: () => runModeExport("pick_dir"),
    });
    addPopItem({
      icon: "⬇",
      label: "一键存到「下载」",
      hint: "自动建目录",
      onSelect: () => runModeExport("downloads"),
    });
    addPopItem({
      icon: "📦",
      label: "打包导出 ZIP",
      hint: "单文件",
      onSelect: () => runModeExport("zip"),
    });
  }

  if (validExtras.length) {
    if (hasTargets) {
      pop.appendChild(el("div", { class: "hd-ctx-sep", role: "separator" }));
    }
    validExtras.forEach((act) => {
      addPopItem({
        icon: act.icon || "",
        label: act.label,
        hint: act.hint || "",
        onSelect: async () => {
          closeBatchExportPopover();
          try {
            onBusyChange?.(true);
            await act.onSelect();
          } finally {
            onBusyChange?.(false);
          }
        },
      });
    });
  }

  // Mount inside topmost open <dialog> if opened inside a modal so top-layer z-index works
  const openDialogs = document.querySelectorAll("dialog[open]");
  const host = openDialogs.length ? openDialogs[openDialogs.length - 1] : document.body;
  pop.style.visibility = "hidden";
  host.appendChild(pop);

  const pad = 10;
  const pw = Math.min(pop.offsetWidth || 248, Math.max(160, window.innerWidth - pad * 2));
  const ph = pop.offsetHeight || 190;
  let left = pad;
  let top = pad;
  if (anchorEl && typeof anchorEl.getBoundingClientRect === "function") {
    const rect = anchorEl.getBoundingClientRect();
    left = Math.round(rect.left);
    if (left + pw > window.innerWidth - pad) {
      left = Math.round(rect.right - pw);
    }
    left = Math.max(pad, Math.min(left, window.innerWidth - pw - pad));
    const belowTop = Math.round(rect.bottom + 6);
    const aboveTop = Math.round(rect.top - ph - 6);
    if (belowTop + ph <= window.innerHeight - pad) {
      top = belowTop;
    } else if (aboveTop >= pad) {
      top = aboveTop;
    } else {
      top = Math.max(pad, window.innerHeight - ph - pad);
    }
  } else {
    left = Math.max(pad, Math.round((window.innerWidth - pw) / 2));
    top = Math.max(pad, Math.round((window.innerHeight - ph) / 2));
  }
  pop.style.left = `${left}px`;
  pop.style.top = `${top}px`;
  pop.style.visibility = "visible";

  activePopoverEl = pop;
  activePopoverAnchor = anchorEl || null;

  const onDown = (ev) => {
    if (!activePopoverEl) return;
    if (activePopoverEl.contains(ev.target)) return;
    if (anchorEl && anchorEl.contains && anchorEl.contains(ev.target)) return;
    closeBatchExportPopover();
  };
  const onKey = (ev) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      closeBatchExportPopover();
    }
  };
  const onResizeOrBlur = () => closeBatchExportPopover();

  document.addEventListener("pointerdown", onDown, true);
  document.addEventListener("keydown", onKey, true);
  window.addEventListener("resize", onResizeOrBlur);
  window.addEventListener("blur", onResizeOrBlur);
  activePopoverCleanup = () => {
    document.removeEventListener("pointerdown", onDown, true);
    document.removeEventListener("keydown", onKey, true);
    window.removeEventListener("resize", onResizeOrBlur);
    window.removeEventListener("blur", onResizeOrBlur);
  };

  return pop;
}

export function openImageContextMenu(x, y, meta = {}) {
  closeBatchExportPopover();
  closeImageContextMenu();
  const imageId = String(meta.imageId || "");
  const path = String(meta.path || "");
  const runId = String(meta.runId || "");
  const title = String(meta.title || "");
  if (!imageId && !path) return;

  const menu = el("div", {
    class: "hd-img-ctx-menu",
    role: "menu",
    "aria-label": "图片快捷操作",
  });

  const addItem = ({ icon, label, hint, onSelect }) => {
    menu.appendChild(el("button", {
      type: "button",
      class: "hd-ctx-item",
      role: "menuitem",
      onClick: (ev) => {
        ev.stopPropagation();
        closeImageContextMenu();
        void onSelect?.();
      },
    },
      menuIco(icon),
      el("span", { class: "hd-ctx-label" }, label),
      hint ? el("span", { class: "hd-ctx-hint" }, hint) : null
    ));
  };

  const addSep = () => {
    menu.appendChild(el("div", { class: "hd-ctx-sep", role: "separator" }));
  };

  addItem({
    icon: "save",
    label: "另存为…",
    hint: "选目录",
    onSelect: () => saveImageFile({ imageId, path, title, mode: "save_as" }),
  });
  addItem({
    icon: "folderDl",
    label: "保存到「下载」文件夹",
    hint: "一键",
    onSelect: () => saveImageFile({ imageId, path, title, mode: "downloads" }),
  });

  addSep();

  addItem({
    icon: "copy",
    label: "复制图片",
    onSelect: () => copyImageTarget({ imageId, path, title }),
  });
  if (runId || path) {
    addItem({
      icon: "reveal",
      label: "打开所在目录",
      onSelect: () => revealImageLocation({ runId, path }),
    });
  }

  const hasSecondary = typeof meta.onSetAsRef === "function"
    || typeof meta.onPreview === "function"
    || (Array.isArray(meta.extraItems) && meta.extraItems.length > 0);
  if (hasSecondary) {
    addSep();
    if (typeof meta.onSetAsRef === "function") {
      addItem({ icon: "ref", label: "设为参考图", onSelect: () => meta.onSetAsRef() });
    }
    if (typeof meta.onPreview === "function") {
      addItem({ icon: "zoom", label: "放大预览", onSelect: () => meta.onPreview() });
    }
    if (Array.isArray(meta.extraItems)) {
      meta.extraItems.forEach((it) => {
        if (it && it.label && typeof it.onSelect === "function") {
          addItem({ icon: it.icon || "save", label: it.label, hint: it.hint || "", onSelect: it.onSelect });
        }
      });
    }
  }

  // Mount inside topmost open <dialog> if triggered from a modal/lightbox so top-layer z-index works!
  const openDialogs = document.querySelectorAll("dialog[open]");
  const host = openDialogs.length ? openDialogs[openDialogs.length - 1] : document.body;
  menu.style.visibility = "hidden";
  host.appendChild(menu);

  const mw = menu.offsetWidth || 210;
  const mh = menu.offsetHeight || 220;
  const pad = 10;
  let left = Math.round(x);
  let top = Math.round(y);
  if (left + mw > window.innerWidth - pad) left = Math.max(pad, window.innerWidth - mw - pad);
  if (top + mh > window.innerHeight - pad) top = Math.max(pad, window.innerHeight - mh - pad);
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
  menu.style.visibility = "visible";

  activeMenuEl = menu;

  const onDown = (ev) => {
    if (activeMenuEl && !activeMenuEl.contains(ev.target)) {
      closeImageContextMenu();
    }
  };
  const onKey = (ev) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      closeImageContextMenu();
    }
  };
  const onScrollOrResize = () => closeImageContextMenu();

  document.addEventListener("pointerdown", onDown, true);
  document.addEventListener("keydown", onKey, true);
  window.addEventListener("resize", onScrollOrResize);
  window.addEventListener("blur", onScrollOrResize);
  activeCleanup = () => {
    document.removeEventListener("pointerdown", onDown, true);
    document.removeEventListener("keydown", onKey, true);
    window.removeEventListener("resize", onScrollOrResize);
    window.removeEventListener("blur", onScrollOrResize);
  };
}

export function bindImageContextMenu(targetEl, getMeta) {
  if (!targetEl) return;
  targetEl.addEventListener("contextmenu", (ev) => {
    const meta = typeof getMeta === "function" ? getMeta(ev) : getMeta;
    if (!meta || (!meta.imageId && !meta.path)) return;
    ev.preventDefault();
    ev.stopPropagation();
    openImageContextMenu(ev.clientX, ev.clientY, meta);
  });
}

function extractLocalPathFromImgEl(imgEl) {
  if (!imgEl || imgEl.tagName !== "IMG") return "";
  const rawSrc = imgEl.getAttribute("src") || imgEl.src || "";
  if (!rawSrc || rawSrc.indexOf("/files/local") === -1) return "";
  try {
    const u = new URL(rawSrc, window.location.href);
    if (u.pathname !== "/files/local") return "";
    return String(u.searchParams.get("p") || "").trim();
  } catch {
    return "";
  }
}

let globalInstalled = false;

// Global fallback so ANY local generated/work image rendered via /files/local
// gets our working Chinese image menu instead of macOS WKWebView's broken "Download Image".
export function installGlobalLocalImageContextMenu() {
  if (globalInstalled || typeof document === "undefined") return;
  globalInstalled = true;
  document.addEventListener("contextmenu", (ev) => {
    if (ev.defaultPrevented) return;
    const t = ev.target;
    if (!t || t.tagName !== "IMG") return;
    if (t.closest?.(".cm-editor, [contenteditable='true']")) return;
    const localPath = extractLocalPathFromImgEl(t);
    if (!localPath) return;
    ev.preventDefault();
    openImageContextMenu(ev.clientX, ev.clientY, {
      path: localPath,
      title: String(t.getAttribute("alt") || t.getAttribute("title") || "").trim(),
    });
  });
}

installGlobalLocalImageContextMenu();
