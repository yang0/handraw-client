import { api, bindNativeMediaDrag, clear, closeModal, copyMediaToWeChat, copyText, el, imgCacheKey, inkFeedback, localImg, localRawImg, showStackedModal, toast } from "./api.js";
import { bindImageContextMenu, saveImageFile } from "./image-context-menu.js";

// Ink paths have a slightly uneven second stroke, like the paper UI.
export function previewInkIcon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 32 32");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const paths = name === "zoom" ? [
    "M20.6 6.6C16 1.9 7.7 3 4.8 9.2C1.4 16.8 8.3 24 15.7 22C22 20.6 25.1 12.2 20.6 6.6Z",
    "M19.5 20.5Q23 25 27.2 28.4Q29.6 28.2 28.5 25.6L21.4 18.8",
    "M8.9 13.3L17.7 12.7M13 8.5L13.5 17.3",
    "M6.5 10.9Q8.1 6.7 12.1 6",
  ] : [
    "M27.6 15.4Q17.3 16.5 4.8 16.1M15.2 5.8Q10.9 11.2 4.3 16.2Q9.4 19.3 15.8 26.2",
    "M6.8 16.7Q16 17.9 23.8 16.6",
  ];
  paths.forEach((d, i) => {
    const path = document.createElementNS(svg.namespaceURI, "path");
    path.setAttribute("d", d);
    path.setAttribute("stroke-width", i === paths.length - 1 ? "1.15" : "2.25");
    svg.appendChild(path);
  });
  return svg;
}

export function extractFileNameParts(filePath = "") {
  const s = String(filePath || "").trim();
  const base = s.split(/[\\/]/).pop() || "";
  const dot = base.lastIndexOf(".");
  if (dot > 0 && dot < base.length - 1) {
    return { fileName: base, baseName: base.slice(0, dot), ext: base.slice(dot) };
  }
  return { fileName: base, baseName: base, ext: ".png" };
}

const CLIENT_RESERVED_WIN_NAMES = new Set([
  "CON", "PRN", "AUX", "NUL",
  "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
  "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
]);

export function sanitizeClientFileName(raw = "") {
  let s = String(raw ?? "").trim();
  if (!s) return "";
  while (/\.(png|jpe?g|webp|gif)$/i.test(s)) {
    s = s.replace(/\.(png|jpe?g|webp|gif)$/i, "").trim();
  }
  s = s
    .replace(/[\x00-\x1f\x7f<>:"/\\|?*]+/g, "_")
    .replace(/\s+/g, "_")
    .replace(/_+/g, "_")
    .replace(/^[.\s_-]+|[.\s_-]+$/g, "");
  if (!s) return "";
  const chars = Array.from(s);
  if (chars.length > 80) {
    s = chars.slice(0, 80).join("").replace(/[.\s_-]+$/g, "");
  }
  if (!s) return "";
  if (CLIENT_RESERVED_WIN_NAMES.has(s.toUpperCase())) {
    s += "_img";
  }
  return s;
}

/**
 * Stacked modal to rename a generated local image file in place via POST /api/files/rename (#850).
 */
export function openRenameImageFileModal({ path = "", currentName = "", onRenamed = null } = {}) {
  const targetPath = String(path || "").trim();
  if (!targetPath) {
    toast("当前图片尚未落盘，暂时无法重命名", { type: "warn" });
    return null;
  }
  const parts = extractFileNameParts(targetPath);
  const initBase = sanitizeClientFileName(currentName || parts.baseName) || parts.baseName;
  const inputEl = el("input", {
    class: "input mono",
    value: initBase,
    placeholder: "输入新的文件名（无需填扩展名）",
    style: { width: "100%" },
  });
  const previewEl = el("div", { class: "muted mono", style: { fontSize: "12px" } });
  const errEl = el("div", { style: { fontSize: "12px", color: "var(--danger, #c53030)", display: "none" } });
  let saving = false;
  let dlg = null;

  const updatePreview = () => {
    const clean = sanitizeClientFileName(inputEl.value);
    if (!clean) {
      previewEl.textContent = "请输入有效文件名（不含路径分隔符）";
    } else {
      previewEl.textContent = `最终文件名：${clean}${parts.ext || ".png"}`;
    }
    errEl.style.display = "none";
  };
  inputEl.addEventListener("input", updatePreview);
  updatePreview();

  const submit = async () => {
    if (saving) return;
    const raw = inputEl.value.trim();
    if (!raw || /[\\/]/.test(raw) || raw.includes("..")) {
      errEl.textContent = "文件名不能包含路径分隔符或 ..";
      errEl.style.display = "block";
      return;
    }
    const clean = sanitizeClientFileName(raw);
    if (!clean) {
      errEl.textContent = "请输入有效的文件名";
      errEl.style.display = "block";
      return;
    }
    saving = true;
    okBtn.disabled = true;
    okBtn.textContent = "重命名中…";
    try {
      const res = await api("POST", "/api/files/rename", { path: targetPath, newName: clean });
      dlg?._closeSelf?.();
      inkFeedback(`已重命名为 ${res?.fileName || clean + parts.ext}`, { tone: "seal" });
      onRenamed?.(res);
    } catch (e) {
      errEl.textContent = e?.message || "重命名失败";
      errEl.style.display = "block";
      okBtn.disabled = false;
      okBtn.textContent = "确认重命名";
    } finally {
      saving = false;
    }
  };

  inputEl.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      void submit();
    }
  });

  const okBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void submit() }, "确认重命名");

  dlg = showStackedModal(
    "✏️ 重命名图片文件",
    el("div", { class: "col", style: { gap: "10px", minWidth: "min(400px, 84vw)" } },
      el("div", { class: "muted", style: { fontSize: "12px", wordBreak: "break-all" } }, `当前文件：${parts.fileName}`),
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { style: { fontSize: "12px", fontWeight: "600" } }, "新文件名"),
        inputEl
      ),
      previewEl,
      errEl
    ),
    [
      el("button", { type: "button", class: "btn btn-sm", onClick: () => dlg?._closeSelf?.() }, "取消"),
      okBtn,
    ]
  );
  requestAnimationFrame(() => {
    try { inputEl.focus(); inputEl.select(); } catch {}
  });
  return dlg;
}

/**
 * Open a directory or highlight a specific image file inside WorksDir (#263).
 * Uses /api/works/:runId/reveal when runId is known, or /api/works/reveal-dir
 * for workflow-level / relative folders.
 */
export async function revealWorkPath({ runId = "", path = "", relDir = "", scope = "", create = false } = {}) {
  try {
    if (runId) {
      const payload = path ? { path } : {};
      const res = await api("POST", `/api/works/${encodeURIComponent(runId)}/reveal`, payload);
      return res;
    }
    const res = await api("POST", "/api/works/reveal-dir", {
      relDir: relDir || "",
      path: path || "",
      scope: scope || "",
      create: Boolean(create),
    });
    return res;
  } catch (err) {
    toast(err?.message || "打开目录失败");
    return null;
  }
}

/**
 * Shared full-viewport, zoomable, keyboard-navigable cinema media lightbox (#263, #512).
 * Opens as a stacked modal so calling it from inside another modal (e.g. Works detail)
 * preserves the underlying modal and returns cleanly on close.
 *
 * @param {object} opts
 * @param {Array<{path?:string, thumb?:string, title?:string, width?:number, height?:number, imageId?:string, runId?:string, version?:string|number, raw?:any}>} opts.items
 * @param {number} [opts.index=0]
 * @param {string} [opts.title="大图预览"]
 * @param {Array<Node>|((item:any, close:Function)=>Array<Node>)} [opts.extraActions]
 * @param {(index:number, item:any)=>void} [opts.onIndexChange]
 */
export function openMediaLightbox({ items = [], index = 0, title = "大图预览", extraActions = null, onIndexChange = null, onRenamed = null } = {}) {
  const list = (Array.isArray(items) ? items : []).filter((it) => it && (it.path || it.thumb));
  if (!list.length) {
    toast("暂无可预览的图片");
    return null;
  }

  let curIdx = Math.max(0, Math.min(list.length - 1, Number(index) || 0));
  let scale = 1;
  let tx = 0;
  let ty = 0;
  let dragging = null;
  let movedSinceDown = false;
  let closeSelf = () => {};

  const counterEl = el("span", { class: "lb-counter" });
  const titleEl = el("strong", { class: "lb-title" });
  const dimsEl = el("span", { class: "lb-dims" });
  const zoomLabelEl = el("span", { class: "lb-zoom-label" }, "适应");
  const oneToOneBtn = el("button", {
    type: "button",
    class: "lb-dock-btn",
    title: "切换 1:1 原始像素 / 适应窗口 (快捷键 1)",
    onClick: () => toggleOneToOne(),
  }, "1:1 原图");
  const fitBtn = el("button", {
    type: "button",
    class: "lb-dock-btn",
    title: "还原适应整图 (快捷键 0)",
    onClick: () => resetView(),
  }, "↺ 适应");
  const actionsWrap = el("div", { class: "lb-actions" });
  const filmstripEl = el("div", { class: "lb-filmstrip", hidden: list.length <= 1 });

  const imgEl = el("img", {
    class: "lb-img",
    alt: "",
    draggable: false,
  });

  const stageEl = el("div", { class: "lb-stage" }, imgEl);

  const prevBtn = el("button", {
    type: "button",
    class: "lb-nav lb-nav-prev",
    "aria-label": "上一张",
    title: "上一张 (←)",
    onClick: (e) => { e.stopPropagation(); go(-1); },
  }, previewInkIcon("arrow"));
  const nextBtn = el("button", {
    type: "button",
    class: "lb-nav lb-nav-next",
    "aria-label": "下一张",
    title: "下一张 (→)",
    onClick: (e) => { e.stopPropagation(); go(1); },
  }, previewInkIcon("arrow"));
  if (list.length > 1) {
    stageEl.append(prevBtn, nextBtn);
    let lastPointerY = null;
    // Show nav whenever cursor Y falls within the image band (including left/right margins),
    // expanded to at least the centered button height so short/thin images stay easy to click.
    const updateNavByY = (clientY) => {
      if (clientY == null) return;
      const stageRect = stageEl.getBoundingClientRect();
      if (!stageRect.height) return;
      const imgRect = imgEl.getBoundingClientRect();
      const btnHalf = Math.max(22, (prevBtn.offsetHeight || 40) / 2);
      const centerY = stageRect.top + stageRect.height / 2;
      const bandTop = Math.max(stageRect.top, Math.min(imgRect.height ? imgRect.top : centerY, centerY - btnHalf));
      const bandBottom = Math.min(stageRect.bottom, Math.max(imgRect.height ? imgRect.bottom : centerY, centerY + btnHalf));
      stageEl.classList.toggle("show-nav", clientY >= bandTop && clientY <= bandBottom);
    };
    const onPointer = (e) => {
      lastPointerY = e.clientY;
      updateNavByY(lastPointerY);
    };
    stageEl.addEventListener("pointerenter", onPointer);
    stageEl.addEventListener("pointermove", onPointer);
    stageEl.addEventListener("pointerleave", () => {
      lastPointerY = null;
      stageEl.classList.remove("show-nav");
    });
    imgEl.addEventListener("load", () => {
      if (lastPointerY !== null) updateNavByY(lastPointerY);
    });
  }

  function computeOneToOneScale() {
    const natW = imgEl.naturalWidth || 0;
    const natH = imgEl.naturalHeight || 0;
    const baseW = imgEl.clientWidth || 0;
    const baseH = imgEl.clientHeight || 0;
    if (natW > 0 && natH > 0 && baseW > 0 && baseH > 0) {
      const ratio = Math.max(natW / baseW, natH / baseH);
      if (ratio > 1.12) return Math.min(5, Math.round(ratio * 100) / 100);
    }
    return 2;
  }

  function applyTransform() {
    if (scale <= 1.005) {
      scale = 1;
      tx = 0;
      ty = 0;
    }
    imgEl.style.transform = `translate3d(${Math.round(tx)}px, ${Math.round(ty)}px, 0) scale(${scale})`;
    stageEl.classList.toggle("is-zoomed", scale > 1);
    zoomLabelEl.textContent = scale <= 1 ? "适应" : `${Math.round(scale * 100)}%`;
    fitBtn.disabled = scale <= 1;
    oneToOneBtn.classList.toggle("is-active", scale > 1);
  }

  function setScale(nextScale, pivotClientX = null, pivotClientY = null) {
    const prevScale = scale;
    const clamped = Math.max(1, Math.min(5, Math.round(nextScale * 100) / 100));
    if (clamped <= 1.005) {
      scale = 1;
      tx = 0;
      ty = 0;
      applyTransform();
      return;
    }
    if (typeof pivotClientX === "number" && typeof pivotClientY === "number" && prevScale > 0) {
      const rect = stageEl.getBoundingClientRect();
      const cx = rect.left + rect.width / 2;
      const cy = rect.top + rect.height / 2;
      const px = pivotClientX - cx;
      const py = pivotClientY - cy;
      const ratio = clamped / prevScale;
      tx = px - (px - tx) * ratio;
      ty = py - (py - ty) * ratio;
    }
    scale = clamped;
    applyTransform();
  }

  function resetView() {
    scale = 1;
    tx = 0;
    ty = 0;
    applyTransform();
  }

  function toggleOneToOne(pivotX = null, pivotY = null) {
    if (scale > 1.05) {
      resetView();
    } else {
      setScale(computeOneToOneScale(), pivotX, pivotY);
    }
  }

  imgEl.addEventListener("load", () => {
    const cur = list[curIdx];
    const w = imgEl.naturalWidth || cur?.width || 0;
    const h = imgEl.naturalHeight || cur?.height || 0;
    dimsEl.textContent = w && h ? `${w} × ${h}` : "";
    dimsEl.hidden = !(w && h);
  });

  imgEl.addEventListener("error", () => {
    const cur = list[curIdx];
    if (!cur || imgEl.dataset.fallbackTried === "1") return;
    imgEl.dataset.fallbackTried = "1";
    const ver = cur.version || imgCacheKey(cur.raw) || cur.imageId || "";
    const fb = localImg(cur.path || cur.thumb, 1920, ver);
    if (fb && imgEl.src !== fb) imgEl.src = fb;
  });

  imgEl.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    movedSinceDown = false;
    if (scale > 1) {
      dragging = { sx: e.clientX, sy: e.clientY, ox: tx, oy: ty };
      stageEl.classList.add("is-dragging");
      try { imgEl.setPointerCapture(e.pointerId); } catch {}
    }
  });

  imgEl.addEventListener("pointermove", (e) => {
    if (!dragging) return;
    const dx = e.clientX - dragging.sx;
    const dy = e.clientY - dragging.sy;
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) movedSinceDown = true;
    tx = dragging.ox + dx;
    ty = dragging.oy + dy;
    applyTransform();
  });

  const endDrag = () => {
    if (!dragging) return;
    dragging = null;
    stageEl.classList.remove("is-dragging");
  };
  imgEl.addEventListener("pointerup", endDrag);
  imgEl.addEventListener("pointercancel", endDrag);

  imgEl.addEventListener("click", (e) => {
    e.stopPropagation();
    if (movedSinceDown) {
      movedSinceDown = false;
      return;
    }
    toggleOneToOne(e.clientX, e.clientY);
  });

  bindImageContextMenu(imgEl, () => {
    const cur = list[curIdx];
    if (!cur || (!cur.imageId && !cur.path)) return null;
    return {
      imageId: cur.imageId || "",
      path: cur.path || "",
      runId: cur.runId || "",
      title: cur.title || title || "",
    };
  });

  // Clicking empty paper backdrop closes the lightbox cleanly (#512).
  stageEl.addEventListener("click", (e) => {
    if (e.target === stageEl) closeSelf();
  });

  stageEl.addEventListener("wheel", (e) => {
    e.preventDefault();
    const factor = e.deltaY < 0 ? 1.2 : 0.83;
    setScale(scale * factor, e.clientX, e.clientY);
  }, { passive: false });

  function renderFilmstrip() {
    if (list.length <= 1) {
      filmstripEl.hidden = true;
      return;
    }
    filmstripEl.hidden = false;
    clear(filmstripEl);
    list.forEach((it, idx) => {
      const ver = it.version || imgCacheKey(it.raw) || it.imageId || "";
      const btn = el("button", {
        type: "button",
        class: "lb-thumb" + (idx === curIdx ? " is-active" : ""),
        title: it.title || `第 ${idx + 1} 张`,
        "aria-label": `切换到第 ${idx + 1} 张`,
        onClick: (e) => {
          e.stopPropagation();
          if (idx === curIdx) return;
          curIdx = idx;
          renderCurrent();
          onIndexChange?.(curIdx, list[curIdx]);
        },
      },
        el("img", { src: localImg(it.thumb || it.path, 160, ver), alt: `#${idx + 1}`, loading: "lazy" })
      );
      filmstripEl.appendChild(btn);
      if (idx === curIdx) {
        requestAnimationFrame(() => {
          try { btn.scrollIntoView({ behavior: "auto", inline: "center", block: "nearest" }); } catch {}
        });
      }
    });
  }

  const preloadedRaw = new Set();
  function preloadNeighbors() {
    if (list.length <= 1) return;
    [curIdx + 1, curIdx - 1, curIdx + 2].forEach((nIdx) => {
      if (nIdx < 0 || nIdx >= list.length) return;
      const it = list[nIdx];
      if (!it || !(it.path || it.thumb)) return;
      const ver = it.version || imgCacheKey(it.raw) || it.imageId || "";
      const url = localRawImg(it.path || it.thumb, ver);
      if (!url || preloadedRaw.has(url)) return;
      preloadedRaw.add(url);
      const im = new Image();
      im.decoding = "async";
      im.src = url;
    });
  }

  function renderCurrent() {
    const cur = list[curIdx];
    resetView();
    counterEl.textContent = `${curIdx + 1} / ${list.length}`;
    counterEl.hidden = list.length <= 1;
    const curTitle = cur.title || title || "大图预览";
    titleEl.textContent = curTitle;
    titleEl.title = curTitle;

    const ver = cur.version || imgCacheKey(cur.raw) || cur.imageId || "";
    imgEl.dataset.fallbackTried = "0";
    // Load true lossless original resolution so full-screen inspection is razor sharp (#512).
    const rawUrl = localRawImg(cur.path || cur.thumb, ver);
    preloadedRaw.add(rawUrl);
    imgEl.src = rawUrl;
    imgEl.alt = curTitle;
    setTimeout(preloadNeighbors, 30);

    const w = cur.width || 0;
    const h = cur.height || 0;
    dimsEl.textContent = w && h ? `${w} × ${h}` : "";
    dimsEl.hidden = !(w && h);

    if (list.length > 1) {
      prevBtn.disabled = curIdx <= 0;
      nextBtn.disabled = curIdx >= list.length - 1;
    }

    clear(actionsWrap);
    if (cur.imageId || cur.path) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: "将原图另存到指定位置（右键图片可一键存到「下载」文件夹）",
        onClick: () => void saveImageFile({
          imageId: cur.imageId || "",
          path: cur.path || "",
          title: cur.title || title || "",
          mode: "save_as",
        }),
      }, "另存为"));
      const cpBtn = el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: "复制高清原图到剪贴板，去微信直接粘贴发送",
        onClick: async () => {
          if (cur.imageId) {
            try {
              await api("POST", `/api/images/${encodeURIComponent(cur.imageId)}/copy`);
              inkFeedback("已复制图片", { icon: "copy" });
            } catch (err) {
              toast(err?.message || "复制图片失败");
            }
            return;
          }
          await copyMediaToWeChat({
            path: cur.path || "",
            kind: "image",
            title: cur.title || title || "",
            buttonEl: cpBtn,
          });
        },
      }, "复制图片");
      actionsWrap.appendChild(cpBtn);
    }
    if (cur.path) {
      const dragPill = el("button", {
        type: "button",
        class: "lb-dock-btn lb-drag-pill",
        title: "按住拖动可直接把原图拖进微信、桌面或文件夹",
      }, "⋮⋮ 拖到微信");
      bindNativeMediaDrag(dragPill, () => ({
        path: cur.path || "",
        kind: "image",
        title: cur.title || title || "",
      }));
      actionsWrap.appendChild(dragPill);
    }
    if (cur.runId || cur.path) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: "在系统文件管理器中打开并高亮选中该原图",
        onClick: () => revealWorkPath({ runId: cur.runId || "", path: cur.path || "" }),
      }, "打开目录"));
    }
    if (cur.path) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: "修改该图片在磁盘上的真实文件名",
        onClick: () => openRenameImageFileModal({
          path: cur.path,
          onRenamed: (res) => {
            if (!res?.newPath) return;
            const prevPath = cur.path;
            cur.path = res.newPath;
            if (res.newThumbPath) cur.thumb = res.newThumbPath;
            else if (cur.thumb === prevPath) cur.thumb = res.newPath;
            cur.version = String(Date.now());
            if (!cur.title || cur.title === extractFileNameParts(prevPath).fileName) {
              cur.title = res.fileName;
            }
            renderCurrent();
            renderFilmstrip();
            onRenamed?.({ ...res, item: cur, index: curIdx });
          },
        }),
      }, "重命名"));
    }
    if (cur.path && typeof window !== "undefined" && typeof window.__handrawGo === "function") {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: "送入「灵感复刻」进行仅换画风、纯词复刻、借风重做、提炼画风/构图或提取角色资产",
        onClick: () => {
          closeSelf();
          try { closeModal(); } catch {}
          window.__handrawGo("remix", {
            note: {
              refs: [cur.path],
              title: cur.title || title || "",
            },
          });
        },
      }, "✦ 灵感复刻"));
    }
    if (cur.path) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "lb-dock-btn",
        title: `点击复制路径：${cur.path}`,
        onClick: async () => {
          toast((await copyText(cur.path)) ? "已复制图片完整路径" : "复制失败");
        },
      }, "复制路径"));
    }
    if (typeof extraActions === "function") {
      const extras = extraActions(cur, () => closeSelf()) || [];
      extras.filter(Boolean).forEach((node) => actionsWrap.appendChild(node));
    } else if (Array.isArray(extraActions)) {
      extraActions.filter(Boolean).forEach((node) => actionsWrap.appendChild(node));
    }

    renderFilmstrip();
  }

  function go(delta) {
    const next = curIdx + delta;
    if (next < 0 || next >= list.length) return;
    curIdx = next;
    renderCurrent();
    onIndexChange?.(curIdx, list[curIdx]);
  }

  const onKeyDown = (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    const t = e.target;
    if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
    if (e.key === "ArrowLeft" && list.length > 1) {
      e.preventDefault();
      e.stopPropagation();
      go(-1);
    } else if (e.key === "ArrowRight" && list.length > 1) {
      e.preventDefault();
      e.stopPropagation();
      go(1);
    } else if (e.key === "+" || e.key === "=") {
      e.preventDefault();
      setScale(scale * 1.25);
    } else if (e.key === "-") {
      e.preventDefault();
      setScale(scale * 0.8);
    } else if (e.key === "0") {
      e.preventDefault();
      resetView();
    } else if (e.key === "1") {
      e.preventDefault();
      toggleOneToOne();
    }
  };
  window.addEventListener("keydown", onKeyDown, true);

  const root = el("div", { class: "lb-shell" },
    stageEl,
    el("header", { class: "lb-head" },
      el("div", { class: "lb-head-left" }, counterEl, titleEl, dimsEl),
      el("button", {
        type: "button",
        class: "lb-close-btn",
        "aria-label": "关闭全屏看图",
        title: "关闭 (Esc)",
        onClick: () => closeSelf(),
      }, "✕")
    ),
    el("div", { class: "lb-bottom-wrap" },
      filmstripEl,
      el("div", { class: "lb-dock", role: "toolbar", "aria-label": "看图控制" },
        el("div", { class: "lb-zoom-group", role: "group", "aria-label": "缩放控制" },
          el("button", { type: "button", class: "lb-dock-btn is-icon", title: "缩小 (-)", onClick: () => setScale(scale * 0.8) }, "－"),
          zoomLabelEl,
          el("button", { type: "button", class: "lb-dock-btn is-icon", title: "放大 (+)", onClick: () => setScale(scale * 1.25) }, "＋"),
          oneToOneBtn,
          fitBtn
        ),
        el("span", { class: "lb-dock-sep", "aria-hidden": "true" }),
        actionsWrap
      )
    )
  );

  const dlg = showStackedModal(title || "大图预览", root, [], {
    className: "modal-lightbox",
    flush: true,
    hideHeader: true,
    hideFooter: true,
    onClose: () => {
      window.removeEventListener("keydown", onKeyDown, true);
    },
  });
  closeSelf = dlg?._closeSelf || (() => dlg?.close?.());
  renderCurrent();
  return dlg;
}
