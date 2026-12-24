import { api, bindIntentPrefetch, bindLocalImgFallback, bindRemoteImgRetry, canSoftRefreshView, clear, closeModal, copyText, el, getCachedApi, inkFeedback, localImg, localRawImg, onEvent, openURL, prefetchApi, pulseAnchor, remoteThumb, showModal, toast, toWebp } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { isLoggedIn } from "../auth-gate.js";
import { categoryDefaultPrice, createAutoShareTargetRibbon, createSectionAutoShareToggle, getAutoShareSnapshot } from "../autoshare.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";
import { drawPosts, openPostEditor } from "./posts.js";
import { openSaveToAssetKitModal } from "./asset-kits.js";

const state = {
  tab: "local", // local | posts | history | collections
  q: "",
  mode: "",
  starred: false,
  published: "",
  collectionBucket: "all",
  imgRev: 0,
};

function versionedLocalImg(path, rev = state.imgRev, width = 960) {
  const base = localImg(path, width);
  if (!rev || base.startsWith("data:")) return base;
  return `${base}${base.includes("?") ? "&" : "?"}v=${rev}`;
}

export async function renderWorks(root, ctx, params = {}) {
  if (params.tab) state.tab = params.tab;
  clear(root);
  if (params.openPost) {
    state.tab = "posts";
    return openPostEditor(root, ctx, params.openPost, () => renderWorks(root, ctx));
  }

  const tabBar = el("div", { class: "tabs" });
  [
    ["local", "本地作品库"],
    ["posts", "笔记"],
    ["history", "网站生图历史"],
    ["collections", "网站收藏"],
  ].forEach(([k, label]) => {
    const btn = el("button", {
      type: "button",
      class: "tab" + (state.tab === k ? " active" : ""),
      onClick: () => { state.tab = k; renderWorks(root, ctx); },
    }, label);
    bindIntentPrefetch(btn, () => {
      if (k === "local") {
        void prefetchApi("/api/works?q=&mode=&starred=&published=&hasImages=1&limit=60");
      } else if (k === "history" && isLoggedIn()) {
        void prefetchApi("/api/site/history");
      } else if (k === "collections" && isLoggedIn()) {
        void prefetchApi("/api/site/collections?bucket=all&limit=36&offset=0");
      }
    });
    tabBar.appendChild(btn);
  });

  const sizeSwitcher = createCardSizeSwitcher({
    storageKey: "handraw_works_size",
    host: root,
  });

  const autoShareToggle = state.tab === "local"
    ? createSectionAutoShareToggle({
        kind: "work",
        label: "自动发布",
      })
    : null;

  root.appendChild(el("div", { class: "page-head" },
    el("div", { class: "row" },
      el("h1", { class: "page-title" }, "作品中心"),
      tabBar
    ),
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
      autoShareToggle ? autoShareToggle.el : null,
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create") }, "+ 新建创作"),
      sizeSwitcher.el
    )
  ));
  root.appendChild(el("div", { class: "asset-role-hint" },
    el("span", null, "📁 自动归档本机每次生成的原片与配方历史 · 想跨平台采集外部参考图或拆解社区配方？"),
    el("button", {
      type: "button",
      class: "btn-link asset-role-jump",
      onClick: () => ctx.go("inspirations"),
    }, "前往灵感库 →")
  ));

  const stage = el("div");
  root.appendChild(stage);

  async function draw() {
    clear(stage);
    if (state.tab === "local") await drawLocal(stage, ctx, root);
    else if (state.tab === "posts") await drawPosts(stage, ctx, (id) => renderWorks(root, ctx, { openPost: id }));
    else if (state.tab === "history") await drawSiteHistory(stage, ctx);
    else await drawSiteCollections(stage, ctx);
  }

  await draw();
  if (params.openRun) openRunDetail(params.openRun, ctx, draw);
}

async function drawLocal(stage, ctx, root) {
  const searchIn = el("input", { class: "input", type: "search", value: state.q, placeholder: "搜标题、主题、提示词…", style: { maxWidth: "240px" } });
  const modeSel = el("select", { class: "select select-sm" },
    el("option", { value: "" }, "全部类型"),
    ...[["quick", "快门"], ["single", "单图"], ["series", "系列"], ["article", "文章配图"], ["canvas", "画布"]].map(([v, l]) => el("option", { value: v, selected: state.mode === v }, l))
  );
  const pubSel = el("select", { class: "select select-sm" },
    el("option", { value: "" }, "发布状态"),
    el("option", { value: "1", selected: state.published === "1" }, "已发布到网站"),
    el("option", { value: "0", selected: state.published === "0" }, "仅保存在本地")
  );
  const starBtn = el("button", {
    type: "button",
    class: "pill-btn" + (state.starred ? " pill-accent" : ""),
    onClick: () => { state.starred = !state.starred; loadGrid(); starBtn.className = "pill-btn" + (state.starred ? " pill-accent" : ""); },
  }, "★ 只看星标");

  let selectMode = false;
  const selectedIds = new Set();
  let currentItems = [];

  const selectAllBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    hidden: true,
    onClick: () => {
      if (selectedIds.size === currentItems.length && currentItems.length > 0) {
        selectedIds.clear();
      } else {
        currentItems.forEach((r) => selectedIds.add(r.id));
      }
      renderCards();
      syncBulkBar();
    },
  }, "全选当前页");

  const bulkDelBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-danger",
    hidden: true,
    onClick: () => {
      const ids = Array.from(selectedIds);
      if (!ids.length) return;
      showModal("批量删除本地作品", el("p", null, `确定将选中的 ${ids.length} 条生图历史移至 .trash 回收站？`), [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: async () => {
            closeModal();
            try {
              const deletedIds = [...ids];
              const r = await api("POST", "/api/works/batch-delete", { ids: deletedIds });
              selectedIds.clear();
              selectMode = false;
              syncBulkBar();
              toast(`已将 ${r.deleted ?? deletedIds.length} 条记录移至 .trash 回收站`, {
                duration: 5500,
                actionLabel: "撤销恢复",
                onAction: async () => {
                  try {
                    await api("POST", "/api/works/restore", { ids: deletedIds });
                    toast(`✓ 已恢复 ${deletedIds.length} 条作品记录`);
                    await loadGrid();
                  } catch (re) {
                    toast(re?.message || "恢复失败");
                  }
                },
              });
              await loadGrid();
            } catch (e) { toast(e.message || "删除失败"); }
          },
        }, `确认删除 (${ids.length})`),
      ]);
    },
  }, "🗑 批量删除");

  const batchToggleBtn = el("button", {
    type: "button",
    class: "pill-btn",
    onClick: () => {
      selectMode = !selectMode;
      if (!selectMode) selectedIds.clear();
      syncBulkBar();
      renderCards();
    },
  }, "☑ 批量删除");

  function syncBulkBar() {
    batchToggleBtn.className = "pill-btn" + (selectMode ? " pill-accent" : "");
    batchToggleBtn.textContent = selectMode ? "完成管理" : "☑ 批量删除";
    selectAllBtn.hidden = !selectMode || !currentItems.length;
    selectAllBtn.textContent = selectedIds.size === currentItems.length && currentItems.length > 0 ? "取消全选" : "全选当前页";
    bulkDelBtn.hidden = !selectMode;
    bulkDelBtn.disabled = selectedIds.size === 0;
    bulkDelBtn.textContent = selectedIds.size ? `🗑 删除选中 (${selectedIds.size})` : "🗑 删除选中";
  }

  let timer = null;
  searchIn.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(() => { state.q = searchIn.value; loadGrid(); }, 180); });
  modeSel.addEventListener("change", () => { state.mode = modeSel.value; loadGrid(); });
  pubSel.addEventListener("change", () => { state.published = pubSel.value; loadGrid(); });

  const openTrashBtn = el("button", {
    type: "button",
    class: "pill-btn",
    title: "在系统文件管理器中打开本地 .trash 回收站文件夹",
    onClick: async () => {
      try {
        const res = await api("POST", "/api/works/open-trash", {});
        if (res?.opened === false && res?.path) {
          toast(`回收站目录：${res.path}`);
        } else {
          pulseAnchor();
        }
      } catch (e) {
        toast(e?.message || "打开回收站目录失败");
      }
    },
  }, "🗂 回收站");

  const filterBar = el("div", { class: "row", style: { marginBottom: "14px", flexWrap: "wrap", gap: "8px" } },
    searchIn, modeSel, pubSel, starBtn, batchToggleBtn, openTrashBtn, selectAllBtn, bulkDelBtn
  );
  const autoPubBannerHost = el("div");
  const grid = masonry();
  stage.appendChild(filterBar);
  stage.appendChild(autoPubBannerHost);
  stage.appendChild(grid);

  function renderCards() {
    clear(grid);
    if (!currentItems.length) {
      grid.appendChild(el("div", { class: "card muted", style: { gridColumn: "1 / -1" } }, "当前筛选下暂无本地作品。所有生成的图片默认均保存于本地目录。"));
      return;
    }
    currentItems.forEach((run) => {
      const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
      const im = doneImgs[0];
      const src = versionedLocalImg(im.thumb || im.path, state.imgRev, 480);
      const fallbackSrc = im.thumb && im.path && im.thumb !== im.path ? versionedLocalImg(im.path, state.imgRev, 480) : "";
      let runMeta = {};
      try { runMeta = typeof run.meta === "string" ? JSON.parse(run.meta) : (run.meta || {}); } catch {}
      const isDirectCard = Boolean(runMeta.directPrompt);
      const isSelected = selectedIds.has(run.id);

      let armed = false;
      let armTimer = null;
      const quickDelBtn = el("button", {
        type: "button",
        class: "work-card-del",
        title: "删除此生图记录（移入回收站）",
        "aria-label": `删除 ${run.title || "未命名作品"}`,
        onClick: async (e) => {
          e.stopPropagation();
          if (!armed) {
            armed = true;
            quickDelBtn.textContent = "确认删除?";
            quickDelBtn.classList.add("is-armed");
            clearTimeout(armTimer);
            armTimer = setTimeout(() => {
              armed = false;
              quickDelBtn.textContent = "🗑";
              quickDelBtn.classList.remove("is-armed");
            }, 3200);
            return;
          }
          clearTimeout(armTimer);
          try {
            const deletedId = run.id;
            await api("DELETE", `/api/works/${encodeURIComponent(deletedId)}`);
            selectedIds.delete(deletedId);
            toast("已移至 .trash 回收站", {
              duration: 5500,
              actionLabel: "撤销恢复",
              onAction: async () => {
                try {
                  await api("POST", "/api/works/restore", { ids: [deletedId] });
                  toast("✓ 已从回收站恢复作品");
                  await loadGrid();
                } catch (re) {
                  toast(re?.message || "恢复失败");
                }
              },
            });
            await loadGrid();
          } catch (err) { toast(err.message || "删除失败"); }
        },
      }, "🗑");

      const selectCheck = selectMode
        ? el("span", { class: "work-card-check" + (isSelected ? " is-checked" : "") }, isSelected ? "✓" : "")
        : null;

      grid.appendChild(el("div", {
        class: "style-card work-local-card" + (selectMode ? " is-select-mode" : "") + (isSelected ? " is-selected" : ""),
        onClick: () => {
          if (selectMode) {
            if (selectedIds.has(run.id)) selectedIds.delete(run.id);
            else selectedIds.add(run.id);
            renderCards();
            syncBulkBar();
            return;
          }
          openRunDetail(run.id, ctx, loadGrid);
        },
      },
        selectCheck,
        !selectMode ? quickDelBtn : null,
        bindLocalImgFallback(
          el("img", { class: "style-thumb", src, alt: run.title || "", loading: "lazy" }),
          { fallbackSrc }
        ),
        el("div", { class: "style-body" },
          el("div", { class: "row", style: { justifyContent: "space-between" } },
            isDirectCard
              ? el("span", { class: "badge badge-direct" }, "⚡ 直出")
              : el("span", { class: "badge" }, run.mode || "single"),
            run.publishedWorkId ? el("span", { class: "badge badge-ok" }, "已发布") : el("span", { class: "muted" }, "仅本地")
          ),
          el("div", { class: "style-name" }, (run.starred ? "★ " : "") + (run.title || "未命名作品")),
          el("div", { class: "muted" }, `${run.modelLabel || run.model} · ${doneImgs.length} 张`)
        )
      ));
    });
  }

  async function loadGrid() {
    const qs = new URLSearchParams({
      q: state.q,
      mode: state.mode,
      starred: state.starred ? "1" : "",
      published: state.published,
      hasImages: "1",
      limit: "60",
    });
    const res = await api("GET", `/api/works?${qs.toString()}`).catch(() => ({ items: [] }));
    currentItems = (res.items || []).filter((run) => (run.images || []).some((i) => i.status === "done" && i.path));
    const visibleIds = new Set(currentItems.map((r) => r.id));
    Array.from(selectedIds).forEach((id) => { if (!visibleIds.has(id)) selectedIds.delete(id); });
    syncBulkBar();
    clear(autoPubBannerHost);
    try {
      const snap = getAutoShareSnapshot?.() || {};
      const tipDismissed = localStorage.getItem("handraw_autopub_tip_dismissed") === "1";
      if (!tipDismissed && isLoggedIn() && currentItems.length >= 2 && !snap.enabled) {
        autoPubBannerHost.appendChild(el("div", { class: "works-autopub-tip" },
          el("span", null, "💡 你已在本机积累多幅作品：开启右上角「自动发布」，每次生图可自动分享到社区赚取创作积分（可随时关闭）。"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              try { localStorage.setItem("handraw_autopub_tip_dismissed", "1"); } catch {}
              clear(autoPubBannerHost);
            },
          }, "知道了")
        ));
      }
    } catch {}
    renderCards();
  }

  const unsub = onEvent((msg) => {
    if (!root.isConnected || state.tab !== "local") {
      unsub();
      return;
    }
    if (msg.type === "work_updated") {
      state.imgRev = Date.now();
      loadGrid();
      return;
    }
    if (msg.type === "job" || msg.type === "run" || msg.type === "work_published") loadGrid();
  });

  await loadGrid();
}

function parseRunRecipe(run) {
  let rec = {};
  try {
    rec = typeof run?.recipe === "string" ? JSON.parse(run.recipe) : (run?.recipe || {});
  } catch {
    rec = {};
  }
  const uniq = (arr) => Array.from(new Set(arr.map((x) => String(x || "").trim()).filter(Boolean)));
  const styleIds = uniq([
    ...(Array.isArray(rec.styleIds) ? rec.styleIds : []),
    rec.style,
    rec.style1,
    rec.style2,
  ]);
  const layoutId = String(rec.layoutId || rec.layout || "").trim();
  const colors = uniq([...(Array.isArray(rec.colors) ? rec.colors : []), rec.color]);
  const tones = uniq([...(Array.isArray(rec.tones) ? rec.tones : []), rec.tone]);
  const mood = String(rec.mood || "").trim();
  const ratio = String(rec.ratio || "").trim();
  const mode = String(rec.mode || run?.mode || "").trim();
  const quality = String(rec.quality || rec.resolution || "").trim();
  const shootType = String(rec.shootType || "").trim();
  const sc021Type = String(rec.sc021Type || "").trim();
  const comicNarration = Boolean(rec.comicNarration);
  const comicBubble = Boolean(rec.comicBubble);
  const count = Number(rec.count || 0) || 0;
  return { raw: rec, styleIds, layoutId, colors, tones, mood, ratio, mode, quality, shootType, sc021Type, comicNarration, comicBubble, count };
}

function extractExpandedPrompts(run, doneImages) {
  const perImage = [];
  (doneImages || []).forEach((im, idx) => {
    const p = String(im?.prompt || "").trim();
    if (p) perImage.push({ label: `图 #${idx + 1}`, prompt: p, theme: String(im?.theme || "").trim() });
  });
  const zh = String(run?.promptZh || "").trim();
  const en = String(run?.promptEn || "").trim();
  const distinctPerImage = new Set(perImage.map((x) => x.prompt));
  const defaultPrompt = perImage[0]?.prompt || zh || en || "";
  return {
    perImage,
    hasMultiImagePrompts: distinctPerImage.size > 1,
    zh,
    en,
    defaultPrompt,
  };
}

function modeLabel(mode) {
  const m = {
    quick: "快门",
    single: "单图",
    series: "系列",
    article: "文章配图",
    canvas: "画布",
    poster: "海报",
    edit: "局部改图",
    "graphic-text": "图文模式",
    "pure-image": "纯图模式",
  };
  return m[mode] || mode;
}

function formatRecipeItemLabel(item) {
  if (!item) return "";
  if (typeof item === "string") return item;
  const id = String(item.id || "").trim();
  const name = String(item.name || "").trim();
  if (id && name && id.toLowerCase() !== name.toLowerCase()) return `${id} · ${name}`;
  return id || name;
}

async function openRunDetail(runId, ctx, onChanged) {
  let detail;
  try {
    detail = await api("GET", `/api/works/${encodeURIComponent(runId)}`);
  } catch (e) {
    toast(e.message);
    return;
  }
  const run = detail.run;
  const versions = detail.versions || [];
  let doneImages = (run.images || []).filter((i) => i.status === "done" && i.path);
  const doneVersions = versions.filter((v) => v.id === run.id || v.status === "done");
  const fallbackRec = parseRunRecipe(run);
  const rr = detail.resolvedRecipe || {};
  const styleLabels = Array.isArray(rr.styles) && rr.styles.length
    ? rr.styles.map(formatRecipeItemLabel).filter(Boolean)
    : fallbackRec.styleIds;
  const layoutLabel = rr.layout ? formatRecipeItemLabel(rr.layout) : (rr.layoutId || fallbackRec.layoutId);
  const colorLabels = Array.isArray(rr.colorItems) && rr.colorItems.length
    ? rr.colorItems.map(formatRecipeItemLabel).filter(Boolean)
    : (Array.isArray(rr.colors) && rr.colors.length ? rr.colors : fallbackRec.colors);
  const toneLabels = Array.isArray(rr.toneItems) && rr.toneItems.length
    ? rr.toneItems.map(formatRecipeItemLabel).filter(Boolean)
    : (Array.isArray(rr.tones) && rr.tones.length ? rr.tones : fallbackRec.tones);
  const parsedRec = {
    raw: {
      ...fallbackRec.raw,
      styleIds: (Array.isArray(rr.styleIds) && rr.styleIds.length ? rr.styleIds : fallbackRec.styleIds),
      layoutId: rr.layoutId || fallbackRec.layoutId || "",
      colors: (Array.isArray(rr.colors) && rr.colors.length ? rr.colors : fallbackRec.colors),
      tones: (Array.isArray(rr.tones) && rr.tones.length ? rr.tones : fallbackRec.tones),
      mood: rr.mood || fallbackRec.mood || "",
      ratio: rr.ratio || fallbackRec.ratio || "",
      mode: rr.mode || fallbackRec.mode || "",
      resolution: rr.resolution || "",
      quality: rr.quality || fallbackRec.quality || "",
    },
    styleIds: (Array.isArray(rr.styleIds) && rr.styleIds.length ? rr.styleIds : fallbackRec.styleIds),
    styleLabels,
    layoutId: rr.layoutId || fallbackRec.layoutId || "",
    layoutLabel,
    colors: (Array.isArray(rr.colors) && rr.colors.length ? rr.colors : fallbackRec.colors),
    colorLabels,
    tones: (Array.isArray(rr.tones) && rr.tones.length ? rr.tones : fallbackRec.tones),
    toneLabels,
    mood: rr.mood || fallbackRec.mood || "",
    ratio: rr.ratio || fallbackRec.ratio || "",
    mode: rr.mode || fallbackRec.mode || "",
    resolution: rr.resolution || "",
    quality: rr.quality || fallbackRec.quality || "",
    text: rr.text || "",
    extra: rr.extra || "",
    redraw: Boolean(rr.redraw),
    shootType: rr.shootType || fallbackRec.shootType || "",
    sc021Type: rr.sc021Type || fallbackRec.sc021Type || "",
    comicNarration: Boolean(rr.comicNarration || fallbackRec.comicNarration),
    comicBubble: Boolean(rr.comicBubble || fallbackRec.comicBubble),
  };
  const expandedInfo = extractExpandedPrompts(run, doneImages);
  const originalReqText = String(run.originalRequest || "").trim();
  const isDirectPrompt = Boolean(detail.isDirectPrompt);
  const runMetaObj = (() => {
    try {
      return typeof run.meta === "string" ? JSON.parse(run.meta || "{}") : (run.meta || {});
    } catch { return {}; }
  })();
  const runRefs = Array.isArray(runMetaObj?.refs) ? runMetaObj.refs : [];

  const galleryLabelOf = (gid) => ({
    "ruic-poses": "姿态图鉴",
    "ruic-costumes": "衣装图鉴",
    "ruic-faces": "人像图鉴",
  }[String(gid || "")] || String(gid || "开源图鉴"));

  const renderRefDisclosure = (refs) => {
    if (!Array.isArray(refs) || !refs.length) return null;
    const rows = refs.map((rf, i) => {
      const idx = Number(rf?.index || (i + 1));
      const isGal = rf?.source === "gallery";
      const badge = isGal ? "开源图鉴引用 · 不上传图片" : "压缩去 EXIF · 云端去重秒传";
      const name = isGal
        ? `${galleryLabelOf(rf.galleryId)} · ${rf.label || rf.itemId || ""}${rf.variant ? ` (${rf.variant})` : ""}`
        : (rf?.label || `参考图 ${idx}`);
      return el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", fontSize: "12px", padding: "4px 8px", borderRadius: "6px", background: "var(--paper-soft, rgba(0,0,0,0.03))" } },
        el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `图 ${idx} · ${name}`),
        el("span", { class: "badge", style: { flexShrink: "0", fontSize: "11px" } }, badge)
      );
    });
    return el("div", { class: "col", style: { gap: "6px", padding: "10px 12px", borderRadius: "10px", border: "1px solid var(--line)", background: "var(--bg-elevated, var(--paper))" } },
      el("strong", { style: { fontSize: "12.5px" } }, `🖼 将随本次发布一并公开的参考图（共 ${refs.length} 张）`),
      ...rows,
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "垫图生成的作品公开时须一并公开所用参考图，以便买家解锁后一键做同款；若含不便公开的隐私照片，请勿发布到社区。")
    );
  };

  const encodeLocalRefs = async (refs, statusBtn) => {
    const refEncoded = {};
    if (!Array.isArray(refs) || !refs.length) return refEncoded;
    const localItems = refs.filter((rf) => rf && rf.source !== "gallery" && rf.source !== "catalog" && rf.localPath);
    for (let i = 0; i < localItems.length; i++) {
      const lp = localItems[i].localPath;
      if (statusBtn) statusBtn.textContent = `正在压缩参考图 (${i + 1}/${localItems.length})…`;
      try {
        const enc = await toWebp(localRawImg(lp), { maxEdge: 1024, quality: 0.82 });
        if (enc) refEncoded[lp] = enc;
      } catch {}
    }
    return refEncoded;
  };

  // Shared modal state
  let activeIdx = 0;
  let activeTab = "details"; // "details" | "publish"
  const publishMode = isDirectPrompt ? "inspiration" : "work"; // Strictly mutually exclusive (#118)
  const autoShareCfg = getAutoShareSnapshot().config;
  let workPrice = categoryDefaultPrice(autoShareCfg, "work");
  let inspPrice = categoryDefaultPrice(autoShareCfg, "inspiration");
  let publishedInspReceipt = run.publishedInspirationId
    ? { id: run.publishedInspirationId, url: run.publishedInspirationUrl || "", price: 0 }
    : null;
  let conflictNotice = null;
  let trashArmed = false;
  let trashTimer = null;
  const selectedIds = new Set(doneImages.slice(0, 12).map((i) => i.id));

  // ---------- LEFT STAGE: Museum-paper hero viewer + filmstrip + action dock ----------
  const stageMetaEl = el("span", { class: "wd-meta-pill" }, "");
  const zoomBtn = el("button", {
    type: "button",
    class: "wd-meta-pill",
    style: { cursor: "pointer" },
    title: "独立全屏查看高清无损原图（支持滚轮缩放、拖拽和键盘切换）",
  }, "⛶ 全屏原图");
  const versionStrip = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } });
  if (doneVersions.length > 1) {
    doneVersions.forEach((v, idx) => {
      versionStrip.appendChild(el("button", {
        type: "button",
        class: "pill-btn" + (v.id === run.id ? " pill-accent" : ""),
        style: { padding: "2px 8px", fontSize: "11.5px" },
        onClick: () => { closeModal(); openRunDetail(v.id, ctx, onChanged); },
      }, `v${idx + 1}`));
    });
  }

  const stageTop = el("div", { class: "wd-stage-top" },
    el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, stageMetaEl, versionStrip),
    zoomBtn
  );

  const heroImg = el("img", {
    class: "wd-hero-img",
    alt: run.title || "作品预览",
    title: "点击全屏查看无损原图",
    hidden: !doneImages.length,
    "data-local-fallback": "1",
  });
  const emptyHero = el("div", { class: "muted", hidden: Boolean(doneImages.length) }, "暂无已完成图片");
  const brokenRefetchBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", "data-refetch-action": "current" }, "🔄 重新拉取当前图片");
  const brokenCard = el("div", { class: "wd-broken-card", hidden: true },
    el("div", { class: "wd-broken-ico", "aria-hidden": "true" }, "🖼"),
    el("strong", null, "本地图片文件已缺失或损坏"),
    el("span", { class: "muted", style: { fontSize: "12px", textAlign: "center", maxWidth: "280px" } },
      "若该作品由网站模型生成或已发布到云端，可一键重新拉取原图到本地。"
    ),
    brokenRefetchBtn
  );
  const prevBtn = el("button", { type: "button", class: "wd-nav-btn is-prev", "aria-label": "上一张", hidden: doneImages.length <= 1 }, "‹");
  const nextBtn = el("button", { type: "button", class: "wd-nav-btn is-next", "aria-label": "下一张", hidden: doneImages.length <= 1 }, "›");
  const canvasWrap = el("div", { class: "wd-canvas-wrap" },
    heroImg,
    emptyHero,
    brokenCard
  );
  // Keep prev/next arrows in a non-scrolling positioned wrapper so zooming and
  // scrolling inside .wd-canvas-wrap never drags the arrows across the image (#510).
  const canvasFrame = el("div", { class: "wd-canvas-frame" },
    canvasWrap,
    prevBtn,
    nextBtn
  );

  heroImg.addEventListener("load", () => {
    heroImg.hidden = false;
    brokenCard.hidden = true;
    emptyHero.hidden = true;
    zoomBtn.hidden = false;
  });
  heroImg.addEventListener("error", () => {
    if (!doneImages.length) return;
    heroImg.hidden = true;
    brokenCard.hidden = false;
    zoomBtn.hidden = true;
  });

  const openFullLightbox = () => {
    if (!doneImages.length) return;
    openMediaLightbox({
      items: doneImages.map((im, i) => ({
        path: im.path,
        thumb: im.thumb || im.path,
        title: doneImages.length > 1 ? `${run.title || "作品原图"} · 第 ${i + 1} 张` : (run.title || "作品原图"),
        width: im.width || 0,
        height: im.height || 0,
        imageId: im.id || "",
        runId: run.id || "",
        version: state.imgRev || "",
      })),
      index: activeIdx,
      title: run.title || "作品原图",
      onIndexChange: (nextIdx) => {
        if (typeof nextIdx === "number" && nextIdx !== activeIdx) {
          selectImage(nextIdx);
        }
      },
    });
  };
  heroImg.addEventListener("click", openFullLightbox);
  zoomBtn.addEventListener("click", openFullLightbox);

  const filmstripEl = el("div", { class: "wd-filmstrip" });
  const copyImgBtn = el("button", { type: "button", class: "btn btn-sm" }, "📋 复制图片");
  const editImgBtn = el("button", { type: "button", class: "btn btn-sm" }, "🎨 垫图");
  const remixRecipeBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-accent-soft",
    onClick: () => {
      const curImg = doneImages[activeIdx] || doneImages[0];
      const activePrompt = String(curImg?.prompt || expandedInfo.defaultPrompt || originalReqText || run.title || "").trim();
      closeModal();
      if (isDirectPrompt) {
        ctx.go("create", {
          directPrompt: true,
          ratio: parsedRec.ratio || "",
          theme: activePrompt,
        });
      } else {
        ctx.go("create", {
          directPrompt: false,
          recipe: parsedRec.raw,
          theme: originalReqText || run.title || "",
        });
      }
    },
  }, isDirectPrompt ? "⚡ 同提示词再画" : "✨ 同配方再画");
  const exportBanner = el("div", { class: "wd-export-banner", hidden: true });
  const showExportBanner = (info) => {
    clear(exportBanner);
    const fullPath = String(info?.path || "");
    const fileName = String(info?.fileName || fullPath.split(/[\\/]/).pop() || "作品导出.zip");
    exportBanner.appendChild(el("div", { class: "wd-export-info" },
      el("strong", { style: { color: "#1e5638" } }, `✓ 已导出 ZIP：${fileName}`),
      el("span", { class: "wd-export-path mono", title: fullPath }, fullPath)
    ));
    exportBanner.appendChild(el("div", { class: "wd-export-actions" },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          try {
            await api("POST", `/api/works/${encodeURIComponent(run.id)}/reveal`, { path: fullPath });
          } catch (e) {
            toast(e.message || "打开目录失败");
          }
        },
      }, "📂 打开 ZIP 所在目录"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => toast((await copyText(fullPath)) ? "已复制 ZIP 完整路径" : "复制失败"),
      }, "📋 复制路径"),
      el("button", {
        type: "button",
        class: "wd-ico-btn",
        "aria-label": "关闭导出提示",
        onClick: () => { exportBanner.hidden = true; },
      }, "✕")
    ));
    exportBanner.hidden = false;
  };

  const refetchBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    "data-refetch-action": "all",
    title: "从云端重新拉取作品原图，修复本地损坏或缺失的图片文件",
  }, "🔄 重新拉取");

  const revealBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "打开作品原图所在目录",
    onClick: () => api("POST", `/api/works/${encodeURIComponent(run.id)}/reveal`, {}),
  }, "📂 原图目录");
  const exportBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: isDirectPrompt
      ? "打包本作品所有图片与提示词记录为 ZIP，并在文件管理器中定位"
      : "打包本作品所有图片与配方记录为 ZIP，并在文件管理器中定位",
    onClick: async () => {
      exportBtn.disabled = true;
      exportBtn.textContent = "打包中…";
      try {
        const r = await api("POST", `/api/works/${encodeURIComponent(run.id)}/export`, { format: "zip", reveal: true });
        showExportBanner(r);
      } catch (e) {
        toast(e.message || "导出失败");
      } finally {
        exportBtn.disabled = false;
        exportBtn.textContent = "📦 导出 ZIP";
      }
    },
  }, "📦 导出 ZIP");

  copyImgBtn.addEventListener("click", async () => {
    const im = doneImages[activeIdx];
    if (!im) return;
    await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
    inkFeedback("已复制图片", { icon: "copy" });
  });
  editImgBtn.addEventListener("click", () => {
    const im = doneImages[activeIdx];
    if (!im) return;
    closeModal();
    ctx.go("create", {
      directPrompt: isDirectPrompt,
      editImage: im.path,
      theme: (isDirectPrompt ? (im.prompt || expandedInfo.defaultPrompt) : originalReqText) || run.title,
    });
  });

  const extractStyleBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "以当前作品为参考图提取自建画风",
    onClick: () => {
      const im = doneImages[activeIdx] || doneImages[0];
      if (!im?.path) return;
      const pText = String(im.prompt || expandedInfo.defaultPrompt || originalReqText || "").trim();
      openStyleEditorModal({ image: im.path, prompt: pText }, null, { stacked: true });
    },
  }, "🎨 提取画风");

  const extractLayoutBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "以当前作品为参考图提取自建图型",
    onClick: () => {
      const im = doneImages[activeIdx] || doneImages[0];
      if (!im?.path) return;
      const pText = String(im.prompt || expandedInfo.defaultPrompt || originalReqText || "").trim();
      openLayoutEditorModal({ image: im.path, prompt: pText }, null, { stacked: true });
    },
  }, "📐 提取图型");

  const stageDock = el("div", { class: "wd-dock" },
    el("div", { class: "wd-dock-group" },
      copyImgBtn,
      editImgBtn,
      remixRecipeBtn,
      extractStyleBtn,
      extractLayoutBtn
    ),
    el("div", { class: "wd-dock-group" }, refetchBtn, revealBtn, exportBtn)
  );
  const syncImageActionVisibility = () => {
    const hasImgs = doneImages.length > 0;
    copyImgBtn.hidden = !hasImgs;
    editImgBtn.hidden = !hasImgs;
    extractStyleBtn.hidden = !hasImgs;
    extractLayoutBtn.hidden = !hasImgs;
    prevBtn.hidden = doneImages.length <= 1;
    nextBtn.hidden = doneImages.length <= 1;
    filmstripEl.hidden = doneImages.length <= 1;
  };
  syncImageActionVisibility();

  const stageCol = el("div", { class: "wd-stage" },
    stageTop,
    canvasFrame,
    filmstripEl,
    exportBanner,
    stageDock
  );

  // ---------- RIGHT INSPECTOR: Inline title + icon actions + 2 focused tabs ----------
  let lastSavedTitle = run.title || "";
  const titleIn = el("input", {
    class: "wd-title-input",
    value: lastSavedTitle,
    placeholder: "未命名作品（点击编辑标题）",
    maxlength: 60,
    "aria-label": "作品标题",
  });
  const saveHint = el("span", { class: "wd-save-hint", hidden: true }, "✓ 已保存");
  const commitTitle = async () => {
    const next = titleIn.value.trim();
    if (!next || next === lastSavedTitle) {
      if (!next) titleIn.value = lastSavedTitle;
      return;
    }
    try {
      await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, { title: next });
      lastSavedTitle = next;
      run.title = next;
      saveHint.hidden = false;
      setTimeout(() => { saveHint.hidden = true; }, 1600);
      onChanged?.();
    } catch (e) {
      toast(e.message || "保存标题失败");
    }
  };
  titleIn.addEventListener("blur", commitTitle);
  titleIn.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); titleIn.blur(); }
  });

  const starBtn = el("button", {
    type: "button",
    class: "wd-ico-btn" + (run.starred ? " is-starred" : ""),
    title: run.starred ? "取消标星收藏" : "标星收藏",
    onClick: async () => {
      const next = !run.starred;
      await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, { starred: next });
      run.starred = next;
      starBtn.textContent = next ? "★" : "☆";
      starBtn.classList.toggle("is-starred", next);
      starBtn.title = next ? "取消标星收藏" : "标星收藏";
      if (next) inkFeedback("已标星", { icon: "star", tone: "seal" });
      else pulseAnchor(null, "muted");
      onChanged?.();
    },
  }, run.starred ? "★" : "☆");

  const saveInspBtn = el("button", {
    type: "button",
    class: "wd-ico-btn",
    title: "暂存到本地灵感库",
    onClick: async () => {
      const activeImg = doneImages[activeIdx] || doneImages[0];
      const activePrompt = String(activeImg?.prompt || expandedInfo.defaultPrompt || originalReqText || run.title || "").trim();
      try {
        const res = await api("POST", "/api/inspirations", {
          title: titleIn.value.trim() || run.title || "我的创作灵感",
          imagePath: activeImg?.path || "",
          prompt: activePrompt,
          promptZh: isDirectPrompt ? "" : (expandedInfo.zh || ""),
          source: "local",
          runId: run.id,
          recipe: isDirectPrompt ? {} : parsedRec.raw,
          suggestedStyle: isDirectPrompt ? "" : (parsedRec.styleIds[0] || ""),
        });
        const savedFolder = res?.item?.folder;
        inkFeedback("已存入灵感库", { icon: "heart", tone: "seal" });
      } catch (e) { toast(e.message); }
    },
  }, "💡");

  const trashBtn = el("button", {
    type: "button",
    class: "wd-ico-btn",
    title: "移入回收站",
    onClick: async () => {
      if (!trashArmed) {
        trashArmed = true;
        trashBtn.textContent = "确认删除?";
        trashBtn.classList.add("is-danger-arm");
        clearTimeout(trashTimer);
        trashTimer = setTimeout(() => {
          trashArmed = false;
          trashBtn.textContent = "🗑";
          trashBtn.classList.remove("is-danger-arm");
        }, 3500);
        return;
      }
      clearTimeout(trashTimer);
      await api("DELETE", `/api/works/${encodeURIComponent(run.id)}`);
      closeModal();
      inkFeedback("已移入回收站", { tone: "muted", icon: "none" });
      onChanged?.();
    },
  }, "🗑");

  const closeBtn = el("button", {
    type: "button",
    class: "wd-ico-btn",
    "aria-label": "关闭",
    title: "关闭 (Esc)",
    onClick: closeModal,
  }, "✕");

  const headBar = el("div", { class: "wd-head" },
    el("div", { class: "wd-title-wrap" }, titleIn, saveHint),
    el("div", { class: "wd-head-actions" },
      starBtn,
      isDirectPrompt ? saveInspBtn : null,
      el("button", {
        type: "button",
        class: "wd-ico-btn",
        title: "存为资产库（角色/道具/场景/参考图）",
        onClick: () => {
          const activeImg = doneImages[activeIdx] || doneImages[0];
          if (!activeImg?.path) { toast("暂无可保存的已完成图片"); return; }
          const activePrompt = String(activeImg?.prompt || expandedInfo.defaultPrompt || originalReqText || run.title || "").trim();
          void openSaveToAssetKitModal({
            kind: "character",
            name: (run.title || "").slice(0, 24),
            description: activePrompt.slice(0, 120),
            imagePath: activeImg.path,
            styleId: parsedRec.styleIds?.[0] || "",
          });
        },
      }, "📦"),
      el("button", {
        type: "button",
        class: "wd-ico-btn",
        title: "存为资产库提示词片段",
        onClick: () => {
          const activeImg = doneImages[activeIdx] || doneImages[0];
          const activePrompt = String(activeImg?.prompt || expandedInfo.defaultPrompt || originalReqText || run.title || "").trim();
          if (!activePrompt) { toast("该作品暂无可保存的提示词"); return; }
          void openSaveToAssetKitModal({ kind: "prompt", name: (run.title || activePrompt).slice(0, 20), description: activePrompt, category: "style_note" });
        },
      }, "📝"),
      trashBtn,
      closeBtn
    )
  );

  // Two clean tabs
  const tabDetailsBtn = el("button", { type: "button", class: "wd-tab is-active", "data-wd-tab": "details" }, "📋 详情与提示词");
  const pubStatusDot = el("span", { class: "wd-tab-dot", hidden: !(run.publishedWorkId || run.publishedInspirationId) });
  const tabPublishBtn = el("button", { type: "button", class: "wd-tab", "data-wd-tab": "publish" }, "☁ 发布到社区", pubStatusDot);
  const tabsBar = el("div", { class: "wd-tabs" }, tabDetailsBtn, tabPublishBtn);

  const pane = el("div", { class: "wd-pane" });
  const inspectorFoot = el("div", { class: "wd-inspector-foot", hidden: true });

  // ---------- Details Tab Components ----------
  const directSpecsChips = [];
  const pushDirectChip = (k, v) => {
    if (!v) return;
    directSpecsChips.push(el("span", { class: "work-recipe-chip" }, el("span", { class: "k" }, k), el("strong", null, v)));
  };
  if (parsedRec.ratio) pushDirectChip("比例", parsedRec.ratio);
  if (parsedRec.resolution) pushDirectChip("分辨率", parsedRec.resolution);
  if (parsedRec.quality) pushDirectChip("规格", parsedRec.quality);
  if (run.modelLabel || run.model) pushDirectChip("生图模型", run.modelLabel || run.model);

  let activeDirectText = expandedInfo.defaultPrompt || originalReqText || "";
  const directPromptPre = el("pre", { class: "work-prompt-viewer mono", style: { fontSize: "12.5px" } }, activeDirectText || "（未记录生图提示词）");
  const copyDirectBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => toast((await copyText(activeDirectText)) ? "已复制提示词" : "复制失败"),
  }, "📋 复制提示词");

  const directPromptCard = el("div", { class: "work-info-card", "data-work-section": "direct-prompt" },
    el("div", { class: "work-info-head" },
      el("div", { class: "work-info-title" },
        el("span", { class: "work-info-step is-direct" }, "⚡ 提示词直出"),
        "未调用手绘 Skill"
      ),
      copyDirectBtn
    ),
    directSpecsChips.length ? el("div", { class: "work-recipe-grid" }, ...directSpecsChips) : null,
    el("div", { class: "col", style: { gap: "4px" } },
      el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "生图提示词（原样直出）"),
      directPromptPre
    )
  );

  const recipeChips = [];
  const pushChip = (k, v) => {
    if (!v) return;
    recipeChips.push(el("span", { class: "work-recipe-chip" }, el("span", { class: "k" }, k), el("strong", null, v)));
  };
  if (parsedRec.styleLabels.length) pushChip("画风", parsedRec.styleLabels.join(" + "));
  if (parsedRec.layoutLabel) pushChip("图型", parsedRec.layoutLabel);
  if (parsedRec.colorLabels.length) pushChip("主题色", parsedRec.colorLabels.join(" / "));
  if (parsedRec.toneLabels.length) pushChip("影调", parsedRec.toneLabels.join(" / "));
  if (parsedRec.mood) pushChip("情绪", parsedRec.mood);
  if (parsedRec.ratio) pushChip("比例", parsedRec.ratio);
  if (parsedRec.mode) pushChip("模式", modeLabel(parsedRec.mode));
  if (parsedRec.resolution) pushChip("分辨率", parsedRec.resolution);
  if (parsedRec.quality) pushChip("规格", parsedRec.quality);
  if (parsedRec.shootType) pushChip("景别", parsedRec.shootType);
  if (parsedRec.sc021Type) pushChip("版式", parsedRec.sc021Type);
  if (parsedRec.comicNarration) pushChip("旁白", "开启");
  if (parsedRec.comicBubble) pushChip("气泡文字", "开启");
  if (parsedRec.redraw) pushChip("重绘", "开启");
  if (parsedRec.text) pushChip("画面文案", parsedRec.text);
  if (parsedRec.extra) pushChip("补充要求", parsedRec.extra);
  if (run.modelLabel || run.model) pushChip("生图模型", run.modelLabel || run.model);

  const preSkillCard = el("div", { class: "work-info-card", "data-work-section": "pre-skill" },
    el("div", { class: "work-info-head" },
      el("div", { class: "work-info-title" },
        el("span", { class: "work-info-step" }, "① Skill 解析前"),
        "配方参数与原始输入"
      ),
      originalReqText ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => toast((await copyText(originalReqText)) ? "已复制原始输入" : "复制失败"),
      }, "📋 复制") : null
    ),
    recipeChips.length
      ? el("div", { class: "work-recipe-grid" }, ...recipeChips)
      : el("span", { class: "muted", style: { fontSize: "12px" } }, "本次创作未选择画风/图型配方参数（纯提示词生图）。"),
    el("div", { class: "col", style: { gap: "4px" } },
      el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "用户原始输入提示词"),
      el("pre", { class: "work-prompt-viewer" }, originalReqText || "（本次创作未单独记录用户原始输入）")
    )
  );

  let activeExpandedText = expandedInfo.defaultPrompt;
  const expandedPre = el("pre", { class: "work-prompt-viewer mono", style: { fontSize: "12px" } }, "");
  const expandedSwitchRow = el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } });
  const copyExpandedBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => toast((await copyText(activeExpandedText)) ? "已复制解析后提示词" : "复制失败"),
  }, "📋 复制");

  const syncPostSkillCard = () => {
    const curImg = doneImages[activeIdx];
    if (isDirectPrompt) {
      activeDirectText = String(curImg?.prompt || expandedInfo.defaultPrompt || originalReqText || "").trim();
      directPromptPre.textContent = activeDirectText || "（未记录生图提示词）";
      copyDirectBtn.hidden = !activeDirectText;
      return;
    }
    const variants = [];
    const pushVariant = (label, txt) => {
      const clean = String(txt || "").trim();
      if (!clean || variants.some((v) => v.txt === clean)) return;
      variants.push({ label, txt: clean });
    };
    if (curImg?.prompt) {
      pushVariant(doneImages.length > 1 ? `图 #${activeIdx + 1} 模型稿` : "生图模型实际稿", curImg.prompt);
    }
    pushVariant("中文解析稿", expandedInfo.zh);
    pushVariant("英文生图稿", expandedInfo.en);

    clear(expandedSwitchRow);
    const applyVariant = (txt, btn) => {
      activeExpandedText = txt;
      expandedPre.textContent = txt || "（未记录发给生图模型的解析后提示词）";
      copyExpandedBtn.hidden = !txt;
      expandedSwitchRow.querySelectorAll("button").forEach((b) => b.classList.toggle("pill-accent", b === btn));
    };
    if (variants.length > 1) {
      variants.forEach((v, idx) => {
        const b = el("button", {
          type: "button",
          class: "pill-btn" + (idx === 0 ? " pill-accent" : ""),
          style: { padding: "2px 8px", fontSize: "11.5px" },
          onClick: () => applyVariant(v.txt, b),
        }, v.label);
        expandedSwitchRow.appendChild(b);
      });
    }
    applyVariant(variants[0]?.txt || "", expandedSwitchRow.firstChild);
  };

  const postSkillCard = el("div", { class: "work-info-card", "data-work-section": "post-skill" },
    el("div", { class: "work-info-head" },
      el("div", { class: "work-info-title" },
        el("span", { class: "work-info-step" }, "② Skill 解析后"),
        "生图模型实际提示词"
      ),
      copyExpandedBtn
    ),
    expandedSwitchRow,
    expandedPre
  );

  // ---------- Publish Tab Components (Two-Choice + Mandatory Paid Pricing) ----------
  const notesIn = el("textarea", {
    class: "input",
    rows: 2,
    maxlength: 2000,
    placeholder: isDirectPrompt
      ? "可选：创作说明、心得或使用建议（社区用户可见，不泄露收费提示词）"
      : "可选：创作说明、心得或使用建议（社区用户可见，不泄露收费配方/提示词）",
  });
  let inspPromptDirty = false;
  const inspPromptIn = el("textarea", {
    class: "input mono",
    rows: 4,
    placeholder: isDirectPrompt
      ? "将分享到灵感库的完整生图提示词"
      : "将分享到灵感库的完整生图提示词（默认取经过 Skill 解析后发给生图模型的提示词）",
  }, expandedInfo.defaultPrompt || originalReqText || "");
  inspPromptIn.addEventListener("input", () => { inspPromptDirty = true; });
  const inspTagsIn = el("input", {
    class: "input",
    placeholder: "标签（逗号分隔，如：手绘，封面，治愈）",
  });

  const encodeSelectedImages = async (btn) => {
    const ids = Array.from(selectedIds);
    const encoded = {};
    const orderedDataUrls = [];
    let n = 0;
    for (const id of ids) {
      const im = run.images.find((x) => x.id === id);
      btn.textContent = `正在压缩 WebP ${++n}/${ids.length}…`;
      const url = im ? await toWebp(localRawImg(im.path), { maxEdge: 1024, quality: 0.85 }) : "";
      if (url) {
        encoded[id] = url;
        orderedDataUrls.push(url);
      }
    }
    return { ids, encoded, orderedDataUrls };
  };

  const renderPublishedReceipt = (kindLabel, url, price) => {
    const cut = price ? Math.max(1, Math.floor((price * 80) / 100)) : 0;
    return el("div", { class: "card col", style: { gap: "8px", background: "var(--paper)" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
        el("span", { class: "badge badge-ok" }, `✓ 已发布为${kindLabel}${price ? ` · ${price} 积分解锁 (+${cut}分/次)` : ""}`),
        el("div", { class: "row", style: { gap: "6px" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: async () => toast((await copyText(url)) ? "链接已复制" : "复制失败") }, "复制链接"),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openURL(url) }, "↗ 网站查看")
        )
      ),
      el("span", { class: "muted mono", style: { wordBreak: "break-all", fontSize: "11.5px" } }, url)
    );
  };

  // ---------- Sync Left Stage (Hero image + filmstrip + selection checkmarks) ----------
  const renderFilmstrip = () => {
    if (doneImages.length <= 1) return;
    clear(filmstripEl);
    doneImages.forEach((im, idx) => {
      const isChecked = selectedIds.has(im.id);
      const pickBtn = el("button", {
        type: "button",
        class: "wd-thumb-pick" + (isChecked ? " is-checked" : ""),
        title: isChecked ? "取消勾选发布" : "勾选参与发布",
        onClick: (e) => {
          e.stopPropagation();
          if (selectedIds.has(im.id)) selectedIds.delete(im.id);
          else selectedIds.add(im.id);
          renderFilmstrip();
          if (activeTab === "publish") renderPane();
        },
      }, isChecked ? "✓" : "");
      const thumb = el("div", {
        class: "wd-thumb-item" + (idx === activeIdx ? " is-active" : ""),
        role: "button",
        tabindex: "0",
        "aria-label": `查看第 ${idx + 1} 张图`,
        onClick: () => selectImage(idx),
      },
        el("img", { src: versionedLocalImg(im.thumb || im.path), alt: `#${idx + 1}` }),
        activeTab === "publish" ? pickBtn : null
      );
      filmstripEl.appendChild(thumb);
    });
  };

  const selectImage = (idx) => {
    if (!doneImages.length) return;
    activeIdx = ((idx % doneImages.length) + doneImages.length) % doneImages.length;
    const im = doneImages[activeIdx];
    brokenCard.hidden = true;
    emptyHero.hidden = true;
    heroImg.hidden = false;
    heroImg.src = versionedLocalImg(im.path, state.imgRev, 1440);
    heroImg.alt = `${run.title || "作品"} #${activeIdx + 1}`;
    stageMetaEl.textContent = doneImages.length > 1 ? `第 ${activeIdx + 1} / ${doneImages.length} 张 · 点击全屏原图` : "点击全屏原图";
    renderFilmstrip();
    syncPostSkillCard();
    if (!inspPromptDirty && im.prompt) {
      inspPromptIn.value = String(im.prompt).trim();
    }
  };

  let refetchBusy = false;
  const doRefetch = async (imageId = "") => {
    if (refetchBusy) return;
    refetchBusy = true;
    refetchBtn.disabled = true;
    brokenRefetchBtn.disabled = true;
    refetchBtn.textContent = "⏳ 拉取中…";
    brokenRefetchBtn.textContent = "⏳ 正在重新拉取…";
    try {
      const payload = imageId ? { imageId } : {};
      const res = await api("POST", `/api/works/${encodeURIComponent(run.id)}/refetch`, payload);
      if (res?.run?.images) {
        run.images = res.run.images;
        if (res.run.publishedWorkId) run.publishedWorkId = res.run.publishedWorkId;
        if (res.run.publishedUrl) run.publishedUrl = res.run.publishedUrl;
      }
      doneImages = (run.images || []).filter((i) => i.status === "done" && i.path);
      doneImages.slice(0, 12).forEach((i) => selectedIds.add(i.id));
      state.imgRev = Date.now();
      syncImageActionVisibility();
      if (doneImages.length) {
        selectImage(Math.min(activeIdx, doneImages.length - 1));
      }
      renderPane();
      onChanged?.();
      const cnt = Number(res?.refetchedCount || 0);
      const failCnt = Number(res?.failedCount || 0);
      toast(failCnt > 0 ? `已重新拉取 ${cnt} 张原图，另有 ${failCnt} 张拉取失败` : `已重新拉取 ${cnt} 张原图`);
    } catch (e) {
      toast(e.message || "重新拉取失败");
    } finally {
      refetchBusy = false;
      refetchBtn.disabled = false;
      brokenRefetchBtn.disabled = false;
      refetchBtn.textContent = "🔄 重新拉取";
      brokenRefetchBtn.textContent = "🔄 重新拉取当前图片";
    }
  };
  refetchBtn.addEventListener("click", () => doRefetch(""));
  brokenRefetchBtn.addEventListener("click", () => {
    const cur = doneImages[activeIdx];
    doRefetch(cur?.id || "");
  });

  prevBtn.addEventListener("click", () => selectImage(activeIdx - 1));
  nextBtn.addEventListener("click", () => selectImage(activeIdx + 1));

  // ---------- Render Right Inspector Pane ----------
  const renderPane = () => {
    clear(pane);
    clear(inspectorFoot);
    tabDetailsBtn.classList.toggle("is-active", activeTab === "details");
    tabPublishBtn.classList.toggle("is-active", activeTab === "publish");
    pubStatusDot.hidden = !(run.publishedWorkId || publishedInspReceipt);
    renderFilmstrip();

    if (activeTab === "details") {
      inspectorFoot.hidden = false;
      if (isDirectPrompt) {
        pane.appendChild(directPromptCard);
      } else {
        pane.appendChild(preSkillCard);
        pane.appendChild(postSkillCard);
      }
      const asRibbon = createAutoShareTargetRibbon(run.id);
      pane.appendChild(asRibbon.el);

      const isAlreadyPublished = Boolean(run.publishedWorkId || publishedInspReceipt);
      inspectorFoot.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } },
        isAlreadyPublished ? "✓ 已分享到社区" : "图片仅存于本地，主动或按规则发布才公开"
      ));
      inspectorFoot.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => { activeTab = "publish"; renderPane(); },
      }, isDirectPrompt
        ? (publishedInspReceipt ? "查看灵感库分享 →" : "💡 发布到灵感库赚积分 →")
        : (run.publishedWorkId ? "查看发布 / 分享灵感 →" : "☁ 定价发布赚积分 →")));
      return;
    }

    // Publish tab
    const pubWrap = el("div", { class: "col", "data-work-section": "publish", style: { gap: "11px" } });

    if (doneImages.length > 1) {
      pubWrap.appendChild(el("div", { class: "wd-select-bar" },
        el("span", null, `已选 `, el("strong", null, `${selectedIds.size}/${doneImages.length}`), ` 张（可点左侧缩略图角标增减）`),
        el("div", { class: "row", style: { gap: "4px", flexWrap: "nowrap", flexShrink: "0" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => { doneImages.slice(0, 12).forEach((i) => selectedIds.add(i.id)); renderPane(); },
          }, "全选"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              selectedIds.clear();
              if (doneImages[activeIdx]) selectedIds.add(doneImages[activeIdx].id);
              renderPane();
            },
          }, "仅当前")
        )
      ));
    }

    if (isDirectPrompt) {
      pubWrap.appendChild(el("div", { class: "direct-mode-callout", "data-work-section": "direct-publish-note" },
        el("strong", null, "💡 自动归属社区「灵感库」（纯提示词直出）"),
        el("span", null, "该图片未调用手绘 Skill，将自动上架至社区灵感库（1~20 积分解锁完整提示词与参考图，作者享 80% 分成；同一张图全站仅上架一次）。")
      ));
      if (run.publishedWorkId && run.publishedUrl) {
        pubWrap.appendChild(renderPublishedReceipt("社区作品（该图已发布，无需重复上架）", run.publishedUrl, 0));
        pane.appendChild(pubWrap);
        inspectorFoot.hidden = true;
        return;
      }
    } else {
      pubWrap.appendChild(el("div", { class: "direct-mode-callout", "data-work-section": "skill-publish-note" },
        el("strong", null, "🎨 自动归属「社区作品」（手绘 Skill 配方）"),
        el("span", null, "本作品使用手绘 Skill 生成，将发布至社区作品（解锁后展示画风/图型/配色配方与创作主题，不另行上架灵感库，保护配方与提示词资产并避免重复）。")
      ));
      if (publishedInspReceipt && !run.publishedWorkId) {
        pubWrap.appendChild(renderPublishedReceipt("社区灵感（该图已发布，无需重复上架）", publishedInspReceipt.url, publishedInspReceipt.price || 0));
        pane.appendChild(pubWrap);
        inspectorFoot.hidden = true;
        return;
      }
    }

    if (conflictNotice) {
      const cUrl = conflictNotice.fullUrl || conflictNotice.url || "";
      const cKindLabel = conflictNotice.kind === "work" ? "社区作品" : "社区灵感";
      pubWrap.appendChild(el("div", { class: "work-published-card", style: { borderColor: "var(--accent)" } },
        el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
          el("strong", null, `⚠ 该图片已作为${cKindLabel}《${conflictNotice.title || conflictNotice.id || ""}》上架`),
          cUrl ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openURL(cUrl) }, "↗ 查看已有内容") : null
        ),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "同一张图片在全站仅可公开上架一次，请勿重复发布。")
      ));
    }

    if (publishMode === "work") {
      if (run.publishedWorkId) {
        const autoLabel = run.source === "site"
          ? "社区作品（网站模型生图已自动同步，无需重复发布）"
          : "社区作品";
        pubWrap.appendChild(renderPublishedReceipt(autoLabel, run.publishedUrl, run._publishedPrice || 0));
        pane.appendChild(pubWrap);
        inspectorFoot.hidden = true;
        return;
      }

      const cutHint = el("span", { style: { fontSize: "12px", fontWeight: "600", color: "var(--accent)" } }, "");
      const presetBtns = [];
      const submitBtn = el("button", { type: "button", class: "btn btn-primary", style: { width: "100%", justifyContent: "center" } }, "");
      const syncWorkPrice = (p) => {
        workPrice = p;
        const cut = Math.max(1, Math.floor((p * 80) / 100));
        cutHint.textContent = `每次解锁你得 +${cut} 积分 (80%)`;
        presetBtns.forEach(({ n, btn }) => btn.classList.toggle("pill-accent", n === p));
        submitBtn.textContent = `🔒 发布为作品（${p} 积分解锁配方）`;
      };
      const presetsRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
      [1, 2, 3, 5, 10, 20].forEach((n) => {
        const b = el("button", { type: "button", class: "pill-btn", onClick: () => syncWorkPrice(n) }, n === 2 ? `${n} 积分 (推荐)` : `${n} 积分`);
        presetBtns.push({ n, btn: b });
        presetsRow.appendChild(b);
      });
      syncWorkPrice(workPrice);

      const refBox = renderRefDisclosure(runRefs);
      if (refBox) pubWrap.appendChild(refBox);

      pubWrap.appendChild(el("div", { class: "work-pricing-panel" },
        el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
          el("strong", { style: { fontSize: "12.5px" } }, "🔒 配方解锁积分（必选 · 不支持免费）"),
          cutHint
        ),
        presetsRow,
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "效果图免费展示；画风/图型/参数配方与原始提示词需积分解锁。自建画风仅显名称，不泄露本机定义。")
      ));
      pubWrap.appendChild(el("div", { class: "field" }, el("label", null, "创作说明（可选，公开可见）"), notesIn));

      submitBtn.addEventListener("click", async () => {
        if (!selectedIds.size) return toast("请至少勾选 1 张已完成的图片");
        submitBtn.disabled = true;
        const prevLabel = submitBtn.textContent;
        conflictNotice = null;
        try {
          const { ids, encoded } = await encodeSelectedImages(submitBtn);
          const refEncoded = await encodeLocalRefs(runRefs, submitBtn);
          submitBtn.textContent = "正在发布作品…";
          const res = await api("POST", `/api/works/${encodeURIComponent(run.id)}/publish`, {
            title: titleIn.value.trim(),
            notes: notesIn.value.trim(),
            price: workPrice,
            imageIds: ids,
            encoded,
            refEncoded,
          });
          toast(`作品已发布！配方定价 ${workPrice} 积分`);
          run.publishedWorkId = res.workId;
          run.publishedUrl = res.url;
          run._publishedPrice = workPrice;
          renderPane();
          onChanged?.();
        } catch (e) {
          if (e?.conflictTarget) {
            conflictNotice = e.conflictTarget;
            renderPane();
          }
          toast(e.message || "发布失败");
          submitBtn.disabled = false;
          submitBtn.textContent = prevLabel;
        }
      });

      pane.appendChild(pubWrap);
      inspectorFoot.hidden = false;
      inspectorFoot.appendChild(submitBtn);
    } else {
      if (publishedInspReceipt) {
        pubWrap.appendChild(renderPublishedReceipt("社区灵感库", publishedInspReceipt.url, publishedInspReceipt.price));
        pane.appendChild(pubWrap);
        inspectorFoot.hidden = true;
        return;
      }

      const cutHint = el("span", { style: { fontSize: "12px", fontWeight: "600", color: "var(--accent)" } }, "");
      const customPriceIn = el("input", { class: "input", type: "number", min: "1", max: "20", value: String(inspPrice), style: { width: "74px" } });
      const presetBtns = [];
      const submitBtn = el("button", { type: "button", class: "btn btn-primary", style: { width: "100%", justifyContent: "center" } }, "");
      const syncInspPrice = (val) => {
        const p = Math.max(1, Math.min(20, Math.round(Number(val) || 5)));
        inspPrice = p;
        customPriceIn.value = String(p);
        const cut = Math.max(1, Math.floor((p * 80) / 100));
        cutHint.textContent = `每次解锁你得 +${cut} 积分 (80%)`;
        presetBtns.forEach(({ n, btn }) => btn.classList.toggle("pill-accent", n === p));
        submitBtn.textContent = `🔒 发布到灵感库（${p} 积分解锁提示词）`;
      };
      customPriceIn.addEventListener("input", () => syncInspPrice(customPriceIn.value));
      const presetsRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
      [2, 5, 8, 10, 15, 20].forEach((n) => {
        const b = el("button", { type: "button", class: "pill-btn", onClick: () => syncInspPrice(n) }, n === 5 ? `${n} 积分 (推荐)` : `${n} 积分`);
        presetBtns.push({ n, btn: b });
        presetsRow.appendChild(b);
      });
      syncInspPrice(inspPrice);

      const refBox = renderRefDisclosure(runRefs);
      if (refBox) pubWrap.appendChild(refBox);

      pubWrap.appendChild(el("div", { class: "field" },
        el("label", null, "将分享的生图提示词（可微调）"),
        inspPromptIn
      ));
      pubWrap.appendChild(el("div", { class: "work-pricing-panel" },
        el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
          el("strong", { style: { fontSize: "12.5px" } }, "🔒 提示词解锁积分（1~20 · 不支持免费）"),
          cutHint
        ),
        presetsRow,
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
          el("span", { style: { fontSize: "12px" } }, "自定义积分："),
          customPriceIn,
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "被评论将自动进入论坛「贴图与提示词」")
        )
      ));
      pubWrap.appendChild(el("div", { class: "field" }, el("label", null, "标签（可选）"), inspTagsIn));
      pubWrap.appendChild(el("div", { class: "field" }, el("label", null, "创作心得（可选）"), notesIn));

      submitBtn.addEventListener("click", async () => {
        if (!selectedIds.size) return toast("请至少勾选 1 张已完成的图片");
        const promptTxt = inspPromptIn.value.trim();
        if (!promptTxt) return toast("请确认要分享的提示词");
        submitBtn.disabled = true;
        const prevLabel = submitBtn.textContent;
        conflictNotice = null;
        try {
          const { orderedDataUrls } = await encodeSelectedImages(submitBtn);
          const refEncoded = await encodeLocalRefs(runRefs, submitBtn);
          submitBtn.textContent = "正在上架灵感库…";
          const firstSelectedImg = run.images.find((x) => selectedIds.has(x.id) && x.path) || doneImages[0];
          const tags = inspTagsIn.value.split(/[,，、\s]+/).map((s) => s.replace(/^#/, "").trim()).filter(Boolean);
          const created = await api("POST", "/api/inspirations", {
            title: titleIn.value.trim() || run.title || "我的创作灵感",
            imagePath: firstSelectedImg?.path || "",
            prompt: promptTxt,
            promptZh: "",
            tags,
            notes: notesIn.value.trim(),
            source: "local",
            runId: run.id,
            recipe: {},
            refSpecs: runRefs,
            suggestedStyle: "",
            autoShareSkip: true,
          });
          const inspId = created?.item?.id || created?.id;
          if (!inspId) throw new Error("本地灵感记录创建失败");
          const pubRes = await api("POST", `/api/inspirations/${encodeURIComponent(inspId)}/publish`, {
            title: titleIn.value.trim() || run.title || "我的创作灵感",
            prompt: promptTxt,
            notes: notesIn.value.trim(),
            tags,
            price: inspPrice,
            encoded: orderedDataUrls[0] || "",
            refEncoded,
            images: orderedDataUrls,
          });
          run.publishedInspirationId = pubRes.id || inspId;
          run.publishedInspirationUrl = pubRes.fullUrl || pubRes.url || "";
          publishedInspReceipt = { id: run.publishedInspirationId, url: run.publishedInspirationUrl, price: inspPrice };
          toast(`已上架到灵感库！解锁定价 ${inspPrice} 积分`);
          ctx.refreshTopbar?.();
          renderPane();
          onChanged?.();
        } catch (e) {
          if (e?.conflictTarget) {
            conflictNotice = e.conflictTarget;
            renderPane();
          }
          toast(e.message || "发布失败");
          submitBtn.disabled = false;
          submitBtn.textContent = prevLabel;
        }
      });

      pane.appendChild(pubWrap);
      inspectorFoot.hidden = false;
      inspectorFoot.appendChild(submitBtn);
    }
  };

  tabDetailsBtn.addEventListener("click", () => { activeTab = "details"; renderPane(); });
  tabPublishBtn.addEventListener("click", () => { activeTab = "publish"; renderPane(); });

  const inspectorCol = el("div", { class: "wd-inspector" }, headBar, tabsBar, pane, inspectorFoot);
  const shell = el("div", { class: "wd-shell" }, stageCol, inspectorCol);

  // Keyboard navigation (←/→ switch images when not editing text)
  const onKeyDown = (e) => {
    const tag = (e.target && e.target.tagName) || "";
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    if (doneImages.length > 1 && e.key === "ArrowLeft") { e.preventDefault(); selectImage(activeIdx - 1); }
    else if (doneImages.length > 1 && e.key === "ArrowRight") { e.preventDefault(); selectImage(activeIdx + 1); }
  };
  document.addEventListener("keydown", onKeyDown);

  if (doneImages.length) {
    selectImage(0);
  } else {
    stageMetaEl.textContent = "暂无图片";
    zoomBtn.hidden = true;
    syncPostSkillCard();
  }
  renderPane();

  showModal(run.title || "作品详情", shell, [], {
    className: "modal-work-detail",
    hideHeader: true,
    hideFooter: true,
    flush: true,
    onClose: () => {
      document.removeEventListener("keydown", onKeyDown);
      clearTimeout(trashTimer);
    },
  });
}

async function drawSiteHistory(stage, ctx, { listenSWR = true } = {}) {
  try {
    const res = await api("GET", "/api/site/history");
    if (!stage.isConnected) return;
    if (listenSWR && res?.stale) {
      let unsub = null;
      unsub = onEvent((msg) => {
        if (!stage.isConnected) {
          unsub?.();
          return;
        }
        if (msg?.type === "site_history_updated" && state.tab === "history" && canSoftRefreshView()) {
          unsub?.();
          clear(stage);
          void drawSiteHistory(stage, ctx, { listenSWR: false });
        }
      });
    }
    const raw = res.data || {};
    const rawList = Array.isArray(raw) ? raw : (raw.items || raw.generations || raw.runs || []);
    const list = rawList.filter((it) => {
      const st = String(it.status || "").toLowerCase();
      if (st === "failed" || st === "error" || st === "cancelled") return false;
      const imgs = it.images || (it.imageUrl ? [it.imageUrl] : (it.coverUrl ? [it.coverUrl] : []));
      const urls = imgs.map((x) => (typeof x === "string" ? x : (x.url || x.imageUrl || ""))).filter(Boolean);
      return urls.length > 0;
    });
    const base = res.siteBase || "https://handraw-style.com";
    if (!list.length) {
      stage.appendChild(el("div", { class: "card muted" }, "暂无已完成的网站生图历史。"));
      return;
    }
    const bar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "12px", gap: "8px" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, `共 ${list.length} 条网站生图记录`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          showModal("清空网站生图历史", el("p", null, "确定清空网站账号下的私有生图历史？已公开发布到社区的作品不受影响，本地已下载文件不受影响。"), [
            el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
            el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: async () => {
                closeModal();
                try {
                  await api("DELETE", "/api/site/history");
                  pulseAnchor(null, "muted");
                  clear(stage);
                  await drawSiteHistory(stage, ctx);
                } catch (e) { toast(e.message || "清空失败"); }
              },
            }, "确认清空"),
          ]);
        },
      }, "🗑 清空网站历史")
    );
    stage.appendChild(bar);
    const grid = masonry();
    list.forEach((it) => {
      const imgs = it.images || (it.imageUrl ? [it.imageUrl] : (it.coverUrl ? [it.coverUrl] : []));
      const urls = imgs.map((x) => (typeof x === "string" ? x : (x.url || x.imageUrl || ""))).filter(Boolean);
      const fullURL = urls[0] ? remoteThumb(urls[0], 480, base) : "/img/logo.svg";
      const pageURL = it.url || (it.workId ? `${base}/t/work-${it.workId}` : `${base}/studio`);
      const histId = String(it.id || it.genId || it.runId || "").trim();
      let cardEl = null;
      const thumbImg = el("img", { class: "style-thumb", src: fullURL, alt: it.title || it.originalRequest || "", loading: "lazy", decoding: "async" });
      if (fullURL !== "/img/logo.svg") bindRemoteImgRetry(thumbImg);
      cardEl = el("div", { class: "style-card" },
        thumbImg,
        el("div", { class: "style-body" },
          el("div", { class: "style-name" }, it.title || it.originalRequest || "网站记录"),
          el("div", { class: "muted" }, it.model || it.createdAt || "")
        ),
        el("div", { class: "style-actions" },
          urls.length ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: async () => {
              try {
                const dl = await api("POST", `/api/site/history/${encodeURIComponent(histId || it.workId || "site")}/download`, {
                  title: it.title || it.originalRequest || "网站作品",
                  prompt: it.prompt || it.originalRequest || "",
                  model: it.model || "site",
                  images: urls.map((u) => (u.startsWith("http") ? u : base + u)),
                  siteRunId: histId,
                  workId: it.workId || it.publishedWorkId || "",
                  workUrl: (it.workId || it.publishedWorkId) ? pageURL : "",
                });
                inkFeedback("已存到本地作品库", { tone: "seal" });
                state.tab = "local";
                renderWorks(stage.parentElement, ctx, { openRun: dl.run?.id });
              } catch (e) { toast(e.message); }
            },
          }, "⬇ 下载到本地") : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(pageURL) }, "↗ 在网站查看"),
          histId ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "删除此条网站生图历史",
            onClick: () => {
              showModal("删除网站生图历史", el("p", null, `确定删除「${(it.title || it.originalRequest || "该记录").slice(0, 36)}」？`), [
                el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
                el("button", {
                  type: "button",
                  class: "btn btn-primary",
                  onClick: async () => {
                    closeModal();
                    try {
                      await api("DELETE", `/api/site/history/${encodeURIComponent(histId)}`);
                      cardEl?.remove();
                      pulseAnchor(null, "muted");
                    } catch (e) { toast(e.message || "删除失败"); }
                  },
                }, "确认删除"),
              ]);
            },
          }, "🗑 删除") : null
        )
      );
      grid.appendChild(cardEl);
    });
    stage.appendChild(grid);
  } catch (e) {
    stage.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between" } },
      el("span", { class: "muted" }, e.code === "not_logged_in" ? "请先登录手绘风账号以同步网站生图历史。" : e.message),
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("settings") }, "前往登录")
    ));
  }
}

const COLLECTION_BUCKETS = [
  ["all", "全部"],
  ["works", "作品"],
  ["styles", "画风"],
  ["layouts", "图型"],
  ["inspirations", "灵感"],
  ["topics", "帖子"],
];

const COLLECTION_BUCKET_LABELS = {
  works: "作品",
  styles: "画风",
  layouts: "图型",
  inspirations: "灵感",
  topics: "帖子",
};

function normalizeCollectionItem(it, base) {
  const rawBucket = String(it?.bucket || "").trim().toLowerCase();
  const rawKind = String(it?.kind || "").trim().toLowerCase();
  const bucket = rawBucket
    || (rawKind === "style" ? "styles"
      : (rawKind === "layout" ? "layouts"
        : (rawKind === "work" ? "works"
          : (rawKind === "inspiration" ? "inspirations"
            : (rawKind === "topic" ? "topics" : "")))));
  const cleanBase = String(base || "https://handraw-style.com").replace(/\/+$/, "");
  const code = String(it?.code || it?.ref || "").trim();
  const rawId = String(it?.id || code || "").trim();
  const targetId = code || rawId.replace(/^(?:official|asset):/, "");
  const title = String(it?.title || it?.name || targetId || "收藏项目").trim();
  const subtitle = String(it?.subtitle || it?.categoryLabel || "").trim();
  let authorText = String(it?.authorName || "").trim();
  if (!authorText) {
    if (typeof it?.author === "string") authorText = it.author.trim();
    else if (it?.author && typeof it.author === "object") {
      authorText = String(it.author.name || it.author.username || "").trim();
    }
  }
  const rawImg = String(it?.coverUrl || it?.imageUrl || it?.image || "").trim();
  let thumbSrc = "";
  if (rawImg) {
    const resolved = remoteThumb(rawImg, 480, cleanBase);
    if (resolved && resolved !== "/img/logo.svg") thumbSrc = resolved;
  }
  const rawHref = String(it?.href || it?.url || "").trim();
  let pageURL = cleanBase;
  if (rawHref) {
    if (/^https?:\/\//i.test(rawHref)) pageURL = rawHref;
    else pageURL = cleanBase + (rawHref.startsWith("/") ? rawHref : "/" + rawHref);
  } else if (bucket === "works" && targetId) {
    pageURL = `${cleanBase}/?view=work&id=${encodeURIComponent(targetId)}`;
  } else if (bucket === "inspirations" && targetId) {
    pageURL = `${cleanBase}/?view=inspirations&id=${encodeURIComponent(targetId)}`;
  } else if (bucket === "topics" && targetId) {
    pageURL = `${cleanBase}/forum/?view=topic&id=${encodeURIComponent(targetId)}`;
  } else if ((bucket === "styles" || bucket === "layouts") && targetId) {
    pageURL = `${cleanBase}/t/${encodeURIComponent(targetId)}`;
  }
  const price = Math.max(0, Number(it?.price || 0));
  const unlocked = it?.unlocked !== false;
  return {
    raw: it,
    id: targetId,
    code,
    bucket,
    bucketLabel: String(it?.bucketLabel || COLLECTION_BUCKET_LABELS[bucket] || "").trim(),
    title,
    subtitle,
    authorText,
    thumbSrc,
    width: Number(it?.width || 0),
    height: Number(it?.height || 0),
    pageURL,
    price,
    unlocked,
    likes: Number(it?.likes || 0),
    favorites: Number(it?.favorites || 0),
    collectedAt: String(it?.collectedAt || "").trim(),
  };
}

async function drawSiteCollections(stage, ctx) {
  const PAGE_SIZE = 36;
  const activeBucket = COLLECTION_BUCKETS.some(([k]) => k === state.collectionBucket)
    ? state.collectionBucket
    : "all";
  let loadedOffset = 0;
  let totalCount = 0;
  let hasMore = false;
  let loadingMore = false;
  let base = "https://handraw-style.com";
  let counts = null;

  const filterBar = el("div", { class: "works-col-bar" });
  const listHost = el("div", { class: "col", style: { gap: "12px" } });
  const grid = masonry();
  const moreWrap = el("div", { class: "works-col-more hidden" });

  stage.append(filterBar, listHost);

  const renderFilterBar = () => {
    clear(filterBar);
    const pills = el("div", { class: "works-col-pills", role: "tablist", "aria-label": "网站收藏分类" });
    COLLECTION_BUCKETS.forEach(([k, label]) => {
      const cnt = counts && typeof counts[k] === "number" ? counts[k] : null;
      const isAct = activeBucket === k;
      pills.appendChild(el("button", {
        type: "button",
        role: "tab",
        "aria-selected": String(isAct),
        class: "works-col-pill" + (isAct ? " is-active" : ""),
        onClick: () => {
          if (state.collectionBucket === k) return;
          state.collectionBucket = k;
          clear(stage);
          drawSiteCollections(stage, ctx);
        },
      },
        el("span", null, label),
        cnt !== null ? el("span", { class: "works-col-cnt" }, String(cnt)) : null
      ));
    });
    const refreshBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "重新同步网站收藏",
      onClick: () => {
        clear(stage);
        drawSiteCollections(stage, ctx);
      },
    }, "🔄 刷新");
    filterBar.append(pills, refreshBtn);
  };

  const buildCollectionCard = (rawItem) => {
    const item = normalizeCollectionItem(rawItem, base);
    let mediaNode = null;
    if (item.thumbSrc) {
      const imgAttrs = {
        class: "style-thumb works-col-thumb",
        src: item.thumbSrc,
        alt: item.title,
        loading: "lazy",
        decoding: "async",
      };
      if (item.width > 0 && item.height > 0) {
        imgAttrs.style = { aspectRatio: `${item.width} / ${item.height}` };
      }
      const thumbImg = el("img", imgAttrs);
      bindRemoteImgRetry(thumbImg);
      mediaNode = el("div", {
        class: "works-col-media",
        onClick: () => openURL(item.pageURL),
      },
        thumbImg,
        item.bucketLabel ? el("span", { class: "works-col-badge" }, item.bucketLabel) : null,
        item.price > 0 && !item.unlocked ? el("span", { class: "works-col-lock" }, `🔒 ${item.price} 积分`) : null
      );
    } else {
      mediaNode = el("div", {
        class: "works-col-text-hero",
        onClick: () => openURL(item.pageURL),
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          item.bucketLabel ? el("span", { class: "badge badge-accent" }, item.bucketLabel) : null,
          item.code ? el("span", { class: "badge" }, item.code) : null
        ),
        el("div", { class: "works-col-text-title" }, item.title),
        item.subtitle ? el("p", { class: "works-col-text-excerpt" }, item.subtitle) : null
      );
    }

    const metaParts = [];
    if (item.authorText) metaParts.push(item.authorText);
    if (item.code && item.thumbSrc) metaParts.push(item.code);
    if (item.likes > 0) metaParts.push(`♥ ${item.likes}`);
    if (item.favorites > 0) metaParts.push(`★ ${item.favorites}`);

    const actionBtns = [];
    if (item.bucket === "styles" && item.id) {
      actionBtns.push(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => ctx.go("create", { style: item.id }),
      }, "✨ 去创作"));
    } else if (item.bucket === "layouts" && item.id) {
      actionBtns.push(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => ctx.go("create", { layout: item.id }),
      }, "✨ 去创作"));
    }
    actionBtns.push(el("button", {
      type: "button",
      class: "btn btn-sm" + (actionBtns.length === 0 ? " btn-primary" : ""),
      onClick: () => openURL(item.pageURL),
    }, "↗ 网站查看"));

    let cardEl = null;
    if (item.bucket && item.id) {
      actionBtns.push(el("button", {
        type: "button",
        class: "btn btn-sm works-col-unfav-btn",
        title: "取消收藏",
        onClick: async (e) => {
          const btn = e.currentTarget;
          btn.disabled = true;
          try {
            await api("POST", "/api/site/collections/toggle", {
              bucket: item.bucket,
              id: item.id,
              title: item.title,
              action: "unset",
            });
            cardEl?.remove();
            if (counts) {
              if (typeof counts.all === "number" && counts.all > 0) counts.all -= 1;
              if (typeof counts[item.bucket] === "number" && counts[item.bucket] > 0) counts[item.bucket] -= 1;
              renderFilterBar();
            }
            if (!grid.children.length) {
              clear(listHost);
              listHost.appendChild(el("div", { class: "card muted" }, "该分类下已无收藏内容。"));
            }
            pulseAnchor(null, "muted");
          } catch (err) {
            btn.disabled = false;
            toast(err?.message || "取消收藏失败");
          }
        },
      }, "取消收藏"));
    }

    cardEl = el("div", { class: "style-card works-col-card" },
      mediaNode,
      el("div", { class: "style-body" },
        item.thumbSrc ? el("div", { class: "style-name" }, item.title) : null,
        item.thumbSrc && item.subtitle ? el("div", { class: "muted works-col-sub" }, item.subtitle) : null,
        metaParts.length ? el("div", { class: "muted works-col-meta" }, metaParts.join(" · ")) : null
      ),
      el("div", { class: "style-actions works-col-actions" }, ...actionBtns)
    );
    return cardEl;
  };

  const renderMoreBar = () => {
    clear(moreWrap);
    if (!hasMore) {
      moreWrap.classList.add("hidden");
      return;
    }
    moreWrap.classList.remove("hidden");
    const moreBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: loadingMore,
      onClick: () => fetchPage(true),
    }, loadingMore ? "加载中…" : `加载更多（已显示 ${loadedOffset}${totalCount > 0 ? ` / ${totalCount}` : ""}）`);
    moreWrap.appendChild(moreBtn);
  };

  let unsubCollections = null;
  const fetchPage = async (append = false, { silent = false } = {}) => {
    if (loadingMore) return;
    loadingMore = true;
    const qs = `bucket=${encodeURIComponent(activeBucket)}&limit=${PAGE_SIZE}&offset=${append ? loadedOffset : 0}`;
    const url = `/api/site/collections?${qs}`;
    if (append) renderMoreBar();
    else if (!silent && !getCachedApi(url)) {
      clear(listHost);
      listHost.appendChild(el("div", { class: "card muted" }, "正在同步网站收藏…"));
    }
    try {
      const res = await api("GET", url);
      if (!stage.isConnected) return;
      if (!append && res?.stale && !unsubCollections) {
        unsubCollections = onEvent((msg) => {
          if (!stage.isConnected) {
            unsubCollections?.();
            unsubCollections = null;
            return;
          }
          if (msg?.type === "site_collections_updated" && state.tab === "collections" && loadedOffset <= PAGE_SIZE && canSoftRefreshView()) {
            unsubCollections?.();
            unsubCollections = null;
            void fetchPage(false, { silent: true });
          }
        });
      }
      const raw = res.data || {};
      const list = Array.isArray(raw) ? raw : (raw.items || raw.collections || []);
      base = res.siteBase || "https://handraw-style.com";
      if (raw.counts && typeof raw.counts === "object") counts = { ...raw.counts };
      if (typeof raw.total === "number") totalCount = raw.total;
      hasMore = Boolean(raw.hasMore);
      if (!append) {
        loadedOffset = list.length;
        renderFilterBar();
        clear(listHost);
        if (!list.length) {
          const emptyMsg = activeBucket === "all"
            ? "暂无网站收藏，去官网逛逛并收藏喜欢的作品、画风、图型或帖子吧。"
            : `「${COLLECTION_BUCKET_LABELS[activeBucket] || activeBucket}」分类下暂无收藏。`;
          listHost.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "10px" } },
            el("span", { class: "muted" }, emptyMsg),
            el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openURL(base) }, "↗ 去官网逛逛")
          ));
          return;
        }
        clear(grid);
        list.forEach((it) => grid.appendChild(buildCollectionCard(it)));
        listHost.append(grid, moreWrap);
      } else {
        loadedOffset += list.length;
        list.forEach((it) => grid.appendChild(buildCollectionCard(it)));
      }
      renderMoreBar();
    } catch (e) {
      if (!append) {
        clear(filterBar);
        clear(listHost);
        listHost.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "10px" } },
          el("span", { class: "muted" }, e.code === "not_logged_in" ? "请先登录手绘风账号以查看网站收藏。" : (e.message || "加载网站收藏失败")),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => {
              if (e.code === "not_logged_in") ctx.go("settings");
              else {
                clear(stage);
                drawSiteCollections(stage, ctx);
              }
            },
          }, e.code === "not_logged_in" ? "前往登录" : "重试")
        ));
      } else {
        toast(e?.message || "加载更多收藏失败");
      }
    } finally {
      loadingMore = false;
      renderMoreBar();
    }
  };

  renderFilterBar();
  await fetchPage(false);
}
