import { api, armUpdateRestartGuard, bindIntentPrefetch, clear, clearSuspendedModal, closeModal, configureAuthGateHooks, configureModalNavBridge, connectEvents, copyText, disconnectEvents, el, getCachedApi, getToken, inkFeedback, installDialogLightDismiss, invalidateApiCache, isAuthCanceledError, isLoggedIn, isMainModalOpen, money, onEvent, openAuthPromptModal, openURL, prefetchApi, remoteThumb, reportClientError, restoreSuspendedModal, setColorScheme, setToken, showLogsModal, showModal, suspendActiveModalToMemory, toast } from "./api.js";
import {
  BALANCE_UPDATED_EVENT,
  clearPendingExternalWalletReturn,
  economySyncHint,
  formatEconomyPillText,
  formatExpiringQuotaText,
  formatYuanMicros,
  hasPendingExternalWalletReturn,
  notifyBalanceUpdated,
  openWallet,
  parseEconomy,
} from "./economy.js";
import { openAutoPublishOnboardingDialog, startAutoShareTopbarSync } from "./autoshare.js";
import { initPalette } from "./palette.js";
import { fallbackPluginIcon } from "./plugin-icons.js";
import { mountPluginFrame } from "./plugins-host.js";
import { openPrivacyConsentDialog } from "./consent.js";
import { clearCachedActiveActivity, formatActivityRewardHook, getCachedActiveActivity, loadSiteActivities, openActivitySubmitModal } from "./activity-submit.js";

const stylesheetPromises = new Map();
const stylesheetLoaded = new Set();

// Route-scoped stylesheets verified via JS/class audit (#959).
// app.css remains eager in index.html; these load before commitPane() to avoid FOUC.
const VIEW_STYLESHEETS = {
  "asset-kits": ["/css/comic-sound.css"],
  viral: ["/css/viral-browse.css", "/css/topic-editor.css", "/css/distill-studio.css"],
  distill: ["/css/topic-editor.css", "/css/distill-studio.css"],
  remix: ["/css/remix.css", "/css/topic-editor.css"],
  comic: [
    "/css/studio.css",
    "/css/chapter-movie.css",
    "/css/comic-sound.css",
    "/css/novel-video.css",
  ],
  article: [
    "/css/chapter-movie.css",
    "/css/topic-editor.css",
    "/css/distill-studio.css",
    "/css/agent-panel.css",
  ],
  canvas: ["/css/chapter-movie.css", "/css/novel-video.css", "/css/agent-panel.css"],
  wallpaper: ["/css/wallpaper-suite.css"],
  works: ["/css/topic-editor.css", "/css/agent-panel.css"],
  plugins: ["/css/agent-panel.css"],
};

// Shared modal / cross-view stylesheets prefetched during idle time after window.load:
// - remix.css contains .hm-vision-tag/.hm-vision-warn used by skills-ui.js
// - agent-panel.css & help-center.css power the topbar/F1 Help Center modal
const GLOBAL_IDLE_STYLESHEETS = [
  "/css/remix.css",
  "/css/agent-panel.css",
  "/css/help-center.css",
];

export function ensureStylesheet(href) {
  const url = String(href || "").trim();
  if (!url) return Promise.resolve(false);
  if (stylesheetLoaded.has(url)) return Promise.resolve(true);
  const inflight = stylesheetPromises.get(url);
  if (inflight) return inflight;

  let absUrl = url;
  try {
    absUrl = new URL(url, location.origin).href;
  } catch {}

  const links = document.querySelectorAll('link[rel="stylesheet"]');
  let existingLink = null;
  for (let i = 0; i < links.length; i++) {
    const ln = links[i];
    if (ln.getAttribute("media") === "print") continue;
    if (ln.getAttribute("href") === url || ln.href === absUrl) {
      existingLink = ln;
      break;
    }
  }

  const p = new Promise((resolve) => {
    const link = existingLink || document.createElement("link");
    if (existingLink && existingLink.sheet) {
      stylesheetLoaded.add(url);
      resolve(true);
      return;
    }
    let done = false;
    const finish = (ok) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      link.removeEventListener("load", onLoad);
      link.removeEventListener("error", onErr);
      if (ok) {
        stylesheetLoaded.add(url);
      } else {
        // Never cache transient errors permanently so later navigations can retry.
        if (!existingLink) {
          try { link.remove(); } catch {}
        }
        stylesheetPromises.delete(url);
      }
      resolve(ok);
    };
    const onLoad = () => finish(true);
    const onErr = () => finish(false);
    const timer = setTimeout(() => finish(Boolean(link.sheet)), 8000);
    link.addEventListener("load", onLoad, { once: true });
    link.addEventListener("error", onErr, { once: true });
    if (!existingLink) {
      link.rel = "stylesheet";
      link.href = url;
      document.head.appendChild(link);
    }
  });
  if (stylesheetLoaded.has(url)) {
    return Promise.resolve(true);
  }
  stylesheetPromises.set(url, p);
  return p;
}

function ensureStylesheetsForView(viewId) {
  const list = VIEW_STYLESHEETS[String(viewId || "")];
  if (!list || !list.length) return Promise.resolve();
  return Promise.all(list.map((href) => ensureStylesheet(href))).then(() => undefined);
}

let globalCssPrefetchScheduled = false;
function scheduleGlobalStylesheetPrefetch() {
  if (globalCssPrefetchScheduled) return;
  globalCssPrefetchScheduled = true;
  const runIdle = () => {
    const loadAll = () => {
      for (let i = 0; i < GLOBAL_IDLE_STYLESHEETS.length; i++) {
        void ensureStylesheet(GLOBAL_IDLE_STYLESHEETS[i]);
      }
    };
    if (typeof requestIdleCallback === "function") {
      requestIdleCallback(loadAll, { timeout: 2500 });
    } else {
      setTimeout(loadAll, 800);
    }
  };
  if (document.readyState === "complete") {
    runIdle();
  } else {
    window.addEventListener("load", runIdle, { once: true });
  }
}

window.__handrawEnsureCSS = ensureStylesheet;

function lazyView(loader, exportName) {
  let cachedFn = null;
  let loadPromise = null;
  const ensure = () => {
    if (cachedFn) return Promise.resolve(cachedFn);
    if (!loadPromise) {
      loadPromise = loader()
        .then((mod) => {
          const fn = mod?.[exportName];
          if (typeof fn !== "function") {
            throw new Error(`视图模块 ${exportName} 未就绪`);
          }
          cachedFn = fn;
          return fn;
        })
        .catch((err) => {
          loadPromise = null;
          throw err;
        });
    }
    return loadPromise;
  };
  const runner = async (pane, ctx, params) => {
    const fn = await ensure();
    return fn(pane, ctx, params);
  };
  runner.preload = () => ensure().catch(() => null);
  return runner;
}

const VIEWS = {
  home: lazyView(() => import("./views/home.js"), "renderHome"),
  "asset-kits": lazyView(() => import("./views/asset-kits.js"), "renderAssetKits"),
  atlas: lazyView(() => import("./views/atlas.js"), "renderAtlas"),
  create: lazyView(() => import("./views/studio.js"), "renderStudio"),
  comic: lazyView(() => import("./views/comic-studio.js"), "renderComic"),
  remix: lazyView(() => import("./views/remix.js"), "renderRemix"),
  article: lazyView(() => import("./views/article.js"), "renderArticle"),
  canvas: lazyView(() => import("./views/canvas.js"), "renderCanvas"),
  wallpaper: lazyView(() => import("./views/wallpaper-suite.js"), "renderWallpaperSuite"),
  works: lazyView(() => import("./views/works.js"), "renderWorks"),
  inspirations: lazyView(() => import("./views/inspirations.js"), "renderInspirations"),
  viral: lazyView(() => import("./views/viral.js"), "renderViral"),
  distill: lazyView(() => import("./views/distill-studio.js"), "renderDistillStudio"),
  plugins: lazyView(() => import("./views/plugins.js"), "renderPlugins"),
  settings: lazyView(() => import("./views/settings.js"), "renderSettings"),
};

// Predictive view prefetching (#469): preloads JS module + exact primary GETs.
const NAV_TRANSITIONS_KEY = "handraw_nav_transitions_v1";
const DEFAULT_NEXT_VIEWS = {
  home: ["create", "comic"],
  create: ["works", "atlas"],
  comic: ["canvas", "asset-kits"],
  remix: ["create", "atlas"],
  atlas: ["create", "works"],
  works: ["create", "inspirations"],
  inspirations: ["create", "viral"],
  viral: ["article", "distill"],
  distill: ["article", "viral"],
  canvas: ["works", "comic"],
  wallpaper: ["works", "canvas"],
  article: ["works", "create"],
  plugins: ["atlas", "settings"],
  settings: ["home", "create"],
};
const prefetchedViewAt = new Map();
const VIEW_PREFETCH_COOLDOWN_MS = 12000;
let idlePredictTimer = null;
let idlePredictHandle = null;

function readNavTransitions() {
  try {
    const raw = JSON.parse(localStorage.getItem(NAV_TRANSITIONS_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function recordNavTransition(fromView, toView) {
  if (!fromView || !toView || fromView === toView) return;
  if (!VIEWS[fromView] || !VIEWS[toView]) return;
  try {
    const map = readNavTransitions();
    const row = (map[fromView] && typeof map[fromView] === "object") ? { ...map[fromView] } : {};
    row[toView] = (Number(row[toView]) || 0) + 1;
    const total = Object.values(row).reduce((sum, n) => sum + (Number(n) || 0), 0);
    if (total > 200) {
      for (const k of Object.keys(row)) {
        row[k] = Math.max(1, Math.floor((Number(row[k]) || 0) / 2));
      }
    }
    map[fromView] = row;
    localStorage.setItem(NAV_TRANSITIONS_KEY, JSON.stringify(map));
  } catch {}
}

function predictNextViews(fromView, maxCount = 2) {
  const out = [];
  const pushUnique = (v) => {
    if (!v || v === fromView || !VIEWS[v] || out.includes(v)) return;
    out.push(v);
  };
  const map = readNavTransitions();
  const row = map[fromView];
  if (row && typeof row === "object") {
    Object.entries(row)
      .sort((a, b) => (Number(b[1]) || 0) - (Number(a[1]) || 0))
      .forEach(([v]) => {
        if (out.length < maxCount) pushUnique(v);
      });
  }
  const fallbacks = DEFAULT_NEXT_VIEWS[fromView] || ["create", "atlas"];
  for (const v of fallbacks) {
    if (out.length >= maxCount) break;
    pushUnique(v);
  }
  return out;
}

function getViewPrefetchURLs(viewId) {
  const mirror = getCachedApi("/api/settings")?.settings?.preferredMarketMirror === "github" ? "github" : "atomgit";
  const specs = {
    home: {
      public: ["/api/works?limit=6&hasImages=1", "/api/settings", "/api/site/discover?swr=1", "/api/site/windvane?swr=1", "/api/site/activities?swr=1"],
    },
    create: {
      public: ["/api/models", "/api/resources/summary", "/api/resources/styles", "/api/resources/layouts", "/api/resources/colors", "/api/resources/tones", "/api/mine/recipes", "/api/mine/assets", "/api/mine/asset-categories", "/api/resources/assets", "/api/galleries", "/api/settings"],
    },
    comic: {
      public: ["/api/novel-studio/projects", "/api/asset-kits", "/api/article/novel/books?studio=1", "/api/models", "/api/resources/styles"],
    },
    canvas: {
      public: ["/api/docs/canvas", "/api/docs/template", "/api/models", "/api/mine/recipes", "/api/mine/assets", "/api/mine/asset-categories", "/api/resources/assets", "/api/galleries", "/api/resources/styles", "/api/resources/layouts", "/api/resources/colors", "/api/resources/tones", "/api/works?mode=canvas&limit=12"],
    },
    wallpaper: {
      public: ["/api/models", "/api/resources/styles", "/api/docs/wallpaper_suite", "/api/docs/wallpaper_template"],
    },
    article: {
      public: ["/api/docs/article", "/api/models", "/api/skills", "/api/resources/styles", "/api/resources/layouts", "/api/resources/colors", "/api/resources/tones"],
    },
    atlas: {
      public: ["/api/resources/summary", "/api/galleries", "/api/resources/styles", "/api/resources/layouts", "/api/mine/styles", "/api/mine/layouts"],
    },
    works: {
      public: ["/api/works?q=&mode=&starred=&published=&collectionId=&tag=&style=&model=&outcome=&days=&month=&sort=newest&hasImages=1&limit=48&offset=0"],
      auth: ["/api/site/history", "/api/site/collections?bucket=all&limit=36&offset=0"],
    },
    inspirations: {
      public: ["/api/inspirations", "/api/site/inspirations?limit=24&offset=0&sort=latest"],
      auth: ["/api/site/creator-earnings"],
    },
    viral: {
      public: ["/api/viral", "/api/viral/sources"],
    },
    plugins: {
      public: ["/api/plugins", "/api/skills", "/api/settings", `/api/plugins/market?mirror=${mirror}`],
    },
    settings: {
      public: ["/api/settings", "/api/models", "/api/harnesses", "/api/skills"],
      auth: ["/api/account/balance"],
    },
  };
  const spec = specs[viewId];
  if (!spec) return [];
  const urls = [...(spec.public || [])];
  if (isLoggedIn() && spec.auth?.length) {
    urls.push(...spec.auth);
  }
  return urls;
}

let galleryWarmTimer;
function scheduleGalleryWarmup(delay = 0) {
  clearTimeout(galleryWarmTimer);
  galleryWarmTimer = setTimeout(() => {
    void import("./views/studio-gallery.js").then(m => m.warmStudioGallery()).catch(() => {});
  }, delay);
}

function prefetchView(viewId, { force = false } = {}) {
  const id = String(viewId || "");
  const viewFn = VIEWS[id];
  if (!viewFn) return;
  if (typeof viewFn.preload === "function") {
    void viewFn.preload();
  }
  void ensureStylesheetsForView(id);
  const now = Date.now();
  if (!force && now - (prefetchedViewAt.get(id) || 0) < VIEW_PREFETCH_COOLDOWN_MS) {
    return;
  }
  prefetchedViewAt.set(id, now);
  for (const url of getViewPrefetchURLs(id)) {
    void prefetchApi(url);
  }
}

function schedulePredictedNextPrefetch(settledView) {
  clearTimeout(idlePredictTimer);
  idlePredictTimer = null;
  if (idlePredictHandle !== null && typeof cancelIdleCallback === "function") {
    try { cancelIdleCallback(idlePredictHandle); } catch {}
    idlePredictHandle = null;
  }
  if (!VIEWS[settledView]) return;
  idlePredictTimer = setTimeout(() => {
    idlePredictTimer = null;
    const run = () => {
      idlePredictHandle = null;
      if (document.visibilityState === "hidden") return;
      const targets = predictNextViews(settledView, 2);
      for (const nextId of targets) {
        prefetchView(nextId);
      }
    };
    if (typeof requestIdleCallback === "function") {
      idlePredictHandle = requestIdleCallback(run, { timeout: 2500 });
    } else {
      run();
    }
  }, 1200);
}

const CORE_NAV = [
  { id: "home", ico: "🏠", label: "首页", group: "create" },
  { id: "create", ico: "✨", label: "生图", group: "create" },
  { id: "comic", ico: "🎬", label: "有声漫", group: "create" },
  { id: "canvas", ico: "🧩", label: "画布", plugin: "canvas", group: "create" },
  { id: "article", ico: "📰", label: "文章", plugin: "article", group: "create" },
  { id: "asset-kits", ico: "📦", label: "资产库", group: "assets" },
  { id: "works", ico: "/img/works-icon.png", label: "作品", group: "assets" },
  { id: "inspirations", ico: "💡", label: "灵感库", group: "assets" },
  { id: "viral", ico: "🔥", label: "爆款", group: "assets" },
  { id: "distill", ico: "⚗️", label: "蒸馏", group: "assets" },
  { id: "plugins", ico: "🔌", label: "插件", group: "ext" },
];

const NAV_GROUPS = [
  { id: "create", label: "创作" },
  { id: "assets", label: "资产" },
  { id: "ext", label: "扩展" },
];

let currentView = "home";
let currentParams = {};
let lastFocusRefresh = 0;

function installGlobalErrorHandlers() {
  if (window.__handrawErrHooked) return;
  window.__handrawErrHooked = true;
  const shortLoc = (src, line, col) => {
    const s = String(src || "").replace(/^https?:\/\/[^/]+/, "").split("?")[0];
    return line ? `${s}:${line}${col ? ":" + col : ""}` : s;
  };
  window.addEventListener("error", (ev) => {
    if (!ev || ev.target !== window) return;
    const msg = String(ev.message || ev.error?.message || "Uncaught error");
    // Browser-spec benign layout notifications fired when a ResizeObserver
    // callback cannot deliver all observations within a single animation frame (#592).
    if (
      msg.includes("ResizeObserver loop completed with undelivered notifications") ||
      msg.includes("ResizeObserver loop limit exceeded")
    ) {
      return;
    }
    reportClientError({
      category: "js_error",
      severity: "error",
      route: `#${currentView || "home"}`,
      location: shortLoc(ev.filename, ev.lineno, ev.colno),
      message: msg,
      stack: ev.error?.stack || "",
    });
  });
  // Universal Broken-Image Safety Net (#910): rescues any <img> without an explicit
  // handler across all 240+ UI sites so users never see raw browser broken-image icons.
  const stripImgRetryQuery = (rawUrl) => {
    try {
      const u = new URL(rawUrl, location.origin);
      u.searchParams.delete("_ir");
      u.searchParams.delete("_r");
      return u.origin === location.origin ? (u.pathname + u.search) : u.href;
    } catch {
      return String(rawUrl || "")
        .replace(/([?&])_i?r=[^&]*(&?)/g, (_, p1, p2) => (p2 ? p1 : ""))
        .replace(/[?&]$/, "");
    }
  };

  const withImgRetryQuery = (baseUrl, tagVal) => {
    const sep = baseUrl.includes("?") ? "&" : "?";
    return `${baseUrl}${sep}_ir=${encodeURIComponent(`${tagVal}_${Date.now()}`)}`;
  };

  const isCompactOrAvatarImg = (img) => {
    const cls = String(img.className || "").toLowerCase();
    if (/\b(?:ava|avatar|mini|chip|icon|badge)\b|-(?:ava|avatar|mini|chip|icon)\b/.test(cls)) {
      return true;
    }
    const attrW = parseInt(img.style.width || img.getAttribute("width") || "0", 10);
    const attrH = parseInt(img.style.height || img.getAttribute("height") || "0", 10);
    if ((attrW > 0 && attrW <= 56) || (attrH > 0 && attrH <= 56)) return true;
    try {
      const r = img.getBoundingClientRect();
      if ((r.width > 0 && r.width <= 56) || (r.height > 0 && r.height <= 56)) return true;
    } catch {}
    return false;
  };

  const copySizingStyleForFallback = (img) => ({
    aspectRatio: img.style.aspectRatio || "",
    width: img.style.width || "",
    height: img.style.height || "",
    maxHeight: img.style.maxHeight || "",
    borderRadius: img.style.borderRadius || "",
  });

  const rescueUnhandledBrokenImage = (img, rawSrc, parsedUrl) => {
    if (!img || !img.isConnected) return { handled: true, shouldReport: false };
    // Skip images already governed by bindRemoteImgRetry, bindLocalImgFallback, or custom onError
    if (
      img._remoteRetryBound ||
      img._localFallbackBound ||
      img.dataset.imgResilient === "1" ||
      img.dataset.localFallback === "1" ||
      typeof img.onerror === "function"
    ) {
      return { handled: true, shouldReport: false };
    }
    if (img.dataset.hdFallbackState === "terminal") {
      return { handled: true, shouldReport: false };
    }

    const pathname = parsedUrl ? parsedUrl.pathname : "";
    const host = parsedUrl ? (parsedUrl.hostname || "").toLowerCase() : "";
    const sameOrigin = Boolean(parsedUrl && parsedUrl.origin === location.origin);

    const isSocialCover =
      (sameOrigin && pathname === "/api/viral/cover") ||
      (!sameOrigin && /(?:xhscdn\.|rednotecdn\.|douyinpic\.|qpic\.cn|hdslb\.com|twimg\.com|weiboimg\.|sinaimg\.)/.test(host));

    const isRetryableRemote =
      (sameOrigin && (
        pathname === "/files/remote" ||
        pathname.startsWith("/files/pack/") ||
        pathname.startsWith("/api/galleries/") ||
        pathname.startsWith("/api/prompt-packs/") ||
        pathname.startsWith("/api/site/")
      )) ||
      (!sameOrigin && (host === "handraw-style.com" || host.endsWith(".handraw-style.com")));

    // 1) Retryable official/remote media: up to 2 jittered retries (1.4s, 4.2s) before fallback
    if (isRetryableRemote && navigator.onLine !== false) {
      const baseSrc = stripImgRetryQuery(img.dataset.hdBaseSrc || rawSrc);
      img.dataset.hdBaseSrc = baseSrc;
      if (!img._hdLoadResetBound) {
        img._hdLoadResetBound = true;
        img.addEventListener("load", () => {
          img.dataset.hdRetryCount = "0";
          img.dataset.hdFallbackState = "";
          img.classList.remove("is-img-broken-hidden");
        });
      }
      const tries = Number(img.dataset.hdRetryCount || "0") || 0;
      if (tries < 2) {
        const nextTry = tries + 1;
        img.dataset.hdRetryCount = String(nextTry);
        img.dataset.hdFallbackState = "retrying";
        const baseDelay = nextTry === 1 ? 1400 : 4200;
        const delay = Math.max(500, baseDelay + Math.round((Math.random() * 2 - 1) * 260));
        clearTimeout(img._hdRetryTimer);
        img._hdRetryTimer = setTimeout(() => {
          img._hdRetryTimer = null;
          if (!img.isConnected) return;
          img.src = withImgRetryQuery(baseSrc, nextTry);
        }, delay);
        return { handled: true, shouldReport: false };
      }

      // Retries exhausted -> terminal placeholder with 1-click manual retry
      img.dataset.hdFallbackState = "terminal";
      if (isCompactOrAvatarImg(img)) {
        img.classList.add("is-img-broken-hidden");
        return { handled: true, shouldReport: true };
      }
      const ph = el("button", {
        type: "button",
        class: `${img.className || ""} hd-img-fallback is-remote`.trim(),
        style: copySizingStyleForFallback(img),
        title: "点击重新加载图片",
        onClick: (ev) => {
          ev.preventDefault();
          ev.stopPropagation();
          img.dataset.hdRetryCount = "0";
          img.dataset.hdFallbackState = "";
          img.src = withImgRetryQuery(baseSrc, "manual");
          ph.replaceWith(img);
        },
      },
        el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🖼"),
        el("span", { class: "hd-img-fallback-txt" }, "图片暂未加载"),
        el("span", { class: "hd-img-fallback-retry" }, "点此重试")
      );
      img.replaceWith(ph);
      return { handled: true, shouldReport: true };
    }

    // 2) Social CDN covers: never retry-spam expired 403/404 links; degrade immediately
    if (isSocialCover) {
      img.dataset.hdFallbackState = "terminal";
      if (isCompactOrAvatarImg(img)) {
        img.classList.add("is-img-broken-hidden");
        return { handled: true, shouldReport: false };
      }
      const altTitle = String(img.getAttribute("alt") || "").trim();
      const ph = el("div", {
        class: `${img.className || ""} hd-img-fallback is-social`.trim(),
        style: copySizingStyleForFallback(img),
      },
        el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "📰"),
        el("span", { class: "hd-img-fallback-txt" }, altTitle ? altTitle.slice(0, 36) : "原帖封面已失效")
      );
      img.replaceWith(ph);
      return { handled: true, shouldReport: false };
    }

    // 3) Local files (/files/local, /api/file) or other broken images: calm missing-file placeholder
    img.dataset.hdFallbackState = "terminal";
    if (isCompactOrAvatarImg(img)) {
      img.classList.add("is-img-broken-hidden");
      return { handled: true, shouldReport: false };
    }
    const isLocalPath = sameOrigin && (pathname === "/files/local" || pathname.startsWith("/api/file") || pathname.startsWith("/api/works/"));
    const ph = el("div", {
      class: `${img.className || ""} hd-img-fallback is-local`.trim(),
      style: copySizingStyleForFallback(img),
    },
      el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🗂"),
      el("span", { class: "hd-img-fallback-txt" }, isLocalPath ? "图片文件已移动或删除" : "图片暂不可用")
    );
    img.replaceWith(ph);
    return { handled: true, shouldReport: !isLocalPath };
  };

  // Capture-phase resource error listener for broken <img>/<video>/<script>/<link>.
  // Resource error events do not bubble, so capture=true is required; only safe
  // route prefixes and host-only domains are ever reported (zero local paths/queries) (#194, #910).
  window.addEventListener("error", (ev) => {
    const tgt = ev?.target;
    if (!tgt || tgt === window || !(tgt instanceof Element)) return;
    const tag = (tgt.tagName || "").toUpperCase();
    if (tag !== "IMG" && tag !== "VIDEO" && tag !== "SCRIPT" && tag !== "LINK") return;
    if (tag === "IMG" && !tgt.isConnected) return;
    const rawSrc = String(tgt.currentSrc || tgt.getAttribute("src") || tgt.getAttribute("href") || "").trim();
    if (
      !rawSrc ||
      rawSrc.startsWith("data:") ||
      rawSrc.startsWith("blob:") ||
      rawSrc.endsWith("/img/logo.svg") ||
      rawSrc.endsWith("/img/logo-sm.svg")
    ) {
      return;
    }

    let parsedUrl = null;
    let route = "external_media";
    let domain = "";
    try {
      const u = new URL(rawSrc, location.origin);
      parsedUrl = u;
      if (u.origin === location.origin) {
        if (u.pathname === "/files/remote") {
          route = "/files/remote";
          const inner = (u.searchParams.get("url") || "").trim();
          if (inner.startsWith("/")) {
            domain = "handraw-style.com";
          } else {
            try { domain = new URL(inner, location.origin).hostname.toLowerCase(); } catch { domain = "remote"; }
          }
        } else if (u.pathname.startsWith("/files/pack/")) {
          // Pack paths are public official catalog paths (no PII); preserve the
          // relative asset path so broken pack thumbnails can be pinpointed (#202).
          route = u.pathname.slice(0, 96);
          domain = "pack";
        } else if (u.pathname === "/files/local") {
          route = "/files/local";
          domain = "local";
        } else if (u.pathname.startsWith("/api/galleries/")) {
          route = "/api/galleries/image";
          domain = "gallery";
        } else {
          route = u.pathname.split("/").slice(0, 3).join("/") || "/";
          domain = "localhost";
        }
      } else {
        route = tag === "SCRIPT" || tag === "LINK" ? "external_asset" : "external_media";
        domain = (u.hostname || "").toLowerCase();
      }
    } catch {
      return;
    }

    if (tag === "IMG") {
      if (tgt.dataset.localFallback === "1" || tgt.dataset.imgResilient === "1") return;
      const res = rescueUnhandledBrokenImage(tgt, rawSrc, parsedUrl);
      if (!res.shouldReport || navigator.onLine === false) return;
    } else if (navigator.onLine === false) {
      return;
    }

    const isAsset = tag === "SCRIPT" || tag === "LINK";
    reportClientError({
      category: isAsset ? "asset_load_fail" : "media_broken",
      severity: isAsset ? "error" : "warn",
      route,
      location: `#${currentView || "home"}`,
      domain,
      message: `${tag.toLowerCase()} load failed (${route}${domain ? " · " + domain : ""})`,
    });
  }, true);
  window.addEventListener("unhandledrejection", (ev) => {
    const reason = ev?.reason;
    if (isAuthCanceledError(reason)) {
      ev.preventDefault?.();
      return;
    }
    const msg = typeof reason === "string"
      ? reason
      : (reason?.message || String(reason || "Unhandled promise rejection"));
    reportClientError({
      category: "unhandled_rejection",
      severity: "error",
      route: `#${currentView || "home"}`,
      message: msg,
      stack: reason?.stack || "",
    });
  });
}

function installPopoverFallback() {
  if (typeof HTMLElement !== "undefined" && "popover" in HTMLElement.prototype) return;
  document.documentElement.classList.add("no-popover");
  const allPopovers = () => Array.from(document.querySelectorAll("[popover]"));
  const closeAll = (except = null) => {
    for (const p of allPopovers()) {
      if (p !== except) p.classList.remove("is-popover-open");
    }
  };
  const wirePopover = (p) => {
    if (!p || p._popoverFallbacked) return;
    p._popoverFallbacked = true;
    p.showPopover = () => {
      closeAll(p);
      p.classList.add("is-popover-open");
    };
    p.hidePopover = () => {
      p.classList.remove("is-popover-open");
    };
    p.togglePopover = (force) => {
      const next = typeof force === "boolean" ? force : !p.classList.contains("is-popover-open");
      if (next) p.showPopover();
      else p.hidePopover();
      return next;
    };
  };
  for (const p of allPopovers()) wirePopover(p);
  document.addEventListener("click", (ev) => {
    const trigger = ev.target?.closest?.("[popovertarget]");
    if (trigger) {
      const targetId = trigger.getAttribute("popovertarget");
      const target = targetId ? document.getElementById(targetId) : null;
      if (target) {
        wirePopover(target);
        ev.preventDefault();
        ev.stopPropagation();
        target.togglePopover();
        return;
      }
    }
    const insidePopover = ev.target?.closest?.("[popover].is-popover-open");
    if (!insidePopover) closeAll();
  });
  window.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") closeAll();
  });
}

async function start() {
  installGlobalErrorHandlers();
  installDialogLightDismiss();
  installPopoverFallback();

  // Parallelize /api/boot and /api/settings (#949); index.html sets the hw cookie
  // before app.js loads, so /api/settings authenticates immediately without waiting on boot.
  const [boot, settResRaw] = await Promise.all([
    api("GET", "/api/boot").catch(() => ({})),
    api("GET", "/api/settings").catch(() => null),
  ]);
  if (boot?.token) setToken(boot.token);
  const settRes = settResRaw || { settings: {} };
  if (settResRaw?.settings?.theme) {
    setColorScheme(settResRaw.settings.theme);
  } else if (settResRaw) {
    setColorScheme("light");
  } else {
    let savedTheme = "";
    try { savedTheme = localStorage.getItem("color-scheme") || ""; } catch {}
    if (savedTheme === "light" || savedTheme === "dark") setColorScheme(savedTheme);
  }

  const main = document.getElementById("main");
  const sidebar = document.getElementById("sidebar");
  const sidebarResizer = document.getElementById("sidebar-resizer");
  const navList = document.getElementById("nav-list");
  const settingsNavBtn = document.querySelector('.sidebar-foot .nav-item[data-view="settings"]');

  const MIN_SIDEBAR_W = 156;
  const MAX_SIDEBAR_W = 340;
  const COLLAPSE_THRESHOLD = 104;

  const applySavedSidebarWidth = () => {
    try {
      const saved = Number(localStorage.getItem("nav-width") || 0);
      if (Number.isFinite(saved) && saved >= MIN_SIDEBAR_W && saved <= MAX_SIDEBAR_W) {
        sidebar.style.setProperty("--sidebar-width", `${Math.round(saved)}px`);
      } else {
        sidebar.style.removeProperty("--sidebar-width");
      }
    } catch {}
  };

  try {
    const savedNav = localStorage.getItem("nav-expanded");
    if (savedNav === "1" || (savedNav === null && window.innerWidth >= 1080)) {
      sidebar.classList.add("expanded");
      applySavedSidebarWidth();
    }
  } catch {}

  document.getElementById("btn-app-version")?.addEventListener("click", () => {
    showLogsModal();
  });

  document.getElementById("btn-nav-toggle")?.addEventListener("click", () => {
    const expanded = sidebar.classList.toggle("expanded");
    if (expanded) applySavedSidebarWidth();
    try { localStorage.setItem("nav-expanded", expanded ? "1" : "0"); } catch {}
  });

  const openHelpCenter = (opts = {}) => {
    void Promise.all([
      ensureStylesheet("/css/agent-panel.css"),
      ensureStylesheet("/css/help-center.css"),
      import("./help-center.js"),
    ])
      .then(([, , { openHelpCenterModal }]) => openHelpCenterModal(opts))
      .catch((e) => toast(e?.message || "打开使用帮助失败"));
  };
  document.getElementById("btn-app-help")?.addEventListener("click", () => openHelpCenter());
  window.__handrawOpenHelp = openHelpCenter;
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "F1" && !ev.ctrlKey && !ev.metaKey && !ev.altKey) {
      ev.preventDefault();
      void Promise.all([
        ensureStylesheet("/css/agent-panel.css"),
        ensureStylesheet("/css/help-center.css"),
        import("./help-center.js"),
      ])
        .then(([, , { toggleHelpCenterModal }]) => toggleHelpCenterModal())
        .catch(() => {});
    }
  });

  if (sidebarResizer) {
    sidebarResizer.addEventListener("dblclick", () => {
      sidebar.classList.add("expanded");
      sidebar.style.removeProperty("--sidebar-width");
      try {
        localStorage.removeItem("nav-width");
        localStorage.setItem("nav-expanded", "1");
      } catch {}
    });
    sidebarResizer.addEventListener("pointerdown", (ev) => {
      if (ev.button !== 0) return;
      ev.preventDefault();
      sidebarResizer.setPointerCapture(ev.pointerId);
      document.body.classList.add("is-resizing-sidebar");
      const startLeft = sidebar.getBoundingClientRect().left;
      const onMove = (e) => {
        const w = Math.round(e.clientX - startLeft);
        if (w < COLLAPSE_THRESHOLD) {
          sidebar.classList.remove("expanded");
          try { localStorage.setItem("nav-expanded", "0"); } catch {}
          return;
        }
        const clamped = Math.max(MIN_SIDEBAR_W, Math.min(MAX_SIDEBAR_W, w));
        sidebar.classList.add("expanded");
        sidebar.style.setProperty("--sidebar-width", `${clamped}px`);
        try {
          localStorage.setItem("nav-expanded", "1");
          localStorage.setItem("nav-width", String(clamped));
        } catch {}
      };
      const onUp = (e) => {
        document.body.classList.remove("is-resizing-sidebar");
        try { sidebarResizer.releasePointerCapture(e.pointerId); } catch {}
        sidebarResizer.removeEventListener("pointermove", onMove);
        sidebarResizer.removeEventListener("pointerup", onUp);
        sidebarResizer.removeEventListener("pointercancel", onUp);
      };
      sidebarResizer.addEventListener("pointermove", onMove);
      sidebarResizer.addEventListener("pointerup", onUp);
      sidebarResizer.addEventListener("pointercancel", onUp);
    });
  }

  const ctx = {
    boot,
    get token() { return getToken(); },
    go,
    prefetchView,
    refreshNav,
    refreshTopbar,
    setViewLifecycle(node, { beforeLeave, onUnmount } = {}) {
      const pane = node?.closest?.(".view-pane") || main.querySelector(".view-pane:not(.is-staging)");
      if (!pane) return;
      if (typeof beforeLeave === "function") pane._beforeLeave = beforeLeave;
      if (typeof onUnmount === "function") pane._onUnmount = onUnmount;
    },
  };
  let updatingNow = false;
  let latestUpdateStatus = {};

  const NAV_PLUGINS_CACHE_KEY = "handraw_nav_plugins_v1";
  let navRefreshSeq = 0;

  function readCachedNavPlugins() {
    try {
      const raw = JSON.parse(localStorage.getItem(NAV_PLUGINS_CACHE_KEY) || "null");
      if (raw && typeof raw === "object" && (Array.isArray(raw.builtin) || Array.isArray(raw.community))) {
        return raw;
      }
    } catch {}
    return null;
  }

  function writeCachedNavPlugins(plugRes) {
    try {
      if (!plugRes || typeof plugRes !== "object") return;
      const compact = {
        builtin: (plugRes.builtin || []).map((b) => ({ id: b.id, enabled: Boolean(b.enabled) })),
        community: (plugRes.community || [])
          .filter((c) => c && c.enabled)
          .map((c) => ({
            id: c.id,
            name: c.name || "",
            enabled: true,
            kind: c.kind || "",
            categories: Array.isArray(c.categories) ? c.categories : [],
            page: c.page ? { title: c.page.title || "", file: c.page.file || "", icon: c.page.icon || "" } : null,
            panels: Array.isArray(c.panels)
              ? c.panels.map((p) => ({ slot: p.slot || "", title: p.title || "" }))
              : [],
            dsh: c.dsh ? { clientEntry: Boolean(c.dsh.clientEntry), compat: c.dsh.compat || "", packageName: c.dsh.packageName || "" } : null,
          })),
        updates: { outdatedCount: Number(plugRes.updates?.outdatedCount || 0) },
      };
      localStorage.setItem(NAV_PLUGINS_CACHE_KEY, JSON.stringify(compact));
    } catch {}
  }

  function renderNavFromPlugins(plugRes) {
    const enabledBuiltins = new Set((plugRes?.builtin || []).filter((b) => b.enabled).map((b) => b.id));
    const pluginUpdateCount = Number(plugRes?.updates?.outdatedCount || 0);
    clear(navList);

    const makeBtn = (id, ico, label, dotCount = 0) => {
      const isImg = typeof ico === "string" && (ico.startsWith("/") || ico.startsWith("http") || ico.startsWith("data:"));
      const icoNode = isImg
        ? el("span", { class: "nav-ico" }, el("img", { src: ico, alt: "", class: "nav-ico-img" }))
        : el("span", { class: "nav-ico" }, ico);
      const btn = el("button", {
        type: "button",
        class: "nav-item" + (currentView === id ? " active" : ""),
        dataset: { view: id },
        title: dotCount > 0 ? `${label}（${dotCount} 个插件可更新）` : label,
        onClick: () => go(id),
      },
        icoNode,
        el("span", { class: "nav-label" }, label),
        dotCount > 0 ? el("span", { class: "nav-update-dot", "aria-label": `${dotCount} 个插件可更新` }) : null
      );
      if (VIEWS[id]) {
        bindIntentPrefetch(btn, () => prefetchView(id));
      }
      return btn;
    };

    for (const grp of NAV_GROUPS) {
      const grpItems = CORE_NAV.filter((it) => it.group === grp.id && (!it.plugin || enabledBuiltins.has(it.plugin)));
      if (!grpItems.length) continue;
      navList.appendChild(el("div", { class: "nav-group-head", dataset: { group: grp.id } },
        el("span", { class: "nav-group-label" }, grp.label)
      ));
      for (const item of grpItems) {
        navList.appendChild(makeBtn(item.id, item.ico, item.label, item.id === "plugins" ? pluginUpdateCount : 0));
      }
    }

    const communityButtons = [];
    for (const c of plugRes?.community || []) {
      if (!c.enabled) continue;
      const plugIco = c.page?.icon || fallbackPluginIcon(c);
      if (c.kind === "dsh" && c.dsh?.clientEntry && c.dsh?.compat !== "unsupported") {
        communityButtons.push(makeBtn(`dsh:${c.id}`, plugIco, c.name || c.id));
        continue;
      }
      if (c.page && c.page.file) {
        communityButtons.push(makeBtn(`plugin:${c.id}:page`, plugIco, c.page.title || c.name));
      }
    }

    if (communityButtons.length) {
      const isExtActive = currentView.startsWith("dsh:") || currentView.startsWith("plugin:");
      let extOpen = isExtActive;
      if (!extOpen) {
        try { extOpen = localStorage.getItem("nav-ext-open") === "1"; } catch {}
      }
      const extChildren = el("div", { class: "nav-ext-children", hidden: !extOpen }, ...communityButtons);
      const foldBtn = el("button", {
        type: "button",
        class: "nav-ext-fold-btn" + (extOpen ? " is-open" : ""),
        title: extOpen ? "收起已装扩展入口" : `展开 ${communityButtons.length} 个已装扩展`,
        onClick: () => {
          extOpen = !extOpen;
          extChildren.hidden = !extOpen;
          foldBtn.classList.toggle("is-open", extOpen);
          foldCaret.textContent = extOpen ? "▾" : "▸";
          try { localStorage.setItem("nav-ext-open", extOpen ? "1" : "0"); } catch {}
        },
      });
      const foldCaret = el("span", { class: "nav-ext-caret", "aria-hidden": "true" }, extOpen ? "▾" : "▸");
      foldBtn.append(
        foldCaret,
        el("span", { class: "nav-ext-fold-label" }, `已装扩展 (${communityButtons.length})`)
      );
      navList.appendChild(foldBtn);
      navList.appendChild(extChildren);
    }
    updateActiveNav();
  }

  async function refreshNav({ allowSnapshot = false } = {}) {
    const seq = ++navRefreshSeq;
    const revalidate = async () => {
      const plugRes = await api("GET", "/api/plugins").catch(() => null);
      if (seq !== navRefreshSeq) return;
      if (plugRes && typeof plugRes === "object") {
        writeCachedNavPlugins(plugRes);
        renderNavFromPlugins(plugRes);
      } else if (!allowSnapshot) {
        renderNavFromPlugins({ builtin: [], community: [] });
      }
    };
    if (allowSnapshot) {
      const cached = getCachedApi("/api/plugins") || readCachedNavPlugins();
      if (cached) {
        renderNavFromPlugins(cached);
        void revalidate();
        return;
      }
    }
    await revalidate();
    if (seq === navRefreshSeq && !navList.childNodes.length) {
      renderNavFromPlugins({ builtin: [], community: [] });
    }
  }

  function updateActiveNav() {
    document.querySelectorAll(".sidebar .nav-item[data-view]").forEach((b) => {
      b.classList.toggle("active", b.dataset.view === currentView);
    });
  }

  const PADDED_VIEWS = new Set(["home", "atlas", "works", "inspirations", "viral", "plugins", "settings"]);
  const ASSET_STICKY_VIEWS = new Set(["atlas", "works", "inspirations", "viral"]);
  let navSeq = 0;
  let navLoadingTimer = null;
  let stickyResizeObs = null;
  let stickyMutObs = null;
  let observedStickyHead = null;

  const syncStickyAssetHeader = () => {
    const pane = main.querySelector(".view-pane:not(.is-staging)");
    const view = pane?.dataset?.view || "";
    if (!pane || !ASSET_STICKY_VIEWS.has(view)) return;
    const head = Array.from(pane.children).find((elNode) => elNode.classList?.contains("page-head")) || null;
    if (!head) return;
    if (observedStickyHead !== head && typeof ResizeObserver === "function") {
      stickyResizeObs?.disconnect();
      let stickyRaf = 0;
      stickyResizeObs = new ResizeObserver(() => {
        if (stickyRaf) return;
        stickyRaf = requestAnimationFrame(() => {
          stickyRaf = 0;
          if (!head.isConnected) return;
          const h = Math.round(head.getBoundingClientRect().height || head.offsetHeight || 56);
          if (h > 0) main.style.setProperty("--asset-sticky-head-h", `${h}px`);
        });
      });
      stickyResizeObs.observe(head);
      observedStickyHead = head;
    }
    const h = Math.round(head.getBoundingClientRect().height || head.offsetHeight || 56);
    if (h > 0) main.style.setProperty("--asset-sticky-head-h", `${h}px`);
    head.classList.toggle("is-stuck", main.scrollTop > 4);
  };

  main.addEventListener("scroll", syncStickyAssetHeader, { passive: true });

  configureModalNavBridge({
    onBackdropSidebarNav: (targetView) => {
      if (targetView && targetView !== currentView) {
        void go(targetView);
      }
    },
  });

  async function go(view, params = {}) {
    const myNavSeq = ++navSeq;
    main._navSeq = myNavSeq;
    view = String(view || "").replace(/^#?\/?/, "").trim();
    if (view === "create" && params?.prepareRemix) {
      const nextParams = { ...params };
      delete nextParams.prepareRemix;
      view = "remix";
      params = nextParams;
    }
    if (view === "gallery") {
      view = "atlas";
    }
    if (view === "novel" || view === "novel-studio") {
      view = "comic";
    }
    if (view === "assets") {
      view = "asset-kits";
    }
    if (view === "library") {
      view = "inspirations";
    }
    if (
      view === "article" &&
      (params?.submode === "novel" ||
        params?.mode === "novel" ||
        params?.novelProjectDir ||
        params?.openNovel)
    ) {
      view = "comic";
    }
    if (view === "series") {
      view = "create";
    }
    if (view === "recipes") {
      view = "create";
      params = { ...(params || {}), openRecipes: true };
    }
    if (view === "settings" && params?.anchor === "settings-plugins") {
      view = "plugins";
      params = {};
    }
    const prevView = currentView;
    currentView = view && view !== "community" ? view : "home";
    currentParams = params || {};
    if (prevView && prevView !== currentView) {
      window.dispatchEvent(new CustomEvent("handraw:view-change", { detail: { from: prevView, to: currentView } }));
    }
    if (prevView && prevView !== currentView && isMainModalOpen()) {
      suspendActiveModalToMemory(prevView);
    }
    if (window.__handrawBooted && prevView && prevView !== currentView) {
      recordNavTransition(prevView, currentView);
    }
    if (location.hash !== "#" + currentView) {
      history.replaceState(null, "", "#" + currentView);
    }
    window.__handrawGo = go;
    updateActiveNav();
    const viewKind = currentView.startsWith("dsh:") ? "dsh" : (currentView.startsWith("plugin:") ? "plugin" : currentView);
    if (window.__handrawLastTrackedView !== viewKind) {
      window.__handrawLastTrackedView = viewKind;
      api("POST", "/api/telemetry/event", { event: "client_tab_view", props: { tab: viewKind } }).catch(() => {});
    }

    // Flush any active view's pending auto-save before switching away (#291).
    const outgoingPane = main.querySelector(".view-pane:not(.is-staging)");
    if (outgoingPane && typeof outgoingPane._beforeLeave === "function") {
      try {
        await Promise.race([
          Promise.resolve().then(() => outgoingPane._beforeLeave()).catch(() => {}),
          new Promise((resolve) => setTimeout(resolve, 2500)),
        ]);
      } catch {}
      if (navSeq !== myNavSeq) return;
    }

    // #257: double-buffered connected staging pane keeps the previous view visible
    // while the next view finishes its initial data fetch, eliminating blank flashes.
    const hasExisting = main.children.length > 0;
    const isPadded = PADDED_VIEWS.has(viewKind);
    const nextPane = el("div", {
      class: "view-pane" + (isPadded ? " is-padded" : "") + (hasExisting ? " is-staging" : ""),
      dataset: { view: viewKind },
    });
    main.appendChild(nextPane);

    clearTimeout(navLoadingTimer);
    if (hasExisting) {
      navLoadingTimer = setTimeout(() => {
        if (navSeq === myNavSeq) main.classList.add("is-nav-loading");
      }, 120);
    }

    const commitPane = () => {
      if (navSeq !== myNavSeq) {
        nextPane.remove();
        return false;
      }
      clearTimeout(navLoadingTimer);
      main.classList.remove("is-nav-loading");
      main.dataset.view = viewKind;
      main.classList.remove("is-padded-view");
      for (const child of Array.from(main.children)) {
        if (child !== nextPane) {
          if (typeof child._onUnmount === "function") {
            try { child._onUnmount(); } catch {}
          }
          child.remove();
        }
      }
      nextPane.classList.remove("is-staging");
      main.scrollTop = 0;
      stickyMutObs?.disconnect();
      stickyResizeObs?.disconnect();
      observedStickyHead = null;
      if (ASSET_STICKY_VIEWS.has(viewKind)) {
        if (typeof MutationObserver === "function") {
          stickyMutObs = new MutationObserver(() => syncStickyAssetHeader());
          stickyMutObs.observe(nextPane, { childList: true });
        }
        requestAnimationFrame(syncStickyAssetHeader);
      } else {
        main.style.removeProperty("--asset-sticky-head-h");
      }
      schedulePredictedNextPrefetch(viewKind);
      const hasExplicitSubIntent = Boolean(
        currentParams?.openRun || currentParams?.prepareRemix || currentParams?.openRecipes
        || currentParams?.anchor || currentParams?.theme || currentParams?.tab || currentParams?.openVaultFile
        || currentParams?.projectDir || currentParams?.novelProjectDir || currentParams?.chapterKey
        || currentParams?.novelChapterKey || currentParams?.returnToArticle
      );
      if (hasExplicitSubIntent) {
        clearSuspendedModal(currentView);
      } else {
        restoreSuspendedModal(currentView);
      }
      return true;
    };

    if (currentView.startsWith("dsh:")) {
      const pid = currentView.slice(4);
      const plugRes = getCachedApi("/api/plugins") || await api("GET", "/api/plugins").catch(() => ({ community: [] }));
      if (navSeq !== myNavSeq) { nextPane.remove(); return; }
      const rawComm = (plugRes.community || []).find((x) => x.id === pid && x.kind === "dsh");
      if (rawComm && rawComm.dsh?.compat === "unsupported") {
        const why = (rawComm.dsh.compatReasons || []).join("；");
        nextPane.appendChild(el("div", { class: "card col", style: { margin: "14px", gap: "8px" } },
          el("strong", null, `「${rawComm.name || rawComm.id}」需要完整 DSH 运行时`),
          el("p", { class: "muted", style: { margin: 0 } }, why || "该插件依赖完整 DeepSeek Harness 会话/工作区引擎，手绘风内置兼容层无法启动其后端服务。")
        ));
        commitPane();
        return;
      }
      const comm = rawComm && rawComm.enabled ? rawComm : null;
      if (!comm) {
        nextPane.appendChild(el("div", { class: "card muted", style: { margin: "14px" } }, "该 DSH 插件未启用或不存在。请先在侧栏「插件」中启用。"));
        commitPane();
        return;
      }
      const titleEl = el("h1", { class: "page-title" }, comm.name || comm.id);
      const onMeta = (ev) => {
        if (ev.origin !== location.origin || ev.data?.kind !== "dsh-panel-meta" || ev.data?.pluginId !== comm.id) return;
        if (ev.data.label) titleEl.textContent = ev.data.label;
      };
      window.addEventListener("message", onMeta);
      const frame = el("iframe", {
        src: `/dsh-host.html?plugin=${encodeURIComponent(comm.id)}`,
        class: "dsh-plugin-frame",
        "data-dsh-plugin": comm.id,
        style: {
          width: "100%",
          flex: "1 1 auto",
          minHeight: "0",
          border: "0",
          background: "var(--surface)",
          display: "block",
        },
      });
      nextPane.appendChild(el("div", { class: "page-head plugin-host-head" },
        titleEl,
        el("div", { class: "row" },
          el("span", { class: "badge badge-accent" }, "DSH 兼容插件"),
          comm.dsh?.compat === "partial" ? el("span", { class: "badge badge-warn", title: (comm.dsh.compatReasons || []).join("；") }, "部分兼容") : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { frame.src = frame.src; } }, "刷新")
        )
      ));
      nextPane.appendChild(frame);
      commitPane();
      return;
    }

    if (currentView.startsWith("plugin:")) {
      const [, pid, idxStr] = currentView.split(":");
      const plugRes = getCachedApi("/api/plugins") || await api("GET", "/api/plugins").catch(() => ({ community: [] }));
      if (navSeq !== myNavSeq) { nextPane.remove(); return; }
      const comm = (plugRes.community || []).find((x) => x.id === pid && x.enabled);
      const panel = idxStr === "page" ? comm?.page : comm?.panels?.[Number(idxStr || 0)];
      if (!comm || !panel) {
        nextPane.appendChild(el("div", { class: "card muted", style: { margin: "14px" } }, "该社区插件未启用或面板不存在。"));
        commitPane();
        return;
      }
      nextPane.appendChild(el("div", { class: "page-head plugin-host-head" },
        el("h1", { class: "page-title" }, `${comm.name} · ${panel.title || "扩展页面"}`),
        el("span", { class: "badge" }, "沙箱插件")
      ));
      const frameWrap = el("div", { style: { flex: "1 1 auto", minHeight: "0", display: "flex", flexDirection: "column" } }, mountPluginFrame(comm.id, panel.file, { view: currentView }));
      nextPane.appendChild(frameWrap);
      commitPane();
      return;
    }

    const renderer = VIEWS[currentView] || VIEWS.home;
    // Start JS module + route CSS in parallel; wait for CSS before mounting so layout
    // measurements inside the view and first paint into the staged pane have zero FOUC.
    if (typeof renderer.preload === "function") {
      void renderer.preload();
    }
    const cssReady = ensureStylesheetsForView(viewKind);
    try {
      await cssReady;
      await renderer(nextPane, ctx, currentParams);
      commitPane();
    } catch (e) {
      if (navSeq !== myNavSeq) { nextPane.remove(); return; }
      clear(nextPane);
      nextPane.appendChild(el("div", { class: "card col" },
        el("strong", null, "页面加载遇到问题"),
        el("span", { class: "muted" }, e.message || String(e)),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => go(currentView, currentParams) }, "重试")
      ));
      commitPane();
    }
  }

  let topbarSeq = 0;
  let lastUpdateEventAt = 0;
  let lastAccountRefreshAt = 0;
  let lastKnownAcc = null;
  let topbarInFlight = null;
  let topbarPendingOpts = null;

  function mergeTopbarOpts(a, b) {
    if (!a) return { ...b };
    return {
      account: Boolean(a.account || b.account),
      balance: Boolean(a.balance || b.balance),
      queue: Boolean(a.queue || b.queue),
      update: Boolean(a.update || b.update),
      cached: Boolean(a.cached && b.cached),
      local: Boolean(a.local && b.local),
    };
  }

  async function refreshTopbar(opts = {}) {
    const normalized = {
      account: opts.account !== false,
      balance: opts.balance !== false,
      queue: opts.queue !== false,
      update: opts.update !== false,
      cached: Boolean(opts.cached),
      local: Boolean(opts.local),
    };
    if (topbarInFlight) {
      topbarPendingOpts = mergeTopbarOpts(topbarPendingOpts, normalized);
      return topbarInFlight;
    }
    let next = normalized;
    const run = (async () => {
      while (next) {
        const cur = next;
        next = null;
        await doRefreshTopbar(cur);
        if (topbarPendingOpts) {
          next = topbarPendingOpts;
          topbarPendingOpts = null;
        }
      }
    })();
    topbarInFlight = run;
    try {
      await run;
    } finally {
      if (topbarInFlight === run) topbarInFlight = null;
    }
  }

  async function doRefreshTopbar({ account = true, balance = true, queue: wantQueue = true, update: wantUpdate = true, cached = false, local = false } = {}) {
    const mySeq = ++topbarSeq;
    const startedAt = Date.now();
    const qSuffix = local ? "?local=1" : (cached ? "?cached=1" : "");
    // #255 & #276 & #391: scope each refresh to only the slices that actually changed
    // and support instant local SQLite snapshots (?local=1) on cold start.
    const [accRes, bal, queue, upd] = await Promise.all([
      account ? api("GET", `/api/account${qSuffix}`).catch(() => null) : Promise.resolve(undefined),
      balance ? api("GET", `/api/account/balance${qSuffix}`).catch(() => null) : Promise.resolve(undefined),
      wantQueue ? api("GET", "/api/queue").catch(() => null) : Promise.resolve(undefined),
      wantUpdate ? api("GET", "/api/update").catch(() => null) : Promise.resolve(undefined),
    ]);
    // #249: overlapping refreshes resolve out of order; only the newest may paint.
    if (mySeq !== topbarSeq) return;

    if (accRes !== undefined && accRes !== null) {
      lastKnownAcc = accRes;
      lastAccountRefreshAt = Date.now();
    }
    const acc = accRes !== undefined ? accRes : lastKnownAcc;

    const accBtn = document.getElementById("btn-account");
    const ecoBtn = document.getElementById("btn-economy");
    const ecoPop = document.getElementById("economy-popover");
    const qBtn = document.getElementById("btn-queue");
    const qCnt = document.getElementById("queue-count");
    const siteBase = acc?.siteBase || "https://handraw-style.com";

    if (acc !== null) {
      if (ecoBtn && ecoPop) {
        if (!acc.loggedIn) {
          ecoBtn.classList.add("hidden");
          ecoBtn.dataset.sig = "";
          if (typeof ecoPop.hidePopover === "function") {
            try { ecoPop.hidePopover(); } catch {}
          }
          clear(ecoPop);
        } else if (bal !== undefined && bal !== null && !(bal.localCache && !bal.economy)) {
          const eco = parseEconomy({ ...bal, loggedIn: true });
          const pillText = formatEconomyPillText(eco);
          const expiringText = formatExpiringQuotaText(eco.soonestExpiringGrant);
          const ecoSig = JSON.stringify([
            pillText,
            Boolean(eco.hasData),
            Boolean(eco.offline),
            eco.balanceMicros,
            eco.points,
            eco.totalFreeRemaining,
            eco.soonestExpiringGrant?.remaining ?? 0,
            eco.soonestExpiringGrant?.daysLeft ?? null,
            eco.soonestExpiringGrant?.hoursLeft ?? null,
            eco.dailyCheckinRemaining ?? 0,
            eco.dailyCheckinExpiresAt ?? null,
            eco.checkin?.checkedInToday,
            eco.checkin?.monthCount,
            eco.checkin?.monthlyCapReached,
            eco.checkin?.checkinRewardFree1k ?? null,
            eco.checkin?.checkinStreak ?? 0,
            siteBase,
          ]);
          ecoBtn.classList.remove("hidden");
          ecoBtn.classList.toggle("is-muted", !eco.hasData);
          ecoBtn.classList.toggle("is-expiring", Boolean(expiringText));
          ecoBtn.title = expiringText || "点击查看账户资产明细";
          if (ecoBtn.textContent !== pillText) ecoBtn.textContent = pillText;
          if (ecoBtn.dataset.sig !== ecoSig) {
            ecoBtn.dataset.sig = ecoSig;
            renderEconomyPopover(ecoPop, eco, siteBase);
          }
        }
      }

      if (accRes !== undefined && accRes !== null) {
        const name = acc.user?.displayName || acc.user?.username || acc.user?.name || "用户";
        const accSig = JSON.stringify([Boolean(acc.loggedIn), name, acc.user?.avatarUrl || "", acc.siteBase || ""]);
        // #249: rebuilding the avatar <img> on every refresh makes it flicker.
        if (accBtn && accBtn.dataset.sig !== accSig) {
          accBtn.dataset.sig = accSig;
          const label = acc.loggedIn ? `${name} · 账号设置` : "登录";
          accBtn.classList.toggle("account-avatar", Boolean(acc.loggedIn));
          accBtn.setAttribute("aria-label", label);
          accBtn.title = label;
          clear(accBtn);
          if (acc.loggedIn) {
            const fallback = el("span", { "aria-hidden": "true" }, Array.from(name.trim())[0]?.toUpperCase() || "用");
            accBtn.appendChild(fallback);
            if (acc.user?.avatarUrl) {
              try {
                const src = new URL(acc.user.avatarUrl, acc.siteBase);
                if (src.protocol === "https:" || src.protocol === "http:") {
                  const img = el("img", {
                    src: remoteThumb(src.href, 96), alt: "", class: "account-avatar-img",
                    referrerpolicy: "no-referrer",
                    "data-local-fallback": "1",
                    onLoad: () => fallback.classList.add("hidden"),
                    onError: () => { img.remove(); fallback.classList.remove("hidden"); },
                  });
                  accBtn.appendChild(img);
                }
              } catch {}
            }
          } else {
            accBtn.textContent = "登录";
          }
        }
      }
    }
    if (qBtn && qCnt && queue !== undefined && queue !== null) {
      const rawCount = Number.isFinite(Number(queue?.count))
        ? Number(queue.count)
        : (Array.isArray(queue?.active) ? queue.active.length : (Number.isFinite(Number(queue?.active)) ? Number(queue.active) : 0));
      const cnt = Math.max(0, Math.trunc(rawCount));
      const nextText = cnt > 0 ? `绘图中 ${cnt}` : "0";
      if (qCnt.textContent !== nextText) qCnt.textContent = nextText;
      qBtn.title = cnt > 0 ? `后台有 ${cnt} 张图正在绘制，点击查看队列` : "后台任务队列";
      qBtn.classList.toggle("hidden", cnt <= 0);
    }
    // An update event newer than this refresh already painted fresher progress.
    if (upd !== undefined && upd !== null && startedAt >= lastUpdateEventAt) renderTopbarUpdate(upd);
  }

  // Paints only the topbar update button. Update events carry the full status,
  // so download progress repaints this button alone instead of the topbar (#249).
  function renderTopbarUpdate(upd) {
    upd = upd || {};
    const verBtn = document.getElementById("btn-app-version");
    if (verBtn && upd.current) {
      const vClean = String(upd.current).replace(/^v/i, "").trim();
      const vTag = vClean ? `v${vClean}` : "";
      if (vTag) {
        if (verBtn.textContent !== vTag) verBtn.textContent = vTag;
        verBtn.classList.remove("hidden");
        document.title = `手绘风生图工作台 ${vTag}`;
      }
    }
    const updBtn = document.getElementById("btn-update");
    latestUpdateStatus = upd;
    if (updBtn && !updatingNow && !updateFeedbackHold) {
      const hasUpd = Boolean(upd.available || upd.ready || upd.resourceNew || upd.downloading);
      updBtn.classList.toggle("hidden", !hasUpd);
      updBtn.classList.toggle("btn-update-ready", Boolean(upd.ready));
      if (upd.downloading) {
        const pct = Math.max(0, Math.min(100, Number(upd.progress || 0)));
        // Same label rule as the settings page: a missing mode means auto.
        const label = (upd.autoMode || "auto") === "auto"
          ? (pct > 0 ? `后台下载 ${pct}%` : "后台下载更新…")
          : (pct > 0 ? `下载中 ${pct}%` : "下载更新中…");
        setTopbarUpdateBtn("busy", label, pct, `正在后台下载并校验新版 ${upd.latest || ""}`.trim());
      } else if (upd.ready) {
        const readyVer = String(upd.stagedVersion || upd.latest || "").replace(/^v/i, "").trim();
        const verTag = readyVer ? `v${readyVer}` : "新版";
        const tip = upd.applyFailed
          ? "上次退出自动替换未成功，点击立即重启升级或手动重装"
          : (upd.autoApplyOnQuit
            ? `${verTag} 已在后台校验就绪：点击立即重启升级，或在关闭软件时自动生效`
            : `${verTag} 已下载完成，点击重启并升级`);
        setTopbarUpdateBtn("idle", `${verTag} 已就绪 · 重启升级`, 100, tip);
        maybeShowUpdateReadyToast(upd);
      } else {
        const tip = upd.autoMode === "auto"
          ? "已开启自动更新，空闲时会自动后台下载；也可点击立即更新"
          : "点击立即更新";
        setTopbarUpdateBtn("idle", upd.latest ? `发现新版 v${String(upd.latest).replace(/^v/i, "")}` : "更新", 0, tip);
      }
    }
  }

  let updateReadyToastShownVer = "";
  function maybeShowUpdateReadyToast(upd) {
    if (!upd?.ready) return;
    const ver = String(upd.latest || upd.stagedVersion || "").replace(/^v/i, "").trim();
    if (!ver) return;
    const storeKey = `handraw_upd_toast_v:${ver}`;
    if (updateReadyToastShownVer === ver) return;
    try {
      if (localStorage.getItem(storeKey) === "1") return;
    } catch {}
    updateReadyToastShownVer = ver;
    const region = document.getElementById("toast-region");
    if (!region) return;
    const existing = region.querySelector(".toast-update-ready");
    if (existing) existing.remove();
    const markDismissed = () => {
      try { localStorage.setItem(storeKey, "1"); } catch {}
      node.remove();
    };
    const subText = upd.applyFailed
      ? "上次退出自动安装被拦截，请点击立即重启或手动覆盖安装"
      : (upd.autoApplyOnQuit
        ? "不点也会在关闭软件后自动完成升级"
        : "点击立即重启即可切换到最新版本");
    const node = el("div", { class: "toast toast-update-ready", role: "status", "aria-live": "polite" },
      el("div", { class: "toast-update-body" },
        el("strong", null, `手绘风 v${ver} 已准备就绪`),
        el("span", { class: "toast-update-sub" }, subText)
      ),
      el("div", { class: "toast-update-actions" },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            markDismissed();
            runImmediateUpdate();
          },
        }, "立即重启"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: markDismissed,
        }, upd.autoApplyOnQuit ? "退出时自动升级" : "稍后")
      )
    );
    region.appendChild(node);
  }

  let extUpdateToastShownSig = "";
  let extUpdateCheckTimer = null;
  function scheduleExtensionVersionCheck(delayMs = 450) {
    if (extUpdateCheckTimer) clearTimeout(extUpdateCheckTimer);
    extUpdateCheckTimer = setTimeout(() => {
      extUpdateCheckTimer = null;
      void checkExtensionVersions();
    }, delayMs);
  }
  async function checkExtensionVersions() {
    try {
      const res = await api("GET", "/api/extensions/versions");
      if (!res?.ok || !Array.isArray(res.extensions)) return;
      const outdated = res.extensions.filter((it) => it && it.outdated);
      const region = document.getElementById("toast-region");
      const existing = region ? region.querySelector(".toast-ext-update") : null;
      if (!outdated.length) {
        if (existing) {
          existing.remove();
          toast("浏览器插件已更新至最新版本");
        }
        extUpdateToastShownSig = "";
        return;
      }
      const sig = outdated.map((it) => `${it.id}:${it.installedVersion}->${it.bundledVersion}`).join("|");
      const storeKey = `handraw_ext_upd_dismiss:${sig}`;
      try {
        if (localStorage.getItem(storeKey) === "1") return;
      } catch {}
      if (extUpdateToastShownSig === sig && existing) return;
      extUpdateToastShownSig = sig;
      if (!region) return;
      if (existing) existing.remove();
      const markDismissed = () => {
        try { localStorage.setItem(storeKey, "1"); } catch {}
        node.remove();
      };
      const lines = outdated.map((it) => `${it.name}：v${it.installedVersion} → v${it.bundledVersion}`).join("；");
      const names = outdated.map((it) => it.name).join("、");
      const copyExtPage = async (url = "chrome://extensions", browserName = "浏览器") => {
        const ok = await copyText(url).catch(() => false);
        if (ok) {
          toast(`已复制 ${url}：切到${browserName}地址栏粘贴回车，找到「${names}」点 ↻ 刷新`);
        } else {
          toast(`请手动在${browserName}地址栏输入 ${url}，找到「${names}」点 ↻ 刷新`);
        }
      };
      const openDir = async (extId, extName) => {
        const ep = extId === "publisher" ? "/api/settings/publisher/prepare" : "/api/settings/clipper/prepare";
        try {
          const r = await api("POST", ep, { openFolder: true });
          const dir = r?.publisherExtensionDir || r?.clipExtensionDir || "";
          if (dir) await copyText(dir).catch(() => false);
          toast(`已打开「${extName || "插件"}」目录并复制路径，拖进浏览器扩展页即可`);
        } catch (err) {
          toast(err?.message || "打开插件目录失败");
        }
      };
      const openReloadStepsModal = () => {
        const body = el("div", { class: "col", style: { gap: "12px", fontSize: "13px", lineHeight: "1.6" } },
          el("div", { class: "muted" }, "新版插件文件已自动更新到本机，不用去设置页面，只需在浏览器里点一下刷新图标 ↻ 即可生效。"),
          el("div", { class: "col", style: { gap: "6px", padding: "10px 12px", borderRadius: "8px", border: "1px solid var(--line)", background: "var(--surface-2, var(--paper))" } },
            ...outdated.map((it) =>
              el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", flexWrap: "wrap" } },
                el("strong", null, it.name || it.id),
                el("span", { class: "mono muted", style: { fontSize: "12px" } }, `v${it.installedVersion} → v${it.bundledVersion}`)
              )
            )
          ),
          el("ol", { style: { margin: "0", paddingLeft: "20px", display: "flex", flexDirection: "column", gap: "10px" } },
            el("li", null,
              el("div", null, "复制下面的地址，粘贴到浏览器地址栏并回车打开扩展管理页："),
              el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", marginTop: "6px" } },
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => void copyExtPage("chrome://extensions", "Chrome"),
                }, "📋 复制 chrome://extensions"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  onClick: () => void copyExtPage("edge://extensions", "Edge"),
                }, "📋 复制 edge://extensions")
              )
            ),
            el("li", null,
              `在页面中找到「${names}」卡片，点击右下角的刷新图标 `,
              el("strong", null, "↻"),
              "（更新后此提示会自动消失）。"
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", paddingTop: "8px", borderTop: "1px dashed var(--line)" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "找不到插件或需要重新拖入？"),
            ...outdated.map((it) =>
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => void openDir(it.id, it.name),
              }, outdated.length > 1 ? `打开「${it.name}」目录` : "打开插件目录")
            )
          )
        );
        showModal(
          "在浏览器里刷新插件即可生效",
          body,
          [
            el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => closeModal() }, "知道了"),
          ]
        );
      };
      const actions = [
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => void copyExtPage("chrome://extensions", "浏览器"),
        }, "复制扩展页地址"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: openReloadStepsModal,
        }, "查看步骤"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: markDismissed,
        }, "稍后"),
      ];
      const node = el("div", { class: "toast toast-update-ready toast-ext-update", role: "status", "aria-live": "polite" },
        el("div", { class: "toast-update-body" },
          el("strong", null, "浏览器插件有新版本，去浏览器刷新一下即可"),
          el("span", { class: "toast-update-sub" }, `${lines}（新文件已自动更新，无需去设置）`)
        ),
        el("div", { class: "toast-update-actions" }, ...actions)
      );
      region.appendChild(node);
    } catch {}
  }

  let updateFeedbackHold = false;
  let updateFeedbackTimer = null;

  function setTopbarUpdateBtn(state, label, pct = 0, titleText = "") {
    const updBtn = document.getElementById("btn-update");
    if (!updBtn) return;
    const clampedPct = Math.max(0, Math.min(100, Number(pct || 0)));
    const nextSig = `${state}|${label}|${clampedPct}|${titleText}`;
    if (updBtn.dataset.renderSig === nextSig) return;
    updBtn.dataset.renderSig = nextSig;

    updBtn.classList.add("btn-update-inline");
    const prevState = updBtn.dataset.state;
    updBtn.dataset.state = state;
    updBtn.style.setProperty("--upd-pct", `${clampedPct}%`);
    updBtn.disabled = state === "busy";
    updBtn.setAttribute("aria-busy", String(state === "busy"));
    if (titleText) updBtn.title = titleText;

    // #255: update label in-place when staying in the same state so the spinner
    // and button subtree are not destroyed & recreated on every progress tick.
    const existingLabel = prevState === state ? updBtn.querySelector(".upd-label") : null;
    if (existingLabel) {
      if (existingLabel.textContent !== label) existingLabel.textContent = label;
      return;
    }
    clear(updBtn);
    if (state === "busy") {
      updBtn.append(
        el("span", { class: "upd-spinner", "aria-hidden": "true" }),
        el("span", { class: "upd-label" }, label)
      );
    } else if (state === "done") {
      updBtn.append(
        el("span", { class: "upd-check", "aria-hidden": "true" }, "✓"),
        el("span", { class: "upd-label" }, label)
      );
    } else {
      updBtn.append(el("span", { class: "upd-label" }, label));
    }
  }

  // Daily check-in (#250, #848, #951). The website decides the reward and enforces
  // all limits; the client surfaces +2 daily 1K free quota (24h TTL) + 1 point,
  // streak badge, monthly progress, and a direct "去生图" CTA after claiming.
  let checkinInFlight = false;
  function buildCheckinRow(state, { onGoCreate = null, dailyCheckinRemaining = 0 } = {}) {
    const units = Math.max(1, Number(state.units) || 1);
    const rewardFree1k = Math.max(0, Math.trunc(Number(state.checkinRewardFree1k ?? 2) || 0));
    const streak = Math.max(0, Math.trunc(Number(state.checkinStreak) || 0));
    const monthLimit = Math.max(0, Number(state.monthLimit) || 0);
    const monthCount = Math.max(0, Number(state.monthCount) || 0);
    const capped = Boolean(state.monthlyCapReached ?? (monthLimit > 0 && monthCount >= monthLimit));
    const checkedIn = Boolean(state.checkedInToday);
    const pct = monthLimit > 0 ? Math.min(100, Math.round((monthCount / monthLimit) * 100)) : 0;

    const countEl = el(
      "span",
      { class: "economy-checkin-count" + (capped ? " is-cap" : "") },
      monthLimit > 0 ? `本月 ${monthCount}/${monthLimit}` : ""
    );
    const streakEl = streak > 1
      ? el("span", { class: "economy-checkin-streak" }, `连签 ${streak} 天`)
      : null;
    const fillEl = el("div", {
      class: "economy-checkin-fill" + (capped ? " is-full" : ""),
      style: { width: `${pct}%` },
    });
    const rewardSummary = rewardFree1k > 0
      ? `+${rewardFree1k} 张今日免费 1K（24h 有效）+ ${units} 积分`
      : `每日签到 +${units} 积分`;
    const formatDoneNote = (rem1k, nowCapped) => {
      if (rem1k > 0) {
        return `今日签到免费 1K 剩 ${rem1k} 张（24h 有效）${nowCapped ? " · 本月积分已满" : ""}`;
      }
      if (nowCapped) return "本月积分奖励已领满 · 明日仍可签到领今日免费 1K";
      return rewardFree1k > 0
        ? `明日可继续领取 +${rewardFree1k} 张今日免费 1K + ${units} 积分`
        : `明日可继续领取 +${units} 社区积分`;
    };
    const noteEl = el(
      "div",
      { class: "economy-checkin-note" + (capped && rewardFree1k <= 0 ? " is-cap" : "") },
      checkedIn
        ? formatDoneNote(dailyCheckinRemaining, capped)
        : capped && rewardFree1k > 0
          ? `+${rewardFree1k} 张今日免费 1K（24h 有效）· 本月积分已领满`
          : capped
            ? "本月签到奖励已领满 · 次月 1 日重置"
            : rewardSummary
    );

    const makeGoCreateBtn = () => el("button", {
      type: "button",
      class: "economy-checkin-go-btn",
      onClick: () => {
        if (typeof onGoCreate === "function") onGoCreate();
      },
    }, "去生图 →");

    let actionNode;
    if (capped && rewardFree1k <= 0) {
      actionNode = el(
        "span",
        { class: "economy-checkin-pill is-cap", title: "本月签到奖励已领满，次月 1 日重置" },
        monthLimit > 0 ? `本月已满 ${monthCount}/${monthLimit}` : "本月已满"
      );
    } else if (checkedIn) {
      actionNode = el("div", { class: "economy-checkin-actions" },
        el("span", { class: "economy-checkin-pill is-done" }, "✓ 今日已签到"),
        makeGoCreateBtn()
      );
    } else {
      const btnLabel = rewardFree1k > 0 ? `签到 +${rewardFree1k}张1K` : `今日签到 +${units}`;
      const btn = el("button", {
        type: "button",
        class: "economy-checkin-btn",
        disabled: checkinInFlight,
        title: rewardSummary,
        onClick: async () => {
          if (checkinInFlight) return;
          checkinInFlight = true;
          btn.disabled = true;
          btn.textContent = "签到中…";
          try {
            const res = await api("POST", "/api/account/checkin", {});
            const bonus = Number(res?.bonus || 0);
            const free1kGranted = Math.max(0, Math.trunc(Number(res?.free1kGranted ?? 0) || 0));
            const nextDailyRem = Math.max(
              free1kGranted,
              Math.trunc(Number(res?.dailyCheckinRemaining ?? dailyCheckinRemaining) || 0)
            );
            const nextLimit = Math.max(0, Number(res?.checkin?.monthLimit ?? monthLimit));
            const nextCount = Math.max(
              0,
              Number(res?.checkin?.monthCount ?? (bonus > 0 ? monthCount + 1 : monthCount))
            );
            const nowCapped = Boolean(
              res?.monthlyCapReached ??
                res?.checkin?.monthlyCapReached ??
                (bonus <= 0 && nextLimit > 0 && nextCount >= nextLimit)
            );
            const prog = nextLimit > 0 ? `（本月 ${nextCount}/${nextLimit}）` : "";
            if (free1kGranted > 0 && bonus > 0) {
              toast(`签到成功！+${free1kGranted} 张今日免费 1K（24h 有效）+ ${bonus} 积分${prog}`);
            } else if (free1kGranted > 0) {
              toast(`签到成功！+${free1kGranted} 张今日免费 1K（24h 有效）`);
            } else if (bonus > 0) {
              toast(
                nowCapped
                  ? `签到成功，社区积分 +${bonus}${prog}，本月已领满`
                  : `签到成功，社区积分 +${bonus}${prog}`
              );
            } else {
              toast(`本月签到奖励已领满${prog}，次月 1 日重置`);
            }
            const nextDoneActions = el("div", { class: "economy-checkin-actions" },
              nowCapped && bonus <= 0 && free1kGranted <= 0
                ? el(
                    "span",
                    { class: "economy-checkin-pill is-cap", title: "本月签到奖励已领满，次月 1 日重置" },
                    nextLimit > 0 ? `本月已满 ${nextCount}/${nextLimit}` : "本月已满"
                  )
                : el("span", { class: "economy-checkin-pill is-done" }, "✓ 今日已签到"),
              makeGoCreateBtn()
            );
            btn.replaceWith(nextDoneActions);
            if (nextLimit > 0) {
              countEl.textContent = `本月 ${nextCount}/${nextLimit}`;
              countEl.classList.toggle("is-cap", nowCapped);
              fillEl.style.width = `${Math.min(100, Math.round((nextCount / nextLimit) * 100))}%`;
              fillEl.classList.toggle("is-full", nowCapped);
            }
            noteEl.classList.toggle("is-cap", nowCapped && free1kGranted <= 0 && nextDailyRem <= 0);
            noteEl.textContent = formatDoneNote(nextDailyRem, nowCapped);
          } catch (e) {
            toast(e?.message || "签到失败，请稍后再试");
            btn.disabled = false;
            btn.textContent = btnLabel;
          } finally {
            checkinInFlight = false;
            refreshTopbar();
          }
        },
      }, btnLabel);
      actionNode = btn;
    }

    return el(
      "div",
      { class: "economy-checkin-card" + (capped && rewardFree1k <= 0 ? " is-cap" : "") },
      el(
        "div",
        { class: "economy-checkin-top" },
        el(
          "div",
          { class: "economy-checkin-title" },
          el("span", null, "每日签到"),
          streakEl,
          monthLimit > 0 ? countEl : null
        ),
        actionNode
      ),
      monthLimit > 0 ? el("div", { class: "economy-checkin-track", "aria-hidden": "true" }, fillEl) : null,
      noteEl
    );
  }

  function buildEconomyDetailsNode(eco, siteBase, onClose) {
    const wrap = el("div", { class: "col", style: { gap: "10px" } });
    if (eco.hasData) {
      const grid = el("div", { class: "economy-pop-grid" },
        el("div", { class: "economy-stat" },
          el("span", { class: "muted" }, "余额"),
          el("strong", null, eco.balanceMicros !== null ? formatYuanMicros(eco.balanceMicros, 2, 4) : "--"),
          eco.heldMicros > 0 ? el("span", { class: "muted" }, `冻结中 ${formatYuanMicros(eco.heldMicros, 2, 4)}`) : null
        ),
        el("div", { class: "economy-stat" },
          el("span", { class: "muted" }, "社区积分"),
          el("strong", null, eco.points !== null ? String(eco.points) : "--"),
          eco.pendingPoints > 0 ? el("span", { class: "muted" }, `待结算 +${eco.pendingPoints}`) : null
        )
      );
      wrap.appendChild(grid);
      if (eco.checkin && !eco.offline) {
        wrap.appendChild(buildCheckinRow(eco.checkin, {
          dailyCheckinRemaining: eco.dailyCheckinRemaining || 0,
          onGoCreate: () => {
            onClose?.();
            go("create");
          },
        }));
      }

      if (eco.quotaTiers.length) {
        const qList = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          ...eco.quotaTiers.map((q) => el("span", { class: "badge" + (q.remaining > 0 ? " badge-ok" : "") }, `${q.resolution} 剩 ${q.remaining}`))
        );
        const expiringText = formatExpiringQuotaText(eco.soonestExpiringGrant);
        const isUrgent = Boolean(
          eco.soonestExpiringGrant &&
          ((eco.soonestExpiringGrant.hoursLeft > 0 && eco.soonestExpiringGrant.hoursLeft <= 24) ||
            eco.soonestExpiringGrant.daysLeft <= 1)
        );
        wrap.appendChild(el("div", { class: "col", style: { gap: "5px" } },
          el("span", { class: "muted" }, "免费生图额度"),
          qList,
          eco.dailyCheckinRemaining > 0
            ? el("div", { class: "economy-daily-free-note" }, `含今日签到免费 1K 剩 ${eco.dailyCheckinRemaining} 张（24h 有效，优先消耗）`)
            : null,
          expiringText
            ? el("div", { class: "economy-expiring-badge" + (isUrgent ? " is-urgent" : "") },
                el("span", null, `⏳ ${expiringText}`),
                el("button", {
                  type: "button",
                  class: "economy-expiring-go-btn",
                  onClick: () => {
                    onClose?.();
                    go("create");
                  },
                }, "去生图")
              )
            : null
        ));
      }
    }
    const hint = economySyncHint(eco);
    if (hint) {
      wrap.appendChild(el("div", { class: "economy-hint" }, hint));
    }
    const activeAct = getCachedActiveActivity();
    if (activeAct) {
      const rewardHook = formatActivityRewardHook(activeAct);
      wrap.appendChild(el("button", {
        type: "button",
        class: "economy-activity-cta",
        title: activeAct.title,
        onClick: () => {
          onClose?.();
          void openActivitySubmitModal({ activity: activeAct });
        },
      },
        el("span", { class: "activity-seal" }, "活动"),
        el("span", { class: "economy-activity-cta-text" }, rewardHook ? `本周活动 · ${rewardHook} →` : "参与本周活动晒图免费领 1K →")
      ));
    } else {
      void loadSiteActivities({ swr: true });
    }
    wrap.appendChild(el("div", { class: "row", style: { justifyContent: "flex-end", paddingTop: "4px", borderTop: "1px solid var(--line)" } },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          await refreshTopbar();
          inkFeedback("已刷新");
        },
      }, "刷新"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => openWallet(`${siteBase.replace(/\/+$/, "")}/?view=wallet`),
      }, "充值钱包"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          onClose?.();
          go("settings", { anchor: "settings-account" });
        },
      }, "账户设置")
    ));
    return wrap;
  }

  function renderEconomyPopover(popEl, eco, siteBase) {
    clear(popEl);
    popEl.appendChild(el("div", { class: "economy-pop-head" },
      el("strong", null, "账户资产明细"),
      eco.offline ? el("span", { class: "badge badge-warn" }, "离线缓存") : null
    ));
    popEl.appendChild(buildEconomyDetailsNode(eco, siteBase, () => {
      if (typeof popEl.hidePopover === "function") {
        try { popEl.hidePopover(); } catch {}
      }
    }));
  }

  let cancelUpdateRestartGuard = null;
  let pendingRestartRetry = false;
  function clearUpdateRestartGuard() {
    if (typeof cancelUpdateRestartGuard === "function") {
      try { cancelUpdateRestartGuard(); } catch {}
      cancelUpdateRestartGuard = null;
    }
  }

  async function runImmediateUpdate() {
    if (updatingNow) return;
    const updBtn = document.getElementById("btn-update");
    const shouldRetryRestartDirectly = pendingRestartRetry;
    pendingRestartRetry = false;
    clearTimeout(updateFeedbackTimer);
    clearUpdateRestartGuard();
    updateFeedbackHold = false;
    updatingNow = true;
    let sseDisconnectedForApply = false;
    if (updBtn) {
      updBtn.classList.remove("hidden");
      setTopbarUpdateBtn("busy", shouldRetryRestartDirectly ? "正在重启…" : "准备更新…", shouldRetryRestartDirectly ? 100 : 6, shouldRetryRestartDirectly ? "正在应用新版本并重启客户端" : "正在检查并执行更新");
    }
    const triggerApplyRestart = async () => {
      setTopbarUpdateBtn("busy", "正在重启…", 100, "正在应用新版本并重启客户端");
      // #995: Disconnect the persistent /api/events SSE stream before asking
      // the backend to quit & swap binaries so shutdown never blocks on SSE.
      sseDisconnectedForApply = true;
      disconnectEvents();
      await api("POST", "/api/update/apply", undefined, { timeoutMs: 12000 });
      cancelUpdateRestartGuard = armUpdateRestartGuard(() => {
        cancelUpdateRestartGuard = null;
        updatingNow = false;
        pendingRestartRetry = true;
        updateFeedbackHold = true;
        connectEvents();
        const btn = document.getElementById("btn-update");
        if (btn) {
          btn.classList.remove("hidden");
          setTopbarUpdateBtn("error", "重启未完成，点击重试", 100, "自动重启耗时较长，请点右上角重试或手动重启软件");
        }
        toast("自动重启耗时较长，请点右上角重试或手动重启软件");
      }, 8000);
    };
    try {
      if (shouldRetryRestartDirectly) {
        await triggerApplyRestart();
        return;
      }
      const st = await api("GET", "/api/update", undefined, { noCache: true }).catch(() => latestUpdateStatus || {});
      let didResourceUpdate = false;
      if (st.resourceNew) {
        setTopbarUpdateBtn("busy", "更新资源中…", 10, "正在增量更新本地资源包");
        const r = await api("POST", "/api/update/resources");
        if (r?.updated) {
          didResourceUpdate = true;
        }
      }
      const afterRes = await api("GET", "/api/update", undefined, { noCache: true }).catch(() => st);
      if (afterRes.ready) {
        await triggerApplyRestart();
        return;
      }
      if (afterRes.available) {
        setTopbarUpdateBtn("busy", "下载更新…", Math.max(8, Number(afterRes.progress || 0)), "正在下载客户端新版安装包");
        if (!afterRes.downloading) {
          await api("POST", "/api/update/download");
        }
        const deadline = Date.now() + 10 * 60 * 1000;
        while (Date.now() < deadline) {
          await new Promise((r) => setTimeout(r, 600));
          const cur = await api("GET", "/api/update", undefined, { noCache: true }).catch(() => null);
          if (!cur) continue;
          if (cur.ready) {
            await triggerApplyRestart();
            return;
          }
          if (cur.downloading) {
            const pct = Math.max(0, Math.min(100, Number(cur.progress || 0)));
            setTopbarUpdateBtn("busy", pct > 0 ? `下载中 ${pct}%` : "下载更新…", pct, `正在下载新版 ${cur.latest || ""}`);
          }
          if (!cur.downloading && cur.error) {
            throw new Error(cur.error);
          }
          if (!cur.downloading && !cur.available) {
            break;
          }
        }
      }
      updatingNow = false;
      updateFeedbackHold = true;
      setTopbarUpdateBtn("done", didResourceUpdate ? "已更新" : "已是最新", 100, "更新已完成");
      updateFeedbackTimer = setTimeout(async () => {
        updateFeedbackHold = false;
        await refreshTopbar();
      }, 2000);
    } catch (e) {
      clearUpdateRestartGuard();
      if (sseDisconnectedForApply) {
        connectEvents();
      }
      updatingNow = false;
      updateFeedbackHold = true;
      setTopbarUpdateBtn("error", "更新失败，点击重试", 0, e?.message || "更新失败，点击重试");
      toast(e?.message || "重启升级失败，请稍后重试", { type: "error" });
      updateFeedbackTimer = setTimeout(async () => {
        updateFeedbackHold = false;
        await refreshTopbar();
      }, 4500);
    }
  }

  settingsNavBtn?.addEventListener("click", () => go("settings"));
  bindIntentPrefetch(settingsNavBtn, () => prefetchView("settings"));
  document.getElementById("btn-submit-plugin")?.addEventListener("click", () => {
    void import("./views/plugins-channels.js")
      .then(({ openExtensionSubmitModal }) => openExtensionSubmitModal(ctx, { channel: "plugin", role: "recommend" }))
      .catch((e) => toast(e?.message || "打开提交窗口失败"));
  });
  document.getElementById("btn-account")?.addEventListener("click", () => {
    if (!isLoggedIn()) {
      void openAuthPromptModal({
        mode: "feature",
        featureName: "同步账号资产与领取免费额度",
        allowByok: true,
      });
      return;
    }
    go("settings", { anchor: "settings-account" });
  });
  document.getElementById("btn-update")?.addEventListener("click", () => runImmediateUpdate());
  document.getElementById("btn-queue")?.addEventListener("click", async () => {
    const running = await api("GET", "/api/works?limit=12").catch(() => ({ items: [] }));
    const body = el("div", { class: "col" });
    const list = (running.items || []).filter((r) => r.status === "queued" || r.status === "running");
    if (!list.length) {
      body.appendChild(el("div", { class: "muted" }, "当前没有正在进行中的任务。"));
    } else {
      list.forEach((r) => {
        body.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", padding: "8px 10px" } },
          el("span", null, `${r.title || "创作"} · ${r.status}`),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { closeModal(); go("works", { openRun: r.id }); } }, "查看")
        ));
      });
    }
    showModal("后台生图队列", body, [el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "关闭")]);
  });

  let lastWalletReturnRefreshAt = 0;
  function handleWindowReturnToForeground() {
    if (document.visibilityState === "hidden") return;
    const now = Date.now();
    // #607: When returning from the external website wallet, bypass the 60s
    // focus throttle and both frontend/backend balance caches immediately.
    if (hasPendingExternalWalletReturn()) {
      if (now - lastWalletReturnRefreshAt < 1500) return;
      lastWalletReturnRefreshAt = now;
      clearPendingExternalWalletReturn();
      lastFocusRefresh = now;
      invalidateApiCache(["/api/account/balance"]);
      void refreshTopbar({
        account: false,
        balance: Boolean(lastKnownAcc?.loggedIn),
        queue: true,
        update: false,
        cached: false,
      }).finally(() => {
        notifyBalanceUpdated({ source: "wallet_return" });
      });
      return;
    }
    if (now - lastFocusRefresh < 60000) return;
    lastFocusRefresh = now;
    refreshTopbar({
      account: now - lastAccountRefreshAt > 300000,
      balance: Boolean(lastKnownAcc?.loggedIn),
      queue: true,
      update: false,
      cached: true,
    });
  }

  window.addEventListener("focus", handleWindowReturnToForeground);
  document.addEventListener("visibilitychange", handleWindowReturnToForeground);
  window.addEventListener(BALANCE_UPDATED_EVENT, (ev) => {
    const src = ev?.detail?.source || "";
    if (src === "wallet_qr") {
      invalidateApiCache(["/api/account/balance"]);
      void refreshTopbar({ account: false, balance: true, queue: false, update: false, cached: false });
    }
  });

  async function applyDeepLinkIntent(intent) {
    if (!intent || !intent.action) return false;
    if (intent.action === "studio") {
      const p = {};
      if (intent.style) p.style = intent.style;
      if (intent.layout) p.layout = intent.layout;
      if (intent.color) p.color = intent.color;
      if (intent.theme) p.theme = intent.theme;
      await go("create", p);
      return true;
    }
    if (intent.action === "comic" || intent.action === "novel") {
      await go("comic", {
        projectDir: intent.projectDir || intent.dir || "",
        tab: intent.tab || "",
        chapterKey: intent.chapterKey || "",
      });
      return true;
    }
    if (intent.action === "article") {
      await go("article");
      return true;
    }
    if (intent.action === "canvas") {
      await go("canvas");
      return true;
    }
    if (intent.action === "asset" && intent.code) {
      const code = String(intent.code).trim().toUpperCase();
      let tab = "styles";
      if (/^(SC|IG|SB|IP|EC)-/.test(code)) tab = "layouts";
      else if (/^C-\d+/.test(code)) tab = "colors";
      await go("atlas", { tab, q: code });
      return true;
    }
    return false;
  }

  async function takeRemix() {
    const result = await api("POST", "/api/remix/take", {}).catch(() => null);
    if (!result?.note) return;
    await go("remix", { note:result.note });
  }
  let jobQueueTimer = null;
  function scheduleJobQueueRefresh() {
    if (jobQueueTimer) return;
    jobQueueTimer = setTimeout(() => {
      jobQueueTimer = null;
      void refreshTopbar({ account: false, balance: false, queue: true, update: false });
    }, 200);
  }
  function flushJobQueueRefresh() {
    if (jobQueueTimer) {
      clearTimeout(jobQueueTimer);
      jobQueueTimer = null;
    }
  }

  onEvent((msg) => {
    if (msg.type === "xhs_remix" && window.__handrawBooted) {
      void takeRemix();
      return;
    }
    if (msg.type === "deeplink" && msg.data) {
      api("GET", "/api/deeplink/pending").catch(() => {});
      void applyDeepLinkIntent(msg.data);
      return;
    }
    if (msg.type === "resource_update" && updatingNow) {
      const done = Number(msg.data?.done || 0);
      const total = Number(msg.data?.total || 0);
      const pct = total > 0 ? Math.round((done / total) * 100) : 25;
      setTopbarUpdateBtn("busy", total > 0 ? `资源 ${done}/${total}` : "更新资源中…", pct, "正在增量更新本地资源包");
      return;
    }
    if (msg.type === "update") {
      invalidateApiCache(["/api/update"]);
      if (msg.data && typeof msg.data === "object") {
        // #249: progress ticks repaint only the update button.
        lastUpdateEventAt = Date.now();
        renderTopbarUpdate(msg.data);
      } else {
        refreshTopbar({ account: false, balance: false, queue: false, update: true });
      }
    } else if (msg.type === "account") {
      invalidateApiCache(["/api/resources/", "/api/models", "/api/mine/", "/api/account", "/api/site/"]);
      refreshTopbar({ account: true, balance: true, queue: false, update: false, cached: false });
    } else if (msg.type === "balance") {
      invalidateApiCache(["/api/resources/", "/api/models", "/api/mine/", "/api/account/balance", "/api/site/"]);
      void refreshTopbar({ account: false, balance: true, queue: false, update: false, cached: false }).finally(() => {
        notifyBalanceUpdated({ source: "sse_balance" });
      });
    } else if (msg.type === "job") {
      const doneLike = ["done", "partial", "failed", "canceled"].includes(msg.data?.status);
      if (doneLike) {
        flushJobQueueRefresh();
        refreshTopbar({ account: false, balance: false, queue: true, update: false });
      } else {
        scheduleJobQueueRefresh();
      }
    } else if (msg.type === "run") {
      const doneLike = ["done", "partial", "failed", "canceled"].includes(msg.data?.status);
      if (doneLike) {
        flushJobQueueRefresh();
        invalidateApiCache(["/api/works", "/api/account/balance", "/api/site/history"]);
      }
      refreshTopbar({ account: false, balance: doneLike && Boolean(lastKnownAcc?.loggedIn), queue: true, update: false, cached: false });
    }
    if (msg.type === "publisher" || msg.type === "extensions_version") {
      scheduleExtensionVersionCheck(400);
    }
    if (msg.type === "plugins") {
      invalidateApiCache(["/api/plugins", "/api/plugins/market"]);
      refreshNav();
    }
    if (msg.type === "skills") {
      invalidateApiCache(["/api/skills", "/api/skills/market"]);
    }
    if (msg.type === "resources_changed" || msg.type === "pack" || msg.type === "resource_published") {
      invalidateApiCache(["/api/resources/", "/api/mine/", "/api/site/discover"]);
      scheduleGalleryWarmup(400);
    }
    if (msg.type === "recipes") {
      invalidateApiCache(["/api/mine/recipes"]);
    }
    if (msg.type === "account" || msg.type === "balance") {
      invalidateApiCache(["/api/resources/", "/api/models", "/api/mine/", "/api/account/balance", "/api/site/"]);
      scheduleGalleryWarmup(400);
    }
    if (msg.type === "galleries") {
      invalidateApiCache(["/api/galleries", "/api/galleries/market"]);
      if (currentView === "atlas") go("atlas", currentParams);
    }
    if (msg.type === "prompt_packs") {
      invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
    }
    if (msg.type === "settings") {
      invalidateApiCache(["/api/settings", "/api/models", "/api/harnesses"]);
      if (msg.data?.theme) setColorScheme(msg.data.theme);
    }
    if (msg.type === "site_models_updated") {
      invalidateApiCache(["/api/models"]);
      void prefetchApi("/api/models");
    }
    if (msg.type === "discover_updated") {
      invalidateApiCache(["/api/site/discover"]);
    }
    if (msg.type === "windvane_updated") {
      invalidateApiCache(["/api/site/windvane"]);
    }
    if (msg.type === "activities_updated") {
      clearCachedActiveActivity();
      invalidateApiCache(["/api/site/activities"]);
    }
    if (msg.type === "inspirations_plaza_updated") {
      invalidateApiCache(["/api/site/inspirations"]);
    }
    if (msg.type === "site_history_updated") {
      invalidateApiCache(["/api/site/history"]);
    }
    if (msg.type === "site_collections_updated") {
      invalidateApiCache(["/api/site/collections"]);
    }
    if (msg.type === "creator_earnings_updated") {
      invalidateApiCache(["/api/site/creator-earnings"]);
    }
    if (msg.type === "plugin_market_updated") {
      invalidateApiCache(["/api/plugins/market"]);
    }
    if (msg.type === "gallery_market_updated") {
      invalidateApiCache(["/api/galleries/market"]);
    }
    if (msg.type === "skill_market_updated") {
      invalidateApiCache(["/api/skills/market"]);
    }
  });

  const isHelpCapture = new URLSearchParams(location.search).get("helpCapture") === "1";

  configureAuthGateHooks({
    onNavigate: (view, params) => go(view, params),
    onAuthChanged: async () => {
      await refreshTopbar({ account: true, balance: true, queue: false, update: false, cached: false });
    },
  });
  if (!isHelpCapture) {
    connectEvents();
    initPalette(ctx);
    startAutoShareTopbarSync();
  }
  // #391: Paint local navigation + persisted SQLite topbar snapshot + initial view
  // immediately without blocking on remote website login/balance timeouts.
  const [, , pendingDL] = await Promise.all([
    refreshNav({ allowSnapshot: true }),
    refreshTopbar({ local: true }),
    isHelpCapture ? Promise.resolve(null) : api("GET", "/api/deeplink/pending").catch(() => null),
  ]);

  if (!isHelpCapture) scheduleGalleryWarmup();
  const qView = new URLSearchParams(location.search).get("view");
  const rawInitial = ((location.hash && location.hash.slice(1)) || qView || "home").replace(/^\/+/, "");
  if (pendingDL?.pending && await applyDeepLinkIntent(pendingDL.pending)) {
    // Handled cold-start handraw:// deep link (#199)
  } else if (rawInitial === "settings-plugins") {
    await go("plugins");
  } else if (rawInitial.startsWith("settings-")) {
    await go("settings", { anchor: rawInitial });
  } else {
    await go(rawInitial);
  }
  window.addEventListener("hashchange", () => {
    const nextHash = String(location.hash || "").replace(/^#\/?/, "").trim();
    if (!nextHash || nextHash === currentView) return;
    if (nextHash === "settings-plugins") {
      void go("plugins");
      return;
    }
    if (nextHash.startsWith("settings-")) {
      void go("settings", { anchor: nextHash });
      return;
    }
    if (
      VIEWS[nextHash] ||
      nextHash === "novel" ||
      nextHash === "novel-studio" ||
      nextHash === "assets" ||
      nextHash === "library" ||
      nextHash === "gallery" ||
      nextHash.startsWith("dsh:") ||
      nextHash.startsWith("plugin:")
    ) {
      void go(nextHash);
    }
  });
  window.__handrawBooted = true;
  if (isHelpCapture) return;
  scheduleGlobalStylesheetPrefetch();
  await takeRemix();

  // Reconcile live account & economy in the background without blocking UI interaction.
  void refreshTopbar({ account: true, balance: true, queue: false, update: false, cached: false });
  scheduleExtensionVersionCheck(1800);

  const showedPrivacyGate = !settRes.settings?.privacyConsentVersion;
  if (showedPrivacyGate) {
    await openPrivacyConsentDialog(settRes.settings || {}, {
      initialGate: true,
      onAccepted: () => {
        refreshTopbar();
        if (currentView === "settings") go("settings", currentParams);
      },
    });
  }
  if (!showedPrivacyGate && !isLoggedIn()) {
    await openAuthPromptModal({
      mode: "welcome",
      allowByok: true,
    });
  }
}

// Prevent WebView2/Chromium from navigating to a fullscreen file:/// preview
// if an external file is dropped onto a modal or area without a custom drop handler (#881).
const hasDraggedFiles = (ev) => {
  const types = ev?.dataTransfer?.types;
  if (!types) return false;
  for (let i = 0; i < types.length; i++) {
    if (types[i] === "Files") return true;
  }
  return false;
};
window.addEventListener("dragover", (ev) => {
  if (!hasDraggedFiles(ev)) return;
  ev.preventDefault();
});
window.addEventListener("drop", (ev) => {
  if (!hasDraggedFiles(ev)) return;
  ev.preventDefault();
});

start();
