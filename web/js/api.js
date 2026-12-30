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

import {
  inkFeedback,
  initInkInteractionTracker,
  pulseAnchor,
} from "./ink-feedback.js";

export {
  AUTH_CANCELED_MESSAGE,
  configureAuthGateHooks,
  createAuthCanceledError,
  ensureLoggedIn,
  getAuthSnapshot,
  inkFeedback,
  initInkInteractionTracker,
  isAuthCanceledError,
  isLoggedIn,
  isSiteImageModelRef,
  openAuthPromptModal,
  pulseAnchor,
  setAuthState,
};

let token = "";

function readCookie(name) {
  if (typeof document === "undefined") return "";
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

// Per-endpoint GET cache & stale-while-revalidate (SWR) policy (#469).
// exact=true matches only the bare path (ignoring query string); exact=false matches prefix.
const CACHEABLE_GET_RULES = [
  { path: "/api/resources/summary", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/resources/styles", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/resources/layouts", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/resources/colors", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/resources/tones", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/galleries", exact: true, freshMs: 45000, staleMs: 600000 },
  { path: "/api/galleries/packs", exact: true, freshMs: 120000, staleMs: 600000 },
  { path: "/api/galleries/market", exact: true, freshMs: 120000, staleMs: 600000 },
  { path: "/api/resources/assets", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/mine/assets", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/mine/asset-categories", exact: true, freshMs: 45000, staleMs: 600000 },
  { path: "/api/prompt-packs", exact: true, freshMs: 45000, staleMs: 600000 },
  { path: "/api/prompt-packs/market", exact: true, freshMs: 120000, staleMs: 600000 },
  { path: "/api/models", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/harnesses", exact: true, freshMs: 45000, staleMs: 300000 },
  { path: "/api/plugins", exact: true, freshMs: 45000, staleMs: 600000 },
  { path: "/api/plugins/market", exact: true, freshMs: 120000, staleMs: 600000 },
  { path: "/api/skills", exact: true, freshMs: 45000, staleMs: 600000 },
  { path: "/api/skills/market", exact: true, freshMs: 120000, staleMs: 600000 },
  { path: "/api/settings", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/mine/recipes", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/mine/styles", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/mine/layouts", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/works", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/works/org", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/asset-kits", exact: true, freshMs: 25000, staleMs: 300000 },
  { path: "/api/viral", exact: true, freshMs: 15000, staleMs: 180000 },
  { path: "/api/viral/radar/overview", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/viral/sources", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/topic-editors", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/writers", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/article/vault/tree", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/canvas/projects", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/inspirations", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/docs/canvas", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/docs/article", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/docs/template", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/account", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/account/balance", exact: true, freshMs: 20000, staleMs: 180000 },
  { path: "/api/update", exact: true, freshMs: 15000, staleMs: 180000 },
  { path: "/api/mcp/servers", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/site/discover", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/site/windvane", exact: true, freshMs: 60000, staleMs: 600000 },
  { path: "/api/site/activities", exact: true, freshMs: 60000, staleMs: 300000 },
  { path: "/api/site/inspirations", exact: true, freshMs: 30000, staleMs: 300000 },
  { path: "/api/site/history", exact: true, freshMs: 45000, staleMs: 300000 },
  { path: "/api/site/collections", exact: true, freshMs: 45000, staleMs: 300000 },
  { path: "/api/site/creator-earnings", exact: true, freshMs: 45000, staleMs: 300000 },
];
const GALLERY_ITEMS_CACHE_RULE = { freshMs: 60000, staleMs: 600000 };
const ASSET_KIT_DETAIL_CACHE_RULE = { freshMs: 25000, staleMs: 300000 };
const API_GET_CACHE_MAX_ENTRIES = 180;
const apiGetCache = new Map();
const apiGetInFlight = new Map();
const apiGetBgInFlight = new Set();

function matchCacheableGetRule(path) {
  const clean = String(path || "").split("?")[0];
  for (const rule of CACHEABLE_GET_RULES) {
    if (rule.exact ? clean === rule.path : clean.startsWith(rule.path)) {
      return rule;
    }
  }
  if (/^\/api\/galleries\/[^/]+\/items$/.test(clean)) {
    return GALLERY_ITEMS_CACHE_RULE;
  }
  if (/^\/api\/asset-kits\/[^/]+$/.test(clean)) {
    return ASSET_KIT_DETAIL_CACHE_RULE;
  }
  return null;
}

function hasRefreshQueryParam(path) {
  const idx = String(path || "").indexOf("?");
  if (idx < 0) return false;
  try {
    const sp = new URLSearchParams(String(path).slice(idx + 1));
    const v = sp.get("refresh");
    return v === "1" || v === "true";
  } catch {
    return /[?&]refresh=(?:1|true)(?:&|$)/i.test(String(path));
  }
}

function stripRefreshQueryParam(path) {
  const str = String(path || "");
  const idx = str.indexOf("?");
  if (idx < 0) return str;
  try {
    const base = str.slice(0, idx);
    const sp = new URLSearchParams(str.slice(idx + 1));
    sp.delete("refresh");
    const qs = sp.toString();
    return qs ? `${base}?${qs}` : base;
  } catch {
    return str;
  }
}

function putApiGetCache(key, data) {
  if (!key) return;
  if (apiGetCache.has(key)) {
    apiGetCache.delete(key);
  }
  apiGetCache.set(key, { at: Date.now(), data });
  while (apiGetCache.size > API_GET_CACHE_MAX_ENTRIES) {
    const oldestKey = apiGetCache.keys().next().value;
    if (oldestKey === undefined) break;
    apiGetCache.delete(oldestKey);
  }
}

// Read-only, telemetry, or desktop-action POSTs that must NEVER wipe GET caches (#469).
export function isNonMutatingPostPath(cleanPath) {
  const p = String(cleanPath || "");
  if (
    p.startsWith("/api/telemetry/") ||
    p === "/api/quote" ||
    p.startsWith("/api/quote/") ||
    p.startsWith("/api/prompt/") ||
    p.startsWith("/api/window/") ||
    p === "/api/quick/hide" ||
    p.startsWith("/api/deeplink/") ||
    p === "/api/open-url"
  ) {
    return true;
  }
  if (/^\/api\/images\/[^/]+\/(?:copy|reveal|open)$/.test(p)) return true;
  if (/^\/api\/works\/[^/]+\/(?:reveal|export|open)$/.test(p)) return true;
  if (/^\/api\/files\/[^/]+\/(?:reveal|open)$/.test(p)) return true;
  if (/^\/api\/harnesses\/[^/]+\/(?:test|reset-session)$/.test(p)) return true;
  if (/^\/api\/topic-editors\/[^/]+\/samples\/ai-recommend$/.test(p)) return true;
  if (/^\/api\/mcp\/servers\/[^/]+\/probe$/.test(p)) return true;
  if (
    p === "/api/viral/prepare-media" ||
    p === "/api/viral/copy-media" ||
    p === "/api/viral/drag-media" ||
    p === "/api/viral/resolve-url" ||
    p === "/api/viral/track-convert" ||
    p === "/api/viral/translate" ||
    p === "/api/viral/cloud/quote" ||
    p === "/api/viral/youtube/prepare-stream" ||
    p === "/api/asset-kits/dialogue-status" ||
    p === "/api/asset-kits/ai-assist" ||
    p === "/api/article/vault/reveal" ||
    p === "/api/article/vault/inspect-hmark"
  ) {
    return true;
  }
  if (/^\/api\/viral\/[^/]+\/(?:transcript\/(?:quote|export)|open-remix)$/.test(p)) return true;
  return false;
}

// Domain-targeted cache invalidation for mutating requests (#469).
// Returns null to signal full invalidation only for unknown mutation paths.
export function getInvalidationPrefixesForMutation(cleanPath) {
  const p = String(cleanPath || "");
  if (p.startsWith("/api/works") || p.startsWith("/api/generate") || p.startsWith("/api/images")) {
    return ["/api/works", "/api/account/balance", "/api/site/history"];
  }
  if (p.startsWith("/api/inspirations") || p.startsWith("/api/site/inspirations")) {
    return ["/api/inspirations", "/api/site/inspirations", "/api/site/collections", "/api/site/creator-earnings"];
  }
  if (p.startsWith("/api/site/collections") || p.startsWith("/api/site/interactions")) {
    return ["/api/site/collections", "/api/site/inspirations"];
  }
  if (p.startsWith("/api/site/history")) {
    return ["/api/site/history", "/api/works"];
  }
  if (p.startsWith("/api/docs/canvas")) return ["/api/docs/canvas"];
  if (p.startsWith("/api/docs/article")) return ["/api/docs/article"];
  if (p.startsWith("/api/docs/template")) return ["/api/docs/template"];
  if (p.startsWith("/api/docs/")) return ["/api/docs/"];
  if (p.startsWith("/api/mine/") || p.startsWith("/api/resources/") || p.startsWith("/api/sync/")) {
    return ["/api/resources/", "/api/mine/", "/api/galleries", "/api/site/discover", "/api/account/balance"];
  }
  if (p.startsWith("/api/plugins")) {
    return ["/api/plugins", "/api/plugins/market", "/api/models"];
  }
  if (p.startsWith("/api/galleries")) {
    return ["/api/galleries", "/api/galleries/market", "/api/resources/"];
  }
  if (p.startsWith("/api/prompt-packs")) {
    return ["/api/prompt-packs", "/api/prompt-packs/market"];
  }
  if (p.startsWith("/api/skills")) {
    return ["/api/skills", "/api/skills/market"];
  }
  if (p.startsWith("/api/harnesses")) {
    return ["/api/harnesses", "/api/models", "/api/settings"];
  }
  if (p.startsWith("/api/settings") || p.startsWith("/api/providers")) {
    return ["/api/settings", "/api/models", "/api/harnesses", "/api/resources/"];
  }
  if (p.startsWith("/api/account")) {
    return ["/api/account", "/api/models", "/api/site/", "/api/mine/", "/api/resources/"];
  }
  if (p.startsWith("/api/asset-kits")) {
    return ["/api/asset-kits"];
  }
  if (p.startsWith("/api/viral")) {
    return ["/api/viral"];
  }
  if (p.startsWith("/api/topic-editors")) {
    return ["/api/topic-editors"];
  }
  if (p.startsWith("/api/writers")) {
    return ["/api/writers"];
  }
  if (p.startsWith("/api/article/vault")) {
    return ["/api/article/vault/tree"];
  }
  if (p.startsWith("/api/canvas/projects")) {
    return ["/api/canvas/projects", "/api/settings"];
  }
  if (p.startsWith("/api/update")) {
    return ["/api/update"];
  }
  if (p.startsWith("/api/mcp/servers")) {
    return ["/api/mcp/servers"];
  }
  if (p.startsWith("/api/novel/") || p.startsWith("/api/xhs/") || p.startsWith("/api/publish/")) {
    return ["/api/docs/", "/api/works"];
  }
  return null;
}

export function invalidateApiCache(prefixes = null) {
  if (!prefixes || !prefixes.length) {
    apiGetCache.clear();
    apiGetInFlight.clear();
    apiGetBgInFlight.clear();
    return;
  }
  for (const key of Array.from(apiGetCache.keys())) {
    if (prefixes.some((p) => key.startsWith(p))) {
      apiGetCache.delete(key);
    }
  }
  for (const key of Array.from(apiGetInFlight.keys())) {
    if (prefixes.some((p) => key.startsWith(p))) {
      apiGetInFlight.delete(key);
    }
  }
  for (const key of Array.from(apiGetBgInFlight)) {
    if (prefixes.some((p) => key.startsWith(p))) {
      apiGetBgInFlight.delete(key);
    }
  }
}

export function getCachedApi(path) {
  const hit = apiGetCache.get(path);
  return hit ? cloneData(hit.data) : null;
}

// Silently warms the frontend GET cache for predicted next views/tabs (#469).
// Never opens auth prompts, never throws to callers, and deduplicates in-flight fetches.
export function prefetchApi(path, opts = {}) {
  const target = String(path || "");
  if (!target) return Promise.resolve(null);
  const rule = matchCacheableGetRule(target);
  if (rule) {
    const hit = apiGetCache.get(target);
    if (hit && Date.now() - hit.at < rule.freshMs) {
      return Promise.resolve(cloneData(hit.data));
    }
  }
  return api("GET", target, undefined, {
    ...opts,
    skipAuthGate: true,
    silentAuth: true,
    isPrefetch: true,
  }).catch(() => null);
}

// Attaches hover (debounced), focus, and immediate pointerdown prefetching to a
// navigation button or sub-tab (#469).
export function bindIntentPrefetch(node, trigger, delayMs = 80) {
  if (!node || typeof trigger !== "function") return node;
  let timer = null;
  const fire = () => {
    clearTimeout(timer);
    timer = null;
    try { trigger(); } catch {}
  };
  node.addEventListener("pointerenter", () => {
    clearTimeout(timer);
    timer = setTimeout(fire, delayMs);
  });
  node.addEventListener("pointerleave", () => {
    clearTimeout(timer);
    timer = null;
  });
  node.addEventListener("focus", fire);
  node.addEventListener("pointerdown", fire, { passive: true });
  return node;
}

// Returns true when an in-place SWR background refresh will not disrupt the user:
// near the top of the scroll container, no open modal dialog, and not actively typing (#469).
export function canSoftRefreshView() {
  if (typeof document === "undefined") return false;
  if (document.querySelector("dialog[open], .modal-backdrop")) return false;
  const active = document.activeElement;
  if (active && (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.isContentEditable)) {
    return false;
  }
  const main = document.getElementById("main");
  const scrollTop = Math.max(Number(window.scrollY || 0), Number(main?.scrollTop || 0));
  return scrollTop < 220;
}

let feErrorSentCount = 0;

const _clientLogRing = [];
const CLIENT_LOG_MAX = 200;

export function recordClientLog(level, message) {
  const txt = String(message || "").trim();
  if (!txt) return;
  const ts = new Date().toISOString().replace("T", " ").slice(0, 19);
  const lvl = String(level || "INFO").toUpperCase();
  _clientLogRing.push(`${ts} [web/${lvl}] ${txt}`);
  if (_clientLogRing.length > CLIENT_LOG_MAX) {
    _clientLogRing.splice(0, _clientLogRing.length - CLIENT_LOG_MAX);
  }
}

export function reportClientError(payload = {}) {
  if (payload?.message) {
    recordClientLog(payload.severity || "ERROR", `${payload.category || "js_error"} ${payload.route || ""} ${payload.message}`.trim());
  }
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
  "insufficient_credits",
  "asset_locked",
  "resource_locked",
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
export function bindPageLifecycleEvents(target = typeof window !== "undefined" ? window : null) {
  if (!target || typeof target.addEventListener !== "function") return () => {};
  const onBeforeUnload = () => { isPageUnloading = true; };
  const onPageHide = () => {
    isPageUnloading = true;
    disconnectEvents();
  };
  const onPageShow = (e) => {
    isPageUnloading = false;
    if (e && e.persisted) connectEvents();
  };
  target.addEventListener("beforeunload", onBeforeUnload);
  target.addEventListener("pagehide", onPageHide);
  target.addEventListener("pageshow", onPageShow);
  return () => {
    target.removeEventListener("beforeunload", onBeforeUnload);
    target.removeEventListener("pagehide", onPageHide);
    target.removeEventListener("pageshow", onPageShow);
  };
}
if (typeof window !== "undefined") {
  bindPageLifecycleEvents(window);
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
  if (isMutation && !isNonMutatingPostPath(cleanPath)) {
    invalidateApiCache(getInvalidationPrefixesForMutation(cleanPath));
  }
  const cacheRule = upperMethod === "GET" ? matchCacheableGetRule(path) : null;
  const forceRefresh = hasRefreshQueryParam(path) || !!opts?.noCache;
  const canCache = !!cacheRule;
  const timeoutMs = Number(opts?.timeoutMs);
  const hasTimeout = Number.isFinite(timeoutMs) && timeoutMs > 0;

  const runFetch = async (allowAuthRetry = true) => {
    const fetchOpts = {
      method: upperMethod,
      headers: { "X-Handraw-Token": getToken() },
    };
    const externalSignal = opts && opts.signal ? opts.signal : null;
    let timeoutCtrl = null;
    let timeoutTimer = null;
    let timedOut = false;
    let onExternalAbort = null;
    if (hasTimeout) {
      timeoutCtrl = new AbortController();
      if (externalSignal) {
        if (externalSignal.aborted) {
          timeoutCtrl.abort(externalSignal.reason);
        } else {
          onExternalAbort = () => timeoutCtrl.abort(externalSignal.reason);
          externalSignal.addEventListener("abort", onExternalAbort, { once: true });
        }
      }
      fetchOpts.signal = timeoutCtrl.signal;
      timeoutTimer = setTimeout(() => {
        timedOut = true;
        timeoutCtrl.abort();
      }, timeoutMs);
    } else if (externalSignal) {
      fetchOpts.signal = externalSignal;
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
    let txt;
    try {
      try {
        resp = await fetch(path, fetchOpts);
      } catch (netErr) {
        if (timedOut) {
          const timeoutErr = new Error("请求超时，请稍后重试");
          timeoutErr.code = "request_timeout";
          timeoutErr.isTimeout = true;
          throw timeoutErr;
        }
        if (!opts?.isPrefetch && !isPageUnloading && netErr?.name !== "AbortError" && !cleanPath.startsWith("/api/telemetry")) {
          // Delay briefly so window quit / restart / OS sleep bursts do not emit
          // spurious loopback "Failed to fetch" error floods (#202).
          const msg = netErr?.message || "Network request failed";
          setTimeout(() => {
            if (isPageUnloading || (typeof document !== "undefined" && document.visibilityState === "hidden") || (typeof navigator !== "undefined" && navigator.onLine === false)) return;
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
      try {
        txt = await resp.text();
      } catch (readErr) {
        if (timedOut) {
          const timeoutErr = new Error("请求超时，请稍后重试");
          timeoutErr.code = "request_timeout";
          timeoutErr.isTimeout = true;
          throw timeoutErr;
        }
        throw readErr;
      }
    } finally {
      if (timeoutTimer) {
        clearTimeout(timeoutTimer);
        timeoutTimer = null;
      }
      if (externalSignal && onExternalAbort) {
        externalSignal.removeEventListener("abort", onExternalAbort);
      }
    }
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
        !opts?.isPrefetch &&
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
      if (!opts?.isPrefetch) {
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
      }
      throw err;
    }
    ingestAuthPayload(cleanPath, data);
    if (canCache) {
      if (forceRefresh) {
        putApiGetCache(stripRefreshQueryParam(path), data);
      } else {
        putApiGetCache(path, data);
      }
    }
    return data;
  };

  const canCoalesce =
    upperMethod === "GET" &&
    !forceRefresh &&
    !opts?.signal &&
    !hasTimeout &&
    !opts?.noCoalesce;

  if (canCache && !forceRefresh) {
    const hit = apiGetCache.get(path);
    if (hit) {
      const age = Date.now() - hit.at;
      if (age < cacheRule.freshMs) {
        return cloneData(hit.data);
      }
      if (age < cacheRule.staleMs && !opts?.isPrefetch) {
        if (!apiGetBgInFlight.has(path)) {
          apiGetBgInFlight.add(path);
          runFetch(false)
            .catch(() => null)
            .finally(() => {
              apiGetBgInFlight.delete(path);
            });
        }
        return cloneData(hit.data);
      }
    }
  }

  if (canCoalesce && apiGetInFlight.has(path)) {
    return cloneData(await apiGetInFlight.get(path));
  }

  if (!canCoalesce) {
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

const _openModalStack = [];

function removeFromOpenModalStack(dlg) {
  for (let i = _openModalStack.length - 1; i >= 0; i--) {
    if (_openModalStack[i] === dlg || !_openModalStack[i]?.isConnected) {
      _openModalStack.splice(i, 1);
    }
  }
}

function getTopOpenModalDialog(excludeDlg = null) {
  for (let i = _openModalStack.length - 1; i >= 0; i--) {
    const d = _openModalStack[i];
    if (!d || d === excludeDlg || !d.isConnected) continue;
    if (d.open || d.hasAttribute("open")) return d;
  }
  const openDialogs = Array.from(document.querySelectorAll("dialog[open]"));
  for (let i = openDialogs.length - 1; i >= 0; i--) {
    const d = openDialogs[i];
    if (d && d !== excludeDlg) return d;
  }
  return null;
}

function syncToastRegionHost(excludeDlg = null) {
  const reg = document.getElementById("toast-region");
  if (!reg) return null;
  const topModal = getTopOpenModalDialog(excludeDlg);
  const targetParent = topModal || document.body;
  if (reg.parentElement !== targetParent) {
    // Keep #toast-region inside the topmost active modal <dialog> so Top Layer
    // inertness never blocks error-toast Copy / Help / Close buttons (#694).
    targetParent.appendChild(reg);
  }
  return reg;
}

function promoteToastRegion(opts = {}) {
  const reg = syncToastRegionHost(opts?.excludeDialog || null);
  if (!reg) return;
  if (typeof reg.showPopover === "function" && reg.hasAttribute("popover")) {
    try {
      if (reg.children.length > 0) {
        if (typeof reg.hidePopover === "function" && reg.matches(":popover-open")) {
          reg.hidePopover();
        }
        reg.showPopover();
      } else if (typeof reg.hidePopover === "function" && reg.matches(":popover-open")) {
        reg.hidePopover();
      }
      return;
    } catch {}
  }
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
    recordClientLog("ERROR", text);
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

    const helpBtn = el("button", {
      type: "button",
      class: "btn btn-sm toast-copy-btn",
      title: "扫码加群联系群主或前往官网论坛留言",
      onClick: () => showSupportModal({
        title: "遇到问题？扫码加群或去论坛留言",
        errorText: text,
      }),
    }, "💬 求助");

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
        el("div", { class: "toast-error-controls" }, helpBtn, copyBtn, closeBtn)
      ),
      el("div", { class: "toast-error-msg" }, text),
      actionBtn ? el("div", { class: "toast-error-foot" }, actionBtn) : null
    );
    reg.appendChild(t);
    promoteToastRegion();
    if (!persistent && Number(opts.duration) > 0) {
      setTimeout(() => { t.remove(); promoteToastRegion(); }, Math.max(4000, Number(opts.duration)));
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
  promoteToastRegion();
  if (!persistent) {
    let remaining = duration;
    let startedAt = Date.now();
    let timer = setTimeout(() => { t.remove(); promoteToastRegion(); }, remaining);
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

const LOCAL_POSIX_PATH_RE = /^\/(?:Users|Volumes|private|var|tmp|home|mnt|opt|Library)\//;

export function isLocalPosixPath(s) {
  return typeof s === "string" && LOCAL_POSIX_PATH_RE.test(s);
}

export function packImg(rel, width = 480) {
  const w = clampDisplayImageWidth(width, 480);
  if (!rel) return "/img/logo.svg";
  if (isLocalPosixPath(rel)) return localImg(rel, w);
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

export function viralCoverImg(url, width = 0) {
  const s = String(url || "").trim();
  if (!s) return "";
  const w = Number(width) > 0 ? Math.max(120, Math.min(1200, Math.round(Number(width)))) : 0;
  if (isLocalPosixPath(s)) return w > 0 ? localImg(s, w) : localImg(s);
  if (s.startsWith("data:") || s.startsWith("/")) return s;
  if (s.startsWith("http://") || s.startsWith("https://")) {
    const wq = w > 0 ? "&w=" + encodeURIComponent(w) : "";
    return "/api/viral/cover?u=" + encodeURIComponent(s) + wq + mediaTokenQuery();
  }
  return s;
}

export function viralVideoSrc(urlOrPath) {
  const s = String(urlOrPath || "").trim();
  if (!s) return "";
  if (s.startsWith("/files/") || s.startsWith("/api/")) return s;
  if (s.startsWith("http://") || s.startsWith("https://")) {
    return "/api/viral/video?u=" + encodeURIComponent(s) + mediaTokenQuery();
  }
  return "/files/local?p=" + encodeURIComponent(s) + mediaTokenQuery();
}

export function galleryImg(url, width = 480) {
  if (!url) return "/img/logo.svg";
  const w = clampDisplayImageWidth(width, 480);
  if (url.startsWith("data:")) return url;
  if (isLocalPosixPath(url)) return localImg(url, w);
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
    u.searchParams.delete("_ir");
    return u.origin === location.origin ? (u.pathname + u.search) : u.href;
  } catch {
    return String(rawUrl || "")
      .replace(/([?&])_i?r=[^&]*(&?)/g, (_, p1, p2) => (p2 ? p1 : ""))
      .replace(/[?&]$/, "");
  }
}

function appendRetryParam(baseUrl, attempt) {
  const sep = baseUrl.includes("?") ? "&" : "?";
  return `${baseUrl}${sep}_r=${encodeURIComponent(`${attempt}_${Date.now()}`)}`;
}

const REMOTE_RETRY_DELAYS = [1200, 3500, 7000];

function jitteredRetryDelay(baseMs, spreadMs = 300) {
  const delta = Math.round((Math.random() * 2 - 1) * spreadMs);
  return Math.max(400, baseMs + delta);
}

// bindRemoteImgRetry adds automatic backoff retries ([1200, 3500, 7000]ms ±300ms)
// and a click-to-retry placeholder for proxied remote images so transient 429/502/503
// recoveries succeed instead of leaving raw broken icons or collapsing layout (#321, #910).
export function bindRemoteImgRetry(img, {
  retries = 3,
  delays = REMOTE_RETRY_DELAYS,
  placeholderText = "图片暂未加载",
  retryLabel = "点此重试",
  compact = false,
} = {}) {
  if (!img || img._remoteRetryBound) return img;
  img._remoteRetryBound = true;
  img.dataset.imgResilient = "1";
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
    img.classList.remove("is-img-broken-hidden");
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
      const baseDelay = Array.isArray(delays) && delays.length
        ? (delays[Math.min(attempts, delays.length - 1)] || 3500)
        : 2200;
      attempts += 1;
      const delay = jitteredRetryDelay(baseDelay, 300);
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
    if (compact) {
      img.classList.add("is-img-broken-hidden");
      return;
    }
    if (!placeholder) {
      placeholder = el("button", {
        type: "button",
        class: `${img.className || ""} hd-img-fallback is-remote`.trim(),
        style: {
          aspectRatio: img.style.aspectRatio || "4 / 3",
          width: img.style.width || "100%",
          height: img.style.height || "",
          maxHeight: img.style.maxHeight || "",
          borderRadius: img.style.borderRadius || "",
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
      },
        el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🖼"),
        el("span", { class: "hd-img-fallback-txt" }, placeholderText),
        retryLabel ? el("span", { class: "hd-img-fallback-retry" }, retryLabel) : null
      );
    }
    img.replaceWith(placeholder);
  });

  img.restoreRemoteImg = () => {
    clearTimer();
    attempts = 0;
    img.classList.remove("is-img-broken-hidden");
    if (placeholder && placeholder.isConnected) {
      placeholder.replaceWith(img);
    }
  };

  return img;
}

// bindLocalImgFallback handles missing/moved local user files gracefully
// (optional fallbackSrc retry -> clean placeholder or compact logo) and marks
// data-local-fallback="1" so expected local deletions don't trigger media_broken (#372, #910).
export function bindLocalImgFallback(img, {
  fallbackSrc = "",
  placeholderText = "图片文件已移动或删除",
  compact = false,
} = {}) {
  if (!img || img._localFallbackBound) return img;
  img._localFallbackBound = true;
  img.dataset.imgResilient = "1";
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
      class: `${img.className || ""} hd-img-fallback is-local`.trim(),
      style: {
        aspectRatio: img.style.aspectRatio || "",
        width: img.style.width || "",
        height: img.style.height || "",
        maxHeight: img.style.maxHeight || "",
        borderRadius: img.style.borderRadius || "",
      },
    },
      el("span", { class: "hd-img-fallback-ico", "aria-hidden": "true" }, "🗂"),
      el("span", { class: "hd-img-fallback-txt" }, placeholderText)
    );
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
    (getTopOpenModalDialog() || document.body).appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}

const _preparedShareMediaCache = new Map();
const _preparedShareMediaInflight = new Map();
let _nativeOleDragSupported = /Windows/i.test(navigator.userAgent || navigator.platform || "");

export async function prepareShareMedia({ path = "", url = "", kind = "image", title = "" } = {}) {
  const key = `${kind}|${path}|${url}`;
  if (!path && !url) return null;
  if (_preparedShareMediaCache.has(key)) return _preparedShareMediaCache.get(key);
  if (_preparedShareMediaInflight.has(key)) return _preparedShareMediaInflight.get(key);
  const p = api("POST", "/api/viral/prepare-media", { path, url, kind, title })
    .then((res) => {
      if (res?.path) _preparedShareMediaCache.set(key, res);
      return res;
    })
    .catch(() => null)
    .finally(() => {
      _preparedShareMediaInflight.delete(key);
    });
  _preparedShareMediaInflight.set(key, p);
  return p;
}

export async function copyMediaToWeChat({ path = "", url = "", kind = "image", title = "", buttonEl = null } = {}) {
  const isMac = /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent || "");
  const pasteKey = isMac ? "Cmd+V" : "Ctrl+V";
  const origText = buttonEl ? buttonEl.textContent : "";
  if (buttonEl) {
    buttonEl.disabled = true;
    buttonEl.textContent = "复制中…";
  }
  try {
    const res = await api("POST", "/api/viral/copy-media", { path, url, kind, title });
    inkFeedback(
      (res?.kind || kind) === "video"
        ? `已复制视频 · ${pasteKey} 粘贴`
        : `已复制图片 · ${pasteKey} 粘贴`,
      { icon: "copy" }
    );
    return res;
  } catch (err) {
    toast(err?.message || (kind === "video" ? "复制视频失败" : "复制图片失败"));
    return null;
  } finally {
    if (buttonEl && buttonEl.isConnected) {
      buttonEl.disabled = false;
      buttonEl.textContent = origText;
    }
  }
}

/**
 * Enables dragging an image or video directly out of Handraw into WeChat / Desktop / Explorer (#621).
 * On Windows desktop, invokes native OLE CF_HDROP drag (DoDragDrop); elsewhere falls back to DownloadURL.
 */
export function bindNativeMediaDrag(targetEl, getInfo, { onRegisterCleanup = null } = {}) {
  if (!targetEl || typeof getInfo !== "function") return targetEl;
  targetEl._lastMediaDragAt = 0;

  const buildDownloadURLValue = (info, prepared) => {
    const kind = info.kind === "video" ? "video" : "image";
    const localPath = prepared?.path || info.path || "";
    const qs = new URLSearchParams();
    if (localPath) qs.set("path", localPath);
    else if (info.url) qs.set("u", info.url);
    qs.set("kind", kind);
    if (info.title) qs.set("name", info.title);
    const abs = `${location.origin}/api/viral/media-download?${qs.toString()}${mediaTokenQuery()}`;
    const mime = prepared?.mime || (kind === "video" ? "video/mp4" : "image/jpeg");
    const filename = prepared?.filename || (kind === "video" ? "handraw-video.mp4" : "handraw-image.jpg");
    return `${mime}:${filename}:${abs}`;
  };

  const syncHtmlDraggable = () => {
    targetEl.draggable = !_nativeOleDragSupported;
  };
  syncHtmlDraggable();

  targetEl.addEventListener("dragstart", (e) => {
    if (_nativeOleDragSupported) {
      e.preventDefault();
      return;
    }
    const info = getInfo() || {};
    if (!info.path && !info.url) {
      e.preventDefault();
      return;
    }
    const key = `${info.kind || "image"}|${info.path || ""}|${info.url || ""}`;
    const prepared = _preparedShareMediaCache.get(key) || null;
    try {
      if (e.dataTransfer) {
        e.dataTransfer.effectAllowed = "copy";
        e.dataTransfer.setData("DownloadURL", buildDownloadURLValue(info, prepared));
      }
      targetEl._lastMediaDragAt = Date.now();
    } catch {}
  });

  let track = null;
  let winMove = null;
  let winUp = null;
  const stopTracking = () => {
    track = null;
    if (winMove) { window.removeEventListener("pointermove", winMove, true); winMove = null; }
    if (winUp) {
      window.removeEventListener("pointerup", winUp, true);
      window.removeEventListener("pointercancel", winUp, true);
      winUp = null;
    }
  };
  onRegisterCleanup?.(stopTracking);

  targetEl.addEventListener("pointerenter", () => {
    const info = getInfo() || {};
    if (info.path || info.url) void prepareShareMedia(info);
  });

  targetEl.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 || !_nativeOleDragSupported) return;
    const info = getInfo() || {};
    if (!info.path && !info.url) return;
    stopTracking();
    const prepPromise = prepareShareMedia(info);
    track = { startX: e.clientX, startY: e.clientY, info, prepPromise, fired: false };

    winMove = async (mv) => {
      if (!track || track.fired) return;
      if ((mv.buttons & 1) === 0) {
        stopTracking();
        return;
      }
      if (Math.hypot(mv.clientX - track.startX, mv.clientY - track.startY) < 6) return;
      const curTrack = track;
      curTrack.fired = true;
      stopTracking();
      targetEl._lastMediaDragAt = Date.now();

      const key = `${curTrack.info.kind || "image"}|${curTrack.info.path || ""}|${curTrack.info.url || ""}`;
      let prepared = _preparedShareMediaCache.get(key) || null;
      let path = prepared?.path || curTrack.info.path || "";
      if (!path && curTrack.prepPromise) {
        prepared = await Promise.race([
          curTrack.prepPromise,
          new Promise((r) => setTimeout(() => r(null), 500)),
        ]);
        path = prepared?.path || "";
      }
      if (!path) {
        toast("正在缓存媒体文件到本地，请稍候再拖或直接点「复制」");
        return;
      }
      try {
        const res = await api("POST", "/api/viral/drag-media", {
          path,
          kind: curTrack.info.kind || "image",
          title: curTrack.info.title || "",
        });
        if (res?.unsupported) {
          _nativeOleDragSupported = false;
          syncHtmlDraggable();
          toast("当前环境不支持系统文件直拖，已切回浏览器拖拽或使用「复制」");
        } else if (res?.dropped) {
          inkFeedback(`已拖出${(curTrack.info.kind || "image") === "video" ? "视频" : "图片"}`, { icon: "check" });
        }
      } catch (err) {
        toast(err?.message || "拖拽文件失败，可使用「复制」直接粘贴到微信");
      }
    };
    winUp = () => stopTracking();
    window.addEventListener("pointermove", winMove, true);
    window.addEventListener("pointerup", winUp, true);
    window.addEventListener("pointercancel", winUp, true);
  });

  return targetEl;
}

export function money(cents) {
  return "¥" + (Number(cents || 0) / 100).toFixed(2);
}

export function openURL(url) {
  const clean = String(url || "").trim();
  if (!clean) return Promise.resolve(null);
  if (!/^https?:\/\//i.test(clean)) {
    toast("仅支持打开 http/https 链接", true);
    return Promise.resolve(null);
  }
  return api("POST", "/api/open", { url: clean });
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
  removeFromOpenModalStack(dlg);
  _openModalStack.push(dlg);
  if (!dlg._toastCloseHook) {
    dlg._toastCloseHook = true;
    dlg.addEventListener("close", () => {
      removeFromOpenModalStack(dlg);
      promoteToastRegion({ excludeDialog: dlg });
    }, { capture: true });
  }
  if (typeof dlg.showModal === "function") {
    if (!dlg.open) dlg.showModal();
    promoteToastRegion();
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
  removeFromOpenModalStack(dlg);
  promoteToastRegion({ excludeDialog: dlg });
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

const _parkedModalsByView = new Map(); // in-memory only; naturally cleared when app exits (#587)
let _activeModalMeta = null;
let _activeModalCleanup = null;
let _detachActiveModalClose = null;
let _activeModalSeq = 0;
let _onModalBackdropSidebarNav = null;

export function configureModalNavBridge({ onBackdropSidebarNav } = {}) {
  if (typeof onBackdropSidebarNav === "function") {
    _onModalBackdropSidebarNav = onBackdropSidebarNav;
  }
}

export function isMainModalOpen() {
  const dlg = document.getElementById("app-dialog");
  return Boolean(dlg && (dlg.open || dlg.hasAttribute("open")) && _activeModalMeta);
}

export function hasStackedModalOpen() {
  return Boolean(document.querySelector("dialog.modal[open]:not(#app-dialog):not(#cmd-dialog), html.no-dialog dialog.modal[open]:not(#app-dialog):not(#cmd-dialog)"));
}

export function hasSuspendedModal(viewKey) {
  return Boolean(viewKey && _parkedModalsByView.has(viewKey));
}

export function clearSuspendedModal(viewKey) {
  if (!viewKey || !_parkedModalsByView.has(viewKey)) return;
  const snap = _parkedModalsByView.get(viewKey);
  _parkedModalsByView.delete(viewKey);
  try { snap?.onClose?.(); } catch {}
}

export function suspendActiveModalToMemory(viewKey) {
  const key = String(viewKey || "").trim();
  const dlg = document.getElementById("app-dialog");
  const bodyEl = document.getElementById("app-dialog-body");
  const footEl = document.getElementById("app-dialog-foot");
  if (!key || !dlg || !bodyEl || !footEl || !isMainModalOpen() || hasStackedModalOpen()) return false;

  const meta = _activeModalMeta;
  for (const media of bodyEl.querySelectorAll("video, audio")) {
    try { media.pause(); } catch {}
  }

  const scrollSnapshots = [];
  if (bodyEl.scrollTop > 0 || bodyEl.scrollLeft > 0) {
    scrollSnapshots.push({ idx: -1, top: bodyEl.scrollTop, left: bodyEl.scrollLeft });
  }
  const allNodes = bodyEl.querySelectorAll("*");
  for (let i = 0; i < allNodes.length; i++) {
    const node = allNodes[i];
    if (node.scrollTop > 0 || node.scrollLeft > 0) {
      scrollSnapshots.push({ idx: i, top: node.scrollTop, left: node.scrollLeft });
    }
  }

  try { meta?.onSuspend?.(); } catch {}

  const bodyFrag = document.createDocumentFragment();
  while (bodyEl.firstChild) bodyFrag.appendChild(bodyEl.firstChild);
  const footFrag = document.createDocumentFragment();
  while (footEl.firstChild) footFrag.appendChild(footEl.firstChild);

  if (_detachActiveModalClose) {
    try { _detachActiveModalClose(); } catch {}
    _detachActiveModalClose = null;
  }
  _activeModalCleanup = null;
  _activeModalMeta = null;

  _parkedModalsByView.set(key, {
    ...meta,
    bodyFrag,
    footFrag,
    scrollSnapshots,
  });

  closeDialogModal(dlg, "__suspended__");
  return true;
}

export function restoreSuspendedModal(viewKey) {
  const key = String(viewKey || "").trim();
  if (!key || !_parkedModalsByView.has(key) || isMainModalOpen() || hasStackedModalOpen()) return false;
  const snap = _parkedModalsByView.get(key);
  _parkedModalsByView.delete(key);

  const footNodes = Array.from(snap.footFrag?.childNodes || []);
  showModal(snap.title, snap.bodyFrag, footNodes, {
    className: snap.className,
    hideHeader: snap.hideHeader,
    hideFooter: snap.hideFooter,
    flush: snap.flush,
    onClose: snap.onClose,
    onSuspend: snap.onSuspend,
    onResume: snap.onResume,
  });

  try { snap.onResume?.(); } catch {}

  if (Array.isArray(snap.scrollSnapshots) && snap.scrollSnapshots.length > 0) {
    requestAnimationFrame(() => {
      const bodyEl = document.getElementById("app-dialog-body");
      if (!bodyEl) return;
      const allNodes = bodyEl.querySelectorAll("*");
      for (const s of snap.scrollSnapshots) {
        const target = s.idx === -1 ? bodyEl : allNodes[s.idx];
        if (!target) continue;
        try {
          target.scrollTop = s.top;
          target.scrollLeft = s.left;
        } catch {}
      }
    });
  }
  return true;
}

export function installDialogLightDismiss() {
  const appDlg = document.getElementById("app-dialog");
  if (appDlg && !appDlg._sidebarNavBridgeInstalled) {
    appDlg._sidebarNavBridgeInstalled = true;
    const isOutsideModalBox = (e) => {
      const inner = appDlg.querySelector(".modal-inner") || appDlg;
      const r = inner.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    const findSidebarNavAt = (x, y) => {
      for (const btn of document.querySelectorAll(".sidebar .nav-item[data-view]")) {
        if (!btn.offsetParent && btn.getClientRects().length === 0) continue;
        const r = btn.getBoundingClientRect();
        if (x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) {
          return btn;
        }
      }
      return null;
    };
    let pendingNavView = null;
    appDlg.addEventListener("pointerdown", (e) => {
      pendingNavView = null;
      if (e.button !== 0 || !isMainModalOpen() || hasStackedModalOpen()) return;
      if (!isOutsideModalBox(e)) return;
      const navBtn = findSidebarNavAt(e.clientX, e.clientY);
      if (navBtn?.dataset?.view) {
        pendingNavView = navBtn.dataset.view;
      }
    }, true);
    appDlg.addEventListener("pointerup", (e) => {
      const targetView = pendingNavView;
      pendingNavView = null;
      if (!targetView || !isMainModalOpen() || hasStackedModalOpen()) return;
      if (!isOutsideModalBox(e)) return;
      const upBtn = findSidebarNavAt(e.clientX, e.clientY);
      if (upBtn?.dataset?.view === targetView) {
        e.preventDefault();
        e.stopPropagation();
        _onModalBackdropSidebarNav?.(targetView);
      }
    }, true);
    appDlg.addEventListener("cancel", (e) => {
      if (pendingNavView) e.preventDefault();
    });
  }

  if (typeof HTMLDialogElement !== "undefined" && "closedBy" in HTMLDialogElement.prototype) return;
  const outside = (e, dialog) => {
    const r = dialog.getBoundingClientRect();
    if (r.width <= 0 && r.height <= 0) return false;
    return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  };
  let pressedDialog = null;
  document.addEventListener("pointerdown", (e) => {
    const dialog = e.target instanceof Element ? e.target.closest('dialog[closedby="any"]') : null;
    pressedDialog = (dialog && e.target === dialog && outside(e, dialog)) ? dialog : null;
  });
  document.addEventListener("pointerup", (e) => {
    const dialog = pressedDialog;
    pressedDialog = null;
    if (!dialog || !dialog.isConnected) return;
    if (!(dialog.open || dialog.hasAttribute("open"))) return;
    if (e.target === dialog && outside(e, dialog)) {
      closeDialogModal(dialog, "");
    }
  });
  // Delegated fallback for <form method="dialog"> submit buttons when HTMLDialogElement is unavailable
  document.addEventListener("submit", (e) => {
    const form = e.target;
    if (!(form instanceof HTMLFormElement) || form.getAttribute("method") !== "dialog") return;
    const dialog = form.closest("dialog");
    if (dialog && typeof dialog.close !== "function") {
      e.preventDefault();
      closeDialogModal(dialog, "");
    }
  });
}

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
  _detachActiveModalClose = null;
  _activeModalMeta = {
    title: title || "",
    className: opts.className || "",
    hideHeader: Boolean(opts.hideHeader),
    hideFooter: Boolean(opts.hideFooter),
    flush: Boolean(opts.flush),
    onClose: typeof opts.onClose === "function" ? opts.onClose : null,
    onSuspend: typeof opts.onSuspend === "function" ? opts.onSuspend : null,
    onResume: typeof opts.onResume === "function" ? opts.onResume : null,
  };
  dlg.className = "modal" + (opts.className ? " " + opts.className : "");
  if (headEl) headEl.hidden = Boolean(opts.hideHeader);
  footEl.hidden = Boolean(opts.hideFooter);
  bodyEl.classList.toggle("modal-body-flush", Boolean(opts.flush));
  titleEl.textContent = title || "";
  clear(bodyEl);
  clear(footEl);
  if (bodyNode) bodyEl.appendChild(bodyNode);
  for (const fn of footerNodes) footEl.appendChild(fn);

  const mySeq = ++_activeModalSeq;
  const onCloseFn = typeof opts.onClose === "function" ? opts.onClose : null;
  const handler = () => {
    // Ignore stale queued "close" events from a prior closeModal() call
    // when showModal() immediately reopened the same <dialog> element.
    if (mySeq !== _activeModalSeq || dlg.open || dlg.hasAttribute("open")) return;
    dlg.removeEventListener("close", handler);
    if (_activeModalCleanup === cleanup) _activeModalCleanup = null;
    if (_detachActiveModalClose === detachOnly) _detachActiveModalClose = null;
    _activeModalMeta = null;
    try { onCloseFn?.(); } catch {}
  };
  const detachOnly = () => {
    dlg.removeEventListener("close", handler);
  };
  const cleanup = () => {
    dlg.removeEventListener("close", handler);
    _activeModalMeta = null;
    try { onCloseFn?.(); } catch {}
  };
  _detachActiveModalClose = detachOnly;
  _activeModalCleanup = cleanup;
  dlg.addEventListener("close", handler);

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

/**
 * Handraw warm-paper custom confirmation dialog replacing native window.confirm() (#563).
 * Uses showStackedModal so it safely stacks over any already-open modal.
 * @param {string|{title?:string,message?:string,detail?:string,rows?:Array<{label:string,value:string,accent?:boolean}>,tone?:"default"|"danger"|"billing"|"warn",confirmText?:string,cancelText?:string,icon?:string}} input
 * @returns {Promise<boolean>}
 */
export function confirmModal(input, extra = {}) {
  const opts = typeof input === "string" ? { message: input, ...extra } : { ...(input || {}), ...extra };
  const tone = opts.tone || "default";
  const iconText = opts.icon || (tone === "danger" ? "!" : (tone === "billing" ? "☁" : (tone === "warn" ? "!" : "✦")));
  const titleText = String(opts.title || (tone === "danger" ? "确认删除" : (tone === "billing" ? "费用确认" : "请确认")));
  const confirmText = String(opts.confirmText || (tone === "danger" ? "确认删除" : "确认继续"));
  const cancelText = String(opts.cancelText || "取消");
  const lines = String(opts.message || "").split(/\n+/).map((s) => s.trim()).filter(Boolean);
  const rows = Array.isArray(opts.rows) ? opts.rows.filter((r) => r && (r.label || r.value)) : [];

  return new Promise((resolve) => {
    let settled = false;
    let dlg = null;
    const finish = (val) => {
      if (settled) return;
      settled = true;
      dlg?._closeSelf?.();
      resolve(val);
    };

    const body = el("div", { class: "hw-confirm-body" },
      el("div", { class: "hw-confirm-head" },
        el("span", { class: `hw-confirm-ico is-${tone}`, "aria-hidden": "true" }, iconText),
        el("div", { class: "hw-confirm-copy" },
          el("h3", { class: "hw-confirm-title" }, titleText),
          ...lines.map((ln) => el("p", { class: "hw-confirm-msg" }, ln)),
          opts.detail ? el("p", { class: "hw-confirm-detail" }, String(opts.detail)) : null
        )
      ),
      rows.length
        ? el("div", { class: "hw-confirm-kv" },
            ...rows.map((r) =>
              el("div", { class: "hw-confirm-kv-row" },
                el("span", { class: "hw-confirm-kv-lbl" }, String(r.label || "")),
                el("strong", { class: "hw-confirm-kv-val" + (r.accent ? " is-accent" : "") }, String(r.value || ""))
              )
            )
          )
        : null
    );

    const cancelBtn = el("button", { type: "button", class: "btn", onClick: () => finish(false) }, cancelText);
    const okBtn = el("button", {
      type: "button",
      class: "btn " + (tone === "danger" ? "btn-danger" : "btn-primary"),
      onClick: () => finish(true),
    }, confirmText);

    dlg = showStackedModal(titleText, body, [cancelBtn, okBtn], {
      className: `modal-hw-confirm is-${tone}`,
      hideHeader: true,
      onClose: () => {
        if (!settled) {
          settled = true;
          resolve(false);
        }
      },
    });
    requestAnimationFrame(() => okBtn.focus({ preventScroll: true }));
  });
}

/**
 * Handraw warm-paper custom prompt dialog replacing native window.prompt() (#563).
 * @param {string|{title?:string,message?:string,placeholder?:string,defaultValue?:string,confirmText?:string,cancelText?:string}} input
 * @param {string} [defaultValue]
 * @returns {Promise<string|null>}
 */
export function promptModal(input, defaultValue = "", extra = {}) {
  const opts = typeof input === "string"
    ? { message: input, defaultValue, ...extra }
    : { ...(input || {}), ...extra };
  const titleText = String(opts.title || "输入内容");
  const confirmText = String(opts.confirmText || "确定");
  const cancelText = String(opts.cancelText || "取消");
  const initVal = String(opts.defaultValue ?? defaultValue ?? "");

  return new Promise((resolve) => {
    let settled = false;
    let dlg = null;
    const finish = (val) => {
      if (settled) return;
      settled = true;
      dlg?._closeSelf?.();
      resolve(val);
    };

    const inp = el("input", {
      type: "text",
      class: "input hw-prompt-input",
      value: initVal,
      placeholder: String(opts.placeholder || ""),
      onKeydown: (e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          finish(inp.value);
        }
      },
    });

    const body = el("div", { class: "hw-confirm-body" },
      el("div", { class: "hw-confirm-head" },
        el("span", { class: "hw-confirm-ico is-default", "aria-hidden": "true" }, "✎"),
        el("div", { class: "hw-confirm-copy" },
          el("h3", { class: "hw-confirm-title" }, titleText),
          opts.message ? el("p", { class: "hw-confirm-msg" }, String(opts.message)) : null
        )
      ),
      inp
    );

    const cancelBtn = el("button", { type: "button", class: "btn", onClick: () => finish(null) }, cancelText);
    const okBtn = el("button", { type: "button", class: "btn btn-primary", onClick: () => finish(inp.value) }, confirmText);

    dlg = showStackedModal(titleText, body, [cancelBtn, okBtn], {
      className: "modal-hw-confirm is-prompt",
      hideHeader: true,
      onClose: () => {
        if (!settled) {
          settled = true;
          resolve(null);
        }
      },
    });
    requestAnimationFrame(() => {
      inp.focus({ preventScroll: true });
      inp.select();
    });
  });
}

let _cachedGroupQR = null;
let _cachedGroupQRAt = 0;

/**
 * Open a stacked modal displaying the live WeChat support group QR code fetched
 * from the website (/api/site/group-qr -> /api/community/group-qr), plus a
 * direct link to leave a message on the official forum and one-click error copy (#541).
 */
export function showSupportModal(opts = {}) {
  const errText = String(opts.errorText || "").trim();
  const modalTitle = String(opts.title || "联系群主或前往论坛反馈");
  const fallbackForum = "https://handraw-style.com/forum/";

  const qrSlot = el("div", {
    style: {
      display: "flex",
      flexDirection: "column",
      alignItems: "center",
      gap: "8px",
      padding: "14px 12px",
      borderRadius: "12px",
      border: "1px solid var(--line)",
      background: "var(--surface)",
      textAlign: "center",
    },
  });

  const forumBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: () => openURL(forumBtn.dataset.href || fallbackForum),
  }, "前往官网论坛留言 ↗");
  forumBtn.dataset.href = fallbackForum;

  const xBtn = el("button", {
    type: "button",
    class: "btn",
    style: { display: "none" },
    onClick: () => {
      if (xBtn.dataset.href) openURL(xBtn.dataset.href);
    },
  }, "X 联系群主 ↗");

  const body = el("div", { class: "col", style: { gap: "12px" } });

  if (errText) {
    const copyErrBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        const ok = await copyText(errText).catch(() => false);
        copyErrBtn.textContent = ok ? "✓ 已复制报错信息" : "复制失败";
        setTimeout(() => {
          if (copyErrBtn.isConnected) copyErrBtn.textContent = "📋 复制报错信息";
        }, 1800);
      },
    }, "📋 复制报错信息");

    body.appendChild(
      el("div", {
        style: {
          padding: "10px 12px",
          borderRadius: "10px",
          border: "1px solid color-mix(in srgb, var(--accent) 35%, var(--line))",
          background: "color-mix(in srgb, var(--accent) 5%, var(--surface))",
          display: "flex",
          flexDirection: "column",
          gap: "8px",
        },
      },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("span", { style: { fontSize: "12.5px", fontWeight: 600, color: "var(--accent)" } }, "当前报错信息（发给群主或附在论坛帖子中可更快定位）"),
          copyErrBtn
        ),
        el("div", {
          style: {
            fontSize: "12px",
            lineHeight: "1.5",
            wordBreak: "break-word",
            whiteSpace: "pre-wrap",
            maxHeight: "120px",
            overflowY: "auto",
            color: "var(--ink)",
            userSelect: "text",
          },
        }, errText)
      )
    );
  }

  body.appendChild(qrSlot);

  const renderQR = (data, loading = false) => {
    clear(qrSlot);
    if (data?.forumUrl) forumBtn.dataset.href = data.forumUrl;
    if (data?.xUrl) {
      xBtn.dataset.href = data.xUrl;
      xBtn.textContent = `${data.xLabel || "X 联系群主"} ↗`;
      xBtn.style.display = "";
    }
    if (loading) {
      qrSlot.appendChild(el("p", { class: "muted", style: { margin: "24px 0", fontSize: "13px" } }, "正在获取官网微信群二维码…"));
      return;
    }
    const titleText = data?.title || "加入手绘风微信交流群";
    const subText = data?.subtitle || "微信扫码加群联系群主排查问题，也可以直接前往官网论坛留言。";
    qrSlot.appendChild(el("strong", { style: { fontSize: "14.5px" } }, titleText));
    qrSlot.appendChild(el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px", maxWidth: "360px" } }, subText));

    if (data?.groupImage) {
      const img = el("img", {
        src: data.groupImage,
        alt: data.groupLabel || "微信群二维码",
        width: "200",
        height: "200",
        style: {
          width: "200px",
          height: "200px",
          objectFit: "contain",
          borderRadius: "10px",
          border: "1px solid var(--line)",
          background: "#fff",
          padding: "6px",
        },
      });
      img.addEventListener("error", () => {
        img.replaceWith(el("p", { class: "muted", style: { margin: "12px 0", fontSize: "12.5px" } }, "二维码图片加载失败，请点击下方「刷新二维码」或前往官网论坛留言。"));
      });
      qrSlot.appendChild(img);
    } else {
      qrSlot.appendChild(
        el("p", { style: { margin: "12px 0", fontSize: "12.5px", color: "var(--accent)" } },
          `暂时无法获取微信群二维码${data?.error ? `（${data.error}）` : ""}，请直接点击下方前往官网论坛留言。`
        )
      );
      qrSlot.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => loadQR(true),
      }, "刷新二维码"));
    }

    if (data?.note) {
      qrSlot.appendChild(el("p", { class: "muted", style: { margin: 0, fontSize: "12px", maxWidth: "360px" } }, data.note));
    }
  };

  let dlg = null;
  const closeBtn = el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "关闭");
  dlg = showStackedModal(modalTitle, body, [xBtn, forumBtn, closeBtn], { className: "modal-sm" });

  const loadQR = async (forceRefresh = false) => {
    const now = Date.now();
    if (!forceRefresh && _cachedGroupQR && _cachedGroupQR.ok && now - _cachedGroupQRAt < 5 * 60 * 1000) {
      renderQR(_cachedGroupQR, false);
      return;
    }
    renderQR(_cachedGroupQR, true);
    try {
      const q = forceRefresh ? "?refresh=1" : "";
      const res = await api("GET", `/api/site/group-qr${q}`, null, { skipAuthGate: true, silentAuth: true, skipCache: forceRefresh });
      if (res?.ok && res?.groupImage) {
        _cachedGroupQR = res;
        _cachedGroupQRAt = Date.now();
      }
      renderQR(res || {}, false);
    } catch (e) {
      renderQR({ error: e?.message || "网络异常", forumUrl: fallbackForum }, false);
    }
  };

  loadQR(false);
  return dlg;
}

/**
 * Open a stacked modal displaying backend + frontend runtime logs with
 * filtering, one-click diagnostic copy, open-log-dir, and support QR shortcut (#542).
 */
export function showLogsModal() {
  let state = {
    meta: null,
    lines: [],
    loading: true,
    error: "",
    filter: "",
    onlyErrors: false,
  };

  const metaBar = el("div", {
    class: "row",
    style: {
      gap: "8px 14px",
      flexWrap: "wrap",
      fontSize: "12px",
      color: "var(--ink-muted)",
      padding: "8px 10px",
      borderRadius: "8px",
      background: "var(--surface)",
      border: "1px solid var(--line)",
    },
  });

  const filterInput = el("input", {
    type: "search",
    class: "input",
    placeholder: "按关键字筛选日志（如 updater / error / mac）…",
    style: { flex: "1 1 200px", minWidth: "160px", height: "32px", fontSize: "12.5px" },
    onInput: (e) => {
      state.filter = String(e.target.value || "").trim().toLowerCase();
      renderLines();
    },
  });

  const errOnlyChk = el("input", {
    type: "checkbox",
    onChange: (e) => {
      state.onlyErrors = Boolean(e.target.checked);
      renderLines();
    },
  });

  const refreshBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => loadLogs() }, "🔄 刷新");
  const openDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      try {
        await api("POST", "/api/logs/open-dir", null, { skipAuthGate: true, silentAuth: true });
      } catch (e) {
        toast(e?.message || "打开日志目录失败", { type: "error" });
      }
    },
  }, "📂 打开目录");
  const clearBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      try {
        await api("POST", "/api/logs/clear", null, { skipAuthGate: true, silentAuth: true });
        _clientLogRing.length = 0;
        await loadLogs();
        inkFeedback("已清空日志", { tone: "muted" });
      } catch (e) {
        toast(e?.message || "清空日志失败", { type: "error" });
      }
    },
  }, "清空");

  const preEl = el("pre", { class: "log-viewer-pre" }, "正在加载运行日志…");

  const buildCombinedLines = () => {
    const out = [];
    if (Array.isArray(state.lines)) out.push(...state.lines);
    if (_clientLogRing.length > 0) {
      out.push("────────── 前端近期记录 ──────────");
      out.push(..._clientLogRing);
    }
    return out;
  };

  const buildDiagnosticBundle = () => {
    const m = state.meta || {};
    const header = [
      "=== 手绘风客户端诊断日志 ===",
      `版本：${m.version || "?"}`,
      `系统：${m.os || "?"}/${m.arch || "?"} (${m.goVersion || ""})`,
      `程序路径：${m.exePath || "?"}`,
      `日志文件：${m.logFile || "?"}`,
      `UA：${navigator.userAgent || "?"}`,
      `导出时间：${new Date().toISOString()}`,
      "============================",
    ];
    const all = buildCombinedLines();
    const tail = all.slice(-400);
    return [...header, ...(tail.length ? tail : ["（暂无日志记录）"])].join("\n");
  };

  const renderLines = () => {
    const m = state.meta || {};
    clear(metaBar);
    metaBar.append(
      ...[
        el("span", null, "版本：", el("strong", { class: "mono" }, m.version || "—")),
        el("span", null, "系统：", el("strong", { class: "mono" }, m.os ? `${m.os}/${m.arch || ""}` : "—")),
        m.logFile ? el("span", { style: { wordBreak: "break-all" } }, "日志：", el("span", { class: "mono" }, m.logFile)) : null,
      ].filter(Boolean)
    );
    openDirBtn.disabled = !m.logDir;

    if (state.loading) {
      preEl.textContent = "正在加载运行日志…";
      return;
    }
    if (state.error) {
      preEl.textContent = `加载日志失败：${state.error}`;
      return;
    }
    let lines = buildCombinedLines();
    if (state.onlyErrors) {
      const errRe = /(error|warn|fail|panic|denied|timeout|失败|报错|异常|拒绝)/i;
      lines = lines.filter((ln) => errRe.test(ln));
    }
    if (state.filter) {
      lines = lines.filter((ln) => ln.toLowerCase().includes(state.filter));
    }
    preEl.textContent = lines.length ? lines.join("\n") : "（当前筛选条件下暂无日志）";
    requestAnimationFrame(() => {
      preEl.scrollTop = preEl.scrollHeight;
    });
  };

  const loadLogs = async () => {
    state.loading = true;
    state.error = "";
    renderLines();
    try {
      const res = await api("GET", "/api/logs?limit=500", null, { skipAuthGate: true, silentAuth: true, skipCache: true });
      state.meta = res || {};
      state.lines = Array.isArray(res?.lines) ? res.lines : [];
    } catch (e) {
      state.error = e?.message || "读取失败";
    } finally {
      state.loading = false;
      renderLines();
    }
  };

  const body = el("div", { class: "col", style: { gap: "10px" } },
    metaBar,
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
      filterInput,
      el("label", { class: "row", style: { gap: "4px", fontSize: "12.5px", cursor: "pointer", userSelect: "none" } }, errOnlyChk, "仅看报错"),
      refreshBtn,
      openDirBtn,
      clearBtn
    ),
    preEl
  );

  let dlg = null;
  const copyBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      const ok = await copyText(buildDiagnosticBundle()).catch(() => false);
      copyBtn.textContent = ok ? "✓ 已复制诊断日志" : "复制失败";
      if (ok) inkFeedback("已复制运行日志", { icon: "copy" });
      else toast("复制失败");
      setTimeout(() => {
        if (copyBtn.isConnected) copyBtn.textContent = "📋 一键复制日志";
      }, 2000);
    },
  }, "📋 一键复制日志");

  const supportBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: () => {
      const tail = buildCombinedLines().slice(-12).join("\n");
      showSupportModal({
        title: "扫码加群联系群主或前往论坛反馈",
        errorText: tail || `版本：${state.meta?.version || "?"}`,
      });
    },
  }, "💬 加群 / 论坛反馈");

  const closeBtn = el("button", { type: "button", class: "btn", onClick: () => dlg?._closeSelf?.() }, "关闭");
  dlg = showStackedModal("客户端运行日志（自动脱敏）", body, [supportBtn, copyBtn, closeBtn], { className: "modal-lg" });
  loadLogs();
  return dlg;
}

const listeners = new Set();
export function onEvent(fn) {
  if (typeof fn !== "function") return () => {};
  listeners.add(fn);
  return () => listeners.delete(fn);
}

let es = null;
let esHasOpenedOnce = false;
let esReconnectTimer = null;
let esLoadHandler = null;
let eventsDisconnected = false;

export function disconnectEvents() {
  eventsDisconnected = true;
  if (esReconnectTimer) {
    clearTimeout(esReconnectTimer);
    esReconnectTimer = null;
  }
  if (esLoadHandler && typeof window !== "undefined") {
    window.removeEventListener("load", esLoadHandler);
    esLoadHandler = null;
  }
  if (es) {
    const active = es;
    es = null;
    try { active.onopen = null; } catch {}
    try { active.onmessage = null; } catch {}
    try { active.onerror = null; } catch {}
    try { active.close(); } catch {}
  }
}

export function connectEvents() {
  eventsDisconnected = false;
  if (es) return;
  if (esReconnectTimer) {
    clearTimeout(esReconnectTimer);
    esReconnectTimer = null;
  }
  const openES = () => {
    esLoadHandler = null;
    if (eventsDisconnected || es) return;
    if (typeof EventSource === "undefined") return;
    const current = new EventSource("/api/events?t=" + encodeURIComponent(getToken()));
    es = current;
    current.onopen = () => {
      if (eventsDisconnected || es !== current) {
        try { current.close(); } catch {}
        return;
      }
      if (esHasOpenedOnce) {
        for (const fn of listeners) {
          try { fn({ type: "sse_reconnected", data: {} }); } catch {}
        }
      } else {
        esHasOpenedOnce = true;
      }
    };
    current.onmessage = (e) => {
      if (eventsDisconnected || es !== current) return;
      let msg;
      try {
        msg = JSON.parse(e.data);
      } catch {
        return;
      }
      for (const fn of listeners) {
        try { fn(msg); } catch {}
      }
    };
    current.onerror = () => {
      if (eventsDisconnected || es !== current) {
        try { current.close(); } catch {}
        if (es === current) es = null;
        return;
      }
      // When the browser transitions EventSource to CLOSED (2), schedule a
      // single clean retry unless disconnectEvents() was explicitly requested.
      if (current.readyState === 2) {
        try { current.close(); } catch {}
        if (es === current) es = null;
        if (!esReconnectTimer && !eventsDisconnected) {
          esReconnectTimer = setTimeout(() => {
            esReconnectTimer = null;
            if (!eventsDisconnected && !es) openES();
          }, 1500);
        }
      }
    };
  };
  if (typeof document === "undefined" || document.readyState === "complete") {
    openES();
  } else {
    if (esLoadHandler && typeof window !== "undefined") {
      window.removeEventListener("load", esLoadHandler);
    }
    esLoadHandler = openES;
    window.addEventListener("load", esLoadHandler, { once: true });
  }
}

// Arms a post-apply restart recovery guard (#995). If the desktop shell fails
// to exit within delayMs, invokes onRecover() so the UI unlocks and resumes SSE.
// Automatically cancels when pagehide/beforeunload fires during normal exit.
export function armUpdateRestartGuard(onRecover, delayMs = 8000) {
  let settled = false;
  let timer = null;
  const cleanupListeners = () => {
    if (typeof window !== "undefined") {
      window.removeEventListener("pagehide", cancel);
      window.removeEventListener("beforeunload", cancel);
    }
  };
  const cancel = () => {
    if (settled) return;
    settled = true;
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    cleanupListeners();
  };
  if (typeof window !== "undefined") {
    window.addEventListener("pagehide", cancel, { once: true });
    window.addEventListener("beforeunload", cancel, { once: true });
  }
  const ms = Number.isFinite(Number(delayMs)) && Number(delayMs) > 0 ? Number(delayMs) : 8000;
  timer = setTimeout(() => {
    if (settled) return;
    settled = true;
    timer = null;
    cleanupListeners();
    try {
      if (typeof onRecover === "function") onRecover();
    } catch {}
  }, ms);
  return cancel;
}

// ==================== Global Ctrl+S / Cmd+S Save Shortcut Registry (#841) ====================
export const SAVE_SHORTCUT_HINT =
  typeof navigator !== "undefined" && /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent || "")
    ? "⌘S"
    : "Ctrl+S";

const _saveShortcutEntries = [];
let _saveShortcutSeq = 0;
let _saveShortcutInstalled = false;

function isSaveScopeVisible(elNode) {
  if (!elNode) return true;
  if (!elNode.isConnected) return false;
  if (elNode.tagName === "DIALOG" && !elNode.open && !elNode.hasAttribute("open")) return false;
  if (elNode.closest?.(".hidden, [hidden]")) return false;
  if (typeof elNode.getClientRects === "function" && elNode.getClientRects().length === 0) return false;
  return true;
}

export function selectActiveSaveShortcut(entries, event = null, isVisible = isSaveScopeVisible) {
  const candidates = [];
  for (const entry of entries) {
    if (!entry || typeof entry.onSave !== "function") continue;
    if (entry.element && !isVisible(entry.element)) continue;
    if (typeof entry.when === "function") {
      try {
        if (!entry.when(event)) continue;
      } catch {
        continue;
      }
    }
    candidates.push(entry);
  }
  candidates.sort((a, b) => ((b.priority || 0) - (a.priority || 0)) || ((b.seq || 0) - (a.seq || 0)));
  return candidates[0] || null;
}

function isSaveKeyEvent(e) {
  if (!e || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return false;
  const k = String(e.key || "").toLowerCase();
  return k === "s" || e.code === "KeyS";
}

function installGlobalSaveShortcutListener() {
  if (_saveShortcutInstalled || typeof window === "undefined") return;
  _saveShortcutInstalled = true;
  window.addEventListener("keydown", (e) => {
    if (!isSaveKeyEvent(e)) return;
    // Always suppress WebView / browser "Save Webpage As" dialog inside the desktop app.
    e.preventDefault();
    if (e.repeat) return;

    // Auto-prune entries whose DOM scope has been unmounted.
    for (let i = _saveShortcutEntries.length - 1; i >= 0; i--) {
      const ent = _saveShortcutEntries[i];
      if (ent.element && !ent.element.isConnected) _saveShortcutEntries.splice(i, 1);
    }

    const winner = selectActiveSaveShortcut(_saveShortcutEntries, e);
    if (winner) {
      e.stopPropagation();
      try {
        void Promise.resolve(winner.onSave(e)).catch((err) => {
          if (err?.message) toast(err.message, { type: "error" });
        });
      } catch (err) {
        if (err?.message) toast(err.message, { type: "error" });
      }
      return;
    }

    // Fallback: if an open dialog has a primary "保存" button in its footer, trigger it.
    const openDialogs = Array.from(document.querySelectorAll("dialog.modal[open], html.no-dialog dialog.modal[open]"));
    const topDialog = openDialogs[openDialogs.length - 1];
    if (topDialog) {
      const saveBtn = Array.from(topDialog.querySelectorAll(".modal-foot button.btn-primary, .modal-foot button[type='submit']"))
        .find((b) => !b.disabled && /保存/.test(b.textContent || ""));
      if (saveBtn) {
        e.stopPropagation();
        saveBtn.click();
      }
    }
  }, true);
}

installGlobalSaveShortcutListener();

/**
 * Registers a Ctrl+S / Cmd+S handler scoped to a view, sub-workspace, or modal.
 * Higher `priority` wins (e.g. stacked modal 40 > fullscreen studio/sheet 30 > sub-workspace 20 > view 10).
 * Automatically skips hidden scopes and prunes detached elements.
 */
export function registerSaveShortcut({ id = "", element = null, priority = 10, when = null, onSave } = {}) {
  if (typeof onSave !== "function") return () => {};
  installGlobalSaveShortcutListener();
  const entry = {
    id: String(id || ""),
    element,
    priority: Number(priority) || 0,
    when,
    onSave,
    seq: ++_saveShortcutSeq,
  };
  _saveShortcutEntries.push(entry);
  return () => {
    const idx = _saveShortcutEntries.indexOf(entry);
    if (idx >= 0) _saveShortcutEntries.splice(idx, 1);
  };
}
