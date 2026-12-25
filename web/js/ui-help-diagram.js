// Fullscreen Lightbox viewer for real-time annotated UI screenshots (#857).
import { el } from "./api.js";

/**
 * Opens a crisp warm-paper fullscreen lightbox to inspect high-resolution
 * real annotated screenshots, with keyboard ArrowLeft / ArrowRight / Esc support.
 */
export function openDiagramLightbox(items = [], startIndex = 0) {
  const valid = Array.isArray(items)
    ? items.filter((it) => it && (it.fullDataUrl || it.cardDataUrl || it.dataUrl))
    : [];
  if (!valid.length) return;
  let idx = Math.max(0, Math.min(valid.length - 1, Number(startIndex) || 0));

  const imgEl = el("img", { class: "agp-diag-lb-img", alt: "真实界面手绘标注截图" });
  const titleEl = el("strong", { class: "agp-diag-lb-title" });
  const metaEl = el("span", { class: "agp-diag-lb-meta" });
  const prevBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => { idx = (idx - 1 + valid.length) % valid.length; sync(); },
  }, "← 上一步");
  const nextBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => { idx = (idx + 1) % valid.length; sync(); },
  }, "下一步 →");

  const cleanup = () => {
    window.removeEventListener("keydown", onKey, true);
    if (overlay.isConnected) overlay.remove();
  };
  const onKey = (ev) => {
    if (ev.key === "Escape") { ev.preventDefault(); cleanup(); }
    else if (ev.key === "ArrowLeft" && valid.length > 1) { ev.preventDefault(); idx = (idx - 1 + valid.length) % valid.length; sync(); }
    else if (ev.key === "ArrowRight" && valid.length > 1) { ev.preventDefault(); idx = (idx + 1) % valid.length; sync(); }
  };

  const closeBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: cleanup,
  }, "✕ 关闭");

  const overlay = el("div", {
    class: "agp-diag-lb-backdrop",
    onClick: (ev) => { if (ev.target === overlay) cleanup(); },
  },
    el("div", { class: "agp-diag-lb-box" },
      el("div", { class: "agp-diag-lb-head" },
        el("div", { class: "agp-diag-lb-head-text" }, titleEl, metaEl),
        el("div", { class: "agp-diag-lb-head-acts" },
          valid.length > 1 ? prevBtn : null,
          valid.length > 1 ? nextBtn : null,
          closeBtn
        )
      ),
      el("div", { class: "agp-diag-lb-body" }, imgEl)
    )
  );

  const sync = () => {
    const cur = valid[idx];
    imgEl.src = cur.fullDataUrl || cur.cardDataUrl || cur.dataUrl || "";
    titleEl.textContent = cur.title || `步骤 ${idx + 1}`;
    metaEl.textContent = valid.length > 1
      ? `第 ${idx + 1} / ${valid.length} 张真实界面截图 · 按 ← → 切换`
      : "真实界面手绘标注截图";
  };
  sync();

  window.addEventListener("keydown", onKey, true);
  document.body.appendChild(overlay);
}
