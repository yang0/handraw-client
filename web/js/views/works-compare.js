// Side-by-side Works Compare Modal (#871):
// Lets creators compare 2–4 candidate works simultaneously with synchronized zoom,
// recipe/model diff hints, and 1-click ★ star winner / 🗑 send loser to trash.
import { api, clear, closeModal, el, inkFeedback, localImg, showModal, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";

function shortModel(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  const afterColon = s.includes(":") ? s.split(":").slice(1).join(":") : s;
  const parts = afterColon.split("/");
  return parts[parts.length - 1] || afterColon;
}

export function openWorksCompareModal({ runs = [], imgRev = 0, onMutated = null, onOpenDetail = null } = {}) {
  let list = (runs || []).filter((r) => (r.images || []).some((i) => i.status === "done" && i.path)).slice(0, 4);
  if (list.length < 2) {
    toast("请先选中 2–4 组含已完成图片的作品进行对比");
    return;
  }

  let zoom = 1; // 1 = fit, 1.5 = 150%, 2.0 = 200%
  let panX = 0;
  let panY = 0;
  let dragging = null;

  const zoomBtns = new Map();
  const stageImgs = [];
  const grid = el("div", { class: "wk-cmp-grid" });

  const applyTransformAll = () => {
    for (const img of stageImgs) {
      if (zoom <= 1.01) {
        img.style.transform = "";
        img.parentElement?.classList.remove("is-zoomed");
      } else {
        img.style.transform = `translate3d(${Math.round(panX)}px, ${Math.round(panY)}px, 0) scale(${zoom})`;
        img.parentElement?.classList.add("is-zoomed");
      }
    }
    zoomBtns.forEach((b, z) => b.classList.toggle("is-active", Math.abs(z - zoom) < 0.05));
  };

  const setZoom = (next) => {
    zoom = Math.max(1, Math.min(2.5, next));
    if (zoom <= 1.01) {
      zoom = 1;
      panX = 0;
      panY = 0;
    }
    applyTransformAll();
  };

  const renderCols = () => {
    clear(grid);
    stageImgs.length = 0;
    grid.style.setProperty("--cmp-cols", String(Math.max(2, list.length)));
    if (list.length === 0) {
      closeModal();
      return;
    }
    list.forEach((run, idx) => {
      const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
      const im = doneImgs[0];
      const baseSrc = localImg(im.path, 1200);
      const src = imgRev ? `${baseSrc}${baseSrc.includes("?") ? "&" : "?"}v=${imgRev}` : baseSrc;
      const imgEl = el("img", { class: "wk-cmp-img", src, alt: run.title || "", draggable: "false" });
      stageImgs.push(imgEl);

      const viewport = el("div", { class: "wk-cmp-viewport" }, imgEl);
      viewport.addEventListener("pointerdown", (e) => {
        if (zoom <= 1.01) return;
        e.preventDefault();
        dragging = { sx: e.clientX, sy: e.clientY, ox: panX, oy: panY };
        viewport.setPointerCapture?.(e.pointerId);
      });
      viewport.addEventListener("pointermove", (e) => {
        if (!dragging) return;
        panX = dragging.ox + (e.clientX - dragging.sx);
        panY = dragging.oy + (e.clientY - dragging.sy);
        applyTransformAll();
      });
      viewport.addEventListener("pointerup", () => { dragging = null; });
      viewport.addEventListener("pointercancel", () => { dragging = null; });
      viewport.addEventListener("dblclick", () => setZoom(zoom > 1.05 ? 1 : 1.75));

      const starBtn = el("button", {
        type: "button",
        class: "btn btn-sm" + (run.starred ? " btn-primary" : ""),
        onClick: async () => {
          const next = !run.starred;
          try {
            await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, { starred: next });
            run.starred = next;
            starBtn.textContent = next ? "★ 已标星胜出" : "★ 标星胜出";
            starBtn.classList.toggle("btn-primary", next);
            inkFeedback(next ? "已标星胜出" : "已取消星标", { icon: "star", tone: "seal" });
            onMutated?.();
          } catch (err) {
            toast(err?.message || "标星失败");
          }
        },
      }, run.starred ? "★ 已标星胜出" : "★ 标星胜出");

      const dropBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        onClick: async () => {
          try {
            await api("DELETE", `/api/works/${encodeURIComponent(run.id)}`);
            list = list.filter((x) => x.id !== run.id);
            inkFeedback("已淘汰移入回收站", { tone: "muted" });
            onMutated?.();
            renderCols();
          } catch (err) {
            toast(err?.message || "淘汰失败");
          }
        },
      }, "🗑 淘汰");

      const copyBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "复制图片",
        onClick: async () => {
          try {
            await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
            inkFeedback("已复制图片", { icon: "copy" });
          } catch (err) {
            toast(err?.message || "复制失败");
          }
        },
      }, "📋");

      const col = el("div", { class: "wk-cmp-col" + (run.starred ? " is-winner" : "") },
        el("div", { class: "wk-cmp-col-head" },
          el("span", { class: "wk-cmp-badge" }, String.fromCharCode(65 + idx)),
          el("strong", { class: "wk-cmp-title", title: run.title || "" }, run.title || "未命名作品"),
          el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } },
            [shortModel(run.modelLabel || run.model), im.width && im.height ? `${im.width}×${im.height}` : ""].filter(Boolean).join(" · ")
          )
        ),
        viewport,
        el("div", { class: "wk-cmp-col-foot" },
          starBtn,
          copyBtn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "全屏查看原图",
            onClick: () => openMediaLightbox({
              items: list.map((r) => {
                const i0 = (r.images || []).find((x) => x.status === "done" && x.path);
                return { path: i0?.path || "", title: r.title || "对比原图", imageId: i0?.id || "", runId: r.id };
              }).filter((x) => x.path),
              index: idx,
              title: "并排对比原图",
            }),
          }, "⛶"),
          onOpenDetail ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => { closeModal(); onOpenDetail(run.id); },
          }, "配方") : null,
          dropBtn
        )
      );
      grid.appendChild(col);
    });
    applyTransformAll();
  };

  const toolbar = el("div", { class: "wk-cmp-toolbar" },
    el("span", { class: "muted", style: { fontSize: "12px" } }, "双击图片或点击倍率可同步缩放全部候选，拖拽可同步平移对比细节："),
    el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
      ...[
        [1, "适应"],
        [1.5, "150%"],
        [2, "200%"],
      ].map(([z, lbl]) => {
        const b = el("button", {
          type: "button",
          class: "pill-btn" + (z === 1 ? " is-active" : ""),
          onClick: () => setZoom(z),
        }, lbl);
        zoomBtns.set(z, b);
        return b;
      })
    )
  );

  renderCols();
  const wrap = el("div", { class: "wk-cmp-wrap" }, toolbar, grid);
  showModal(`⚖ 多图并排对比挑图 (${list.length} 组)`, wrap, [
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "完成对比"),
  ], { className: "modal-wk-compare" });
}
