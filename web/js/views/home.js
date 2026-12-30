import { api, bindRemoteImgRetry, clear, el, inkFeedback, isLoggedIn, localImg, onEvent, openAuthPromptModal, openURL, remoteThumb, toast } from "../api.js";
import { mountSlotPanels } from "../plugins-host.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { openInspirationRemixModal, openWorkRemixModal, preheatInspirationDetail, preheatWorkDetail } from "./work-remix-modal.js";
import { mountBriefingView } from "./viral-briefing.js";
import { createHomeActivityBanner, getCachedActiveActivity, loadSiteActivities } from "../activity-submit.js";

const discoveryLabels = { work: "作品", inspiration: "灵感", style: "画风", layout: "图型", topic: "论坛" };
const HOME_SNAP_KEY = "handraw_home_snap_v1";

function loadHomeSnap() {
  try {
    const raw = JSON.parse(localStorage.getItem(HOME_SNAP_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function saveHomeSnap(patch) {
  try {
    const next = { ...loadHomeSnap(), ...(patch || {}), updatedAt: Date.now() };
    localStorage.setItem(HOME_SNAP_KEY, JSON.stringify(next));
  } catch {}
}

function worksSignature(items) {
  return (items || []).map((r) => `${r.id}:${r.updatedAt || ""}:${(r.images || []).length}`).join("|");
}

function discoverSignature(items) {
  const arr = Array.isArray(items) ? items : [];
  return `${arr.length}|` + arr.slice(0, 20).map((i) => `${i.kind}:${i.id}:${i.title || ""}`).join("|");
}

function windvaneSignature(feed) {
  const cols = Array.isArray(feed?.columns) ? feed.columns : [];
  return [feed?.issueDate || "", feed?.digest?.id || "", cols.map((c) => c.id).join(",")].join("|");
}

function openWebsite(url) {
  void openURL(url).catch((error) => toast(error.message));
}

function discoveryCard(item, siteBase, ctx, { imgRecycleObserver = null } = {}) {
  let image = null;
  let mediaWrap = null;
  let absImageUrl = "";
  if (item.image) {
    try {
      const src = new URL(item.image, `${siteBase.replace(/\/+$/, "")}/`);
      if (src.protocol === "https:" || src.protocol === "http:") {
        absImageUrl = src.href;
        const thumbUrl = remoteThumb(src.href, 480);
        const ratio = Math.min(3, Math.max(0.5, Number(item.aspectRatio) || (item.kind === "topic" ? 4 / 3 : 3 / 4)));
        image = bindRemoteImgRetry(el("img", {
          class: "discover-image",
          src: thumbUrl,
          alt: "",
          loading: "lazy",
          decoding: "async",
          dataset: { src: thumbUrl, sized: "0" },
        }), { retries: 2, placeholderText: "图片加载失败 · 点击重试" });
        mediaWrap = el("div", {
          class: "discover-media",
          style: { aspectRatio: String(ratio) },
        }, image);
        const lockNaturalRatio = () => {
          if (image.dataset.sized !== "1" && image.naturalWidth > 0 && image.naturalHeight > 0) {
            mediaWrap.style.aspectRatio = `${image.naturalWidth} / ${image.naturalHeight}`;
            image.dataset.sized = "1";
          }
        };
        image.addEventListener("load", lockNaturalRatio);
        if (image.complete) lockNaturalRatio();
        if (imgRecycleObserver) {
          imgRecycleObserver.observe(image);
        }
      }
    } catch {}
  }
  const resource = item.kind === "style" || item.kind === "layout";
  const isInsp = item.kind === "inspiration";
  const rawSummary = item.summary || (isInsp && Array.isArray(item.tags) && item.tags.length ? item.tags.map((t) => `#${t}`).join(" ") : "");
  const summary = rawSummary.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim().slice(0, 110);
  let cardEl = null;
  const buildOriginOpts = () => {
    const originEl = image || mediaWrap || cardEl;
    const previewImgUrl = image?.currentSrc || image?.getAttribute("src") || image?.dataset?.src || "";
    const natAr = (image && image.naturalWidth > 0 && image.naturalHeight > 0)
      ? (image.naturalWidth / image.naturalHeight)
      : (Number(item.aspectRatio) || 0);
    return {
      originEl,
      previewImgUrl,
      aspectRatio: natAr > 0 ? natAr : undefined,
    };
  };
  const buildCardModalMeta = () => ({
    title: item.title,
    author: item.author,
    authorKey: item.authorKey,
    authorAvatar: item.authorAvatar,
    likes: item.likes,
    favorites: item.favorites,
    publishedAtMs: item.publishedAtMs,
    href: item.href,
    image: absImageUrl,
    siteBase,
    ...buildOriginOpts(),
  });
  const openCard = (event) => {
    event.preventDefault();
    if (item.kind === "work" && item.id) {
      openWorkRemixModal(item.id, ctx, buildCardModalMeta());
      return;
    }
    if (isInsp && item.id) {
      openInspirationRemixModal(item.id, ctx, buildCardModalMeta());
      return;
    }
    openWebsite(item.href);
  };
  const badgeText = isInsp
    ? `${discoveryLabels.inspiration}${item.price > 0 ? ` · ${item.price}积分` : ""}`
    : (discoveryLabels[item.kind] || item.kind) + (resource ? ` · ${item.id}` : "");
  const primary = el("a", {
    class: "discover-primary", href: item.href,
    onClick: openCard,
  }, mediaWrap, el("div", { class: "style-body" },
    el("span", { class: "style-code" }, badgeText),
    el("h3", { class: "style-name", title: item.title }, item.title),
    summary ? el("p", { class: "style-traits discover-excerpt" }, summary) : null,
    item.author ? el("div", { class: "muted discover-author" }, item.author) : null
  ));

  let footer = null;
  if (isInsp && item.id) {
    footer = el("footer", { class: "discover-footer discover-work-actions" },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => openInspirationRemixModal(item.id, ctx, buildCardModalMeta()),
      }, "💡 查看灵感 / 做同款")
    );
  } else if (item.kind === "work" && item.id) {
    footer = el("footer", { class: "discover-footer discover-work-actions" },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async (e) => {
          const btn = e.currentTarget;
          btn.disabled = true;
          try {
            const res = await api("POST", "/api/inspirations", {
              title: item.title || "社区作品",
              imageUrl: absImageUrl,
              prompt: summary || item.title || "",
              source: "community",
              sourceUrl: item.href || "",
              sourceAuthor: item.author || "",
              workId: item.id,
              syncCollection: true,
            });
            btn.textContent = "★ 已收藏";
            inkFeedback("已收进灵感库", { anchor: btn, icon: "heart", tone: "seal" });
          } catch (err) {
            btn.disabled = false;
            toast(err?.message || "收藏失败");
          }
        },
      }, "★ 收藏"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => openWorkRemixModal(item.id, ctx, buildCardModalMeta()),
      }, "✨ 做同款"),
      item.extraWorkCount > 0 && item.moreHref
        ? el("a", {
          class: "discover-more", href: item.moreHref,
          "aria-label": `更多 +${item.extraWorkCount}，查看 ${item.author || item.authorKey} 的全部作品`,
          onClick: (event) => { event.preventDefault(); openWebsite(item.moreHref); },
        }, `+${item.extraWorkCount}`)
        : null
    );
  }
  cardEl = el("article", { class: "style-card discover-card discover-" + item.kind }, primary, footer);
  if ((item.kind === "work" || isInsp) && item.id) {
    let preheatTimer = null;
    const startPreheat = () => {
      if (preheatTimer) clearTimeout(preheatTimer);
      preheatTimer = setTimeout(() => {
        preheatTimer = null;
        if (!cardEl.isConnected) return;
        if (item.kind === "work") {
          preheatWorkDetail(item.id, { image: absImageUrl, siteBase });
        } else {
          preheatInspirationDetail(item.id, { image: absImageUrl, siteBase });
        }
      }, 60);
    };
    const cancelPreheat = () => {
      if (preheatTimer) {
        clearTimeout(preheatTimer);
        preheatTimer = null;
      }
    };
    cardEl.addEventListener("pointerenter", startPreheat);
    cardEl.addEventListener("pointerleave", cancelPreheat);
    cardEl.addEventListener("focusin", startPreheat);
    cardEl.addEventListener("focusout", (e) => {
      if (!cardEl.contains(e.relatedTarget)) cancelPreheat();
    });
  }
  return cardEl;
}

function mountDiscovery(root, initialBase, ctx) {
  let siteBase = initialBase || "https://handraw-style.com";
  const stage = el("div", { "aria-live": "polite" });
  root.appendChild(el("section", { class: "discover-section", "aria-labelledby": "discover-title" },
    el("div", { class: "page-head" },
      el("h2", { id: "discover-title" }, "发现"),
      el("div", { class: "row", style: { gap: "6px" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("inspirations", { tab: "plaza" }) }, "💡 社区灵感广场"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => openWebsite(`${siteBase.replace(/\/+$/, "")}/`) }, "浏览全部 ↗")
      )
    ), stage
  ));

  function unavailable() {
    stage.appendChild(el("div", { class: "card row muted" }, "暂时无法加载网站内容。",
      el("button", { type: "button", class: "btn btn-sm", onClick: () => void load({ swr: false }) }, "重试")));
  }

  const batchSize = 24;
  const maxEmptyDedupeHops = 3;

  let seenKeys = new Set();
  let bufferedItems = [];
  let currentRev = "";
  let nextPage = 0;
  let hasMore = false;
  let loadingMore = false;
  let loadMoreError = "";
  let shownCount = 0;
  let initialPrefix = [];

  let feedGen = 0;
  let sentinelObserver = null;
  let imgRecycleObserver = null;
  let unmountObserver = null;
  let unsubDiscover = null;
  let recheckRaf = 0;
  let currentGrid = null;
  let currentSentinel = null;
  let currentFooter = null;
  let currentCtaBar = null;
  let currentCtaSub = null;
  let currentCtaSiteBtn = null;

  function itemKey(item) {
    const kind = item?.kind || "";
    const id = item?.id ?? "";
    return id !== "" ? `${kind}:${id}` : `${kind}:${item?.href || item?.title || ""}`;
  }

  function getScrollRoot() {
    return document.getElementById("main") || null;
  }

  function cancelRecheckRaf() {
    if (recheckRaf) {
      cancelAnimationFrame(recheckRaf);
      recheckRaf = 0;
    }
  }

  function disconnectFeedObservers() {
    cancelRecheckRaf();
    if (sentinelObserver) {
      sentinelObserver.disconnect();
      sentinelObserver = null;
    }
    if (imgRecycleObserver) {
      imgRecycleObserver.disconnect();
      imgRecycleObserver = null;
    }
  }

  function cleanupDiscoverSub() {
    if (unsubDiscover) {
      unsubDiscover();
      unsubDiscover = null;
    }
  }

  function cleanupAll() {
    feedGen++;
    disconnectFeedObservers();
    cleanupDiscoverSub();
    if (unmountObserver) {
      unmountObserver.disconnect();
      unmountObserver = null;
    }
  }

  function ensureUnmountObserver() {
    if (unmountObserver || typeof MutationObserver === "undefined") return;
    const mainHost = getScrollRoot();
    if (!mainHost) return;
    unmountObserver = new MutationObserver(() => {
      if (!stage.isConnected) {
        cleanupAll();
      }
    });
    unmountObserver.observe(mainHost, { childList: true });
  }

  function ensureImgRecycleObserver() {
    if (imgRecycleObserver || typeof IntersectionObserver === "undefined") return imgRecycleObserver;
    const scrollRoot = getScrollRoot();
    imgRecycleObserver = new IntersectionObserver((entries) => {
      if (!stage.isConnected) {
        cleanupAll();
        return;
      }
      for (const entry of entries) {
        const img = entry.target;
        const url = img.dataset.src || "";
        if (!url) continue;
        if (entry.isIntersecting) {
          if (!img.getAttribute("src")) {
            img.src = url;
          }
        } else if (img.dataset.sized === "1" && img.getAttribute("src")) {
          // Release far-offscreen decoded bitmap while locked .discover-media aspect-ratio holds exact height.
          img.removeAttribute("src");
        }
      }
    }, { root: scrollRoot, rootMargin: "1400px 0px 1400px 0px" });
    return imgRecycleObserver;
  }

  let renderedDiscoverSig = "";
  let hydratedFromSnap = false;
  let initialFeedSettled = false;

  function isExhausted() {
    return initialFeedSettled && !loadingMore && !loadMoreError && bufferedItems.length === 0 && (!hasMore || nextPage < 2);
  }

  function renderDiscoverFooter() {
    if (!currentFooter) return;
    clear(currentFooter);

    if (loadingMore) {
      if (currentCtaBar) currentCtaBar.hidden = true;
      currentFooter.appendChild(el("div", { class: "discover-feed-status" },
        el("span", { class: "discover-feed-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
        el("span", null, "正在加载更多作品…")
      ));
      return;
    }

    if (loadMoreError) {
      if (currentCtaBar) currentCtaBar.hidden = true;
      currentFooter.appendChild(el("div", { class: "discover-feed-status" },
        el("span", { class: "muted", title: loadMoreError }, "加载更多失败"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void fetchNextDiscoverPage(),
        }, "重试")
      ));
      return;
    }

    if (isExhausted()) {
      currentFooter.appendChild(el("div", { class: "discover-feed-end" },
        el("span", null, `— 已浏览全部 ${shownCount} 条 —`)
      ));
      if (currentCtaSub) {
        currentCtaSub.textContent = `已浏览全部 ${shownCount} 条精选内容，前往官网发现更多作品、画风与社区讨论`;
      }
      if (currentCtaSiteBtn) {
        currentCtaSiteBtn.setAttribute("aria-label", `前往官网发现更多（${siteBase}）`);
      }
      if (currentCtaBar) currentCtaBar.hidden = false;
      return;
    }

    if (currentCtaBar) currentCtaBar.hidden = true;
  }

  function syncSentinelAndFooter() {
    const exhausted = isExhausted();
    if (currentSentinel) {
      currentSentinel.hidden = exhausted;
    }
    if (exhausted && sentinelObserver) {
      sentinelObserver.disconnect();
      sentinelObserver = null;
    }
    renderDiscoverFooter();
  }

  function appendCardsToGrid(items) {
    if (!currentGrid || !items.length) return;
    const recObs = ensureImgRecycleObserver();
    const cards = items.map((item) => discoveryCard(item, siteBase, ctx, { imgRecycleObserver: recObs }));
    currentGrid.append(...cards);
    shownCount += cards.length;
  }

  function scheduleSentinelRecheck() {
    cancelRecheckRaf();
    if (!stage.isConnected || !currentSentinel || currentSentinel.hidden) return;
    if (loadingMore || loadMoreError) return;
    if (bufferedItems.length === 0 && (!initialFeedSettled || !hasMore || nextPage < 2)) return;
    recheckRaf = requestAnimationFrame(() => {
      recheckRaf = requestAnimationFrame(() => {
        recheckRaf = 0;
        if (!stage.isConnected || !currentSentinel || currentSentinel.hidden) return;
        if (loadingMore || loadMoreError) return;
        if (bufferedItems.length === 0 && (!initialFeedSettled || !hasMore || nextPage < 2)) return;
        const scrollRoot = getScrollRoot();
        const rootBottom = scrollRoot
          ? scrollRoot.getBoundingClientRect().bottom
          : (window.innerHeight || document.documentElement.clientHeight || 0);
        if (rootBottom <= 0) return;
        const sentinelRect = currentSentinel.getBoundingClientRect();
        if (sentinelRect.top <= rootBottom + 720) {
          drainOrFetchMore();
        }
      });
    });
  }

  function drainBufferedBatch() {
    if (!currentGrid || !bufferedItems.length) return false;
    const slice = bufferedItems.splice(0, batchSize);
    appendCardsToGrid(slice);
    loadMoreError = "";
    syncSentinelAndFooter();
    scheduleSentinelRecheck();
    return true;
  }

  async function fetchNextDiscoverPage() {
    if (loadingMore || !initialFeedSettled || !hasMore || nextPage < 2) return;
    if (!stage.isConnected || !currentGrid?.isConnected) return;

    const gen = feedGen;
    loadingMore = true;
    loadMoreError = "";
    renderDiscoverFooter();

    let emptyHops = 0;
    let appendedAny = false;
    try {
      while (gen === feedGen && stage.isConnected && hasMore && nextPage >= 2) {
        const reqPage = nextPage;
        const revQuery = currentRev ? `&rev=${encodeURIComponent(currentRev)}` : "";
        const res = await api("GET", `/api/site/discover?page=${reqPage}${revQuery}`);
        if (gen !== feedGen || !stage.isConnected) return;

        if (res?.siteBase) siteBase = res.siteBase;
        currentRev = res?.rev || currentRev;
        const parsedNext = Number(res?.nextPage) || 0;
        const validNext = parsedNext > reqPage ? parsedNext : 0;
        nextPage = validNext;
        hasMore = Boolean(res?.hasMore && validNext >= 2);

        const rawItems = Array.isArray(res?.items) ? res.items : [];
        const fresh = [];
        for (const item of rawItems) {
          const k = itemKey(item);
          if (!seenKeys.has(k)) {
            seenKeys.add(k);
            fresh.push(item);
          }
        }

        if (fresh.length > 0) {
          const immediate = fresh.slice(0, batchSize);
          if (fresh.length > batchSize) {
            bufferedItems.push(...fresh.slice(batchSize));
          }
          appendCardsToGrid(immediate);
          appendedAny = true;
          break;
        }

        if (!hasMore || nextPage < 2) break;
        emptyHops += 1;
        if (emptyHops >= maxEmptyDedupeHops) break;
      }
    } catch (err) {
      if (gen !== feedGen || !stage.isConnected) return;
      loadMoreError = err?.message || "网络异常";
    } finally {
      if (gen === feedGen && stage.isConnected) {
        loadingMore = false;
        syncSentinelAndFooter();
        if (!loadMoreError && appendedAny) {
          scheduleSentinelRecheck();
        }
      }
    }
  }

  function drainOrFetchMore() {
    if (!stage.isConnected || !currentGrid?.isConnected) return;
    if (bufferedItems.length > 0) {
      drainBufferedBatch();
      return;
    }
    if (initialFeedSettled && hasMore && nextPage >= 2 && !loadingMore && !loadMoreError) {
      void fetchNextDiscoverPage();
    }
  }

  function observeSentinel() {
    if (sentinelObserver) {
      sentinelObserver.disconnect();
      sentinelObserver = null;
    }
    if (!currentSentinel || isExhausted()) return;
    if (typeof IntersectionObserver !== "undefined") {
      const scrollRoot = getScrollRoot();
      sentinelObserver = new IntersectionObserver((entries) => {
        if (!stage.isConnected) {
          cleanupAll();
          return;
        }
        if (entries.some((e) => e.isIntersecting)) {
          drainOrFetchMore();
        }
      }, { root: scrollRoot, rootMargin: "0px 0px 720px 0px" });
      sentinelObserver.observe(currentSentinel);
    } else {
      while (bufferedItems.length > 0) {
        drainBufferedBatch();
      }
    }
  }

  function syncFeedMeta(feed, { fromSnap = false } = {}) {
    currentRev = feed?.rev || currentRev;
    const parsedNext = Number(feed?.nextPage) || 0;
    nextPage = parsedNext;
    hasMore = fromSnap
      ? Boolean(feed?.hasMore || (Number(feed?.totalItems) || 0) > (Array.isArray(feed?.items) ? feed.items.length : 0))
      : Boolean(feed?.hasMore && parsedNext >= 2);
  }

  function mergeFeedTail(feed) {
    const nextItems = Array.isArray(feed?.items) ? feed.items : [];
    for (const item of nextItems) {
      const k = itemKey(item);
      if (!seenKeys.has(k)) {
        seenKeys.add(k);
        bufferedItems.push(item);
      }
    }
    syncFeedMeta(feed);
    observeSentinel();
    syncSentinelAndFooter();
    scheduleSentinelRecheck();
  }

  function tryUpgradeCurrentGrid(feed) {
    const nextItems = Array.isArray(feed?.items) ? feed.items : [];
    if (
      !currentGrid ||
      !currentGrid.isConnected ||
      initialPrefix.length === 0 ||
      nextItems.length < initialPrefix.length ||
      feed?.offline
    ) {
      return false;
    }
    for (let i = 0; i < initialPrefix.length; i++) {
      if (
        initialPrefix[i].kind !== nextItems[i].kind ||
        initialPrefix[i].id !== nextItems[i].id ||
        (initialPrefix[i].title || "") !== (nextItems[i].title || "")
      ) {
        return false;
      }
    }
    mergeFeedTail(feed);
    return true;
  }

  function renderDiscoverItems(feed, { fromSnap = false } = {}) {
    const rawItems = Array.isArray(feed?.items) ? feed.items : [];
    feedGen++;
    disconnectFeedObservers();
    clear(stage);

    seenKeys = new Set();
    bufferedItems = [];
    currentRev = "";
    nextPage = 0;
    hasMore = false;
    loadingMore = false;
    loadMoreError = "";
    shownCount = 0;
    initialPrefix = [];

    currentGrid = null;
    currentSentinel = null;
    currentFooter = null;
    currentCtaBar = null;
    currentCtaSub = null;
    currentCtaSiteBtn = null;

    const deduped = [];
    for (const item of rawItems) {
      const k = itemKey(item);
      if (!seenKeys.has(k)) {
        seenKeys.add(k);
        deduped.push(item);
      }
    }

    if (!deduped.length) {
      if (feed?.offline) unavailable();
      else stage.appendChild(el("p", { class: "muted" }, "暂无发现内容。"));
      return;
    }

    initialPrefix = deduped.slice(0, 20).map((it) => ({
      kind: it.kind,
      id: it.id,
      title: it.title || "",
    }));
    bufferedItems = deduped;
    syncFeedMeta(feed, { fromSnap });

    if (feed?.offline) stage.appendChild(el("p", { class: "muted" }, "暂时无法连接网站，正在显示本地缓存。"));

    ensureUnmountObserver();
    currentGrid = masonry({ class: "discover-grid" });
    currentSentinel = el("div", { class: "discover-sentinel", "aria-hidden": "true" });
    currentFooter = el("div", { class: "discover-feed-footer" });

    currentCtaSub = el("p", { class: "discover-cta-sub muted" });
    currentCtaSiteBtn = el("button", {
      type: "button",
      class: "btn btn-primary discover-cta-btn",
      onClick: () => openWebsite(`${siteBase.replace(/\/+$/, "")}/`),
    }, "前往官网发现更多 ↗");
    currentCtaBar = el("div", { class: "discover-cta card", hidden: true },
      el("div", { class: "discover-cta-copy" },
        el("strong", { class: "discover-cta-title" }, "想看更多社区作品与灵感？"),
        currentCtaSub
      ),
      el("div", { class: "discover-cta-actions" },
        el("button", {
          type: "button",
          class: "btn",
          onClick: () => ctx.go("inspirations", { tab: "plaza" }),
        }, "社区灵感广场"),
        currentCtaSiteBtn
      )
    );

    stage.append(currentGrid, currentSentinel, currentFooter, currentCtaBar);
    drainBufferedBatch();
    observeSentinel();
  }

  const initialDiscover = loadHomeSnap().discover;
  if (initialDiscover && Array.isArray(initialDiscover.items) && initialDiscover.items.length) {
    siteBase = initialDiscover.siteBase || siteBase;
    renderedDiscoverSig = discoverSignature(initialDiscover.items);
    hydratedFromSnap = true;
    renderDiscoverItems(initialDiscover, { fromSnap: true });
  }

  async function load({ swr = true } = {}) {
    if (!stage.childElementCount) {
      stage.replaceChildren(el("p", { class: "muted" }, "正在加载发现内容…"));
    }
    try {
      const feed = await api("GET", swr ? "/api/site/discover?swr=1" : "/api/site/discover");
      if (!stage.isConnected) return;
      siteBase = feed.siteBase || siteBase;
      const items = Array.isArray(feed.items) ? feed.items : [];
      const nextSig = discoverSignature(items);
      if (items.length) {
        saveHomeSnap({
          discover: {
            siteBase,
            rev: feed.rev || "",
            page: Number(feed.page) || 1,
            nextPage: Number(feed.nextPage) || 0,
            totalPages: Number(feed.totalPages) || 0,
            totalItems: Number(feed.totalItems) || 0,
            hasMore: Boolean(feed.hasMore),
            items: items.slice(0, 24),
          },
        });
      }

      const wasSnap = hydratedFromSnap;
      hydratedFromSnap = false;
      initialFeedSettled = true;

      const mainScrollTop = document.getElementById("main")?.scrollTop || 0;
      const canRebuildSafely = !renderedDiscoverSig || (mainScrollTop < 220 && shownCount <= batchSize);

      if (wasSnap || !renderedDiscoverSig || nextSig !== renderedDiscoverSig) {
        if (tryUpgradeCurrentGrid(feed)) {
          renderedDiscoverSig = nextSig;
        } else if (canRebuildSafely) {
          renderedDiscoverSig = nextSig;
          renderDiscoverItems(feed);
        } else if (wasSnap && items.length > 0) {
          // User already scrolled before the full initial feed arrived and feed rotated:
          // merge unseen items without wiping the existing DOM (HP-003).
          mergeFeedTail(feed);
          renderedDiscoverSig = nextSig;
        } else if (wasSnap) {
          syncFeedMeta(feed);
          syncSentinelAndFooter();
        }
      } else {
        syncFeedMeta(feed);
        syncSentinelAndFooter();
        scheduleSentinelRecheck();
      }

      cleanupDiscoverSub();
      if (feed.stale) {
        unsubDiscover = onEvent((msg) => {
          if (!stage.isConnected) {
            cleanupAll();
            return;
          }
          if (msg?.type === "discover_updated") {
            cleanupDiscoverSub();
            // Silently swap in fresh discovery items only when user is still near top
            // and has not expanded beyond the initial batch (HP-003, #321, #978).
            if ((document.getElementById("main")?.scrollTop || 0) < 220 && shownCount <= batchSize) {
              void load({ swr: false });
            }
          }
        });
      }
    } catch {
      if (!stage.isConnected) return;
      initialFeedSettled = true;
      if (!renderedDiscoverSig) {
        clear(stage);
        unavailable();
      } else {
        syncSentinelAndFooter();
      }
    }
  }

  void load();
}

const WINDVANE_DEFAULT_VISIBLE = 6;

function splitLeadSnippet(raw) {
  const clean = String(raw || "")
    .replace(/<[^>]*>/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (!clean) return { headline: "", body: "" };
  for (const sep of ["：", ": "]) {
    const idx = clean.indexOf(sep);
    if (idx >= 8 && idx <= 34) {
      const head = clean.slice(0, idx).trim();
      const rest = clean.slice(idx + sep.length).trim();
      if (head && rest.length >= 16) {
        return { headline: head, body: rest };
      }
    }
  }
  return { headline: "", body: clean };
}

function windvaneCardToCandidate(item) {
  if (!item) return null;
  const title = String(item.cleanTitle || item.title || "").trim();
  if (!title) return null;
  const summary = String(item.leadSummary || item.summary || item.subtitle || "").trim();
  const parts = [title];
  if (item.subtitle && item.subtitle !== title) parts.push(String(item.subtitle).trim());
  if (summary && summary !== item.subtitle) parts.push(summary);
  let publishedAt = "";
  if (Number(item.publishedAtMs) > 0) {
    try { publishedAt = new Date(Number(item.publishedAtMs)).toISOString(); } catch {}
  } else if (item.issueDate) {
    publishedAt = `${String(item.issueDate).trim()}T09:00:00+08:00`;
  }
  return {
    id: `windvane:${item.id || title}`,
    sourceType: "windvane",
    platform: "windvane",
    title,
    summary,
    fullText: parts.filter(Boolean).join("\n"),
    authorName: String(item.author || "社区风向标").trim(),
    sourceUrl: String(item.href || "").trim(),
    coverUrl: String(item.image || "").trim(),
    likes: Number(item.likes) || 0,
    views: Number(item.views) || 0,
    comments: Number(item.replyCount) || 0,
    publishedAt,
  };
}

function windvaneRow(item, idx, onPick) {
  const num = item.columnNo || String(idx + 1).padStart(2, "0");
  const isTop = idx < 3;
  const mainTitle = item.cleanTitle || item.title || "未命名专栏";
  const fullTooltip = item.subtitle ? `${mainTitle}：${item.subtitle}` : (item.title || mainTitle);

  const linkEl = el("a", {
    class: "home-briefing-row-link",
    href: item.href,
    target: "_blank",
    rel: "noopener",
    title: fullTooltip,
    onClick: (event) => {
      event.preventDefault();
      openWebsite(item.href);
    },
  },
    el("span", { class: "home-briefing-no" + (isTop ? " is-top" : "") }, num),
    el("span", { class: "home-briefing-row-text" },
      el("span", { class: "home-briefing-row-title" }, mainTitle),
      item.subtitle ? el("span", { class: "home-briefing-row-sub" }, ` · ${item.subtitle}`) : null
    ),
    item.imageCount > 0 ? el("span", { class: "home-briefing-pic" }, `${item.imageCount} 图`) : null,
    el("span", { class: "home-briefing-arrow", "aria-hidden": "true" }, "↗")
  );

  const pickBtn = typeof onPick === "function"
    ? el("button", {
        type: "button",
        class: "home-briefing-row-pick",
        title: "送入选题池，由选题主编评估并一键创作",
        "aria-label": `将「${mainTitle}」送入选题池`,
        onClick: (event) => {
          event.stopPropagation();
          onPick(item);
        },
      }, "入选题池")
    : null;

  return el("div", { class: "home-briefing-row" }, ...[linkEl, pickBtn].filter(Boolean));
}

function mountWindvane(root, initialBase, ctx) {
  let siteBase = initialBase || "https://handraw-style.com";
  let boardHref = `${siteBase.replace(/\/+$/, "")}/forum/?category=windvane`;
  let expanded = false;
  let currentFeed = null;
  let activeTab = "windvane";
  let userPickedTab = false;
  let briefingCtrl = null;

  const dateBadge = el("span", { class: "home-briefing-date", hidden: true });
  const metaText = el("span", { class: "home-briefing-meta muted", hidden: true });
  const offlineBadge = el("span", { class: "home-briefing-offline", hidden: true }, "离线缓存");
  const windvaneMetaWrap = el("span", { class: "home-briefing-meta-group" }, dateBadge, metaText, offlineBadge);

  const personalDateBadge = el("span", { class: "home-briefing-date", hidden: true });
  const personalProfileBadge = el("span", { class: "home-briefing-meta muted", hidden: true });
  const personalMetaWrap = el("span", { class: "home-briefing-meta-group", hidden: true }, personalDateBadge, personalProfileBadge);

  const personalStage = el("div", { class: "home-briefing-personal", hidden: true, "aria-live": "polite" });
  const stage = el("div", { class: "home-briefing-stage", "aria-live": "polite" });

  function hasWindvaneItems(feed) {
    return Boolean(
      feed && (
        (Array.isArray(feed.columns) && feed.columns.length > 0) ||
        (Array.isArray(feed.items) && feed.items.length > 0) ||
        feed.digest
      )
    );
  }

  function sendWindvaneIssueToPool() {
    if (!ctx?.go) return;
    if (hasWindvaneItems(currentFeed)) {
      ctx.go("viral", {
        tab: "editor",
        mode: "filter",
        autoSources: ["windvane"],
        openFilterFold: true,
        replaceQueue: true,
      });
    } else {
      ctx.go("viral", { tab: "editor" });
    }
  }

  function sendWindvaneItemToPool(item) {
    if (!ctx?.go || !item) return;
    if (item.isDigest && Array.isArray(currentFeed?.columns) && currentFeed.columns.length > 0) {
      sendWindvaneIssueToPool();
      return;
    }
    const cand = windvaneCardToCandidate(item);
    if (!cand) return;
    ctx.go("viral", {
      tab: "editor",
      mode: "filter",
      autoSources: ["windvane"],
      candidates: [cand],
      replaceQueue: true,
    });
  }

  const topicEditorBtn = ctx?.go
    ? el("button", {
        type: "button",
        class: "btn btn-sm btn-accent-soft home-briefing-btn",
        title: "将本期每日风向标带入选题决策池，AI 评估角度并一键生成图文/文章/画布",
        onClick: () => sendWindvaneIssueToPool(),
      }, "🎯 入选题池")
    : null;
  const refreshBtn = el("button", {
    type: "button",
    class: "btn btn-sm home-briefing-btn",
    onClick: () => void load({ swr: false, refresh: true }),
  }, "↻ 刷新");
  const moreBtn = el("button", {
    type: "button",
    class: "btn btn-sm home-briefing-btn",
    onClick: () => openWebsite(boardHref),
  }, "论坛阅读 ↗");
  const windvaneActionsWrap = el("div", { class: "home-briefing-actions" },
    ...[topicEditorBtn, refreshBtn, moreBtn].filter(Boolean)
  );

  const personalGenBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary home-briefing-btn",
    onClick: () => briefingCtrl?.generate?.(personalGenBtn),
  }, "✨ 立即生成");
  const personalSettBtn = el("button", {
    type: "button",
    class: "btn btn-sm home-briefing-btn",
    onClick: () => briefingCtrl?.openSettings?.(),
  }, "⚙ 设置");
  const personalFullBtn = ctx?.go
    ? el("button", {
        type: "button",
        class: "btn btn-sm home-briefing-btn",
        onClick: () => ctx.go("viral", { tab: "radar", expandBriefing: true }),
      }, "查看完整简报 →")
    : null;
  const personalActionsWrap = el("div", { class: "home-briefing-actions", hidden: true },
    ...[personalGenBtn, personalSettBtn, personalFullBtn].filter(Boolean)
  );

  const tabPersonalDot = el("span", {
    class: "home-briefing-tab-dot",
    hidden: true,
    "aria-hidden": "true",
  });
  const tabPersonalBtn = el("button", {
    type: "button",
    role: "tab",
    class: "home-briefing-tab",
    "aria-selected": "false",
    onClick: () => applyTab("personal", { byUser: true }),
  }, "我的每日简报", tabPersonalDot);
  const tabWindvaneBtn = el("button", {
    type: "button",
    role: "tab",
    class: "home-briefing-tab is-active",
    "aria-selected": "true",
    onClick: () => applyTab("windvane", { byUser: true }),
  }, "社区风向标");

  const personalHintState = {
    hasRun: false,
    hasLocalSources: false,
    running: false,
  };

  function syncPersonalHintDot(patch = null) {
    if (patch) {
      if ("hasRun" in patch) personalHintState.hasRun = Boolean(patch.hasRun);
      if ("hasLocalSources" in patch) personalHintState.hasLocalSources = Boolean(patch.hasLocalSources);
      if ("running" in patch) personalHintState.running = Boolean(patch.running);
    }
    const showHint = activeTab !== "personal"
      && !personalHintState.hasRun
      && !personalHintState.running
      && personalHintState.hasLocalSources;
    tabPersonalDot.hidden = !showHint;
    if (showHint) {
      tabPersonalBtn.title = "已有本地素材，点击生成你的专属每日简报";
    } else {
      tabPersonalBtn.removeAttribute("title");
    }
  }

  function applyTab(nextTab, { byUser = false } = {}) {
    if (byUser) userPickedTab = true;
    activeTab = nextTab === "personal" ? "personal" : "windvane";
    const isPersonal = activeTab === "personal";
    tabPersonalBtn.classList.toggle("is-active", isPersonal);
    tabPersonalBtn.setAttribute("aria-selected", String(isPersonal));
    tabWindvaneBtn.classList.toggle("is-active", !isPersonal);
    tabWindvaneBtn.setAttribute("aria-selected", String(!isPersonal));
    personalStage.hidden = !isPersonal;
    stage.hidden = isPersonal;
    personalMetaWrap.hidden = !isPersonal;
    windvaneMetaWrap.hidden = isPersonal;
    personalActionsWrap.hidden = !isPersonal;
    windvaneActionsWrap.hidden = isPersonal;
    syncPersonalHintDot();
    if (!isPersonal && typeof refitWindvane === "function") {
      refitWindvane();
    }
  }

  const section = el("section", { class: "home-briefing", "aria-labelledby": "home-windvane-title" },
    el("header", { class: "home-briefing-head" },
      el("div", { class: "home-briefing-brand" },
        el("span", { class: "home-briefing-dot", "aria-hidden": "true" }),
        el("h1", { id: "home-windvane-title", class: "sr-only" }, "每日简报与风向标"),
        el("div", { class: "home-briefing-tabs", role: "tablist", "aria-label": "首页简报切换" },
          tabPersonalBtn,
          tabWindvaneBtn
        ),
        personalMetaWrap,
        windvaneMetaWrap
      ),
      personalActionsWrap,
      windvaneActionsWrap
    ),
    personalStage,
    stage
  );
  root.appendChild(section);

  briefingCtrl = mountBriefingView(personalStage, ctx, {
    variant: "home",
    onSwitchCommunity: () => applyTab("windvane", { byUser: true }),
    onMetaChange: (meta) => {
      personalDateBadge.hidden = !meta?.dateKey;
      personalDateBadge.textContent = meta?.dateKey || "";
      personalProfileBadge.hidden = !meta?.profileLabel;
      personalProfileBadge.textContent = meta?.profileLabel || "";
      personalGenBtn.disabled = Boolean(meta?.running);
      personalGenBtn.textContent = meta?.running ? "生成中…" : "✨ 立即生成";
      syncPersonalHintDot({
        hasRun: Boolean(meta?.hasRun),
        hasLocalSources: Boolean(meta?.hasLocalSources),
        running: Boolean(meta?.running),
      });
    },
    onLoaded: (res) => {
      const hasGeneratedRun = Boolean(res?.run && Array.isArray(res.run.clusters) && res.run.clusters.length > 0);
      syncPersonalHintDot({
        hasRun: hasGeneratedRun,
        hasLocalSources: Boolean(res?.hasLocalSources),
        running: Boolean(res?.runningJob),
      });
      if (userPickedTab || !section.isConnected) return;
      if (hasGeneratedRun) {
        applyTab("personal");
      } else {
        applyTab("windvane");
      }
    },
  });

  let unsubWindvane = null;
  let layoutObserver = null;
  let layoutRaf = 0;
  let refitWindvane = null;
  function cleanupSub() {
    if (unsubWindvane) {
      unsubWindvane();
      unsubWindvane = null;
    }
  }
  function cleanupLayoutObserver() {
    if (layoutRaf) {
      cancelAnimationFrame(layoutRaf);
      layoutRaf = 0;
    }
    if (layoutObserver) {
      layoutObserver.disconnect();
      layoutObserver = null;
    }
  }

  function renderLoadingSkeleton() {
    cleanupLayoutObserver();
    const skelRows = [];
    for (let i = 0; i < WINDVANE_DEFAULT_VISIBLE; i++) {
      skelRows.push(el("div", { class: "home-briefing-skel-row" },
        el("span", { class: "home-briefing-skel-bar is-num" }),
        el("span", { class: "home-briefing-skel-bar is-row" })
      ));
    }
    stage.replaceChildren(el("div", { class: "home-briefing-body is-skeleton" },
      el("div", { class: "home-briefing-lead is-skeleton" },
        el("span", { class: "home-briefing-skel-bar is-kicker" }),
        el("span", { class: "home-briefing-skel-bar is-lead-title" }),
        el("span", { class: "home-briefing-skel-bar" }),
        el("span", { class: "home-briefing-skel-bar" }),
        el("span", { class: "home-briefing-skel-bar is-short" })
      ),
      el("div", { class: "home-briefing-index" }, ...skelRows)
    ));
  }

  function renderBriefing(feed) {
    currentFeed = feed;
    if (topicEditorBtn) {
      topicEditorBtn.textContent = hasWindvaneItems(feed) ? "🎯 本期入选题池" : "🎯 入选题池";
    }
    cleanupSub();
    cleanupLayoutObserver();
    clear(stage);

    const hasDate = Boolean(feed?.issueDate);
    dateBadge.hidden = !hasDate;
    dateBadge.textContent = feed?.issueDate || "";

    const hasMeta = Boolean(feed?.issueMeta);
    metaText.hidden = !hasMeta;
    metaText.textContent = feed?.issueMeta || "";

    offlineBadge.hidden = !feed?.offline;

    let digest = feed?.digest || null;
    let columns = Array.isArray(feed?.columns) ? feed.columns.slice() : [];
    if (!digest && !columns.length && Array.isArray(feed?.items) && feed.items.length) {
      columns = feed.items.slice();
    }

    if (!digest && !columns.length) {
      stage.appendChild(el("div", { class: "home-briefing-empty muted" },
        el("span", null, feed?.offline ? "暂时无法连接论坛，请检查网络或稍后重试。" : "风向标板块暂无帖子。"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => void load({ swr: false, refresh: true }) }, "重试")
      ));
      return;
    }

    // If today has no separate master digest, promote the first column as the lead feature.
    let leadItem = digest;
    let listItems = columns;
    if (!leadItem && listItems.length > 0) {
      leadItem = listItems[0];
      listItems = listItems.slice(1);
    }

    const rawLeadText = leadItem.leadSummary || leadItem.summary || "";
    const splitLead = leadItem.isDigest ? splitLeadSnippet(rawLeadText) : { headline: "", body: rawLeadText };
    const leadTitle = leadItem.isDigest
      ? (splitLead.headline || "今日风向速览")
      : (leadItem.cleanTitle || leadItem.title || "今日头条");
    const leadBody = splitLead.body || rawLeadText;
    const leadKicker = leadItem.isDigest ? "今日总览" : `头条 ${leadItem.columnNo || "01"}`;
    const leadCta = leadItem.isDigest ? "阅读今日总览 ↗" : "阅读全文 ↗";

    const openLead = (event) => {
      event.preventDefault();
      openWebsite(leadItem.href);
    };

    const leadMain = el("a", {
      class: "home-briefing-lead-main",
      href: leadItem.href,
      title: leadItem.title || leadTitle,
      onClick: openLead,
    },
      el("div", { class: "home-briefing-lead-top" },
        el("span", { class: "home-briefing-kicker" }, leadKicker),
        leadItem.createdAt ? el("span", { class: "home-briefing-time" }, leadItem.createdAt) : null
      ),
      el("h2", { class: "home-briefing-lead-title" }, leadTitle),
      leadBody ? el("p", { class: "home-briefing-lead-text" }, leadBody) : null
    );

    // Build adaptive highlight excerpts from today's columns so the left column
    // dynamically scales text density to match the right column height & viewport width.
    const highlightCandidates = listItems
      .filter((col) => (col.summary || col.subtitle || "").trim().length > 0)
      .slice(0, 12);
    const hlItems = highlightCandidates.map((col, idx) => {
      const desc = (col.summary || col.subtitle || "").trim();
      const colTitle = col.cleanTitle || col.title || "";
      return el("a", {
        class: "home-briefing-hl-item",
        href: col.href,
        title: col.title || colTitle,
        onClick: (event) => {
          event.preventDefault();
          openWebsite(col.href);
        },
      },
        el("div", { class: "home-briefing-hl-head" },
          el("span", { class: "home-briefing-hl-no" }, col.columnNo || String(idx + 1).padStart(2, "0")),
          el("span", { class: "home-briefing-hl-title" }, colTitle)
        ),
        desc ? el("p", { class: "home-briefing-hl-desc" }, desc) : null
      );
    });
    const hlLabel = el("div", { class: "home-briefing-hl-label" }, "本期要点摘录");
    const hlWrap = hlItems.length
      ? el("div", { class: "home-briefing-highlights", hidden: true }, hlLabel, ...hlItems)
      : null;

    const statsParts = Array.isArray(feed?.issueStats) ? feed.issueStats.filter(Boolean).slice(0, 3) : [];
    const authorMeta = [leadItem.author || "手绘风社区", ...statsParts].join(" · ");
    const isWholeDigestLead = Boolean(leadItem.isDigest && columns.length > 0);
    const leadTopicBtn = ctx?.go
      ? el("button", {
          type: "button",
          class: "home-briefing-topic-btn",
          title: isWholeDigestLead
            ? "将本期每日风向标带入选题决策池，AI 评估角度并一键生成图文/文章/画布"
            : "将本篇风向标送入选题决策池，由选题主编评估并一键创作",
          onClick: () => sendWindvaneItemToPool(leadItem),
        }, isWholeDigestLead ? "🎯 整期入选题池" : "🎯 送入选题池")
      : null;
    const leadReadMore = el("a", {
      class: "home-briefing-lead-cta",
      href: leadItem.href,
      onClick: openLead,
    }, leadCta);
    const leadFoot = el("div", { class: "home-briefing-lead-foot" },
      el("span", { class: "home-briefing-lead-author muted", title: authorMeta }, authorMeta),
      el("div", { class: "home-briefing-lead-acts" }, ...[leadTopicBtn, leadReadMore].filter(Boolean))
    );

    const leadPane = el("div", { class: "home-briefing-lead" }, leadMain, hlWrap, leadFoot);

    if (!listItems.length) {
      stage.appendChild(el("div", { class: "home-briefing-body is-single" }, leadPane));
      return;
    }

    const visibleItems = expanded ? listItems : listItems.slice(0, WINDVANE_DEFAULT_VISIBLE);
    const hiddenCount = Math.max(0, listItems.length - WINDVANE_DEFAULT_VISIBLE);

    const rowPickHandler = ctx?.go ? sendWindvaneItemToPool : null;
    const listEl = el("div", { class: "home-briefing-list" },
      ...visibleItems.map((item, i) => windvaneRow(item, i, rowPickHandler))
    );

    let toggleBar = null;
    if (hiddenCount > 0) {
      toggleBar = el("div", { class: "home-briefing-more-bar" },
        el("button", {
          type: "button",
          class: "home-briefing-more-btn",
          "aria-expanded": expanded ? "true" : "false",
          onClick: () => {
            expanded = !expanded;
            renderBriefing(currentFeed);
          },
        }, expanded ? `收起其余 ${hiddenCount} 篇 ▴` : `展开今日其余 ${hiddenCount} 篇 ▾`)
      );
    }

    const indexPane = el("div", { class: "home-briefing-index" }, listEl, toggleBar);
    const bodyEl = el("div", { class: "home-briefing-body" }, leadPane, indexPane);
    stage.appendChild(bodyEl);

    if (hlWrap && hlItems.length) {
      const fitHighlights = () => {
        layoutRaf = 0;
        if (!bodyEl.isConnected) {
          cleanupLayoutObserver();
          return;
        }
        const cols = getComputedStyle(bodyEl).gridTemplateColumns.trim().split(/\s+/).filter(Boolean);
        const isSplit = cols.length >= 2;
        hlWrap.classList.remove("is-roomy");

        if (!isSplit) {
          // Stacked single-column layout: keep compact (no extra highlights needed when list is right below).
          hlWrap.hidden = true;
          return;
        }

        // True natural height of the right column (independent of left pane so ResizeObserver never loops).
        const rightNaturalH = listEl.offsetHeight + (toggleBar ? toggleBar.offsetHeight : 0);
        const leadStyle = getComputedStyle(leadPane);
        const padV = (parseFloat(leadStyle.paddingTop) || 0) + (parseFloat(leadStyle.paddingBottom) || 0);
        const fixedH = leadMain.offsetHeight + leadFoot.offsetHeight + padV + 22;
        const availH = rightNaturalH - fixedH;

        if (availH < 64) {
          hlWrap.hidden = true;
          return;
        }

        hlWrap.hidden = false;
        hlItems.forEach((node) => { node.hidden = false; });

        const labelH = hlLabel.offsetHeight + 8;
        let usedH = labelH;
        let shown = 0;
        for (let i = 0; i < hlItems.length; i++) {
          const itemH = hlItems[i].offsetHeight + (shown > 0 ? 8 : 0);
          if (usedH + itemH <= availH + 4) {
            usedH += itemH;
            shown++;
          } else {
            for (let j = i; j < hlItems.length; j++) {
              hlItems[j].hidden = true;
            }
            break;
          }
        }
        if (shown === 0) {
          hlWrap.hidden = true;
          return;
        }
        // If only 1–2 highlights fit and significant vertical slack remains, relax clamp from 2 to 3 lines.
        if (availH - usedH >= 36) {
          hlWrap.classList.add("is-roomy");
          let roomyUsed = labelH;
          for (let i = 0; i < shown; i++) {
            roomyUsed += hlItems[i].offsetHeight + (i > 0 ? 8 : 0);
          }
          if (roomyUsed > availH + 6) {
            hlWrap.classList.remove("is-roomy");
          }
        }
      };

      const scheduleFit = () => {
        if (layoutRaf) return;
        layoutRaf = requestAnimationFrame(fitHighlights);
      };
      refitWindvane = scheduleFit;
      scheduleFit();

      if (typeof ResizeObserver !== "undefined") {
        layoutObserver = new ResizeObserver(scheduleFit);
        layoutObserver.observe(bodyEl);
        layoutObserver.observe(listEl);
      }
    }
  }

  let renderedWindvaneSig = "";
  const initialWindvane = loadHomeSnap().windvane;
  if (initialWindvane && (initialWindvane.digest || (Array.isArray(initialWindvane.columns) && initialWindvane.columns.length) || (Array.isArray(initialWindvane.items) && initialWindvane.items.length))) {
    siteBase = initialWindvane.siteBase || siteBase;
    if (initialWindvane.boardHref) boardHref = initialWindvane.boardHref;
    renderedWindvaneSig = windvaneSignature(initialWindvane);
    renderBriefing(initialWindvane);
  }

  async function load({ swr = true, refresh = false } = {}) {
    if (!stage.childElementCount) renderLoadingSkeleton();
    refreshBtn.disabled = true;
    try {
      const q = refresh ? "?refresh=1" : (swr ? "?swr=1" : "");
      const feed = await api("GET", `/api/site/windvane${q}`);
      if (!stage.isConnected) return;
      siteBase = feed.siteBase || siteBase;
      if (feed.boardHref) boardHref = feed.boardHref;
      const nextSig = windvaneSignature(feed);
      if (feed.digest || (Array.isArray(feed.columns) && feed.columns.length) || (Array.isArray(feed.items) && feed.items.length)) {
        saveHomeSnap({ windvane: feed });
      }
      if (refresh || !renderedWindvaneSig || nextSig !== renderedWindvaneSig) {
        if (refresh || !renderedWindvaneSig || (document.getElementById("main")?.scrollTop || 0) < 220) {
          renderedWindvaneSig = nextSig;
          renderBriefing(feed);
        }
      }
      if (feed.stale) {
        unsubWindvane = onEvent((msg) => {
          if (!stage.isConnected) {
            cleanupSub();
            return;
          }
          if (msg?.type === "windvane_updated" && (document.getElementById("main")?.scrollTop || 0) < 220) {
            cleanupSub();
            void load({ swr: false });
          }
        });
      }
    } catch {
      if (!stage.isConnected) return;
      if (!renderedWindvaneSig) {
        clear(stage);
        stage.appendChild(el("div", { class: "home-briefing-empty muted" },
          el("span", null, "暂时无法加载每日风向标。"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void load({ swr: false, refresh: true }) }, "重试")
        ));
      }
    } finally {
      if (refreshBtn.isConnected) refreshBtn.disabled = false;
    }
  }

  void load();
}

export async function renderHome(container, ctx) {
  const root = el("div");
  container.replaceChildren(root);

  // Instant frame-0 paint from local snapshot (#947) — never block the entire Home screen
  // behind /api/works or /api/settings!
  const snap = loadHomeSnap();
  let initialSiteBase = snap.siteBase || "https://handraw-style.com";
  let cachedWorks = Array.isArray(snap.works) ? snap.works : [];
  let cachedOnboarded = Boolean(snap.onboarded);
  let lastWorksSig = worksSignature(cachedWorks);

  const sizeSwitcher = createCardSizeSwitcher({
    storageKey: "handraw_home_size",
    host: root,
  });

  // Crisp 1-click creation quick-action strip for all users (remains available even after onboarding cards hide, #987).
  const quickActions = [
    { view: "create", icon: "✨", title: "生图工作台", desc: "选画风与图型 · 单图 / 套图直出" },
    { view: "comic", icon: "🎬", title: "有声漫", desc: "小说拆章改写 · 角色定妆与配音成片" },
    { view: "canvas", icon: "🧩", title: "自由画布", desc: "多节点工作流 · 批量分镜与套图" },
    { view: "canvas", params: { openPreset: "wallpaper_suite" }, icon: "🖼️", title: "壁纸五件套", desc: "1K 试样定稿 · 一键出五端壁纸与样机" },
    { view: "article", icon: "📰", title: "写文章", desc: "本地 Markdown · AI 改稿与公众号排版" },
  ];
  const quickStrip = el("section", {
    class: "home-quick-strip",
    "aria-label": "快速开始创作",
    style: {
      display: "grid",
      gridTemplateColumns: "repeat(auto-fit, minmax(210px, 1fr))",
      gap: "10px",
      marginBottom: "14px",
    },
  },
    ...quickActions.map((qa) => el("button", {
      type: "button",
      class: "card home-quick-card",
      style: {
        display: "flex",
        alignItems: "center",
        gap: "10px",
        padding: "10px 14px",
        textAlign: "left",
        cursor: "pointer",
        border: "1px solid var(--line, #e6dccd)",
        background: "var(--card, #fffdf9)",
        borderRadius: "10px",
      },
      onClick: () => ctx.go(qa.view, qa.params),
    },
      el("span", { style: { fontSize: "20px", lineHeight: "1", flexShrink: "0" }, "aria-hidden": "true" }, qa.icon),
      el("span", { class: "col", style: { gap: "2px", minWidth: "0", flex: "1" } },
        el("strong", { style: { fontSize: "13.5px", color: "var(--ink, #231f1b)" } }, qa.title),
        el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, qa.desc)
      ),
      el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" }, "aria-hidden": "true" }, "→")
    ))
  );
  root.appendChild(quickStrip);

  // Optional 3-step onboarding card (hidden immediately once onboarded or works exist).
  const guideHost = el("div");
  root.appendChild(guideHost);
  function renderOnboardGuide(onboarded, recentWorks) {
    if (!guideHost.isConnected) return;
    if (onboarded || recentWorks.length > 0) {
      clear(guideHost);
      return;
    }
    if (guideHost.childElementCount > 0) return;
    const signedIn = isLoggedIn();
    const guide = el("section", { class: "card home-onboard-card" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("strong", null, "✨ 30 秒出第一张手绘图：先看到，再花钱"),
        el("div", { class: "row", style: { gap: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => ctx.go("atlas"),
          }, "逛风格画廊"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              await api("PATCH", "/api/settings", { onboarded: true }, { skipAuthGate: true }).catch(() => {});
              saveHomeSnap({ onboarded: true });
              guide.remove();
            },
          }, "收起引导")
        )
      ),
      el("div", { class: "home-onboard-steps" },
        el("button", {
          type: "button",
          class: "home-onboard-step is-highlight",
          onClick: () => ctx.go("create", {
            style: "FE-061",
            ratio: "3:4",
            directPrompt: false,
            theme: "周末午后晒太阳发呆的橘猫与热茶，留白松弛有生活感",
          }),
        },
          el("span", { class: "home-onboard-num" }, "1"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, "一键试画热门免费画风 · FE-061 →"),
            el("span", { class: "muted" }, "已锁定「当代人文水墨漫画」与示例主题，进工作台点生成即出图")
          )
        ),
        el("button", {
          type: "button",
          class: "home-onboard-step",
          onClick: () => ctx.go("create", {
            style: "FB-008",
            ratio: "3:4",
            directPrompt: false,
            theme: "新手在家做手冲咖啡不翻车的黄金参数与避坑指南",
          }),
        },
          el("span", { class: "home-onboard-num" }, "2"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, "小红书图文卡片 · FB-008 淡彩绘本"),
            el("span", { class: "muted" }, "锁定古典钢笔淡彩画风，支持单图或一次规划多张卡片")
          )
        ),
        el("button", {
          type: "button",
          class: "home-onboard-step",
          onClick: async () => {
            if (!isLoggedIn()) {
              const ok = await openAuthPromptModal({ mode: "welcome", allowByok: true });
              if (!ok) return;
            }
            ctx.go("create", {
              style: "FE-061",
              ratio: "2.35:1",
              directPrompt: false,
              theme: "深夜亮着暖灯的街角独立书店，橘猫趴在木质窗台打盹，公众号横版手绘封面",
            });
          },
        },
          el("span", { class: "home-onboard-num" }, "3"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, signedIn ? "用免费额度生成公众号封面 →" : "免费注册/登录领额度出图 →"),
            el("span", { class: "muted" }, "成品默认保存在本机电脑，主动发布才公开")
          )
        )
      )
    );
    guideHost.appendChild(guide);
  }
  if (snap.onboarded === false && cachedWorks.length === 0) {
    renderOnboardGuide(false, []);
  }

  // Mount editorial community activity strip right above 每日风向标 (#939).
  const activityHost = el("div", { class: "home-activity-host" });
  root.appendChild(activityHost);
  const renderHomeActivity = (act) => {
    if (!activityHost.isConnected) return;
    clear(activityHost);
    const bar = createHomeActivityBanner(act);
    if (bar) activityHost.appendChild(bar);
  };
  const cachedAct = getCachedActiveActivity();
  if (cachedAct) {
    renderHomeActivity(cachedAct);
  }
  void loadSiteActivities({ swr: true }).then((res) => {
    renderHomeActivity(res?.activeActivity || null);
  });

  mountWindvane(root, initialSiteBase, ctx);

  const recentBody = el("div");
  const secRecent = el("section", { style: { marginBottom: "22px" } },
    el("div", { class: "page-head" },
      el("h2", { style: { margin: 0, fontSize: "16px" } }, "最近创作"),
      el("div", { class: "row" },
        sizeSwitcher.el,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("create") }, "生图工作台"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("comic") }, "有声漫"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("article") }, "写文章"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("canvas") }, "自由画布"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("works") }, "全部作品 →")
      )
    ),
    recentBody
  );
  root.appendChild(secRecent);

  function renderRecentWorks(items, { loading = false } = {}) {
    if (!recentBody.isConnected) return;
    const recentWorks = (items || []).filter((run) => (run.images || []).some((i) => i.status === "done" && i.path));
    if (loading && recentWorks.length === 0) {
      recentBody.replaceChildren(el("div", { class: "card muted" }, "正在同步最近创作…"));
      return;
    }
    if (recentWorks.length === 0) {
      recentBody.replaceChildren(el("div", { class: "card muted" }, "还没有本地生图记录。点击「生图工作台」或「风格画廊」挑选一种画风开始第一张创作吧。"));
      return;
    }
    const grid = masonry();
    recentWorks.forEach((run) => {
      const doneImgs = (run.images || []).filter((i) => i.status === "done" && i.path);
      const im = doneImgs[0];
      const primarySrc = im.thumb ? localImg(im.thumb, 480) : localImg(im.path, 480);
      const fallbackSrc = im.thumb && im.path && im.thumb !== im.path ? localImg(im.path, 480) : "";
      let triedFallback = false;
      const thumbImg = el("img", {
        class: "style-thumb",
        src: primarySrc,
        alt: run.title,
        loading: "lazy",
        decoding: "async",
        "data-local-fallback": "1",
      });
      thumbImg.addEventListener("error", () => {
        if (!triedFallback && fallbackSrc) {
          triedFallback = true;
          thumbImg.src = fallbackSrc;
          return;
        }
        const ph = el("div", {
          class: "style-thumb muted",
          style: { display: "grid", placeItems: "center", fontSize: "12px", background: "var(--surface-2)" },
        }, "本地原图已移动或删除");
        thumbImg.replaceWith(ph);
      });
      grid.appendChild(el("div", { class: "style-card", onClick: () => ctx.go("works", { openRun: run.id }) },
        thumbImg,
        el("div", { class: "style-body" },
          el("div", { class: "style-name" }, run.title || "未命名作品"),
          el("div", { class: "muted" }, `${run.modelLabel || run.model} · ${doneImgs.length} 张`)
        )
      ));
    });
    recentBody.replaceChildren(grid);
  }

  renderRecentWorks(cachedWorks, { loading: cachedWorks.length === 0 });
  mountDiscovery(root, initialSiteBase, ctx);
  void mountSlotPanels(root, "home", { view: "home" });

  // Silent parallel revalidation — updates only when data actually changes (#947).
  void api("GET", "/api/works?limit=6&hasImages=1")
    .then((worksRes) => {
      if (!root.isConnected) return;
      const items = (worksRes?.items || []).filter((run) => (run.images || []).some((i) => i.status === "done" && i.path));
      const nextSig = worksSignature(items);
      saveHomeSnap({ works: items.slice(0, 6) });
      if (nextSig !== lastWorksSig || (cachedWorks.length === 0 && items.length === 0)) {
        lastWorksSig = nextSig;
        cachedWorks = items;
        renderRecentWorks(items, { loading: false });
      }
      renderOnboardGuide(cachedOnboarded, items);
    })
    .catch(() => {
      if (root.isConnected && cachedWorks.length === 0) renderRecentWorks([], { loading: false });
    });

  void api("GET", "/api/settings")
    .then((settRes) => {
      if (!root.isConnected) return;
      const onboarded = Boolean(settRes?.settings?.onboarded);
      const siteBase = settRes?.settings?.siteBase || initialSiteBase;
      cachedOnboarded = onboarded;
      saveHomeSnap({ onboarded, siteBase });
      renderOnboardGuide(onboarded, cachedWorks);
    })
    .catch(() => {});
}
