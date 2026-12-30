import { api, bindIntentPrefetch, bindLocalImgFallback, bindNativeMediaDrag, bindRemoteImgRetry, canSoftRefreshView, clear, closeModal, confirmModal, copyText, el, getCachedApi, inkFeedback, invalidateApiCache, localImg, localRawImg, onEvent, openURL, prefetchApi, pulseAnchor, remoteThumb, showModal, toast, toWebp } from "../api.js";
import { openBatchExportPopover } from "../image-context-menu.js";
import { openMediaLightbox } from "../lightbox.js";
import { isLoggedIn } from "../auth-gate.js";
import { categoryDefaultPrice, createAutoShareTargetRibbon, getAutoShareSnapshot } from "../autoshare.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";
import { drawPosts, openPostEditor } from "./posts.js";
import { openPublishModal } from "./publish-modal.js";
import { createActivitySubmitTriggerButton } from "../activity-submit.js";
import { openSaveToAssetKitModal } from "./asset-kits.js";
import { openWorksCompareModal } from "./works-compare.js";
import { cleanWorkTitleForStack, groupRunsIntoStacks, openStackViewerModal } from "./works-stack.js";
import { applyThumbAspectRatio, createVirtualWorksController } from "./works-virtual.js";
import { renderMissingWorksWorkbench } from "./works-missing.js";
import { resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";
import { openImageRegionEditorModal } from "./image-region-editor.js";
import {
  ORG_COLORS,
  ORG_DRAG_MIME,
  dateGroupBucketKey,
  formatDateGroupHeading,
  openAIOrganizeModal,
  openBatchTagModal,
  openCollectionEditorModal,
  openPickCollectionModal,
  openTrashModal,
  parseTagInput,
  renderOrgSidebar,
} from "./works-org.js";

function readOrgCollapsed() {
  try { return localStorage.getItem("handraw_works_org_collapsed") === "1"; } catch { return false; }
}

function readWorksViewMode() {
  try {
    const v = localStorage.getItem("handraw_works_view_mode");
    if (v === "stacks" || v === "runs" || v === "flat") return v;
  } catch {}
  return "stacks";
}

function shortModelLabel(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  const afterColon = s.includes(":") ? s.split(":").slice(1).join(":") : s;
  const parts = afterColon.split("/");
  return parts[parts.length - 1] || afterColon;
}

function formatSiteHistoryTime(iso) {
  const s = String(iso || "").trim();
  if (!s) return "";
  const d = new Date(s);
  if (Number.isNaN(d.getTime())) return s.slice(0, 16).replace("T", " ");
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

const state = {
  tab: "local", // local | posts | history | collections
  q: "",
  mode: "",
  starred: false,
  published: "",
  collectionId: "", // "" | "__unorganized__" | col_xxx (#862)
  tags: [],
  style: "",
  model: "",
  outcome: "",
  days: 0,
  month: "",
  sort: "newest", // newest | oldest | most_images
  viewMode: readWorksViewMode(), // stacks | runs | flat (#872)
  groupByDate: true,
  filtersExpanded: false,
  sidebarCollapsed: readOrgCollapsed(),
  collectionBucket: "all",
  missingOnly: false,
  imgRev: 0,
  savedScrollTop: 0,
  savedFilterKey: "",
  savedLoadedTarget: 0,
};

const runDetailCache = new Map(); // runId -> detail payload (LRU max 50, #875)
const runDetailInFlight = new Map(); // runId -> Promise
const preloadedHeroUrls = new Set(); // decoded 1440px URLs
let cachedOrgFacets = null;

function cacheRunDetail(runId, detail) {
  if (!runId || !detail) return;
  if (runDetailCache.has(runId)) runDetailCache.delete(runId);
  runDetailCache.set(runId, detail);
  if (runDetailCache.size > 50) {
    const oldest = runDetailCache.keys().next().value;
    runDetailCache.delete(oldest);
  }
}

function invalidateRunDetailCache(runId = "") {
  if (runId) runDetailCache.delete(runId);
  else runDetailCache.clear();
}

function fetchRunDetailCached(runId) {
  if (runDetailCache.has(runId)) return Promise.resolve(runDetailCache.get(runId));
  if (runDetailInFlight.has(runId)) return runDetailInFlight.get(runId);
  const p = api("GET", `/api/works/${encodeURIComponent(runId)}?fast=1`)
    .then((d) => { cacheRunDetail(runId, d); return d; })
    .finally(() => { runDetailInFlight.delete(runId); });
  runDetailInFlight.set(runId, p);
  return p;
}

function preloadHeroImage(path, rev = state.imgRev) {
  if (!path) return;
  const url = versionedLocalImg(path, rev, 1440);
  if (!url || preloadedHeroUrls.has(url)) return;
  const img = new Image();
  img.decoding = "async";
  img.onload = () => { preloadedHeroUrls.add(url); };
  img.src = url;
}

function prefetchNeighborRuns(navCtx, centerIdx) {
  if (!navCtx || !Array.isArray(navCtx.runIds) || navCtx.runIds.length <= 1) return;
  const n = navCtx.runIds.length;
  [1, -1, 2].forEach((off) => {
    const idx = ((centerIdx + off) % n + n) % n;
    if (idx === centerIdx) return;
    const id = navCtx.runIds[idx];
    const rObj = Array.isArray(navCtx.runs) ? navCtx.runs[idx] : null;
    const im0 = (rObj?.images || []).find((i) => i.status === "done" && i.path);
    if (im0?.path) preloadHeroImage(im0.path, state.imgRev);
    if (id && !runDetailCache.has(id) && !runDetailInFlight.has(id)) {
      void fetchRunDetailCached(id).then((d) => {
        const firstIm = (d?.run?.images || []).find((i) => i.status === "done" && i.path);
        if (firstIm?.path) preloadHeroImage(firstIm.path, state.imgRev);
      }).catch(() => {});
    }
  });
}

function versionedLocalImg(path, rev = state.imgRev, width = 960) {
  const base = localImg(path, width);
  if (!rev || base.startsWith("data:")) return base;
  return `${base}${base.includes("?") ? "&" : "?"}v=${rev}`;
}

export async function renderWorks(root, ctx, params = {}) {
  if (typeof root._onUnmount === "function") {
    try { root._onUnmount(); } catch {}
    root._onUnmount = null;
  }
  if (params.tab) state.tab = params.tab;
  if (params.bucket) state.collectionBucket = params.bucket;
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
        void prefetchApi("/api/works?q=&mode=&starred=&published=&collectionId=&tag=&style=&model=&outcome=&days=&month=&sort=newest&hasImages=1&limit=48&offset=0");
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
    onChange: () => {
      root._onCardSizeChange?.();
    },
  });

  root.appendChild(el("div", { class: "page-head" },
    el("div", { class: "row" },
      el("h1", { class: "page-title" }, "作品中心"),
      tabBar
    ),
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create") }, "+ 新建创作"),
      sizeSwitcher.el
    )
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
  let facets = { smart: {}, collections: [], tags: [], styles: [], models: [], months: [], modes: [] };
  const selectedIds = new Set();
  let selectMode = false;
  let allMatchingSelected = false;
  let lastSelectedId = "";
  let hoveredRunId = "";
  let currentItems = [];
  let liveNavRunIds = [];
  let totalWorks = 0;
  let loadedOffset = 0;
  let loadingMore = false;
  let loadFailed = false;
  let loadSeq = 0;
  const PAGE_SIZE = 48;
  const CHUNK_SIZE_NO_DATE = 36;
  const MAX_SECTION_ITEMS = 60;
  const scrollEl = root.closest(".main") || document.querySelector(".main") || null;

  function currentFilterKey() {
    return JSON.stringify([
      state.q, state.mode, state.starred, state.published,
      state.collectionId, state.tags, state.style, state.model,
      state.outcome, state.days, state.month, state.sort,
      state.viewMode, state.groupByDate,
    ]);
  }

  function resetScrollToTop() {
    state.savedScrollTop = 0;
    state.savedLoadedTarget = 0;
    if (scrollEl) scrollEl.scrollTop = 0;
  }

  function hasActiveSearchOrFilter() {
    return Boolean(
      String(state.q || "").trim() ||
      state.mode ||
      state.starred ||
      state.published ||
      state.collectionId ||
      (state.tags && state.tags.length > 0) ||
      state.style ||
      state.model ||
      state.outcome ||
      state.days > 0 ||
      state.month
    );
  }

  function buildFilterQueryParams(extra = {}) {
    return new URLSearchParams({
      q: state.q,
      mode: state.mode,
      starred: state.starred ? "1" : "",
      published: state.published,
      collectionId: state.collectionId,
      tag: (state.tags || []).join(","),
      style: state.style,
      model: state.model,
      outcome: state.outcome,
      days: state.days > 0 ? String(state.days) : "",
      month: state.month,
      sort: state.sort || "newest",
      hasImages: "1",
      ...extra,
    });
  }

  function resetSelection({ exitMode = false } = {}) {
    selectedIds.clear();
    allMatchingSelected = false;
    lastSelectedId = "";
    if (exitMode) selectMode = false;
  }

  async function fetchAllMatchingIDs() {
    const qs = buildFilterQueryParams({ limit: "5000" });
    const res = await api("GET", `/api/works/ids?${qs.toString()}`);
    return Array.isArray(res?.ids) ? res.ids : [];
  }

  const shellEl = el("div", { class: "wk-shell" + (state.sidebarCollapsed ? " is-collapsed" : "") });
  const sidebarHost = el("div", { class: "wk-org-sidebar-host" });
  const mainCol = el("div", { class: "wk-main" });
  shellEl.append(sidebarHost, mainCol);
  stage.appendChild(shellEl);

  const sidebarToggleBtn = el("button", {
    type: "button",
    class: "pill-btn" + (!state.sidebarCollapsed ? " pill-accent" : ""),
    title: "展开或收起作品组织边栏",
    onClick: () => {
      state.sidebarCollapsed = !state.sidebarCollapsed;
      try { localStorage.setItem("handraw_works_org_collapsed", state.sidebarCollapsed ? "1" : "0"); } catch {}
      shellEl.classList.toggle("is-collapsed", state.sidebarCollapsed);
      sidebarToggleBtn.className = "pill-btn" + (!state.sidebarCollapsed ? " pill-accent" : "");
      setTimeout(() => virtualCtrl.invalidateHibernatedHeights(), 60);
    },
  }, "☰ 组织");

  const searchIn = el("input", {
    class: "input input-sm wk-search-in",
    type: "search",
    autocomplete: "off",
    value: state.q,
    placeholder: "搜标题、提示词、标签…",
  });

  const filtersToggleBtn = el("button", {
    type: "button",
    class: "pill-btn",
    onClick: () => {
      state.filtersExpanded = !state.filtersExpanded;
      facetsStrip.hidden = !state.filtersExpanded;
      syncToolbarState();
    },
  }, "筛选");

  const dateGroupBtn = el("button", {
    type: "button",
    class: "pill-btn" + (state.groupByDate ? " pill-accent" : ""),
    title: "按 今天 / 昨天 / 按月 自动分组展示时间轴",
    onClick: () => {
      state.groupByDate = !state.groupByDate;
      dateGroupBtn.className = "pill-btn" + (state.groupByDate ? " pill-accent" : "");
      resetScrollToTop();
      renderCards();
    },
  }, "📅 时间轴");

  const setViewMode = (mode) => {
    if (state.viewMode === mode) return;
    state.viewMode = mode;
    try { localStorage.setItem("handraw_works_view_mode", mode); } catch {}
    viewStacksBtn.classList.toggle("is-active", mode === "stacks");
    viewRunsBtn.classList.toggle("is-active", mode === "runs");
    viewFlatBtn.classList.toggle("is-active", mode === "flat");
    resetScrollToTop();
    renderCards();
  };

  const viewStacksBtn = el("button", {
    type: "button",
    class: "wk-seg-btn" + (state.viewMode === "stacks" ? " is-active" : ""),
    title: "按来源画布/文章/系列自动折叠成项目叠，减少零散分镜刷屏",
    onClick: () => setViewMode("stacks"),
  }, "项目叠");

  const viewRunsBtn = el("button", {
    type: "button",
    class: "wk-seg-btn" + (state.viewMode === "runs" ? " is-active" : ""),
    title: "按生图任务组逐条展示",
    onClick: () => setViewMode("runs"),
  }, "任务组");

  const viewFlatBtn = el("button", {
    type: "button",
    class: "wk-seg-btn" + (state.viewMode === "flat" ? " is-active" : ""),
    title: "展开所有批量成图，平铺单图浏览",
    onClick: () => setViewMode("flat"),
  }, "单图");

  const viewSeg = el("div", { class: "wk-seg", role: "group", "aria-label": "浏览方式" }, viewStacksBtn, viewRunsBtn, viewFlatBtn);

  function countDoneImagesForRun(run) {
    return (run?.images || []).filter((i) => i.status === "done" && i.path).length;
  }

  function countDoneImagesForRunIds(ids) {
    if (!Array.isArray(ids) || !ids.length) return 0;
    const byId = new Map(currentItems.map((r) => [r.id, r]));
    let total = 0;
    for (const id of ids) {
      const r = byId.get(id);
      if (!r) {
        total += 1;
      } else {
        const c = countDoneImagesForRun(r);
        total += c > 0 ? c : 1;
      }
    }
    return total > 0 ? total : ids.length;
  }

  function countVisibleDoneImages() {
    return currentItems.reduce((sum, r) => sum + countDoneImagesForRun(r), 0);
  }

  const batchExportBtn = el("button", {
    type: "button",
    class: "pill-btn",
    title: "批量导出作品图片（导出原图到文件夹、存到下载目录或打包 ZIP）",
    onClick: () => {
      if (selectedIds.size > 0) {
        const ids = Array.from(selectedIds);
        const cnt = countDoneImagesForRunIds(ids);
        const pickedFirst = currentItems.find((r) => r.id === ids[0]);
        const title = ids.length === 1
          ? (cleanWorkTitleForStack(pickedFirst?.title) || "作品导出")
          : `作品批量导出_${ids.length}组`;
        openBatchExportPopover(batchExportBtn, {
          runIds: ids,
          count: cnt,
          title,
          allowGroupByWork: ids.length > 1,
          defaultGroupByWork: ids.length > 1,
          onBusyChange: (busy) => {
            batchExportBtn.disabled = busy;
            if (busy) batchExportBtn.textContent = "导出中…";
            else syncToolbarState();
          },
        });
        return;
      }
      if (!currentItems.length) {
        toast("当前筛选下暂无可导出的作品");
        return;
      }
      const visibleRunIds = currentItems.map((r) => r.id);
      const visibleDoneCount = countVisibleDoneImages();
      const activeCol = state.collectionId && state.collectionId !== "__unorganized__"
        ? (facets.collections || []).find((c) => c.id === state.collectionId)
        : null;
      const suggestedTitle = activeCol?.name
        || String(state.q || "").trim()
        || (currentItems.length === 1
          ? (cleanWorkTitleForStack(currentItems[0]?.title) || "作品导出")
          : `作品批量导出_${currentItems.length}组`);
      const extraActions = [
        {
          icon: "☑",
          label: "进入多选勾选作品",
          hint: "按需挑选",
          onSelect: () => {
            selectMode = true;
            syncToolbarState();
            renderResultBar();
            syncSelectionVisuals();
            syncBulkBar();
            toast("请点击作品卡片勾选需要导出的图片");
          },
        },
      ];
      if (totalWorks > currentItems.length) {
        extraActions.push({
          icon: "🗂",
          label: `全选全部 ${totalWorks} 组匹配作品`,
          hint: "含未加载页",
          onSelect: () => selectAllMatching(batchExportBtn),
        });
      }
      openBatchExportPopover(batchExportBtn, {
        runIds: visibleRunIds,
        count: visibleDoneCount,
        title: suggestedTitle,
        allowGroupByWork: currentItems.length > 1,
        defaultGroupByWork: currentItems.length > 1,
        extraActions,
        onBusyChange: (busy) => {
          batchExportBtn.disabled = busy;
          if (busy) batchExportBtn.textContent = "导出中…";
          else syncToolbarState();
        },
      });
    },
  }, "📤 批量导出");

  const selectModeBtn = el("button", {
    type: "button",
    class: "pill-btn",
    title: "进入批量选择模式（点击卡片即勾选，支持 Ctrl+A 全选、Shift 连选、Esc 退出）",
    onClick: () => {
      if (selectMode || selectedIds.size > 0) {
        resetSelection({ exitMode: true });
      } else {
        selectMode = true;
      }
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    },
  }, "☑ 批量选择");

  const aiOrgBtn = el("button", {
    type: "button",
    class: "pill-btn wk-ai-org-btn",
    title: "AI 自动分析作品主题、画风与来源并拟定归类方案（预览确认后应用）",
    onClick: () => openAIOrganizeModal({
      scope: state.collectionId === "__unorganized__" || (facets.smart?.unorganized || 0) > 0 ? "unorganized" : "all",
      onApplied: async () => {
        loadedOffset = 0;
        await Promise.all([loadOrg(), loadGrid()]);
      },
    }),
  }, "✨ AI 归类");

  const openTrash = () => openTrashModal({
    onRestored: async () => {
      loadedOffset = 0;
      await Promise.all([loadOrg(), loadGrid()]);
    },
  });

  // Multi-dimensional facet selectors inside expandable strip (searchable visual popover for styles #988 HP-001)
  let styleFilterPopEl = null;
  let styleFilterPopCleanup = null;
  function closeStyleFilterPopover() {
    if (styleFilterPopCleanup) {
      try { styleFilterPopCleanup(); } catch {}
      styleFilterPopCleanup = null;
    }
    if (styleFilterPopEl && styleFilterPopEl.isConnected) {
      styleFilterPopEl.remove();
    }
    styleFilterPopEl = null;
    styleFilterBtn.setAttribute("aria-expanded", "false");
  }

  function lookupCatalogStyle(styleKey) {
    const k = String(styleKey || "").trim().toUpperCase();
    if (!k) return null;
    const cached = getCachedApi("/api/resources/styles");
    const list = Array.isArray(cached?.items) ? cached.items : [];
    return list.find((s) => {
      const rid = String(resourceId(s) || "").trim().toUpperCase();
      const cc = String(s?.communityCode || "").trim().toUpperCase();
      return rid === k || (cc && cc === k);
    }) || null;
  }

  const styleFilterThumbHost = el("span", { class: "wk-style-filter-thumb-wrap", hidden: true });
  const styleFilterLabelEl = el("span", { class: "wk-style-filter-label" }, "全部画风");
  const styleFilterBtn = el("button", {
    type: "button",
    class: "wk-style-filter-btn",
    "aria-label": "按画风筛选",
    "aria-haspopup": "dialog",
    "aria-expanded": "false",
    onClick: () => {
      if (styleFilterPopEl) {
        closeStyleFilterPopover();
        return;
      }
      openStyleFilterPopover();
    },
  },
    styleFilterThumbHost,
    styleFilterLabelEl,
    el("span", { class: "muted", "aria-hidden": "true" }, "▾")
  );
  bindIntentPrefetch(styleFilterBtn, () => {
    void prefetchApi("/api/resources/styles");
  });

  function syncStyleFilterBtn() {
    const curKey = String(state.style || "").trim();
    clear(styleFilterThumbHost);
    if (!curKey) {
      styleFilterThumbHost.hidden = true;
      styleFilterLabelEl.textContent = "全部画风";
      styleFilterBtn.classList.remove("is-active");
      return;
    }
    styleFilterBtn.classList.add("is-active");
    const facetHit = (facets.styles || []).find((s) => s.key === curKey);
    const catHit = lookupCatalogStyle(curKey);
    const thumbUrl = catHit ? resourceThumbUrl(catHit) : "";
    if (thumbUrl) {
      styleFilterThumbHost.hidden = false;
      styleFilterThumbHost.appendChild(el("img", { class: "wk-style-filter-thumb", src: thumbUrl, alt: "", loading: "lazy" }));
    } else {
      styleFilterThumbHost.hidden = true;
    }
    const displayName = facetHit?.label || (catHit ? `${curKey} · ${resourceName(catHit)}` : curKey);
    styleFilterLabelEl.textContent = displayName;
  }

  function openStyleFilterPopover() {
    closeStyleFilterPopover();
    let query = "";
    const listHost = el("div", { class: "wk-style-filter-list" });

    const applyPickedStyle = (nextKey) => {
      state.style = String(nextKey || "");
      closeStyleFilterPopover();
      syncStyleFilterBtn();
      loadedOffset = 0;
      resetSelection();
      syncToolbarState();
      void loadGrid();
    };

    const renderOptions = () => {
      clear(listHost);
      const q = query.trim().toLowerCase();
      const rawStyles = Array.isArray(facets.styles) ? [...facets.styles] : [];
      if (state.style && !rawStyles.some((s) => s.key === state.style)) {
        rawStyles.unshift({ key: state.style, label: state.style, count: 0 });
      }
      if (!q) {
        const allAct = !state.style;
        listHost.appendChild(el("button", {
          type: "button",
          class: "wk-style-pop-item" + (allAct ? " is-active" : ""),
          onClick: () => applyPickedStyle(""),
        },
          el("span", { class: "wk-style-pop-code" }, "全部"),
          el("span", { class: "wk-style-pop-name" }, allAct ? "✓ 全部画风" : "全部画风")
        ));
      }
      const filtered = q
        ? rawStyles.filter((s) => {
            const cat = lookupCatalogStyle(s.key);
            const hay = `${s.key || ""} ${s.label || ""} ${cat ? resourceName(cat) : ""}`.toLowerCase();
            return hay.includes(q);
          })
        : rawStyles;
      if (!filtered.length) {
        listHost.appendChild(el("div", { class: "muted", style: { padding: "12px 8px", textAlign: "center", fontSize: "12px" } }, "未找到匹配的画风"));
        return;
      }
      filtered.forEach((s) => {
        const isAct = state.style === s.key;
        const cat = lookupCatalogStyle(s.key);
        const thumbUrl = cat ? resourceThumbUrl(cat) : "";
        const labelTxt = s.label || (cat ? `${s.key} · ${resourceName(cat)}` : s.key);
        listHost.appendChild(el("button", {
          type: "button",
          class: "wk-style-pop-item" + (isAct ? " is-active" : ""),
          onClick: () => applyPickedStyle(s.key),
        },
          thumbUrl
            ? el("img", { class: "wk-style-pop-thumb", src: thumbUrl, alt: "", loading: "lazy" })
            : el("span", { class: "wk-style-pop-code" }, String(s.key || "").slice(0, 6)),
          el("span", { class: "wk-style-pop-name" }, isAct ? `✓ ${labelTxt}` : labelTxt),
          s.count > 0 ? el("span", { class: "wk-style-pop-cnt muted" }, String(s.count)) : null
        ));
      });
    };

    const searchInput = el("input", {
      type: "search",
      class: "input input-sm",
      placeholder: "搜画风编号或名称…",
      "aria-label": "搜索画风筛选",
    });
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      renderOptions();
    });
    searchInput.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape" && searchInput.value) {
        e.preventDefault();
        e.stopPropagation();
        searchInput.value = "";
        query = "";
        renderOptions();
      }
    });

    renderOptions();
    const pop = el("div", { class: "wk-style-filter-pop", role: "dialog", "aria-label": "按画风筛选作品" },
      searchInput,
      listHost
    );
    document.body.appendChild(pop);
    const rect = styleFilterBtn.getBoundingClientRect();
    const vw = window.innerWidth || 1280;
    const popW = 280;
    let left = Math.round(rect.left);
    if (left + popW > vw - 12) left = Math.max(12, vw - popW - 12);
    pop.style.width = `${popW}px`;
    pop.style.left = `${Math.max(12, left)}px`;
    pop.style.top = `${Math.round(rect.bottom + 6)}px`;

    styleFilterPopEl = pop;
    styleFilterBtn.setAttribute("aria-expanded", "true");
    requestAnimationFrame(() => searchInput.focus({ preventScroll: true }));

    if (!getCachedApi("/api/resources/styles")) {
      void prefetchApi("/api/resources/styles").then(() => {
        if (styleFilterPopEl === pop && pop.isConnected) {
          renderOptions();
          syncStyleFilterBtn();
        }
      });
    }

    const onDocDown = (ev) => {
      if (!styleFilterBtn.isConnected || (!pop.contains(ev.target) && !styleFilterBtn.contains(ev.target))) {
        closeStyleFilterPopover();
      }
    };
    const onKey = (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Escape") {
        ev.preventDefault();
        closeStyleFilterPopover();
      }
    };
    const raf = requestAnimationFrame(() => {
      document.addEventListener("pointerdown", onDocDown, true);
      document.addEventListener("keydown", onKey, true);
    });
    styleFilterPopCleanup = () => {
      cancelAnimationFrame(raf);
      document.removeEventListener("pointerdown", onDocDown, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }

  const modelSel = el("select", { class: "select select-sm", "aria-label": "按模型筛选" });
  const modeSel = el("select", { class: "select select-sm", "aria-label": "按类型筛选" },
    el("option", { value: "" }, "全部类型"),
    ...[["quick", "快门"], ["single", "单图"], ["series", "系列"], ["article", "文章配图"], ["canvas", "画布"], ["edit", "修订"]].map(([v, l]) =>
      el("option", { value: v, selected: state.mode === v }, l)
    )
  );
  const timeSel = el("select", { class: "select select-sm", "aria-label": "按时间筛选" });
  const pubSel = el("select", { class: "select select-sm", "aria-label": "按发布状态筛选" },
    el("option", { value: "" }, "全部状态"),
    el("option", { value: "1", selected: state.published === "1" }, "已发布"),
    el("option", { value: "0", selected: state.published === "0" }, "仅本地")
  );
  const outcomeSel = el("select", { class: "select select-sm", "aria-label": "按实战反馈筛选" },
    el("option", { value: "" }, "全部反馈"),
    el("option", { value: "hot", selected: state.outcome === "hot" }, "🔥 小爆"),
    el("option", { value: "normal", selected: state.outcome === "normal" }, "👍 正常"),
    el("option", { value: "cold", selected: state.outcome === "cold" }, "❄️ 偏凉")
  );
  const sortSel = el("select", { class: "select select-sm", "aria-label": "排序方式" },
    el("option", { value: "newest", selected: state.sort === "newest" }, "最新优先"),
    el("option", { value: "oldest", selected: state.sort === "oldest" }, "最早优先"),
    el("option", { value: "most_images", selected: state.sort === "most_images" }, "图片最多")
  );

  modelSel.addEventListener("change", () => { state.model = modelSel.value; loadedOffset = 0; resetSelection(); void loadGrid(); });
  modeSel.addEventListener("change", () => { state.mode = modeSel.value; loadedOffset = 0; resetSelection(); void loadGrid(); });
  pubSel.addEventListener("change", () => { state.published = pubSel.value; loadedOffset = 0; resetSelection(); void loadGrid(); });
  outcomeSel.addEventListener("change", () => { state.outcome = outcomeSel.value; loadedOffset = 0; resetSelection(); void loadGrid(); });
  sortSel.addEventListener("change", () => { state.sort = sortSel.value; loadedOffset = 0; resetSelection(); void loadGrid(); });
  timeSel.addEventListener("change", () => {
    const val = timeSel.value;
    if (val.startsWith("days:")) {
      state.days = Number(val.slice(5)) || 0;
      state.month = "";
    } else if (val.startsWith("month:")) {
      state.days = 0;
      state.month = val.slice(6);
    } else {
      state.days = 0;
      state.month = "";
    }
    loadedOffset = 0;
    resetSelection();
    void loadGrid();
  });

  let timer = null;
  const triggerSearchNow = () => {
    clearTimeout(timer);
    if (state.q === searchIn.value && loadedOffset === 0) return;
    state.q = searchIn.value;
    loadedOffset = 0;
    resetSelection();
    void loadGrid();
  };
  searchIn.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      state.q = searchIn.value;
      loadedOffset = 0;
      resetSelection();
      void loadGrid();
    }, 180);
  });
  searchIn.addEventListener("keydown", (e) => {
    if (e.isComposing) return;
    if (e.key === "Enter") {
      e.preventDefault();
      triggerSearchNow();
    } else if (e.key === "Escape" && searchIn.value) {
      e.preventDefault();
      e.stopPropagation();
      clearTimeout(timer);
      searchIn.value = "";
      state.q = "";
      loadedOffset = 0;
      resetSelection();
      void loadGrid();
    }
  });

  const filterBar = el("div", { class: "wk-toolbar" },
    el("div", { class: "wk-toolbar-left" }, sidebarToggleBtn, searchIn, filtersToggleBtn, dateGroupBtn, viewSeg),
    el("div", { class: "wk-toolbar-right" }, batchExportBtn, selectModeBtn, aiOrgBtn)
  );
  const facetsStrip = el("div", { class: "wk-facets-strip", hidden: !state.filtersExpanded },
    el("div", { class: "wk-facet-field" }, el("span", null, "画风"), styleFilterBtn),
    el("label", { class: "wk-facet-field" }, el("span", null, "模型"), modelSel),
    el("label", { class: "wk-facet-field" }, el("span", null, "类型"), modeSel),
    el("label", { class: "wk-facet-field" }, el("span", null, "时间"), timeSel),
    el("label", { class: "wk-facet-field" }, el("span", null, "发布"), pubSel),
    el("label", { class: "wk-facet-field" }, el("span", null, "反馈"), outcomeSel),
    el("label", { class: "wk-facet-field" }, el("span", null, "排序"), sortSel)
  );
  const activeChipsHost = el("div", { class: "wk-active-chips", hidden: true });
  const resultBarHost = el("div", { class: "wk-result-bar", hidden: true });
  const gridHost = el("div", { class: "wk-grid-host" });
  const loadMoreHost = el("div", { class: "wk-load-more-host" });
  const bulkBarHost = el("div", { class: "wk-bulk-bar", hidden: true });

  mainCol.append(filterBar, facetsStrip, activeChipsHost, resultBarHost, gridHost, loadMoreHost, bulkBarHost);

  const virtualCtrl = createVirtualWorksController({
    scrollEl,
    mainCol,
    loadMoreHost,
    onLoadMore: () => void loadGrid({ append: true }),
    onRetryLoadMore: () => {
      loadFailed = false;
      void loadGrid({ append: true });
    },
    onSelectMonth: (mo) => {
      state.month = mo;
      state.days = 0;
      resetScrollToTop();
      loadedOffset = 0;
      resetSelection();
      renderSidebar();
      syncToolbarState();
      void loadGrid();
    },
    getStateSnapshot: () => ({
      loaded: currentItems.length,
      total: totalWorks,
      hasMore: loadedOffset < totalWorks,
      loading: loadingMore,
      loadFailed,
      months: facets.months || [],
      activeMonth: state.month || "",
      hasBulkSelection: selectedIds.size > 0,
    }),
  });
  root._onCardSizeChange = () => virtualCtrl.invalidateHibernatedHeights();

  function countActiveFacetFilters() {
    let n = 0;
    if (state.style) n++;
    if (state.model) n++;
    if (state.mode) n++;
    if (state.days > 0 || state.month) n++;
    if (state.published) n++;
    if (state.outcome) n++;
    if (state.sort && state.sort !== "newest") n++;
    return n;
  }

  function syncToolbarState() {
    const fc = countActiveFacetFilters();
    filtersToggleBtn.textContent = fc > 0 ? `筛选 (${fc})` : "筛选";
    filtersToggleBtn.className = "pill-btn" + (state.filtersExpanded || fc > 0 ? " pill-accent" : "");
    const inSel = selectMode || selectedIds.size > 0;
    selectModeBtn.textContent = inSel ? "☑ 退出多选" : "☑ 批量选择";
    selectModeBtn.className = "pill-btn" + (inSel ? " pill-accent" : "");
    if (!batchExportBtn.disabled) {
      if (selectedIds.size > 0) {
        const selImgCount = countDoneImagesForRunIds(Array.from(selectedIds));
        batchExportBtn.textContent = `📤 批量导出 (${selImgCount}张)`;
        batchExportBtn.className = "pill-btn pill-accent";
      } else {
        batchExportBtn.textContent = "📤 批量导出";
        batchExportBtn.className = "pill-btn";
      }
    }
    modeSel.value = state.mode || "";
    pubSel.value = state.published || "";
    outcomeSel.value = state.outcome || "";
    sortSel.value = state.sort || "newest";
    syncStyleFilterBtn();
    modelSel.value = state.model || "";
    timeSel.value = state.days > 0 ? `days:${state.days}` : (state.month ? `month:${state.month}` : "");
  }

  const selectAllMatching = async (btnEl = null) => {
    if (btnEl) btnEl.disabled = true;
    try {
      const ids = await fetchAllMatchingIDs();
      selectedIds.clear();
      ids.forEach((id) => selectedIds.add(id));
      allMatchingSelected = true;
      selectMode = true;
      toast(`✓ 已选中全部 ${ids.length} 组匹配作品`);
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    } catch (e) {
      toast(e?.message || "获取匹配作品列表失败", { type: "error" });
    } finally {
      if (btnEl) btnEl.disabled = false;
    }
  };

  const resolveActionTargetIDs = async (btnEl = null) => {
    if (selectedIds.size > 0) return Array.from(selectedIds);
    if (btnEl) btnEl.disabled = true;
    try {
      const ids = await fetchAllMatchingIDs();
      if (!ids.length) toast("当前没有匹配的作品");
      return ids;
    } catch (e) {
      toast(e?.message || "获取匹配作品失败", { type: "error" });
      return [];
    } finally {
      if (btnEl) btnEl.disabled = false;
    }
  };

  function renderResultBar() {
    clear(resultBarHost);
    const activeQuery = hasActiveSearchOrFilter();
    const inSel = selectMode || selectedIds.size > 0;
    if ((!activeQuery && !inSel) || totalWorks <= 0) {
      resultBarHost.hidden = true;
      return;
    }
    resultBarHost.hidden = false;

    const qTrim = String(state.q || "").trim();
    const metaParts = [];
    if (qTrim) metaParts.push(`搜索「${qTrim}」找到 ${totalWorks} 组`);
    else metaParts.push(`当前匹配 ${totalWorks} 组`);
    if (selectedIds.size > 0) metaParts.push(`已选 ${selectedIds.size} 组${allMatchingSelected ? "（含未加载页）" : ""}`);

    const allLoadedSelected = currentItems.length > 0 && currentItems.every((r) => selectedIds.has(r.id));
    const selLoadedBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        if (allLoadedSelected && !allMatchingSelected) {
          resetSelection({ exitMode: !selectMode });
        } else {
          allMatchingSelected = false;
          selectMode = true;
          currentItems.forEach((r) => selectedIds.add(r.id));
        }
        syncToolbarState();
        renderResultBar();
        syncSelectionVisuals();
        syncBulkBar();
      },
    }, allLoadedSelected ? "取消全选" : `☑ 全选当前 (${currentItems.length})`);

    const selAllMatchBtn = (totalWorks > currentItems.length && !allMatchingSelected)
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void selectAllMatching(selAllMatchBtn),
        }, `全选全部 ${totalWorks} 组`)
      : null;

    const quickColBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        const ids = await resolveActionTargetIDs(quickColBtn);
        if (!ids.length) return;
        openPickCollectionModal({
          collections: facets.collections || [],
          runIds: ids,
          suggestedName: qTrim,
          onDone: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
        });
      },
    }, selectedIds.size > 0 ? `📁 归入作品集 (${selectedIds.size})` : "📁 全部归入作品集");

    const quickTagBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        const ids = await resolveActionTargetIDs(quickTagBtn);
        if (!ids.length) return;
        openBatchTagModal({
          existingTags: facets.tags || [],
          runIds: ids,
          suggestedTags: parseTagInput(qTrim),
          onDone: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
        });
      },
    }, selectedIds.size > 0 ? `🏷 打标签 (${selectedIds.size})` : "🏷 全部打标签");

    resultBarHost.append(
      el("span", { class: "wk-result-meta" }, metaParts.join(" · ")),
      el("div", { class: "wk-result-acts" }, selLoadedBtn, selAllMatchBtn, quickColBtn, quickTagBtn)
    );
  }

  function populateFacetSelects() {
    syncStyleFilterBtn();

    clear(modelSel);
    modelSel.appendChild(el("option", { value: "" }, "全部模型"));
    (facets.models || []).forEach((m) => {
      modelSel.appendChild(el("option", { value: m.key, selected: state.model === m.key }, `${m.label} (${m.count})`));
    });

    clear(timeSel);
    timeSel.appendChild(el("option", { value: "" }, "全部时间"));
    timeSel.appendChild(el("option", { value: "days:1", selected: state.days === 1 }, "近 24 小时"));
    timeSel.appendChild(el("option", { value: "days:7", selected: state.days === 7 }, "近 7 天"));
    timeSel.appendChild(el("option", { value: "days:30", selected: state.days === 30 }, "近 30 天"));
    (facets.months || []).forEach((mo) => {
      timeSel.appendChild(el("option", { value: `month:${mo.key}`, selected: state.month === mo.key }, `${mo.key} (${mo.count})`));
    });
  }

  function clearAllFilters() {
    state.q = "";
    state.mode = "";
    state.starred = false;
    state.published = "";
    state.collectionId = "";
    state.tags = [];
    state.style = "";
    state.model = "";
    state.outcome = "";
    state.days = 0;
    state.month = "";
    state.sort = "newest";
    searchIn.value = "";
    loadedOffset = 0;
    resetSelection();
    renderSidebar();
    syncToolbarState();
    void loadGrid();
  }

  function renderActiveChips() {
    clear(activeChipsHost);
    const chips = [];
    const addChip = (label, onRemove) => chips.push(el("button", {
      type: "button",
      class: "wk-active-chip",
      onClick: () => { onRemove(); loadedOffset = 0; resetSelection(); renderSidebar(); syncToolbarState(); void loadGrid(); },
    }, label, el("span", { class: "wk-chip-x" }, "×")));

    if (state.collectionId === "__unorganized__") addChip("未归类", () => { state.collectionId = ""; });
    else if (state.collectionId) {
      const col = (facets.collections || []).find((c) => c.id === state.collectionId);
      addChip(`作品集：${col?.name || state.collectionId}`, () => { state.collectionId = ""; });
    }
    if (state.starred) addChip("★ 星标精选", () => { state.starred = false; });
    (state.tags || []).forEach((tg) => addChip(`#${tg}`, () => { state.tags = state.tags.filter((x) => x !== tg); }));
    if (state.style) addChip(`画风：${state.style}`, () => { state.style = ""; });
    if (state.model) {
      const m = (facets.models || []).find((x) => x.key === state.model);
      addChip(`模型：${m?.label || state.model}`, () => { state.model = ""; });
    }
    if (state.mode) addChip(`类型：${modeLabel(state.mode)}`, () => { state.mode = ""; });
    if (state.days > 0) addChip(`近 ${state.days} 天`, () => { state.days = 0; });
    if (state.month) addChip(`月份：${state.month}`, () => { state.month = ""; });
    if (state.published) addChip(state.published === "1" ? "已发布" : "仅本地", () => { state.published = ""; });
    if (state.outcome) addChip(`反馈：${state.outcome}`, () => { state.outcome = ""; });

    if (!chips.length) {
      activeChipsHost.hidden = true;
      return;
    }
    activeChipsHost.hidden = false;
    activeChipsHost.append(...chips, el("button", {
      type: "button",
      class: "btn-link wk-clear-all",
      onClick: clearAllFilters,
    }, "清除全部"));
  }

  function renderSidebar() {
    clear(sidebarHost);
    sidebarHost.appendChild(renderOrgSidebar({
      facets,
      state,
      onSelectSmart: (key) => {
        if (key === "missing") {
          state.missingOnly = true;
          state.collectionId = "";
          state.starred = false;
          state.outcome = "";
          state.days = 0;
          resetScrollToTop();
          resetSelection({ exitMode: true });
          renderSidebar();
          syncToolbarState();
          void enterMissingWorkbench();
          return;
        }
        state.missingOnly = false;
        state.collectionId = key === "unorganized" ? "__unorganized__" : "";
        state.starred = key === "starred";
        state.outcome = key === "hot" ? "hot" : "";
        state.days = key === "recent7d" ? 7 : 0;
        if (key === "recent7d") state.month = "";
        resetScrollToTop();
        loadedOffset = 0;
        resetSelection();
        renderSidebar();
        syncToolbarState();
        void loadGrid();
      },
      onSelectCollection: (cid) => {
        state.missingOnly = false;
        state.collectionId = state.collectionId === cid ? "" : cid;
        state.starred = false;
        state.outcome = "";
        state.days = 0;
        resetScrollToTop();
        loadedOffset = 0;
        resetSelection();
        renderSidebar();
        syncToolbarState();
        void loadGrid();
      },
      onToggleTag: (tag) => {
        state.missingOnly = false;
        if (state.tags.includes(tag)) state.tags = state.tags.filter((x) => x !== tag);
        else state.tags = [...state.tags, tag];
        resetScrollToTop();
        loadedOffset = 0;
        resetSelection();
        renderSidebar();
        void loadGrid();
      },
      onCreateCollection: () => openCollectionEditorModal({
        onSaved: async () => { await loadOrg(); },
      }),
      onEditCollection: (col) => openCollectionEditorModal({
        collection: col,
        onSaved: async () => { await loadOrg(); },
      }),
      onDeleteCollection: async (col) => {
        const ok = await confirmModal("删除作品集", `确定删除虚拟作品集「${col.name}」吗？\n\n仅移除分组关系，绝不会删除任何作品记录或本地硬盘原图。`, "删除分组");
        if (!ok) return;
        try {
          await api("DELETE", `/api/works/collections/${encodeURIComponent(col.id)}`);
          if (state.collectionId === col.id) state.collectionId = "";
          toast(`✓ 已删除作品集「${col.name}」（原图均已保留）`);
          await Promise.all([loadOrg(), loadGrid()]);
        } catch (e) {
          toast(e?.message || "删除作品集失败", { type: "error" });
        }
      },
      onDropRunsOnCollection: async (col, runIds) => {
        try {
          await api("POST", `/api/works/collections/${encodeURIComponent(col.id)}/items`, { runIds, action: "add" });
          inkFeedback(`已归入「${col.name}」`, { icon: "check" });
          await Promise.all([loadOrg(), loadGrid({ silent: true })]);
        } catch (e) {
          toast(e?.message || "归入作品集失败", { type: "error" });
        }
      },
      onOpenTrash: openTrash,
      onQuickOrganize: () => openAIOrganizeModal({
        scope: "unorganized",
        onApplied: async () => {
          loadedOffset = 0;
          await Promise.all([loadOrg(), loadGrid()]);
        },
      }),
    }));
  }

  function syncSelectionVisuals() {
    const inSel = selectMode || selectedIds.size > 0;
    gridHost.querySelectorAll(".work-local-card").forEach((card) => {
      card.classList.toggle("is-select-mode", inSel);
      const stackIdsStr = card.dataset.stackRunIds || "";
      const btn = card.querySelector(".wk-card-check");
      if (stackIdsStr) {
        const sIds = stackIdsStr.split(",").filter(Boolean);
        const allS = sIds.length > 0 && sIds.every((id) => selectedIds.has(id));
        const someS = !allS && sIds.some((id) => selectedIds.has(id));
        card.classList.toggle("is-selected", allS || someS);
        if (btn) {
          btn.classList.toggle("is-checked", allS);
          btn.classList.toggle("is-partial", someS);
          btn.textContent = allS ? "✓" : (someS ? "−" : "");
        }
      } else {
        const rid = card.dataset.runId || "";
        const sel = Boolean(rid && selectedIds.has(rid));
        card.classList.toggle("is-selected", sel);
        if (btn) {
          btn.classList.toggle("is-checked", sel);
          btn.textContent = sel ? "✓" : "";
        }
      }
      const dock = card.querySelector(".wk-card-hover-dock");
      if (dock) dock.hidden = inSel;
    });
    virtualCtrl.getSections().forEach((sec) => {
      sec.syncHeaderSel?.();
    });
    virtualCtrl.syncHud();
  }

  function toggleRunSelection(runId, shiftKey = false) {
    if (shiftKey && lastSelectedId && lastSelectedId !== runId) {
      const idxA = currentItems.findIndex((r) => r.id === lastSelectedId);
      const idxB = currentItems.findIndex((r) => r.id === runId);
      if (idxA >= 0 && idxB >= 0) {
        const [lo, hi] = idxA < idxB ? [idxA, idxB] : [idxB, idxA];
        for (let i = lo; i <= hi; i++) selectedIds.add(currentItems[i].id);
        lastSelectedId = runId;
        selectMode = true;
        syncToolbarState();
        renderResultBar();
        syncSelectionVisuals();
        syncBulkBar();
        return;
      }
    }
    if (selectedIds.has(runId)) {
      selectedIds.delete(runId);
      allMatchingSelected = false;
    } else {
      selectedIds.add(runId);
      selectMode = true;
    }
    lastSelectedId = runId;
    syncToolbarState();
    renderResultBar();
    syncSelectionVisuals();
    syncBulkBar();
  }

  function syncBulkBar() {
    clear(bulkBarHost);
    const ids = Array.from(selectedIds);
    if (!ids.length) {
      bulkBarHost.hidden = true;
      virtualCtrl.syncHud();
      return;
    }
    bulkBarHost.hidden = false;
    virtualCtrl.syncHud();
    const isInsideRealCollection = Boolean(state.collectionId && state.collectionId !== "__unorganized__");
    const allLoadedSelected = currentItems.length > 0 && currentItems.every((r) => selectedIds.has(r.id));
    const qTrim = String(state.q || "").trim();

    const selAllMatchInBulk = (totalWorks > currentItems.length && allLoadedSelected && !allMatchingSelected)
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => void selectAllMatching(selAllMatchInBulk),
        }, `选中全部 ${totalWorks} 组匹配`)
      : null;

    const pickedForCompare = ids.map((id) => currentItems.find((r) => r.id === id)).filter(Boolean);
    const compareBtn = (pickedForCompare.length >= 2 && pickedForCompare.length <= 4)
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          title: "并排同步缩放对比选中的 2–4 组候选图，一键标星胜出或淘汰废片",
          onClick: () => openWorksCompareModal({
            runs: pickedForCompare,
            imgRev: state.imgRev,
            onMutated: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
            onOpenDetail: (rid) => openRunDetail(rid, ctx, async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); }),
          }),
        }, `⚖ 并排对比 (${pickedForCompare.length})`)
      : null;

    const pickedFirst = ids.length ? currentItems.find((r) => r.id === ids[0]) : null;
    const selectedDoneImgCount = countDoneImagesForRunIds(ids);
    const bulkExportBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      title: "批量导出选中作品的图片（导出原图到文件夹、存到下载目录或打包 ZIP）",
      onClick: () => {
        openBatchExportPopover(bulkExportBtn, {
          runIds: ids,
          count: selectedDoneImgCount,
          title: ids.length === 1 ? (cleanWorkTitleForStack(pickedFirst?.title) || "作品导出") : `作品批量导出_${ids.length}组`,
          allowGroupByWork: ids.length > 1,
          defaultGroupByWork: ids.length > 1,
          onBusyChange: (busy) => {
            bulkExportBtn.disabled = busy;
            bulkExportBtn.textContent = busy ? "导出中…" : `📤 批量导出 (${selectedDoneImgCount}张)`;
          },
        });
      },
    }, `📤 批量导出 (${selectedDoneImgCount}张)`);

    const bulkItems = [
      el("span", { class: "wk-bulk-count" }, `已选 ${ids.length} 组`),
      selAllMatchInBulk,
      compareBtn,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          if (allLoadedSelected && !allMatchingSelected) {
            selectedIds.clear();
          } else {
            allMatchingSelected = false;
            currentItems.forEach((r) => selectedIds.add(r.id));
          }
          syncToolbarState();
          renderResultBar();
          syncSelectionVisuals();
          syncBulkBar();
        },
      }, allLoadedSelected ? "取消全选" : "全选已加载"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openPickCollectionModal({
          collections: facets.collections || [],
          runIds: ids,
          suggestedName: qTrim,
          onDone: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
        }),
      }, "📁 加入作品集"),
      isInsideRealCollection ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          try {
            await api("POST", `/api/works/collections/${encodeURIComponent(state.collectionId)}/items`, { runIds: ids, action: "remove" });
            resetSelection();
            toast("已从当前作品集移出（原图仍保留在作品库）");
            await Promise.all([loadOrg(), loadGrid()]);
          } catch (e) { toast(e?.message || "移出失败", { type: "error" }); }
        },
      }, "移出本作品集") : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openBatchTagModal({
          existingTags: facets.tags || [],
          runIds: ids,
          suggestedTags: parseTagInput(qTrim),
          onDone: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
        }),
      }, "🏷 打标签"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          try {
            await api("POST", "/api/works/batch-star", { runIds: ids, starred: true });
            toast(`★ 已星标 ${ids.length} 组作品`);
            await Promise.all([loadOrg(), loadGrid({ silent: true })]);
          } catch (e) { toast(e?.message || "星标失败", { type: "error" }); }
        },
      }, "★ 星标"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "将选中作品的成图打包为一条笔记草稿，进入编辑器排顺序与配文案",
        onClick: async () => {
          const pickedRuns = ids.map((id) => currentItems.find((r) => r.id === id)).filter(Boolean);
          const refs = [];
          for (const run of pickedRuns) {
            for (const im of (run.images || [])) {
              if (im.status === "done" && im.path && refs.length < 18) {
                refs.push({ runId: run.id, imageId: im.id });
              }
            }
          }
          if (!refs.length) {
            toast("选中作品暂无可用成图，请先加载或重新选择");
            return;
          }
          try {
            const firstTitle = pickedRuns[0]?.title || "新笔记";
            const res = await api("POST", "/api/posts", {
              platform: "xiaohongshu",
              title: firstTitle.slice(0, 20),
              images: refs,
            });
            if (res?.post?.id) {
              resetSelection({ exitMode: true });
              toast(`✓ 已用 ${refs.length} 张图创建笔记草稿`);
              renderWorks(root, ctx, { openPost: res.post.id });
            }
          } catch (e) { toast(e?.message || "生成笔记失败", { type: "error" }); }
        },
      }, "📝 生成笔记"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        title: "将选中作品的成图直接同步到小红书、抖音图文、微信公众号贴图（小绿书）等平台草稿箱/待发编辑页",
        onClick: () => {
          const pickedRuns = ids.map((id) => currentItems.find((r) => r.id === id)).filter(Boolean);
          const media = [];
          for (const run of pickedRuns) {
            for (const im of (run.images || [])) {
              if (im.status === "done" && im.path && media.length < 20) {
                const idx = media.length;
                media.push({
                  path: im.path,
                  role: idx === 0 ? "cover" : "slide",
                  filename: String(im.path || "").split(/[\\/]/).pop() || `slide_${idx + 1}.png`,
                  placeholder: `local://${idx}`,
                });
              }
            }
          }
          if (!media.length) {
            toast("选中作品暂无可用成图，请先加载或重新选择");
            return;
          }
          const firstRun = pickedRuns[0] || {};
          const firstTitle = String(firstRun.title || "图文笔记").trim();
          const firstImg = (firstRun.images || []).find((im) => im.status === "done" && im.path);
          const firstPrompt = String(firstRun.originalRequest || firstRun.theme || firstRun.prompt || firstImg?.theme || firstImg?.prompt || "").trim();
          const firstTags = Array.isArray(firstRun.tags) ? firstRun.tags.filter(Boolean) : [];
          openPublishModal({
            source: "post",
            draftKey: `works_batch:${ids.slice(0, 4).join("_")}`,
            title: Array.from(firstTitle).slice(0, 20).join(""),
            plainText: firstPrompt,
            markdown: firstPrompt,
            tags: firstTags,
            media,
            defaultTargets: ["xiaohongshu"],
          });
        },
      }, "🚀 发图文笔记"),
      bulkExportBtn,
      el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        onClick: () => {
          showModal("批量删除本地作品", el("p", null, `确定将选中的 ${ids.length} 组生图历史移至 .trash 回收站？`), [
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
                  syncBulkBar();
                  toast(`已将 ${r.deleted ?? deletedIds.length} 组记录移至 .trash 回收站`, {
                    duration: 5500,
                    actionLabel: "撤销恢复",
                    onAction: async () => {
                      try {
                        await api("POST", "/api/works/restore", { ids: deletedIds });
                        toast(`✓ 已恢复 ${deletedIds.length} 组作品`);
                        await Promise.all([loadOrg(), loadGrid()]);
                      } catch (re) { toast(re?.message || "恢复失败"); }
                    },
                  });
                  await Promise.all([loadOrg(), loadGrid()]);
                } catch (e) { toast(e.message || "删除失败"); }
              },
            }, `确认删除 (${ids.length})`),
          ]);
        },
      }, "🗑 删除"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          resetSelection({ exitMode: true });
          syncToolbarState();
          renderResultBar();
          syncSelectionVisuals();
          syncBulkBar();
        },
      }, "完成"),
    ];
    bulkBarHost.append(...bulkItems.filter(Boolean));
  }

  function renderLoadMoreBar() {
    virtualCtrl.renderFooter({
      loaded: currentItems.length,
      total: totalWorks,
      hasMore: loadedOffset < totalWorks,
      loading: loadingMore,
      loadFailed,
    });
    virtualCtrl.syncHud();
  }

  function buildRunCard(run, navCtx = null) {
    const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
    const im = doneImgs[0];
    const src = versionedLocalImg(im.thumb || im.path, state.imgRev, 480);
    const fallbackSrc = im.thumb && im.path && im.thumb !== im.path ? versionedLocalImg(im.path, state.imgRev, 480) : "";
    const runMeta = parseRunMeta(run);
    const isDirectCard = Boolean(runMeta.directPrompt);
    const isSelected = selectedIds.has(run.id);
    const cleanTitle = cleanWorkTitleForStack(run.title) || "未命名作品";
    const modelShort = shortModelLabel(run.modelLabel || run.model);

    let armed = false;
    let armTimer = null;
    const quickStarBtn = el("button", {
      type: "button",
      class: "wk-hover-btn" + (run.starred ? " is-active" : ""),
      title: run.starred ? "取消星标" : "标星精选 (S)",
      "aria-label": run.starred ? "取消星标" : "标星精选",
      onClick: async (e) => {
        e.stopPropagation();
        const next = !run.starred;
        try {
          await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, { starred: next });
          run.starred = next;
          quickStarBtn.textContent = next ? "★" : "☆";
          quickStarBtn.classList.toggle("is-active", next);
          quickStarBtn.title = next ? "取消星标" : "标星精选 (S)";
          titleNameEl.textContent = (next ? "★ " : "") + cleanTitle;
          if (next) inkFeedback("已标星", { icon: "star", tone: "seal" });
          void loadOrg();
        } catch (err) { toast(err?.message || "标星失败"); }
      },
    }, run.starred ? "★" : "☆");

    const quickCopyBtn = el("button", {
      type: "button",
      class: "wk-hover-btn",
      title: "复制封面图片到剪贴板",
      "aria-label": "复制图片",
      onClick: async (e) => {
        e.stopPropagation();
        if (!im?.id) return;
        try {
          await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
          inkFeedback("已复制图片", { icon: "copy" });
        } catch (err) { toast(err?.message || "复制失败"); }
      },
    }, "📋");

    const quickWechatBtn = el("button", {
      type: "button",
      class: "wk-hover-btn",
      title: "按住拖进微信 / 桌面，或单击复制图片",
      "aria-label": "拖到微信",
      onClick: async (e) => {
        e.stopPropagation();
        if (Date.now() - (quickWechatBtn._lastMediaDragAt || 0) < 400) return;
        if (!im?.id) return;
        try {
          await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
          inkFeedback("已复制，也可直接按住拖进微信", { icon: "copy" });
        } catch (err) { toast(err?.message || "复制失败"); }
      },
    }, "💬");
    bindNativeMediaDrag(quickWechatBtn, () => ({ kind: "image", path: im?.path || "", title: cleanTitle }));

    const quickDelBtn = el("button", {
      type: "button",
      class: "wk-hover-btn is-del",
      title: "删除此作品（移入回收站）",
      "aria-label": `删除 ${cleanTitle}`,
      onClick: async (e) => {
        e.stopPropagation();
        if (!armed) {
          armed = true;
          quickDelBtn.textContent = "确认?";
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
                await Promise.all([loadOrg(), loadGrid()]);
              } catch (re) { toast(re?.message || "恢复失败"); }
            },
          });
          await Promise.all([loadOrg(), loadGrid()]);
        } catch (err) { toast(err.message || "删除失败"); }
      },
    }, "🗑");

    const quickExportBtn = doneImgs.length >= 2 ? el("button", {
      type: "button",
      class: "wk-hover-btn wk-card-export-btn",
      title: `批量导出这组 ${doneImgs.length} 张图片`,
      "aria-label": `批量导出这组 ${doneImgs.length} 张图片`,
      onClick: (e) => {
        e.stopPropagation();
        openBatchExportPopover(quickExportBtn, {
          runIds: [run.id],
          items: doneImgs.map((x, i) => ({
            imageId: x.id,
            path: x.path,
            title: cleanWorkTitleForStack(x.title || x.theme || `${cleanTitle}_${i + 1}`),
            group: cleanTitle,
          })),
          count: doneImgs.length,
          title: cleanTitle,
          allowGroupByWork: false,
          defaultGroupByWork: false,
          onBusyChange: (busy) => {
            quickExportBtn.disabled = busy;
            quickExportBtn.textContent = busy ? "…" : "📤";
          },
        });
      },
    }, "📤") : null;

    const hoverDock = el("div", { class: "wk-card-hover-dock", onClick: (e) => e.stopPropagation() },
      quickStarBtn,
      quickExportBtn,
      quickCopyBtn,
      quickWechatBtn,
      quickDelBtn
    );

    const checkBtn = el("button", {
      type: "button",
      class: "wk-card-check" + (isSelected ? " is-checked" : ""),
      title: "勾选多选（按住 Shift 可连选，选中 2–4 张可并排对比）",
      "aria-label": isSelected ? "取消选择" : "选择此作品",
      onClick: (e) => {
        e.stopPropagation();
        toggleRunSelection(run.id, e.shiftKey);
      },
    }, isSelected ? "✓" : "");

    const colDots = (run.collectionIds || [])
      .map((cid) => (facets.collections || []).find((c) => c.id === cid))
      .filter(Boolean)
      .slice(0, 4);
    const tagChips = (run.tags || []).slice(0, 2);
    const hasOrgRow = colDots.length > 0 || tagChips.length > 0;
    const titleNameEl = el("div", { class: "style-name" }, (run.starred ? "★ " : "") + cleanTitle);

    hoverDock.hidden = selectMode || selectedIds.size > 0;
    const thumbImg = applyThumbAspectRatio(
      bindLocalImgFallback(
        el("img", { class: "style-thumb", src, alt: cleanTitle, loading: "lazy", draggable: "false" }),
        { fallbackSrc }
      ),
      im.width,
      im.height
    );
    const card = el("div", {
      class: "style-card work-local-card" + ((selectMode || selectedIds.size > 0) ? " is-select-mode" : "") + (isSelected ? " is-selected" : ""),
      dataset: { runId: run.id },
      draggable: "true",
      onClick: (e) => {
        if (selectMode || selectedIds.size > 0 || e.shiftKey) {
          toggleRunSelection(run.id, e.shiftKey);
          return;
        }
        openRunDetail(run.id, ctx, async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); }, navCtx);
      },
    },
      checkBtn,
      doneImgs.length > 1 ? el("span", { class: "wk-multi-badge", title: `本组包含 ${doneImgs.length} 张成图` }, `🖼 ${doneImgs.length} 张`) : null,
      hoverDock,
      thumbImg,
      el("div", { class: "style-body" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", flexWrap: "wrap" } },
          el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
            isDirectCard
              ? el("span", { class: "badge badge-direct" }, "⚡ 直出")
              : el("span", { class: "badge" }, modeLabel(run.mode || "single")),
            (() => {
              const oc = runMeta?.outcome;
              if (!oc || !oc.rating) return null;
              if (oc.rating === "hot") return el("span", { class: "work-outcome-badge is-hot", title: "已标记为实战小爆" }, "🔥 小爆");
              if (oc.rating === "normal") return el("span", { class: "work-outcome-badge is-normal", title: "已标记为实战正常" }, "👍 正常");
              if (oc.rating === "cold") return el("span", { class: "work-outcome-badge is-cold", title: "已标记为实战偏凉" }, "❄️ 偏凉");
              return null;
            })()
          ),
          run.publishedWorkId ? el("span", { class: "badge badge-ok" }, "已发布") : null
        ),
        titleNameEl,
        el("div", { class: "muted", style: { fontSize: "11.5px" } },
          [modelShort, doneImgs.length > 1 ? `${doneImgs.length} 张` : ""].filter(Boolean).join(" · ")
        ),
        hasOrgRow ? el("div", { class: "wk-card-org-row" },
          ...colDots.map((c) => el("span", { class: "wk-col-dot", style: { background: c.color || "#B74227" }, title: `作品集：${c.name}` })),
          ...tagChips.map((t) => el("span", { class: "wk-card-tag" }, `#${t}`))
        ) : null
      )
    );

    card.addEventListener("pointerenter", () => { hoveredRunId = run.id; });
    card.addEventListener("pointerleave", () => { if (hoveredRunId === run.id) hoveredRunId = ""; });
    card.addEventListener("dragstart", (e) => {
      if (e.target && e.target.closest?.(".wk-card-hover-dock")) return;
      const dragIds = isSelected ? Array.from(selectedIds) : [run.id];
      e.dataTransfer?.setData(ORG_DRAG_MIME, JSON.stringify(dragIds));
      if (e.dataTransfer) e.dataTransfer.effectAllowed = "copy";
      card.classList.add("is-dragging");
    });
    card.addEventListener("dragend", () => {
      card.classList.remove("is-dragging");
    });
    return card;
  }

  function buildStackCard(stack) {
    const stackRunIds = stack.runs.map((r) => r.id);
    const allSelected = stackRunIds.length > 0 && stackRunIds.every((id) => selectedIds.has(id));
    const someSelected = !allSelected && stackRunIds.some((id) => selectedIds.has(id));
    const coverEntry = stack.images[0];
    const coverImg = coverEntry?.im;
    const src = coverImg ? versionedLocalImg(coverImg.thumb || coverImg.path, state.imgRev, 480) : "";
    const fallbackSrc = coverImg?.thumb && coverImg?.path && coverImg.thumb !== coverImg.path ? versionedLocalImg(coverImg.path, state.imgRev, 480) : "";
    const peekEntries = stack.images.slice(1, 4);
    const kindBadge = stack.sourceDoc?.kind === "article"
      ? "📝 文章配图叠"
      : (stack.sourceDoc?.kind === "canvas" || stack.mode === "canvas" ? "🎨 画布项目叠" : `📚 ${modeLabel(stack.mode)}叠`);

    const toggleStackSel = () => {
      const curAllSelected = stackRunIds.length > 0 && stackRunIds.every((id) => selectedIds.has(id));
      if (curAllSelected) {
        stackRunIds.forEach((id) => selectedIds.delete(id));
        allMatchingSelected = false;
      } else {
        stackRunIds.forEach((id) => selectedIds.add(id));
        selectMode = true;
      }
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    };

    const checkBtn = el("button", {
      type: "button",
      class: "wk-card-check" + (allSelected ? " is-checked" : (someSelected ? " is-partial" : "")),
      title: allSelected ? "取消勾选整叠作品" : `勾选本叠全部 ${stackRunIds.length} 组作品`,
      onClick: (e) => {
        e.stopPropagation();
        toggleStackSel();
      },
    }, allSelected ? "✓" : (someSelected ? "−" : ""));

    const openStack = () => openStackViewerModal({
      stack,
      ctx,
      facets,
      imgRev: state.imgRev,
      onChanged: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
      onOpenRun: (rid) => {
        const idx = stackRunIds.indexOf(rid);
        openRunDetail(
          rid,
          ctx,
          async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
          { runIds: stackRunIds, runs: stack.runs, index: Math.max(0, idx), facets }
        );
      },
      onCompare: (cmpRuns) => openWorksCompareModal({
        runs: cmpRuns,
        imgRev: state.imgRev,
        onMutated: async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); },
        onOpenDetail: (rid) => openRunDetail(rid, ctx, async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); }),
      }),
    });

    const stackExportCount = stack.images.length || stack.totalImages || 0;
    const stackQuickExportBtn = stackExportCount > 0 ? el("button", {
      type: "button",
      class: "wk-hover-btn wk-card-export-btn",
      title: `批量导出这组 ${stackExportCount} 张图片`,
      "aria-label": `批量导出这组 ${stackExportCount} 张图片`,
      onClick: (e) => {
        e.stopPropagation();
        openBatchExportPopover(stackQuickExportBtn, {
          runIds: stackRunIds,
          items: (stack.images || []).map((entry, i) => ({
            imageId: entry.im.id,
            path: entry.im.path,
            title: cleanWorkTitleForStack(entry.im.title || entry.im.theme || entry.run.title || `${stack.title}_${i + 1}`),
            group: cleanWorkTitleForStack(entry.run.title) || stack.title || "未命名作品",
          })),
          count: stackExportCount,
          title: stack.title || "系列作品导出",
          allowGroupByWork: stack.runs.length > 1,
          defaultGroupByWork: stack.runs.length > 1,
          onBusyChange: (busy) => {
            stackQuickExportBtn.disabled = busy;
            stackQuickExportBtn.textContent = busy ? "…" : "📤";
          },
        });
      },
    }, "📤") : null;

    const stackHoverDock = stackQuickExportBtn
      ? el("div", { class: "wk-card-hover-dock", style: { top: "34px" }, onClick: (e) => e.stopPropagation() }, stackQuickExportBtn)
      : null;
    if (stackHoverDock) {
      stackHoverDock.hidden = selectMode || selectedIds.size > 0;
    }

    const stackThumbImg = applyThumbAspectRatio(
      bindLocalImgFallback(
        el("img", { class: "style-thumb", src, alt: stack.title, loading: "lazy", draggable: "false" }),
        { fallbackSrc }
      ),
      coverImg?.width,
      coverImg?.height
    );
    const card = el("div", {
      class: "style-card work-local-card wk-stack-card" + ((selectMode || selectedIds.size > 0) ? " is-select-mode" : "") + ((allSelected || someSelected) ? " is-selected" : ""),
      dataset: { stackKey: stack.key, stackRunIds: stackRunIds.join(",") },
      draggable: "true",
      onClick: (e) => {
        if (selectMode || selectedIds.size > 0 || e.shiftKey) {
          toggleStackSel();
          return;
        }
        openStack();
      },
    },
      checkBtn,
      el("span", { class: "wk-stack-badge", title: `同一项目聚合：共 ${stack.totalImages} 张图 / ${stack.runs.length} 组任务` },
        `📚 ${stack.totalImages} 张 · ${stack.runs.length} 组`
      ),
      stackHoverDock,
      stackThumbImg,
      peekEntries.length ? (() => {
        const peeksWrap = el("div", { class: "wk-stack-peeks" });
        let alivePeeks = peekEntries.length;
        peekEntries.forEach((pe) => {
          const pImg = el("img", {
            src: versionedLocalImg(pe.im.thumb || pe.im.path, state.imgRev, 180),
            alt: "",
            loading: "lazy",
            draggable: "false",
            onError: () => {
              pImg.style.display = "none";
              alivePeeks--;
              if (alivePeeks <= 0) peeksWrap.hidden = true;
            },
          });
          peeksWrap.appendChild(pImg);
        });
        return peeksWrap;
      })() : null,
      el("div", { class: "style-body" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge wk-stack-kind-badge" }, kindBadge),
          stack.starredCount > 0 ? el("span", { class: "muted", style: { fontSize: "11px" } }, `★ ${stack.starredCount}`) : null
        ),
        el("div", { class: "style-name" }, stack.title || "未命名项目叠"),
        el("div", { class: "muted", style: { fontSize: "11.5px" } },
          `点击展开故事板 · ${shortModelLabel(stack.coverRun?.modelLabel || stack.coverRun?.model) || modeLabel(stack.mode)}`
        )
      )
    );

    card.addEventListener("pointerenter", () => { hoveredRunId = stack.coverRun?.id || ""; });
    card.addEventListener("pointerleave", () => { if (hoveredRunId === stack.coverRun?.id) hoveredRunId = ""; });
    card.addEventListener("dragstart", (e) => {
      if (e.target && e.target.closest?.(".wk-card-hover-dock")) return;
      e.dataTransfer?.setData(ORG_DRAG_MIME, JSON.stringify(stackRunIds));
      if (e.dataTransfer) e.dataTransfer.effectAllowed = "copy";
      card.classList.add("is-dragging");
    });
    card.addEventListener("dragend", () => { card.classList.remove("is-dragging"); });
    return card;
  }

  function buildFlatImageCard(entry, flatList, flatIdx) {
    const { run, im, idx, total } = entry;
    const src = versionedLocalImg(im.thumb || im.path, state.imgRev, 480);
    const fallbackSrc = im.thumb && im.path && im.thumb !== im.path ? versionedLocalImg(im.path, state.imgRev, 480) : "";
    const isSelected = selectedIds.has(run.id);
    const cleanImgTitle = cleanWorkTitleForStack(im.theme || run.title) || "未命名图片";
    const cleanRunTitle = cleanWorkTitleForStack(run.title) || modeLabel(run.mode || "single");

    const checkBtn = el("button", {
      type: "button",
      class: "wk-card-check" + (isSelected ? " is-checked" : ""),
      title: "选中所属作品组",
      onClick: (e) => {
        e.stopPropagation();
        toggleRunSelection(run.id, e.shiftKey);
      },
    }, isSelected ? "✓" : "");

    const detailBtn = el("button", {
      type: "button",
      class: "wk-flat-detail-btn",
      title: "查看配方与作品详情",
      onClick: (e) => {
        e.stopPropagation();
        const runIds = currentItems.map((r) => r.id);
        openRunDetail(run.id, ctx, async () => { await Promise.all([loadOrg(), loadGrid({ silent: true })]); }, { runIds, runs: currentItems, index: Math.max(0, runIds.indexOf(run.id)), facets });
      },
    }, "配方");

    const flatThumbImg = applyThumbAspectRatio(
      bindLocalImgFallback(
        el("img", { class: "style-thumb", src, alt: cleanImgTitle, loading: "lazy", draggable: "false" }),
        { fallbackSrc }
      ),
      im.width,
      im.height
    );
    const card = el("div", {
      class: "style-card work-local-card wk-flat-card" + ((selectMode || selectedIds.size > 0) ? " is-select-mode" : "") + (isSelected ? " is-selected" : ""),
      dataset: { runId: run.id },
      draggable: "true",
      onClick: (e) => {
        if (selectMode || selectedIds.size > 0 || e.shiftKey) {
          toggleRunSelection(run.id, e.shiftKey);
          return;
        }
        openMediaLightbox({
          items: flatList.map((it) => ({
            path: it.im.path,
            title: cleanWorkTitleForStack(it.im.theme || it.run.title) || "未命名作品",
            subtitle: `${cleanWorkTitleForStack(it.run.title) || ""} (${it.idx + 1}/${it.total})`,
          })),
          index: flatIdx,
          title: "单图平铺预览",
        });
      },
    },
      checkBtn,
      detailBtn,
      total > 1 ? el("span", { class: "wk-flat-idx" }, `${idx + 1}/${total}`) : null,
      flatThumbImg,
      el("div", { class: "style-body" },
        el("div", { class: "style-name" }, (run.starred ? "★ " : "") + cleanImgTitle),
        el("div", { class: "muted", style: { fontSize: "11px" } }, `${modeLabel(run.mode || "single")} · ${cleanRunTitle}`)
      )
    );

    card.addEventListener("pointerenter", () => { hoveredRunId = run.id; });
    card.addEventListener("pointerleave", () => { if (hoveredRunId === run.id) hoveredRunId = ""; });
    card.addEventListener("dragstart", (e) => {
      const dragIds = isSelected ? Array.from(selectedIds) : [run.id];
      e.dataTransfer?.setData(ORG_DRAG_MIME, JSON.stringify(dragIds));
      if (e.dataTransfer) e.dataTransfer.effectAllowed = "copy";
    });
    return card;
  }

  const sectionMap = new Map();
  const stackIndexMap = new Map(); // stack.key -> { sec, itemIdx, runsLen }
  let liveFlatEntries = [];

  const ensureMoreWorks = async () => {
    if (loadingMore || loadedOffset >= totalWorks) return false;
    const beforeLen = currentItems.length;
    await loadGrid({ append: true, silent: true });
    return currentItems.length > beforeLen;
  };

  const navCtxFor = (runId) => ({
    runIds: liveNavRunIds,
    runs: currentItems,
    index: Math.max(0, liveNavRunIds.indexOf(runId)),
    facets,
    ensureMore: ensureMoreWorks,
  });

  function formatSectionCount(sec) {
    if (sec.mode === "stacks") {
      const collapsedStacks = sec.items.filter((st) => st.isStack).length;
      const runCount = sec.items.reduce((sum, st) => sum + st.runs.length, 0);
      return collapsedStacks > 0
        ? `${sec.items.length} 项（含 ${collapsedStacks} 个项目叠 · 共 ${runCount} 组）`
        : `${sec.items.length} 组`;
    }
    if (sec.mode === "flat") return `${sec.items.length} 张`;
    return `${sec.items.length} 组`;
  }

  function getSectionRunIds(sec) {
    if (sec.mode === "stacks") return sec.items.flatMap((st) => st.runs.map((r) => r.id));
    if (sec.mode === "flat") return Array.from(new Set(sec.items.map((it) => it.entry.run.id)));
    return sec.items.map((r) => r.id);
  }

  function buildCardForSectionItem(sec, item) {
    if (sec.mode === "stacks") {
      return item.isStack ? buildStackCard(item) : buildRunCard(item.coverRun, navCtxFor(item.coverRun.id));
    }
    if (sec.mode === "flat") {
      return buildFlatImageCard(item.entry, liveFlatEntries, item.flatIdx);
    }
    return buildRunCard(item, navCtxFor(item.id));
  }

  function createAndRegisterSection({ key, heading, shortHeading, items, mode, showHeader = true }) {
    const countEl = el("span", { class: "muted" }, "");
    const selBtn = el("button", {
      type: "button",
      class: "wk-date-sel-btn",
      hidden: true,
    }, "本组全选");
    const headEl = showHeader
      ? el("div", { class: "wk-date-head" }, el("strong", null, heading), countEl, selBtn)
      : null;
    const bodyEl = el("div", { class: "wk-section-body" });
    const sectionEl = el("section", { class: "wk-date-group", dataset: { secKey: key } }, headEl, bodyEl);

    const sec = {
      key,
      heading,
      shortHeading: shortHeading || heading,
      items: [...items],
      mode,
      sectionEl,
      bodyEl,
      gridEl: null,
      countEl,
      selBtn,
      syncHeaderSel: null,
      mountGrid: null,
    };

    sec.syncHeaderSel = () => {
      countEl.textContent = formatSectionCount(sec);
      const inSelMode = selectMode || selectedIds.size > 0;
      selBtn.hidden = !inSelMode;
      if (!inSelMode) return;
      const runIds = getSectionRunIds(sec);
      const allSel = runIds.length > 0 && runIds.every((id) => selectedIds.has(id));
      selBtn.textContent = allSel ? "取消本组" : "本组全选";
    };

    selBtn.addEventListener("click", () => {
      const runIds = getSectionRunIds(sec);
      const allSel = runIds.length > 0 && runIds.every((id) => selectedIds.has(id));
      if (allSel) {
        runIds.forEach((id) => selectedIds.delete(id));
        allMatchingSelected = false;
      } else {
        runIds.forEach((id) => selectedIds.add(id));
        selectMode = true;
      }
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    });

    sec.mountGrid = (targetBody, sRec) => {
      clear(targetBody);
      const g = masonry();
      sRec.items.forEach((item) => {
        const card = buildCardForSectionItem(sRec, item);
        g.appendChild(card);
        virtualCtrl.observeCard(card, sRec);
      });
      targetBody.appendChild(g);
      return g;
    };

    virtualCtrl.registerSection(sec);
    sec.gridEl = sec.mountGrid(bodyEl, sec);
    sec.syncHeaderSel();
    sectionMap.set(key, sec);
    gridHost.appendChild(sectionEl);
    return sec;
  }

  const bucketTailIndex = new Map(); // baseBucketKey -> current sub-chunk index

  function resolveSubSectionForAppend(baseKey, heading, mode, showBaseHeader) {
    let subIdx = bucketTailIndex.get(baseKey);
    if (subIdx === undefined) {
      subIdx = 0;
      bucketTailIndex.set(baseKey, 0);
    }
    let key = subIdx === 0 ? baseKey : `${baseKey}#${subIdx}`;
    let sec = sectionMap.get(key);
    if (sec && sec.items.length >= MAX_SECTION_ITEMS) {
      subIdx++;
      bucketTailIndex.set(baseKey, subIdx);
      key = `${baseKey}#${subIdx}`;
      sec = sectionMap.get(key);
    }
    return {
      key,
      sec,
      showHeader: showBaseHeader && subIdx === 0,
      shortHeading: heading,
    };
  }

  function createChunkedSectionsForBuckets(buckets, mode, showBaseHeader) {
    buckets.forEach((b, baseKey) => {
      let subIdx = 0;
      for (let i = 0; i < b.items.length; i += MAX_SECTION_ITEMS) {
        const slice = b.items.slice(i, i + MAX_SECTION_ITEMS);
        const key = subIdx === 0 ? baseKey : `${baseKey}#${subIdx}`;
        const sec = createAndRegisterSection({
          key,
          heading: b.heading,
          shortHeading: b.heading,
          items: slice,
          mode,
          showHeader: showBaseHeader && subIdx === 0,
        });
        if (mode === "stacks") {
          slice.forEach((st, idxInSec) => stackIndexMap.set(st.key, { sec, itemIdx: idxInSec, runsLen: st.runs.length }));
        }
        bucketTailIndex.set(baseKey, subIdx);
        subIdx++;
      }
    });
  }

  function renderCards({ appendRuns = null } = {}) {
    if (!currentItems.length) {
      virtualCtrl.resetSections();
      sectionMap.clear();
      stackIndexMap.clear();
      bucketTailIndex.clear();
      liveFlatEntries = [];
      clear(gridHost);
      gridHost.appendChild(el("div", { class: "card muted", style: { padding: "28px", textAlign: "center" } },
        "当前筛选下暂无本地作品。所有生成的图片默认均保存于本地目录。"
      ));
      virtualCtrl.syncHud();
      return;
    }

    const canIncremental = Boolean(appendRuns && appendRuns.length > 0 && sectionMap.size > 0);

    // ---------- STACKS VIEW MODE ----------
    if (state.viewMode === "stacks") {
      const allStacks = groupRunsIntoStacks(currentItems);
      if (canIncremental) {
        allStacks.forEach((st, idx) => {
          const existing = stackIndexMap.get(st.key);
          if (existing) {
            const { sec, itemIdx, runsLen } = existing;
            sec.items[itemIdx] = st;
            if (st.runs.length !== runsLen) {
              existing.runsLen = st.runs.length;
              sec.syncHeaderSel();
              if (!sec.hibernated && sec.gridEl) {
                const oldNode = sec.gridEl.querySelector(`[data-stack-key="${CSS.escape(st.key)}"]`)
                  || (st.runs[0] ? sec.gridEl.querySelector(`[data-run-id="${CSS.escape(st.runs[0].id)}"]`) : null);
                const newCard = buildCardForSectionItem(sec, st);
                if (oldNode && oldNode.parentElement === sec.gridEl) {
                  oldNode.replaceWith(newCard);
                } else {
                  sec.gridEl.appendChild(newCard);
                }
                virtualCtrl.observeCard(newCard, sec);
                sec.gridEl.relayout?.();
              }
            }
            return;
          }
          const baseKey = state.groupByDate
            ? dateGroupBucketKey(st.latestAt || st.coverRun?.createdAt)
            : `chunk:${Math.floor(idx / CHUNK_SIZE_NO_DATE)}`;
          const heading = state.groupByDate
            ? formatDateGroupHeading(st.latestAt || st.coverRun?.createdAt)
            : `第 ${Math.floor(idx / CHUNK_SIZE_NO_DATE) + 1} 批`;
          const target = resolveSubSectionForAppend(baseKey, heading, "stacks", state.groupByDate);
          if (!target.sec) {
            const sec = createAndRegisterSection({ key: target.key, heading, shortHeading: target.shortHeading, items: [st], mode: "stacks", showHeader: target.showHeader });
            stackIndexMap.set(st.key, { sec, itemIdx: 0, runsLen: st.runs.length });
          } else {
            const sec = target.sec;
            const itemIdx = sec.items.length;
            sec.items.push(st);
            stackIndexMap.set(st.key, { sec, itemIdx, runsLen: st.runs.length });
            sec.syncHeaderSel();
            if (!sec.hibernated && sec.gridEl) {
              const card = buildCardForSectionItem(sec, st);
              sec.gridEl.appendChild(card);
              virtualCtrl.observeCard(card, sec);
            }
          }
        });
        virtualCtrl.syncHud();
        return;
      }

      virtualCtrl.resetSections();
      sectionMap.clear();
      stackIndexMap.clear();
      bucketTailIndex.clear();
      clear(gridHost);
      const buckets = new Map();
      allStacks.forEach((st, idx) => {
        const key = state.groupByDate
          ? dateGroupBucketKey(st.latestAt || st.coverRun?.createdAt)
          : `chunk:${Math.floor(idx / CHUNK_SIZE_NO_DATE)}`;
        if (!buckets.has(key)) {
          buckets.set(key, {
            heading: state.groupByDate
              ? formatDateGroupHeading(st.latestAt || st.coverRun?.createdAt)
              : `第 ${Math.floor(idx / CHUNK_SIZE_NO_DATE) + 1} 批`,
            items: [],
          });
        }
        buckets.get(key).items.push(st);
      });
      createChunkedSectionsForBuckets(buckets, "stacks", state.groupByDate);
      virtualCtrl.syncHud();
      return;
    }

    // ---------- FLAT IMAGE VIEW MODE ----------
    if (state.viewMode === "flat") {
      if (canIncremental) {
        const newWrapped = [];
        appendRuns.forEach((run) => {
          const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
          doneImgs.forEach((im, idx) => {
            const entry = { run, im, idx, total: doneImgs.length };
            const flatIdx = liveFlatEntries.length;
            liveFlatEntries.push(entry);
            newWrapped.push({ entry, flatIdx });
          });
        });
        newWrapped.forEach((wrapped) => {
          const baseKey = state.groupByDate
            ? dateGroupBucketKey(wrapped.entry.im.createdAt || wrapped.entry.run.createdAt)
            : `chunk:${Math.floor(wrapped.flatIdx / 48)}`;
          const heading = state.groupByDate
            ? formatDateGroupHeading(wrapped.entry.im.createdAt || wrapped.entry.run.createdAt)
            : `第 ${Math.floor(wrapped.flatIdx / 48) + 1} 批`;
          const target = resolveSubSectionForAppend(baseKey, heading, "flat", state.groupByDate);
          if (!target.sec) {
            createAndRegisterSection({ key: target.key, heading, shortHeading: target.shortHeading, items: [wrapped], mode: "flat", showHeader: target.showHeader });
          } else {
            const sec = target.sec;
            sec.items.push(wrapped);
            sec.syncHeaderSel();
            if (!sec.hibernated && sec.gridEl) {
              const card = buildCardForSectionItem(sec, wrapped);
              sec.gridEl.appendChild(card);
              virtualCtrl.observeCard(card, sec);
            }
          }
        });
        virtualCtrl.syncHud();
        return;
      }

      virtualCtrl.resetSections();
      sectionMap.clear();
      stackIndexMap.clear();
      bucketTailIndex.clear();
      clear(gridHost);
      liveFlatEntries = [];
      currentItems.forEach((run) => {
        const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
        doneImgs.forEach((im, idx) => liveFlatEntries.push({ run, im, idx, total: doneImgs.length }));
      });
      const buckets = new Map();
      liveFlatEntries.forEach((entry, flatIdx) => {
        const key = state.groupByDate
          ? dateGroupBucketKey(entry.im.createdAt || entry.run.createdAt)
          : `chunk:${Math.floor(flatIdx / 48)}`;
        if (!buckets.has(key)) {
          buckets.set(key, {
            heading: state.groupByDate
              ? formatDateGroupHeading(entry.im.createdAt || entry.run.createdAt)
              : `第 ${Math.floor(flatIdx / 48) + 1} 批`,
            items: [],
          });
        }
        buckets.get(key).items.push({ entry, flatIdx });
      });
      createChunkedSectionsForBuckets(buckets, "flat", state.groupByDate);
      virtualCtrl.syncHud();
      return;
    }

    // ---------- RUNS VIEW MODE ----------
    if (canIncremental) {
      const startIndex = currentItems.length - appendRuns.length;
      appendRuns.forEach((run, off) => {
        const absIdx = startIndex + off;
        const baseKey = state.groupByDate
          ? dateGroupBucketKey(run.createdAt)
          : `chunk:${Math.floor(absIdx / CHUNK_SIZE_NO_DATE)}`;
        const heading = state.groupByDate
          ? formatDateGroupHeading(run.createdAt)
          : `第 ${Math.floor(absIdx / CHUNK_SIZE_NO_DATE) + 1} 批`;
        const target = resolveSubSectionForAppend(baseKey, heading, "runs", state.groupByDate);
        if (!target.sec) {
          createAndRegisterSection({ key: target.key, heading, shortHeading: target.shortHeading, items: [run], mode: "runs", showHeader: target.showHeader });
        } else {
          const sec = target.sec;
          sec.items.push(run);
          sec.syncHeaderSel();
          if (!sec.hibernated && sec.gridEl) {
            const card = buildCardForSectionItem(sec, run);
            sec.gridEl.appendChild(card);
            virtualCtrl.observeCard(card, sec);
          }
        }
      });
      virtualCtrl.syncHud();
      return;
    }

    virtualCtrl.resetSections();
    sectionMap.clear();
    stackIndexMap.clear();
    bucketTailIndex.clear();
    clear(gridHost);
    const buckets = new Map();
    currentItems.forEach((run, idx) => {
      const key = state.groupByDate
        ? dateGroupBucketKey(run.createdAt)
        : `chunk:${Math.floor(idx / CHUNK_SIZE_NO_DATE)}`;
      if (!buckets.has(key)) {
        buckets.set(key, {
          heading: state.groupByDate
            ? formatDateGroupHeading(run.createdAt)
            : `第 ${Math.floor(idx / CHUNK_SIZE_NO_DATE) + 1} 批`,
          items: [],
        });
      }
      buckets.get(key).items.push(run);
    });
    createChunkedSectionsForBuckets(buckets, "runs", state.groupByDate);
    virtualCtrl.syncHud();
  }

  async function loadOrg() {
    const cachedRes = getCachedApi("/api/works/org");
    const warmFacets = cachedRes?.facets || cachedOrgFacets;
    let paintedSig = "";
    if (warmFacets) {
      facets = warmFacets;
      cachedOrgFacets = warmFacets;
      paintedSig = JSON.stringify(warmFacets);
      populateFacetSelects();
      renderSidebar();
      renderActiveChips();
      virtualCtrl.syncHud();
    }
    try {
      const res = await api("GET", "/api/works/org");
      if (!root.isConnected || state.tab !== "local") return;
      if (res?.facets) {
        facets = res.facets;
        cachedOrgFacets = res.facets;
        if (!paintedSig || JSON.stringify(res.facets) !== paintedSig) {
          populateFacetSelects();
          renderSidebar();
          renderActiveChips();
          virtualCtrl.syncHud();
        }
      }
    } catch {}
  }

  async function enterMissingWorkbench() {
    virtualCtrl.resetSections();
    sectionMap.clear();
    stackIndexMap.clear();
    bucketTailIndex.clear();
    filterBar.hidden = true;
    facetsStrip.hidden = true;
    activeChipsHost.hidden = true;
    resultBarHost.hidden = true;
    loadMoreHost.hidden = true;
    bulkBarHost.hidden = true;
    virtualCtrl.syncHud();
    await renderMissingWorksWorkbench({
      host: gridHost,
      onMutated: async () => { await loadOrg(); },
      onOpenRun: (rid) => openRunDetail(rid, ctx, async () => {
        await loadOrg();
        if (state.missingOnly) void enterMissingWorkbench();
      }),
      onBackToAll: () => {
        state.missingOnly = false;
        renderSidebar();
        syncToolbarState();
        void loadGrid();
      },
    });
  }

  async function loadGrid({ append = false, silent = false, restoreScroll = false } = {}) {
    if (state.missingOnly) {
      await enterMissingWorkbench();
      return;
    }
    filterBar.hidden = false;
    loadMoreHost.hidden = false;
    if (append && loadingMore) return;
    const seq = ++loadSeq;
    const prevScrollTop = (silent && scrollEl) ? scrollEl.scrollTop : 0;
    const wantRestoreTarget = (!append && restoreScroll && state.savedScrollTop > 40 && state.savedFilterKey === currentFilterKey())
      ? Math.max(PAGE_SIZE, Math.min(360, state.savedLoadedTarget || PAGE_SIZE))
      : 0;
    const reqOffset = append ? loadedOffset : 0;
    const reqLimit = append ? PAGE_SIZE : Math.max(PAGE_SIZE, wantRestoreTarget || loadedOffset || PAGE_SIZE);
    if (append) {
      loadingMore = true;
      loadFailed = false;
      renderLoadMoreBar();
    }
    const qs = buildFilterQueryParams({
      limit: String(reqLimit),
      offset: String(reqOffset),
    });
    let res;
    try {
      res = await api("GET", `/api/works?${qs.toString()}`);
    } catch (err) {
      if (append) {
        loadingMore = false;
        loadFailed = true;
        renderLoadMoreBar();
      }
      // Never wipe already-loaded works on a transient background refresh error (#860).
      if (!silent) {
        toast(err?.message || "加载作品列表失败，已保留当前画面", { type: "warn" });
      }
      return;
    }
    if (seq !== loadSeq || !root.isConnected || state.tab !== "local") return;

    const batch = (res?.items || []).filter((run) => (run.images || []).some((i) => i.status === "done" && i.path));
    totalWorks = Number.isFinite(Number(res?.total)) ? Number(res.total) : (append ? currentItems.length + batch.length : batch.length);
    let newlyAdded = null;
    if (append) {
      const seen = new Set(currentItems.map((r) => r.id));
      newlyAdded = [];
      for (const r of batch) {
        if (!seen.has(r.id)) {
          seen.add(r.id);
          currentItems.push(r);
          liveNavRunIds.push(r.id);
          newlyAdded.push(r);
        }
      }
      loadedOffset = reqOffset + (res?.items?.length || 0);
      loadingMore = false;
      loadFailed = false;
    } else {
      currentItems = batch;
      liveNavRunIds.length = 0;
      batch.forEach((r) => liveNavRunIds.push(r.id));
      loadedOffset = res?.items?.length || 0;
      loadingMore = false;
      loadFailed = false;
    }

    if (!(allMatchingSelected && silent)) {
      const visibleIds = new Set(currentItems.map((r) => r.id));
      Array.from(selectedIds).forEach((id) => { if (!visibleIds.has(id)) selectedIds.delete(id); });
    }
    syncToolbarState();
    renderActiveChips();
    renderResultBar();
    syncBulkBar();
    renderCards({ appendRuns: append ? newlyAdded : null });
    renderLoadMoreBar();

    if (silent && scrollEl && prevScrollTop > 0) {
      requestAnimationFrame(() => {
        if (scrollEl.isConnected) scrollEl.scrollTop = prevScrollTop;
      });
    } else if (restoreScroll && scrollEl && state.savedScrollTop > 40 && state.savedFilterKey === currentFilterKey()) {
      const targetTop = state.savedScrollTop;
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (scrollEl.isConnected) {
          scrollEl.scrollTop = targetTop;
          virtualCtrl.syncHud();
        }
      }));
    }
  }

  let eventRefreshTimer = null;
  const scheduleSilentRefresh = () => {
    clearTimeout(eventRefreshTimer);
    eventRefreshTimer = setTimeout(() => {
      if (!root.isConnected || state.tab !== "local") return;
      void Promise.all([loadOrg(), loadGrid({ append: false, silent: true })]);
    }, 260);
  };

  const onWorksKeyDown = (e) => {
    if (!root.isConnected || state.tab !== "local") {
      document.removeEventListener("keydown", onWorksKeyDown);
      return;
    }
    if (document.querySelector("dialog[open]")) return;
    const t = e.target;
    const isTyping = t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable);
    if (isTyping) return;
    if ((e.ctrlKey || e.metaKey) && String(e.key).toLowerCase() === "a") {
      if (!currentItems.length) return;
      e.preventDefault();
      selectMode = true;
      allMatchingSelected = false;
      currentItems.forEach((r) => selectedIds.add(r.id));
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    } else if (e.key === "Escape" && (selectMode || selectedIds.size > 0)) {
      e.preventDefault();
      resetSelection({ exitMode: true });
      syncToolbarState();
      renderResultBar();
      syncSelectionVisuals();
      syncBulkBar();
    } else if (e.code === "Space" && !e.ctrlKey && !e.metaKey && !e.altKey && currentItems.length) {
      e.preventDefault();
      const lbItems = [];
      let startIdx = 0;
      currentItems.forEach((r) => {
        const im = (r.images || []).find((i) => i.status === "done" && i.path);
        if (!im) return;
        if (hoveredRunId && r.id === hoveredRunId) startIdx = lbItems.length;
        lbItems.push({
          path: im.path,
          thumb: im.thumb || im.path,
          title: cleanWorkTitleForStack(r.title) || "未命名作品",
          runId: r.id,
          imageId: im.id,
          version: state.imgRev || "",
        });
      });
      if (lbItems.length) {
        openMediaLightbox({ items: lbItems, index: startIdx, title: "快速看图 (Space)" });
      }
    }
  };
  document.addEventListener("keydown", onWorksKeyDown);

  const unsub = onEvent((msg) => {
    if (!root.isConnected || state.tab !== "local") {
      clearTimeout(eventRefreshTimer);
      document.removeEventListener("keydown", onWorksKeyDown);
      unsub();
      return;
    }
    if (msg.type === "work_updated") {
      state.imgRev = Date.now();
      scheduleSilentRefresh();
      return;
    }
    if (msg.type === "job" || msg.type === "run" || msg.type === "work_published") {
      scheduleSilentRefresh();
    }
  });

  const cleanupLocal = () => {
    if (scrollEl && root.isConnected) {
      state.savedScrollTop = scrollEl.scrollTop || 0;
      state.savedFilterKey = currentFilterKey();
      state.savedLoadedTarget = currentItems.length;
    }
    clearTimeout(eventRefreshTimer);
    document.removeEventListener("keydown", onWorksKeyDown);
    unsub();
    virtualCtrl.destroy();
  };
  root._onUnmount = cleanupLocal;

  renderSidebar();
  syncToolbarState();
  await Promise.all([loadOrg(), loadGrid({ restoreScroll: true })]);
}

function buildWorkOrgCard(run, onChanged, initialFacets = null) {
  const card = el("div", { class: "work-info-card wk-detail-org-card" });
  let facets = initialFacets || cachedOrgFacets || { collections: [], tags: [] };
  let colPanelOpen = false;
  let tagSuggestOpen = false;
  let newColDraft = "";
  let tagDraft = "";
  let busyCol = false;
  let busyTag = false;

  const hasLower = (arr, val) => (arr || []).some((x) => String(x).toLowerCase() === String(val).toLowerCase());

  const addTags = async (rawTags) => {
    const clean = (Array.isArray(rawTags) ? rawTags : parseTagInput(rawTags))
      .filter((t) => t && !hasLower(run.tags, t));
    if (!clean.length || busyTag) return;
    busyTag = true;
    const prev = [...(run.tags || [])];
    run.tags = [...prev, ...clean];
    tagDraft = "";
    render({ focusTag: true });
    try {
      await api("POST", "/api/works/batch-tags", { runIds: [run.id], add: clean, remove: [] });
      await refreshFacetsOnly();
      if (typeof onChanged === "function") void onChanged();
    } catch (e) {
      run.tags = prev;
      toast(e?.message || "添加标签失败", { type: "error" });
      render({ focusTag: true });
    } finally {
      busyTag = false;
    }
  };

  const removeTag = async (tag) => {
    if (busyTag) return;
    busyTag = true;
    const prev = [...(run.tags || [])];
    run.tags = prev.filter((t) => t !== tag);
    render();
    try {
      await api("POST", "/api/works/batch-tags", { runIds: [run.id], add: [], remove: [tag] });
      await refreshFacetsOnly();
      if (typeof onChanged === "function") void onChanged();
    } catch (e) {
      run.tags = prev;
      toast(e?.message || "移除标签失败", { type: "error" });
      render();
    } finally {
      busyTag = false;
    }
  };

  const toggleCollection = async (col, nextChecked) => {
    if (busyCol || !col?.id) return;
    busyCol = true;
    const prev = [...(run.collectionIds || [])];
    run.collectionIds = nextChecked
      ? Array.from(new Set([...prev, col.id]))
      : prev.filter((cid) => cid !== col.id);
    render();
    try {
      await api("POST", `/api/works/collections/${encodeURIComponent(col.id)}/items`, {
        runIds: [run.id],
        action: nextChecked ? "add" : "remove",
      });
      await refreshFacetsOnly();
      if (typeof onChanged === "function") void onChanged();
    } catch (e) {
      run.collectionIds = prev;
      toast(e?.message || "更新作品集失败", { type: "error" });
      render();
    } finally {
      busyCol = false;
    }
  };

  const createAndAssignCollection = async (name) => {
    const clean = String(name || "").trim();
    if (!clean || busyCol) return;
    busyCol = true;
    try {
      const color = ORG_COLORS[(facets.collections || []).length % ORG_COLORS.length] || "#B74227";
      const res = await api("POST", "/api/works/collections", { name: clean, color, icon: "📁" });
      const created = res?.collection;
      if (created?.id) {
        await api("POST", `/api/works/collections/${encodeURIComponent(created.id)}/items`, {
          runIds: [run.id],
          action: "add",
        });
        run.collectionIds = Array.from(new Set([...(run.collectionIds || []), created.id]));
        newColDraft = "";
        toast(`✓ 已新建并归入「${clean}」`);
        await refreshFacetsOnly();
        if (typeof onChanged === "function") void onChanged();
      }
    } catch (e) {
      toast(e?.message || "新建作品集失败", { type: "error" });
    } finally {
      busyCol = false;
      render({ focusNewCol: colPanelOpen });
    }
  };

  const refreshFacetsOnly = async () => {
    try {
      const orgRes = await api("GET", "/api/works/org");
      if (orgRes?.facets) facets = orgRes.facets;
    } catch {}
    render();
  };

  const render = ({ focusTag = false, focusNewCol = false } = {}) => {
    clear(card);
    const allCols = Array.isArray(facets.collections) ? facets.collections : [];
    const assignedIds = new Set(run.collectionIds || []);
    const assignedCols = (run.collectionIds || [])
      .map((cid) => allCols.find((c) => c.id === cid))
      .filter(Boolean);
    const tags = Array.isArray(run.tags) ? run.tags : [];

    // Row 1: Inline virtual collections
    const colChips = assignedCols.map((c) => el("span", { class: "wk-tag-chip is-static" },
      el("span", { class: "wk-col-dot", style: { background: c.color || "#B74227" } }),
      ` ${c.name}`,
      el("button", {
        type: "button",
        class: "wk-chip-rm",
        title: `从「${c.name}」移出（不删原图）`,
        "aria-label": `从${c.name}移出`,
        onClick: () => void toggleCollection(c, false),
      }, "×")
    ));

    const toggleColBtn = el("button", {
      type: "button",
      class: "wk-inline-add-btn" + (colPanelOpen ? " is-open" : ""),
      onClick: () => {
        colPanelOpen = !colPanelOpen;
        render({ focusNewCol: colPanelOpen && !allCols.length });
      },
    }, colPanelOpen ? "完成" : "+ 作品集");

    card.appendChild(el("div", { class: "wk-detail-org-row" },
      el("span", { class: "wk-detail-org-label" }, "作品集"),
      el("div", { class: "wk-detail-org-content" }, ...colChips, toggleColBtn)
    ));

    let newColIn = null;
    if (colPanelOpen) {
      newColIn = el("input", {
        class: "input input-sm",
        value: newColDraft,
        placeholder: "新建作品集并加入，回车确认…",
        style: { flex: "1" },
      });
      newColIn.addEventListener("input", () => { newColDraft = newColIn.value; });
      newColIn.addEventListener("keydown", (e) => {
        if (e.isComposing) return;
        if (e.key === "Enter") {
          e.preventDefault();
          e.stopPropagation();
          void createAndAssignCollection(newColIn.value);
        } else if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          colPanelOpen = false;
          render();
        }
      });

      const listEl = el("div", { class: "wk-inline-col-list" });
      if (!allCols.length) {
        listEl.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px", padding: "2px 4px" } }, "还没有作品集，在下方直接新建"));
      } else {
        allCols.forEach((c) => {
          const cb = el("input", { type: "checkbox" });
          cb.checked = assignedIds.has(c.id);
          cb.addEventListener("change", () => void toggleCollection(c, cb.checked));
          listEl.appendChild(el("label", { class: "wk-pick-row", style: { padding: "4px 6px", fontSize: "12.5px" } },
            cb,
            el("span", { class: "wk-col-dot", style: { background: c.color || "#B74227" } }),
            el("span", { class: "wk-pick-name" }, `${c.icon || "📁"} ${c.name}`),
            el("span", { class: "muted", style: { fontSize: "11px" } }, String(c.runCount || 0))
          ));
        });
      }

      card.appendChild(el("div", { class: "wk-inline-col-panel" },
        listEl,
        el("div", { class: "row", style: { gap: "6px" } },
          newColIn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => void createAndAssignCollection(newColIn.value),
          }, "＋ 新建")
        )
      ));
    }

    // Row 2: Inline tag editor
    const tagChips = tags.map((t) => el("span", { class: "wk-tag-chip is-active is-static" },
      `#${t}`,
      el("button", {
        type: "button",
        class: "wk-chip-rm",
        title: `移除标签 #${t}`,
        "aria-label": `移除标签 ${t}`,
        onClick: () => void removeTag(t),
      }, "×")
    ));

    const tagIn = el("input", {
      class: "wk-inline-tag-input",
      value: tagDraft,
      placeholder: "+ 添加标签，回车确认",
      "aria-label": "添加标签",
    });
    tagIn.addEventListener("focus", () => {
      if (!tagSuggestOpen) {
        tagSuggestOpen = true;
        renderSuggest();
      }
    });
    tagIn.addEventListener("blur", () => {
      setTimeout(() => {
        if (!card.contains(document.activeElement) && tagSuggestOpen) {
          tagSuggestOpen = false;
          renderSuggest();
        }
      }, 150);
    });
    tagIn.addEventListener("input", () => {
      tagDraft = tagIn.value;
      if (/[,，;；]/.test(tagIn.value)) {
        const val = tagIn.value;
        tagIn.value = "";
        tagDraft = "";
        void addTags(val);
      }
    });
    tagIn.addEventListener("keydown", (e) => {
      if (e.isComposing) return;
      if (e.key === "Enter") {
        e.preventDefault();
        e.stopPropagation();
        if (tagIn.value.trim()) void addTags(tagIn.value);
      } else if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        tagSuggestOpen = false;
        tagIn.blur();
        renderSuggest();
      } else if (e.key === "Backspace" && !tagIn.value && tags.length) {
        void removeTag(tags[tags.length - 1]);
      }
    });

    card.appendChild(el("div", { class: "wk-detail-org-row" },
      el("span", { class: "wk-detail-org-label" }, "标签"),
      el("div", { class: "wk-detail-org-content" }, ...tagChips, tagIn)
    ));

    const suggestHost = el("div", { class: "wk-inline-tag-suggest", hidden: true });
    const renderSuggest = () => {
      clear(suggestHost);
      const candidates = (facets.tags || [])
        .map((x) => (typeof x === "string" ? x : x.tag))
        .filter((t) => t && !hasLower(run.tags, t))
        .slice(0, 10);
      if (!tagSuggestOpen || !candidates.length) {
        suggestHost.hidden = true;
        return;
      }
      suggestHost.hidden = false;
      suggestHost.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } }, "常用："));
      candidates.forEach((t) => {
        suggestHost.appendChild(el("button", {
          type: "button",
          class: "wk-tag-chip",
          onMousedown: (e) => e.preventDefault(),
          onClick: () => void addTags([t]),
        }, `+ ${t}`));
      });
    };
    renderSuggest();
    card.appendChild(suggestHost);

    if (focusTag) setTimeout(() => tagIn.focus(), 10);
    if (focusNewCol && newColIn) setTimeout(() => newColIn.focus(), 10);
  };

  render();
  if (!initialFacets && !cachedOrgFacets) {
    void api("GET", "/api/works/org").then((orgRes) => {
      if (orgRes?.facets) {
        facets = orgRes.facets;
        cachedOrgFacets = orgRes.facets;
        render();
      }
    }).catch(() => {});
  }
  return card;
}

let _topicEditorsLightCache = null;
let _topicEditorsLightAt = 0;

async function fetchTopicEditorsLight() {
  const hit = getCachedApi("/api/topic-editors");
  if (hit && (Array.isArray(hit.editors) || Array.isArray(hit.items))) {
    const list = Array.isArray(hit.editors) ? hit.editors : hit.items;
    _topicEditorsLightCache = list;
    _topicEditorsLightAt = Date.now();
    return list;
  }
  if (_topicEditorsLightCache && Date.now() - _topicEditorsLightAt < 30000) {
    return _topicEditorsLightCache;
  }
  const res = await api("GET", "/api/topic-editors", undefined, { skipAuthGate: true, silentAuth: true });
  const list = Array.isArray(res?.editors) ? res.editors : (Array.isArray(res?.items) ? res.items : []);
  _topicEditorsLightCache = list;
  _topicEditorsLightAt = Date.now();
  return list;
}

function buildWorkOutcomeCard(run, onUpdated) {
  const card = el("div", {
    class: "work-info-card",
    "data-work-section": "outcome",
    style: {
      gap: "8px",
      padding: "10px 12px",
      background: "var(--paper, #fbf8f2)",
      borderColor: "var(--line)",
    },
  });

  const RATINGS = [
    { id: "hot", label: "🔥 小爆", activeBg: "rgba(183, 66, 39, 0.12)", activeBorder: "var(--accent, #b74227)", activeColor: "var(--accent-text-strong, #8f2e1a)" },
    { id: "normal", label: "👍 正常", activeBg: "rgba(45, 106, 79, 0.10)", activeBorder: "#2d6a4f", activeColor: "#1e5638" },
    { id: "cold", label: "❄️ 偏凉", activeBg: "rgba(92, 107, 122, 0.12)", activeBorder: "#5c6b7a", activeColor: "#3e4c59" },
  ];

  const meta0 = parseRunMeta(run);
  const initOc = (meta0 && typeof meta0.outcome === "object" && meta0.outcome) ? meta0.outcome : {};
  const initTm = (meta0 && typeof meta0.topicMeta === "object" && meta0.topicMeta) ? meta0.topicMeta : {};
  let rating = String(initOc.rating || "").trim().toLowerCase();
  if (rating !== "hot" && rating !== "normal" && rating !== "cold") rating = "";
  let likesDraft = Number(initOc.likes || 0) > 0 ? String(Number(initOc.likes)) : "";
  let collectsDraft = Number(initOc.collects || 0) > 0 ? String(Number(initOc.collects)) : "";
  let noteDraft = String(initOc.note || "");
  let selectedEditorId = String(initTm.editorId || initOc.topicEditorId || "").trim();
  let selectedEditorName = String(initTm.editorName || "").trim();
  let userUnlinkedEditor = Boolean(rating && !selectedEditorId);
  let availableEditors = Array.isArray(_topicEditorsLightCache) ? _topicEditorsLightCache : [];
  let detailsOpen = Boolean(rating || likesDraft || collectsDraft || noteDraft);
  let saving = false;
  let editorPopEl = null;
  let editorPopCleanup = null;

  const closeEditorPop = () => {
    if (editorPopCleanup) {
      try { editorPopCleanup(); } catch {}
      editorPopCleanup = null;
    }
    if (editorPopEl && editorPopEl.isConnected) {
      editorPopEl.remove();
    }
    editorPopEl = null;
  };

  const applyEditorsList = (list) => {
    const valid = (Array.isArray(list) ? list : []).filter((e) => e && String(e.id || "").trim());
    availableEditors = valid;
    if (selectedEditorId) {
      const hit = valid.find((e) => e.id === selectedEditorId);
      if (hit?.name) selectedEditorName = hit.name;
      return;
    }
    if (userUnlinkedEditor || !valid.length) return;
    // Auto-default when there is exactly 1 active/deployed editor (or 1 distilled editor overall)
    const deployed = valid.filter((e) => (
      e.enabled !== false &&
      e.status !== "archived" &&
      Boolean(e.compiledMd || e.skillId || (Array.isArray(e.patterns) && e.patterns.length > 0))
    ));
    if (deployed.length === 1) {
      selectedEditorId = deployed[0].id;
      selectedEditorName = deployed[0].name || deployed[0].id;
    } else if (valid.length === 1) {
      selectedEditorId = valid[0].id;
      selectedEditorName = valid[0].name || valid[0].id;
    }
  };
  applyEditorsList(availableEditors);

  const parseNonNegInt = (val) => {
    const n = parseInt(String(val || "").trim(), 10);
    return (Number.isFinite(n) && n > 0) ? n : 0;
  };

  const buildMergedTopicMeta = (existingTopicMeta) => {
    const base = (existingTopicMeta && typeof existingTopicMeta === "object") ? { ...existingTopicMeta } : {};
    if (selectedEditorId) {
      const hit = availableEditors.find((e) => e && e.id === selectedEditorId);
      const effName = String(hit?.name || selectedEditorName || base.editorName || "").trim();
      base.editorId = selectedEditorId;
      if (effName) base.editorName = effName;
    } else {
      delete base.editorId;
      delete base.editorName;
    }
    return base;
  };

  const persistEditorBindingOnly = async (anchorEl) => {
    if (saving) return;
    if (rating) {
      await commitOutcome(rating, anchorEl);
      return;
    }
    saving = true;
    render();
    const curMeta = parseRunMeta(run);
    const existingTopicMeta = (curMeta && typeof curMeta.topicMeta === "object" && curMeta.topicMeta) ? curMeta.topicMeta : {};
    const nextTopicMeta = buildMergedTopicMeta(existingTopicMeta);
    const topicMetaPatch = Object.keys(nextTopicMeta).length > 0 ? nextTopicMeta : null;
    const nextMeta = { ...curMeta, topicMeta: topicMetaPatch };
    const hasExistingOc = Boolean(curMeta && typeof curMeta.outcome === "object" && curMeta.outcome);
    const ocPatch = hasExistingOc
      ? { ...curMeta.outcome, topicEditorId: selectedEditorId ? String(selectedEditorId).trim() : "" }
      : undefined;
    if (ocPatch) nextMeta.outcome = ocPatch;
    const patchBody = {
      topicMeta: topicMetaPatch,
      meta: nextMeta,
    };
    if (ocPatch) patchBody.outcome = ocPatch;
    try {
      const res = await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, patchBody);
      if (res?.run?.meta !== undefined) {
        run.meta = res.run.meta;
      } else {
        const localMeta = { ...nextMeta };
        if (localMeta.topicMeta === null) delete localMeta.topicMeta;
        run.meta = localMeta;
      }
      inkFeedback(selectedEditorId ? `已关联选题主编「${selectedEditorName || selectedEditorId}」` : "已取消关联主编", {
        anchor: anchorEl || card,
        tone: selectedEditorId ? "seal" : "muted",
      });
      onUpdated?.();
    } catch (err) {
      toast(err?.message || "更新关联主编失败");
    } finally {
      saving = false;
      render();
    }
  };

  const commitOutcome = async (nextRating, anchorEl) => {
    if (saving) return;
    closeEditorPop();
    saving = true;
    render();
    const curMeta = parseRunMeta(run);
    const existingTopicMeta = (curMeta && typeof curMeta.topicMeta === "object" && curMeta.topicMeta) ? curMeta.topicMeta : {};
    const nextTopicMeta = buildMergedTopicMeta(existingTopicMeta);
    const topicMetaPatch = Object.keys(nextTopicMeta).length > 0 ? nextTopicMeta : null;
    const payload = nextRating
      ? {
          rating: nextRating,
          likes: parseNonNegInt(likesDraft),
          collects: parseNonNegInt(collectsDraft),
          note: String(noteDraft || "").trim(),
          topicEditorId: selectedEditorId ? String(selectedEditorId).trim() : "",
          patternName: String(existingTopicMeta.patternName || initOc.patternName || "").trim(),
        }
      : { rating: "", topicEditorId: "" };
    const nextMetaForPatch = { ...curMeta, topicMeta: topicMetaPatch };
    try {
      const res = await api("PATCH", `/api/works/${encodeURIComponent(run.id)}`, {
        outcome: payload,
        topicMeta: topicMetaPatch,
        meta: nextMetaForPatch,
      });
      if (res && res.run && res.run.meta !== undefined) {
        run.meta = res.run.meta;
      } else {
        const nextMeta = { ...nextMetaForPatch };
        if (nextMeta.topicMeta === null) delete nextMeta.topicMeta;
        if (nextRating) {
          nextMeta.outcome = { ...payload, updatedAt: new Date().toISOString() };
        } else {
          delete nextMeta.outcome;
        }
        run.meta = nextMeta;
      }
      if (nextRating && payload.topicEditorId) {
        invalidateApiCache(["/api/topic-editors"]);
        _topicEditorsLightAt = 0;
      }
      rating = nextRating;
      if (!nextRating) {
        likesDraft = "";
        collectsDraft = "";
        noteDraft = "";
        detailsOpen = false;
      } else {
        detailsOpen = true;
      }
      inkFeedback(nextRating ? "已保存发布实战复盘" : "已清除复盘标记", {
        anchor: anchorEl || card,
        tone: nextRating ? "seal" : "muted",
      });
      onUpdated?.();
    } catch (err) {
      toast(err?.message || "保存实战复盘失败");
    } finally {
      saving = false;
      render();
    }
  };

  const openEditorPickerPopover = (anchorBtn) => {
    if (editorPopEl) {
      closeEditorPop();
      return;
    }
    if (!availableEditors.length) return;
    const pop = el("div", { class: "wk-outcome-editor-pop", role: "listbox", "aria-label": "选择回流选题主编" });
    availableEditors.forEach((ed) => {
      const isAct = ed.id === selectedEditorId;
      const subParts = [ed.platform, ed.niche].filter(Boolean);
      pop.appendChild(el("button", {
        type: "button",
        role: "option",
        "aria-selected": String(isAct),
        class: "wk-outcome-editor-opt" + (isAct ? " is-active" : ""),
        onClick: () => {
          closeEditorPop();
          if (selectedEditorId === ed.id && !userUnlinkedEditor) return;
          selectedEditorId = ed.id;
          selectedEditorName = ed.name || ed.id;
          userUnlinkedEditor = false;
          void persistEditorBindingOnly(anchorBtn);
        },
      },
        el("span", { class: "wk-outcome-editor-opt-name" }, isAct ? `✓ 🎯 ${ed.name || ed.id}` : `🎯 ${ed.name || ed.id}`),
        subParts.length ? el("span", { class: "wk-outcome-editor-opt-sub muted" }, subParts.join(" · ")) : null
      ));
    });
    if (selectedEditorId) {
      pop.appendChild(el("button", {
        type: "button",
        class: "wk-outcome-editor-opt is-clear",
        onClick: () => {
          closeEditorPop();
          selectedEditorId = "";
          selectedEditorName = "";
          userUnlinkedEditor = true;
          void persistEditorBindingOnly(anchorBtn);
        },
      }, "✕ 暂不回流至选题主编"));
    }

    const hostDlg = anchorBtn.closest?.("dialog") || null;
    const mountHost = hostDlg || document.body;
    if (hostDlg) pop.classList.add("is-in-dialog");
    mountHost.appendChild(pop);

    const rect = anchorBtn.getBoundingClientRect();
    const popW = 248;
    pop.style.width = `${popW}px`;
    if (hostDlg) {
      const dlgRect = hostDlg.getBoundingClientRect();
      const borderL = hostDlg.clientLeft || 0;
      const borderT = hostDlg.clientTop || 0;
      const boxW = hostDlg.clientWidth || dlgRect.width || 800;
      const boxH = hostDlg.clientHeight || dlgRect.height || 600;
      let left = Math.round(rect.left - dlgRect.left - borderL);
      if (left + popW > boxW - 12) left = Math.max(12, boxW - popW - 12);
      pop.style.left = `${Math.max(12, left)}px`;
      const popH = pop.offsetHeight || 168;
      const relTop = rect.top - dlgRect.top - borderT;
      const belowTop = Math.round(rect.bottom - dlgRect.top - borderT + 5);
      if (belowTop + popH > boxH - 12 && relTop > popH + 16) {
        pop.style.top = "auto";
        pop.style.bottom = `${Math.max(12, Math.round(boxH - relTop + 5))}px`;
      } else {
        pop.style.bottom = "auto";
        pop.style.top = `${Math.max(12, belowTop)}px`;
      }
    } else {
      const vw = window.innerWidth || 1280;
      const vh = window.innerHeight || 800;
      let left = Math.round(rect.left);
      if (left + popW > vw - 12) left = Math.max(12, vw - popW - 12);
      pop.style.left = `${Math.max(12, left)}px`;
      const popH = pop.offsetHeight || 168;
      const belowTop = Math.round(rect.bottom + 5);
      if (belowTop + popH > vh - 12 && rect.top > popH + 16) {
        pop.style.top = "auto";
        pop.style.bottom = `${Math.max(12, Math.round(vh - rect.top + 5))}px`;
      } else {
        pop.style.bottom = "auto";
        pop.style.top = `${Math.max(12, belowTop)}px`;
      }
    }
    anchorBtn.setAttribute("aria-expanded", "true");
    editorPopEl = pop;

    const onDocDown = (ev) => {
      if (!anchorBtn.isConnected || (!pop.contains(ev.target) && !anchorBtn.contains(ev.target))) {
        closeEditorPop();
      }
    };
    const onScroll = (ev) => {
      if (!pop.contains(ev.target)) {
        closeEditorPop();
      }
    };
    const onKey = (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        closeEditorPop();
      }
    };
    const raf = requestAnimationFrame(() => {
      document.addEventListener("pointerdown", onDocDown, true);
      document.addEventListener("keydown", onKey, true);
      mountHost.addEventListener("scroll", onScroll, true);
    });
    editorPopCleanup = () => {
      cancelAnimationFrame(raf);
      if (anchorBtn.isConnected) anchorBtn.setAttribute("aria-expanded", "false");
      document.removeEventListener("pointerdown", onDocDown, true);
      document.removeEventListener("keydown", onKey, true);
      mountHost.removeEventListener("scroll", onScroll, true);
    };
  };

  const render = () => {
    clear(card);
    const hitEd = selectedEditorId ? availableEditors.find((e) => e && e.id === selectedEditorId) : null;
    const activeEditorLabel = String(hitEd?.name || selectedEditorName || "").trim();

    const headRight = el("div", { class: "row", style: { gap: "6px", alignItems: "center" } });
    if (rating) {
      headRight.appendChild(el("button", {
        type: "button",
        class: "btn-link",
        style: { fontSize: "11.5px", color: "var(--ink-muted, #766d62)" },
        disabled: saving,
        onClick: (e) => void commitOutcome("", e.currentTarget),
      }, "清除标记"));
    }
    headRight.appendChild(el("button", {
      type: "button",
      class: "btn-link",
      style: { fontSize: "11.5px" },
      onClick: () => {
        detailsOpen = !detailsOpen;
        render();
      },
    }, detailsOpen ? "收起 ▴" : "数据与笔记 ▾"));

    card.appendChild(el("div", { class: "work-info-head", style: { marginBottom: "0" } },
      el("div", { class: "work-info-title", style: { gap: "6px" } },
        el("strong", { style: { fontSize: "12.5px" } }, "📊 发布实战复盘")
      ),
      headRight
    ));

    if (availableEditors.length > 0 || activeEditorLabel) {
      const pillBtn = availableEditors.length > 0
        ? el("button", {
            type: "button",
            class: "wk-outcome-editor-pill" + (selectedEditorId ? " is-linked" : ""),
            disabled: saving,
            title: "选择将本次作品实战反馈回流给哪位蒸馏选题主编",
            onClick: (e) => openEditorPickerPopover(e.currentTarget),
          },
            el("span", null, selectedEditorId ? `🎯 ${activeEditorLabel || selectedEditorId}` : "🎯 选择关联主编"),
            el("span", { class: "muted", "aria-hidden": "true" }, "▾")
          )
        : el("span", { class: "wk-outcome-editor-pill is-linked is-static" }, `🎯 ${activeEditorLabel}`);

      card.appendChild(el("div", { class: "wk-outcome-editor-row" },
        el("span", { class: "wk-outcome-editor-label" }, "回流至主编："),
        pillBtn,
        selectedEditorId && rating
          ? el("span", { class: "wk-outcome-synced-tag" }, "✓ 已入记忆")
          : null
      ));
    }

    const segRow = el("div", {
      class: "row",
      role: "group",
      "aria-label": "发布实战表现评级",
      style: { gap: "6px", flexWrap: "nowrap" },
    });
    RATINGS.forEach((opt) => {
      const isAct = rating === opt.id;
      const btn = el("button", {
        type: "button",
        class: "btn btn-sm",
        "aria-pressed": String(isAct),
        disabled: saving,
        style: {
          flex: "1",
          justifyContent: "center",
          fontWeight: isAct ? "600" : "500",
          background: isAct ? opt.activeBg : "var(--surface, #fff)",
          borderColor: isAct ? opt.activeBorder : "var(--line)",
          color: isAct ? opt.activeColor : "var(--ink)",
        },
        onClick: (e) => {
          void commitOutcome(opt.id, e.currentTarget);
        },
      }, opt.label);
      segRow.appendChild(btn);
    });
    card.appendChild(segRow);

    if (detailsOpen) {
      const likesIn = el("input", {
        type: "number",
        min: "0",
        class: "input input-sm",
        value: likesDraft,
        placeholder: "点赞数",
        "aria-label": "点赞数",
        style: { flex: "1", minWidth: "0" },
      });
      likesIn.addEventListener("input", () => { likesDraft = likesIn.value; });

      const collectsIn = el("input", {
        type: "number",
        min: "0",
        class: "input input-sm",
        value: collectsDraft,
        placeholder: "收藏数",
        "aria-label": "收藏数",
        style: { flex: "1", minWidth: "0" },
      });
      collectsIn.addEventListener("input", () => { collectsDraft = collectsIn.value; });

      const noteIn = el("input", {
        type: "text",
        class: "input input-sm",
        value: noteDraft,
        maxlength: 200,
        placeholder: "一句话复盘笔记（如：封面标题很吸睛 / 第3页太密）",
        "aria-label": "一句话复盘笔记",
        style: { flex: "1", minWidth: "0" },
      });
      noteIn.addEventListener("input", () => { noteDraft = noteIn.value; });

      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: saving || !rating,
        title: rating ? "保存点赞、收藏与复盘笔记" : "请先点选上方「小爆 / 正常 / 偏凉」评级",
        onClick: (e) => {
          if (!rating) return toast("请先选择实战表现（小爆 / 正常 / 偏凉）");
          void commitOutcome(rating, e.currentTarget);
        },
      }, saving ? "保存中…" : "保存复盘");

      const handleEnterSave = (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          e.stopPropagation();
          if (!rating) {
            toast("请先选择实战表现（小爆 / 正常 / 偏凉）");
            return;
          }
          void commitOutcome(rating, saveBtn);
        }
      };
      likesIn.addEventListener("keydown", handleEnterSave);
      collectsIn.addEventListener("keydown", handleEnterSave);
      noteIn.addEventListener("keydown", handleEnterSave);

      card.appendChild(el("div", { class: "col", style: { gap: "6px", paddingTop: "2px" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "点赞"),
          likesIn,
          el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, "收藏"),
          collectsIn
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          noteIn,
          saveBtn
        )
      ));
    }
  };

  render();
  void fetchTopicEditorsLight().then((list) => {
    const prevCount = availableEditors.length;
    const prevId = selectedEditorId;
    applyEditorsList(list);
    if (card.isConnected && (availableEditors.length !== prevCount || selectedEditorId !== prevId)) {
      render();
    }
  }).catch(() => {});
  return card;
}

function parseRunMeta(run) {
  if (!run || !run.meta) return {};
  if (typeof run.meta === "object") return run.meta;
  try {
    const parsed = JSON.parse(run.meta);
    return (parsed && typeof parsed === "object") ? parsed : {};
  } catch {
    return {};
  }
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
    "pure-visual": "纯图模式",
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

function buildParsedDetailData(detail) {
  const run = detail.run;
  const versions = detail.versions || [];
  const doneImages = (run.images || []).filter((i) => i.status === "done" && i.path);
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
  const runMetaObj = parseRunMeta(run);
  const isDirectPrompt = detail._partial ? Boolean(runMetaObj.directPrompt) : Boolean(detail.isDirectPrompt);
  const runRefs = Array.isArray(runMetaObj?.refs) ? runMetaObj.refs : [];
  const sourceDoc = (() => {
    const raw = runMetaObj?.sourceDoc;
    if (raw && typeof raw === "object" && (raw.kind === "canvas" || raw.kind === "article")) {
      if (raw.docId || raw.file) return raw;
    }
    if (run.mode === "canvas" && String(run.groupId || "").trim()) {
      return { kind: "canvas", docId: String(run.groupId).trim(), title: "" };
    }
    return null;
  })();
  return {
    run,
    versions,
    doneImages,
    doneVersions,
    parsedRec,
    expandedInfo,
    originalReqText,
    isDirectPrompt,
    runRefs,
    sourceDoc,
    partial: Boolean(detail._partial),
  };
}

async function openRunDetail(runId, ctx, onChanged, navCtx = null, initialImgIdx = 0) {
  const hasCrossNav = Boolean(navCtx && Array.isArray(navCtx.runIds) && navCtx.runIds.length > 1);
  let curNavIdx = hasCrossNav ? Math.max(0, Number(navCtx.index) || 0) : 0;
  const seedRun0 = hasCrossNav && Array.isArray(navCtx.runs) ? navCtx.runs[curNavIdx] : null;
  let initialDetail = runDetailCache.get(runId) || null;
  if (!initialDetail && seedRun0 && seedRun0.id === runId) {
    initialDetail = { run: seedRun0, versions: [], resolvedRecipe: {}, _partial: true };
  }
  if (!initialDetail) {
    try {
      initialDetail = await fetchRunDetailCached(runId);
    } catch (e) {
      toast(e.message);
      return;
    }
  }

  let curData = buildParsedDetailData(initialDetail);
  let run = curData.run;
  let doneImages = curData.doneImages;
  let doneVersions = curData.doneVersions;
  let parsedRec = curData.parsedRec;
  let expandedInfo = curData.expandedInfo;
  let originalReqText = curData.originalReqText;
  let isDirectPrompt = curData.isDirectPrompt;
  let runRefs = curData.runRefs;
  let sourceDoc = curData.sourceDoc;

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

  // Shared persistent modal state (#875: in-place zero-jank flipping)
  let activeIdx = Math.max(0, Math.min(Math.max(0, doneImages.length - 1), Number(initialImgIdx) || 0));
  let activeTab = "details"; // "details" | "publish"
  let publishMode = isDirectPrompt ? "inspiration" : "work";
  const autoShareCfg = getAutoShareSnapshot().config;
  let workPrice = categoryDefaultPrice(autoShareCfg, "work");
  let inspPrice = categoryDefaultPrice(autoShareCfg, "inspiration");
  let publishedInspReceipt = run.publishedInspirationId
    ? { id: run.publishedInspirationId, url: run.publishedInspirationUrl || "", price: 0 }
    : null;
  let conflictNotice = null;
  let similarWarningNotice = null;
  let trashArmed = false;
  let trashTimer = null;
  let selectedIds = new Set(doneImages.slice(0, 12).map((i) => i.id));
  let mountSeq = 0;
  let heroLoadSeq = 0;
  let prefetchTimer = null;

  const syncRunToNavList = () => {
    if (hasCrossNav && Array.isArray(navCtx.runs) && navCtx.runs[curNavIdx]?.id === run.id) {
      Object.assign(navCtx.runs[curNavIdx], {
        title: run.title,
        starred: run.starred,
        tags: run.tags,
        collectionIds: run.collectionIds,
        images: run.images,
        meta: run.meta,
        publishedWorkId: run.publishedWorkId,
        publishedUrl: run.publishedUrl,
      });
    }
  };

  // ---------- LEFT STAGE: Persistent hero viewer + filmstrip + action dock ----------
  const stageMetaEl = el("span", { class: "wd-meta-pill" }, "");
  const zoomBtn = el("button", {
    type: "button",
    class: "wd-meta-pill",
    style: { cursor: "pointer" },
    title: "独立全屏查看高清无损原图（支持滚轮缩放、拖拽、点击与键盘翻看）",
  }, "⛶ 全屏原图");
  const versionStrip = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } });
  const sourceDocHost = el("div", { class: "row", style: { gap: "6px", alignItems: "center" } });

  const renderStageTopBadges = () => {
    clear(versionStrip);
    if (doneVersions.length > 1) {
      doneVersions.forEach((v, idx) => {
        versionStrip.appendChild(el("button", {
          type: "button",
          class: "pill-btn" + (v.id === run.id ? " pill-accent" : ""),
          style: { padding: "2px 8px", fontSize: "11.5px" },
          onClick: () => void mountRun(v.id, curNavIdx, 0, { isVersionJump: true }),
        }, `v${idx + 1}`));
      });
    }
    clear(sourceDocHost);
    if (sourceDoc) {
      sourceDocHost.appendChild(el("button", {
        type: "button",
        class: "wd-meta-pill",
        style: { cursor: "pointer", color: "var(--accent-text-strong, #8f2e1a)", fontWeight: "600" },
        title: sourceDoc.title ? `返回来源${sourceDoc.kind === "article" ? "文章" : "画布"}：${sourceDoc.title}` : "返回来源项目继续编辑",
        onClick: () => {
          closeModal();
          if (sourceDoc.kind === "article") {
            if (sourceDoc.file) ctx.go("article", { openVaultFile: sourceDoc.file });
            else ctx.go("article", { docId: sourceDoc.docId || "" });
          } else {
            ctx.go("canvas", { docId: sourceDoc.docId || "" });
          }
        },
      }, sourceDoc.kind === "article" ? "↗ 打开原文章" : "↗ 打开原画布"));
    }
    sourceDocHost.appendChild(zoomBtn);
  };

  const stageTop = el("div", { class: "wd-stage-top" },
    el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, stageMetaEl, versionStrip),
    sourceDocHost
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
  const prevBtn = el("button", { type: "button", class: "wd-nav-btn is-prev", "aria-label": "上一张", hidden: true }, "‹");
  const nextBtn = el("button", { type: "button", class: "wd-nav-btn is-next", "aria-label": "下一张", hidden: true }, "›");
  const canvasWrap = el("div", { class: "wd-canvas-wrap" },
    heroImg,
    emptyHero,
    brokenCard
  );
  const canvasFrame = el("div", { class: "wd-canvas-frame" },
    canvasWrap,
    prevBtn,
    nextBtn
  );

  const loadHeroProgressive = (im) => {
    const seq = ++heroLoadSeq;
    const hiUrl = versionedLocalImg(im.path, state.imgRev, 1440);
    brokenCard.hidden = true;
    emptyHero.hidden = true;
    heroImg.hidden = false;
    zoomBtn.hidden = false;
    heroImg.alt = `${run.title || "作品"} #${activeIdx + 1}`;
    if (preloadedHeroUrls.has(hiUrl)) {
      heroImg.src = hiUrl;
      return;
    }
    const thumbUrl = im.thumb ? versionedLocalImg(im.thumb, state.imgRev, 480) : "";
    if (thumbUrl && thumbUrl !== hiUrl) {
      heroImg.src = thumbUrl;
    }
    const loader = new Image();
    loader.decoding = "async";
    loader.onload = () => {
      preloadedHeroUrls.add(hiUrl);
      if (seq !== heroLoadSeq) return;
      heroImg.src = hiUrl;
    };
    loader.onerror = () => {
      if (seq !== heroLoadSeq) return;
      if (!thumbUrl) {
        heroImg.hidden = true;
        brokenCard.hidden = false;
        zoomBtn.hidden = true;
      }
    };
    loader.src = hiUrl;
  };

  const openFullLightbox = () => {
    if (!doneImages.length) return;
    // Build full playlist across all runs in navCtx so fullscreen prev/next buttons
    // work even when viewing single-image works (#875).
    const flatItems = [];
    let startFlatIdx = 0;
    const sourceRuns = (hasCrossNav && Array.isArray(navCtx.runs) && navCtx.runs.length > 1)
      ? navCtx.runs
      : [run];
    sourceRuns.forEach((rObj, rIdx) => {
      const rImgs = ((rObj.id === run.id ? doneImages : rObj.images) || []).filter((i) => i.status === "done" && i.path);
      const rTitle = cleanWorkTitleForStack(rObj.title) || "作品原图";
      rImgs.forEach((im, iIdx) => {
        if (rObj.id === run.id && iIdx === activeIdx) startFlatIdx = flatItems.length;
        flatItems.push({
          path: im.path,
          thumb: im.thumb || im.path,
          title: rImgs.length > 1 ? `${rTitle} · 第 ${iIdx + 1} 张` : rTitle,
          width: im.width || 0,
          height: im.height || 0,
          imageId: im.id || "",
          runId: rObj.id || "",
          runIdx: rIdx,
          imgIdx: iIdx,
          version: state.imgRev || "",
        });
      });
    });
    if (!flatItems.length) return;
    openMediaLightbox({
      items: flatItems,
      index: startFlatIdx,
      title: cleanWorkTitleForStack(run.title) || "作品原图",
      onIndexChange: (_nextFlatIdx, item) => {
        if (!item) return;
        if (item.runId === run.id) {
          if (typeof item.imgIdx === "number" && item.imgIdx !== activeIdx) selectImage(item.imgIdx);
        } else if (hasCrossNav && item.runId) {
          void mountRun(item.runId, item.runIdx, item.imgIdx || 0);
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
  const showExportBanner = (info, mode = "") => {
    clear(exportBanner);
    if (!info || info.canceled) {
      exportBanner.hidden = true;
      return;
    }
    const isZip = mode === "zip" || (Boolean(info?.path) && !mode) || Boolean(info?.fileName && info?.path);
    const exportedCount = Number(info?.saved ?? info?.count ?? doneImages.length) || 0;
    const skippedCount = Number(info?.skipped || 0);
    const skipNote = skippedCount > 0 ? `（跳过 ${skippedCount} 张缺失）` : "";

    if (isZip) {
      const fullPath = String(info?.path || "");
      const fileName = String(info?.fileName || fullPath.split(/[\\/]/).pop() || "作品导出.zip");
      const targetDir = String(info?.dir || "");
      exportBanner.appendChild(el("div", { class: "wd-export-info" },
        el("strong", { style: { color: "#1e5638" } }, `✓ 已导出 ZIP：${fileName}${skipNote}`),
        fullPath ? el("span", { class: "wd-export-path mono", title: fullPath }, fullPath) : null
      ));
      exportBanner.appendChild(el("div", { class: "wd-export-actions" },
        (fullPath || targetDir) ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            try {
              if (fullPath) {
                await api("POST", `/api/works/${encodeURIComponent(run.id)}/reveal`, { path: fullPath });
              } else {
                await api("POST", "/api/works/reveal-dir", { path: targetDir });
              }
            } catch (e) {
              toast(e.message || "打开目录失败");
            }
          },
        }, "📂 打开所在目录") : null,
        fullPath ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => toast((await copyText(fullPath)) ? "已复制 ZIP 完整路径" : "复制失败"),
        }, "📋 复制路径") : null,
        el("button", {
          type: "button",
          class: "wd-ico-btn",
          "aria-label": "关闭导出提示",
          onClick: () => { exportBanner.hidden = true; },
        }, "✕")
      ));
    } else {
      const dirPath = String(info?.dir || "");
      exportBanner.appendChild(el("div", { class: "wd-export-info" },
        el("strong", { style: { color: "#1e5638" } }, `✓ 已导出 ${exportedCount} 张图片到目录${skipNote}`),
        dirPath ? el("span", { class: "wd-export-path mono", title: dirPath }, dirPath) : null
      ));
      exportBanner.appendChild(el("div", { class: "wd-export-actions" },
        dirPath ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            try {
              await api("POST", "/api/works/reveal-dir", { path: dirPath });
            } catch (e) {
              toast(e.message || "打开目录失败");
            }
          },
        }, "📂 打开目录") : null,
        dirPath ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => toast((await copyText(dirPath)) ? "已复制导出目录路径" : "复制失败"),
        }, "📋 复制路径") : null,
        el("button", {
          type: "button",
          class: "wd-ico-btn",
          "aria-label": "关闭导出提示",
          onClick: () => { exportBanner.hidden = true; },
        }, "✕")
      ));
    }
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
  const exportBtnLabel = () => (doneImages.length >= 2 ? `📤 批量导出 (${doneImages.length}张)` : "💾 导出");
  const exportBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      if (!doneImages.length) return toast("暂无可导出的成品图片");
      const workTitle = cleanWorkTitleForStack(run.title) || "作品导出";
      openBatchExportPopover(exportBtn, {
        items: doneImages.map((im) => ({
          imageId: im.id,
          path: im.path,
          title: cleanWorkTitleForStack(im.title || im.theme || run.title || "") || workTitle,
          group: workTitle,
        })),
        runIds: [run.id],
        count: doneImages.length,
        title: workTitle,
        allowGroupByWork: false,
        defaultGroupByWork: false,
        onBusyChange: (busy) => {
          exportBtn.disabled = busy;
          exportBtn.textContent = busy ? "导出中…" : exportBtnLabel();
        },
        onExported: (res, mode) => showExportBanner(res, mode),
      });
    },
  }, exportBtnLabel());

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

  const sendToRemixBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "将本作品图片送入「灵感复刻」（支持仅换画风、纯词复刻、借风重做、提炼画风/构图或提取角色进资产工坊）",
    onClick: () => {
      const cur = doneImages[activeIdx] || doneImages[0];
      if (!cur?.path) return;
      const orderedPaths = [
        cur.path,
        ...doneImages.map((im) => im?.path).filter((p) => p && p !== cur.path),
      ];
      closeModal();
      ctx.go("remix", {
        note: {
          refs: orderedPaths,
          title: run.title || "",
          text: String(originalReqText || cur.prompt || "").trim(),
        },
      });
    },
  }, "✦ 灵感复刻");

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

  const makePostBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "用本组作品创建一篇笔记草稿",
    onClick: async () => {
      const refs = doneImages.slice(0, 18).map((im) => ({ runId: run.id, imageId: im.id }));
      if (!refs.length) { toast("暂无可用成图"); return; }
      try {
        const res = await api("POST", "/api/posts", {
          platform: "xiaohongshu",
          title: (run.title || "新笔记").slice(0, 20),
          images: refs,
        });
        if (res?.post?.id) {
          closeModal();
          ctx.go("works", { openPost: res.post.id });
        }
      } catch (e) { toast(e?.message || "创建笔记失败", { type: "error" }); }
    },
  }, "📝 做成笔记");

  const publishNoteBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "将本组作品直接同步到小红书、抖音图文、微信公众号贴图（小绿书）等平台草稿箱/待发编辑页",
    onClick: () => {
      if (!doneImages.length) { toast("暂无可用成图"); return; }
      const media = doneImages.slice(0, 20).map((im, idx) => ({
        path: im.path,
        role: idx === 0 ? "cover" : "slide",
        filename: String(im.path || "").split(/[\\/]/).pop() || `slide_${idx + 1}.png`,
        placeholder: `local://${idx}`,
      }));
      const workTitle = Array.from(String(run.title || "图文笔记").trim()).slice(0, 20).join("");
      const curImg = doneImages[activeIdx] || doneImages[0];
      const workBody = String(originalReqText || curImg?.theme || curImg?.prompt || expandedInfo?.defaultPrompt || "").trim();
      const workTags = Array.isArray(run.tags) ? run.tags.filter(Boolean) : [];
      closeModal();
      openPublishModal({
        source: "post",
        draftKey: `work:${run.id}`,
        title: workTitle,
        plainText: workBody,
        markdown: workBody,
        tags: workTags,
        media,
        defaultTargets: ["xiaohongshu"],
      });
    },
  }, "🚀 发图文笔记");

  const setCoverBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "将当前预览图片设为本组作品封面",
    onClick: async () => {
      const im = doneImages[activeIdx];
      if (!im || activeIdx === 0) return;
      setCoverBtn.disabled = true;
      try {
        const res = await api("POST", `/api/works/${encodeURIComponent(run.id)}/images/${encodeURIComponent(im.id)}/cover`, {});
        if (res?.run?.images) {
          run.images = res.run.images;
          doneImages = run.images.filter((x) => x.status === "done" && x.path);
        }
        state.imgRev = Date.now();
        selectImage(0);
        toast("✓ 已设为本组封面");
        onChanged?.();
      } catch (e) {
        toast(e?.message || "设置封面失败", { type: "error" });
      } finally {
        syncImageActionVisibility();
      }
    },
  }, "★ 设为封面");

  const deleteSingleImgBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "仅将当前预览图片剔除并移至 .trash 回收站",
    onClick: async () => {
      const im = doneImages[activeIdx];
      if (!im || doneImages.length <= 1) return;
      const ok = await confirmModal({
        title: "剔除此张图片",
        message: `确定将当前第 ${activeIdx + 1} 张图片移至 .trash 回收站吗？\n\n本组其余 ${doneImages.length - 1} 张图片会保留。`,
        tone: "danger",
        confirmText: "剔除此图",
      });
      if (!ok) return;
      deleteSingleImgBtn.disabled = true;
      try {
        const res = await api("DELETE", `/api/works/${encodeURIComponent(run.id)}/images/${encodeURIComponent(im.id)}`);
        if (res?.run?.images) {
          run.images = res.run.images;
          doneImages = run.images.filter((x) => x.status === "done" && x.path);
        } else {
          doneImages.splice(activeIdx, 1);
        }
        selectedIds.delete(im.id);
        state.imgRev = Date.now();
        if (doneImages.length) selectImage(Math.min(activeIdx, doneImages.length - 1));
        syncImageActionVisibility();
        renderPane();
        toast("✓ 已剔除该图片（移入 .trash）");
        onChanged?.();
      } catch (e) {
        toast(e?.message || "剔除图片失败", { type: "error" });
      } finally {
        deleteSingleImgBtn.disabled = false;
      }
    },
  }, "🗑 剔除此图");

  const wechatDragBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "按住拖进微信 / 桌面，或单击复制图片",
    onClick: async () => {
      if (Date.now() - (wechatDragBtn._lastMediaDragAt || 0) < 400) return;
      const im = doneImages[activeIdx];
      if (!im) return;
      await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
      inkFeedback("已复制，也可按住拖进微信", { icon: "copy" });
    },
  }, "💬 拖到微信");
  bindNativeMediaDrag(wechatDragBtn, () => {
    const im = doneImages[activeIdx] || doneImages[0];
    return { kind: "image", path: im?.path || "", title: cleanWorkTitleForStack(run.title) || "handraw" };
  });

  const moreMenuList = el("div", { class: "wd-more-popover" },
    makePostBtn,
    publishNoteBtn,
    setCoverBtn,
    deleteSingleImgBtn,
    extractStyleBtn,
    extractLayoutBtn,
    refetchBtn,
    revealBtn
  );
  const moreMenu = el("details", { class: "wd-more-menu" },
    el("summary", { class: "btn btn-sm" }, "更多 ▾"),
    moreMenuList
  );
  moreMenuList.addEventListener("click", () => { moreMenu.open = false; });

  const activitySubmitBtn = createActivitySubmitTriggerButton(() => {
    const curImg = doneImages[activeIdx] || doneImages[0];
    return {
      initialImagePath: curImg?.path || "",
      initialThumb: curImg?.thumb || curImg?.path || "",
      initialPrompt: String(originalReqText || curImg?.prompt || curImg?.theme || expandedInfo?.defaultPrompt || "").trim(),
      initialStyle: String(curImg?.style1 || run.style1 || (Array.isArray(run.styles) ? run.styles[0] : "") || "").trim(),
      initialLayout: String(curImg?.layout || run.layout || "").trim(),
      initialTitle: cleanWorkTitleForStack(run.title) || "桌面端作品",
    };
  }, { canShow: () => doneImages.length > 0 });

  const regionEditBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-accent-soft",
    title: "框选或打点局部修改错别字、标题数字或多余元素，保留其余画面不变",
    onClick: () => {
      const im = doneImages[activeIdx] || doneImages[0];
      if (!im?.path) return;
      void openImageRegionEditorModal({
        imageUrl: versionedLocalImg(im.path, state.imgRev, 1440),
        refPath: im.path,
        ratio: parsedRec.ratio || "",
        parentRunId: run.id || "",
        defaultModelRef: run.model || "",
        defaultResolution: parsedRec.resolution || "",
        title: cleanWorkTitleForStack(run.title) || "作品局部精修",
        onCompleted: async (res) => {
          state.imgRev = Date.now();
          invalidateApiCache(["/api/works"]);
          invalidateRunDetailCache();
          await Promise.resolve(onChanged?.());
          if (res?.runId && stageCol.isConnected) {
            await mountRun(res.runId, curNavIdx, 0, { isVersionJump: true });
          }
        },
      });
    },
  }, "🖌 局部改图 / 改字");

  const stageDock = el("div", { class: "wd-dock" },
    el("div", { class: "wd-dock-group" },
      regionEditBtn,
      copyImgBtn,
      wechatDragBtn,
      remixRecipeBtn,
      sendToRemixBtn,
      editImgBtn
    ),
    el("div", { class: "wd-dock-group" }, activitySubmitBtn, exportBtn, moreMenu)
  );
  const syncImageActionVisibility = () => {
    const hasImgs = doneImages.length > 0;
    const multi = doneImages.length > 1;
    regionEditBtn.hidden = !hasImgs;
    copyImgBtn.hidden = !hasImgs;
    wechatDragBtn.hidden = !hasImgs;
    if (typeof activitySubmitBtn._syncActivityVisibility === "function") {
      activitySubmitBtn._syncActivityVisibility();
    }
    sendToRemixBtn.hidden = !hasImgs;
    editImgBtn.hidden = !hasImgs;
    exportBtn.hidden = !hasImgs;
    if (!exportBtn.disabled) {
      exportBtn.textContent = exportBtnLabel();
    }
    exportBtn.title = multi
      ? `批量导出本组 ${doneImages.length} 张图片（导出原图到文件夹、存到下载目录或打包 ZIP）`
      : "导出当前作品图片（另存到文件夹、存到下载目录或打包 ZIP）";
    makePostBtn.hidden = !hasImgs;
    publishNoteBtn.hidden = !hasImgs;
    extractStyleBtn.hidden = !hasImgs;
    extractLayoutBtn.hidden = !hasImgs;
    remixRecipeBtn.textContent = isDirectPrompt ? "⚡ 同提示词再画" : "✨ 同配方再画";
    setCoverBtn.hidden = !multi;
    setCoverBtn.disabled = activeIdx === 0;
    setCoverBtn.textContent = activeIdx === 0 ? "★ 当前封面" : "★ 设为封面";
    deleteSingleImgBtn.hidden = !multi;
    prevBtn.hidden = !(multi || hasCrossNav);
    nextBtn.hidden = !(multi || hasCrossNav);
    filmstripEl.hidden = !multi;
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
      invalidateRunDetailCache(run.id);
      syncRunToNavList();
      saveHint.hidden = false;
      setTimeout(() => { saveHint.hidden = true; }, 1600);
      onChanged?.();
    } catch (e) {
      toast(e.message || "保存标题失败");
    }
  };
  titleIn.addEventListener("blur", commitTitle);
  titleIn.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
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
      invalidateRunDetailCache(run.id);
      syncRunToNavList();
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
      const delId = run.id;
      await api("DELETE", `/api/works/${encodeURIComponent(delId)}`);
      invalidateRunDetailCache(delId);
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

  saveInspBtn.hidden = !isDirectPrompt;
  const headBar = el("div", { class: "wd-head" },
    el("div", { class: "wd-title-wrap" }, titleIn, saveHint),
    el("div", { class: "wd-head-actions" },
      starBtn,
      saveInspBtn,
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

  // ---------- Details Tab Components (rebuilt in-place when flipping works, #875) ----------
  const isLongPromptText = (txt) => {
    const s = String(txt || "");
    return s.length > 220 || s.split("\n").length > 5;
  };
  const makePromptToggleBtn = (preEl) => {
    const btn = el("button", {
      type: "button",
      class: "btn btn-sm",
      hidden: true,
      onClick: () => {
        const exp = preEl.classList.toggle("is-expanded");
        btn.textContent = exp ? "收起" : "展开";
      },
    }, "展开");
    return btn;
  };

  let directPromptCard = null;
  let preSkillCard = null;
  let postSkillCard = null;
  let workOrgCard = null;
  let workOutcomeCard = null;
  let syncPostSkillCard = () => {};

  const rebuildDetailCards = () => {
    const directSpecsChips = [];
    const pushDirectChip = (k, v) => {
      if (!v) return;
      directSpecsChips.push(el("span", { class: "work-recipe-chip" }, el("span", { class: "k" }, k), el("strong", null, v)));
    };
    if (parsedRec.ratio) pushDirectChip("比例", parsedRec.ratio);
    if (parsedRec.resolution) pushDirectChip("分辨率", parsedRec.resolution);
    if (parsedRec.quality) pushDirectChip("规格", parsedRec.quality);
    if (run.modelLabel || run.model) pushDirectChip("生图模型", shortModelLabel(run.modelLabel || run.model));

    let activeDirectText = expandedInfo.defaultPrompt || originalReqText || "";
    const directPromptPre = el("pre", { class: "work-prompt-viewer mono", style: { fontSize: "12.5px" } }, activeDirectText || "（未记录生图提示词）");
    const directToggleBtn = makePromptToggleBtn(directPromptPre);
    directToggleBtn.hidden = !isLongPromptText(activeDirectText);
    const copyDirectBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => toast((await copyText(activeDirectText)) ? "已复制提示词" : "复制失败"),
    }, "📋 复制提示词");

    directPromptCard = el("div", { class: "work-info-card", "data-work-section": "direct-prompt" },
      el("div", { class: "work-info-head" },
        el("div", { class: "work-info-title" },
          el("span", { class: "work-info-step is-direct" }, "⚡ 提示词直出"),
          "未调用手绘 Skill"
        ),
        el("div", { class: "row", style: { gap: "4px" } }, directToggleBtn, copyDirectBtn)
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
    const foldedExtras = [];
    if (parsedRec.text) {
      if (String(parsedRec.text).length > 40) foldedExtras.push(["画面文案", parsedRec.text]);
      else pushChip("画面文案", parsedRec.text);
    }
    if (parsedRec.extra) {
      if (String(parsedRec.extra).length > 40) foldedExtras.push(["补充要求", parsedRec.extra]);
      else pushChip("补充要求", parsedRec.extra);
    }
    if (run.modelLabel || run.model) pushChip("生图模型", shortModelLabel(run.modelLabel || run.model));

    const foldedExtrasEl = foldedExtras.length
      ? el("details", { class: "wd-extra-fold" },
          el("summary", null, `展开补充约束（${foldedExtras.map(([k]) => k).join(" / ")}）`),
          ...foldedExtras.map(([k, v]) => el("div", { class: "wd-extra-fold-item" },
            el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600" } }, k),
            el("pre", { class: "work-prompt-viewer" }, v)
          ))
        )
      : null;

    const prePromptPre = el("pre", { class: "work-prompt-viewer" }, originalReqText || "（本次创作未单独记录用户原始输入）");
    const preToggleBtn = makePromptToggleBtn(prePromptPre);
    preToggleBtn.hidden = !isLongPromptText(originalReqText);

    preSkillCard = el("div", { class: "work-info-card", "data-work-section": "pre-skill" },
      el("div", { class: "work-info-head" },
        el("div", { class: "work-info-title" },
          el("span", { class: "work-info-step" }, "① Skill 解析前"),
          "配方参数与原始输入"
        ),
        el("div", { class: "row", style: { gap: "4px" } },
          preToggleBtn,
          originalReqText ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast((await copyText(originalReqText)) ? "已复制原始输入" : "复制失败"),
          }, "📋 复制") : null
        )
      ),
      recipeChips.length
        ? el("div", { class: "work-recipe-grid" }, ...recipeChips)
        : el("span", { class: "muted", style: { fontSize: "12px" } }, "本次创作未选择画风/图型配方参数（纯提示词生图）。"),
      foldedExtrasEl,
      el("div", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "用户原始输入提示词"),
        prePromptPre
      )
    );

    let activeExpandedText = expandedInfo.defaultPrompt;
    const expandedPre = el("pre", { class: "work-prompt-viewer mono", style: { fontSize: "12px" } }, "");
    const expandedToggleBtn = makePromptToggleBtn(expandedPre);
    const expandedSwitchRow = el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } });
    const copyExpandedBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => toast((await copyText(activeExpandedText)) ? "已复制解析后提示词" : "复制失败"),
    }, "📋 复制");

    syncPostSkillCard = () => {
      const curImg = doneImages[activeIdx];
      if (isDirectPrompt) {
        activeDirectText = String(curImg?.prompt || expandedInfo.defaultPrompt || originalReqText || "").trim();
        directPromptPre.textContent = activeDirectText || "（未记录生图提示词）";
        copyDirectBtn.hidden = !activeDirectText;
        directToggleBtn.hidden = !isLongPromptText(activeDirectText);
        directToggleBtn.textContent = directPromptPre.classList.contains("is-expanded") ? "收起" : "展开";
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
        expandedToggleBtn.hidden = !isLongPromptText(txt);
        expandedToggleBtn.textContent = expandedPre.classList.contains("is-expanded") ? "收起" : "展开";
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

    postSkillCard = el("div", { class: "work-info-card", "data-work-section": "post-skill" },
      el("div", { class: "work-info-head" },
        el("div", { class: "work-info-title" },
          el("span", { class: "work-info-step" }, "② Skill 解析后"),
          "生图模型实际提示词"
        ),
        el("div", { class: "row", style: { gap: "4px" } }, expandedToggleBtn, copyExpandedBtn)
      ),
      expandedSwitchRow,
      expandedPre
    );
    workOrgCard = buildWorkOrgCard(run, () => {
      invalidateRunDetailCache(run.id);
      syncRunToNavList();
      onChanged?.();
    }, navCtx?.facets || cachedOrgFacets);
    workOutcomeCard = buildWorkOutcomeCard(run, () => {
      invalidateRunDetailCache(run.id);
      syncRunToNavList();
      onChanged?.();
    });
  };
  rebuildDetailCards();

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
    loadHeroProgressive(im);
    const metaParts = [];
    if (hasCrossNav) metaParts.push(`作品 ${curNavIdx + 1} / ${navCtx.runIds.length}`);
    if (doneImages.length > 1) metaParts.push(`第 ${activeIdx + 1} / ${doneImages.length} 张`);
    else if (im.width && im.height) metaParts.push(`${im.width}×${im.height}`);
    else if (run.modelLabel || run.model) metaParts.push(shortModelLabel(run.modelLabel || run.model));
    stageMetaEl.textContent = metaParts.join(" · ") || modeLabel(run.mode || "single");
    stageMetaEl.hidden = !stageMetaEl.textContent;
    syncImageActionVisibility();
    renderFilmstrip();
    syncPostSkillCard();
    if (!inspPromptDirty && im.prompt) {
      inspPromptIn.value = String(im.prompt).trim();
    }
    if (doneImages.length > 1) {
      const nextIm = doneImages[(activeIdx + 1) % doneImages.length];
      if (nextIm?.path) preloadHeroImage(nextIm.path, state.imgRev);
    }
  };

  const applyDetailPayload = (detailObj, { keepImage = false, imgIdx = 0 } = {}) => {
    curData = buildParsedDetailData(detailObj);
    run = curData.run;
    doneImages = curData.doneImages;
    doneVersions = curData.doneVersions;
    parsedRec = curData.parsedRec;
    expandedInfo = curData.expandedInfo;
    originalReqText = curData.originalReqText;
    isDirectPrompt = curData.isDirectPrompt;
    runRefs = curData.runRefs;
    sourceDoc = curData.sourceDoc;
    publishMode = isDirectPrompt ? "inspiration" : "work";
    publishedInspReceipt = run.publishedInspirationId
      ? { id: run.publishedInspirationId, url: run.publishedInspirationUrl || "", price: 0 }
      : null;
    conflictNotice = null;
    similarWarningNotice = null;
    selectedIds = new Set(doneImages.slice(0, 12).map((i) => i.id));
    lastSavedTitle = run.title || "";
    if (document.activeElement !== titleIn) titleIn.value = lastSavedTitle;
    starBtn.textContent = run.starred ? "★" : "☆";
    starBtn.classList.toggle("is-starred", Boolean(run.starred));
    starBtn.title = run.starred ? "取消标星收藏" : "标星收藏";
    saveInspBtn.hidden = !isDirectPrompt;
    inspPromptDirty = false;
    inspPromptIn.value = expandedInfo.defaultPrompt || originalReqText || "";
    renderStageTopBadges();
    rebuildDetailCards();
    if (!keepImage) {
      if (doneImages.length) {
        selectImage(Math.max(0, Math.min(doneImages.length - 1, imgIdx)));
      } else {
        heroImg.hidden = true;
        emptyHero.hidden = false;
        brokenCard.hidden = true;
        zoomBtn.hidden = true;
        stageMetaEl.textContent = hasCrossNav ? `作品 ${curNavIdx + 1} / ${navCtx.runIds.length} · 暂无图片` : "暂无图片";
        syncImageActionVisibility();
        syncPostSkillCard();
      }
    } else {
      syncImageActionVisibility();
      syncPostSkillCard();
    }
    renderPane();
  };

  let autoPagingBusy = false;
  const maybeAutoLoadMore = () => {
    if (!hasCrossNav || typeof navCtx.ensureMore !== "function" || autoPagingBusy) return;
    if (curNavIdx < navCtx.runIds.length - 6) return;
    autoPagingBusy = true;
    void navCtx.ensureMore().then((added) => {
      if (added && shell.isConnected) {
        const im = doneImages[activeIdx];
        const metaParts = [`作品 ${curNavIdx + 1} / ${navCtx.runIds.length}`];
        if (doneImages.length > 1) metaParts.push(`第 ${activeIdx + 1} / ${doneImages.length} 张`);
        else if (im?.width && im?.height) metaParts.push(`${im.width}×${im.height}`);
        else if (run.modelLabel || run.model) metaParts.push(shortModelLabel(run.modelLabel || run.model));
        stageMetaEl.textContent = metaParts.join(" · ");
        schedulePrefetch();
      }
    }).finally(() => { autoPagingBusy = false; });
  };

  const schedulePrefetch = () => {
    clearTimeout(prefetchTimer);
    if (!hasCrossNav) return;
    prefetchTimer = setTimeout(() => prefetchNeighborRuns(navCtx, curNavIdx), 120);
  };

  const mountRun = async (targetId, nextNavIdx, targetImgIdx = 0, { isVersionJump = false } = {}) => {
    const seq = ++mountSeq;
    if (!isVersionJump && hasCrossNav) curNavIdx = nextNavIdx;
    maybeAutoLoadMore();
    trashArmed = false;
    clearTimeout(trashTimer);
    trashBtn.textContent = "🗑";
    trashBtn.classList.remove("is-danger-arm");
    exportBanner.hidden = true;
    moreMenu.open = false;

    const cached = runDetailCache.get(targetId) || null;
    if (cached) {
      applyDetailPayload(cached, { keepImage: false, imgIdx: targetImgIdx });
      schedulePrefetch();
      return;
    }

    const seed = !isVersionJump && hasCrossNav && Array.isArray(navCtx.runs) ? navCtx.runs[nextNavIdx] : null;
    if (seed && seed.id === targetId) {
      applyDetailPayload({ run: seed, versions: [], resolvedRecipe: {}, _partial: true }, { keepImage: false, imgIdx: targetImgIdx });
    }

    try {
      const full = await fetchRunDetailCached(targetId);
      if (seq !== mountSeq || !shell.isConnected) return;
      applyDetailPayload(full, { keepImage: Boolean(seed && seed.id === targetId), imgIdx: targetImgIdx });
      schedulePrefetch();
    } catch (e) {
      if (seq !== mountSeq || !shell.isConnected) return;
      toast(e?.message || "加载作品详情失败");
    }
  };

  const stepPrev = () => {
    if (doneImages.length > 1 && activeIdx > 0) {
      selectImage(activeIdx - 1);
      return;
    }
    if (hasCrossNav) {
      const nextIndex = (curNavIdx - 1 + navCtx.runIds.length) % navCtx.runIds.length;
      const targetId = navCtx.runIds[nextIndex];
      if (targetId && targetId !== run.id) {
        void mountRun(targetId, nextIndex, 0);
      }
      return;
    }
    if (doneImages.length > 1) selectImage(activeIdx - 1);
  };

  const stepNext = () => {
    if (doneImages.length > 1 && activeIdx < doneImages.length - 1) {
      selectImage(activeIdx + 1);
      return;
    }
    if (hasCrossNav) {
      const nextIndex = (curNavIdx + 1) % navCtx.runIds.length;
      const targetId = navCtx.runIds[nextIndex];
      if (targetId && targetId !== run.id) {
        void mountRun(targetId, nextIndex, 0);
      }
      return;
    }
    if (doneImages.length > 1) selectImage(activeIdx + 1);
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

  prevBtn.addEventListener("click", stepPrev);
  nextBtn.addEventListener("click", stepNext);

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
      pane.appendChild(workOrgCard);
      if (workOutcomeCard) pane.appendChild(workOutcomeCard);
      if (curData.partial) {
        pane.appendChild(el("div", { class: "work-info-card muted", style: { fontSize: "12px", textAlign: "center", padding: "14px" } }, "正在加载完整配方与提示词…"));
      } else if (isDirectPrompt) {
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

      const submitWorkPublish = async (acknowledgeSimilar = false) => {
        if (!selectedIds.size) return toast("请至少勾选 1 张已完成的图片");
        submitBtn.disabled = true;
        const prevLabel = submitBtn.textContent;
        conflictNotice = null;
        similarWarningNotice = null;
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
            ...(acknowledgeSimilar ? { acknowledgeSimilar: true } : {}),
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
          } else if (e?.code === "similar_content_warning") {
            similarWarningNotice = e.message || "发现站内已有较相似的作品，确认差异明显后可继续发布为新版本。";
            renderPane();
          }
          toast(e.message || "发布失败");
          submitBtn.disabled = false;
          submitBtn.textContent = prevLabel;
        }
      };

      if (similarWarningNotice) {
        pubWrap.appendChild(el("div", { class: "work-published-card", style: { borderColor: "var(--accent)" } },
          el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
            el("strong", null, "⚠ 检测到较相似的站内作品"),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: () => void submitWorkPublish(true),
            }, "仍要发布为新版本")
          ),
          el("span", { class: "muted", style: { fontSize: "12px" } }, similarWarningNotice)
        ));
      }

      submitBtn.addEventListener("click", () => void submitWorkPublish(false));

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

  // Keyboard review hotkeys (←/→ switch image or cross-work, S star, F fullscreen, Delete trash)
  const onKeyDown = (e) => {
    const tag = (e.target && e.target.tagName) || "";
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.target?.isContentEditable) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "ArrowLeft" && (doneImages.length > 1 || hasCrossNav)) {
      e.preventDefault();
      stepPrev();
    } else if (e.key === "ArrowRight" && (doneImages.length > 1 || hasCrossNav)) {
      e.preventDefault();
      stepNext();
    } else if (e.key === "s" || e.key === "S") {
      e.preventDefault();
      starBtn.click();
    } else if (e.key === "f" || e.key === "F") {
      e.preventDefault();
      openFullLightbox();
    } else if (e.key === "Delete") {
      e.preventDefault();
      trashBtn.click();
    }
  };
  document.addEventListener("keydown", onKeyDown);

  renderStageTopBadges();
  if (doneImages.length) {
    selectImage(activeIdx);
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
      clearTimeout(prefetchTimer);
      mountSeq++;
      heroLoadSeq++;
    },
  });

  if (curData.partial) {
    const seq = ++mountSeq;
    void fetchRunDetailCached(run.id).then((full) => {
      if (seq !== mountSeq || !shell.isConnected) return;
      applyDetailPayload(full, { keepImage: true, imgIdx: activeIdx });
      schedulePrefetch();
      maybeAutoLoadMore();
    }).catch((err) => {
      console.error("[works] detail hydrate failed:", err);
      if (seq === mountSeq && shell.isConnected) {
        curData.partial = false;
        renderPane();
      }
    });
  } else {
    schedulePrefetch();
    maybeAutoLoadMore();
  }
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
    const localRunsMap = (res.localRuns && typeof res.localRuns === "object") ? res.localRuns : {};
    const localThumbsMap = (res.localThumbs && typeof res.localThumbs === "object") ? res.localThumbs : {};
    if (!list.length) {
      stage.appendChild(el("div", { class: "card muted" }, "暂无已完成的网站生图历史。"));
      return;
    }
    const enriched = list.map((it) => {
      const imgs = it.images || (it.imageUrl ? [it.imageUrl] : (it.coverUrl ? [it.coverUrl] : []));
      const urls = imgs.map((x) => (typeof x === "string" ? x : (x.url || x.imageUrl || ""))).filter(Boolean);
      const histId = String(it.id || it.genId || it.runId || "").trim();
      const workId = String(it.workId || it.publishedWorkId || "").trim();
      const localRunId = localRunsMap[histId] || localRunsMap[workId] || "";
      const pageURL = it.url || (workId ? `${base}/t/work-${workId}` : `${base}/studio`);
      return { it, urls, histId, workId, localRunId, pageURL };
    });
    const pendingSync = enriched.filter((x) => !x.localRunId && x.urls.length > 0);
    const syncedCount = enriched.filter((x) => Boolean(x.localRunId)).length;

    const batchSyncBtn = pendingSync.length > 0
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => {
            batchSyncBtn.disabled = true;
            let doneN = 0;
            let failN = 0;
            for (let i = 0; i < pendingSync.length; i++) {
              const row = pendingSync[i];
              batchSyncBtn.textContent = `同步中 (${i + 1}/${pendingSync.length})…`;
              try {
                await api("POST", `/api/site/history/${encodeURIComponent(row.histId || row.workId || "site")}/download`, {
                  title: row.it.title || row.it.originalRequest || "网站作品",
                  prompt: row.it.prompt || row.it.originalRequest || "",
                  model: row.it.model || "site",
                  images: row.urls.map((u) => (u.startsWith("http") ? u : base + u)),
                  siteRunId: row.histId,
                  workId: row.workId,
                  workUrl: row.workId ? row.pageURL : "",
                });
                doneN++;
              } catch {
                failN++;
              }
            }
            toast(failN ? `同步完成：成功 ${doneN} 条，失败 ${failN} 条` : `✓ 已全部同步 ${doneN} 条到本地作品库`);
            clear(stage);
            await drawSiteHistory(stage, ctx, { listenSWR: false });
          },
        }, `⬇ 一键同步未下载到本地 (${pendingSync.length})`)
      : null;

    const bar = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "12px", gap: "8px", flexWrap: "wrap" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } },
        `共 ${enriched.length} 条网站生图记录 · 已同步本地 ${syncedCount} 条 · 待同步 ${pendingSync.length} 条`
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        batchSyncBtn,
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
      )
    );
    stage.appendChild(bar);
    const grid = masonry();
    enriched.forEach(({ it, urls, histId, workId, localRunId, pageURL }) => {
      const localThumbPath = localRunId ? (localThumbsMap[localRunId] || "") : "";
      const remoteURL = urls[0] ? remoteThumb(urls[0], 480, base) : "/img/logo.svg";
      const fullURL = localThumbPath ? versionedLocalImg(localThumbPath, state.imgRev, 480) : remoteURL;
      const directURL = urls[0] ? (urls[0].startsWith("http") ? urls[0] : base + urls[0]) : "";
      const cleanSiteTitle = cleanWorkTitleForStack(it.title || it.originalRequest || "网站记录") || "网站记录";
      const formattedTime = formatSiteHistoryTime(it.createdAt || it.updatedAt || "");
      const modelShort = shortModelLabel(it.model || "");
      const subMeta = [modelShort, formattedTime].filter(Boolean).join(" · ") || "网站生图";
      let cardEl = null;
      let triedRemote = !localThumbPath;
      let triedDirect = false;
      const thumbImg = el("img", { class: "style-thumb", src: fullURL, alt: cleanSiteTitle, loading: "lazy", decoding: "async" });
      if (fullURL !== "/img/logo.svg") {
        if (!localThumbPath) bindRemoteImgRetry(thumbImg);
        thumbImg.addEventListener("error", () => {
          if (!triedRemote && remoteURL && remoteURL !== "/img/logo.svg") {
            triedRemote = true;
            thumbImg.src = remoteURL;
            return;
          }
          if (!triedDirect && directURL && thumbImg.src !== directURL) {
            triedDirect = true;
            thumbImg.src = directURL;
            return;
          }
          if (thumbImg.dataset.siteFallbackApplied === "1") return;
          thumbImg.dataset.siteFallbackApplied = "1";
          const ph = el("div", { class: "wk-site-thumb-fallback" },
            el("span", { style: { fontSize: "20px", opacity: "0.7" } }, "🖼"),
            el("span", null, "云端预览暂不可用")
          );
          thumbImg.replaceWith(ph);
        });
      }
      cardEl = el("div", { class: "style-card" },
        thumbImg,
        el("div", { class: "style-body" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            el("div", { class: "style-name" }, cleanSiteTitle),
            localRunId ? el("span", { class: "badge badge-ok", style: { flexShrink: "0" } }, "✓ 已同步本地") : null
          ),
          el("div", { class: "muted", style: { fontSize: "11.5px" } }, subMeta)
        ),
        el("div", { class: "style-actions" },
          localRunId
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: () => openRunDetail(localRunId, ctx, null),
              }, "👁 本地查看")
            : (urls.length ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: async () => {
                  try {
                    const dl = await api("POST", `/api/site/history/${encodeURIComponent(histId || workId || "site")}/download`, {
                      title: it.title || it.originalRequest || "网站作品",
                      prompt: it.prompt || it.originalRequest || "",
                      model: it.model || "site",
                      images: urls.map((u) => (u.startsWith("http") ? u : base + u)),
                      siteRunId: histId,
                      workId,
                      workUrl: workId ? pageURL : "",
                    });
                    inkFeedback(dl.alreadySynced ? "已存在本地作品库" : "已存到本地作品库", { tone: "seal" });
                    state.tab = "local";
                    renderWorks(stage.parentElement, ctx, { openRun: dl.run?.id });
                  } catch (e) { toast(e.message); }
                },
              }, "⬇ 下载到本地") : null),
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
    const inspLinkBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => ctx.go("inspirations"),
    }, "💡 打开我的灵感库 →");
    filterBar.append(pills, el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, inspLinkBtn, refreshBtn));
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
    if ((item.bucket === "inspirations" || item.bucket === "works") && item.thumbSrc) {
      const saveLocalInspBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "将此网站收藏存为本地灵感库条目，供后续创作参考",
        onClick: async () => {
          saveLocalInspBtn.disabled = true;
          try {
            await api("POST", "/api/inspirations", {
              title: item.title || "网站收藏灵感",
              imageUrl: item.thumbSrc,
              source: "community",
              sourceUrl: item.pageURL,
              tags: item.bucketLabel ? [item.bucketLabel] : [],
              autoShareSkip: true,
            });
            inkFeedback("已存入我的灵感库", { icon: "heart", tone: "seal" });
            saveLocalInspBtn.textContent = "✓ 已存灵感";
          } catch (e) {
            saveLocalInspBtn.disabled = false;
            toast(e?.message || "存入灵感库失败", { type: "error" });
          }
        },
      }, "💡 存为本地灵感");
      actionBtns.push(saveLocalInspBtn);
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
