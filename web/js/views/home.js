import { api, bindRemoteImgRetry, clear, el, isLoggedIn, localImg, onEvent, openAuthPromptModal, openURL, remoteThumb, toast } from "../api.js";
import { mountSlotPanels } from "../plugins-host.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { openInspirationRemixModal, openWorkRemixModal } from "./work-remix-modal.js";

const discoveryLabels = { work: "作品", inspiration: "灵感", style: "画风", layout: "图型", topic: "论坛" };

function openWebsite(url) {
  void openURL(url).catch((error) => toast(error.message));
}

function discoveryCard(item, siteBase, ctx) {
  let image;
  let absImageUrl = "";
  if (item.image) {
    const src = new URL(item.image, `${siteBase.replace(/\/+$/, "")}/`);
    if (src.protocol === "https:" || src.protocol === "http:") {
      absImageUrl = src.href;
      const ratio = Math.min(3, Math.max(0.5, Number(item.aspectRatio) || (item.kind === "topic" ? 4 / 3 : 3 / 4)));
      image = bindRemoteImgRetry(el("img", {
        class: "discover-image", src: remoteThumb(src.href, 480), alt: "", loading: "lazy", decoding: "async",
        style: { aspectRatio: `auto ${ratio}` },
      }), { retries: 2, placeholderText: "图片加载失败 · 点击重试" });
    }
  }
  const resource = item.kind === "style" || item.kind === "layout";
  const isInsp = item.kind === "inspiration";
  const rawSummary = item.summary || (isInsp && Array.isArray(item.tags) && item.tags.length ? item.tags.map((t) => `#${t}`).join(" ") : "");
  const summary = rawSummary.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim().slice(0, 110);
  const openCard = (event) => {
    event.preventDefault();
    if (item.kind === "work" && item.id) {
      openWorkRemixModal(item.id, ctx, {
        title: item.title,
        author: item.author,
        href: item.href,
        image: absImageUrl,
        siteBase,
      });
      return;
    }
    if (isInsp && item.id) {
      openInspirationRemixModal(item.id, ctx, {
        title: item.title,
        siteBase,
      });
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
  }, image, el("div", { class: "style-body" },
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
        onClick: () => openInspirationRemixModal(item.id, ctx, {
          title: item.title,
          siteBase,
        }),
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
            const savedFolder = res?.item?.folder;
            toast(savedFolder ? `已收进灵感库「${savedFolder}」` : "已收进灵感库");
          } catch (err) {
            btn.disabled = false;
            toast(err?.message || "收藏失败");
          }
        },
      }, "★ 收藏"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => openWorkRemixModal(item.id, ctx, {
          title: item.title,
          author: item.author,
          href: item.href,
          image: absImageUrl,
          siteBase,
        }),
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
  return el("article", { class: "style-card discover-card discover-" + item.kind }, primary, footer);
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
      el("button", { type: "button", class: "btn btn-sm", onClick: load }, "重试")));
  }

  let io = null;
  let unsubDiscover = null;

  function cleanupObservers() {
    if (io) {
      io.disconnect();
      io = null;
    }
    if (unsubDiscover) {
      unsubDiscover();
      unsubDiscover = null;
    }
  }

  function renderDiscoverItems(feed) {
    cleanupObservers();
    clear(stage);
    if (!feed.items?.length) {
      if (feed.offline) unavailable();
      else stage.appendChild(el("p", { class: "muted" }, "暂无发现内容。"));
      return;
    }
    if (feed.offline) stage.appendChild(el("p", { class: "muted" }, "暂时无法连接网站，正在显示本地缓存。"));
    const grid = masonry({ class: "discover-grid" });
    const sentinel = el("div", { style: { height: "20px" } });
    const allItems = feed.items;
    const batchSize = 16;
    let offset = 0;
    const appendBatch = () => {
      const slice = allItems.slice(offset, offset + batchSize);
      offset += slice.length;
      slice.forEach((item) => grid.appendChild(discoveryCard(item, siteBase, ctx)));
      if (offset >= allItems.length) {
        sentinel.remove();
        if (io) {
          io.disconnect();
          io = null;
        }
      }
    };
    stage.append(grid, sentinel);
    appendBatch();
    if (offset < allItems.length && typeof IntersectionObserver !== "undefined") {
      io = new IntersectionObserver((entries) => {
        if (!stage.isConnected) {
          cleanupObservers();
          return;
        }
        if (entries.some((e) => e.isIntersecting)) appendBatch();
      }, { rootMargin: "320px" });
      io.observe(sentinel);
    } else if (offset < allItems.length) {
      while (offset < allItems.length) appendBatch();
    }
  }

  async function load({ swr = true } = {}) {
    if (!stage.childElementCount) {
      stage.replaceChildren(el("p", { class: "muted" }, "正在加载发现内容…"));
    }
    try {
      const feed = await api("GET", swr ? "/api/site/discover?swr=1" : "/api/site/discover");
      if (!stage.isConnected) return;
      siteBase = feed.siteBase || siteBase;
      renderDiscoverItems(feed);
      if (feed.stale) {
        unsubDiscover = onEvent((msg) => {
          if (!stage.isConnected) {
            cleanupObservers();
            return;
          }
          if (msg?.type === "discover_updated") {
            cleanupObservers();
            // Silently swap in fresh discovery items only when user is still near top
            // so reading/scrolling further down never jumps unexpectedly (#321).
            if ((window.scrollY || 0) < 220) {
              void load({ swr: false });
            }
          }
        });
      }
    } catch {
      if (!stage.isConnected) return;
      clear(stage);
      unavailable();
    }
  }

  void load();
}

function windvaneCard(item, siteBase) {
  let thumbWrap = null;
  if (item.image) {
    try {
      const src = new URL(item.image, `${String(siteBase || "https://handraw-style.com").replace(/\/+$/, "")}/`);
      if (src.protocol === "https:" || src.protocol === "http:") {
        const img = bindRemoteImgRetry(el("img", {
          class: "home-windvane-img",
          src: remoteThumb(src.href, 480),
          alt: "",
          loading: "lazy",
          decoding: "async",
        }), { retries: 2, placeholderText: "图片加载失败 · 点击重试" });
        thumbWrap = el("div", { class: "home-windvane-thumb" },
          img,
          item.imageCount > 1 ? el("span", { class: "home-windvane-img-count" }, `${item.imageCount} 图`) : null
        );
      }
    } catch {}
  }

  const cleanSummary = String(item.summary || "")
    .replace(/<[^>]*>/g, " ")
    .replace(/\s+/g, " ")
    .trim();

  const badges = [];
  if (item.pinned) badges.push(el("span", { class: "home-windvane-tag is-pinned" }, "置顶"));
  else if (item.featured) badges.push(el("span", { class: "home-windvane-tag is-featured" }, "精选"));
  else badges.push(el("span", { class: "home-windvane-tag" }, item.categoryLabel || "风向标"));
  if (item.createdAt) badges.push(el("span", { class: "home-windvane-time" }, item.createdAt));

  const stats = [];
  if (item.likes > 0) stats.push(`♥ ${item.likes}`);
  if (item.replyCount > 0) stats.push(`💬 ${item.replyCount}`);
  if (item.views > 0) stats.push(`${item.views} 浏览`);

  return el("a", {
    class: "card home-windvane-card" + (thumbWrap ? " has-thumb" : " is-text-only"),
    href: item.href,
    onClick: (event) => {
      event.preventDefault();
      openWebsite(item.href);
    },
  },
    thumbWrap,
    el("div", { class: "home-windvane-body" },
      el("div", { class: "home-windvane-meta" }, ...badges),
      el("h3", { class: "home-windvane-card-title", title: item.title }, item.title || "未命名帖子"),
      cleanSummary ? el("p", { class: "home-windvane-summary" }, cleanSummary) : null
    ),
    el("div", { class: "home-windvane-foot" },
      el("span", { class: "home-windvane-author" },
        item.author || "手绘风社区",
        stats.length ? ` · ${stats.join(" · ")}` : ""
      ),
      el("span", { class: "home-windvane-cta" }, "阅读全文 ↗")
    )
  );
}

function mountWindvane(root, initialBase) {
  let siteBase = initialBase || "https://handraw-style.com";
  let boardHref = `${siteBase.replace(/\/+$/, "")}/forum/?category=windvane`;
  const stage = el("div", { "aria-live": "polite" });
  const refreshBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => void load({ swr: false, refresh: true }),
  }, "↻ 刷新");
  const moreBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => openWebsite(boardHref),
  }, "全部风向标 ↗");

  const section = el("section", { class: "home-windvane-section", "aria-labelledby": "home-windvane-title" },
    el("div", { class: "home-windvane-head" },
      el("div", { class: "home-windvane-title-wrap" },
        el("h1", { id: "home-windvane-title", class: "home-hero-title" }, "每日风向标"),
        el("span", { class: "home-windvane-sub muted" }, "论坛 · 风向标最新 8 篇")
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        refreshBtn,
        moreBtn
      )
    ),
    stage
  );
  root.appendChild(section);

  let unsubWindvane = null;
  function cleanupSub() {
    if (unsubWindvane) {
      unsubWindvane();
      unsubWindvane = null;
    }
  }

  function renderLoadingSkeleton() {
    const grid = el("div", { class: "home-windvane-grid" });
    for (let i = 0; i < 8; i++) {
      grid.appendChild(el("div", { class: "card home-windvane-card is-skeleton" },
        el("div", { class: "home-windvane-skel-line is-short" }),
        el("div", { class: "home-windvane-skel-line is-title" }),
        el("div", { class: "home-windvane-skel-line" }),
        el("div", { class: "home-windvane-skel-line" })
      ));
    }
    stage.replaceChildren(grid);
  }

  function renderItems(feed) {
    cleanupSub();
    clear(stage);
    const items = Array.isArray(feed?.items) ? feed.items.slice(0, 8) : [];
    if (!items.length) {
      stage.appendChild(el("div", { class: "card row muted", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
        el("span", null, feed?.offline ? "暂时无法连接论坛，请检查网络或稍后重试。" : "风向标板块暂无帖子。"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => void load({ swr: false, refresh: true }) }, "重试")
      ));
      return;
    }
    if (feed?.offline) {
      stage.appendChild(el("p", { class: "muted", style: { margin: "0 0 8px", fontSize: "12px" } }, "当前离线，正在显示本地缓存的每日风向标。"));
    }
    const grid = el("div", { class: "home-windvane-grid" },
      ...items.map((item) => windvaneCard(item, siteBase))
    );
    stage.appendChild(grid);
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
      renderItems(feed);
      if (feed.stale) {
        unsubWindvane = onEvent((msg) => {
          if (!stage.isConnected) {
            cleanupSub();
            return;
          }
          if (msg?.type === "windvane_updated" && (window.scrollY || 0) < 220) {
            cleanupSub();
            void load({ swr: false });
          }
        });
      }
    } catch {
      if (!stage.isConnected) return;
      clear(stage);
      stage.appendChild(el("div", { class: "card row muted", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
        el("span", null, "暂时无法加载每日风向标帖子。"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => void load({ swr: false, refresh: true }) }, "重试")
      ));
    } finally {
      if (refreshBtn.isConnected) refreshBtn.disabled = false;
    }
  }

  void load();
}

export async function renderHome(container, ctx) {
  const root = el("div");
  container.replaceChildren(root);
  const [worksRes, settRes] = await Promise.all([
    api("GET", "/api/works?limit=6&hasImages=1").catch(() => ({ items: [] })),
    api("GET", "/api/settings").catch(() => ({ settings: {} })),
  ]);

  const sizeSwitcher = createCardSizeSwitcher({
    storageKey: "handraw_home_size",
    host: root,
  });

  mountWindvane(root, settRes.settings?.siteBase);

  // Recent works (only completed works with real images, #80)
  const recentWorks = (worksRes.items || []).filter((run) => (run.images || []).some((i) => i.status === "done" && i.path));

  // Interactive 3-step activation guide for first-time / zero-work creators (#376)
  if (!settRes.settings?.onboarded && recentWorks.length === 0) {
    const signedIn = isLoggedIn();
    const guide = el("section", { class: "card home-onboard-card" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("strong", null, "✨ 30 秒出第一张手绘图：先看到，再花钱"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            await api("PATCH", "/api/settings", { onboarded: true }, { skipAuthGate: true }).catch(() => {});
            guide.remove();
          },
        }, "收起引导")
      ),
      el("div", { class: "home-onboard-steps" },
        el("button", {
          type: "button",
          class: "home-onboard-step",
          onClick: () => ctx.go("atlas"),
        },
          el("span", { class: "home-onboard-num" }, "1"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, "挑一个手绘画风"),
            el("span", { class: "muted" }, "370+ 官方画风本地秒翻，先看示例再选")
          )
        ),
        el("button", {
          type: "button",
          class: "home-onboard-step",
          onClick: () => ctx.go("create", { ratio: "3:4", theme: "新手在家做手冲咖啡不翻车的黄金参数与避坑指南" }),
        },
          el("span", { class: "home-onboard-num" }, "2"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, "打开生图工作台试填主题"),
            el("span", { class: "muted" }, "支持单图或一次规划小红书多张卡片")
          )
        ),
        el("button", {
          type: "button",
          class: "home-onboard-step is-highlight",
          onClick: async () => {
            if (!isLoggedIn()) {
              const ok = await openAuthPromptModal({ mode: "welcome", allowByok: true });
              if (!ok) return;
            }
            ctx.go("create", { ratio: "2.35:1", theme: "深夜亮着暖灯的街角独立书店，橘猫趴在木质窗台打盹，公众号横版手绘封面" });
          },
        },
          el("span", { class: "home-onboard-num" }, "3"),
          el("div", { class: "col", style: { gap: "1px", textAlign: "left" } },
            el("strong", null, signedIn ? "用免费额度生成首图 →" : "免费注册/登录领额度出图 →"),
            el("span", { class: "muted" }, "成品默认保存在本机电脑，主动发布才公开")
          )
        )
      )
    );
    root.appendChild(guide);
  }
  const secRecent = el("section", { style: { marginBottom: "22px" } },
    el("div", { class: "page-head" },
      el("h2", { style: { margin: 0, fontSize: "16px" } }, "最近创作"),
      el("div", { class: "row" },
        sizeSwitcher.el,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("create") }, "生图工作台"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("article") }, "文章配图"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("canvas") }, "自由画布"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("works") }, "全部作品 →")
      )
    )
  );
  if (recentWorks.length === 0) {
    secRecent.appendChild(el("div", { class: "card muted" }, "还没有本地生图记录。点击「生图工作台」或「风格画廊」挑选一种画风开始第一张创作吧。"));
  } else {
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
    secRecent.appendChild(grid);
  }
  root.appendChild(secRecent);

  if (!root.isConnected) return;
  mountDiscovery(root, settRes.settings?.siteBase, ctx);
  await mountSlotPanels(root, "home", { view: "home" });
}
