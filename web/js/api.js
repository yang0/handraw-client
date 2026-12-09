import {
  AUTH_CANCELED_MESSAGE,
  configureAuthGateHooks,
  createAuthCanceledError,
  ensureLoggedIn,
  evaluateRequestAuth,
  getAuthSnapshot,
  ingestAuthPayload,
  isAuthCanceledError,
  isLoggedIn,
  isSiteImageModelRef,
  openAuthPromptModal,
  setAuthState,
} from "./auth-gate.js";

export {
  AUTH_CANCELED_MESSAGE,
  configureAuthGateHooks,
  createAuthCanceledError,
  ensureLoggedIn,
  getAuthSnapshot,
  isAuthCanceledError,
  isLoggedIn,
  isSiteImageModelRef,
  openAuthPromptModal,
  setAuthState,
};

let token = "";

function readCookie(name) {
  const m = document.cookie.match(new RegExp("(?:^|; )" + name + "=([^;]*)"));
  return m ? decodeURIComponent(m[1]) : "";
}

export function getToken() {
  if (!token) token = readCookie("hw") || "";
  return token;
}

export function setToken(t) {
  if (t) token = t;
}

// #257: same-origin <img> requests already carry the HttpOnly=false "hw" cookie
// set on index.html/quick.html, so omitting the per-launch random "&t=" query
// keeps media URLs identical across restarts and preserves WebView2's HTTP cache.
function mediaTokenQuery() {
  const tok = getToken();
  if (!tok) return "";
  if (typeof document !== "undefined" && readCookie("hw") === tok) return "";
  return "&t=" + encodeURIComponent(tok);
}

const CACHEABLE_GET_PREFIXES = [
  "/api/resources/summary",
  "/api/resources/styles",
  "/api/resources/layouts",
  "/api/resources/colors",
  "/api/resources/tones",
  "/api/galleries",
  "/api/models",
  "/api/plugins",
  "/api/settings",
  "/api/mine/recipes",
  "/api/mine/styles",
  "/api/mine/layouts",
];
const API_GET_CACHE_TTL_MS = 45000;
const apiGetCache = new Map();
const apiGetInFlight = new Map();

function isCacheableGetPath(path) {
  const clean = String(path || "").split("?")[0];
  return CACHEABLE_GET_PREFIXES.includes(clean);
}

export function invalidateApiCache(prefixes = null) {
  if (!prefixes || !prefixes.length) {
    apiGetCache.clear();
    return;
  }
  for (const key of Array.from(apiGetCache.keys())) {
    if (prefixes.some((p) => key.startsWith(p))) {
      apiGetCache.delete(key);
    }
  }
}

let feErrorSentCount = 0;

export function reportClientError(payload = {}) {
  if (feErrorSentCount >= 60) return;
  feErrorSentCount++;
  try {
    const tok = getToken();
    if (!tok) return;
    fetch("/api/telemetry/event", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Token": tok,
      },
      body: JSON.stringify({
        event: "client_error",
        props: {
          category: String(payload.category || "js_error").slice(0, 40),
          severity: String(payload.severity || "").slice(0, 16),
          route: String(payload.route || "").slice(0, 120),
          location: String(payload.location || "").slice(0, 120),
          domain: String(payload.domain || "").slice(0, 80),
          status: Number(payload.status || 0) || 0,
          message: String(payload.message || "").slice(0, 240),
          stack: String(payload.stack || "").slice(0, 650),
        },
      }),
      keepalive: true,
    }).catch(() => {});
  } catch {}
}

const EXPECTED_4XX_CODES = new Set([
  "login_required",
  "token_scope_denied",
  "feature_not_enabled",
  "insufficient_cash",
  "asset_locked",
  "quote_expired",
  "quote_required",
  "endpoint_unavailable",
  "provider_unreachable",
  "provider_auth_failed",
  "provider_not_found",
  "provider_rate_limited",
  "conflict",
  "not_found",
]);

const EXPECTED_5XX_CODES = new Set([
  "harness_timeout",
  "site_timeout",
  "site_unreachable",
]);

let isPageUnloading = false;
if (typeof window !== "undefined") {
  window.addEventListener("beforeunload", () => { isPageUnloading = true; });
  window.addEventListener("pagehide", () => { isPageUnloading = true; });
}

export async function api(method, path, body, opts = {}) {
  const upperMethod = String(method || "GET").toUpperCase();
  const cleanPath = String(path || "").split("?")[0];

  // Unified bottom-layer auth gate (#375): intercept auth-requiring actions
  // locally BEFORE sending any request to the server.
  const gate = evaluateRequestAuth(upperMethod, cleanPath, body, opts);
  if (gate) {
    if (gate.kind === "silent") {
      return cloneData(gate.data);
    }
    if (gate.kind === "reject_silent") {
      throw createAuthCanceledError();
    }
    if (gate.kind === "prompt") {
      const ok = await openAuthPromptModal({
        mode: "feature",
        featureName: gate.featureName,
        allowByok: gate.allowByok,
      });
      if (!ok) {
        throw createAuthCanceledError();
      }
    }
  }

  const isMutation = upperMethod !== "GET" && upperMethod !== "HEAD";
  if (isMutation) {
    invalidateApiCache();
  }
  const canCache = upperMethod === "GET" && isCacheableGetPath(path);
  if (canCache) {
    const hit = apiGetCache.get(path);
    if (hit && Date.now() - hit.at < API_GET_CACHE_TTL_MS) {
      return cloneData(hit.data);
    }
    if (apiGetInFlight.has(path)) {
      return cloneData(await apiGetInFlight.get(path));
    }
  }

  const runFetch = async (allowAuthRetry = true) => {
    const fetchOpts = {
      method: upperMethod,
      headers: { "X-Handraw-Token": getToken() },
    };
    if (opts && opts.signal) {
      fetchOpts.signal = opts.signal;
    }
    if (body !== undefined && body !== null) {
      if (body instanceof FormData) {
        fetchOpts.body = body;
      } else {
        fetchOpts.headers["Content-Type"] = "application/json";
        fetchOpts.body = JSON.stringify(body);
      }
    }
    let resp;
    try {
      resp = await fetch(path, fetchOpts);
    } catch (netErr) {
      if (!isPageUnloading && netErr?.name !== "AbortError" && !cleanPath.startsWith("/api/telemetry")) {
        // Delay briefly so window quit / restart / OS sleep bursts do not emit
        // spurious loopback "Failed to fetch" error floods (#202).
        const msg = netErr?.message || "Network request failed";
        setTimeout(() => {
          if (isPageUnloading || document.visibilityState === "hidden" || navigator.onLine === false) return;
          reportClientError({
            category: "api_network",
            severity: "warn",
            route: `${upperMethod} ${cleanPath}`,
            message: msg,
          });
        }, 300);
      }
      throw netErr;
    }
    const txt = await resp.text();
    let data = null;
    try {
      data = txt ? JSON.parse(txt) : null;
    } catch {
      data = { error: txt };
    }
    if (!resp.ok) {
      // Mid-session token expiration or missed auth gate: flip auth state to
      // signed-out, prompt friendly re-login, and replay once upon success (#375).
      if (
        resp.status === 401 &&
        data?.code === "login_required" &&
        allowAuthRetry &&
        !opts?.skipAuthGate &&
        !opts?.silentAuth &&
        !cleanPath.startsWith("/api/account")
      ) {
        setAuthState({ loggedIn: false });
        const relogged = await openAuthPromptModal({
          mode: "feature",
          featureName: "当前操作",
          allowByok: true,
        });
        if (relogged) {
          return runFetch(false);
        }
        throw createAuthCanceledError();
      }
      const err = new Error((data && data.error) || `请求失败（${resp.status}）`);
      err.status = resp.status;
      err.code = data && data.code;
      err.data = data;
      err.conflictTarget = data && data.conflictTarget;
      err.__isApiError = true;
      rememberRecentApiError(err.message);
      if (!cleanPath.startsWith("/api/telemetry")) {
        if (resp.status >= 500 && !EXPECTED_5XX_CODES.has(String(err.code || ""))) {
          reportClientError({
            category: "api_5xx",
            severity: "error",
            route: `${upperMethod} ${cleanPath}`,
            status: resp.status,
            message: err.message,
          });
        } else if (
          (resp.status === 403 || (resp.status === 404 && upperMethod !== "GET")) &&
          !EXPECTED_4XX_CODES.has(String(err.code || ""))
        ) {
          reportClientError({
            category: "api_protocol_4xx",
            severity: "warn",
            route: `${upperMethod} ${cleanPath}`,
            status: resp.status,
            message: err.message,
          });
        }
      }
      throw err;
    }
    ingestAuthPayload(cleanPath, data);
    if (canCache) {
      apiGetCache.set(path, { at: Date.now(), data });
    }
    return data;
  };

  if (!canCache) {
    return runFetch();
  }
  const p = runFetch();
  apiGetInFlight.set(path, p);
  try {
    return cloneData(await p);
  } finally {
    if (apiGetInFlight.get(path) === p) apiGetInFlight.delete(path);
  }
}

export function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  if (attrs && typeof attrs === "object") {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === "class") node.className = v;
      else if (k === "style" && typeof v === "object") Object.assign(node.style, v);
      else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2).toLowerCase(), v);
      else if (k === "dataset" && typeof v === "object") Object.assign(node.dataset, v);
      else if (v === true) node.setAttribute(k, "");
      else node.setAttribute(k, String(v));
    }
  }
  const append = (c) => {
    if (c === undefined || c === null || c === false) return;
    if (Array.isArray(c)) c.forEach(append);
    else if (c instanceof Node) node.appendChild(c);
    else node.appendChild(document.createTextNode(String(c)));
  };
  children.forEach(append);
  return node;
}

export function clear(node) {
  while (node.firstChild) node.removeChild(node.firstChild);
}

// Track recent API errors so even callers passing plain `e?.message` to `toast()`
// automatically receive the unified persistent, copyable error toast (#396).
const recentApiErrors = [];
function rememberRecentApiError(text) {
  const clean = String(text || "").trim();
  if (!clean) return;
  const now = Date.now();
  recentApiErrors.push({ text: clean, at: now });
  while (recentApiErrors.length > 24 || (recentApiErrors.length && now - recentApiErrors[0].at > 15000)) {
    recentApiErrors.shift();
  }
}

function matchedRecentApiError(text) {
  const clean = String(text || "").trim();
  if (!clean) return false;
  const now = Date.now();
  for (let i = recentApiErrors.length - 1; i >= 0; i--) {
    if (now - recentApiErrors[i].at > 15000) continue;
    if (recentApiErrors[i].text === clean || clean.includes(recentApiErrors[i].text)) {
      return true;
    }
  }
  return false;
}

const ERROR_TOAST_HINT_RE = /(失败|报错|错误|异常|无法|无效|超时|不可用|被拒绝|不存在|未找到|未配置|未开启|格式异常|解析失败|中断|崩溃|不足|无权限|denied|failed|error\b|timeout|timed out|invalid|not found|exception|http\s*[45]\d\d)/i;
const SUCCESS_PREFIX_RE = /^(?:[✅✓✔🎉🚀📥✨]+\s*)?(?:已保存|已完成|已复制|已同步|已删除|已清空|已切换|已加载|已载入|已导出|已添加|已移除|已启用|已关闭|已取消|已结束|已重置|已创建|已更新|已写入|已提交|已启动|已暂停|拆解完成|生成完成|发布成功|签到成功)/;

export function isErrorToastMessage(msg, opts = {}) {
  const explicit = String(opts?.type || opts?.kind || opts?.level || "").trim().toLowerCase();
  if (explicit === "error" || explicit === "err" || explicit === "danger") return true;
  if (explicit === "success" || explicit === "info" || explicit === "ok") return false;
  if (opts?.persistent === true) return true;
  if (msg instanceof Error || Boolean(msg && typeof msg === "object" && msg.__isApiError)) return true;
  const text = String(msg || "").trim();
  if (!text) return false;
  if (matchedRecentApiError(text)) return true;
  if (SUCCESS_PREFIX_RE.test(text) && !/(失败|报错|错误|异常)/.test(text)) return false;
  return ERROR_TOAST_HINT_RE.test(text);
}

export function toastError(errOrMsg, opts = {}) {
  return toast(errOrMsg, { ...opts, type: "error" });
}

export function toast(msg, opts = {}) {
  if (!msg || isAuthCanceledError(msg)) return null;
  const reg = document.getElementById("toast-region");
  if (!reg) return null;
  const text = (msg instanceof Error ? (msg.message || String(msg)) : String(msg)).trim();
  if (!text) return null;

  const isErr = isErrorToastMessage(msg, opts);
  const persistent = Boolean(opts.persistent === true || (isErr && opts.persistent !== false));

  if (isErr) {
    // Deduplicate identical open error toast so retries don't spam the corner.
    const existing = Array.from(reg.querySelectorAll(".toast-error")).find((n) => n.dataset?.toastText === text);
    if (existing) {
      existing.classList.remove("is-pulse");
      try { void existing.offsetWidth; } catch {}
      existing.classList.add("is-pulse");
      return existing;
    }
    const openErrs = Array.from(reg.querySelectorAll(".toast-error"));
    while (openErrs.length >= 4) {
      const oldest = openErrs.shift();
      oldest?.remove();
    }

    const closeBtn = el("button", {
      type: "button",
      class: "toast-close-btn",
      "aria-label": "关闭错误提示",
      title: "关闭",
      onClick: () => t.remove(),
    }, "✕");

    const copyBtn = el("button", {
      type: "button",
      class: "btn btn-sm toast-copy-btn",
      title: "复制完整报错内容",
      onClick: async () => {
        const ok = await copyText(text).catch(() => false);
        copyBtn.textContent = ok ? "✓ 已复制" : "复制失败";
        setTimeout(() => {
          if (copyBtn.isConnected) copyBtn.textContent = "📋 复制";
        }, 1800);
      },
    }, "📋 复制");

    const actionBtn = opts.actionLabel && typeof opts.onAction === "function"
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary toast-action-btn",
          onClick: async () => {
            t.remove();
            try { await opts.onAction(); } catch (err) {
              if (!isAuthCanceledError(err)) toast(err, { type: "error" });
            }
          },
        }, opts.actionLabel)
      : null;

    const headTitle = String(opts.title || "").trim() || "操作出错（可复制排查）";
    const t = el("div", {
      class: "toast toast-error" + (actionBtn ? " toast-with-action" : ""),
      role: "alert",
      "aria-live": "assertive",
      dataset: { toastText: text, toastKind: "error" },
    },
      el("div", { class: "toast-error-head" },
        el("span", { class: "toast-error-title" }, `⚠ ${headTitle}`),
        el("div", { class: "toast-error-controls" }, copyBtn, closeBtn)
      ),
      el("div", { class: "toast-error-msg" }, text),
      actionBtn ? el("div", { class: "toast-error-foot" }, actionBtn) : null
    );
    reg.appendChild(t);
    if (!persistent && Number(opts.duration) > 0) {
      setTimeout(() => t.remove(), Math.max(4000, Number(opts.duration)));
    }
    return t;
  }

  const autoDur = opts.actionLabel ? 5500 : Math.max(3600, Math.min(7200, text.length * 75));
  const duration = Math.max(1500, Number(opts.duration) || autoDur);
  const t = el("div", {
    class: "toast" + (opts.actionLabel ? " toast-with-action" : ""),
    role: "status",
    dataset: { toastKind: "info" },
  },
    el("span", { class: "toast-msg-text" }, text),
    opts.actionLabel && typeof opts.onAction === "function"
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary toast-action-btn",
          onClick: async () => {
            t.remove();
            try { await opts.onAction(); } catch (err) {
              if (!isAuthCanceledError(err)) toast(err, { type: "error" });
            }
          },
        }, opts.actionLabel)
      : null
  );
  reg.appendChild(t);
  if (!persistent) {
    let remaining = duration;
    let startedAt = Date.now();
    let timer = setTimeout(() => t.remove(), remaining);
    t.addEventListener("mouseenter", () => {
      if (timer) {
        clearTimeout(timer);
        timer = null;
        remaining = Math.max(900, remaining - (Date.now() - startedAt));
      }
    });
    t.addEventListener("mouseleave", () => {
      if (!timer && t.isConnected) {
        startedAt = Date.now();
        timer = setTimeout(() => t.remove(), remaining);
      }
    });
  }
  return t;
}

const MAX_DISPLAY_IMAGE_WIDTH = 960;

function clampDisplayImageWidth(width, fallback = 480) {
  const n = Number(width);
  if (!Number.isFinite(n) || n <= 0) return fallback;
  return Math.max(48, Math.min(MAX_DISPLAY_IMAGE_WIDTH, Math.round(n)));
}

export function packImg(rel, width = 480) {
  const w = clampDisplayImageWidth(width, 480);
  if (!rel) return "/img/logo.svg";
  if (rel.startsWith("http") || rel.startsWith("/") || rel.startsWith("data:")) return galleryImg(rel, w);
  if (!rel.startsWith("images/")) return localImg(rel, w);
  const clean = "/" + rel.replace(/^\/+/, "");
  return remoteThumb(clean, w);
}

export function imgCacheKey(im) {
  if (!im || typeof im !== "object") return "";
  if (im.sha256) return String(im.sha256).slice(0, 12);
  if (im.updatedAt) return String(im.updatedAt);
  if (im.id) return String(im.id);
  return "";
}

export function localRawImg(p, version = "") {
  if (!p) return "/img/logo.svg";
  if (p.startsWith("/files/") || p.startsWith("http") || p.startsWith("data:")) return p;
  if (p.startsWith("images/")) return packImg(p);
  const vq = version ? "&v=" + encodeURIComponent(version) : "";
  return "/files/local?p=" + encodeURIComponent(p) + vq + mediaTokenQuery();
}

export function localImg(p, width = MAX_DISPLAY_IMAGE_WIDTH, version = "") {
  if (!p) return "/img/logo.svg";
  if (p.startsWith("/files/") || p.startsWith("http") || p.startsWith("data:")) return p;
  const w = clampDisplayImageWidth(width, MAX_DISPLAY_IMAGE_WIDTH);
  if (p.startsWith("images/")) return packImg(p, Math.min(480, w));
  const vq = version ? "&v=" + encodeURIComponent(version) : "";
  return "/files/local?p=" + encodeURIComponent(p) + "&w=" + encodeURIComponent(w) + vq + mediaTokenQuery();
}

export function galleryImg(url, width = 480) {
  if (!url) return "/img/logo.svg";
  const w = clampDisplayImageWidth(width, 480);
  if (url.startsWith("data:")) return url;
  if (url.startsWith("http://") || url.startsWith("https://")) return remoteThumb(url, w);
  if (url.startsWith("/files/remote")) {
    let out = url.replace(/([?&]w=)\d+/i, (_, pfx) => pfx + w);
    if (!/[?&]w=/.test(out)) out += (out.includes("?") ? "&" : "?") + "w=" + encodeURIComponent(w);
    if (!/[?&]t=/.test(out)) {
      const tq = mediaTokenQuery();
      if (tq) out += (out.includes("?") ? tq : "?" + tq.slice(1));
    }
    return out;
  }
  if (url.startsWith("/api/galleries/")) {
    const tq = mediaTokenQuery();
    if (!tq) return url;
    return url + (url.includes("?") ? tq : "?" + tq.slice(1));
  }
  if (/^\/(?:images|uploads|generated|avatars)\//.test(url)) return remoteThumb(url, w);
  if (url.startsWith("/")) return url;
  return packImg(url, w);
}

function isProxiedSiteImageURL(rawUrl, siteBase = "") {
  try {
    const u = new URL(rawUrl);
    const host = (u.hostname || "").toLowerCase();
    if (host === "handraw-style.com" || host.endsWith(".handraw-style.com")) return true;
    if (siteBase) {
      const bu = new URL(siteBase);
      if (bu.hostname && host === bu.hostname.toLowerCase()) return true;
    }
    return false;
  } catch {
    return false;
  }
}

export function remoteThumb(src, width = 480, siteBase = "") {
  if (!src) return "/img/logo.svg";
  if (src.startsWith("/img/") || src.startsWith("/files/") || src.startsWith("data:")) return src;
  const w = clampDisplayImageWidth(width, 480);
  let full = src;
  const isRel = src.startsWith("/") && !src.startsWith("//");
  if (isRel) {
    full = (siteBase ? siteBase.replace(/\/+$/, "") : "") + src;
  }
  if (!full.startsWith("http://") && !full.startsWith("https://") && !full.startsWith("/")) {
    return src;
  }
  // Only route site-hosted media through /files/remote; third-party URLs
  // (e.g. pbs.twimg.com) are rejected with 403 by /files/remote (#193), and
  // non-media same-site HTML pages (e.g. /?view=work&id=...) must never be
  // proxied as images (#339).
  if (!isRel && !isProxiedSiteImageURL(full, siteBase)) {
    return full;
  }
  try {
    const parsedPath = isRel ? src.split("?")[0] : new URL(full).pathname;
    if (!/^\/(?:images|uploads|generated|avatars)\//.test(parsedPath)) {
      return "";
    }
  } catch {
    return "";
  }
  return `/files/remote?url=${encodeURIComponent(full)}&w=${encodeURIComponent(w)}${mediaTokenQuery()}`;
}

function stripRetryParam(rawUrl) {
  try {
    const u = new URL(rawUrl, location.origin);
    u.searchParams.delete("_r");
    return u.origin === location.origin ? (u.pathname + u.search) : u.href;
  } catch {
    return String(rawUrl || "").replace(/([?&])_r=[^&]*(&?)/g, (_, p1, p2) => (p2 ? p1 : "")).replace(/[?&]$/, "");
  }
}

function appendRetryParam(baseUrl, attempt) {
  const sep = baseUrl.includes("?") ? "&" : "?";
  return `${baseUrl}${sep}_r=${encodeURIComponent(`${attempt}_${Date.now()}`)}`;
}

// bindRemoteImgRetry adds automatic backoff retries and a click-to-retry
// placeholder for proxied remote images so transient 502/503 or slow-link
// glitches recover smoothly instead of leaving broken icons or deleting <img> (#321).
export function bindRemoteImgRetry(img, {
  retries = 2,
  placeholderText = "图片加载失败 · 点击重试",
} = {}) {
  if (!img || img._remoteRetryBound) return img;
  img._remoteRetryBound = true;
  img.dataset.localFallback = "1";

  let attempts = 0;
  let retryTimer = null;
  let trackedBase = stripRetryParam(img.getAttribute("src") || "");
  let placeholder = null;

  const clearTimer = () => {
    if (retryTimer) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
  };

  img.addEventListener("load", () => {
    clearTimer();
    attempts = 0;
    trackedBase = stripRetryParam(img.getAttribute("src") || "");
  });

  img.addEventListener("error", () => {
    if (!img.isConnected) return;
    const currentAttr = String(img.getAttribute("src") || "").trim();
    if (!currentAttr || currentAttr.startsWith("data:") || currentAttr.startsWith("blob:") || currentAttr.endsWith("/img/logo.svg")) {
      return;
    }
    const baseSrc = stripRetryParam(currentAttr);
    if (baseSrc !== trackedBase) {
      trackedBase = baseSrc;
      attempts = 0;
    }
    if (attempts < retries) {
      attempts += 1;
      const delay = attempts === 1 ? 900 : 2200;
      clearTimer();
      retryTimer = setTimeout(() => {
        retryTimer = null;
        if (!img.isConnected) return;
        if (stripRetryParam(img.getAttribute("src") || "") !== baseSrc) return;
        img.src = appendRetryParam(baseSrc, attempts);
      }, delay);
      return;
    }
    // Exhausted automatic retries: report once and show a click-to-retry placeholder
    // matching the image's box class/aspect ratio so masonry layout stays intact.
    if (navigator.onLine !== false) {
      const route = baseSrc.startsWith("/files/remote")
        ? "/files/remote"
        : (baseSrc.startsWith("/files/pack/") ? baseSrc.slice(0, 96) : "external_media");
      reportClientError({
        category: "media_broken",
        severity: "warn",
        route,
        location: location.hash || "#home",
        domain: "handraw-style.com",
        message: `img load failed after ${retries} retries (${route})`,
      });
    }
    if (!placeholder) {
      placeholder = el("button", {
        type: "button",
        class: img.className || "style-thumb",
        style: {
          display: "grid",
          placeItems: "center",
          border: "none",
          cursor: "pointer",
          padding: "12px",
          fontSize: "12px",
          color: "var(--ink-muted, var(--muted))",
          background: "var(--surface-2)",
          aspectRatio: img.style.aspectRatio || "4 / 3",
          width: "100%",
        },
        title: "点击重新加载图片",
        onClick: (ev) => {
          ev.preventDefault();
          ev.stopPropagation();
          attempts = 0;
          trackedBase = baseSrc;
          img.src = appendRetryParam(baseSrc, "manual");
          placeholder.replaceWith(img);
        },
      }, placeholderText);
    }
    img.replaceWith(placeholder);
  });

  img.restoreRemoteImg = () => {
    clearTimer();
    attempts = 0;
    if (placeholder && placeholder.isConnected) {
      placeholder.replaceWith(img);
    }
  };

  return img;
}

// bindLocalImgFallback handles missing/moved local user files gracefully
// (optional fallbackSrc retry -> clean placeholder or compact logo) and marks
// data-local-fallback="1" so expected local deletions don't trigger media_broken (#372).
export function bindLocalImgFallback(img, {
  fallbackSrc = "",
  placeholderText = "本地原图已移动或删除",
  compact = false,
} = {}) {
  if (!img || img._localFallbackBound) return img;
  img._localFallbackBound = true;
  img.dataset.localFallback = "1";

  let triedFallback = false;
  img.addEventListener("error", () => {
    if (!img.isConnected) return;
    const cur = String(img.getAttribute("src") || "").trim();
    if (!cur || cur.startsWith("data:") || cur.endsWith("/img/logo.svg")) return;
    if (!triedFallback && fallbackSrc && fallbackSrc !== cur) {
      triedFallback = true;
      img.src = fallbackSrc;
      return;
    }
    if (compact) {
      img.src = "/img/logo.svg";
      return;
    }
    const ph = el("div", {
      class: `${img.className || "style-thumb"} muted`.trim(),
      style: {
        display: "grid",
        placeItems: "center",
        fontSize: "12px",
        padding: "10px",
        textAlign: "center",
        background: "var(--surface-2)",
      },
    }, placeholderText);
    img.replaceWith(ph);
  });

  return img;
}

// toWebp encodes an image as a WebP data URL for sharing (docs/sharing-v2.md:
// long edge <= maxEdge, quality 0.85). square crops to the centre square.
// Resolves "" when the WebView cannot encode WebP; the backend then falls back.
export function toWebp(src, { maxEdge = 2048, quality = 0.85, square = false } = {}) {
  return new Promise((resolve) => {
    const img = new Image();
    img.decoding = "async";
    img.onload = () => {
      let sx = 0, sy = 0, sw = img.naturalWidth, sh = img.naturalHeight;
      if (square) {
        const side = Math.min(sw, sh);
        sx = (sw - side) / 2; sy = (sh - side) / 2; sw = sh = side;
      }
      const scale = Math.min(1, maxEdge / Math.max(sw, sh));
      const canvas = document.createElement("canvas");
      canvas.width = Math.max(1, Math.round(sw * scale));
      canvas.height = Math.max(1, Math.round(sh * scale));
      canvas.getContext("2d").drawImage(img, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
      const url = canvas.toDataURL("image/webp", quality);
      resolve(url.startsWith("data:image/webp") ? url : "");
    };
    img.onerror = () => resolve("");
    img.src = src;
  });
}

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const ta = el("textarea", { style: { position: "fixed", opacity: "0" } }, text);
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}

export function money(cents) {
  return "¥" + (Number(cents || 0) / 100).toFixed(2);
}

export function openURL(url) {
  return api("POST", "/api/open", { url });
}

export function cloneData(val) {
  if (typeof structuredClone === "function") return structuredClone(val);
  return val === undefined ? undefined : JSON.parse(JSON.stringify(val));
}

export function hasOwn(obj, key) {
  return Object.prototype.hasOwnProperty.call(obj || {}, key);
}

export function randomId() {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === "x" ? r : (r & 0x3) | 0x8).toString(16);
  });
}

export function setColorScheme(mode) {
  const meta = document.querySelector('meta[name="color-scheme"]');
  if (mode === "light" || mode === "dark") {
    try { localStorage.setItem("color-scheme", mode); } catch {}
    if (meta) meta.content = mode;
    document.documentElement.setAttribute("data-color-scheme", mode);
  } else {
    try { localStorage.removeItem("color-scheme"); } catch {}
    if (meta) meta.content = "light dark";
    document.documentElement.removeAttribute("data-color-scheme");
  }
}

export function openDialogModal(dlg) {
  if (!dlg) return;
  if (typeof dlg.showModal === "function") {
    if (!dlg.open) dlg.showModal();
    return;
  }
  dlg.setAttribute("open", "");
  if (!dlg._fallbackBackdrop) {
    const bd = document.createElement("div");
    bd.className = "dialog-fallback-backdrop";
    bd.addEventListener("click", () => {
      if (dlg.getAttribute("closedby") !== "none") closeDialogModal(dlg, "");
    });
    document.body.appendChild(bd);
    dlg._fallbackBackdrop = bd;
  }
  if (!dlg._fallbackKeydown) {
    dlg._fallbackKeydown = (e) => {
      if (e.key !== "Escape") return;
      if (!dlg.hasAttribute("open")) return;
      if (dlg.getAttribute("closedby") === "none") {
        dlg.dispatchEvent(new Event("cancel", { cancelable: true }));
        return;
      }
      e.preventDefault();
      closeDialogModal(dlg, "");
    };
    window.addEventListener("keydown", dlg._fallbackKeydown);
  }
}

export function closeDialogModal(dlg, returnValue = "") {
  if (!dlg) return;
  if (typeof dlg.close === "function") {
    if (dlg.open) dlg.close(returnValue);
    return;
  }
  if (!dlg.hasAttribute("open")) return;
  dlg.returnValue = returnValue;
  dlg.removeAttribute("open");
  if (dlg._fallbackBackdrop) {
    dlg._fallbackBackdrop.remove();
    dlg._fallbackBackdrop = null;
  }
  if (dlg._fallbackKeydown) {
    window.removeEventListener("keydown", dlg._fallbackKeydown);
    dlg._fallbackKeydown = null;
  }
  dlg.dispatchEvent(new Event("close"));
}

export function installDialogLightDismiss() {
  if (typeof HTMLDialogElement !== "undefined" && "closedBy" in HTMLDialogElement.prototype) return;
  const outside = (e, dialog) => {
    const r = dialog.getBoundingClientRect();
    return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  };
  for (const dialog of document.querySelectorAll('dialog[closedby="any"]')) {
    let pressedOutside = false;
    dialog.addEventListener("pointerdown", (e) => { pressedOutside = outside(e, dialog); });
    dialog.addEventListener("pointerup", (e) => {
      if (pressedOutside && outside(e, dialog)) closeDialogModal(dialog, "");
    });
    // Fallback for <form method="dialog"> submit buttons when HTMLDialogElement is unavailable
    if (typeof dialog.close !== "function") {
      dialog.addEventListener("submit", (e) => {
        if (e.target && e.target.getAttribute("method") === "dialog") {
          e.preventDefault();
          closeDialogModal(dialog, "");
        }
      });
    }
  }
}

let _activeModalCleanup = null;

export function showModal(title, bodyNode, footerNodes = [], opts = {}) {
  const dlg = document.getElementById("app-dialog");
  const headEl = dlg.querySelector(".modal-head");
  const titleEl = document.getElementById("app-dialog-title");
  const bodyEl = document.getElementById("app-dialog-body");
  const footEl = document.getElementById("app-dialog-foot");
  if (_activeModalCleanup) {
    try { _activeModalCleanup(); } catch {}
    _activeModalCleanup = null;
  }
  dlg.className = "modal" + (opts.className ? " " + opts.className : "");
  if (headEl) headEl.hidden = Boolean(opts.hideHeader);
  footEl.hidden = Boolean(opts.hideFooter);
  bodyEl.classList.toggle("modal-body-flush", Boolean(opts.flush));
  titleEl.textContent = title || "";
  clear(bodyEl);
  clear(footEl);
  if (bodyNode) bodyEl.appendChild(bodyNode);
  for (const fn of footerNodes) footEl.appendChild(fn);
  if (typeof opts.onClose === "function") {
    const fn = opts.onClose;
    const handler = () => {
      if (_activeModalCleanup === cleanup) _activeModalCleanup = null;
      fn();
    };
    const cleanup = () => {
      dlg.removeEventListener("close", handler);
      fn();
    };
    _activeModalCleanup = cleanup;
    dlg.addEventListener("close", handler, { once: true });
  }
  dlg.returnValue = "";
  openDialogModal(dlg);
  return dlg;
}

export function closeModal() {
  const dlg = document.getElementById("app-dialog");
  if (dlg && (dlg.open || dlg.hasAttribute("open"))) {
    dlg.returnValue = "";
    closeDialogModal(dlg, "");
  }
}

export function showStackedModal(title, bodyNode, footerNodes = [], opts = {}) {
  const dlg = el("dialog", { class: "modal" + (opts.className ? " " + opts.className : "") });
  const closeSelf = () => { closeDialogModal(dlg, ""); };
  const closeBtn = el("button", { type: "button", class: "icon-btn modal-close", "aria-label": "关闭", onClick: closeSelf }, "✕");
  const head = el("header", { class: "modal-head" },
    el("h2", { class: "modal-title" }, title || ""),
    closeBtn
  );
  if (opts.hideHeader) head.hidden = true;
  const body = el("div", { class: "modal-body" + (opts.flush ? " modal-body-flush" : "") });
  if (bodyNode) body.appendChild(bodyNode);
  const foot = el("footer", { class: "modal-foot" });
  if (opts.hideFooter) foot.hidden = true;
  for (const fn of footerNodes) foot.appendChild(fn);
  dlg.appendChild(el("div", { class: "modal-inner" }, head, body, foot));
  dlg.addEventListener("close", () => {
    try { opts.onClose?.(); } catch {}
    dlg.remove();
  }, { once: true });
  document.body.appendChild(dlg);
  openDialogModal(dlg);
  dlg._closeSelf = closeSelf;
  return dlg;
}

const listeners = new Set();
export function onEvent(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

let es = null;
export function connectEvents() {
  if (es) return;
  const openES = () => {
    if (es) return;
    es = new EventSource("/api/events?t=" + encodeURIComponent(getToken()));
    es.onmessage = (e) => {
      try {
        const msg = JSON.parse(e.data);
        for (const fn of listeners) fn(msg);
      } catch {}
    };
  };
  if (document.readyState === "complete") openES();
  else window.addEventListener("load", openES, { once: true });
}
