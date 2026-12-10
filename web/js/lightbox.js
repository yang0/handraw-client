import { api, clear, closeModal, copyText, el, imgCacheKey, localImg, showModal, toast } from "./api.js";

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
 * Shared zoomable, keyboard-navigable media lightbox (#263).
 *
 * @param {object} opts
 * @param {Array<{path?:string, thumb?:string, title?:string, width?:number, height?:number, imageId?:string, runId?:string, raw?:any}>} opts.items
 * @param {number} [opts.index=0]
 * @param {string} [opts.title="大图预览"]
 * @param {Array<Node>|((item:any, close:Function)=>Array<Node>)} [opts.extraActions]
 */
export function openMediaLightbox({ items = [], index = 0, title = "大图预览", extraActions = null } = {}) {
  const list = (Array.isArray(items) ? items : []).filter((it) => it && (it.path || it.thumb));
  if (!list.length) {
    toast("暂无可预览的图片");
    return;
  }

  let curIdx = Math.max(0, Math.min(list.length - 1, Number(index) || 0));
  let scale = 1;
  let tx = 0;
  let ty = 0;
  let dragging = null;
  let movedSinceDown = false;

  const counterEl = el("span", { class: "lb-counter" });
  const titleEl = el("strong", { class: "lb-title" });
  const zoomLabelEl = el("span", { class: "lb-zoom-label" }, "适应");
  const dimsEl = el("span", { class: "lb-dims" });
  const pathBtn = el("button", {
    type: "button",
    class: "lb-path-btn mono",
    title: "点击复制完整文件路径",
    onClick: async () => {
      const cur = list[curIdx];
      if (!cur?.path) return;
      toast((await copyText(cur.path)) ? "已复制图片完整路径" : "复制失败");
    },
  });
  const actionsWrap = el("div", { class: "lb-actions" });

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
    onClick: () => go(-1),
  }, "‹");
  const nextBtn = el("button", {
    type: "button",
    class: "lb-nav lb-nav-next",
    "aria-label": "下一张",
    title: "下一张 (→)",
    onClick: () => go(1),
  }, "›");
  if (list.length > 1) {
    stageEl.append(prevBtn, nextBtn);
  }

  function applyTransform() {
    if (scale <= 1) {
      scale = 1;
      tx = 0;
      ty = 0;
    }
    imgEl.style.transform = `translate3d(${tx}px, ${ty}px, 0) scale(${scale})`;
    stageEl.classList.toggle("is-zoomed", scale > 1);
    zoomLabelEl.textContent = scale <= 1 ? "适应" : `${Math.round(scale * 100)}%`;
  }

  function setScale(nextScale) {
    const clamped = Math.max(1, Math.min(4, Math.round(nextScale * 100) / 100));
    scale = clamped;
    if (scale <= 1) {
      tx = 0;
      ty = 0;
    }
    applyTransform();
  }

  function resetView() {
    scale = 1;
    tx = 0;
    ty = 0;
    applyTransform();
  }

  imgEl.addEventListener("load", () => {
    const cur = list[curIdx];
    const w = cur?.width || imgEl.naturalWidth || 0;
    const h = cur?.height || imgEl.naturalHeight || 0;
    dimsEl.textContent = w && h ? `${w} × ${h}` : "";
    dimsEl.hidden = !(w && h);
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
    if (scale <= 1) {
      setScale(2);
    } else {
      resetView();
    }
  });

  stageEl.addEventListener("wheel", (e) => {
    e.preventDefault();
    const factor = e.deltaY < 0 ? 1.18 : 0.85;
    setScale(scale * factor);
  }, { passive: false });

  function renderCurrent() {
    const cur = list[curIdx];
    resetView();
    counterEl.textContent = list.length > 1 ? `${curIdx + 1} / ${list.length}` : "1 / 1";
    counterEl.hidden = list.length <= 1;
    const curTitle = cur.title || title || "大图预览";
    titleEl.textContent = curTitle;
    titleEl.title = curTitle;

    const ver = cur.version || imgCacheKey(cur.raw) || cur.imageId || "";
    imgEl.src = localImg(cur.path || cur.thumb, undefined, ver);
    imgEl.alt = curTitle;

    const w = cur.width || 0;
    const h = cur.height || 0;
    dimsEl.textContent = w && h ? `${w} × ${h}` : "";
    dimsEl.hidden = !(w && h);

    if (cur.path) {
      pathBtn.textContent = cur.path;
      pathBtn.hidden = false;
    } else {
      pathBtn.textContent = "";
      pathBtn.hidden = true;
    }

    if (list.length > 1) {
      prevBtn.disabled = curIdx <= 0;
      nextBtn.disabled = curIdx >= list.length - 1;
    }

    clear(actionsWrap);
    if (cur.runId || cur.path) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "在系统文件管理器中打开并高亮选中该图片",
        onClick: () => revealWorkPath({ runId: cur.runId || "", path: cur.path || "" }),
      }, "📂 在目录中打开"));
    }
    if (cur.imageId) {
      actionsWrap.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          try {
            await api("POST", `/api/images/${encodeURIComponent(cur.imageId)}/copy`);
            toast("图片已复制到剪贴板");
          } catch (err) {
            toast(err?.message || "复制图片失败");
          }
        },
      }, "📋 复制图片"));
    }
    if (typeof extraActions === "function") {
      const extras = extraActions(cur, closeModal) || [];
      extras.filter(Boolean).forEach((node) => actionsWrap.appendChild(node));
    } else if (Array.isArray(extraActions)) {
      extraActions.filter(Boolean).forEach((node) => actionsWrap.appendChild(node));
    }
  }

  function go(delta) {
    const next = curIdx + delta;
    if (next < 0 || next >= list.length) return;
    curIdx = next;
    renderCurrent();
  }

  const onKeyDown = (e) => {
    if (e.key === "ArrowLeft" && list.length > 1) {
      e.preventDefault();
      go(-1);
    } else if (e.key === "ArrowRight" && list.length > 1) {
      e.preventDefault();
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
    }
  };
  window.addEventListener("keydown", onKeyDown);

  const root = el("div", { class: "lb-shell" },
    el("header", { class: "lb-head" },
      el("div", { class: "lb-head-left" }, counterEl, titleEl),
      el("div", { class: "lb-head-right" },
        el("div", { class: "lb-zoom-group", role: "group", "aria-label": "缩放控制" },
          el("button", { type: "button", class: "btn btn-sm", title: "缩小 (-)", onClick: () => setScale(scale * 0.8) }, "－"),
          zoomLabelEl,
          el("button", { type: "button", class: "btn btn-sm", title: "放大 (+)", onClick: () => setScale(scale * 1.25) }, "＋"),
          el("button", { type: "button", class: "btn btn-sm", title: "切换 1:1 / 适应窗口 (0)", onClick: () => (scale <= 1 ? setScale(2) : resetView()) }, "🔍 缩放")
        ),
        el("button", { type: "button", class: "icon-btn modal-close", "aria-label": "关闭大图预览", onClick: closeModal }, "✕")
      )
    ),
    stageEl,
    el("footer", { class: "lb-foot" },
      el("div", { class: "lb-meta" }, dimsEl, pathBtn),
      actionsWrap
    )
  );

  renderCurrent();
  showModal(title || "大图预览", root, [], {
    className: "modal-lightbox",
    flush: true,
    hideHeader: true,
    hideFooter: true,
    onClose: () => {
      window.removeEventListener("keydown", onKeyDown);
    },
  });
}
