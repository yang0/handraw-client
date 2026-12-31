import { api, bindIntentPrefetch, bindLocalImgFallback, bindRemoteImgRetry, clear, closeModal, confirmModal, copyText, el, galleryImg, getCachedApi, inkFeedback, localImg, onEvent, openURL, packImg, prefetchApi, pulseAnchor, showModal, toast, toWebp } from "../api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions, unlockSingleAssetWithGuide } from "../economy.js";
import { categoryDefaultPrice, createSectionAutoShareToggle, getAutoShareSnapshot } from "../autoshare.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";
import { createTextModelPicker } from "../skills-ui.js";
import {
  assetCategoryLabel,
  bindPageImagePaste,
  confirmGalleryDelete,
  createGalleryBatch,
  deleteAssetCategory,
  extractClipboardImageFiles,
  fetchAssetCategories,
  fileDisplayName,
  fileToDataUrl,
  openReferencePickerModal,
  readClipboardImagesViaApi,
  saveAssetCategory,
} from "./ref-picker.js";
import { masonry } from "../masonry.js";
import { isPrivateOrMineResource, loadResourceRanking, makeResourceEmptyCover, rankResourceItems, resourceDisplayCode, resourceSafeAlt, resourceThumbUrl } from "./studio-controls.js";

const BUILTIN_GALLERY_IDS = new Set(["styles", "layouts", "colors", "tones", "assets", "characters", "props", "scenes"]);

const state = {
  tab: "styles", // styles | layouts | colors | tones
  group: "",
  groups: { layouts: "", colors: "", tones: "", assets: "" },
  q: "",
  compareStyles: new Map(), // styleCode -> style item (max 4)
};

const layoutNames = {
  community: "社区共享",
  "comic-storyboard": "漫画分镜", ecommerce: "电商图型",
  infographic: "信息图", "ip-character": "角色设计", logo: "Logo 设计", "social-card": "社媒卡片",
};
const assetNames = { character: "角色", prop: "道具", scene: "场景" };

function categoryName(value) {
  return String(value || "其他").replace(/^[A-Z]{1,4}(?:-\d+)?[\s·:：、-]+(?=[\u3400-\u9fff])/, "");
}

// Add categories using the existing atlas sidebar and card styles.
function drawCatalog(stage, { kind, title, allLabel, items, groupKey, groupLabel, groups = [], card, before, empty, observerScope = null }) {
  const categories = new Map(groups.map((g) => [g.key, { ...g, count: 0 }]));
  for (const item of items) {
    const key = groupKey(item) || "other";
    if (!categories.has(key)) categories.set(key, { key, label: groupLabel(item), count: 0 });
    categories.get(key).count++;
  }
  if (state.groups[kind] && !categories.has(state.groups[kind])) state.groups[kind] = "";
  const nav = el("div", { class: "atlas-groups", role: "group", "aria-label": `${title}分类` });
  const right = el("div");
  const grid = masonry();
  const sentinel = el("div", { style: { height: "20px" } });
  if (before) right.appendChild(before);
  right.appendChild(grid);
  right.appendChild(sentinel);
  if (categories.size > 1) stage.appendChild(el("div", { class: "atlas-wrap" }, nav, right));
  else stage.appendChild(right);

  let catalogIo = null;
  const stopCatalogObserver = () => {
    if (!catalogIo) return;
    if (observerScope) observerScope.disconnect(catalogIo);
    else catalogIo.disconnect();
    catalogIo = null;
  };

  for (const group of [{ key: "", label: allLabel, count: items.length }, ...categories.values()]) {
    nav.appendChild(el("button", {
      type: "button", class: "group-btn", dataset: { group: group.key },
      onClick: () => { state.groups[kind] = group.key; paint(); },
    }, el("span", null, categoryName(group.label)), el("span", { class: "muted" }, String(group.count))));
  }
  function paint() {
    stopCatalogObserver();
    nav.querySelectorAll("button").forEach((button) => {
      const selected = button.dataset.group === state.groups[kind];
      button.classList.toggle("active", selected);
      button.setAttribute("aria-pressed", String(selected));
    });
    clear(grid);
    const query = state.q.trim().toLowerCase();
    const selected = state.groups[kind];
    const visible = items.filter((item) =>
      (!selected || (groupKey(item) || "other") === selected) &&
      (!query || JSON.stringify(item).toLowerCase().includes(query))
    );
    if (!visible.length) {
      sentinel.hidden = true;
      const emptyNode = typeof empty === "function" ? empty(selected) : empty;
      grid.appendChild(query ? el("div", { class: "card muted" }, "没有找到匹配的资源")
        : emptyNode instanceof Node ? emptyNode : el("div", { class: "card muted" }, emptyNode || "这个分类暂时没有资源"));
      return;
    }
    let offset = 0;
    const batchSize = 24;
    const appendBatch = () => {
      const slice = visible.slice(offset, offset + batchSize);
      offset += slice.length;
      slice.forEach((item) => grid.appendChild(card(item)));
      if (offset >= visible.length) {
        sentinel.hidden = true;
        stopCatalogObserver();
      }
    };
    sentinel.hidden = false;
    appendBatch();
    if (offset < visible.length) {
      catalogIo = new IntersectionObserver((entries) => {
        if (entries.some((e) => e.isIntersecting)) appendBatch();
      }, { rootMargin: "300px" });
      if (observerScope) observerScope.track(catalogIo);
      catalogIo.observe(sentinel);
    }
  }
  paint();
}

function styleCatalogPath() {
  return state.q || state.group
    ? `/api/resources/styles?q=${encodeURIComponent(state.q)}&group=${encodeURIComponent(state.group)}`
    : "/api/resources/styles";
}

export async function renderAtlas(root, ctx, params = {}) {
  root.releaseAtlas?.();
  const renderKey = Symbol();
  root.atlasRender = renderKey;
  if (params.tab) state.tab = params.tab;
  if (state.tab === "assets") {
    state.tab = "styles";
    ctx?.go?.("asset-kits");
    return;
  }
  if (state.tab === "mine") { state.tab = "styles"; state.group = MINE; }
  if (params.group !== undefined) {
    if (state.tab === "styles") state.group = params.group;
    else if (state.tab === "layouts") state.groups.layouts = params.group;
  }
  if (params.q !== undefined) state.q = params.q;
  // Prepare the next catalogue off-screen. Slow requests must not clear
  // a gallery that is already being browsed.
  const destination = ctx.pickResource ? document.createDocumentFragment() : root;
  if (destination === root) clear(root);

  const validTabKeys = new Set(["styles", "layouts", "colors", "tones"]);
  if (!validTabKeys.has(state.tab)) state.tab = "styles";

  let observerGen = 0;
  const activeObservers = new Set();
  const observerScope = {
    gen: () => observerGen,
    isCurrent: (g) => g === observerGen && root.atlasRender === renderKey && !ctx.gallerySignal?.aborted,
    track(io) {
      if (io) activeObservers.add(io);
      return io;
    },
    disconnect(io) {
      if (!io) return;
      try { io.disconnect(); } catch {}
      activeObservers.delete(io);
    },
    clear() {
      observerGen++;
      for (const io of activeObservers) {
        try { io.disconnect(); } catch {}
      }
      activeObservers.clear();
    },
  };

  let summary = getCachedApi("/api/resources/summary") || { groups: [], counts: {} };
  const hasCachedSummary = Array.isArray(summary.groups) && summary.groups.length > 0;
  const summaryPromise = api("GET", "/api/resources/summary").catch(() => ({ groups: [], counts: {} }));

  const tabMeta = [
    ["styles", "画风"],
    ["layouts", "图型"],
    ["colors", "主题色"],
    ["tones", "影调"],
  ];
  const tabButtons = new Map();
  const tabBar = el("div", { class: "tabs atlas-tabs" });
  const syncTabLabels = (sum) => {
    const counts = sum?.counts || {};
    tabMeta.forEach(([k, baseLabel]) => {
      const btn = tabButtons.get(k);
      if (btn) btn.textContent = `${baseLabel} (${counts[k] || 0})`;
    });
  };
  tabMeta.forEach(([k, baseLabel]) => {
    const btn = el("button", {
      type: "button",
      class: "tab" + (state.tab === k ? " active" : ""),
      dataset: { tab: k },
      "aria-pressed": String(state.tab === k),
      onClick: () => {
        if (ctx.pickResource && state.tab !== k) state.q = "";
        state.tab = k;
        renderAtlas(root, ctx);
      },
    }, `${baseLabel} (${summary.counts?.[k] || 0})`);
    tabButtons.set(k, btn);
    bindIntentPrefetch(btn, () => {
      if (k === "styles") {
        void prefetchApi(styleCatalogPath());
        void prefetchApi("/api/mine/styles");
      } else if (k === "layouts") {
        void prefetchApi("/api/resources/layouts");
        void prefetchApi("/api/mine/layouts");
      } else if (k === "colors") {
        void prefetchApi("/api/resources/colors");
      } else if (k === "tones") {
        void prefetchApi("/api/resources/tones");
      }
    });
    tabBar.appendChild(btn);
  });

  // Single summary handler updates tab counts as soon as /api/resources/summary resolves
  // (runs in parallel with active catalog; never registered twice).
  const summaryReady = summaryPromise.then((fresh) => {
    if (root.atlasRender !== renderKey || ctx.gallerySignal?.aborted) return null;
    summary = fresh || { groups: [], counts: {} };
    syncTabLabels(summary);
    return summary;
  });

  // Start the active tab's fetch in parallel with /api/resources/summary.
  const initialTabPrefetch = (() => {
    if (state.tab === "styles") {
      const mineOnly = state.group === MINE;
      return {
        tab: "styles",
        stylesRes: mineOnly ? Promise.resolve({ items: [] }) : api("GET", styleCatalogPath()),
        mineRes: api("GET", "/api/mine/styles").catch(() => ({ items: [] })),
        ranking: mineOnly ? Promise.resolve(null) : loadResourceRanking("style").catch(() => null),
        summary: hasCachedSummary ? null : summaryReady,
        summaryUpdate: hasCachedSummary ? summaryReady : null,
      };
    }
    if (state.tab === "layouts") {
      return {
        tab: "layouts",
        layoutsRes: api("GET", "/api/resources/layouts"),
        mineRes: api("GET", "/api/mine/layouts").catch(() => ({ items: [] })),
        ranking: loadResourceRanking("layout").catch(() => null),
      };
    }
    if (state.tab === "colors") {
      return {
        tab: "colors",
        colorsRes: api("GET", "/api/resources/colors"),
      };
    }
    if (state.tab === "tones") {
      return {
        tab: "tones",
        tonesRes: api("GET", "/api/resources/tones"),
      };
    }
    return null;
  })();

  const searchInput = el("input", {
    class: "input",
    type: "search",
    value: state.q,
    placeholder: "搜索编号（FA-002）、名称、作者或特征…",
    style: { width: "260px" },
  });
  let timer = null;
  searchInput.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(() => { state.q = searchInput.value; drawContent(); }, 180);
  });

  let manualSyncing = false;
  const syncResourcesBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    "data-atlas-sync-resources": "1",
    title: "立即从官网拉取最新画风、图型目录及个人云端画风/图型",
    onClick: async () => {
      if (manualSyncing) return;
      manualSyncing = true;
      syncResourcesBtn.disabled = true;
      syncResourcesBtn.textContent = "⏳ 同步中…";
      try {
        const res = await api("POST", "/api/update/resources", {});
        const parts = [];
        if (res?.communityStyles || res?.communityLayouts) {
          parts.push(`官网目录（${res.communityStyles || 0} 画风 / ${res.communityLayouts || 0} 图型）`);
        }
        if (res?.minePulled > 0) parts.push(`个人云端 ${res.minePulled} 条`);
        if (res?.changed > 0) parts.push(`基础包 ${res.changed} 文件`);
        if (res?.skillUpdated) parts.push("内置 Skill 已升级");
        inkFeedback(parts.length ? "已更新画风图型" : "已是最新");
        await renderAtlas(root, ctx);
      } catch (e) {
        toast(e?.message || "同步画风与图型失败");
      } finally {
        manualSyncing = false;
        if (syncResourcesBtn.isConnected) {
          syncResourcesBtn.disabled = false;
          syncResourcesBtn.textContent = "🔄 更新画风图型";
        }
      }
    },
  }, "🔄 更新画风图型");

  const findByImageBtn = state.tab === "styles"
    ? el("button", {
        type: "button",
        class: "btn btn-sm atlas-find-img-btn",
        title: "上传或粘贴一张喜欢的参考图，AI 提取视觉语言并自动匹配画廊中最接近的画风",
        onClick: () => openFindStyleByImageModal(ctx, () => renderAtlas(root, ctx)),
      }, "📷 以图找画风")
    : null;

  const quickCreateHeadBtn = state.tab === "styles"
    ? el("button", {
        type: "button",
        class: "btn btn-primary btn-sm atlas-create-btn",
        onClick: () => openEditStyleDialog({}, () => { state.group = MINE; renderAtlas(root, ctx); }),
      }, "＋ 新建画风")
    : (state.tab === "layouts"
      ? el("button", {
          type: "button",
          class: "btn btn-primary btn-sm atlas-create-btn",
          onClick: () => openEditLayoutDialog({}, () => { state.groups.layouts = "mine"; renderAtlas(root, ctx); }),
        }, "＋ 新建图型")
      : null);

  const atlasAutoToggle = (state.tab === "styles" || state.tab === "layouts")
    ? createSectionAutoShareToggle({
        kind: state.tab === "styles" ? "style" : "layout",
        label: state.tab === "styles" ? "自动发布画风" : "自动发布图型",
      })
    : null;

  destination.appendChild(el("div", { class: "page-head atlas-head" },
    el("h1", { class: "page-title" }, "风格画廊"),
    el("div", { class: "row atlas-toolbar" }, tabBar, searchInput, atlasAutoToggle ? atlasAutoToggle.el : null, findByImageBtn, quickCreateHeadBtn, syncResourcesBtn)
  ));

  const stage = el("div");
  destination.appendChild(stage);

  let eventRefreshTimer = null;
  const unsubAtlasEvents = onEvent((msg) => {
    if (!root.isConnected) {
      unsubAtlasEvents();
      return;
    }
    // A studio selection stays stable while the new catalogue warms up.
    // The next tab change or explicit refresh picks up the new data.
    if (manualSyncing || ctx.pickResource) return;
    if (msg?.type === "resources_changed" || msg?.type === "pack") {
      clearTimeout(eventRefreshTimer);
      eventRefreshTimer = setTimeout(() => {
        if (stage.isConnected && !manualSyncing) {
          renderAtlas(root, ctx);
        }
      }, 350);
    }
  });

  async function drawContent(prefetched = null) {
    observerScope.clear();
    clear(stage);
    try {
      const p = prefetched && prefetched.tab === state.tab ? prefetched : null;
      if (state.tab === "styles") await drawStyles(stage, summary.groups || [], ctx, summary.counts?.styles || 0, observerScope, p);
      else if (state.tab === "layouts") await drawLayouts(stage, ctx, observerScope, p);
      else if (state.tab === "colors") await drawColors(stage, ctx, observerScope, p);
      else if (state.tab === "tones") await drawTones(stage, ctx, observerScope, p);
      else if (state.tab === "assets") await drawAssets(stage, ctx);
    } catch (e) {
      if (root.atlasRender !== renderKey || ctx.gallerySignal?.aborted) return;
      observerScope.clear();
      clear(stage);
      stage.appendChild(el("div", { class: "card col", style: { gap: "8px", marginTop: "8px" } },
        el("strong", null, "该分类暂时无法加载"),
        el("span", { class: "muted" }, e?.message || String(e)),
        el("div", { class: "row" },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => drawContent() }, "重试")
        )
      ));
    }
  }

  const release = () => {
    clearTimeout(timer);
    clearTimeout(eventRefreshTimer);
    observerScope.clear();
    unsubAtlasEvents();
    ctx.gallerySignal?.removeEventListener("abort", release);
    delete root.releaseAtlas;
  };
  root.releaseAtlas = release;
  ctx.gallerySignal?.addEventListener("abort", release, { once: true });
  await drawContent(initialTabPrefetch);
  if (root.atlasRender !== renderKey || ctx.gallerySignal?.aborted) return;
  if (destination !== root) {
    root.replaceChildren(destination);
    root.scrollTop = 0;
  }
  if (params.openStyle) openStyleDetail(params.openStyle, ctx, () => renderAtlas(root, ctx));
}

async function drawStyles(stage, groups, ctx, totalStylesCount = 0, observerScope = null, prefetched = null) {
  const myGen = observerScope?.gen?.();
  const mineOnly = state.group === MINE;
  const [res, mineRes, styleRanking, resolvedSummary] = await Promise.all([
    prefetched?.stylesRes ?? (mineOnly ? Promise.resolve({ items: [] }) : api("GET", styleCatalogPath())),
    prefetched?.mineRes ?? api("GET", "/api/mine/styles").catch(() => ({ items: [] })),
    prefetched?.ranking ?? (mineOnly ? Promise.resolve(null) : loadResourceRanking("style").catch(() => null)),
    prefetched?.summary ?? Promise.resolve(null),
  ]);
  if (observerScope && myGen !== undefined && !observerScope.isCurrent(myGen)) return;
  let effectiveGroups = Array.isArray(resolvedSummary?.groups) ? resolvedSummary.groups : groups;
  let effectiveTotalStylesCount = Number(resolvedSummary?.counts?.styles) > 0
    ? Number(resolvedSummary.counts.styles)
    : totalStylesCount;
  const query = state.q.trim().toLowerCase();
  const mineAll = mineRes.items || [];
  const mine = mineAll.filter((m) => !query || JSON.stringify(m).toLowerCase().includes(query));
  const minePublishedCodes = new Set(
    mineAll.map((m) => String(m?.published?.code || "").toUpperCase()).filter(Boolean)
  );
  const officialRaw = (res.items || []).filter((x) => {
    if (x.source === "mine") return false;
    // Avoid showing duplicate cards in "全部流派" when user's own style is also published to community (#162).
    if (state.group === "" && minePublishedCodes.has(String(x.number || "").toUpperCase())) return false;
    return true;
  });
  const official = styleRanking?.order?.length ? rankResourceItems(officialRaw, styleRanking) : officialRaw;
  // My styles lead "全部流派" and own the "我的画风" group.
  const items = [...(state.group === "" || mineOnly ? mine.map((m) => ({ ...m, _mine: true })) : []), ...official];

  const groupCountEls = new Map();
  const groupBtn = (key, label, count, extra = "") => {
    const cntEl = el("span", { class: "muted" }, String(count));
    groupCountEls.set(key, cntEl);
    return el("button", {
      type: "button",
      class: "group-btn" + extra + (state.group === key ? " active" : ""),
      "aria-pressed": String(state.group === key),
      onClick: () => { state.group = key; drawStylesWrap(); },
    }, el("span", null, label), cntEl);
  };
  const fallbackAllCount = Math.max(
    0,
    effectiveGroups.filter((g) => g.code !== "MY" && g.code !== "EXCLUSIVE").reduce((total, g) => total + g.count, 0)
      + mineAll.length
      - minePublishedCodes.size
  );
  const allStylesCount = Number(effectiveTotalStylesCount) > 0 ? Number(effectiveTotalStylesCount) : fallbackAllCount;
  const groupNav = el("div", { class: "atlas-groups" },
    groupBtn("", "全部流派", allStylesCount),
    groupBtn(MINE, "我的画风", mineAll.length, " group-mine")
  );
  effectiveGroups.filter((g) => g.code !== "MY").forEach((g) => {
    groupNav.appendChild(groupBtn(g.code, categoryName(g.zh || g.en), g.count));
  });

  if (prefetched?.summaryUpdate) {
    const prevCodes = effectiveGroups.filter((g) => g.code !== "MY").map((g) => g.code).join(",");
    void prefetched.summaryUpdate.then((fresh) => {
      if (!fresh || (observerScope && myGen !== undefined && !observerScope.isCurrent(myGen))) return;
      if (!Array.isArray(fresh.groups)) return;
      const nextGroups = fresh.groups;
      const nextTotal = Number(fresh.counts?.styles) > 0 ? Number(fresh.counts.styles) : effectiveTotalStylesCount;
      effectiveGroups = nextGroups;
      effectiveTotalStylesCount = nextTotal;
      const nextCodes = nextGroups.filter((g) => g.code !== "MY").map((g) => g.code).join(",");
      if (nextCodes !== prevCodes) {
        drawStylesWrap();
        return;
      }
      const nextFallbackAll = Math.max(
        0,
        nextGroups.filter((g) => g.code !== "MY" && g.code !== "EXCLUSIVE").reduce((total, g) => total + g.count, 0)
          + mineAll.length
          - minePublishedCodes.size
      );
      const allEl = groupCountEls.get("");
      if (allEl) allEl.textContent = String(Number(fresh.counts?.styles) > 0 ? Number(fresh.counts.styles) : nextFallbackAll);
      nextGroups.filter((g) => g.code !== "MY").forEach((g) => {
        const cEl = groupCountEls.get(g.code);
        if (cEl) cEl.textContent = String(g.count);
      });
    });
  }

  function drawStylesWrap() {
    observerScope?.clear();
    clear(stage);
    drawStyles(stage, effectiveGroups, ctx, effectiveTotalStylesCount, observerScope);
  }

  const grid = masonry();
  const sentinel = el("div", { style: { height: "20px" } });
  let offset = 0;
  const batchSize = 24;

  const compareTrayHost = el("div", { class: "atlas-compare-tray-host" });
  const syncCompareTray = () => {
    clear(compareTrayHost);
    if (state.compareStyles.size === 0) return;
    const picked = Array.from(state.compareStyles.values());
    compareTrayHost.appendChild(el("div", { class: "atlas-compare-tray" },
      el("div", { class: "atlas-compare-chips" },
        el("strong", { class: "atlas-compare-count" }, `⚖ 已选 ${picked.length}/4 个画风`),
        ...picked.map((st) => {
          const chipSrc = isPrivateOrMineResource(st)
            ? resourceThumbUrl(st)
            : (String(st.image || "").trim() ? packImg(st.image, 120) : resourceThumbUrl(st));
          return el("span", { class: "atlas-compare-chip" },
            chipSrc
              ? bindRemoteImgRetry(el("img", { src: chipSrc, alt: resourceSafeAlt(st, "style") }), { compact: true })
              : el("span", { "aria-hidden": "true", title: "待补封面" }, "🎨"),
            el("span", null, `${resourceDisplayCode(st)} ${resourceSafeAlt(st, "style")}`.trim()),
            el("button", {
              type: "button",
              class: "atlas-compare-chip-del",
              title: "移出对比",
              onClick: () => {
                state.compareStyles.delete(st.number);
                drawStylesWrap();
              },
            }, "×")
          );
        })
      ),
      el("div", { class: "row", style: { gap: "8px", flexShrink: 0 } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            state.compareStyles.clear();
            drawStylesWrap();
          },
        }, "清空"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openStyleCompareModal(ctx, drawStylesWrap),
        }, `打开并排对比台 (${picked.length})`)
      )
    ));
  };

  let styleIo = null;
  const appendBatch = () => {
    const slice = items.slice(offset, offset + batchSize);
    offset += slice.length;
    slice.forEach((s) => {
      if (s._mine) {
        grid.appendChild(mineStyleCard(s, ctx, drawStylesWrap));
        return;
      }
      const isProtected = Boolean(s.promptHidden || s.siteModelOnly || s.source === "community" || s.source === "exclusive");
      const isLocked = isProtected && !s.unlocked && !s.isMine;
      const cost = Math.max(1, Number(s.unlockCost || 1));
      const badgeEl = isProtected
        ? (isLocked
            ? el("span", { class: "badge badge-warn" }, `🔒 ${cost} 积分`)
            : el("span", { class: "badge badge-ok" }, s.isMine ? "我的共享" : "✓ 已解锁 · 网站模型"))
        : (s.source && s.source !== "official" ? el("span", { class: "badge badge-accent" }, s.source === "mine" ? "我的" : "已解锁") : null);
      const inCompare = state.compareStyles.has(s.number);
      const compareBtn = el("button", {
        type: "button",
        class: "btn btn-sm atlas-compare-btn" + (inCompare ? " is-active" : ""),
        title: inCompare ? "从画风对比台中移除" : "加入并排画风对比台（最多 4 个）",
        onClick: (e) => {
          e.stopPropagation();
          if (state.compareStyles.has(s.number)) {
            state.compareStyles.delete(s.number);
            compareBtn.classList.remove("is-active");
            compareBtn.textContent = "⚖ 对比";
          } else {
            if (state.compareStyles.size >= 4) {
              toast("对比台最多同时并排对比 4 个画风");
              return;
            }
            state.compareStyles.set(s.number, s);
            compareBtn.classList.add("is-active");
            compareBtn.textContent = "✓ 对比中";
          }
          syncCompareTray();
        },
      }, inCompare ? "✓ 对比中" : "⚖ 对比");

      const styleTitle = resourceSafeAlt(s, "style");
      const openDetail = () => openStyleDetail(s.number, ctx, drawStylesWrap);
      const card = el("div", { class: "style-card" },
        renderAtlasResourceCover(s, {
          kind: "style",
          className: "style-thumb",
          width: 480,
          onClick: openDetail,
        }),
        el("div", { class: "style-body", onClick: openDetail },
          el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px" } },
            el("span", { class: "style-code" }, resourceDisplayCode(s)),
            badgeEl
          ),
          el("div", { class: "style-name" }, styleTitle),
          isProtected
            ? el("div", { class: "style-traits muted" }, s.source === "exclusive"
                ? "官网限定 · 🔒 提示词已隐藏 · 仅限网站模型生图"
                : `${s.authorName ? `by ${s.authorName} · ` : ""}🔒 提示词已隐藏 · 仅限网站模型生图`)
            : el("div", { class: "style-traits" }, s.traits || s.reference)
        ),
        el("div", { class: "style-actions" },
          isLocked
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: (e) => {
                  e.stopPropagation();
                  unlockSingleAssetWithGuide(s, {
                    stacked: true,
                    kind: "style",
                    actionLabel: "使用该画风",
                    onUnlocked: () => {
                      s.unlocked = true;
                      drawStylesWrap();
                    },
                  });
                },
              }, `🔓 解锁 (${cost}积分)`)
            : ctx.pickResource?.("style", s) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { style: s.number }) }, isProtected ? "☁ 网站模型创作" : "用于创作"),
          compareBtn
        )
      );
      grid.appendChild(card);
    });
    if (offset >= items.length) {
      sentinel.remove();
      if (styleIo) {
        if (observerScope) observerScope.disconnect(styleIo);
        else styleIo.disconnect();
        styleIo = null;
      }
    }
  };

  appendBatch();
  syncCompareTray();
  if (offset < items.length) {
    styleIo = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) appendBatch();
    }, { rootMargin: "300px" });
    if (observerScope) observerScope.track(styleIo);
    styleIo.observe(sentinel);
  }

  const toolbar = mineToolbar([], drawStylesWrap, mineOnly ? "自建的画风只描述视觉语言；登录后会同步到你的网站账号，满意后可以发布到社区。" : "");
  const emptyMine = el("div", { class: "card mine-empty" },
    el("strong", null, "还没有自己的画风"),
    el("span", { class: "muted" }, "上传 1–5 张参考图，自动提取纯视觉特征；或者在任意画风详情里「另存为我的画风」再微调。"),
    el("div", { class: "row" },
      el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openEditStyleDialog({}, drawStylesWrap) }, "从参考图建画风")
    )
  );
  const right = el("div", null,
    toolbar,
    items.length === 0 ? (mineOnly && !query ? emptyMine : el("div", { class: "card muted" }, "没有找到匹配的画风")) : grid,
    sentinel,
    compareTrayHost
  );
  stage.appendChild(el("div", { class: "atlas-wrap" }, groupNav, right));
}

function openStyleCompareModal(ctx, onChanged) {
  const getList = () => Array.from(state.compareStyles.values());
  if (!getList().length) {
    toast("请先在画廊勾选 2–4 个需要并排对比的画风");
    return;
  }

  const themeInput = el("input", {
    type: "text",
    class: "input",
    value: "午后窗边的手冲咖啡与旧书本，阳光斜洒在木桌上",
    placeholder: "输入同一测试画面主题，一键实测各画风表现…",
    style: { flex: "1", minWidth: "220px" },
  });
  const ratioSel = el("select", { class: "select select-sm", style: { width: "92px" } },
    el("option", { value: "1:1", selected: true }, "1:1"),
    el("option", { value: "3:4" }, "3:4"),
    el("option", { value: "16:9" }, "16:9")
  );

  const liveResults = new Map(); // styleCode -> { status, thumb, error, runId }
  let pollTimers = [];
  const clearPolls = () => {
    pollTimers.forEach((t) => clearTimeout(t));
    pollTimers = [];
  };

  const colsHost = el("div", { class: "atlas-compare-grid" });
  const runCompare = async () => {
    const list = getList();
    const theme = themeInput.value.trim();
    if (!theme) {
      toast("请输入测试画面主题");
      themeInput.focus();
      return;
    }
    const hasProtected = list.some((s) => Boolean(s.promptHidden || s.siteModelOnly || s.source === "community" || s.source === "exclusive") && !s.isMine);
    if (preflightGeneratePermissions({
      model: hasProtected ? "site:default" : "",
      styles: list,
      styleIds: list.map((s) => s.number),
      stacked: true,
      actionLabel: `继续同题对比 (${list.length}个画风)`,
      onUnlocked: () => {
        onChanged?.();
        renderColumns();
        void runCompare();
      },
    })) {
      return;
    }
    runAllBtn.disabled = true;
    runAllBtn.textContent = "⏳ 提交实测中…";
    clearPolls();
    try {
      for (const st of list) {
        liveResults.set(st.number, { status: "running", thumb: "", error: "" });
      }
      renderColumns();
      for (const st of list) {
        try {
          const res = await api("POST", "/api/generate", {
            mode: "single",
            title: `画风对比 · ${st.number}`,
            originalRequest: theme,
            recipe: { styleIds: [st.number], ratio: ratioSel.value || "1:1", resolution: "1k" },
            items: [{ theme }],
          });
          const runId = res?.run?.id || "";
          liveResults.set(st.number, { status: "running", runId });
          if (runId) pollRunForStyle(st.number, runId);
        } catch (err) {
          const handled = maybeHandleGenerationPermissionError(err, {
            stacked: true,
            styles: list,
            actionLabel: "继续同题对比",
            onRetry: () => {
              onChanged?.();
              renderColumns();
              void runCompare();
            },
          });
          liveResults.set(st.number, {
            status: "failed",
            error: handled ? "需完成解锁或充值后重试" : (err?.message || "提交失败"),
          });
          renderColumns();
          if (handled || err?.authCanceled) break;
        }
      }
    } finally {
      runAllBtn.disabled = false;
      runAllBtn.textContent = `🚀 同题各生 1 张实测 (${getList().length})`;
    }
  };
  const runAllBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: () => { void runCompare(); },
  }, `🚀 同题各生 1 张实测 (${getList().length})`);

  function pollRunForStyle(styleCode, runId, attempt = 0) {
    if (!colsHost.isConnected || attempt > 80) return;
    const t = setTimeout(async () => {
      try {
        const res = await api("GET", `/api/works/${encodeURIComponent(runId)}`, null, { noCache: true });
        const run = res?.run || res;
        const im = (run?.images || [])[0];
        if (im?.status === "done" && im.path) {
          liveResults.set(styleCode, { status: "done", thumb: localImg(im.thumb || im.path, 640), runId });
          renderColumns();
          return;
        }
        if (im?.status === "failed" || run?.status === "failed") {
          liveResults.set(styleCode, { status: "failed", error: im?.error || run?.error || "生成失败", runId });
          renderColumns();
          return;
        }
      } catch {}
      pollRunForStyle(styleCode, runId, attempt + 1);
    }, 1800);
    pollTimers.push(t);
  }

  function renderColumns() {
    clear(colsHost);
    const list = getList();
    colsHost.style.setProperty("--compare-cols", String(Math.max(2, Math.min(4, list.length))));
    runAllBtn.textContent = `🚀 同题各生 1 张实测 (${list.length})`;
    if (!list.length) {
      closeModal();
      return;
    }
    list.forEach((st) => {
      const isProtected = Boolean(st.promptHidden || st.siteModelOnly || st.source === "community" || st.source === "exclusive");
      const live = liveResults.get(st.number);
      colsHost.appendChild(el("div", { class: "atlas-compare-col" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px" } },
          el("span", { class: "badge badge-accent" }, st.number),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              state.compareStyles.delete(st.number);
              onChanged?.();
              renderColumns();
            },
          }, "移出")
        ),
        el("strong", { style: { fontSize: "14px" } }, resourceSafeAlt(st, "style")),
        renderAtlasResourceCover(st, {
          kind: "style",
          className: "atlas-compare-sample",
          width: 640,
        }),
        live ? el("div", { class: "atlas-compare-live" },
          live.status === "done" && live.thumb
            ? bindLocalImgFallback(el("img", {
                src: live.thumb,
                alt: "同题实测结果",
                class: "atlas-compare-live-img",
                onClick: () => { if (live.runId) { clearPolls(); closeModal(); ctx.go("works", { openRun: live.runId }); } },
              }))
            : live.status === "failed"
              ? el("span", { class: "muted", style: { color: "var(--danger, #c62828)", fontSize: "12px" } }, `✕ ${live.error}`)
              : el("span", { class: "muted", style: { fontSize: "12px" } }, "⏳ 正在实测绘制…")
        ) : null,
        el("p", { class: "atlas-compare-traits muted" },
          isProtected ? "🔒 云端保护画风（使用网站模型生图）" : (st.traits || st.reference || "官方视觉画风")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { width: "100%", justifyContent: "center", marginTop: "auto" },
          onClick: () => {
            clearPolls();
            closeModal();
            ctx.go("create", { style: st.number, theme: themeInput.value.trim() });
          },
        }, "✨ 选用此画风去创作")
      ));
    });
  }

  renderColumns();
  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("div", { class: "atlas-compare-testbar" },
      themeInput,
      ratioSel,
      runAllBtn
    ),
    colsHost
  );

  showModal("⚖ 画风并排对比与同题实测台", body, [
    el("button", {
      type: "button",
      class: "btn",
      onClick: () => {
        clearPolls();
        closeModal();
      },
    }, "关闭"),
  ], { className: "modal-wide" });
}

async function prepareImageDataUrlForAnalyze(file) {
  const raw = await fileToDataUrl(file);
  if (!raw || !raw.startsWith("data:image/")) return "";
  try {
    const resized = await new Promise((resolve) => {
      const img = new Image();
      img.decoding = "async";
      img.onload = () => {
        const w = img.naturalWidth || 0;
        const h = img.naturalHeight || 0;
        if (!w || !h) { resolve(""); return; }
        const maxEdge = 1280;
        const scale = Math.min(1, maxEdge / Math.max(w, h));
        if (scale === 1 && raw.length < 1_500_000 && /^data:image\/(jpeg|jpg|png);base64,/i.test(raw)) {
          resolve(raw);
          return;
        }
        const canvas = document.createElement("canvas");
        canvas.width = Math.max(1, Math.round(w * scale));
        canvas.height = Math.max(1, Math.round(h * scale));
        const g = canvas.getContext("2d");
        if (!g) { resolve(""); return; }
        g.fillStyle = "#ffffff";
        g.fillRect(0, 0, canvas.width, canvas.height);
        g.drawImage(img, 0, 0, canvas.width, canvas.height);
        const jpeg = canvas.toDataURL("image/jpeg", 0.88);
        resolve(jpeg && jpeg.startsWith("data:image/") ? jpeg : "");
      };
      img.onerror = () => resolve("");
      img.src = raw;
    });
    if (resized) return resized;
  } catch {}
  return raw;
}

function openFindStyleByImageModal(ctx, onRefresh) {
  let currentImagePayload = ""; // data:image/... or local file path
  let analyzing = false;
  let selectedModelRef = "";
  let modalOpen = true;

  const previewImg = el("img", {
    class: "atlas-find-preview",
    hidden: true,
    alt: "待识别参考图",
  });
  const dropHint = el("div", { class: "atlas-find-drop-hint" },
    el("span", { class: "atlas-find-drop-ico", "aria-hidden": "true" }, "🖼"),
    el("strong", null, "点击选择图片、拖拽图片至此，或直接按 Ctrl+V 粘贴截图"),
    el("span", { class: "muted" }, "AI 将剥离具体人物与场景，提取纯视觉笔触/色彩肌理，并匹配画廊中最相近的画风")
  );
  // Keep file input OUTSIDE dropZone so programmatic fileIn.click() never bubbles back into dropZone (#462).
  const fileIn = el("input", {
    type: "file",
    accept: "image/*,.png,.jpg,.jpeg,.webp,.gif,.bmp,.avif",
    class: "hidden",
    tabIndex: -1,
  });
  const resultsHost = el("div", { class: "col", style: { gap: "10px" } });
  const modelPickerHost = el("div", { class: "atlas-find-model-host" });

  const reanalyzeBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary hidden",
    onClick: () => runAnalyze(),
  }, "🔄 重新识别");

  const changeImgBtn = el("button", {
    type: "button",
    class: "btn btn-sm hidden",
    onClick: () => fileIn.click(),
  }, "📂 换一张图");

  const previewActions = el("div", { class: "atlas-find-preview-bar hidden" },
    changeImgBtn,
    reanalyzeBtn
  );

  const syncPreviewUI = () => {
    const hasImg = Boolean(currentImagePayload);
    previewImg.hidden = !hasImg;
    dropHint.hidden = hasImg;
    dropZone.classList.toggle("has-image", hasImg);
    previewActions.classList.toggle("hidden", !hasImg);
    changeImgBtn.classList.toggle("hidden", !hasImg);
    reanalyzeBtn.classList.toggle("hidden", !hasImg);
    reanalyzeBtn.disabled = analyzing || !hasImg;
    reanalyzeBtn.textContent = analyzing ? "🔍 识别中…" : "🔄 重新识别";
  };

  const handleFile = async (file) => {
    if (!file) return;
    const isImg = String(file?.type || "").startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(file?.name || "");
    if (!isImg) {
      toast("请选择或拖入图片文件（PNG / JPG / WebP）");
      return;
    }
    try {
      const dataUrl = await prepareImageDataUrlForAnalyze(file);
      if (!dataUrl) {
        toast("图片读取失败，请更换一张图片重试");
        return;
      }
      currentImagePayload = dataUrl;
      previewImg.src = dataUrl;
      syncPreviewUI();
      await runAnalyze();
    } catch (e) {
      toast(e?.message || "读取图片失败");
    }
  };

  const handleLocalPath = async (localPath) => {
    const clean = String(localPath || "").trim();
    if (!clean) return;
    currentImagePayload = clean;
    previewImg.src = localImg(clean, 640);
    syncPreviewUI();
    await runAnalyze();
  };

  fileIn.addEventListener("change", () => {
    const f = fileIn.files?.[0];
    fileIn.value = "";
    if (f) handleFile(f);
  });

  const dropZone = el("div", {
    class: "atlas-find-dropzone",
    role: "button",
    tabIndex: 0,
    "aria-label": "点击选择图片或拖拽图片到此处进行画风识别",
    onClick: () => {
      if (!analyzing) fileIn.click();
    },
    onKeydown: (e) => {
      if ((e.key === "Enter" || e.key === " ") && !analyzing) {
        e.preventDefault();
        fileIn.click();
      }
    },
    onDragenter: (e) => {
      e.preventDefault();
      dropZone.classList.add("is-dragover");
    },
    onDragover: (e) => {
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
      dropZone.classList.add("is-dragover");
    },
    onDragleave: (e) => {
      if (e.relatedTarget && dropZone.contains(e.relatedTarget)) return;
      dropZone.classList.remove("is-dragover");
    },
    onDrop: (e) => {
      e.preventDefault();
      dropZone.classList.remove("is-dragover");
      const f = e.dataTransfer?.files?.[0];
      if (f) handleFile(f);
    },
  }, previewImg, dropHint);

  const pickLocalBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: () => fileIn.click(),
  }, "📂 选择图片");

  const pasteBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      try {
        const res = await readClipboardImagesViaApi();
        if (res?.supported && res.files?.length) {
          await handleFile(res.files[0]);
          return;
        }
        if (res?.supported && !res.files?.length) {
          toast("剪贴板中未检测到图片，请先截图或复制图片");
          return;
        }
        toast("请直接按 Ctrl/⌘ + V 粘贴剪贴板图片");
      } catch (e) {
        toast(e?.message || "读取剪贴板失败，请尝试直接按 Ctrl+V 粘贴");
      }
    },
  }, "📋 剪贴板粘贴");

  const pickLibraryBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      openReferencePickerModal({
        currentRefs: [],
        maxCount: 1,
        title: "选择 1 张图片以图找画风",
        initialTab: "works",
        stacked: true,
        onConfirm: (nextRefs) => {
          const picked = Array.isArray(nextRefs) && nextRefs[0] ? String(nextRefs[0]).trim() : "";
          if (picked) handleLocalPath(picked);
        },
      });
    },
  }, "🖼 从作品/灵感选图");

  async function runAnalyze() {
    if (!currentImagePayload || analyzing) return;
    analyzing = true;
    syncPreviewUI();
    clear(resultsHost);
    resultsHost.appendChild(el("div", { class: "card atlas-find-loading" },
      el("span", { class: "dot-pulse", "aria-hidden": "true" }),
      el("span", null, "正在识别图像笔触、色彩与媒介特征并检索画廊…")
    ));
    try {
      const payload = {
        mode: "vision",
        images: [currentImagePayload],
        kind: "style",
        purpose: "find",
      };
      if (selectedModelRef) payload.modelRef = selectedModelRef;
      const res = await api("POST", "/api/mine/analyze", payload);
      if (!modalOpen) return;
      clear(resultsHost);
      const desc = res?.description || res?.traitsZh || "";
      const matches = Array.isArray(res?.matches) ? res.matches : [];
      const viaLabel = res?.model
        ? res.model
        : (res?.source === "site" ? "官网视觉服务" : (res?.source || ""));
      if (desc) {
        resultsHost.appendChild(el("div", { class: "card col atlas-find-desc-card" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("strong", null, `提取视觉特征${res?.name ? ` · ${res.name}` : ""}`),
              viaLabel ? el("span", { class: "badge", style: { fontSize: "10.5px" } }, viaLabel) : null
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                closeModal();
                openEditStyleDialog({
                  name: res?.name || "参考提取画风",
                  traits: desc,
                  traitsEn: res?.traitsEn || desc,
                }, onRefresh);
              },
            }, "＋ 存为我的画风")
          ),
          el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", lineHeight: "1.6" } }, desc)
        ));
      }
      if (matches.length) {
        resultsHost.appendChild(el("strong", { style: { fontSize: "13px" } }, `画廊最相近画风（${matches.length} 个）：`));
        const matchGrid = el("div", { class: "atlas-find-matches" });
        matches.forEach((m) => {
          const matchAlt = resourceSafeAlt(m, "style");
          const thumbSrc = isPrivateOrMineResource(m)
            ? resourceThumbUrl(m)
            : (resourceThumbUrl(m) || (String(m.image || "").trim() ? packImg(m.image, 360) : ""));
          const isProtected = Boolean(m.promptHidden || m.siteModelOnly || m.source === "community" || m.source === "exclusive");
          const isLocked = isProtected && !m.unlocked && !m.isMine;
          matchGrid.appendChild(el("div", { class: "atlas-find-match-card" },
            thumbSrc
              ? bindRemoteImgRetry(el("img", {
                  src: thumbSrc,
                  alt: matchAlt,
                  style: { cursor: "pointer" },
                  title: "点击查看画风详情",
                  onClick: () => { closeModal(); openStyleDetail(m.number, ctx, onRefresh); },
                }))
              : makeResourceEmptyCover(m, {
                  kind: "style",
                  className: "atlas-find-match-empty",
                  onClick: () => { closeModal(); openStyleDetail(m.number, ctx, onRefresh); },
                }),
            el("div", { class: "col", style: { gap: "4px", flex: "1", minWidth: 0 } },
              el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                el("strong", { style: { fontSize: "13px" } }, `${resourceDisplayCode(m)} · ${matchAlt}`),
                isLocked ? el("span", { class: "badge badge-warn", style: { fontSize: "10px" } }, "🔒 需解锁") : null
              ),
              el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.45" } },
                isProtected ? "社区/专属画风（点详情可查看或解锁）" : (m.traits || m.description || "").slice(0, 76)
              ),
              el("div", { class: "row", style: { gap: "6px", marginTop: "auto", paddingTop: "4px", flexWrap: "wrap" } },
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => { closeModal(); ctx.go("create", { style: m.number }); },
                }, "用于创作"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => { closeModal(); openStyleDetail(m.number, ctx, onRefresh); },
                }, "详情"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => {
                    if (state.compareStyles.size < 4) {
                      state.compareStyles.set(m.number, m);
                      pulseAnchor();
                      onRefresh?.();
                    } else {
                      toast("对比台最多同时对比 4 个画风");
                    }
                  },
                }, "⚖ 对比")
              )
            )
          ));
        });
        resultsHost.appendChild(matchGrid);
      } else {
        resultsHost.appendChild(el("div", { class: "muted", style: { fontSize: "12.5px" } }, "未检索到高度重合的现成画风，可直接点击上方「＋ 存为我的画风」保存专属风格。"));
      }
    } catch (err) {
      if (!modalOpen) return;
      clear(resultsHost);
      if (!err?.authCanceled) {
        resultsHost.appendChild(el("div", { class: "card atlas-find-error" },
          el("span", null, err?.message || "识别失败，请检查所选模型是否支持识图（Vision）或稍后重试"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => runAnalyze() }, "重试")
        ));
      }
    } finally {
      analyzing = false;
      syncPreviewUI();
    }
  }

  api("GET", "/api/models").then((modRes) => {
    if (!modalOpen || !modelPickerHost.isConnected) return;
    const initRef = modRes.defaultVisionModel || modRes.sceneModels?.studioPlan || modRes.defaultTextModel || "";
    selectedModelRef = initRef;
    const picker = createTextModelPicker(modRes, initRef, "vision", (nextRef) => {
      selectedModelRef = nextRef;
    }, {
      ariaLabel: "选择识图模型（官网 / 第三方接口 / 本地 AI Harness）",
      className: "hm-trigger-sm",
    });
    clear(modelPickerHost);
    modelPickerHost.appendChild(picker.el);
  }).catch(() => {});

  const body = el("div", { class: "col", style: { gap: "12px" } },
    fileIn,
    el("div", { class: "atlas-find-toolbar" },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        pickLocalBtn,
        pasteBtn,
        pickLibraryBtn
      ),
      modelPickerHost
    ),
    dropZone,
    previewActions,
    resultsHost
  );

  const onModalPaste = (e) => {
    if (!modalOpen) return;
    const files = extractClipboardImageFiles(e);
    if (!files.length) return;
    e.preventDefault();
    handleFile(files[0]);
  };
  document.addEventListener("paste", onModalPaste);

  showModal("📷 以图找画风", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
  ], {
    className: "modal-wide",
    onClose: () => {
      modalOpen = false;
      document.removeEventListener("paste", onModalPaste);
    },
  });
}

async function openStyleDetail(id, ctx, onRefresh) {
  try {
    const res = await api("GET", `/api/resources/styles/${encodeURIComponent(id)}`);
    const st = res.style;
    const simRes = await api("GET", `/api/resources/styles/${encodeURIComponent(id)}/similar?n=12`).catch(() => ({ items: [] }));
    let showGrid = false;
    const detailAlt = resourceSafeAlt(st, "style");
    const detailSrc = isPrivateOrMineResource(st)
      ? resourceThumbUrl(st)
      : (String(st.image || "").trim() ? packImg(st.image) : resourceThumbUrl(st));
    const imgEl = detailSrc
      ? bindRemoteImgRetry(el("img", {
          src: detailSrc,
          alt: detailAlt,
          style: { width: "100%", maxHeight: "340px", objectFit: "contain", borderRadius: "10px", background: "var(--surface-2)" },
        }))
      : makeResourceEmptyCover(st, {
          kind: "style",
          className: "atlas-detail-empty-cover",
        });

    const simGrid = el("div", { class: "row", style: { marginTop: "8px" } });
    (simRes.items || []).forEach((sim) => {
      simGrid.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { closeModal(); openStyleDetail(sim.number, ctx, onRefresh); },
      }, `${resourceDisplayCode(sim)} ${resourceSafeAlt(sim, "style")}`));
    });

    const isProtected = Boolean(st.promptHidden || st.siteModelOnly || st.source === "community" || st.source === "exclusive");
    const isLocked = isProtected && !st.unlocked && !st.isMine;
    const cost = Math.max(1, Number(st.unlockCost || 1));

    const body = el("div", { class: "col" },
      imgEl,
      !isProtected && st.grid && detailSrc ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { showGrid = !showGrid; imgEl.src = packImg(showGrid ? st.grid : st.image, showGrid ? 960 : 480); },
      }, "切换四宫格参考图 / 单张示例图") : null,
      el("div", { class: "row" },
        el("span", { class: "badge badge-accent" }, st.number),
        el("span", { class: "badge" }, st.group || st.groupZh),
        st.authorName ? el("span", { class: "badge" }, "作者：" + st.authorName) : null,
        isProtected ? el("span", { class: "badge badge-warn" }, isLocked ? `🔒 ${cost} 积分解锁` : "☁ 仅限网站模型生图") : null,
        !isProtected && st.reference ? el("span", { class: "badge" }, "参考：" + st.reference) : null,
        !isProtected && res.decision?.activation ? el("span", { class: "badge" }, "激活：" + res.decision.activation) : null
      ),
      isProtected
        ? el("div", { class: "card", style: { padding: "12px", background: "var(--surface-2)", borderStyle: "dashed" } },
            el("strong", { style: { fontSize: "13px" } }, st.source === "exclusive" ? "🔒 官网限定画风 · 提示词云端黑盒保护" : "🔒 特征描述词已加密隐藏"),
            el("p", { class: "muted", style: { margin: "6px 0 0", fontSize: "12.5px", lineHeight: 1.6 } },
              st.description || (st.source === "exclusive"
                ? "官网限定收费画风受云端黑盒保护，不会在任何位置展示明文特征词；解锁后仅支持在客户端选择「网站生图模型」由云端自动注入出图。"
                : "网友分享的收费画风受提示词保护，不会在任何位置展示明文特征词；解锁后仅支持在客户端选择「网站生图模型」由云端自动注入出图。")
            )
          )
        : el("p", { style: { margin: "4px 0" } }, st.traits),
      !isProtected && st.traitsEn ? el("p", { class: "muted", style: { margin: 0 } }, st.traitsEn) : null,
      !isProtected && (simRes.items || []).length ? el("strong", { style: { marginTop: "8px" } }, "相近画风（12 个）") : null,
      !isProtected && (simRes.items || []).length ? simGrid : null
    );

    const footerBtns = [];
    if (!isProtected) {
      footerBtns.push(el("button", {
        type: "button",
        class: "btn",
        onClick: () => { closeModal(); state.group = MINE; openEditStyleDialog({ name: (st.nameZh || st.generation_name) + " · 变体", traits: st.traits, traitsEn: st.traitsEn || st.traits }, onRefresh); },
      }, "另存为我的画风"));
    }
    if (isLocked) {
      footerBtns.push(el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          unlockSingleAssetWithGuide(st, {
            stacked: true,
            kind: "style",
            actionLabel: "使用该画风",
            onUnlocked: () => {
              st.unlocked = true;
              closeModal();
              if (onRefresh) onRefresh();
              openStyleDetail(st.number, ctx, onRefresh);
            },
          });
        },
      }, `🔓 立即解锁（${cost} 积分）`));
    } else if (!ctx.pickResource) {
      footerBtns.push(el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => { closeModal(); ctx.go("create", { style: st.number }); },
      }, isProtected ? "☁ 用网站模型去生图" : "去生图"));
    }

    showModal(`${st.number} · ${st.nameZh || st.generation_name}`, body, footerBtns);
  } catch (err) {
    toast(err.message);
  }
}

async function drawLayouts(stage, ctx, observerScope = null, prefetched = null) {
  const myGen = observerScope?.gen?.();
  const reload = () => { observerScope?.clear(); clear(stage); drawLayouts(stage, ctx, observerScope); };
  const [res, mineRes, layoutRanking] = await Promise.all([
    prefetched?.layoutsRes ?? api("GET", "/api/resources/layouts"),
    prefetched?.mineRes ?? api("GET", "/api/mine/layouts").catch(() => ({ items: [] })),
    prefetched?.ranking ?? loadResourceRanking("layout").catch(() => null),
  ]);
  if (observerScope && myGen !== undefined && !observerScope.isCurrent(myGen)) return;
  const mine = (mineRes.items || []).map((l) => ({ ...l, category: "mine", _mine: true }));
  const minePubCodes = new Set(mine.map((m) => String(m?.published?.code || "").toUpperCase()).filter(Boolean));
  const othersRaw = (res.items || []).filter((l) => l.source !== "mine" && !minePubCodes.has(String(l.id || "").toUpperCase()));
  const others = layoutRanking?.order?.length ? rankResourceItems(othersRaw, layoutRanking) : othersRaw;
  const items = [...mine, ...others];
  drawCatalog(stage, {
    kind: "layouts", title: "图型", allLabel: "全部图型", items, observerScope,
    groups: [{ key: "mine", label: "我的图型" }],
    groupKey: (l) => l.category, groupLabel: (l) => (l.category === "mine" ? "我的图型" : layoutNames[l.category] || l.category),
    before: mineToolbar([], reload, ""),
    empty: (group) => group === "mine" ? el("div", { class: "card mine-empty" },
      el("strong", null, "还没有自己的图型"),
      el("span", { class: "muted" }, "描述区域划分、标题区、配图区和留白，就能在创作时像官方图型一样使用。"),
      el("div", { class: "row" }, el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: () => openEditLayoutDialog({}, reload) }, "新建图型"))
    ) : "",
    card: (l) => {
      if (l._mine) return mineLayoutCard(l, ctx, reload);
      const layoutTitle = resourceSafeAlt(l, "layout");
      const isProtected = Boolean(l.promptHidden || l.siteModelOnly || l.source === "community" || l.source === "exclusive");
      const isLocked = isProtected && !l.unlocked && !l.isMine;
      const cost = Math.max(1, Number(l.unlockCost || 1));
      return el("div", { class: "style-card" },
        renderAtlasResourceCover(l, {
          kind: "layout",
          className: "style-thumb",
          width: 480,
        }),
        el("div", { class: "style-body" },
          el("div", { class: "row", style: { justifyContent: "space-between", gap: "6px" } },
            el("div", { class: "style-code" }, `${resourceDisplayCode(l)} · ${layoutNames[l.category] || l.category}`),
            isProtected
              ? el("span", { class: "badge " + (isLocked ? "badge-warn" : "badge-ok") }, isLocked ? `🔒 ${cost} 积分` : "✓ 网站模型")
              : null
          ),
          el("div", { class: "style-name" }, layoutTitle),
          isProtected
            ? el("div", { class: "style-traits muted" }, `${l.authorName ? `by ${l.authorName} · ` : ""}🔒 提示词已隐藏 · 仅限网站模型生图`)
            : el("div", { class: "style-traits" }, l.prompt_zh || (l.keywords || []).join(" · "))
        ),
        el("div", { class: "style-actions" },
          isLocked
            ? el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                onClick: (e) => {
                  e.stopPropagation();
                  unlockSingleAssetWithGuide(l, {
                    stacked: true,
                    kind: "layout",
                    actionLabel: "使用该图型",
                    onUnlocked: () => {
                      l.unlocked = true;
                      reload();
                    },
                  });
                },
              }, `🔓 解锁 (${cost}积分)`)
            : ctx.pickResource?.("layout", l) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { layout: l.id }) }, isProtected ? "☁ 网站模型创作" : "用于创作")
        )
      );
    },
  });
}

async function drawColors(stage, ctx, observerScope = null, prefetched = null) {
  const myGen = observerScope?.gen?.();
  const res = await (prefetched?.colorsRes ?? api("GET", "/api/resources/colors"));
  if (observerScope && myGen !== undefined && !observerScope.isCurrent(myGen)) return;
  drawCatalog(stage, {
    kind: "colors", title: "主题色", allLabel: "全部主题色", items: res.items || [], observerScope,
    groupKey: (c) => c.category, groupLabel: (c) => c.category_zh || c.category,
    card: (c) => el("div", { class: "style-card" },
      bindRemoteImgRetry(el("img", { class: "style-thumb", src: packImg(c.image), alt: c.name_zh, loading: "lazy", decoding: "async" })),
      el("div", { class: "style-body" },
        el("div", { class: "style-code" }, `${c.id} · ${c.category_zh}`),
        el("div", { class: "style-name" }, `${c.name_zh} / ${c.name_en}`),
        el("div", { class: "style-traits" }, c.quote_zh)
      ),
      el("div", { class: "style-actions" },
        ctx.pickResource?.("color", c) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { color: c.id }) }, "选用配色")
      )
    ),
  });
}

async function drawTones(stage, ctx, observerScope = null, prefetched = null) {
  const myGen = observerScope?.gen?.();
  const res = await (prefetched?.tonesRes ?? api("GET", "/api/resources/tones"));
  if (observerScope && myGen !== undefined && !observerScope.isCurrent(myGen)) return;
  drawCatalog(stage, {
    kind: "tones", title: "影调", allLabel: "全部影调", items: res.items || [], observerScope,
    groupKey: (t) => t.category, groupLabel: (t) => t.category_zh || t.category,
    card: (t) => el("div", { class: "style-card" },
      bindRemoteImgRetry(el("img", { class: "style-thumb", src: packImg(t.image), alt: t.name_zh, loading: "lazy", decoding: "async" })),
      el("div", { class: "style-body" },
        el("div", { class: "style-code" }, `${t.id} · ${t.category_zh}`),
        el("div", { class: "style-name" }, `${t.name_zh} / ${t.name_en}`),
        el("div", { class: "style-traits" }, t.desc_zh)
      ),
      el("div", { class: "style-actions" },
        ctx.pickResource?.("tone", t) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { tone: t.id }) }, "选用影调")
      )
    ),
  });
}

const ASSET_SIZE_KEY = "handraw:atlas:assetSize";
const ASSET_SIZES = [
  ["sm", "紧凑"],
  ["md", "标准"],
  ["lg", "大图"],
];

function getAssetGridSize() {
  try {
    const v = localStorage.getItem(ASSET_SIZE_KEY);
    if (ASSET_SIZES.some(([k]) => k === v)) return v;
  } catch {}
  return "md";
}

function setAssetGridSize(size) {
  try { localStorage.setItem(ASSET_SIZE_KEY, size); } catch {}
}

async function drawAssets(stage, ctx) {
  const [categoriesList, packRes, mineRes] = await Promise.all([
    fetchAssetCategories(),
    api("GET", "/api/resources/assets").catch(() => ({ items: [] })),
    api("GET", "/api/mine/assets").catch(() => ({ items: [] })),
  ]);
  let categories = categoriesList;
  const mineById = new Map();
  for (const a of (mineRes.items || [])) {
    if (!a?.id) continue;
    mineById.set(a.id, { ...a, source: a.source || "local" });
  }
  const map = new Map();
  for (const a of (packRes.items || [])) {
    if (!a?.id) continue;
    if (mineById.has(a.id)) {
      map.set(a.id, mineById.get(a.id));
    } else {
      map.set(a.id, { ...a, source: a.source || "official" });
    }
  }
  for (const [id, a] of mineById.entries()) {
    if (!map.has(id)) map.set(id, a);
  }
  let items = Array.from(map.values());

  const reload = () => {
    clear(stage);
    drawAssets(stage, ctx);
  };

  let gridSize = getAssetGridSize();
  let showNewCatForm = false;
  let editingCatKey = "";

  const validKeys = new Set(categories.map((c) => c.key));
  for (const it of items) {
    if (it.kind) validKeys.add(it.kind);
  }
  if (state.groups.assets && !validKeys.has(state.groups.assets)) {
    state.groups.assets = "";
  }

  const sidebar = el("aside", { class: "atlas-groups asset-lib-sidebar", "aria-label": "自建图库分类" });
  const mainArea = el("section", { class: "asset-lib-main", "aria-label": "自建图库列表" });
  const toolbarHost = el("div", { class: "asset-lib-toolbar" });
  const grid = el("div", { class: `asset-lib-grid is-size-${gridSize}` });
  const batch = createGalleryBatch(grid, () => renderMain(), removed => {
    const ids = new Set(removed.map(a => a.id));
    items = items.filter(a => !ids.has(a.id));
    renderSidebar();
  });
  mainArea.append(toolbarHost, grid);

  const wrap = el("div", { class: "atlas-wrap asset-lib-wrap" }, sidebar, mainArea);
  stage.appendChild(wrap);

  const countForCat = (key) => {
    if (!key) return items.length;
    return items.filter((a) => (a.kind || "other") === key).length;
  };

  const openQuickCreate = (initialFiles = []) => {
    const defaultKind = state.groups.assets || "character";
    openAssetDialog({
      categories,
      defaultKind,
      initialFiles,
      onCategoriesChanged: (next) => { categories = next; },
      onSaved: reload,
    });
  };

  const renderSidebar = () => {
    clear(sidebar);
    const makeNavItem = (cat, isAll = false) => {
      const key = isAll ? "" : cat.key;
      const label = isAll ? "全部图库" : cat.label;
      const active = state.groups.assets === key;
      const count = countForCat(key);

      if (!isAll && !cat.builtin && editingCatKey === key) {
        const renameIn = el("input", {
          type: "text",
          class: "input asset-cat-inline-input",
          value: cat.label,
          maxlength: "24",
          "aria-label": `重命名分类 ${cat.label}`,
        });
        const saveRename = async () => {
          const nextLabel = renameIn.value.trim();
          if (!nextLabel) return toast("分类名称不能为空");
          try {
            const res = await saveAssetCategory({ key, label: nextLabel });
            if (Array.isArray(res?.items)) categories = res.items;
            editingCatKey = "";
            pulseAnchor();
            renderSidebar();
            renderMain();
          } catch (e) { toast(e?.message || "重命名失败"); }
        };
        renameIn.addEventListener("keydown", (e) => {
          if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); saveRename(); }
          else if (e.key === "Escape") { e.preventDefault(); editingCatKey = ""; renderSidebar(); }
        });
        queueMicrotask(() => { renameIn.focus(); renameIn.select(); });
        return el("div", { class: "asset-cat-edit-row" },
          renameIn,
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: saveRename }, "存"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { editingCatKey = ""; renderSidebar(); } }, "消")
        );
      }

      const mainBtn = el("button", {
        type: "button",
        class: "group-btn asset-cat-btn" + (active ? " active" : ""),
        dataset: { group: key },
        "aria-pressed": String(active),
        onClick: () => {
          state.groups.assets = key;
          renderSidebar();
          renderMain();
        },
      },
        el("span", { class: "asset-cat-name" }, label),
        el("span", { class: "muted asset-cat-count" }, String(count))
      );

      if (isAll || cat.builtin) return mainBtn;

      const actions = el("div", { class: "asset-cat-actions" },
        el("button", {
          type: "button",
          class: "asset-cat-icon-btn",
          title: `重命名分类「${cat.label}」`,
          "aria-label": `重命名分类 ${cat.label}`,
          onClick: (e) => {
            e.stopPropagation();
            editingCatKey = key;
            renderSidebar();
          },
        }, "✎"),
        el("button", {
          type: "button",
          class: "asset-cat-icon-btn is-danger",
          title: `删除分类「${cat.label}」`,
          "aria-label": `删除分类 ${cat.label}`,
          onClick: async (e) => {
            e.stopPropagation();
            if (!await confirmGalleryDelete({ category: cat, count })) return;
            try {
              await deleteAssetCategory(key);
              if (state.groups.assets === key) state.groups.assets = "";
              pulseAnchor(null, "muted");
              reload();
            } catch (err) { toast(err?.message || "删除分类失败"); }
          },
        }, "×")
      );
      return el("div", { class: "asset-cat-row" + (active ? " is-active" : "") }, mainBtn, actions);
    };

    sidebar.appendChild(makeNavItem(null, true));
    const builtins = categories.filter((c) => c.builtin);
    const customs = categories.filter((c) => !c.builtin);
    builtins.forEach((c) => sidebar.appendChild(makeNavItem(c)));

    if (customs.length) {
      sidebar.appendChild(el("div", { class: "asset-cat-divider" }, "自定义分类"));
      customs.forEach((c) => sidebar.appendChild(makeNavItem(c)));
    }

    if (showNewCatForm) {
      const newIn = el("input", {
        type: "text",
        class: "input asset-cat-inline-input",
        placeholder: "新分类名（如：角色IP）",
        maxlength: "24",
        "aria-label": "新建自建图库分类名称",
      });
      const submitNew = async () => {
        const label = newIn.value.trim();
        if (!label) return toast("请输入分类名称");
        try {
          const res = await saveAssetCategory({ label });
          if (Array.isArray(res?.items)) categories = res.items;
          showNewCatForm = false;
          if (res?.category?.key) state.groups.assets = res.category.key;
          pulseAnchor();
          renderSidebar();
          renderMain();
        } catch (err) { toast(err?.message || "创建分类失败"); }
      };
      newIn.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); submitNew(); }
        else if (e.key === "Escape") { e.preventDefault(); showNewCatForm = false; renderSidebar(); }
      });
      queueMicrotask(() => newIn.focus());
      sidebar.appendChild(el("div", { class: "asset-cat-create-box" },
        newIn,
        el("div", { class: "row", style: { gap: "6px", justifyContent: "flex-end" } },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { showNewCatForm = false; renderSidebar(); } }, "取消"),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: submitNew }, "创建")
        )
      ));
    } else {
      sidebar.appendChild(el("button", {
        type: "button",
        class: "asset-cat-add-btn",
        onClick: () => {
          showNewCatForm = true;
          renderSidebar();
        },
      }, "＋ 新建分类"));
    }
  };

  const openDetail = (asset) => {
    const catName = assetCategoryLabel(asset.kind, categories);
    const isLocal = asset.source !== "skill" && asset.source !== "official";
    const sourceLabel = asset.source === "skill" ? "Skill 图库 (~/.handraw-style)" : (asset.source === "official" ? "内置图库" : "本地自建");
    const body = el("div", { class: "asset-lightbox" },
      el("div", { class: "asset-lightbox-stage" },
        bindLocalImgFallback(el("img", { src: asset.image ? localImg(asset.image) : "/img/logo.svg", alt: asset.name }))
      ),
      el("div", { class: "asset-lightbox-meta" },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent" }, catName),
          el("span", { class: "badge mono" }, asset.id),
          el("span", { class: "badge" }, sourceLabel)
        ),
        el("p", { class: "muted", style: { margin: "4px 0 0", fontSize: "12.5px" } }, "作为纯参考图（垫图）带入生图或会话，保持角色、道具与场景跨图特征一致。")
      )
    );
    const footer = [
      isLocal
        ? el("button", {
            type: "button",
            class: "btn",
            onClick: () => {
              closeModal();
              openAssetDialog({
                initial: asset,
                categories,
                onCategoriesChanged: (next) => { categories = next; },
                onSaved: reload,
              });
            },
          }, "编辑")
        : null,
      isLocal
        ? el("button", {
            type: "button",
            class: "btn",
            style: { color: "var(--err, #b83227)" },
            onClick: async () => {
              if (!await confirmGalleryDelete({ asset })) return;
              try {
                await api("DELETE", `/api/mine/assets/${encodeURIComponent(asset.id)}`);
                closeModal();
                pulseAnchor(null, "muted");
                reload();
              } catch (e) { toast(e?.message || "删除失败"); }
            },
          }, "删除")
        : null,
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          closeModal();
          ctx.go("create", { refs: [asset.image] });
        },
      }, "去生图"),
    ].filter(Boolean);
    showModal(asset.name || asset.id, body, footer, { className: "modal-asset-detail" });
  };

  const renderMain = () => {
    const query = state.q.trim().toLowerCase();
    const activeCat = state.groups.assets;
    const activeTitle = activeCat ? assetCategoryLabel(activeCat, categories) : "全部自建图库";
    const visible = items.filter((a) => {
      const k = a.kind || "other";
      if (activeCat && k !== activeCat) return false;
      if (!query) return true;
      const hay = `${a.id || ""} ${a.name || ""} ${a.nameEn || ""} ${assetCategoryLabel(k, categories)} ${(a.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(query);
    });

    clear(toolbarHost);
    const sizeSwitch = el("div", { class: "asset-size-switch", role: "group", "aria-label": "图库卡片尺寸" },
      ...ASSET_SIZES.map(([sz, lbl]) => el("button", {
        type: "button",
        class: "asset-size-btn" + (gridSize === sz ? " is-active" : ""),
        "aria-pressed": String(gridSize === sz),
        onClick: () => {
          gridSize = sz;
          setAssetGridSize(sz);
          grid.className = `asset-lib-grid is-size-${gridSize}`;
          sizeSwitch.querySelectorAll(".asset-size-btn").forEach((b, idx) => {
            const on = ASSET_SIZES[idx][0] === sz;
            b.classList.toggle("is-active", on);
            b.setAttribute("aria-pressed", String(on));
          });
        },
      }, lbl))
    );

    toolbarHost.append(
      el("div", { class: "asset-lib-heading" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "baseline", flexWrap: "wrap" } },
          el("h2", { class: "asset-lib-title" }, activeTitle),
          el("span", { class: "badge" }, `${visible.length} 张`)
        ),
        el("span", { class: "muted asset-lib-hint" }, "支持拖拽图片至此或按 Ctrl/⌘ + V 快速入库，自动同步读取 ~/.handraw-style 图库")
      ),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
        sizeSwitch,
        el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => openQuickCreate(),
        }, "＋ 上传 / 粘贴图片")
      )
    );

    clear(grid);
    grid.className = `asset-lib-grid is-size-${gridSize}`;

    if (batch.render(toolbarHost, visible)) return;
    if (!visible.length) {
      grid.appendChild(el("div", { class: "asset-lib-empty" },
        el("div", { class: "asset-lib-empty-ico", "aria-hidden": "true" }, "🖼️"),
        el("strong", null, query ? "没有找到匹配的参考图" : `「${activeTitle}」还没有参考图`),
        el("p", { class: "muted" }, query
          ? "可以换个关键词搜索，或切换左侧其他分类查看。"
          : "把常用角色、道具、场景或品牌元素存进自建图库，在「生图」和「会话」中点击 + 即可随时垫图复用。"),
        !query
          ? el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
              el("button", {
                type: "button",
                class: "btn btn-primary btn-sm",
                onClick: () => openQuickCreate(),
              }, "＋ 选择本地图片上传"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  try {
                    const res = await readClipboardImagesViaApi();
                    if (res.supported && res.files.length) {
                      openQuickCreate(res.files);
                      return;
                    }
                  } catch {}
                  toast("请直接按 Ctrl/⌘ + V 粘贴剪贴板图片");
                },
              }, "📋 粘贴剪贴板图片")
            )
          : null
      ));
      return;
    }

    visible.forEach((a) => {
      const catLabel = assetCategoryLabel(a.kind, categories);
      const isLocal = a.source !== "skill" && a.source !== "official";
      const srcBadge = a.source === "skill"
        ? el("span", { class: "asset-card-src-badge" }, "Skill")
        : (a.source === "official" ? el("span", { class: "asset-card-src-badge" }, "内置") : null);

      const media = el("button", {
        type: "button",
        class: "asset-card-media",
        "aria-label": `预览参考图 ${a.name || a.id}`,
        onClick: () => openDetail(a),
      },
        bindLocalImgFallback(el("img", {
          src: a.image ? localImg(a.image) : "/img/logo.svg",
          alt: a.name || a.id || "参考图",
          loading: "lazy",
        })),
        el("span", { class: "asset-card-cat-badge" }, catLabel),
        srcBadge
      );

      const actions = el("div", { class: "asset-card-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => ctx.go("create", { refs: [a.image] }),
        }, "去生图"),
        isLocal
          ? el("button", {
              type: "button",
              class: "btn btn-sm asset-card-icon-act",
              title: `编辑 ${a.name}`,
              "aria-label": `编辑 ${a.name}`,
              onClick: () => openAssetDialog({
                initial: a,
                categories,
                onCategoriesChanged: (next) => { categories = next; },
                onSaved: reload,
              }),
            }, "编辑")
          : null,
        isLocal
          ? el("button", {
              type: "button",
              class: "btn btn-sm asset-card-icon-act is-danger",
              title: `删除 ${a.name}`,
              "aria-label": `删除 ${a.name}`,
              onClick: async () => {
                if (!await confirmGalleryDelete({ asset: a })) return;
                try {
                  await api("DELETE", `/api/mine/assets/${encodeURIComponent(a.id)}`);
                  pulseAnchor(null, "muted");
                  reload();
                } catch (e) { toast(e?.message || "删除失败"); }
              },
            }, "删除")
          : null
      );

      grid.appendChild(el("article", { class: "asset-card", dataset: { assetId: a.id || "" } },
        media,
        el("div", { class: "asset-card-body" },
          el("div", { class: "asset-card-name", title: a.name }, a.name || "未命名参考图"),
          el("div", { class: "asset-card-code mono" }, a.id)
        ),
        actions
      ));
    });
  };

  // Page-level drag-and-drop and Ctrl/⌘ + V paste directly into Self-Built Asset Library.
  mainArea.addEventListener("dragover", (e) => {
    if (e.dataTransfer?.types?.includes("Files")) {
      e.preventDefault();
      mainArea.classList.add("is-dragover");
    }
  });
  mainArea.addEventListener("dragleave", (e) => {
    if (!mainArea.contains(e.relatedTarget)) mainArea.classList.remove("is-dragover");
  });
  mainArea.addEventListener("drop", (e) => {
    mainArea.classList.remove("is-dragover");
    const files = Array.from(e.dataTransfer?.files || []).filter((f) => f.type.startsWith("image/"));
    if (files.length) {
      e.preventDefault();
      openQuickCreate(files);
    }
  });
  bindPageImagePaste(mainArea, (files) => {
    openQuickCreate(files);
  });

  renderSidebar();
  renderMain();
}

function openAssetDialog({ initial = null, categories = [], defaultKind = "character", initialFiles = [], onCategoriesChanged, onSaved } = {}) {
  const isEdit = Boolean(initial?.id);
  let cats = categories.length ? [...categories] : [
    { key: "character", label: "角色", builtin: true },
    { key: "prop", label: "道具", builtin: true },
    { key: "scene", label: "场景", builtin: true },
    { key: "other", label: "其他", builtin: true },
  ];
  let chosenKind = initial?.kind || defaultKind || "character";
  if (!cats.some((c) => c.key === chosenKind)) chosenKind = "other";

  let queuedFiles = []; // [{ file, previewUrl, name }]
  let showInlineNewCat = false;
  let isSaving = false;

  const nameIn = el("input", {
    class: "input",
    value: initial?.name || "",
    placeholder: isEdit ? "资产名称" : "名称（选填，多图时作为统一前缀，留空默认用文件名）",
  });
  const fileIn = el("input", { type: "file", accept: "image/*", multiple: !isEdit, class: "hidden" });

  const previewHost = el("div", { class: "asset-modal-previews" });
  const catHost = el("div", { class: "col", style: { gap: "6px" } });

  const addFiles = (files) => {
    const imgs = Array.from(files || []).filter((f) => {
      const t = String(f?.type || "").toLowerCase();
      return t.startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp|avif)$/i.test(f?.name || "");
    });
    if (!imgs.length) return;
    if (isEdit) {
      queuedFiles.forEach((q) => URL.revokeObjectURL(q.previewUrl));
      queuedFiles = [{ file: imgs[0], previewUrl: URL.createObjectURL(imgs[0]), name: imgs[0].name }];
    } else {
      imgs.forEach((f) => {
        queuedFiles.push({ file: f, previewUrl: URL.createObjectURL(f), name: f.name });
      });
    }
    renderPreviews();
  };

  fileIn.addEventListener("change", () => {
    addFiles(fileIn.files);
    fileIn.value = "";
  });

  const renderPreviews = () => {
    clear(previewHost);
    if (queuedFiles.length) {
      const strip = el("div", { class: "asset-modal-preview-grid" });
      queuedFiles.forEach((q, idx) => {
        strip.appendChild(el("div", { class: "asset-modal-preview-item" },
          el("img", { src: q.previewUrl, alt: q.name || `预览 ${idx + 1}` }),
          el("button", {
            type: "button",
            class: "asset-modal-preview-del",
            "aria-label": `移除待上传图片 ${idx + 1}`,
            onClick: () => {
              URL.revokeObjectURL(q.previewUrl);
              queuedFiles.splice(idx, 1);
              renderPreviews();
            },
          }, "×")
        ));
      });
      previewHost.appendChild(strip);
      previewHost.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } },
        isEdit ? "已选择新图片，保存后将替换原参考图" : `已待上传 ${queuedFiles.length} 张图片，可继续添加或按 Ctrl/⌘ + V 粘贴`));
    } else if (isEdit && initial?.image) {
      previewHost.appendChild(el("div", { class: "asset-modal-preview-grid" },
        el("div", { class: "asset-modal-preview-item" },
          bindLocalImgFallback(el("img", { src: localImg(initial.image), alt: initial.name || "当前参考图" }))
        )
      ));
      previewHost.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "保留当前参考图，也可点击上方按钮或粘贴新图替换"));
    }
  };

  const renderCats = () => {
    clear(catHost);
    const groupName = `atlas-asset-cat-${Date.now()}`;
    const pillsRow = el("div", { class: "ref-picker-cat-pills" });
    cats.forEach((c) => {
      const radio = el("input", {
        type: "radio",
        name: groupName,
        value: c.key,
        checked: chosenKind === c.key,
        class: "sr-only",
      });
      const pill = el("label", {
        class: "btn btn-sm ref-picker-cat-pill" + (chosenKind === c.key ? " btn-primary is-active" : ""),
      }, radio, el("span", null, c.label));
      radio.addEventListener("change", () => {
        if (!radio.checked) return;
        chosenKind = c.key;
        renderCats();
      });
      pillsRow.appendChild(pill);
    });
    pillsRow.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm ref-picker-add-cat-btn",
      onClick: () => {
        showInlineNewCat = !showInlineNewCat;
        renderCats();
      },
    }, "＋ 新建分类"));

    catHost.appendChild(el("fieldset", { class: "ref-picker-cat-fieldset" },
      el("legend", null, "归入分类"),
      pillsRow
    ));

    if (showInlineNewCat) {
      const catIn = el("input", {
        type: "text",
        class: "input",
        placeholder: "新分类名（如：角色IP、电商主图）",
        maxlength: "24",
        style: { width: "220px", padding: "5px 10px", fontSize: "12.5px" },
      });
      const doCreate = async () => {
        const label = catIn.value.trim();
        if (!label) return toast("请输入分类名称");
        try {
          const res = await saveAssetCategory({ label });
          if (Array.isArray(res?.items)) {
            cats = res.items;
            onCategoriesChanged?.(cats);
          }
          if (res?.category?.key) chosenKind = res.category.key;
          showInlineNewCat = false;
          pulseAnchor();
          renderCats();
        } catch (e) { toast(e?.message || "创建分类失败"); }
      };
      catIn.addEventListener("keydown", (e) => {
        if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); doCreate(); }
        else if (e.key === "Escape") { e.preventDefault(); showInlineNewCat = false; renderCats(); }
      });
      queueMicrotask(() => catIn.focus());
      catHost.appendChild(el("div", { class: "ref-picker-new-cat-bar" },
        el("span", { class: "ref-picker-field-label" }, "新建分类："),
        catIn,
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: doCreate }, "创建"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { showInlineNewCat = false; renderCats(); } }, "取消")
      ));
    }
  };

  const dropzone = el("div", { class: "ref-picker-dropzone asset-modal-dropzone" },
    el("div", { class: "ref-picker-dropzone-title" }, isEdit ? "点击更换图片、拖拽或 Ctrl/⌘ + V 粘贴替换" : "选择本地图片（可多选）、拖拽至此，或按 Ctrl/⌘ + V 粘贴"),
    el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } },
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => fileIn.click() }, isEdit ? "更换图片" : "＋ 选择本地图片"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          try {
            const res = await readClipboardImagesViaApi();
            if (res.supported && res.files.length) {
              addFiles(res.files);
              return;
            }
          } catch {}
          toast("请直接按 Ctrl/⌘ + V 粘贴剪贴板图片");
        },
      }, "📋 读取剪贴板图片")
    ),
    previewHost
  );
  dropzone.addEventListener("dragover", (e) => {
    if (e.dataTransfer?.types?.includes("Files")) {
      e.preventDefault();
      dropzone.classList.add("is-dragover");
    }
  });
  dropzone.addEventListener("dragleave", () => dropzone.classList.remove("is-dragover"));
  dropzone.addEventListener("drop", (e) => {
    dropzone.classList.remove("is-dragover");
    if (e.dataTransfer?.files?.length) {
      e.preventDefault();
      addFiles(e.dataTransfer.files);
    }
  });

  const saveBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      if (isSaving) return;
      if (isEdit) {
        const finalName = nameIn.value.trim();
        if (!finalName) return toast("名称不能为空");
        isSaving = true;
        saveBtn.disabled = true;
        saveBtn.textContent = "保存中…";
        try {
          const payload = { id: initial.id, kind: chosenKind, name: finalName };
          if (queuedFiles.length) {
            payload.dataUrl = await fileToDataUrl(queuedFiles[0].file);
          }
          await api("POST", "/api/mine/assets", payload);
          closeModal();
          inkFeedback("已更新资产", { tone: "seal" });
          onSaved?.();
        } catch (e) {
          isSaving = false;
          saveBtn.disabled = false;
          saveBtn.textContent = "保存修改";
          toast(e?.message || "保存失败");
        }
        return;
      }

      if (!queuedFiles.length) {
        return toast("请先选择、拖入或粘贴至少一张参考图片");
      }
      isSaving = true;
      saveBtn.disabled = true;
      saveBtn.textContent = `正在保存 (${queuedFiles.length})…`;
      try {
        const customPrefix = nameIn.value.trim();
        for (let i = 0; i < queuedFiles.length; i++) {
          const f = queuedFiles[i].file;
          const dataUrl = await fileToDataUrl(f);
          const name = fileDisplayName(f, customPrefix, i, queuedFiles.length);
          await api("POST", "/api/mine/assets", { kind: chosenKind, name, dataUrl });
        }
        closeModal();
        inkFeedback(queuedFiles.length > 1 ? `已添加 ${queuedFiles.length} 张` : "已添加到图库", { tone: "seal" });
        onSaved?.();
      } catch (e) {
        isSaving = false;
        saveBtn.disabled = false;
        saveBtn.textContent = "保存到自建图库";
        toast(e?.message || "保存失败");
      }
    },
  }, isEdit ? "保存修改" : "保存到自建图库");

  const body = el("div", { class: "col", style: { gap: "12px" } },
    fileIn,
    catHost,
    el("div", { class: "field" }, el("label", null, "名称"), nameIn),
    dropzone
  );

  const onModalPaste = (e) => {
    if (e.defaultPrevented || !body.closest("dialog[open]")?.contains(e.target)) return;
    const files = extractClipboardImageFiles(e);
    if (!files.length) return;
    e.preventDefault();
    addFiles(files);
  };

  showModal(isEdit ? `编辑参考图 · ${initial.id}` : "添加参考图到自建图库", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    saveBtn,
  ], {
    className: "modal-provider",
    onClose: () => {
      document.removeEventListener("paste", onModalPaste);
      queuedFiles.forEach((q) => URL.revokeObjectURL(q.previewUrl));
      queuedFiles = [];
    },
  });
  document.addEventListener("paste", onModalPaste);

  if (initialFiles?.length) addFiles(initialFiles);
  renderCats();
  renderPreviews();
}

const MINE = "__mine";

// Toolbar shown above the style/layout grid (private backup sync runs silently in background #220).
function mineToolbar(actions, _reload, hint) {
  return el("div", { class: "mine-toolbar" },
    el("div", { class: "row" }, ...actions),
    hint ? el("span", { class: "muted" }, hint) : null
  );
}

async function deleteMine(kindPath, item, name, reload) {
  const published = item.published && item.published.code;
  const msg = published
    ? `删除「${name}」？只会删除本机和你账号里的私有副本，已发布到社区的版本需要在网站上下架。`
    : `删除「${name}」？删除后会同步删除你网站账号里的私有副本。`;
  const ok = await confirmModal({
    title: "确认删除",
    message: msg,
    tone: "danger",
    confirmText: "确认删除",
  });
  if (!ok) return;
  try {
    await api("DELETE", `/api/mine/${kindPath}/${encodeURIComponent(item.docId)}`);
    pulseAnchor(null, "muted");
    reload();
  } catch (e) { toast(e.message); }
}

function makeMineCoverPlaceholder(kind, label = "待补封面", onClick = null, className = "style-thumb style-thumb-empty") {
  return makeResourceEmptyCover(null, {
    kind,
    label,
    className,
    onClick,
  });
}

function renderAtlasResourceCover(item, { kind = "style", className = "style-thumb", width = 480, onClick = null } = {}) {
  const safeAlt = resourceSafeAlt(item, kind);
  const isPrivate = isPrivateOrMineResource(item);
  const rawImg = String(item?.image || "").trim();
  const primary = isPrivate
    ? resourceThumbUrl(item)
    : (rawImg && rawImg !== "/img/logo.svg" ? packImg(rawImg, width) : resourceThumbUrl(item));
  if (!primary) {
    return makeMineCoverPlaceholder(kind, "待补封面", onClick, `${className} style-thumb-empty`);
  }
  if (isPrivate) {
    return mineCoverThumb(item, {
      kind,
      alt: safeAlt,
      className,
      emptyLabel: "待补封面",
      brokenLabel: "待补封面",
      onClick,
    });
  }
  return bindRemoteImgRetry(el("img", {
    class: className,
    src: primary,
    alt: safeAlt,
    loading: "lazy",
    decoding: "async",
    ...(onClick ? { onClick } : {}),
  }));
}

function mineCoverThumb(item, { kind = "style", alt = "", className = "style-thumb", emptyLabel = "待补封面", brokenLabel = "待补封面", onClick = null }) {
  const safeAlt = alt || resourceSafeAlt(item, kind);
  const primary = resourceThumbUrl(item);
  if (!primary) {
    return makeMineCoverPlaceholder(kind, emptyLabel, onClick, `${className} style-thumb-empty`);
  }
  const remoteFallback = item?.remoteImageUrl ? galleryImg(item.remoteImageUrl, 480) : "";
  const img = el("img", {
    class: className,
    src: primary,
    alt: safeAlt,
    loading: "lazy",
    decoding: "async",
    ...(onClick ? { onClick } : {}),
  });
  img.dataset.localFallback = "1";
  let triedRemote = false;
  img.addEventListener("error", () => {
    if (!img.isConnected) return;
    if (!triedRemote && remoteFallback && remoteFallback !== img.getAttribute("src")) {
      triedRemote = true;
      img.src = remoteFallback;
      return;
    }
    img.replaceWith(makeMineCoverPlaceholder(kind, brokenLabel, onClick, `${className} style-thumb-empty`));
  });
  return img;
}

function mineStyleCard(s, ctx, reload) {
  const name = resourceSafeAlt(s, "style");
  const code = resourceDisplayCode(s);
  const edit = () => openEditStyleDialog(s, reload);
  return el("div", { class: "style-card style-card-mine" },
    mineCoverThumb(s, {
      kind: "style",
      alt: name,
      emptyLabel: "待补封面",
      brokenLabel: "待补封面",
      onClick: edit,
    }),
    el("div", { class: "style-body", onClick: edit },
      el("div", { class: "row", style: { justifyContent: "space-between" } },
        el("span", { class: "style-code", title: s.published?.code ? `社区编号 ${s.published.code}（本地 ${code}）` : code }, code),
        el("span", { class: "row", style: { gap: "4px" } }, el("span", { class: "badge badge-accent" }, "我的"), publishBadge(s))
      ),
      el("div", { class: "style-name" }, name),
      el("div", { class: "style-traits" }, s.traits)
    ),
    el("div", { class: "style-actions" },
      ctx.pickResource?.("style", s) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { style: s.number }) }, "用于创作"),
      el("button", { type: "button", class: "btn btn-sm", onClick: edit }, "编辑"),
      publishButton("styles", s, name, reload),
      el("button", { type: "button", class: "btn btn-sm btn-ghost-danger", title: "删除", "aria-label": `删除${name}`, onClick: () => deleteMine("styles", s, name, reload) }, "删除")
    )
  );
}

function mineLayoutCard(l, ctx, reload) {
  const name = resourceSafeAlt(l, "layout");
  const code = resourceDisplayCode(l);
  const edit = () => openEditLayoutDialog(l, reload);
  return el("div", { class: "style-card style-card-mine" },
    mineCoverThumb(l, {
      kind: "layout",
      alt: name,
      emptyLabel: "待补封面",
      brokenLabel: "待补封面",
      onClick: edit,
    }),
    el("div", { class: "style-body", onClick: edit },
      el("div", { class: "row", style: { justifyContent: "space-between" } },
        el("span", { class: "style-code", title: l.published?.code ? `社区编号 ${l.published.code}（本地 ${code}）` : code }, code),
        el("span", { class: "row", style: { gap: "4px" } }, el("span", { class: "badge badge-accent" }, "我的"), publishBadge(l))
      ),
      el("div", { class: "style-name" }, name),
      el("div", { class: "style-traits" }, l.prompt_zh)
    ),
    el("div", { class: "style-actions" },
      ctx.pickResource?.("layout", l) ?? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => ctx.go("create", { layout: l.id }) }, "用于创作"),
      el("button", { type: "button", class: "btn btn-sm", onClick: edit }, "编辑"),
      publishButton("layouts", l, name, reload),
      el("button", { type: "button", class: "btn btn-sm btn-ghost-danger", title: "删除", "aria-label": `删除${name}`, onClick: () => deleteMine("layouts", l, name, reload) }, "删除")
    )
  );
}

function publishBadge(item) {
  const p = item.published;
  if (p && p.status === "approved") return el("span", { class: "badge badge-ok" }, "已公开");
  if (p && p.status === "pending") return el("span", { class: "badge badge-warn" }, "评审中");
  if (p && p.status === "changes_requested") return el("span", { class: "badge badge-warn" }, "需修改");
  const sync = item.dirty ? "待同步" : (item.remoteId ? "已云同步" : "仅本地");
  return el("span", { class: "badge", title: `未公开到社区 · ${sync}` }, "🔒 私密");
}

function buildCommunityForumUrl(siteBase, code) {
  const cleanCode = String(code || "").trim();
  if (!cleanCode) return "";
  const rawBase = String(siteBase || "https://handraw-style.com").trim() || "https://handraw-style.com";
  try {
    const u = new URL(rawBase.includes("://") ? rawBase : `https://${rawBase}`);
    const host = (u.hostname || "").toLowerCase();
    const portPart = u.port ? `:${u.port}` : "";
    let forumHost = "forum.handraw-style.com";
    for (const domain of ["handraw-style.com", "localhost"]) {
      if ((host === domain && domain !== "localhost") || host.endsWith(`.${domain}`)) {
        forumHost = `forum.${domain}`;
        break;
      }
    }
    return `${u.protocol}//${forumHost}${portPart}/t/${encodeURIComponent(cleanCode)}`;
  } catch {
    return `https://forum.handraw-style.com/t/${encodeURIComponent(cleanCode)}`;
  }
}

async function resolveCommunityForumUrl(code) {
  const { siteBase } = await api("GET", "/api/account?cached=1").catch(() => ({}));
  return buildCommunityForumUrl(siteBase, code);
}

function publishButton(kindPath, item, name, reload) {
  const p = item.published;
  if (p && p.code) {
    const previewUrl = buildCommunityForumUrl("", p.code);
    return el("span", { class: "row", style: { gap: "4px", display: "inline-flex" } },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: `打开论坛详情页 (${previewUrl})`,
        onClick: async () => {
          const url = await resolveCommunityForumUrl(p.code);
          if (url) openURL(url);
        },
      }, "↗ 社区链接"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: `复制论坛详情页链接 (${previewUrl})`,
        "aria-label": "复制社区链接",
        onClick: async () => {
          const url = await resolveCommunityForumUrl(p.code);
          if (await copyText(url)) inkFeedback("已复制链接", { icon: "copy" });
          else toast(url);
        },
      }, "📋")
    );
  }
  return el("button", { type: "button", class: "btn btn-sm", onClick: () => openPublishResourceDialog(kindPath, item, name, reload) }, "发布到社区");
}

// openPublishResourceDialog: 1-click paid-only share aligned with Web (#162).
// Minimum 1 point, presets + custom 1..500, prompt permanently hidden on server.
async function openPublishResourceDialog(kindPath, item, name, reload) {
  const label = kindPath === "styles" ? "画风" : "图型";
  const presets = [1, 5, 10, 20, 50, 100];
  let selectedPrice = categoryDefaultPrice(getAutoShareSnapshot().config, kindPath === "styles" ? "style" : "layout");
  const hasExistingCover = Boolean(item.image || item.remoteImageUrl || (Array.isArray(item.images) && item.images.length > 0));
  let chosenCoverPath = "";

  const priceInput = el("input", {
    type: "number",
    class: "input",
    min: "1",
    max: "500",
    step: "1",
    value: String(selectedPrice),
    style: { width: "110px", textAlign: "center", fontWeight: "700" },
  });
  const presetWrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  const priceHint = el("span", { class: "muted", style: { fontSize: "12px" } }, "");
  const syncPrice = () => {
    presetWrap.querySelectorAll("button").forEach((b) => {
      const on = Number(b.dataset.price) === selectedPrice;
      b.className = "btn btn-sm" + (on ? " btn-primary" : "");
    });
    priceHint.textContent = `定价 ${selectedPrice} 积分：特征提示词永久加密隐藏，发布后即时上架社区，他人解锁后仅能通过网站模型调用，你将自动获得积分分成。`;
  };
  presets.forEach((p) => {
    presetWrap.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm",
      dataset: { price: String(p) },
      onClick: () => {
        selectedPrice = p;
        priceInput.value = String(p);
        syncPrice();
      },
    }, `${p} 积分`));
  });
  priceInput.addEventListener("input", () => {
    const val = Number(String(priceInput.value || "").trim());
    if (Number.isInteger(val) && val >= 1 && val <= 500) {
      selectedPrice = val;
      syncPrice();
    }
  });
  syncPrice();

  const descIn = el("input", {
    type: "text",
    class: "input",
    maxlength: 200,
    placeholder: `选填公开简介（请勿填写提示词；留空将自动生成安全简介）`,
  });

  // Only ask user to pick a cover from works if the resource has no cover yet.
  let coverPickerSection = null;
  if (!hasExistingCover) {
    const res = await api("GET", "/api/works?limit=30").catch(() => ({ items: [] }));
    const grid = el("div", { class: "publish-pick" });
    const pool = [];
    for (const r of res.items || []) {
      for (const im of r.images || []) {
        if (im.status === "done" && im.path) pool.push(im);
      }
    }
    if (!pool.length) {
      grid.appendChild(el("div", { class: "muted" }, `当前${label}尚无封面图，请先在编辑弹窗上传一张封面图后再发布。`));
    } else {
      pool.slice(0, 24).forEach((im) => {
        const node = el("button", {
          type: "button",
          class: "pick",
          dataset: { path: im.path },
          onClick: () => {
            chosenCoverPath = im.path;
            grid.querySelectorAll(".pick").forEach((n) => n.classList.toggle("on", n.dataset.path === chosenCoverPath));
          },
        }, bindLocalImgFallback(el("img", { src: localImg(im.thumb || im.path), alt: "", loading: "lazy" }), { compact: true }));
        grid.appendChild(node);
      });
    }
    coverPickerSection = el("div", { class: "field" }, el("label", null, "补选 1 张封面图（当前尚无封面）"), grid);
  }

  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("strong", null, `分享「${name}」到社区赚积分`),
    el("span", { class: "muted", style: { fontSize: "12.5px" } }, "🔒 画风与图型最低 1 积分，核心提示词永久加密隐藏，仅允许通过网站生图模型调用。"),
    el("div", { class: "field" },
      el("label", null, "设定解锁积分（预设或自定义 1–500 整数）"),
      presetWrap,
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", marginTop: "4px" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "自定义积分："),
        priceInput,
        el("span", { class: "muted", style: { fontSize: "12px" } }, "积分（1–500）")
      ),
      priceHint
    ),
    el("div", { class: "field" }, el("label", null, "公开展示简介（选填）"), descIn),
    coverPickerSection
  );
  const submit = el("button", { type: "button", class: "btn btn-primary", onClick: async () => {
    const rawVal = Number(String(priceInput.value || "").trim());
    if (!Number.isInteger(rawVal) || rawVal < 1 || rawVal > 500) {
      return toast("画风与图型不允许免费分享，请输入 1–500 之间的整数积分");
    }
    const desc = descIn.value.trim();
    if (desc && (desc.length < 8 || desc.length > 300)) {
      return toast("若填写公开简介，需要 8 到 300 字（也可留空自动生成）");
    }
    if (!hasExistingCover && !chosenCoverPath) {
      return toast("当前资源尚无封面图，请先补选 1 张封面图");
    }
    submit.disabled = true;
    try {
      const reqBody = { price: rawVal };
      if (desc) reqBody.description = desc;
      if (!hasExistingCover && chosenCoverPath) {
        submit.textContent = "正在压缩封面…";
        const cover = await toWebp(localImg(chosenCoverPath), { maxEdge: 1024, square: true });
        if (!cover) throw new Error("封面压缩失败，请重试");
        reqBody.cover = cover;
      }
      submit.textContent = "正在发布…";
      const r = await api("POST", `/api/mine/${kindPath}/${encodeURIComponent(item.docId)}/publish`, reqBody);
      closeModal();
      const pub = r.published || {};
      const url = buildCommunityForumUrl(r.siteBase, pub.code || "") || ((r.siteBase || "").replace(/\/+$/, "") + (pub.url || ""));
      toast(`已发布上线（${rawVal} 积分，编号 ${pub.code || ""}），论坛详情页链接已复制`);
      if (url) await copyText(url);
      reload();
    } catch (e) {
      toast(e.message || "发布失败");
      submit.disabled = false;
      submit.textContent = "一键发布上线";
    }
  } }, "一键发布上线");
  showModal(`分享${label}赚积分`, body, [el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"), submit]);
}

export function openEditStyleDialog(initial = {}, onSaved) {
  return openStyleEditorModal(initial, onSaved);
}

export function openEditLayoutDialog(initial = {}, onSaved) {
  return openLayoutEditorModal(initial, onSaved);
}

function gallerySourceBadge(source, localOnly = false) {
  if (localOnly || source === "third-party") return el("span", { class: "badge", title: "第三方开源图库，仅保存在本机，不会同步或上传至网站" }, "🔒 仅本机");
  if (!source || source === "official") return null;
  if (source.startsWith("plugin:")) return el("span", { class: "badge badge-accent" }, "插件");
  if (source === "user" || source === "personal") return el("span", { class: "badge" }, "本地");
  return el("span", { class: "badge" }, source);
}

function formatCacheSize(bytes) {
  const n = Number(bytes || 0);
  if (!n) return "0 KB";
  if (n < 1024 * 1024) return `${Math.max(1, Math.round(n / 1024))} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

export async function installedGalleries() {
  const res = await api("GET", "/api/galleries");
  return (res.galleries || []).filter(g => g?.id && !BUILTIN_GALLERY_IDS.has(g.id));
}

function galleryStamp(name) {
  const [ink, paper, line] = /发饰|首饰/.test(name)
    ? ["#946083", "#f5e6ed", "M7 33L29 11M10 35L32 13M23 12C14 9 21 2 25 8C27 1 35 5 31 10C40 10 36 19 30 15M33 15L34 26M31 26L34 31L36 26Z"]
    : /姿态|动作/.test(name)
    ? ["#b64c2c", "#fae8da", "M19 9a3 3 0 1 0 6 0a3 3 0 1 0-6 0M6 16L19 14L27 18L35 11M20 14L17 23L8 34M17 23L26 25L30 35M14 10L9 8"]
    : /服|衣装|穿搭/.test(name)
    ? ["#42776d", "#e1f1eb", "M14 6L5 12L3 22L11 24L13 17L10 34Q21 37 31 33L27 17L30 24L37 21L34 11L26 6Q20 10 14 6ZM14 6L22 14M26 6L16 21M13 20L28 20M19 21L21 33"]
    : /人像|脸/.test(name)
    ? ["#865f3d", "#f7ead2", "M6 35Q9 29 16 28L16 25Q11 21 12 12Q15 3 23 6Q32 9 28 19Q27 22 24 25L24 28Q33 30 35 35M12 16Q19 16 22 10Q24 15 28 16M17 18H18M23 18H24M19 22Q21 23 22 22"]
    : ["#536e8b", "#e6edf6", "M5 9L34 7L35 31L6 33ZM6 27L15 18L21 23L26 16L35 25M20 14a2 2 0 1 1-4 0a2 2 0 1 1 4 0"];
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 40 40");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", line);
  svg.append(path);
  return el("span", { class: "ak-gallery-stamp", "aria-hidden": "true", style: { color: ink, background: paper } }, svg);
}

export async function renderGalleryMarket(container, onChanged, onOpenPack) {
  let packs = [];
  let sources = [];
  let categories = [];
  let mirror = "atomgit";
  let activeCat = ""; // "" | "__installed__" | categoryId
  let panelMode = ""; // "" | "add-source" | "manual-install"
  let busyId = "";

  const host = el("div", { class: "col", style: { gap: "12px" } },
    el("p", { class: "muted", style: { margin: 0 } }, "正在加载扩展图库市场…")
  );

  container.replaceChildren(host);
  let sourcesOpen = false;
  const applyCatalog = (res) => {
    packs = Array.isArray(res?.packs) ? res.packs : [];
    sources = Array.isArray(res?.sources) ? res.sources : [];
    categories = Array.isArray(res?.categories) ? res.categories : [];
    if (res?.defaultMirror && !mirror) mirror = res.defaultMirror === "github" ? "github" : "atomgit";
  };

  const loadMarket = async (refresh = false) => {
    const qs = new URLSearchParams();
    if (mirror) qs.set("mirror", mirror);
    if (refresh) qs.set("refresh", "1");
    const res = await api("GET", `/api/galleries/market?${qs.toString()}`);
    applyCatalog(res);
  };

  const sourceTypeLabel = (t) => {
    if (t === "zip") return "离线 ZIP 包";
    if (t === "ruic-poseatlas") return "开源图鉴";
    return "标准 JSON 清单";
  };

  const mirrorTag = (m) => {
    if (m === "atomgit" || m === "gitee") return "AtomGit";
    if (m === "github") return "GitHub";
    return "";
  };

  const renderMarketBody = () => {
    clear(host);

    // 1. Subscribed Market Sources & Quick Actions Bar
    const srcChips = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
    sources.forEach((s) => {
      const mTag = mirrorTag(s.activeMirror);
      const chip = el("span", {
        class: "badge" + (s.official ? " badge-accent" : ""),
        title: s.error
          ? `${s.url}\n加载失败：${s.error}${s.fallback ? "（已使用内置回退索引）" : ""}`
          : (s.activeUrl || s.url),
        style: { display: "inline-flex", alignItems: "center", gap: "5px", padding: "3px 9px" },
      },
        s.name || s.id,
        s.fallback
          ? "（离线索引）"
          : (s.error ? "（连接失败）" : `${mTag ? " · " + mTag : ""} · ${s.count || 0}`),
        !s.official
          ? el("button", {
              type: "button",
              class: "gal-chip-x",
              "aria-label": `移除市场源 ${s.name || s.id}`,
              disabled: Boolean(busyId),
              onClick: async () => {
                busyId = "__src__";
                renderMarketBody();
                try {
                  const res = await api("DELETE", `/api/galleries/market/sources/${encodeURIComponent(s.id)}`);
                  applyCatalog(res);
                  pulseAnchor(null, "muted");
                } catch (e) {
                  toast(e?.message || "移除失败");
                } finally {
                  busyId = "";
                  renderMarketBody();
                }
              },
            }, "×")
          : null
      );
      srcChips.appendChild(chip);
    });

    const topSourceCard = el("div", { class: "card col", style: { padding: "11px 13px", gap: "8px", background: "var(--paper)" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "13px" } }, "图库源"),
          el("a", {
            href: "https://atomgit.com/yang0/handraw-galleries",
            class: "muted",
            style: { fontSize: "11.5px" },
            onClick: (e) => { e.preventDefault(); openURL("https://atomgit.com/yang0/handraw-galleries"); },
          }, "AtomGit 国内镜像 ↗"),
          el("a", {
            href: "https://github.com/yang0/handraw-galleries",
            class: "muted",
            style: { fontSize: "11.5px" },
            onClick: (e) => { e.preventDefault(); openURL("https://github.com/yang0/handraw-galleries"); },
          }, "GitHub 原仓 ↗"),
          el("a", {
            href: "https://github.com/yang0/handraw-galleries/blob/main/CONTRIBUTING.md",
            class: "muted",
            style: { fontSize: "11.5px" },
            onClick: (e) => { e.preventDefault(); openURL("https://github.com/yang0/handraw-galleries/blob/main/CONTRIBUTING.md"); },
          }, "提交图库 PR ↗")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: Boolean(busyId),
            onClick: async () => {
              busyId = "__refresh__";
              renderMarketBody();
              try {
                await loadMarket(true);
                inkFeedback("已刷新索引");
              } catch (e) {
                toast(e?.message || "刷新失败");
              } finally {
                busyId = "";
                renderMarketBody();
              }
            },
          }, busyId === "__refresh__" ? "刷新中…" : "刷新市场"),
          el("button", {
            type: "button",
            class: "btn btn-sm" + (panelMode === "add-source" ? " btn-primary" : ""),
            disabled: Boolean(busyId),
            onClick: () => { panelMode = panelMode === "add-source" ? "" : "add-source"; renderMarketBody(); },
          }, "+ 添加图库源")
        )
      ),
      srcChips,
      el("div", { class: "muted", style: { fontSize: "11.5px" } }, "🔒 全部扩展图库由用户按需选装，索引与图片仅缓存在本机，不会同步或上传至网站。")
    );

    // 2. Optional Drawer: Add Market Source OR Direct URL Install
    let drawer = null;
    if (panelMode === "add-source") {
      const urlIn = el("input", { class: "input", type: "url", placeholder: "输入图库市场 index.json 链接（https://.../index.json）" });
      const nameIn = el("input", { class: "input", type: "text", placeholder: "市场名称（可选，留空自动读取索引标题）", style: { maxWidth: "220px" } });
      drawer = el("div", { class: "card col", style: { padding: "11px 13px", gap: "8px", borderColor: "var(--accent)" } },
        el("strong", { style: { fontSize: "12.5px" } }, "订阅第三方图库市场源（Format 1 index.json）"),
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
          el("div", { style: { flex: "1", minWidth: "240px" } }, urlIn),
          nameIn,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyId),
            onClick: async () => {
              const u = urlIn.value.trim();
              if (!u) { toast("请先输入 index.json 地址"); return; }
              busyId = "__add_src__";
              renderMarketBody();
              try {
                const res = await api("POST", "/api/galleries/market/sources", { url: u, name: nameIn.value.trim() });
                applyCatalog(res);
                panelMode = "";
                inkFeedback("已订阅图库源", { tone: "seal" });
              } catch (e) {
                toast(e?.message || "添加失败");
              } finally {
                busyId = "";
                renderMarketBody();
              }
            },
          }, busyId === "__add_src__" ? "校验中…" : "确认订阅")
        )
      );
    } else if (panelMode === "manual-install") {
      const srcIn = el("input", { class: "input", type: "text", placeholder: "输入本地图库目录 / .json / .zip 路径，或 https://... 链接" });
      const idIn = el("input", { class: "input mono", type: "text", placeholder: "自定义 ID（可选）", style: { maxWidth: "170px" } });
      drawer = el("div", { class: "card col", style: { padding: "11px 13px", gap: "8px", borderColor: "var(--accent)" } },
        el("strong", { style: { fontSize: "12.5px" } }, "手动安装图库插件（支持本地目录 / .json / .zip 或 https:// 链接）"),
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
          el("div", { style: { flex: "1", minWidth: "240px" } }, srcIn),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: Boolean(busyId),
            onClick: async () => {
              try {
                const r = await api("POST", "/api/host/pick-directory", { title: "选择本地图库目录" });
                if (r?.path) srcIn.value = r.path;
              } catch (e) { toast(e?.message || "选择目录失败"); }
            },
          }, "选择目录"),
          idIn,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyId),
            onClick: async () => {
              const u = srcIn.value.trim();
              if (!u) { toast("请先输入图库路径或链接"); return; }
              busyId = "__direct__";
              renderMarketBody();
              try {
                const res = await api("POST", "/api/galleries/market/install", { source: u, url: u, id: idIn.value.trim(), mirror });
                applyCatalog(res);
                panelMode = "";
                const added = (res.installed || [])[0];
                toast(`已安装扩展图库「${added?.name || added?.id || "新图库"}」`);
                onChanged?.();
              } catch (e) {
                toast(e?.message || "安装失败");
              } finally {
                busyId = "";
                renderMarketBody();
              }
            },
          }, busyId === "__direct__" ? "安装中…" : "立即安装")
        )
      );
    }

    // 3. Category Filter Pills + Mirror Switcher
    const installedCount = packs.filter((p) => p.installed).length;
    const catBar = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
      el("button", {
        type: "button",
        class: "pill-btn" + (activeCat === "" ? " pill-accent" : ""),
        onClick: () => { activeCat = ""; renderMarketBody(); },
      }, `全部 (${packs.length})`),
      el("button", {
        type: "button",
        class: "pill-btn" + (activeCat === "__installed__" ? " pill-accent" : ""),
        onClick: () => { activeCat = "__installed__"; renderMarketBody(); },
      }, `已安装 (${installedCount})`),
      ...categories.map((c) => el("button", {
        type: "button",
        class: "pill-btn" + (activeCat === c.id ? " pill-accent" : ""),
        onClick: () => { activeCat = c.id; renderMarketBody(); },
      }, `${c.name} (${c.count})`))
    );

    const switchMirror = async (nextMirror) => {
      if (mirror === nextMirror || busyId) return;
      mirror = nextMirror;
      busyId = "__mirror__";
      renderMarketBody();
      try {
        await loadMarket(false);
      } catch (e) {
        toast(e?.message || "切换镜像失败");
      } finally {
        busyId = "";
        renderMarketBody();
      }
    };

    const mirrorOptions = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "镜像："),
        el("button", {
          type: "button",
          class: "pill-btn" + (mirror === "atomgit" ? " pill-accent" : ""),
          disabled: Boolean(busyId),
          onClick: () => switchMirror("atomgit"),
        }, "AtomGit 国内"),
        el("button", {
          type: "button",
          class: "pill-btn" + (mirror === "github" ? " pill-accent" : ""),
          disabled: Boolean(busyId),
          onClick: () => switchMirror("github"),
        }, "GitHub 原仓")
    );

    // 4. Filtered Gallery Plugin Cards
    const visiblePacks = packs.filter((p) => {
      if (activeCat === "__installed__") return Boolean(p.installed);
      if (activeCat) return Array.isArray(p.categories) && p.categories.includes(activeCat);
      return true;
    });

    const list = el("div", { class: "ak-market-grid" });
    if (!visiblePacks.length) {
      list.appendChild(el("div", { class: "card muted", style: { textAlign: "center", padding: "24px 12px" } },
        activeCat === "__installed__"
          ? "当前还没有安装任何扩展图库。切换回「全部」即可按需一键安装开源图鉴或社区图库插件。"
          : "该分类下暂无扩展图库插件。"
      ));
    }

    visiblePacks.forEach((p) => {
      const isBusy = busyId === p.id;
      const metaParts = [];
      if (p.author) metaParts.push(`作者：${p.author}`);
      if (p.license) metaParts.push(p.license);
      if (p.marketName) metaParts.push(`来源：${p.marketName}`);
      const statsText = p.installed
        ? `已安装${p.installedVersion ? " v" + p.installedVersion : ""} · ${p.itemCount || 0} 条 · 本地缓存 ${p.cachedFiles || 0} 张 (${formatCacheSize(p.cachedBytes)})`
        : "未安装";

      const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: "0" } });
      if (p.installed) {
        actions.append(...[
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyId),
            onClick: () => {
              onOpenPack?.(p.id);
            },
          }, "去浏览"),
          !p.customInstall
            ? el("button", {
                type: "button",
                class: "btn btn-sm" + (p.hasUpdate ? " pill-accent" : ""),
                disabled: Boolean(busyId),
                onClick: async () => {
                  busyId = p.id;
                  renderMarketBody();
                  try {
                    const res = await api("POST", "/api/galleries/market/install", { id: p.id, mirror });
                    applyCatalog(res);
                    inkFeedback("已更新索引");
                    onChanged?.();
                  } catch (e) {
                    toast(e?.message || "更新失败");
                  } finally {
                    busyId = "";
                    renderMarketBody();
                  }
                },
              }, isBusy ? "更新中…" : (p.hasUpdate ? `更新至 v${p.version}` : "更新 / 切源"))
            : null,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-danger",
            disabled: Boolean(busyId),
            onClick: async () => {
              const ok = await confirmModal({
                title: "卸载图库插件",
                message: `确定卸载「${p.name}」并清理本地图片缓存（${formatCacheSize(p.cachedBytes)}）？`,
                tone: "danger",
                confirmText: "确认卸载",
              });
              if (!ok) return;
              busyId = p.id;
              renderMarketBody();
              try {
                const res = await api("POST", `/api/galleries/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                applyCatalog(res);
                pulseAnchor(null, "muted");
                onChanged?.();
              } catch (e) {
                toast(e?.message || "卸载失败");
              } finally {
                busyId = "";
                renderMarketBody();
              }
            },
          }, "卸载"),
        ].filter(Boolean));
      } else {
        actions.append(
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyId),
            onClick: async () => {
              busyId = p.id;
              renderMarketBody();
              try {
                const res = await api("POST", "/api/galleries/market/install", { id: p.id, mirror });
                applyCatalog(res);
                toast(`已安装「${p.name}」，可立即在资产库与生图参考图中使用`);
                onChanged?.();
              } catch (e) {
                toast(e?.message || "安装失败");
              } finally {
                busyId = "";
                renderMarketBody();
              }
            },
          }, isBusy ? "正在安装…" : "一键安装")
        );
      }

      const attributionText = String(p.attribution || "").trim();
      const details = el("details", { class: "ak-pack-details" },
        el("summary", null, "图库详情"),
        el("div", null, [p.version && "v" + p.version, sourceTypeLabel(p.sourceType), p.multiVariant && "多视角", statsText].filter(Boolean).join(" · ")),
        el("div", null, metaParts.join(" · ")),
        p.upstreamUrl ? el("a", { href: p.upstreamUrl, onClick: e => { e.preventDefault(); openURL(p.upstreamUrl); } }, "项目主页 ↗") : null);
      list.appendChild(el("article", { class: "card ext-pack-card" },
        el("div", { class: "ak-pack-title" }, galleryStamp(p.name),
          el("div", null, el("strong", null, p.name), el("small", null, p.badge || (p.itemCount ? `${p.itemCount} 条素材` : p.author || "扩展图库"))),
          p.installed ? el("span", { class: "badge badge-ok" }, "已安装") : null),
        p.description ? el("p", null, p.description) : null,
        attributionText
          ? el("p", { class: "muted gal-attribution is-clamped", title: attributionText }, `署名说明：${attributionText}`)
          : null,
        el("footer", null, details, actions)
      ));
    });

    const settings = el("details", { class: "ak-market-settings", open: sourcesOpen,
      onToggle: e => { if (host.contains(e.target)) sourcesOpen = e.target.open; } },
      el("summary", null, "管理图库源与镜像"), topSourceCard, mirrorOptions);
    host.append(el("div", { class: "ak-market-tools" }, settings, el("button", {
      type: "button", class: "btn btn-sm", disabled: Boolean(busyId),
      onClick: () => { panelMode = panelMode === "manual-install" ? "" : "manual-install"; renderMarketBody(); }
    }, panelMode === "manual-install" ? "收起手动安装" : "手动安装")));
    if (drawer) host.append(drawer);
    host.append(catBar, list);
  };

  try {
    await loadMarket(false);
    renderMarketBody();
  } catch (e) {
    clear(host);
    renderMarketBody();
    host.prepend(el("div", { class: "row" }, "暂时无法加载图库市场", el("button", {
      class: "btn btn-sm", onClick: () => renderGalleryMarket(container, onChanged, onOpenPack)
    }, "重试")));
  }
}

function pickItemVariant(item, preferredKey) {
  const vars = Array.isArray(item?.variants) ? item.variants : [];
  if (!vars.length) return null;
  if (preferredKey) {
    const hit = vars.find((v) => v.key === preferredKey);
    if (hit) return hit;
  }
  return vars[0];
}

export async function drawExtensionGallery(stage, meta, ctx, search, signal) {
  if (state.groups[meta.id] === undefined) state.groups[meta.id] = "";
  const seriesStateKey = `${meta.id}__series`;
  const angleStateKey = `${meta.id}__angle`;
  const sensitiveStateKey = `${meta.id}__sensitive`;
  if (state.groups[seriesStateKey] === undefined) state.groups[seriesStateKey] = "";
  if (state.groups[angleStateKey] === undefined) state.groups[angleStateKey] = "front";
  let includeSensitive = Boolean(state.groups[sensitiveStateKey]);

  const fetchItems = (wantSensitive) =>
    api("GET", `/api/galleries/${encodeURIComponent(meta.id)}/items${wantSensitive ? "?includeSensitive=1" : ""}`);

  const initialRes = await fetchItems(includeSensitive);
  if (signal.aborted) return;

  let allItems = Array.isArray(initialRes?.items) ? initialRes.items : [];
  let hiddenSensitiveCount = Number(initialRes?.hiddenSensitiveCount || 0);
  let hiddenSensitiveVariantCount = Number(initialRes?.hiddenSensitiveVariantCount || 0);
  let knownSensitiveCount = includeSensitive ? Number(meta.hiddenSensitiveCount || 0) : hiddenSensitiveCount;
  let knownSensitiveVariantCount = includeSensitive ? Number(meta.hiddenSensitiveVariantCount || 0) : hiddenSensitiveVariantCount;
  let attributionText = String(initialRes?.attribution || meta.attribution || "").trim();
  let busySensitive = false;
  let isMultiVariant = Boolean(meta.multiVariant || allItems.some((it) => Array.isArray(it.variants) && it.variants.length > 1));

  const seriesMap = new Map();
  const angleOptions = [];
  const catMap = new Map();

  const recomputeFacets = () => {
    isMultiVariant = Boolean(meta.multiVariant || allItems.some((it) => Array.isArray(it.variants) && it.variants.length > 1));
    seriesMap.clear();
    allItems.forEach((it) => {
      const sk = it.meta?.series;
      if (!sk) return;
      if (!seriesMap.has(sk)) {
        seriesMap.set(sk, { key: sk, label: it.meta?.seriesShort || it.meta?.seriesName || sk, count: 0 });
      }
      seriesMap.get(sk).count++;
    });
    if (state.groups[seriesStateKey] && !seriesMap.has(state.groups[seriesStateKey])) {
      state.groups[seriesStateKey] = "";
    }

    angleOptions.length = 0;
    if (isMultiVariant) {
      const seenAngle = new Set();
      for (const it of allItems) {
        for (const v of (it.variants || [])) {
          if (!v?.key || seenAngle.has(v.key)) continue;
          seenAngle.add(v.key);
          angleOptions.push({ key: v.key, label: v.label || v.key });
        }
        if (angleOptions.length >= 5) break;
      }
      if (angleOptions.length && !angleOptions.some((a) => a.key === state.groups[angleStateKey])) {
        state.groups[angleStateKey] = angleOptions[0].key;
      }
    }

    catMap.clear();
    allItems.forEach((it) => {
      const ck = it.category || "other";
      if (!catMap.has(ck)) catMap.set(ck, { key: ck, label: it.categoryName || it.category || "其他", count: 0 });
      catMap.get(ck).count++;
    });
    if (state.groups[meta.id] && !catMap.has(state.groups[meta.id])) state.groups[meta.id] = "";
  };
  recomputeFacets();

  const nav = el("div", { class: "atlas-groups", role: "group", "aria-label": `${meta.name || meta.id}分类` });
  const right = el("div");
  const filterStrip = el("div", { class: "col", style: { gap: "8px", marginBottom: "10px" } });
  const grid = masonry();
  const sentinel = el("div", { style: { height: "24px" } });
  let io = null;

  const attributionEl = el("p", { class: "muted gal-attribution hidden" });
  const syncAttribution = () => {
    attributionEl.textContent = attributionText ? `署名说明：${attributionText}` : "";
    attributionEl.title = attributionText;
    attributionEl.classList.toggle("hidden", !attributionText);
  };
  syncAttribution();

  const headerNote = el("div", { class: "col", style: { gap: "4px", marginBottom: "8px" } },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px" } },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        meta.description ? el("span", { class: "muted", style: { fontSize: "12.5px" } }, meta.description) : null,
        gallerySourceBadge(meta.source, meta.localOnly)
      )
    ),
    attributionEl
  );

  const layoutWrap = el("div", { class: catMap.size > 1 ? "atlas-wrap" : "" });
  const syncLayoutShell = () => {
    const showNav = catMap.size > 1;
    if (showNav) {
      layoutWrap.classList.add("atlas-wrap");
      if (nav.parentElement !== layoutWrap) layoutWrap.prepend(nav);
    } else {
      layoutWrap.classList.remove("atlas-wrap");
      if (nav.parentElement === layoutWrap) nav.remove();
    }
    if (right.parentElement !== layoutWrap) layoutWrap.appendChild(right);
  };

  right.append(headerNote, filterStrip, grid, sentinel);
  syncLayoutShell();
  stage.appendChild(layoutWrap);

  const getScrollHost = () =>
    stage.closest(".ak-gallery-page") || document.getElementById("main") || document.scrollingElement || document.documentElement;

  const toggleSensitive = async (nextVal) => {
    if (busySensitive) return;
    const scrollHost = getScrollHost();
    const prevTop = scrollHost ? scrollHost.scrollTop : 0;
    busySensitive = true;
    rebuildFilters();
    try {
      const nextRes = await fetchItems(nextVal);
      if (signal.aborted) return;
      includeSensitive = nextVal;
      state.groups[sensitiveStateKey] = nextVal;
      allItems = Array.isArray(nextRes?.items) ? nextRes.items : [];
      hiddenSensitiveCount = Number(nextRes?.hiddenSensitiveCount || 0);
      hiddenSensitiveVariantCount = Number(nextRes?.hiddenSensitiveVariantCount || 0);
      if (!nextVal) {
        knownSensitiveCount = hiddenSensitiveCount;
        knownSensitiveVariantCount = hiddenSensitiveVariantCount;
      } else if (knownSensitiveCount === 0) {
        knownSensitiveCount = allItems.filter((it) => Boolean(it.sensitive)).length;
      }
      if (nextRes?.attribution) attributionText = String(nextRes.attribution).trim();
      syncAttribution();
      recomputeFacets();
      syncLayoutShell();
    } catch (e) {
      if (!signal.aborted) toast(e?.message || "切换敏感素材显示失败");
    } finally {
      busySensitive = false;
      if (!signal.aborted) {
        rebuildFilters();
        rebuildNav();
        paint();
        if (scrollHost) {
          scrollHost.scrollTop = prevTop;
          requestAnimationFrame(() => { if (!signal.aborted) scrollHost.scrollTop = prevTop; });
        }
      }
    }
  };

  const rebuildNav = () => {
    clear(nav);
    const activeSeries = state.groups[seriesStateKey];
    const seriesItems = activeSeries ? allItems.filter((x) => (x.meta?.series || "") === activeSeries) : allItems;
    const localCats = new Map();
    seriesItems.forEach((it) => {
      const ck = it.category || "other";
      if (!localCats.has(ck)) localCats.set(ck, { key: ck, label: it.categoryName || it.category || "其他", count: 0 });
      localCats.get(ck).count++;
    });
    if (state.groups[meta.id] && !localCats.has(state.groups[meta.id])) state.groups[meta.id] = "";

    [{ key: "", label: `全部${meta.name || meta.id}`, count: seriesItems.length }, ...localCats.values()].forEach((g) => {
      const active = state.groups[meta.id] === g.key;
      nav.appendChild(el("button", {
        type: "button",
        class: "group-btn" + (active ? " active" : ""),
        "aria-pressed": String(active),
        onClick: () => { state.groups[meta.id] = g.key; rebuildNav(); paint(); },
      }, el("span", null, categoryName(g.label)), el("span", { class: "muted" }, String(g.count))));
    });
  };

  const rebuildFilters = () => {
    clear(filterStrip);
    if (seriesMap.size > 1) {
      const sRow = el("div", { class: "row pose-angle-bar", role: "group", "aria-label": "系列筛选" },
        el("span", { class: "muted", style: { fontSize: "12px", marginRight: "2px" } }, "系列："),
        ...[{ key: "", label: "全部", count: allItems.length }, ...seriesMap.values()].map((s) =>
          el("button", {
            type: "button",
            class: "pill-btn" + (state.groups[seriesStateKey] === s.key ? " pill-accent" : ""),
            onClick: () => {
              state.groups[seriesStateKey] = s.key;
              rebuildFilters();
              rebuildNav();
              paint();
            },
          }, `${s.label} (${s.count})`)
        )
      );
      filterStrip.appendChild(sRow);
    }
    if (isMultiVariant && angleOptions.length > 1) {
      const aRow = el("div", { class: "row pose-angle-bar", role: "group", "aria-label": "全局预览视角" },
        el("span", { class: "muted", style: { fontSize: "12px", marginRight: "2px" } }, "统一预览视角："),
        ...angleOptions.map((a) =>
          el("button", {
            type: "button",
            class: "pill-btn" + (state.groups[angleStateKey] === a.key ? " pill-accent" : ""),
            dataset: { globalAngle: a.key },
            onClick: () => {
              state.groups[angleStateKey] = a.key;
              rebuildFilters();
              paint();
            },
          }, a.label)
        ),
        el("span", { class: "muted", style: { fontSize: "11.5px", marginLeft: "4px" } }, "点卡片下方角度标签可单独切换，点「用于创作」将带入当前所选视角")
      );
      filterStrip.appendChild(aRow);
    }
    const hasSensitive = hiddenSensitiveCount > 0 || hiddenSensitiveVariantCount > 0 ||
      knownSensitiveCount > 0 || knownSensitiveVariantCount > 0 || includeSensitive;
    if (hasSensitive) {
      const hiddenItems = includeSensitive ? knownSensitiveCount : hiddenSensitiveCount;
      const hiddenVars = includeSensitive ? knownSensitiveVariantCount : hiddenSensitiveVariantCount;
      const label = busySensitive
        ? "切换中…"
        : includeSensitive
          ? "隐藏敏感素材"
          : (hiddenItems > 0
              ? `已隐藏 ${hiddenItems} 张敏感素材 · 显示`
              : `已隐藏 ${hiddenVars} 个敏感视角 · 显示`);
      filterStrip.appendChild(el("div", { class: "row pose-angle-bar", role: "group", "aria-label": "敏感素材筛选" },
        el("button", {
          type: "button",
          class: "pill-btn gal-sensitive-toggle" + (includeSensitive ? " pill-accent" : ""),
          disabled: busySensitive,
          "aria-pressed": String(includeSensitive),
          title: includeSensitive ? "点击重新隐藏敏感素材" : "默认隐藏敏感素材，点击后显示",
          onClick: () => { void toggleSensitive(!includeSensitive); },
        }, label)
      ));
    }
  };

  const renderCard = (item) => {
    const displayName = item.name || item.nameEn || item.id;
    const snippet = item.traits || item.promptZh || item.promptEn || (item.tags || []).join(" · ");
    const variants = Array.isArray(item.variants) ? item.variants : [];
    let activeVar = pickItemVariant(item, state.groups[angleStateKey]);

    const currentThumbUrl = () => {
      if (activeVar) return galleryImg(activeVar.thumbUrl || activeVar.imageUrl || "");
      return item.thumbUrl || item.imageUrl ? galleryImg(item.thumbUrl || item.imageUrl) : "/img/logo.svg";
    };

    const imgEl = bindRemoteImgRetry(el("img", {
      class: "style-thumb",
      src: currentThumbUrl(),
      alt: displayName,
      loading: "lazy",
      decoding: "async",
      onClick: () => openExtensionItemDetail(meta, item, ctx, activeVar?.key || "", attributionText),
    }));
    const angleBadgeEl = activeVar
      ? el("span", { class: "pose-card-angle-badge" }, `${variants.length}视角 · ${activeVar.label}`)
      : null;

    const thumbWrap = el("div", { class: "pose-card-thumb-wrap" }, imgEl, angleBadgeEl);

    let angleChipsBar = null;
    if (variants.length > 1) {
      angleChipsBar = el("div", { class: "pose-card-angles", role: "group", "aria-label": `${displayName} 视角切换` });
      variants.forEach((v) => {
        const chip = el("button", {
          type: "button",
          class: "pose-angle-chip" + (activeVar && activeVar.key === v.key ? " is-active" : ""),
          dataset: { angleKey: v.key },
          onClick: (e) => {
            e.stopPropagation();
            activeVar = v;
            imgEl.restoreRemoteImg?.();
            imgEl.src = currentThumbUrl();
            if (angleBadgeEl) angleBadgeEl.textContent = `${variants.length}视角 · ${v.label}`;
            angleChipsBar.querySelectorAll(".pose-angle-chip").forEach((b) => {
              b.classList.toggle("is-active", b.dataset.angleKey === v.key);
            });
            useBtn.textContent = `用「${v.label}」创作`;
          },
        }, v.label);
        angleChipsBar.appendChild(chip);
      });
    }

    const useInCreate = () => ctx.go("create", {
      galleryRef: {
        kind: meta.id,
        galleryName: meta.name || meta.id,
        id: item.id,
        variant: activeVar?.key || "",
        name: activeVar ? `${displayName} · ${activeVar.label}` : displayName,
        imageUrl: activeVar ? (activeVar.thumbUrl || activeVar.imageUrl || "") : (item.thumbUrl || item.imageUrl || ""),
      },
    });

    const useBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: useInCreate,
    }, activeVar ? `用「${activeVar.label}」创作` : "用于创作");

    return el("div", { class: "style-card" + (variants.length > 1 ? " is-pose-card" : ""), dataset: { extItemId: item.id } },
      thumbWrap,
      angleChipsBar,
      el("div", { class: "style-body", onClick: () => openExtensionItemDetail(meta, item, ctx, activeVar?.key || "", attributionText) },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "4px", flexWrap: "wrap" } },
          el("span", { class: "style-code" }, item.meta?.no || item.id),
          el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
            item.sensitive ? el("span", { class: "badge gal-sensitive-badge" }, "敏感素材") : null,
            gallerySourceBadge(item.source || meta.source, meta.localOnly)
          )
        ),
        el("div", { class: "style-name" }, displayName),
        snippet ? el("div", { class: "style-traits" }, snippet) : null
      ),
      el("div", { class: "style-actions" },
        useBtn,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => openExtensionItemDetail(meta, item, ctx, activeVar?.key || "", attributionText) }, variants.length > 1 ? "5视角对比" : "详情")
      )
    );
  };

  function paint() {
    if (io) { io.disconnect(); io = null; }
    clear(grid);
    const query = search.value.trim().toLowerCase();
    const selCat = state.groups[meta.id];
    const selSeries = state.groups[seriesStateKey];

    const visible = allItems.filter((item) => {
      if (selSeries && (item.meta?.series || "") !== selSeries) return false;
      if (selCat && (item.category || "other") !== selCat) return false;
      if (!query) return true;
      const hay = `${item.id || ""} ${item.name || ""} ${item.nameEn || ""} ${item.categoryName || ""} ${item.traits || ""} ${(item.tags || []).join(" ")}`.toLowerCase();
      return hay.includes(query);
    });

    if (!visible.length) {
      sentinel.classList.add("hidden");
      const canReveal = !includeSensitive && (hiddenSensitiveCount > 0 || hiddenSensitiveVariantCount > 0);
      grid.appendChild(el("div", { class: "card muted col", style: { gap: "8px", alignItems: "flex-start" } },
        el("span", null,
          canReveal
            ? `当前筛选下没有可见条目；另有 ${hiddenSensitiveCount > 0 ? `${hiddenSensitiveCount} 张敏感素材` : `${hiddenSensitiveVariantCount} 个敏感视角`}已默认隐藏。`
            : (query ? "没有找到匹配的图库条目" : `「${meta.name || meta.id}」当前分类暂时没有条目`)
        ),
        canReveal
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: busySensitive,
              onClick: () => { void toggleSensitive(true); },
            }, hiddenSensitiveCount > 0 ? `显示已隐藏的 ${hiddenSensitiveCount} 张敏感素材` : `显示已隐藏的 ${hiddenSensitiveVariantCount} 个敏感视角`)
          : null
      ));
      return;
    }

    let offset = 0;
    const batchSize = 48;
    sentinel.classList.remove("hidden");
    const appendBatch = () => {
      const slice = visible.slice(offset, offset + batchSize);
      offset += slice.length;
      slice.forEach((item) => grid.appendChild(renderCard(item)));
      if (offset >= visible.length) {
        sentinel.classList.add("hidden");
        if (io) { io.disconnect(); io = null; }
      }
    };
    appendBatch();
    if (offset < visible.length) {
      io = new IntersectionObserver((entries) => {
        if (entries.some((e) => e.isIntersecting)) appendBatch();
      }, { rootMargin: "360px" });
      io.observe(sentinel);
    }
  }

  search.addEventListener("input", paint, { signal });
  signal.addEventListener("abort", () => io?.disconnect(), { once: true });
  rebuildFilters();
  rebuildNav();
  paint();
}

function openExtensionItemDetail(meta, item, ctx, initialVariantKey = "", attributionOverride = "") {
  const displayName = item.name || item.nameEn || item.id;
  const attributionText = String(attributionOverride || meta.attribution || "").trim();
  const variants = Array.isArray(item.variants) ? item.variants : [];
  let activeVar = pickItemVariant(item, initialVariantKey);
  const pickedKeys = new Set(activeVar ? [activeVar.key] : []);

  const stageImg = bindRemoteImgRetry(el("img", {
    src: activeVar
      ? galleryImg(activeVar.thumbUrl || activeVar.imageUrl || "")
      : (item.thumbUrl || item.imageUrl ? galleryImg(item.thumbUrl || item.imageUrl) : ""),
    alt: displayName,
    style: { width: "100%", height: "320px", maxHeight: "360px", objectFit: "contain", borderRadius: "10px", background: "#fff", border: "1px solid var(--line)" },
  }));
  let stageLoadSeq = 0;
  const loadStageVar = (v) => {
    if (!v) return;
    const seq = ++stageLoadSeq;
    const thumb = galleryImg(v.thumbUrl || v.imageUrl || "", 480);
    const full = galleryImg(v.imageUrl || v.thumbUrl || "", 960);
    if (thumb) stageImg.src = thumb;
    if (full && full !== thumb) {
      const pre = new Image();
      pre.onload = () => { if (seq === stageLoadSeq) stageImg.src = full; };
      pre.src = full;
    }
  };
  if (activeVar) loadStageVar(activeVar);

  const activeAngleTitle = activeVar
    ? el("span", { class: "badge badge-accent" }, `当前视角：${activeVar.label}`)
    : null;

  let primaryCtaBtn = null;
  let multiCtaBtn = null;
  let filmstripEl = null;

  const syncModalState = () => {
    if (activeVar) {
      loadStageVar(activeVar);
      if (activeAngleTitle) activeAngleTitle.textContent = `当前视角：${activeVar.label}`;
      if (primaryCtaBtn) primaryCtaBtn.textContent = `用「${activeVar.label}」去生图`;
    }
    if (multiCtaBtn) {
      multiCtaBtn.classList.toggle("hidden", pickedKeys.size < 2);
      multiCtaBtn.textContent = `带入已勾选 ${pickedKeys.size} 个视角去生图`;
    }
    if (filmstripEl) {
      filmstripEl.querySelectorAll(".pose-film-item").forEach((card) => {
        const k = card.dataset.variantKey;
        card.classList.toggle("is-active", activeVar && activeVar.key === k);
        const chk = card.querySelector("input[type=checkbox]");
        if (chk) chk.checked = pickedKeys.has(k);
      });
    }
  };

  if (variants.length > 1) {
    filmstripEl = el("div", { class: "pose-filmstrip", role: "listbox", "aria-label": "5 视角对比切换" });
    variants.forEach((v) => {
      const chk = el("input", {
        type: "checkbox",
        checked: pickedKeys.has(v.key),
        title: `多选：同时带入 ${v.label} 视角`,
        onClick: (e) => e.stopPropagation(),
        onChange: () => {
          if (chk.checked) pickedKeys.add(v.key);
          else pickedKeys.delete(v.key);
          syncModalState();
        },
      });
      const tile = el("div", {
        class: "pose-film-item" + (activeVar && activeVar.key === v.key ? " is-active" : ""),
        dataset: { variantKey: v.key },
        onClick: () => {
          activeVar = v;
          if (pickedKeys.size <= 1) {
            pickedKeys.clear();
            pickedKeys.add(v.key);
          }
          syncModalState();
        },
      },
        bindRemoteImgRetry(el("img", { src: galleryImg(v.thumbUrl || v.imageUrl || ""), alt: v.label, loading: "lazy" })),
        el("div", { class: "pose-film-foot" },
          el("span", null, v.label),
          chk
        )
      );
      filmstripEl.appendChild(tile);
    });
  }

  const onKeyNav = (e) => {
    if (!variants.length) return;
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    const idx = variants.findIndex((v) => v.key === activeVar?.key);
    if (idx < 0) return;
    e.preventDefault();
    const nextIdx = e.key === "ArrowRight" ? (idx + 1) % variants.length : (idx - 1 + variants.length) % variants.length;
    activeVar = variants[nextIdx];
    syncModalState();
  };
  document.addEventListener("keydown", onKeyNav);

  const body = el("div", { class: "col", style: { gap: "10px" } },
    stageImg.getAttribute("src") ? stageImg : null,
    filmstripEl ? el("div", { class: "col", style: { gap: "6px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap" } },
        el("strong", { style: { fontSize: "12.5px" } }, `全部 ${variants.length} 个视角（点击预览，可按 ← / → 切换，右下勾选可多角度同选）`),
        activeAngleTitle
      ),
      filmstripEl
    ) : null,
    el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px" } },
      el("span", { class: "badge badge-accent" }, item.meta?.no || item.id),
      el("span", { class: "badge" }, meta.name || meta.id),
      item.categoryName || item.category ? el("span", { class: "badge" }, item.categoryName || item.category) : null,
      item.sensitive ? el("span", { class: "badge gal-sensitive-badge" }, "敏感素材") : null,
      gallerySourceBadge(item.source || meta.source, meta.localOnly),
      ...(item.tags || []).slice(0, 6).map((t) => el("span", { class: "badge" }, t))
    ),
    item.traits ? el("p", { style: { margin: "2px 0" } }, item.traits) : null,
    item.promptZh && item.promptZh !== item.traits ? el("p", { style: { margin: "2px 0", fontSize: "13px" } }, item.promptZh) : null,
    item.promptEn ? el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, item.promptEn) : null,
    attributionText ? el("p", { class: "muted gal-attribution" }, `署名说明：${attributionText}`) : null
  );

  multiCtaBtn = variants.length > 1
    ? el("button", {
        type: "button",
        class: "btn hidden",
        onClick: () => {
          const chosen = variants.filter((v) => pickedKeys.has(v.key));
          if (!chosen.length) return;
          closeModal();
          ctx.go("create", {
            galleryRefs: chosen.map((v) => ({
              kind: meta.id,
              galleryName: meta.name || meta.id,
              id: item.id,
              variant: v.key,
              name: `${displayName} · ${v.label}`,
              imageUrl: v.thumbUrl || v.imageUrl || "",
            })),
          });
        },
      }, "带入多视角去生图")
    : null;

  primaryCtaBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: () => {
      closeModal();
      ctx.go("create", {
        galleryRef: {
          kind: meta.id,
          galleryName: meta.name || meta.id,
          id: item.id,
          variant: activeVar?.key || "",
          name: activeVar ? `${displayName} · ${activeVar.label}` : displayName,
          imageUrl: activeVar ? (activeVar.thumbUrl || activeVar.imageUrl || "") : (item.thumbUrl || item.imageUrl || ""),
        },
      });
    },
  }, activeVar ? `用「${activeVar.label}」去生图` : "去生图");

  showModal(`${item.meta?.no || item.id} · ${displayName}`, body, [
    multiCtaBtn,
    primaryCtaBtn,
  ].filter(Boolean), {
    className: variants.length > 1 ? "modal-pose-detail" : "",
    onClose: () => document.removeEventListener("keydown", onKeyNav),
  });
}
