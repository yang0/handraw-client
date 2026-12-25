// Smart Stack grouping & Storyboard Viewer for Works (#872):
// Collapses scattered single-image runs from the same Canvas / Article / Series project
// into one layered stack card so 59-frame storyboards don't flood the Works grid.
import { api, clear, closeModal, el, localImg, showModal, toast } from "../api.js";
import { openBatchExportPopover } from "../image-context-menu.js";
import { openMediaLightbox } from "../lightbox.js";
import { openPickCollectionModal } from "./works-org.js";

function parseMetaSafe(run) {
  try {
    return typeof run?.meta === "string" ? JSON.parse(run.meta || "{}") : (run?.meta || {});
  } catch {
    return {};
  }
}

export function cleanWorkTitleForStack(raw) {
  let s = String(raw || "").trim();
  for (const pfx of ["封面主标题：", "画面主标题：", "主标题：", "画面：", "提示词："]) {
    if (s.startsWith(pfx)) s = s.slice(pfx.length).trim();
  }
  s = s.replace(/^[「『“"【\[]+/, "").replace(/[」』”"】\]]+$/, "").trim();
  return s;
}

function resolveSourceDoc(run, meta) {
  const raw = meta?.sourceDoc;
  if (raw && typeof raw === "object" && (raw.kind === "canvas" || raw.kind === "article")) {
    if (raw.docId || raw.file) return raw;
  }
  if (run.mode === "canvas" && String(run.groupId || "").trim()) {
    return { kind: "canvas", docId: String(run.groupId).trim(), title: "" };
  }
  return null;
}

export function groupRunsIntoStacks(runs = []) {
  const titleCounts = new Map();
  const parsed = runs.map((run) => {
    const meta = parseMetaSafe(run);
    const sourceDoc = resolveSourceDoc(run, meta);
    const normTitle = cleanWorkTitleForStack(run.title || "").toLowerCase();
    if (!sourceDoc && (run.mode === "canvas" || run.mode === "article" || run.mode === "series") && normTitle.length >= 3) {
      const tk = `${run.mode}:${normTitle}`;
      titleCounts.set(tk, (titleCounts.get(tk) || 0) + 1);
    }
    return { run, meta, sourceDoc, normTitle };
  });

  const bucketMap = new Map();
  const order = [];
  for (const row of parsed) {
    const { run, sourceDoc, normTitle } = row;
    let key = `run:${run.id}`;
    let stackTitle = cleanWorkTitleForStack(run.title) || "未命名作品";
    if (sourceDoc) {
      key = `${sourceDoc.kind}:${sourceDoc.docId || sourceDoc.file}`;
      if (sourceDoc.title) stackTitle = cleanWorkTitleForStack(sourceDoc.title);
    } else if ((run.mode === "canvas" || run.mode === "article" || run.mode === "series") && normTitle.length >= 3) {
      const tk = `${run.mode}:${normTitle}`;
      if ((titleCounts.get(tk) || 0) >= 2) {
        key = `title:${tk}`;
      }
    }
    let st = bucketMap.get(key);
    if (!st) {
      st = {
        key,
        title: stackTitle,
        mode: run.mode || "single",
        sourceDoc,
        runs: [],
        images: [],
        latestAt: run.createdAt || "",
        starredCount: 0,
        publishedCount: 0,
      };
      bucketMap.set(key, st);
      order.push(st);
    }
    st.runs.push(run);
    if (run.starred) st.starredCount++;
    if (run.publishedWorkId) st.publishedCount++;
    if ((run.createdAt || "") > st.latestAt) st.latestAt = run.createdAt || "";
    const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
    for (const im of doneImgs) {
      st.images.push({ run, im });
    }
  }

  return order.map((st) => ({
    ...st,
    totalImages: st.images.length,
    coverRun: st.runs[0],
    isStack: st.runs.length > 1,
  }));
}

export function openStackViewerModal({
  stack,
  ctx,
  facets = {},
  imgRev = 0,
  onChanged = null,
  onOpenRun = null,
  onCompare = null,
} = {}) {
  if (!stack || !stack.runs?.length) return;
  const runIds = stack.runs.map((r) => r.id);
  const allEntries = stack.images || [];
  const srcDoc = stack.sourceDoc;

  const grid = el("div", { class: "wk-stack-modal-grid" });
  allEntries.forEach(({ run, im }, idx) => {
    const baseSrc = localImg(im.thumb || im.path, 480);
    const src = imgRev ? `${baseSrc}${baseSrc.includes("?") ? "&" : "?"}v=${imgRev}` : baseSrc;
    const tile = el("div", {
      class: "wk-stack-tile",
      onClick: () => {
        if (typeof onOpenRun === "function") {
          closeModal();
          onOpenRun(run.id, { runIds, index: stack.runs.findIndex((x) => x.id === run.id) });
        } else {
          openMediaLightbox({
            items: allEntries.map((e, i) => ({
              path: e.im.path,
              title: `${stack.title} · P${i + 1}`,
              imageId: e.im.id,
              runId: e.run.id,
            })),
            index: idx,
            title: stack.title,
          });
        }
      },
    },
      el("span", { class: "wk-stack-tile-idx" }, `P${idx + 1}`),
      run.starred ? el("span", { class: "wk-stack-tile-star" }, "★") : null,
      el("img", { src, alt: im.theme || run.title || "", loading: "lazy" }),
      el("div", { class: "wk-stack-tile-cap" }, cleanWorkTitleForStack(im.theme || run.title || `第 ${idx + 1} 张`))
    );
    grid.appendChild(tile);
  });

  const exportBtnLabel = `📤 整套批量导出 (${allEntries.length}张)`;
  const exportBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    title: "批量导出整套图片（导出原图到文件夹、存到下载目录或打包 ZIP）",
    disabled: !allEntries.length,
    onClick: () => {
      if (!allEntries.length) return toast("暂无可导出的成品图片");
      openBatchExportPopover(exportBtn, {
        items: allEntries.map((entry, i) => ({
          imageId: entry.im.id,
          path: entry.im.path,
          title: cleanWorkTitleForStack(entry.im.theme || entry.im.title || entry.run.title || `${stack.title}_${i + 1}`),
          group: cleanWorkTitleForStack(entry.run.title) || stack.title || "未命名作品",
        })),
        runIds,
        count: allEntries.length,
        title: stack.title || "系列作品导出",
        allowGroupByWork: stack.runs.length > 1,
        defaultGroupByWork: stack.runs.length > 1,
        onBusyChange: (busy) => {
          exportBtn.disabled = busy;
          exportBtn.textContent = busy ? "导出中…" : exportBtnLabel;
        },
      });
    },
  }, exportBtnLabel);

  const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
    srcDoc ? el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        closeModal();
        if (srcDoc.kind === "article") {
          if (srcDoc.file) ctx.go("article", { openVaultFile: srcDoc.file });
          else ctx.go("article", { docId: srcDoc.docId || "" });
        } else {
          ctx.go("canvas", { docId: srcDoc.docId || "" });
        }
      },
    }, srcDoc.kind === "article" ? "↗ 打开原文章" : "↗ 打开原画布") : null,
    stack.runs.length >= 2 && onCompare ? el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        closeModal();
        onCompare(stack.runs.slice(0, 4));
      },
    }, `⚖ 前 ${Math.min(4, stack.runs.length)} 张并排对比`) : null,
    el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => openPickCollectionModal({
        collections: facets.collections || [],
        runIds,
        suggestedName: stack.title,
        stacked: true,
        onDone: async () => { await onChanged?.(); },
      }),
    }, "📁 整套入作品集"),
    el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        const refs = allEntries.slice(0, 18).map((e) => ({ runId: e.run.id, imageId: e.im.id }));
        if (!refs.length) return toast("暂无可用成图");
        try {
          const res = await api("POST", "/api/posts", {
            platform: "xiaohongshu",
            title: stack.title.slice(0, 20),
            images: refs,
          });
          if (res?.post?.id) {
            closeModal();
            ctx.go("works", { openPost: res.post.id });
          }
        } catch (err) { toast(err?.message || "创建笔记失败"); }
      },
    }, "📝 整套做笔记"),
    exportBtn
  );

  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, `该项目共 ${stack.runs.length} 组任务 · ${allEntries.length} 张成图（点击任意图片查看配方与连翻）`),
      actions
    ),
    grid
  );
  showModal(`📚 ${stack.title}`, body, [
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"),
  ], { className: "modal-wk-stack" });
}
