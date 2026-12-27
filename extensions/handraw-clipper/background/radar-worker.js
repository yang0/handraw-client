// Silent Benchmark Account Radar Worker for Handraw Clipper (#513).
// Runs politely inside the user's real logged-in Chrome browser (zero reverse-engineering,
// serial 1-account-at-a-time with human-like pacing) for Douyin & Xiaohongshu profiles.

import { openBackgroundTab } from "./bg-tab.js";

const RADAR_ALARM_NAME = "handraw-radar-poll";
export const WORKER_VERSION = "1.3.24";
const DOUYIN_COOLDOWN_MS = 15000;
const X_COOLDOWN_MS = 15000;
export const XHS_MIN_COOLDOWN_MS = 90000;
export const XHS_MAX_COOLDOWN_MS = 180000;
export const XHS_MAX_PER_HOUR = 4;
const XHS_RISK_PAUSE_STEPS_MS = [4 * 3600 * 1000, 8 * 3600 * 1000, 24 * 3600 * 1000];
const XHS_STATE_STORAGE_KEY = "handraw_xhs_guard_state_v1";
const XHS_HEARTBEAT_STORAGE_KEY = "handraw_xhs_auth_heartbeat_v1";
const XHS_HEARTBEAT_MIN_INTERVAL_MS = 15 * 60 * 1000;
const XHS_HYDRATION_POLL_MS = 800;
const XHS_HYDRATION_TIMEOUT_MS = 13000;
const XHS_SINGLE_POST_TIMEOUT_MS = 10000;
const XHS_SETTLED_LOGOUT_MIN_WAIT_MS = 4800;
const WX_MIN_COOLDOWN_MS = 30000;
const WX_MAX_COOLDOWN_MS = 40000;
const WX_MAX_PER_HOUR = 12;
const X_OPS_CACHE_KEY = "handraw_x_gql_ops_v1";
const X_OPS_TTL_MS = 6 * 3600 * 1000;
const X_PLACEHOLDER_URL = "https://raw.githubusercontent.com/fa0311/twitter-openapi/refs/heads/main/src/config/placeholder.json";

let radarBusy = false;
let activeRadarPlatform = "";
let lastDouyinAt = 0;
let lastXAt = 0;
let nextWxAllowedAt = 0;
let wxRunTimestamps = [];
let xhsHeartbeatInFlight = false;
const internalXhsTabIds = new Set();
let xhsGuardCache = null;

export function registerInternalXhsTab(tabId) {
  if (typeof tabId === "number") internalXhsTabIds.add(tabId);
}

export function unregisterInternalXhsTab(tabId) {
  if (typeof tabId === "number") internalXhsTabIds.delete(tabId);
}

function normalizeXhsGuardState(raw, now = Date.now()) {
  const src = raw && typeof raw === "object" ? raw : {};
  const runTimestamps = Array.isArray(src.runTimestamps)
    ? src.runTimestamps.filter((ts) => typeof ts === "number" && Number.isFinite(ts) && now - ts < 3600 * 1000 && ts <= now + 60000)
    : [];
  return {
    nextAllowedAt: Number.isFinite(Number(src.nextAllowedAt)) ? Number(src.nextAllowedAt) : 0,
    runTimestamps,
    riskPausedUntil: Number.isFinite(Number(src.riskPausedUntil)) ? Number(src.riskPausedUntil) : 0,
    riskStrikeCount: Math.max(0, Math.floor(Number(src.riskStrikeCount) || 0)),
    lastRiskAt: Number.isFinite(Number(src.lastRiskAt)) ? Number(src.lastRiskAt) : 0,
    lastServerResumeAt: Number.isFinite(Number(src.lastServerResumeAt)) ? Number(src.lastServerResumeAt) : 0,
    lastStatus: String(src.lastStatus || ""),
  };
}

export async function applyServerXhsGuardResume(resumedAtMs, now = Date.now()) {
  const ts = Number(resumedAtMs || 0);
  if (!Number.isFinite(ts) || ts <= 0) return false;
  const state = await loadXhsGuardState(now);
  if (ts <= state.lastServerResumeAt) return false;
  // Clear active local pause/cooldown in sync with the user's explicit desktop resume,
  // while preserving riskStrikeCount so repeat hits still back off exponentially (#950).
  await saveXhsGuardState({
    ...state,
    riskPausedUntil: 0,
    nextAllowedAt: 0,
    lastServerResumeAt: ts,
  }, now);
  return true;
}

export async function loadXhsGuardState(now = Date.now()) {
  try {
    const stored = await chrome.storage.local.get(XHS_STATE_STORAGE_KEY);
    const state = normalizeXhsGuardState(stored?.[XHS_STATE_STORAGE_KEY], now);
    xhsGuardCache = state;
    return state;
  } catch {
    const fallback = normalizeXhsGuardState(xhsGuardCache, now);
    xhsGuardCache = fallback;
    return fallback;
  }
}

async function saveXhsGuardState(state, now = Date.now()) {
  const clean = normalizeXhsGuardState(state, now);
  xhsGuardCache = clean;
  try {
    await chrome.storage.local.set({ [XHS_STATE_STORAGE_KEY]: clean });
  } catch {}
  return clean;
}

export async function getXhsGuardBlock(now = Date.now(), { force = false } = {}) {
  const state = await loadXhsGuardState(now);
  // risk_control circuit breaker can NEVER be bypassed, even with force: true.
  if (state.riskPausedUntil > now) {
    return {
      blocked: true,
      reason: "risk_control",
      until: state.riskPausedUntil,
      state,
    };
  }
  if (!force && state.nextAllowedAt > now) {
    return {
      blocked: true,
      reason: "cooldown",
      until: state.nextAllowedAt,
      state,
    };
  }
  if (!force && state.runTimestamps.length >= XHS_MAX_PER_HOUR) {
    return {
      blocked: true,
      reason: "hourly_limit",
      until: state.runTimestamps[0] + 3600 * 1000,
      state,
    };
  }
  return { blocked: false, reason: "", until: 0, state };
}

export async function recordXhsActivity({ status = "ok", now = Date.now(), countTowardQuota = true } = {}) {
  const state = await loadXhsGuardState(now);
  const next = { ...state, runTimestamps: [...state.runTimestamps] };
  if (countTowardQuota) {
    next.runTimestamps.push(now);
  }
  next.lastStatus = String(status || "ok");
  const jitteredCooldown = XHS_MIN_COOLDOWN_MS + Math.floor(Math.random() * (XHS_MAX_COOLDOWN_MS - XHS_MIN_COOLDOWN_MS));

  if (status === "risk_control") {
    const isRepeat = next.lastRiskAt > 0 && now - next.lastRiskAt < 48 * 3600 * 1000;
    const strikes = isRepeat ? next.riskStrikeCount + 1 : 1;
    const pauseMs = XHS_RISK_PAUSE_STEPS_MS[Math.min(strikes - 1, XHS_RISK_PAUSE_STEPS_MS.length - 1)];
    next.riskStrikeCount = strikes;
    next.lastRiskAt = now;
    next.riskPausedUntil = Math.max(next.riskPausedUntil, now + pauseMs);
    next.nextAllowedAt = Math.max(next.nextAllowedAt, next.riskPausedUntil);
  } else if (status === "needs_login") {
    next.nextAllowedAt = Math.max(next.nextAllowedAt, now + Math.max(XHS_MAX_COOLDOWN_MS, 5 * 60 * 1000));
  } else if (status === "transient" || status === "error") {
    next.nextAllowedAt = Math.max(next.nextAllowedAt, now + XHS_MAX_COOLDOWN_MS);
  } else {
    next.nextAllowedAt = Math.max(next.nextAllowedAt, now + jitteredCooldown);
    if (next.lastRiskAt > 0 && now - next.lastRiskAt >= 48 * 3600 * 1000 && now >= next.riskPausedUntil) {
      next.riskStrikeCount = 0;
    }
  }
  return saveXhsGuardState(next, now);
}

// Executed in page MAIN world (strictly read-only; NEVER reads cookies/tokens).
export function probeXhsPageStateInPage() {
  const isElVisible = (el) => {
    if (!el) return false;
    try {
      const st = window.getComputedStyle(el);
      if (!st || st.display === "none" || st.visibility === "hidden" || Number(st.opacity || 1) <= 0.05) {
        return false;
      }
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && (el.offsetParent !== null || st.position === "fixed" || st.position === "sticky");
    } catch {
      return false;
    }
  };
  const isBigVisibleEl = (el, minW = 80, minH = 80) => {
    if (!isElVisible(el)) return false;
    try {
      const r = el.getBoundingClientRect();
      return r.width >= minW && r.height >= minH;
    } catch {
      return false;
    }
  };
  const unwrap = (v) => {
    if (!v || typeof v !== "object") return v;
    if ("_rawValue" in v) return v._rawValue;
    if ("value" in v && Object.keys(v).length <= 3) return v.value;
    return v;
  };

  const hrefNow = String(location.href || "");
  const pathname = String(location.pathname || "");
  const isCaptchaUrl = /\/website-login\/captcha(?:\?|$|\/)/i.test(hrefNow);

  const xhsCaptchaSelectors = [
    ".captcha-container",
    "#captcha-container",
    ".red-captcha",
    ".reds-captcha",
    ".verify-bar-box",
    ".captcha-modal",
    ".xhs-captcha",
    "iframe[src*='website-login/captcha']",
    "iframe[src*='captcha.xiaohongshu']",
    "iframe[src*='verify.xiaohongshu']",
    "iframe[src*='redcaptcha']",
  ];
  let hasVisibleCaptcha = false;
  for (const sel of xhsCaptchaSelectors) {
    for (const el of document.querySelectorAll(sel)) {
      if (isBigVisibleEl(el, 80, 80)) {
        hasVisibleCaptcha = true;
        break;
      }
    }
    if (hasVisibleCaptcha) break;
  }

  const loginSelectors = [
    ".login-container",
    ".login-modal",
    ".reds-modal .login-box",
    "[class*='login-modal']",
  ];
  let hasVisibleLoginModal = false;
  for (const sel of loginSelectors) {
    for (const el of document.querySelectorAll(sel)) {
      if (isBigVisibleEl(el, 160, 120)) {
        hasVisibleLoginModal = true;
        break;
      }
    }
    if (hasVisibleLoginModal) break;
  }

  let hasInitialState = false;
  let loggedIn = null;
  let guest = null;
  let hasUserId = false;
  let hasProfileData = false;
  let hasNotes = false;
  let hasNoteDetail = false;
  try {
    const st = window.__INITIAL_STATE__;
    if (st && typeof st === "object") {
      hasInitialState = true;
      const userMod = unwrap(st.user) || {};
      const rawLoggedIn = unwrap(userMod.loggedIn);
      if (typeof rawLoggedIn === "boolean") loggedIn = rawLoggedIn;
      const userInfo = unwrap(userMod.userInfo) || {};
      if (typeof userInfo.guest === "boolean") guest = userInfo.guest;
      else if (typeof userMod.guest === "boolean") guest = userMod.guest;
      const uid = userInfo.userId || userInfo.user_id || "";
      hasUserId = Boolean(typeof uid === "string" ? uid.trim() : uid);
      const userPageData = unwrap(userMod.userPageData);
      hasProfileData = Boolean(userPageData && userPageData.basicInfo);
      const rawNotes = unwrap(userMod.notes);
      const flatNotes = Array.isArray(rawNotes) ? rawNotes.flat(2) : [];
      hasNotes = flatNotes.some((entry) => {
        const card = entry?.noteCard || entry;
        return Boolean(entry?.id || card?.noteId || card?.id);
      });
      const detailMap = unwrap(st?.note?.noteDetailMap) || {};
      hasNoteDetail = Object.values(detailMap).some((v) => v && v.note);
    }
  } catch {}

  if (!hasNotes) {
    hasNotes = Boolean(document.querySelector("section.note-item"));
  }

  const parts = [];
  for (const sel of [
    ".error-page",
    ".error-container",
    ".exception-container",
    ".empty-container",
    ".access-denied",
    ".verify-container",
    ".captcha-container",
    ".toast",
    ".reds-toast",
    ".reds-modal",
    ".login-container",
    ".login-modal",
    "[role='alert']",
    "[role='dialog']",
  ]) {
    for (const el of document.querySelectorAll(sel)) {
      if (isElVisible(el)) {
        parts.push(String(el.innerText || "").slice(0, 600));
      }
    }
  }
  const sysText = parts.join("\n").slice(0, 3000);
  const noContent = !hasNotes && !hasNoteDetail;
  const bodySnippet = noContent ? String(document.body?.innerText || "").slice(0, 1200) : "";
  const riskTextPool = noContent ? `${sysText}\n${bodySnippet}` : sysText;
  const hasRiskKeyword = /300011|300012|\b461\b|安全验证|滑块验证|请通过安全验证|访问过于频繁|操作过于频繁/.test(riskTextPool);
  const is404 =
    /\/404(?:\?|$)/.test(pathname) ||
    /\/404(?:\?|$)/.test(hrefNow) ||
    (noContent && /当前笔记暂时无法浏览|页面不见了|你访问的页面不见了/.test(bodySnippet));

  const authenticated = loggedIn === true && guest !== true && hasUserId && !isCaptchaUrl && !hasVisibleCaptcha;
  const confirmedLoggedOut = (loggedIn === false || guest === true || (hasVisibleLoginModal && !hasUserId)) && !(loggedIn === true && guest !== true);

  return {
    is404,
    isCaptchaUrl,
    hasVisibleCaptcha,
    hasVisibleLoginModal,
    hasRiskKeyword,
    hasInitialState,
    hasProfileData,
    hasNotes,
    hasNoteDetail,
    loggedIn,
    guest,
    hasUserId,
    authenticated,
    confirmedLoggedOut,
    pathname,
  };
}

function getLocalOriginFromConfig(cfg) {
  const base = normalizeBase(cfg?.clientUrl);
  if (!base || !cfg?.clipToken) return "";
  try {
    const parsedBase = new URL(base);
    if (parsedBase.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(parsedBase.hostname)) {
      return "";
    }
    return parsedBase.origin;
  } catch {
    return "";
  }
}

async function maybeSendXhsAuthHeartbeat(loadConfig, { authenticated = true, guest = false, captcha = false, source = "passive_tab" } = {}) {
  if (!authenticated || guest || captcha) return false;
  const now = Date.now();
  let last = null;
  try {
    const stored = await chrome.storage.local.get(XHS_HEARTBEAT_STORAGE_KEY);
    last = stored?.[XHS_HEARTBEAT_STORAGE_KEY] || null;
  } catch {}
  if (
    last &&
    last.lastAuthState === "authenticated" &&
    Number(last.lastSentAt || 0) > 0 &&
    now - Number(last.lastSentAt) < XHS_HEARTBEAT_MIN_INTERVAL_MS
  ) {
    return false;
  }
  const cfg = await loadConfig();
  const origin = getLocalOriginFromConfig(cfg);
  if (!origin) return false;
  const resp = await fetch(`${origin}/api/viral/radar/worker/auth-heartbeat`, {
    method: "POST",
    credentials: "omit",
    signal: AbortSignal.timeout(6000),
    headers: {
      "Content-Type": "application/json",
      "X-Handraw-Clip-Token": cfg.clipToken,
      "X-Handraw-Worker-Version": WORKER_VERSION,
    },
    body: JSON.stringify({
      platform: "xiaohongshu",
      authenticated: true,
      guest: false,
      captcha: false,
      source: String(source || "passive_tab"),
    }),
  }).catch(() => null);
  if (!resp || !resp.ok) return false;
  try {
    await chrome.storage.local.set({
      [XHS_HEARTBEAT_STORAGE_KEY]: { lastSentAt: now, lastAuthState: "authenticated" },
    });
  } catch {}
  return true;
}

function extractXhsUserIdFromUrl(url) {
  const m = String(url || "").match(/\/user\/profile\/([A-Za-z0-9]{16,40})/);
  return m ? m[1] : "";
}

async function inspectExistingXhsTabsReadOnly(targetProfileUrl, loadConfig) {
  const targetUid = extractXhsUserIdFromUrl(targetProfileUrl);
  const openTabs = await chrome.tabs.query({ url: "*://*.xiaohongshu.com/*" }).catch(() => []);
  let riskTabDetected = false;
  let matchedTabId = null;

  for (const tb of openTabs) {
    if (!tb || typeof tb.id !== "number" || tb.discarded || tb.status !== "complete") continue;
    if (internalXhsTabIds.has(tb.id)) continue;
    const probeRes = await chrome.scripting.executeScript({
      target: { tabId: tb.id },
      world: "MAIN",
      func: probeXhsPageStateInPage,
    }).catch(() => null);
    const probe = probeRes?.[0]?.result;
    if (!probe) continue;
    if (probe.isCaptchaUrl || probe.hasVisibleCaptcha) {
      riskTabDetected = true;
      continue;
    }
    if (probe.authenticated && !probe.guest && !probe.hasVisibleCaptcha && !probe.isCaptchaUrl) {
      void maybeSendXhsAuthHeartbeat(loadConfig, {
        authenticated: true,
        guest: false,
        captcha: false,
        source: "passive_tab",
      });
    }
    if (targetUid && extractXhsUserIdFromUrl(tb.url || "") === targetUid && !probe.is404) {
      matchedTabId = tb.id;
    }
  }
  return { riskTabDetected, matchedTabId };
}

async function waitForXhsProfileReady(tabId, maxWaitMs = XHS_HYDRATION_TIMEOUT_MS) {
  const start = Date.now();
  let lastProbe = null;
  while (Date.now() - start < maxWaitMs) {
    const res = await chrome.scripting.executeScript({
      target: { tabId },
      world: "MAIN",
      func: probeXhsPageStateInPage,
    }).catch(() => null);
    const probe = res?.[0]?.result || null;
    if (probe) {
      lastProbe = probe;
      if (probe.isCaptchaUrl || probe.hasVisibleCaptcha) {
        return { reason: "risk_control", probe };
      }
      if (probe.hasNotes) {
        return { reason: "notes_ready", probe };
      }
      if (probe.hasRiskKeyword) {
        return { reason: "risk_control", probe };
      }
      if (probe.is404) {
        return { reason: "404", probe };
      }
      const elapsed = Date.now() - start;
      if (elapsed >= XHS_SETTLED_LOGOUT_MIN_WAIT_MS && probe.confirmedLoggedOut) {
        return { reason: "needs_login", probe };
      }
    }
    await sleep(XHS_HYDRATION_POLL_MS + Math.floor(Math.random() * 180));
  }
  return { reason: "timeout", probe: lastProbe };
}

export function getActiveRadarPlatform() {
  return radarBusy ? activeRadarPlatform : "";
}

export function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function normalizeBase(url) {
  return String(url || "").trim().replace(/\/api\/inspirations\/clip\/?$/i, "").replace(/\/+$/, "");
}

export function waitForTabComplete(tabId, timeoutMs = 20000) {
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
      resolve(ok);
    };
    const onUpdated = (id, info) => {
      if (id === tabId && info.status === "complete") finish(true);
    };
    const onRemoved = (id) => {
      if (id === tabId) finish(false);
    };
    const timer = setTimeout(() => finish(false), timeoutMs);
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);
    chrome.tabs.get(tabId, (tab) => {
      if (chrome.runtime.lastError) {
        finish(false);
      } else if (tab && tab.status === "complete") {
        finish(true);
      }
    });
  });
}

// Executed in page MAIN world to read Douyin profile header & recent works (incremental-aware #518).
function extractDouyinProfileInPage(maxItems, knownItemIds = []) {
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };

  const hasVisibleCaptcha = () => {
    for (const el of document.querySelectorAll('[class*="captcha"], [id*="captcha"], iframe[src*="verify"], iframe[src*="captcha"]')) {
      try {
        const st = window.getComputedStyle(el);
        const r = el.getBoundingClientRect();
        if (st && st.display !== "none" && st.visibility !== "hidden" && Number(st.opacity || 1) > 0.05 && r.width >= 80 && r.height >= 80) {
          return true;
        }
      } catch {}
    }
    return false;
  };
  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  const hasCaptcha = /安全验证|拖动滑块|完成拼图|请完成下列验证/.test(bodyText) || hasVisibleCaptcha();

  const links = Array.from(document.querySelectorAll('a[href*="/video/"], a[href*="/note/"]'));
  if (!links.length) {
    if (hasCaptcha) {
      return { status: "needs_login", error: "抖音触发了安全验证，请在 Chrome 打开抖音主页过一次验证" };
    }
    const needLogin = /登录后即可查看|扫码登录|登录抖音/.test(bodyText);
    if (needLogin) {
      return { status: "needs_login", error: "请先在 Chrome 中登录抖音网页版，再刷新对标雷达" };
    }
  }

  // Creator header metadata (skip generic site titles)
  const isBadName = (s) => !s || /^(抖音|登录|立即登录|抖音-记录美好生活|记录美好生活)$/.test(s);
  let name = "";
  for (const sel of ['[data-e2e="user-info"] h1', 'h1', '[data-e2e="user-info"] span']) {
    const txt = (document.querySelector(sel)?.textContent || "").trim();
    if (!isBadName(txt)) { name = txt; break; }
  }
  if (isBadName(name)) {
    const t = (document.title || "").replace(/的主页.*|-\s*抖音.*$/g, "").trim();
    if (!isBadName(t)) name = t;
  }
  if (isBadName(name)) {
    const metaDesc = document.querySelector('meta[name="description"]')?.content || "";
    const mm = metaDesc.match(/^([^，,。！？\s]{1,32})的主页/);
    if (mm && !isBadName(mm[1])) name = mm[1];
  }
  // Creator profile avatar: strictly exclude logged-in user's top navbar (<header>/<nav>)
  // and small (<64px) avatars; locate the large profile avatar near <h1> / user-detail.
  let avatarUrl = "";
  const isNavAvatar = (img) => Boolean(img.closest('header, nav, [data-e2e="douyin-header"], [id*="header"], [class*="header-right"]'));
  const isLargeSquareAvatar = (img) => {
    if (!img || !img.src || isNavAvatar(img)) return false;
    const r = img.getBoundingClientRect();
    const w = r.width || img.naturalWidth || 0;
    const h = r.height || img.naturalHeight || 0;
    if (w < 64 || h < 64) return false;
    const ratio = w / h;
    return ratio >= 0.75 && ratio <= 1.35;
  };
  const h1Node = document.querySelector('[data-e2e="user-info"] h1') || document.querySelector("h1");
  let scope = h1Node?.parentElement;
  for (let depth = 0; depth < 5 && scope && !avatarUrl; depth++, scope = scope.parentElement) {
    if (scope === document.body || scope.tagName === "HEADER") break;
    const imgs = Array.from(scope.querySelectorAll("img")).filter(isLargeSquareAvatar);
    const best = imgs.find((im) => /avatar|aweme-avatar|face/i.test(im.src)) || imgs[0];
    if (best?.src) avatarUrl = best.src;
  }
  if (!avatarUrl) {
    const cands = Array.from(document.querySelectorAll('img[src*="aweme-avatar"], img[src*="douyinpic.com"][src*="avatar"]'))
      .filter(isLargeSquareAvatar)
      .sort((a, b) => (b.getBoundingClientRect().width || 0) - (a.getBoundingClientRect().width || 0));
    if (cands[0]?.src) avatarUrl = cands[0].src;
  }

  let followers = 0;
  const fanEl = document.querySelector('[data-e2e="user-info-fans"] [data-e2e="user-info-fans-value"], [data-e2e="user-info-fans"]');
  if (fanEl?.textContent) followers = parseCount(fanEl.textContent);

  const knownSet = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
  const seen = new Set();
  const posts = [];
  let skippedExisting = 0;
  let hitKnown = false;
  for (const a of links) {
    const href = a.href || "";
    const m = href.match(/\/(video|note)\/(\d{10,25})/);
    if (!m) continue;
    const itemId = m[2];
    if (seen.has(itemId)) continue;
    seen.add(itemId);

    const card = a.closest("li") || a;
    const cardText = String(card.innerText || "");
    const isPinned = /置顶/.test(cardText.slice(0, 40));
    if (knownSet.has(itemId.toLowerCase())) {
      skippedExisting++;
      hitKnown = true;
      // Stop immediately once reaching a non-pinned already-ingested work.
      if (!isPinned) break;
      continue;
    }

    const img = card.querySelector("img");
    const coverUrl = img?.currentSrc || img?.src || "";
    const coverWidth = img?.naturalWidth || 0;
    const coverHeight = img?.naturalHeight || 0;

    // Extract title from dedicated caption node, img alt, or link text
    const titleNode = card.querySelector("p") || a.querySelector("p");
    let title = (titleNode?.textContent || img?.alt || "").trim();
    if (!title) {
      title = cardText.split("\n").map((x) => x.trim()).filter((x) => x && !/^[0-9.,万wW亿]+$/.test(x) && !/置顶/.test(x))[0] || "";
    }
    if (!title) title = `抖音作品 ${itemId.slice(-6)}`;

    // Find like count (typically a short numeric/万 token inside the card)
    let likes = 0;
    const spans = Array.from(card.querySelectorAll("span"));
    for (const sp of spans) {
      const t = (sp.textContent || "").trim();
      if (/^[0-9]+(?:\.[0-9]+)?[万wW亿kK]?$/.test(t)) {
        const v = parseCount(t);
        if (v > likes) likes = v;
      }
    }

    posts.push({
      itemId,
      title: title.slice(0, 160),
      sourceUrl: `https://www.douyin.com/${m[1]}/${itemId}`,
      coverUrl,
      coverWidth,
      coverHeight,
      contentType: m[1] === "note" ? "note" : "video",
      metrics: { likes, metricSource: "clipper" },
    });
    if (posts.length >= maxItems) break;
  }

  if (!posts.length && skippedExisting > 0) {
    return {
      status: "ok",
      unchanged: true,
      skippedExisting,
      hitKnown,
      profile: { name, avatarUrl, followers },
      posts: [],
    };
  }
  if (!posts.length) {
    return {
      status: hasCaptcha ? "needs_login" : "error",
      error: hasCaptcha ? "抖音触发了安全验证，请在 Chrome 打开主页验证后重试" : "未在抖音主页读取到公开作品列表（可能需要登录抖音网页版）",
      profile: { name, avatarUrl, followers },
    };
  }
  return {
    status: "ok",
    skippedExisting,
    hitKnown,
    profile: { name, avatarUrl, followers },
    posts,
  };
}

// Executed in page MAIN world to read Xiaohongshu profile & notes via __INITIAL_STATE__ + DOM fallback (incremental-aware #518).
function extractXiaohongshuProfileInPage(maxItems, knownItemIds = []) {
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };

  const isElVisible = (el) => {
    if (!el) return false;
    try {
      const st = window.getComputedStyle(el);
      if (!st || st.display === "none" || st.visibility === "hidden" || Number(st.opacity || 1) <= 0.05) {
        return false;
      }
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && (el.offsetParent !== null || st.position === "fixed" || st.position === "sticky");
    } catch {
      return false;
    }
  };
  const isBigVisibleEl = (el, minW = 80, minH = 80) => {
    if (!isElVisible(el)) return false;
    try {
      const r = el.getBoundingClientRect();
      return r.width >= minW && r.height >= minH;
    } catch {
      return false;
    }
  };
  const unwrap = (v) => {
    if (!v || typeof v !== "object") return v;
    if ("_rawValue" in v) return v._rawValue;
    if ("value" in v && Object.keys(v).length <= 3) return v.value;
    return v;
  };
  const hasVisibleXhsCaptcha = () => {
    const selectors = [
      ".captcha-container",
      "#captcha-container",
      ".red-captcha",
      ".reds-captcha",
      ".verify-bar-box",
      ".captcha-modal",
      ".xhs-captcha",
      "iframe[src*='website-login/captcha']",
      "iframe[src*='captcha.xiaohongshu']",
      "iframe[src*='verify.xiaohongshu']",
      "iframe[src*='redcaptcha']",
    ];
    for (const sel of selectors) {
      for (const el of document.querySelectorAll(sel)) {
        if (isBigVisibleEl(el, 80, 80)) return true;
      }
    }
    return false;
  };
  const hasVisibleLoginModal = () => {
    for (const sel of [".login-container", ".login-modal", ".reds-modal .login-box", "[class*='login-modal']"]) {
      for (const el of document.querySelectorAll(sel)) {
        if (isBigVisibleEl(el, 160, 120)) return true;
      }
    }
    return false;
  };

  const hrefNow = String(location.href || "");
  const pathname = String(location.pathname || "");
  const isCaptchaUrl = /\/website-login\/captcha(?:\?|$|\/)/i.test(hrefNow);
  const visibleCaptcha = hasVisibleXhsCaptcha();
  if (isCaptchaUrl || visibleCaptcha) {
    return {
      status: "risk_control",
      error: "小红书触发安全验证，已自动熔断暂停小红书巡检（请在 Chrome 正常浏览过一次验证后再恢复）",
    };
  }

  let loggedIn = null;
  let guest = null;
  let hasUserId = false;
  try {
    const uMod = unwrap(window.__INITIAL_STATE__?.user) || {};
    const rawLoggedIn = unwrap(uMod.loggedIn);
    if (typeof rawLoggedIn === "boolean") loggedIn = rawLoggedIn;
    const uInfo = unwrap(uMod.userInfo) || {};
    if (typeof uInfo.guest === "boolean") guest = uInfo.guest;
    else if (typeof uMod.guest === "boolean") guest = uMod.guest;
    const uid = uInfo.userId || uInfo.user_id || "";
    hasUserId = Boolean(typeof uid === "string" ? uid.trim() : uid);
  } catch {}

  let name = "";
  let avatarUrl = "";
  let bio = "";
  let followers = 0;
  const posts = [];
  const seen = new Set();

  // 1. Prefer structured window.__INITIAL_STATE__ (richest metadata + exact aspect ratio)
  try {
    const st = window.__INITIAL_STATE__;
    const uPage = st?.user?.userPageData?._rawValue || st?.user?.userPageData?.value || st?.user?.userPageData;
    const basic = uPage?.basicInfo;
    if (basic) {
      name = String(basic.nickname || "").trim();
      avatarUrl = String(basic.imageb || basic.images || "").trim();
      bio = String(basic.desc || "").trim();
    }
    const interactions = Array.isArray(uPage?.interactions) ? uPage.interactions : [];
    for (const it of interactions) {
      if (it?.type === "fans" || /粉丝/.test(String(it?.name || ""))) {
        followers = parseCount(it.count);
      }
    }
    const knownSet = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
    let skippedExisting = 0;
    let hitKnown = false;
    const rawNotes = st?.user?.notes?._rawValue || st?.user?.notes?.value || st?.user?.notes;
    const flatNotes = Array.isArray(rawNotes) ? rawNotes.flat(2) : [];
    for (const entry of flatNotes) {
      const card = entry?.noteCard || entry;
      const nid = String(entry?.id || card?.noteId || card?.id || "").trim();
      if (!nid || seen.has(nid)) continue;
      seen.add(nid);
      const isSticky = Boolean(card?.interactInfo?.sticky || entry?.sticky);
      if (knownSet.has(nid.toLowerCase())) {
        skippedExisting++;
        hitKnown = true;
        if (!isSticky) break;
        continue;
      }
      const cover = card?.cover || {};
      const coverUrl = String(cover.urlDefault || cover.urlPre || cover.url || "").trim();
      const title = String(card?.displayTitle || card?.title || "").trim() || `小红书笔记 ${nid.slice(-6)}`;
      const likes = parseCount(card?.interactInfo?.likedCount || 0);
      let tok = String(entry?.xsecToken || card?.xsecToken || entry?.xsec_token || card?.xsec_token || "").trim();
      if (!tok) {
        try {
          const domA = document.querySelector(`a[href*="${nid}"]`);
          if (domA?.href) {
            tok = new URL(domA.href).searchParams.get("xsec_token") || "";
          }
        } catch {}
      }
      const xsec = tok ? `?xsec_token=${encodeURIComponent(tok)}&xsec_source=pc_user` : "";
      let notePubAt = "";
      const rawNoteTs = Number(card?.time || card?.createTime || card?.lastUpdateTime || entry?.time || entry?.createTime || 0);
      if (rawNoteTs > 0) {
        const d = new Date(rawNoteTs > 1e12 ? rawNoteTs : rawNoteTs * 1000);
        if (!Number.isNaN(d.getTime())) notePubAt = d.toISOString();
      }
      posts.push({
        itemId: nid,
        title: title.slice(0, 160),
        sourceUrl: `https://www.xiaohongshu.com/explore/${nid}${xsec}`,
        coverUrl,
        coverWidth: Number(cover.width || 0),
        coverHeight: Number(cover.height || 0),
        contentType: card?.type === "video" ? "video" : "note",
        publishedAt: notePubAt,
        metrics: { likes, metricSource: "clipper" },
      });
      if (posts.length >= maxItems) break;
    }
    window.__handrawXhsSkip = skippedExisting;
    window.__handrawXhsHitKnown = hitKnown;
  } catch {}

  let skippedExisting = Number(window.__handrawXhsSkip || 0);
  let hitKnown = Boolean(window.__handrawXhsHitKnown);
  try { delete window.__handrawXhsSkip; delete window.__handrawXhsHitKnown; } catch {}

  // 2. DOM fallback if __INITIAL_STATE__ was stripped or empty
  if (!name) {
    name = (document.querySelector(".user-name")?.textContent || document.title.replace(/\s*-\s*小红书.*$/, "")).trim();
  }
  if (!avatarUrl) {
    const xhsAva = Array.from(document.querySelectorAll("#userPageContainer .avatar-wrapper img, .user-info .avatar-wrapper img, .user-info .user-image img"))
      .find((im) => im.src && !im.closest("header, nav, .side-bar") && (im.getBoundingClientRect().width || im.naturalWidth || 0) >= 64);
    if (xhsAva?.src) avatarUrl = xhsAva.src;
  }
  if (!posts.length && skippedExisting === 0) {
    const knownSetDom = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
    const cards = Array.from(document.querySelectorAll("section.note-item"));
    for (const c of cards) {
      const a = c.querySelector('a.cover, a[href*="/explore/"], a[href*="/user/profile/"]');
      const href = a?.href || "";
      const m = href.match(/\/(?:explore|profile\/[^/]+)\/([A-Za-z0-9]{16,32})/);
      const nid = m ? m[1] : "";
      if (!nid || seen.has(nid)) continue;
      seen.add(nid);
      if (knownSetDom.has(nid.toLowerCase())) {
        skippedExisting++;
        hitKnown = true;
        if (!/置顶/.test((c.innerText || "").slice(0, 30))) break;
        continue;
      }
      const img = c.querySelector("img");
      const title = (c.querySelector(".title span, .title, a.title")?.textContent || img?.alt || "").trim() || `小红书笔记 ${nid.slice(-6)}`;
      const likes = parseCount(c.querySelector(".like-wrapper .count, .count")?.textContent || "0");
      let domTok = "";
      try {
        if (href) domTok = new URL(href).searchParams.get("xsec_token") || "";
      } catch {}
      const domXsec = domTok ? `?xsec_token=${encodeURIComponent(domTok)}&xsec_source=pc_user` : "";
      posts.push({
        itemId: nid,
        title: title.slice(0, 160),
        sourceUrl: `https://www.xiaohongshu.com/explore/${nid}${domXsec}`,
        coverUrl: img?.currentSrc || img?.src || "",
        coverWidth: img?.naturalWidth || 0,
        coverHeight: img?.naturalHeight || 0,
        contentType: c.querySelector(".play-icon") ? "video" : "note",
        metrics: { likes, metricSource: "clipper" },
      });
      if (posts.length >= maxItems) break;
    }
  }

  if (!posts.length && skippedExisting > 0) {
    return {
      status: "ok",
      unchanged: true,
      skippedExisting,
      hitKnown,
      profile: { name, avatarUrl, bio, followers },
      posts: [],
    };
  }
  if (!posts.length) {
    const sysParts = [];
    for (const sel of [
      ".error-page",
      ".error-container",
      ".exception-container",
      ".empty-container",
      ".access-denied",
      ".verify-container",
      ".captcha-container",
      ".toast",
      ".reds-toast",
      ".reds-modal",
      ".login-container",
      ".login-modal",
      "[role='alert']",
      "[role='dialog']",
    ]) {
      for (const el of document.querySelectorAll(sel)) {
        if (isElVisible(el)) sysParts.push(String(el.innerText || "").slice(0, 600));
      }
    }
    const bodySnippet = String(document.body?.innerText || "").slice(0, 1200);
    const riskPool = `${sysParts.join("\n")}\n${bodySnippet}`;
    if (/300011|300012|\b461\b|安全验证|滑块验证|请通过安全验证|访问过于频繁|操作过于频繁/.test(riskPool)) {
      return {
        status: "risk_control",
        error: "小红书触发安全验证或频率限制，已自动熔断暂停小红书巡检（请在 Chrome 正常浏览过一次验证后再恢复）",
        profile: { name, avatarUrl, bio, followers },
      };
    }
    const is404 =
      /\/404(?:\?|$)/.test(pathname) ||
      /\/404(?:\?|$)/.test(hrefNow) ||
      /页面不见了|你访问的页面不见了|该用户不存在|账号已注销/.test(bodySnippet);
    if (is404) {
      return {
        status: "transient",
        error: "小红书主页返回 404 或暂时无法访问，未判定为未登录",
        profile: { name, avatarUrl, bio, followers },
      };
    }
    const loginModalVisible = hasVisibleLoginModal();
    const confirmedLoggedOut =
      (loggedIn === false || guest === true || (loginModalVisible && !hasUserId)) &&
      !(loggedIn === true && guest !== true);
    if (confirmedLoggedOut) {
      return {
        status: "needs_login",
        error: "确认当前小红书处于未登录或游客态，请先在 Chrome 登录小红书网页版后再刷新对标雷达",
        profile: { name, avatarUrl, bio, followers },
      };
    }
    if (loggedIn === true && guest !== true) {
      return {
        status: "transient",
        error: "已登录小红书，但该主页暂无公开笔记或仍在加载中（私密/0 篇公开笔记/骨架屏）",
        profile: { name, avatarUrl, bio, followers },
      };
    }
    return {
      status: "transient",
      error: "未在小红书主页读取到公开笔记（页面仍在加载或暂未完成渲染，稍后自动重试）",
      profile: { name, avatarUrl, bio, followers },
    };
  }
  return {
    status: "ok",
    skippedExisting,
    hitKnown,
    profile: { name, avatarUrl, bio, followers },
    posts,
  };
}

// Fetch & cache rotating X GraphQL queryIds from fa0311/twitter-openapi (opencli strategy).
// Runs in the Extension Service Worker so x.com's page CSP cannot block raw.githubusercontent.com.
export async function fetchTwitterOpenApiOps() {
  const now = Date.now();
  try {
    const stored = await chrome.storage.local.get(X_OPS_CACHE_KEY);
    const cached = stored?.[X_OPS_CACHE_KEY];
    if (cached && cached.fetchedAt && now - cached.fetchedAt < X_OPS_TTL_MS && cached.ops) {
      return cached.ops;
    }
  } catch {}

  const normalizeEntry = (entry) => {
    if (!entry || typeof entry.queryId !== "string" || !/^[A-Za-z0-9_-]+$/.test(entry.queryId)) return null;
    const toBoolMap = (val) => {
      if (Array.isArray(val)) {
        return Object.fromEntries(val.filter((k) => typeof k === "string" && k).map((k) => [k, true]));
      }
      if (val && typeof val === "object") {
        return Object.fromEntries(Object.entries(val).filter(([k, v]) => typeof k === "string" && k && typeof v === "boolean"));
      }
      return {};
    };
    return {
      queryId: entry.queryId,
      features: toBoolMap(entry.features ?? entry.featureSwitches),
      fieldToggles: toBoolMap(entry.fieldToggles),
    };
  };

  try {
    const resp = await fetch(X_PLACEHOLDER_URL, {
      method: "GET",
      credentials: "omit",
      signal: AbortSignal.timeout(4500),
    });
    if (resp && resp.ok) {
      const data = await resp.json().catch(() => null);
      if (data && typeof data === "object") {
        const ops = {};
        const ubsn = normalizeEntry(data.UserByScreenName);
        const ut = normalizeEntry(data.UserTweets);
        if (ubsn) ops.UserByScreenName = ubsn;
        if (ut) ops.UserTweets = ut;
        if (ops.UserByScreenName || ops.UserTweets) {
          await chrome.storage.local.set({ [X_OPS_CACHE_KEY]: { fetchedAt: now, ops } }).catch(() => {});
          return ops;
        }
      }
    }
  } catch {}
  return null;
}

export async function saveTwitterOpsCache(discoveredOps) {
  if (!discoveredOps || (!discoveredOps.UserByScreenName && !discoveredOps.UserTweets)) return;
  try {
    const stored = await chrome.storage.local.get(X_OPS_CACHE_KEY);
    const prev = stored?.[X_OPS_CACHE_KEY]?.ops || {};
    const merged = { ...prev, ...discoveredOps };
    await chrome.storage.local.set({ [X_OPS_CACHE_KEY]: { fetchedAt: Date.now(), ops: merged } });
  } catch {}
}

// Executed in page MAIN world to read X (Twitter) creator profile & recent original tweets/articles.
// Architecture modeled after jackwener/opencli:
//   Tier 1: Same-origin GraphQL API (UserByScreenName + UserTweets) using real Chrome session cookies + ct0,
//           with rotating queryId resolution (twitter-openapi placeholder -> baked 2026 defaults -> live bundle scan)
//           and 2026 user.core / user.avatar / X Articles / note_tweet schema support.
//   Tier 2: Resilient DOM polling wait (up to 14s) + incremental scroll harvest fallback if GraphQL is unavailable.
async function extractXProfileInPage(maxItems, handleHint, remoteOps, knownItemIds = []) {
  const sleepIn = (ms) => new Promise((r) => setTimeout(r, ms));
  const BEARER = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";

  const DEFAULT_UBSN = {
    queryId: "IGgvgiOx4QZndDHuD3x9TQ",
    features: {
      hidden_profile_subscriptions_enabled: true,
      profile_label_improvements_pcf_label_in_post_enabled: true,
      responsive_web_profile_redirect_enabled: true,
      rweb_tipjar_consumption_enabled: true,
      responsive_web_graphql_exclude_directive_enabled: true,
      verified_phone_label_enabled: false,
      subscriptions_verification_info_is_identity_verified_enabled: true,
      subscriptions_verification_info_verified_since_enabled: true,
      highlights_tweets_tab_ui_enabled: true,
      responsive_web_twitter_article_notes_tab_enabled: true,
      subscriptions_feature_can_gift_premium: true,
      creator_subscriptions_tweet_preview_api_enabled: true,
      responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
      responsive_web_graphql_timeline_navigation_enabled: true,
    },
    fieldToggles: {
      withPayments: true,
      withAuxiliaryUserLabels: true,
    },
  };

  const DEFAULT_UT = {
    queryId: "lrMzG9qPQHpqJdP3AbM-bQ",
    features: {
      rweb_video_screen_enabled: true,
      rweb_cashtags_enabled: true,
      payments_enabled: false,
      profile_label_improvements_pcf_label_in_post_enabled: true,
      responsive_web_profile_redirect_enabled: true,
      rweb_tipjar_consumption_enabled: true,
      verified_phone_label_enabled: false,
      creator_subscriptions_tweet_preview_api_enabled: true,
      responsive_web_graphql_timeline_navigation_enabled: true,
      responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
      premium_content_api_read_enabled: false,
      communities_web_enable_tweet_community_results_fetch: true,
      c9s_tweet_anatomy_moderator_badge_enabled: true,
      responsive_web_grok_analyze_button_fetch_trends_enabled: false,
      responsive_web_grok_analyze_post_followups_enabled: true,
      rweb_cashtags_composer_attachment_enabled: true,
      responsive_web_jetfuel_frame: true,
      responsive_web_grok_share_attachment_enabled: true,
      responsive_web_grok_annotations_enabled: true,
      articles_preview_enabled: true,
      responsive_web_edit_tweet_api_enabled: true,
      graphql_is_translatable_rweb_tweet_is_translatable_enabled: true,
      view_counts_everywhere_api_enabled: true,
      longform_notetweets_consumption_enabled: true,
      responsive_web_twitter_article_tweet_consumption_enabled: true,
      tweet_awards_web_tipping_enabled: false,
      content_disclosure_indicator_enabled: true,
      content_disclosure_ai_generated_indicator_enabled: true,
      responsive_web_grok_show_grok_translated_post: false,
      responsive_web_grok_analysis_button_from_backend: true,
      post_ctas_fetch_enabled: false,
      freedom_of_speech_not_reach_fetch_enabled: true,
      standardized_nudges_misinfo: true,
      tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled: true,
      longform_notetweets_rich_text_read_enabled: true,
      longform_notetweets_inline_media_enabled: true,
      responsive_web_grok_image_annotation_enabled: true,
      responsive_web_grok_imagine_annotation_enabled: true,
      responsive_web_grok_community_note_auto_translation_is_enabled: false,
      responsive_web_enhance_cards_enabled: false,
    },
    fieldToggles: {
      withPayments: true,
      withAuxiliaryUserLabels: true,
      withArticleRichContentState: true,
      withArticlePlainText: true,
      withArticleSummaryText: true,
      withArticleVoiceOver: true,
      withGrokAnalyze: true,
      withDisallowedReplyControls: true,
    },
  };

  const parseCount = (raw) => {
    const s = String(raw || "").replace(/,/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k|m|b)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    else if (u === "m") n *= 1e6;
    else if (u === "b") n *= 1e9;
    return Math.round(n);
  };

  const getCookie = (name) => {
    const m = String(document.cookie || "").match(new RegExp(`(?:^|;\\s*)${name}=([^;]+)`));
    return m ? decodeURIComponent(m[1]) : "";
  };

  const mergeOp = (cand, fallback) => {
    const qid = cand && typeof cand.queryId === "string" && /^[A-Za-z0-9_-]+$/.test(cand.queryId)
      ? cand.queryId
      : fallback.queryId;
    const hasFeat = cand?.features && typeof cand.features === "object" && Object.keys(cand.features).length > 0;
    const hasToggles = cand?.fieldToggles && typeof cand.fieldToggles === "object" && Object.keys(cand.fieldToggles).length > 0;
    return {
      queryId: qid,
      features: hasFeat ? { ...fallback.features, ...cand.features } : fallback.features,
      fieldToggles: hasToggles ? { ...fallback.fieldToggles, ...cand.fieldToggles } : fallback.fieldToggles,
    };
  };

  const dedupeOps = (list) => {
    const seenQ = new Set();
    const out = [];
    for (const op of list) {
      if (!op || !op.queryId || seenQ.has(op.queryId)) continue;
      seenQ.add(op.queryId);
      out.push(op);
    }
    return out;
  };

  const parseOpFromBundle = (text, opName) => {
    if (!text || !opName) return null;
    const esc = opName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    const reA = new RegExp(`queryId:"([A-Za-z0-9_-]+)"[^}]{0,400}operationName:"${esc}"`);
    const reB = new RegExp(`operationName:"${esc}"[^}]{0,400}queryId:"([A-Za-z0-9_-]+)"`);
    let qid = null;
    let idx = -1;
    const mA = text.match(reA);
    if (mA && typeof mA.index === "number") {
      qid = mA[1];
      idx = mA.index;
    } else {
      const mB = text.match(reB);
      if (mB && typeof mB.index === "number") {
        qid = mB[1];
        idx = mB.index;
      }
    }
    if (!qid) return null;
    const win = text.slice(Math.max(0, idx - 500), Math.min(text.length, idx + 1600));
    const quotedKeys = (src) => (src ? Array.from(src.matchAll(/"([^"]+)"/g)).map((m) => m[1]) : []);
    const toFlags = (keys) => Object.fromEntries(keys.filter(Boolean).map((k) => [k, true]));
    return {
      queryId: qid,
      features: toFlags(quotedKeys(win.match(/featureSwitches:\[([^\]]*)\]/)?.[1])),
      fieldToggles: toFlags(quotedKeys(win.match(/fieldToggles:\[([^\]]*)\]/)?.[1])),
    };
  };

  let bundleScanPromise = null;
  const scanLiveBundlesOnce = () => {
    if (bundleScanPromise) return bundleScanPromise;
    bundleScanPromise = (async () => {
      const found = { UserByScreenName: null, UserTweets: null };
      try {
        const rawUrls = Array.from(document.scripts)
          .map((s) => s.src)
          .filter(Boolean)
          .concat(
            performance.getEntriesByType("resource")
              .map((r) => r.name)
              .filter((u) => typeof u === "string" && u.includes("client-web") && u.endsWith(".js")),
          );
        const unique = Array.from(new Set(rawUrls)).filter((u) => /twimg\.com|x\.com|twitter\.com/i.test(u));
        // Prioritize main / api bundles first, then tail chunks (where lazy operation maps live).
        const priority = unique.filter((u) => /\/(?:main|api|bundle\.Profile)\./i.test(u));
        const others = unique.filter((u) => !priority.includes(u));
        const candidates = Array.from(new Set([...priority, ...others.slice(0, 10), ...others.slice(-14)])).slice(0, 26);

        for (const scriptUrl of candidates) {
          if (found.UserByScreenName && found.UserTweets) break;
          try {
            const ctrl = new AbortController();
            const timer = setTimeout(() => ctrl.abort(), 3000);
            const resp = await fetch(scriptUrl, { signal: ctrl.signal });
            clearTimeout(timer);
            if (!resp.ok) continue;
            const text = await resp.text();
            if (!found.UserByScreenName) {
              const op = parseOpFromBundle(text, "UserByScreenName");
              if (op) found.UserByScreenName = op;
            }
            if (!found.UserTweets) {
              const op = parseOpFromBundle(text, "UserTweets");
              if (op) found.UserTweets = op;
            }
          } catch {}
        }
      } catch {}
      return found;
    })();
    return bundleScanPromise;
  };

  const buildGqlUrl = (opName, op, variables) => {
    const params = [
      `variables=${encodeURIComponent(JSON.stringify(variables))}`,
      `features=${encodeURIComponent(JSON.stringify(op.features || {}))}`,
    ];
    if (op.fieldToggles && Object.keys(op.fieldToggles).length > 0) {
      params.push(`fieldToggles=${encodeURIComponent(JSON.stringify(op.fieldToggles))}`);
    }
    return `/i/api/graphql/${op.queryId}/${opName}?${params.join("&")}`;
  };

  const gqlCall = async (opName, initialCandidates, fallbackDef, variables, headers, discoveredOut) => {
    let lastStatus = 0;
    let tried = new Set();

    const tryList = async (list) => {
      for (const rawOp of list) {
        const op = mergeOp(rawOp, fallbackDef);
        if (tried.has(op.queryId)) continue;
        tried.add(op.queryId);
        try {
          const ctrl = new AbortController();
          const timer = setTimeout(() => ctrl.abort(), 10000);
          const resp = await fetch(buildGqlUrl(opName, op, variables), {
            headers,
            credentials: "include",
            signal: ctrl.signal,
          });
          clearTimeout(timer);
          lastStatus = resp.status;
          if (resp.ok) {
            const json = await resp.json().catch(() => null);
            if (json && typeof json === "object") {
              return { ok: true, data: json, op };
            }
          }
          if (resp.status === 401 || resp.status === 403 || resp.status === 429) {
            return { ok: false, status: resp.status };
          }
        } catch {
          lastStatus = -1;
        }
      }
      return null;
    };

    const first = await tryList(initialCandidates);
    if (first) return first;

    // On 400/404/422 (stale queryId), scan live X JS bundles on-demand and retry once.
    const liveOps = await scanLiveBundlesOnce();
    if (liveOps?.[opName]) {
      const freshOp = mergeOp(liveOps[opName], fallbackDef);
      const second = await tryList([freshOp]);
      if (second?.ok) {
        discoveredOut[opName] = freshOp;
        return second;
      }
      if (second) return second;
    }
    return { ok: false, status: lastStatus };
  };

  const cleanTweetText = (rawText, urlsEntity) => {
    let txt = String(rawText || "");
    if (Array.isArray(urlsEntity)) {
      for (const u of urlsEntity) {
        if (u?.url && u?.display_url) {
          txt = txt.split(u.url).join(u.display_url);
        }
      }
    }
    // Strip trailing bare t.co links (attached photos/videos/quoted links).
    txt = txt.replace(/\s*https?:\/\/t\.co\/[A-Za-z0-9]+\s*$/g, "").trim();
    return txt;
  };

  const extractCardFromTweet = (tw) => {
    const legacy = tw?.card?.legacy;
    if (!legacy || !Array.isArray(legacy.binding_values)) return null;
    const map = new Map();
    for (const b of legacy.binding_values) {
      if (b && typeof b.key === "string") map.set(b.key, b.value);
    }
    const str = (k) => {
      const v = map.get(k)?.string_value;
      return typeof v === "string" && v.trim() ? v.trim() : "";
    };
    const imgObj = (k) => {
      const iv = map.get(k)?.image_value;
      return iv?.url ? { url: iv.url, width: Number(iv.width) || 0, height: Number(iv.height) || 0 } : null;
    };
    const img =
      imgObj("thumbnail_image_large") ||
      imgObj("photo_image_full_size_large") ||
      imgObj("summary_photo_image_large") ||
      imgObj("thumbnail_image_original") ||
      imgObj("thumbnail_image");
    const title = str("title");
    const desc = str("description");
    if (!title && !desc && !img) return null;
    return { title, desc, img };
  };

  const parseIsoDate = (raw) => {
    if (!raw) return "";
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) ? "" : d.toISOString();
  };

  const hrefNow = String(location.href || "");
  if (/\/i\/flow\/login|\/account\/access/.test(hrefNow)) {
    return { status: "needs_login", error: "请先在 Chrome 中登录 X (x.com)，再重新巡检" };
  }

  let targetHandle = String(handleHint || "").replace(/^@+/, "").trim();
  if (!targetHandle) {
    const m = location.pathname.match(/^\/([A-Za-z0-9_]{1,30})(?:\/|$)/);
    if (m) targetHandle = m[1];
  }

  // Wait briefly for ct0 cookie if page just committed.
  let ct0 = getCookie("ct0");
  if (!ct0) {
    await sleepIn(1200);
    ct0 = getCookie("ct0");
  }

  let profile = { name: "", handle: targetHandle, avatarUrl: "", bio: "", followers: 0, platformUserId: targetHandle.toLowerCase() };
  let gqlDiag = "";
  let gqlHardAuth = false;
  let gqlRateLimited = false;
  const discoveredOps = {};

  // ── Tier 1: Same-Origin GraphQL API (opencli strategy) ─────────────────────
  if (ct0 && targetHandle) {
    const headers = {
      Authorization: `Bearer ${decodeURIComponent(BEARER)}`,
      "X-Csrf-Token": ct0,
      "X-Twitter-Auth-Type": "OAuth2Session",
      "X-Twitter-Active-User": "yes",
    };

    const ubsnCandidates = dedupeOps([remoteOps?.UserByScreenName, DEFAULT_UBSN]);
    const ubsnRes = await gqlCall(
      "UserByScreenName",
      ubsnCandidates,
      DEFAULT_UBSN,
      { screen_name: targetHandle, withSafetyModeUserFields: true },
      headers,
      discoveredOps,
    );

    if (ubsnRes.ok) {
      const userResult = ubsnRes.data?.data?.user?.result;
      if (userResult?.__typename === "UserUnavailable") {
        return { status: "error", error: `X 账号 @${targetHandle} 不存在或已被冻结`, profile };
      }
      const userId = String(userResult?.rest_id || "").trim();
      const core = userResult?.core || {};
      const legacy = userResult?.legacy || {};
      const screenName = String(core.screen_name || legacy.screen_name || targetHandle).trim();
      const displayName = String(core.name || legacy.name || "").trim();
      const rawAvatar = String(userResult?.avatar?.image_url || legacy.profile_image_url_https || "").trim();
      const avatarUrl = rawAvatar ? rawAvatar.replace(/_normal(\.[A-Za-z0-9]+)?(\?.*)?$/, "_400x400$1$2") : "";
      const bio = String(userResult?.profile_bio?.description || legacy.description || "").trim();
      const followers = Number(
        userResult?.relationship_counts?.followers ??
        legacy.followers_count ??
        legacy.normal_followers_count ??
        0,
      ) || 0;
      const isProtected = Boolean(userResult?.privacy?.protected || legacy.protected);

      profile = {
        name: displayName || `@${screenName}`,
        handle: screenName,
        avatarUrl,
        bio,
        followers,
        platformUserId: screenName.toLowerCase(),
      };

      if (userId) {
        const knownSet = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
        const isIncremental = knownSet.size > 0;
        const utCandidates = dedupeOps([remoteOps?.UserTweets, DEFAULT_UT]);
        const fetchCount = isIncremental ? Math.min(20, Math.max(12, maxItems + 6)) : Math.min(40, Math.max(20, maxItems + 14));
        const utRes = await gqlCall(
          "UserTweets",
          utCandidates,
          DEFAULT_UT,
          {
            userId,
            count: fetchCount,
            includePromotedContent: false,
            withQuickPromoteEligibilityTweetFields: true,
            withVoice: true,
          },
          headers,
          discoveredOps,
        );

        if (utRes.ok) {
          const tlRoot = utRes.data?.data?.user?.result || {};
          const instructionSets = [
            tlRoot.timeline_v2?.timeline?.instructions,
            tlRoot.timeline?.timeline?.instructions,
          ].filter(Array.isArray);

          const seen = new Set();
          const posts = [];
          const handleLow = screenName.toLowerCase();
          let skippedExisting = 0;
          let hitKnownStop = false;

          const visit = (node, inPinned = false) => {
            if (!node || typeof node !== "object" || posts.length >= maxItems || hitKnownStop) return;
            if (typeof node.entryId === "string" && node.entryId.startsWith("promoted-")) return;
            const nextPinned = inPinned || node.type === "TimelinePinEntry" || (typeof node.entryId === "string" && node.entryId.startsWith("pin-"));
            if (node.tweet_results?.result) {
              const rawRes = node.tweet_results.result;
              const tw = rawRes.__typename === "TweetWithVisibilityResults" && rawRes.tweet
                ? rawRes.tweet
                : (rawRes.tweet || rawRes);
              const tLegacy = tw?.legacy || {};
              const tid = String(tw?.rest_id || "").trim();
              if (tid && !seen.has(tid)) {
                seen.add(tid);
                if (knownSet.has(tid.toLowerCase())) {
                  skippedExisting++;
                  if (!nextPinned) {
                    hitKnownStop = true;
                  }
                  return;
                }
                const fullRaw = String(tLegacy.full_text || "");
                const isRT = Boolean(tLegacy.retweeted_status_result || fullRaw.startsWith("RT @"));
                const replyTo = String(tLegacy.in_reply_to_screen_name || "").toLowerCase();
                const isOtherReply = Boolean(replyTo && replyTo !== handleLow);

                if (!isRT && !isOtherReply) {
                  const authorObj = tw?.core?.user_results?.result;
                  const twHandle = String(authorObj?.core?.screen_name || authorObj?.legacy?.screen_name || screenName).trim();

                  // 1. X Article (long-form, including full Draft.js content_state blocks when present)
                  const artRes = tw?.article?.article_results?.result;
                  const artTitle = String(artRes?.title || "").trim();
                  const artPreview = String(artRes?.preview_text || "").trim();
                  let artBody = String(artRes?.plain_text || "").trim();
                  if (!artBody && Array.isArray(artRes?.content_state?.blocks)) {
                    artBody = artRes.content_state.blocks
                      .map((b) => String(b?.text || "").trim())
                      .filter(Boolean)
                      .join("\n\n");
                  }
                  const artMedia = artRes?.cover_media?.media_info;

                  // 2. Note Tweet (long tweet) or standard tweet text
                  const noteObj = tw?.note_tweet?.note_tweet_results?.result;
                  const noteText = String(noteObj?.text || "").trim();
                  const baseText = cleanTweetText(noteText || fullRaw, noteObj?.entity_set?.urls || tLegacy?.entities?.urls);

                  // 3. Link Card & Quoted Tweet fallback
                  const card = extractCardFromTweet(tw);
                  const quotedRaw = tw?.quoted_status_result?.result;
                  const quotedTw = quotedRaw?.__typename === "TweetWithVisibilityResults" && quotedRaw.tweet
                    ? quotedRaw.tweet
                    : (quotedRaw?.tweet || quotedRaw);
                  const quotedText = cleanTweetText(
                    String(quotedTw?.note_tweet?.note_tweet_results?.result?.text || quotedTw?.legacy?.full_text || "").trim(),
                    quotedTw?.legacy?.entities?.urls,
                  );

                  const bodyAfterTitle = artTitle
                    ? (artBody || artPreview || baseText)
                    : (baseText || (card ? [card.title, card.desc].filter(Boolean).join("\n") : ""));

                  let fullText = "";
                  if (artTitle) {
                    fullText = bodyAfterTitle && bodyAfterTitle !== artTitle
                      ? `${artTitle}\n\n${bodyAfterTitle}`
                      : artTitle;
                  } else {
                    fullText = bodyAfterTitle;
                  }
                  if (quotedText && !fullText.includes(quotedText.slice(0, 40))) {
                    const qUser = quotedTw?.core?.user_results?.result?.core?.screen_name || quotedTw?.core?.user_results?.result?.legacy?.screen_name || "";
                    fullText = `${fullText}\n\n> ${qUser ? `@${qUser}: ` : ""}${quotedText}`.trim();
                  }

                  const nonEmptyLines = fullText.split("\n").map((l) => l.trim()).filter(Boolean);
                  const firstLine = (artTitle || nonEmptyLines[0] || card?.title || `X 推文 ${tid.slice(-6)}`).trim();
                  // Avoid duplicating title inside summary!
                  let remainder = "";
                  if (artTitle) {
                    remainder = bodyAfterTitle && bodyAfterTitle !== artTitle ? bodyAfterTitle : "";
                  } else if (nonEmptyLines.length > 1) {
                    remainder = nonEmptyLines.slice(1).join("\n");
                  }
                  const summary = remainder.slice(0, 360);

                  // 4. Multi-Media & Cover extraction (collect ALL attached images up to 9)
                  const mediaUrls = [];
                  const seenImg = new Set();
                  let coverWidth = 0;
                  let coverHeight = 0;
                  let isVideo = false;
                  const pushImg = (u, w = 0, h = 0) => {
                    const clean = String(u || "").trim();
                    if (!clean || seenImg.has(clean) || mediaUrls.length >= 9) return;
                    seenImg.add(clean);
                    if (mediaUrls.length === 0 && w > 0 && h > 0) {
                      coverWidth = w;
                      coverHeight = h;
                    }
                    mediaUrls.push(clean);
                  };

                  if (artMedia?.original_img_url) {
                    pushImg(artMedia.original_img_url, Number(artMedia.original_img_width) || 0, Number(artMedia.original_img_height) || 0);
                  }
                  if (Array.isArray(artRes?.media_entities)) {
                    for (const me of artRes.media_entities) {
                      const mi = me?.media_info || me;
                      if (mi?.original_img_url) {
                        pushImg(mi.original_img_url, Number(mi.original_img_width) || 0, Number(mi.original_img_height) || 0);
                      }
                    }
                  }
                  const mediaList = tLegacy?.extended_entities?.media || tLegacy?.entities?.media || [];
                  if (Array.isArray(mediaList) && mediaList.length > 0) {
                    for (const mItem of mediaList) {
                      if (mItem?.type === "video" || mItem?.type === "animated_gif") isVideo = true;
                      pushImg(mItem?.media_url_https, Number(mItem?.original_info?.width) || 0, Number(mItem?.original_info?.height) || 0);
                    }
                  }
                  if (mediaUrls.length === 0 && card?.img?.url) {
                    pushImg(card.img.url, Number(card.img.width) || 0, Number(card.img.height) || 0);
                  }
                  if (mediaUrls.length === 0 && quotedTw?.legacy) {
                    const qMedia = quotedTw.legacy?.extended_entities?.media || quotedTw.legacy?.entities?.media || [];
                    if (Array.isArray(qMedia)) {
                      for (const qm of qMedia) {
                        pushImg(qm?.media_url_https, Number(qm?.original_info?.width) || 0, Number(qm?.original_info?.height) || 0);
                      }
                    }
                  }
                  const coverUrl = mediaUrls[0] || "";
                  const imageCount = mediaUrls.length;

                  posts.push({
                    itemId: tid,
                    title: firstLine.slice(0, 180),
                    summary,
                    fullText: fullText.slice(0, 16000),
                    sourceUrl: `https://x.com/${twHandle}/status/${tid}`,
                    coverUrl,
                    mediaUrls,
                    coverWidth,
                    coverHeight,
                    contentType: isVideo ? "video" : "article",
                    publishedAt: parseIsoDate(tLegacy.created_at),
                    metrics: {
                      views: Number(tw?.views?.count) || 0,
                      likes: Number(tLegacy.favorite_count) || 0,
                      collects: Number(tLegacy.bookmark_count) || 0,
                      comments: Number(tLegacy.reply_count) || 0,
                      shares: Number(tLegacy.retweet_count) || 0,
                      imageCount,
                      metricSource: "clipper",
                    },
                  });
                }
              }
            }
            if (Array.isArray(node)) {
              for (const item of node) {
                visit(item, nextPinned);
                if (hitKnownStop || posts.length >= maxItems) break;
              }
              return;
            }
            for (const child of Object.values(node)) {
              if (child && typeof child === "object") {
                visit(child, nextPinned);
                if (hitKnownStop || posts.length >= maxItems) break;
              }
            }
          };

          visit(instructionSets.flat(), false);

          if (posts.length > 0) {
            const ret = { status: "ok", skippedExisting, profile, posts };
            if (Object.keys(discoveredOps).length > 0) ret._discoveredOps = discoveredOps;
            return ret;
          }
          if (skippedExisting > 0) {
            const ret = { status: "ok", unchanged: true, skippedExisting, profile, posts: [] };
            if (Object.keys(discoveredOps).length > 0) ret._discoveredOps = discoveredOps;
            return ret;
          }
          if (isProtected) {
            return { status: "error", error: `X 账号 @${screenName} 已设为私密保护，无法读取公开推文`, profile };
          }
          gqlDiag = "UserTweets 返回 0 条原创推文";
        } else {
          if (utRes.status === 401 || utRes.status === 403) gqlHardAuth = true;
          if (utRes.status === 429) gqlRateLimited = true;
          gqlDiag = `UserTweets HTTP ${utRes.status}`;
        }
      } else {
        gqlDiag = `UserByScreenName 未返回有效用户 @${targetHandle}`;
      }
    } else {
      if (ubsnRes.status === 401 || ubsnRes.status === 403) gqlHardAuth = true;
      if (ubsnRes.status === 429) gqlRateLimited = true;
      gqlDiag = `UserByScreenName HTTP ${ubsnRes.status}`;
    }
  } else if (!ct0) {
    gqlDiag = "未检测到 X 登录 Cookie (ct0)";
  }

  if (gqlRateLimited) {
    return { status: "error", error: "X 接口触发临时限流 (HTTP 429)，请 15 分钟后再重试", profile };
  }

  // ── Tier 2: Resilient DOM Polling + Incremental Scroll Fallback ────────────
  let domReady = false;
  for (let waitStep = 0; waitStep < 20; waitStep++) {
    const hrefCur = String(location.href || "");
    if (/\/i\/flow\/login|\/account\/access/.test(hrefCur)) {
      return { status: "needs_login", error: "请先在 Chrome 中登录 X (x.com)，再重新巡检", profile };
    }
    if (document.querySelector('article[data-testid="tweet"]')) {
      domReady = true;
      break;
    }
    const bt = (document.body?.innerText || "").slice(0, 2500);
    if (/This account doesn.?t exist|Account suspended|此账号不存在|账号已冻结/i.test(bt)) {
      return { status: "error", error: `X 账号 @${targetHandle || "未知"} 不存在或已被冻结`, profile };
    }
    if (/These posts are protected|这些帖子受保护/i.test(bt)) {
      return { status: "error", error: `X 账号 @${targetHandle || "未知"} 已设为私密保护`, profile };
    }
    await sleepIn(700);
  }

  // Backfill profile metadata from DOM if Tier 1 didn't already populate it.
  const primaryCol = document.querySelector('[data-testid="primaryColumn"]') || document;
  if (!profile.name || profile.name.startsWith("@")) {
    const userNameBlock = primaryCol.querySelector('[data-testid="UserName"]');
    if (userNameBlock) {
      const lines = (userNameBlock.innerText || "").split("\n").map((s) => s.trim()).filter(Boolean);
      if (lines[0] && !lines[0].startsWith("@")) profile.name = lines[0];
      const atLine = lines.find((l) => l.startsWith("@"));
      if (atLine) {
        profile.handle = atLine.slice(1);
        profile.platformUserId = profile.handle.toLowerCase();
      }
    }
  }
  if (!profile.avatarUrl) {
    const avaImg = Array.from(primaryCol.querySelectorAll('a[href$="/photo"] img, [data-testid^="UserAvatar-Container"] img'))
      .find((im) => im.src && /profile_images/i.test(im.src) && !im.closest('[data-testid="SideNav_AccountSwitcher_Button"]') && (im.getBoundingClientRect().width || 0) >= 60);
    if (avaImg?.src) {
      profile.avatarUrl = avaImg.src.replace(/_normal(\.[a-z]+)$/i, "_400x400$1");
    }
  }
  if (!profile.bio) {
    profile.bio = (primaryCol.querySelector('[data-testid="UserDescription"]')?.innerText || "").trim();
  }
  if (!profile.followers) {
    const folLink = primaryCol.querySelector('a[href$="/verified_followers"], a[href$="/followers"]');
    if (folLink?.innerText) profile.followers = parseCount(folLink.innerText);
  }

  const seenDom = new Set();
  const domPosts = [];
  const harvestVisible = () => {
    const articles = Array.from((document.querySelector('[data-testid="primaryColumn"]') || document).querySelectorAll('article[data-testid="tweet"]'));
    for (const art of articles) {
      if (domPosts.length >= maxItems) break;
      const socialCtx = (art.querySelector('[data-testid="socialContext"]')?.innerText || "").trim();
      if (/reposted|retweeted|转推|转帖/i.test(socialCtx)) continue;

      const timeEl = art.querySelector("time");
      const statusLink = timeEl?.closest('a[href*="/status/"]') || art.querySelector('a[href*="/status/"]');
      const href = statusLink?.href || "";
      const m = href.match(/\/([A-Za-z0-9_]+)\/status\/(\d{10,25})/);
      if (!m) continue;
      const itemId = m[2];
      if (seenDom.has(itemId)) continue;
      seenDom.add(itemId);

      const articleTitle = (art.querySelector('[data-testid="twitter-article-title"]')?.innerText || "").trim();
      const tweetText = (art.querySelector('[data-testid="tweetText"]')?.innerText || "").trim();
      const cardText = (art.querySelector('[data-testid="card.wrapper"]')?.innerText || "").trim();
      const fullText = articleTitle
        ? (tweetText ? `${articleTitle}\n\n${tweetText}` : articleTitle)
        : (tweetText || cardText);
      const nonEmptyLines = fullText.split("\n").map((l) => l.trim()).filter(Boolean);
      const titleLine = (articleTitle || nonEmptyLines[0] || cardText.split("\n")[0] || `X 推文 ${itemId.slice(-6)}`).trim();
      const remainder = articleTitle
        ? (tweetText && tweetText !== articleTitle ? tweetText : "")
        : (nonEmptyLines.length > 1 ? nonEmptyLines.slice(1).join("\n") : "");
      const summary = remainder.slice(0, 360);

      const mediaUrls = [];
      const seenImg = new Set();
      let coverWidth = 0;
      let coverHeight = 0;
      const photoImgs = Array.from(art.querySelectorAll('[data-testid="tweetPhoto"] img, [data-testid="card.layoutLarge.media"] img, [data-testid="card.layoutSmall.media"] img'));
      for (const im of photoImgs) {
        const src = String(im?.currentSrc || im?.src || "").trim();
        if (!src || /emoji|profile_images/i.test(src) || seenImg.has(src)) continue;
        seenImg.add(src);
        if (mediaUrls.length === 0) {
          coverWidth = im.naturalWidth || 0;
          coverHeight = im.naturalHeight || 0;
        }
        mediaUrls.push(src);
        if (mediaUrls.length >= 9) break;
      }
      if (mediaUrls.length === 0) {
        const vid = art.querySelector('[data-testid="videoPlayer"] video[poster]');
        if (vid?.poster) {
          mediaUrls.push(vid.poster);
          coverWidth = 16;
          coverHeight = 9;
        }
      }
      const coverUrl = mediaUrls[0] || "";

      const metricOf = (sel) => {
        const node = art.querySelector(sel);
        if (!node) return 0;
        const aria = node.getAttribute("aria-label") || "";
        if (aria) {
          const v = parseCount(aria);
          if (v > 0) return v;
        }
        return parseCount(node.innerText || "");
      };

      domPosts.push({
        itemId,
        title: titleLine.slice(0, 180),
        summary,
        fullText: fullText.slice(0, 16000),
        sourceUrl: `https://x.com/${m[1]}/status/${itemId}`,
        coverUrl,
        mediaUrls,
        coverWidth,
        coverHeight,
        contentType: art.querySelector('[data-testid="videoPlayer"]') ? "video" : "article",
        publishedAt: timeEl?.getAttribute("datetime") || "",
        metrics: {
          views: metricOf('a[href*="/analytics"]'),
          likes: metricOf('[data-testid="like"]'),
          collects: metricOf('[data-testid="bookmark"]'),
          comments: metricOf('[data-testid="reply"]'),
          shares: metricOf('[data-testid="retweet"]'),
          imageCount: mediaUrls.length,
          metricSource: "clipper",
        },
      });
    }
  };

  const knownDomSet = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
  let domSkippedExisting = 0;
  let domHitKnown = false;
  if (domReady) {
    const harvestVisibleIncremental = () => {
      const beforeLen = domPosts.length;
      harvestVisible();
      if (knownDomSet.size > 0 && domPosts.length > beforeLen) {
        const filtered = [];
        for (let i = 0; i < domPosts.length; i++) {
          const p = domPosts[i];
          if (knownDomSet.has(String(p.itemId || "").toLowerCase())) {
            domSkippedExisting++;
            domHitKnown = true;
            continue;
          }
          filtered.push(p);
        }
        domPosts.length = 0;
        domPosts.push(...filtered);
      }
    };
    harvestVisibleIncremental();
    for (let step = 0; step < 2 && domPosts.length < maxItems && !domHitKnown; step++) {
      try { window.scrollBy({ top: 960, behavior: "smooth" }); } catch {}
      await sleepIn(1400);
      harvestVisibleIncremental();
    }
  }

  if (domPosts.length > 0) {
    return {
      status: "ok",
      skippedExisting: domSkippedExisting,
      profile: {
        ...profile,
        name: profile.name || (profile.handle ? `@${profile.handle}` : ""),
      },
      posts: domPosts,
    };
  }
  if (domSkippedExisting > 0) {
    return {
      status: "ok",
      unchanged: true,
      skippedExisting: domSkippedExisting,
      profile: {
        ...profile,
        name: profile.name || (profile.handle ? `@${profile.handle}` : ""),
      },
      posts: [],
    };
  }

  const bodyText = (document.body?.innerText || "").slice(0, 3000);
  if (!ct0 || gqlHardAuth || /Sign in to X|登录 X|Log in to X/.test(bodyText)) {
    return {
      status: "needs_login",
      error: `Chrome 中未检测到有效的 X 登录态（${gqlDiag || "需要登录"}），请先在 Chrome 打开 x.com 登录后重试`,
      profile,
    };
  }
  return {
    status: "error",
    error: `未读取到 @${profile.handle || targetHandle} 的公开推文（${gqlDiag || "页面超时未渲染"}，请确认代理连通且账号有原创推文）`,
    profile,
  };
}

// Resolve a single Douyin video/note page or Xiaohongshu note page into the author's profile URL.
function extractAuthorProfileUrlInPage(platform) {
  if (platform === "douyin") {
    const a = document.querySelector('a[href*="/user/MS4wLjAB"]')
      || Array.from(document.querySelectorAll('a[href*="/user/"]')).find((el) => /\/user\/[A-Za-z0-9_-]{12,}/.test(el.href || ""));
    if (a?.href) {
      const m = a.href.match(/\/user\/([A-Za-z0-9_-]{10,128})/);
      if (m) {
        const hintName = (a.textContent || "").replace(/^@/, "").trim();
        return { profileUrl: `https://www.douyin.com/user/${m[1]}`, platformUserId: m[1], name: hintName };
      }
    }
    const html = document.documentElement?.innerHTML || "";
    const m = html.match(/\/user\/(MS4wLjAB[A-Za-z0-9_-]{10,120})/);
    if (m) return { profileUrl: `https://www.douyin.com/user/${m[1]}`, platformUserId: m[1] };
    return null;
  }
  if (platform === "xiaohongshu") {
    const a = document.querySelector('a[href*="/user/profile/"]');
    if (a?.href) {
      const m = a.href.match(/\/user\/profile\/([A-Za-z0-9]{16,40})/);
      if (m) return { profileUrl: `https://www.xiaohongshu.com/user/profile/${m[1]}`, platformUserId: m[1] };
    }
    try {
      const st = window.__INITIAL_STATE__;
      const noteMap = st?.note?.noteDetailMap?._rawValue || st?.note?.noteDetailMap || {};
      for (const v of Object.values(noteMap)) {
        const uid = v?.note?.user?.userId;
        if (uid) return { profileUrl: `https://www.xiaohongshu.com/user/profile/${uid}`, platformUserId: String(uid) };
      }
    } catch {}
    return null;
  }
  return null;
}

// Executed in page MAIN world on a logged-in mp.weixin.qq.com tab to fetch an Official Account's
// latest published articles using the official editor searchbiz + appmsg endpoints (zero third-party APIs).
async function fetchWechatMpAccountInPage(token, queryName, knownFakeId, maxItems, knownItemIds = [], knownUrls = []) {
  const sleepIn = (ms) => new Promise((r) => setTimeout(r, ms));
  const cleanStr = (v) => String(v || "").trim();
  const normUrl = (u) => {
    const s = cleanStr(u);
    if (!s) return "";
    if (s.startsWith("//")) return "https:" + s;
    return s.replace(/^http:\/\//i, "https://");
  };

  let fakeid = cleanStr(knownFakeId);
  let name = cleanStr(queryName);
  let handle = "";
  let avatarUrl = "";
  let bio = "";

  const ajaxHeaders = {
    "X-Requested-With": "XMLHttpRequest",
    Accept: "application/json, text/javascript, */*; q=0.01",
  };

  const buildProfile = () => (fakeid ? {
    name,
    handle,
    avatarUrl,
    bio,
    platformUserId: fakeid,
    profileUrl: `https://mp.weixin.qq.com/mp/profile_ext?action=home&__biz=${encodeURIComponent(fakeid)}`,
  } : (name ? { name, handle, avatarUrl, bio } : null));

  const checkRet = (ret, errmsg, stage) => {
    const code = Number(ret || 0);
    if (code === 0) return null;
    if (code === 200003) {
      return {
        status: "needs_login",
        profile: buildProfile(),
        error: "微信公众号后台登录态已过期（200003），请在 Chrome 重新扫码登录 mp.weixin.qq.com",
      };
    }
    if (code === 200013) {
      const tip = stage === "searchbiz"
        ? "建议直接粘贴该公众号任意一篇带合集的文章链接或合集链接（免登录直连，不走后台接口）"
        : "微信官方已收紧公众平台跨号拉取文章列表（与登录态无关，非扫码问题）。免登录替代：直接粘贴该公众号任意一篇带合集的文章链接（客户端自动提取合集直连）、合集链接，或 RSS 订阅源";
      return {
        status: "error",
        profile: buildProfile(),
        error: `公众号后台 ${stage} 被微信风控拦截（200013：${cleanStr(errmsg) || "freq control"}）：${tip}`,
      };
    }
    return {
      status: "error",
      profile: buildProfile(),
      error: `公众号后台 ${stage} 返回错误(${code})：${cleanStr(errmsg) || "请稍后重试"}`,
    };
  };

  // Resolve fakeid (and profile metadata) via searchbiz when missing or only a name was supplied.
  if (!fakeid || fakeid.startsWith("name:")) {
    const q = fakeid.startsWith("name:") ? cleanStr(fakeid.slice(5)) : name;
    if (!q) {
      return { status: "error", error: "缺少公众号名称或 __biz，无法在公众号后台检索" };
    }
    const sUrl = `/cgi-bin/searchbiz?action=search_biz&begin=0&count=5&query=${encodeURIComponent(q)}&token=${encodeURIComponent(token)}&lang=zh_CN&f=json&ajax=1`;
    const sResp = await fetch(sUrl, { credentials: "include", headers: ajaxHeaders }).then((r) => r.json()).catch(() => null);
    if (!sResp || typeof sResp !== "object") {
      return { status: "needs_login", error: "无法访问公众号后台检索接口，请确认 Chrome 已登录 mp.weixin.qq.com" };
    }
    const errObj = checkRet(sResp?.base_resp?.ret, sResp?.base_resp?.err_msg, "searchbiz");
    if (errObj) return errObj;

    const list = Array.isArray(sResp.list) ? sResp.list : [];
    if (!list.length) {
      return { status: "error", error: `未在公众号后台搜到名为「${q}」的公众号，请核对名称（如「罗辑思维」）或改贴该号任意文章链接` };
    }
    const qLow = q.toLowerCase();
    const matched = list.find((it) => cleanStr(it.nickname).toLowerCase() === qLow) || list[0];
    fakeid = cleanStr(matched.fakeid);
    name = cleanStr(matched.nickname) || q;
    handle = cleanStr(matched.alias);
    avatarUrl = normUrl(matched.round_head_img);
    bio = cleanStr(matched.signature);
    if (!fakeid) {
      return { status: "error", error: `未获取到公众号「${q}」的有效 fakeid` };
    }
    // Human-like spacing between searchbiz and article list fetch to avoid 200013 freq control.
    await sleepIn(3500 + Math.floor(Math.random() * 2000));
  }

  // Prefer modern WeChat MP editor endpoint (appmsgpublish, count=5 pushes = 5~15 articles).
  const pubUrl = `/cgi-bin/appmsgpublish?sub=list&search_field=null&begin=0&count=5&query=&fakeid=${encodeURIComponent(fakeid)}&type=101_1&free_publish_type=1&sub_action=list_ex&token=${encodeURIComponent(token)}&lang=zh_CN&f=json&ajax=1`;
  const pubResp = await fetch(pubUrl, { credentials: "include", headers: ajaxHeaders }).then((r) => r.json()).catch(() => null);
  if (!pubResp || typeof pubResp !== "object") {
    return { status: "needs_login", profile: buildProfile(), error: "无法读取公众号文章列表，请确认 Chrome 已登录 mp.weixin.qq.com" };
  }
  const pubErr = checkRet(pubResp?.base_resp?.ret, pubResp?.base_resp?.err_msg, "appmsgpublish");
  if (pubErr) return pubErr;

  let rawList = [];
  try {
    const pageObj = typeof pubResp.publish_page === "string"
      ? JSON.parse(pubResp.publish_page)
      : pubResp.publish_page;
    const pubList = Array.isArray(pageObj?.publish_list) ? pageObj.publish_list : [];
    for (const entry of pubList) {
      let info = entry?.publish_info;
      if (typeof info === "string") {
        try { info = JSON.parse(info); } catch { info = null; }
      }
      const ex = Array.isArray(info?.appmsgex) ? info.appmsgex : [];
      for (const art of ex) rawList.push(art);
    }
  } catch {}

  // Graceful fallback to legacy appmsg?action=list_ex (strictly count=5) only if appmsgpublish had empty schema.
  if (rawList.length === 0) {
    await sleepIn(2800 + Math.floor(Math.random() * 1400));
    const aUrl = `/cgi-bin/appmsg?action=list_ex&begin=0&count=5&fakeid=${encodeURIComponent(fakeid)}&type=9&query=&token=${encodeURIComponent(token)}&lang=zh_CN&f=json&ajax=1`;
    const aResp = await fetch(aUrl, { credentials: "include", headers: ajaxHeaders }).then((r) => r.json()).catch(() => null);
    if (aResp && typeof aResp === "object") {
      const aErr = checkRet(aResp?.base_resp?.ret, aResp?.base_resp?.err_msg, "appmsg");
      if (aErr) return aErr;
      if (Array.isArray(aResp.app_msg_list)) {
        rawList = aResp.app_msg_list;
      }
    }
  }

  const knownIdSet = new Set((Array.isArray(knownItemIds) ? knownItemIds : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
  const knownUrlSet = new Set((Array.isArray(knownUrls) ? knownUrls : []).map((x) => String(x || "").trim().toLowerCase()).filter(Boolean));
  const posts = [];
  const seen = new Set();
  let skippedExisting = 0;
  for (const it of rawList) {
    const link = normUrl(it.link);
    const title = cleanStr(it.title);
    const itemId = cleanStr(it.aid || it.appmsgid || "");
    const key = itemId || link || title;
    if (!key || seen.has(key)) continue;
    seen.add(key);
    if ((itemId && knownIdSet.has(itemId.toLowerCase())) || (link && knownUrlSet.has(link.toLowerCase()))) {
      skippedExisting++;
      break;
    }
    const ts = Number(it.update_time || it.create_time || 0);
    const pubAt = ts > 0 ? new Date(ts * 1000).toISOString() : "";
    posts.push({
      itemId,
      title: title.slice(0, 180),
      summary: cleanStr(it.digest).slice(0, 320),
      sourceUrl: link,
      coverUrl: normUrl(it.cover),
      coverWidth: 900,
      coverHeight: 383,
      contentType: Number(it.item_show_type) === 8 ? "gallery" : "article",
      publishedAt: pubAt,
      metrics: { metricSource: "clipper" },
    });
    if (posts.length >= Math.max(10, Number(maxItems) || 16)) break;
  }

  return {
    status: "ok",
    unchanged: posts.length === 0 && skippedExisting > 0,
    skippedExisting,
    profile: buildProfile(),
    posts,
  };
}

function extractWechatArticleIdentityInPage() {
  const biz = String(window.biz || "").trim();
  const nick = String(
    document.querySelector("#js_name")?.textContent ||
    window.nickname ||
    ""
  ).trim();
  return { biz, nickname: nick };
}

async function runWechatMpRadarTask(task) {
  let cleanupArticleTab = null;
  let cleanupMpTab = null;
  let tempArticleTabId = null;
  let tempMpTabId = null;
  try {
    let knownFakeId = String(task.platformUserId || "").trim();
    let queryName = String(task.name || "").trim();
    if (knownFakeId.startsWith("name:")) {
      queryName = knownFakeId.slice(5).trim() || queryName;
    }

    // If the user pasted a single mp.weixin.qq.com/s/... article URL and Go couldn't extract __biz,
    // read window.biz / #js_name inside a brief background tab first.
    if (!knownFakeId && /mp\.weixin\.qq\.com\/(?:s|mp\/appmsg\/show)/i.test(String(task.profileUrl || ""))) {
      const aHandle = await openBackgroundTab(task.profileUrl);
      cleanupArticleTab = aHandle.cleanup;
      tempArticleTabId = aHandle.tab.id;
      await waitForTabComplete(tempArticleTabId, 18000);
      await sleep(1600);
      const idRes = await chrome.scripting.executeScript({
        target: { tabId: tempArticleTabId },
        world: "MAIN",
        func: extractWechatArticleIdentityInPage,
      }).catch(() => null);
      const got = idRes?.[0]?.result || {};
      if (got.biz) knownFakeId = got.biz;
      if (got.nickname) queryName = got.nickname;
      await cleanupArticleTab();
      cleanupArticleTab = null;
      tempArticleTabId = null;
      if (!knownFakeId && !queryName) {
        return {
          status: "error",
          error: "未能从该公众号文章页识别出公众号名称或 __biz，请改用「公众号:名称」添加",
        };
      }
    }

    // Reuse an already-logged-in mp.weixin.qq.com tab if present; otherwise probe mp.weixin.qq.com in background.
    let targetTabId = null;
    let mpToken = "";
    const openTabs = await chrome.tabs.query({ url: "https://mp.weixin.qq.com/*" }).catch(() => []);
    for (const tb of openTabs) {
      try {
        const u = new URL(tb.url || "");
        const tk = u.searchParams.get("token");
        if (tk && u.pathname.startsWith("/cgi-bin/")) {
          targetTabId = tb.id;
          mpToken = tk;
          break;
        }
      } catch {}
    }

    if (!targetTabId || !mpToken) {
      const mpHandle = await openBackgroundTab("https://mp.weixin.qq.com/");
      cleanupMpTab = mpHandle.cleanup;
      tempMpTabId = mpHandle.tab.id;
      await waitForTabComplete(tempMpTabId, 18000);
      await sleep(2200);
      const refreshed = await chrome.tabs.get(tempMpTabId).catch(() => null);
      try {
        const u = new URL(refreshed?.url || "");
        const tk = u.searchParams.get("token");
        if (tk && u.pathname.startsWith("/cgi-bin/")) {
          targetTabId = tempMpTabId;
          mpToken = tk;
        }
      } catch {}
    }

    if (!targetTabId || !mpToken) {
      return {
        status: "needs_login",
        error: "请先在 Chrome 登录一次个人微信公众号后台（mp.weixin.qq.com，免费订阅号即可），再刷新对标雷达",
      };
    }

    const maxItems = Number(task.maxItems) > 0 ? Number(task.maxItems) : 10;
    const knownItemIds = Array.isArray(task.knownItemIds) ? task.knownItemIds : [];
    const knownUrls = Array.isArray(task.knownUrls) ? task.knownUrls : [];
    const execRes = await chrome.scripting.executeScript({
      target: { tabId: targetTabId },
      world: "MAIN",
      func: fetchWechatMpAccountInPage,
      args: [mpToken, queryName, knownFakeId, maxItems, knownItemIds, knownUrls],
    });
    const out = execRes?.[0]?.result;
    if (!out || typeof out !== "object") {
      return { status: "error", error: "微信公众号后台数据读取返回空结果" };
    }
    return out;
  } catch (err) {
    return { status: "error", error: err?.message || String(err) };
  } finally {
    if (cleanupArticleTab) {
      await cleanupArticleTab();
    } else if (tempArticleTabId !== null) {
      await chrome.tabs.remove(tempArticleTabId).catch(() => {});
    }
    if (cleanupMpTab) {
      await cleanupMpTab();
    } else if (tempMpTabId !== null) {
      await chrome.tabs.remove(tempMpTabId).catch(() => {});
    }
  }
}

async function runSingleRadarTask(cfg, task, loadConfig) {
  if (task.platform === "wechat_article") {
    return runWechatMpRadarTask(task);
  }
  const isXhs = task.platform === "xiaohongshu";
  const isX = task.platform === "x_article";
  let tabId = null;
  let cleanupBgTab = null;
  let ownsTab = false;
  try {
    let targetUrl = task.profileUrl;
    const isSinglePostUrl =
      (task.platform === "douyin" && /\/(?:video|note)\/\d+/.test(targetUrl)) ||
      (isXhs && /\/(?:explore|discovery\/item)\//.test(targetUrl));

    const maxItems = Number(task.maxItems) > 0 ? Number(task.maxItems) : 16;
    const knownItemIds = Array.isArray(task.knownItemIds) ? task.knownItemIds : [];
    const hasWatermark = knownItemIds.length > 0;
    const extractor = isXhs
      ? extractXiaohongshuProfileInPage
      : (isX ? extractXProfileInPage : extractDouyinProfileInPage);

    // For XHS, first do a strictly read-only inspection of already-open, non-discarded tabs
    // (never reload, never focus, never close the user's tab).
    if (isXhs) {
      const existing = await inspectExistingXhsTabsReadOnly(targetUrl, loadConfig);
      if (existing.riskTabDetected) {
        return {
          status: "risk_control",
          error: "检测到已打开的小红书页面处于安全验证状态，已自动熔断暂停小红书巡检",
        };
      }
      if (!isSinglePostUrl && existing.matchedTabId !== null) {
        const roRes = await chrome.scripting.executeScript({
          target: { tabId: existing.matchedTabId },
          world: "MAIN",
          func: extractor,
          args: [maxItems, knownItemIds],
        }).catch(() => null);
        const roOut = roRes?.[0]?.result;
        if (roOut && (roOut.status === "ok" || roOut.status === "risk_control")) {
          return roOut;
        }
      }
    }

    const handle = await openBackgroundTab(targetUrl);
    cleanupBgTab = handle.cleanup;
    tabId = handle.tab.id;
    ownsTab = true;
    if (isXhs) registerInternalXhsTab(tabId);
    const remoteXOpsPromise = isX ? fetchTwitterOpenApiOps() : Promise.resolve(null);
    const loaded = await waitForTabComplete(tabId, isX ? 16000 : 20000);
    if (!loaded) {
      return { status: "transient", error: "后台巡检标签页加载超时或提前关闭，稍后自动重试" };
    }
    if (isX) {
      await sleep(1200 + Math.floor(Math.random() * 500));
    } else if (!isXhs) {
      await sleep(3000 + Math.floor(Math.random() * 1400));
    }

    let resolvedProfile = null;
    if (isSinglePostUrl) {
      if (isXhs) {
        const startSingle = Date.now();
        let lastProbe = null;
        while (Date.now() - startSingle < XHS_SINGLE_POST_TIMEOUT_MS) {
          const pRes = await chrome.scripting.executeScript({
            target: { tabId },
            world: "MAIN",
            func: probeXhsPageStateInPage,
          }).catch(() => null);
          const probe = pRes?.[0]?.result || null;
          if (probe) {
            lastProbe = probe;
            if (probe.isCaptchaUrl || probe.hasVisibleCaptcha || (probe.hasRiskKeyword && !probe.hasNoteDetail)) {
              return {
                status: "risk_control",
                error: "小红书笔记页触发安全验证或频率限制，已自动熔断暂停小红书巡检",
              };
            }
            if (probe.is404) {
              return {
                status: "transient",
                error: "小红书笔记页返回 404 或暂时无法访问，未判定为未登录",
              };
            }
          }
          const r1 = await chrome.scripting.executeScript({
            target: { tabId },
            world: "MAIN",
            func: extractAuthorProfileUrlInPage,
            args: [task.platform],
          }).catch(() => null);
          resolvedProfile = r1?.[0]?.result || null;
          if (resolvedProfile?.profileUrl) break;
          await sleep(XHS_HYDRATION_POLL_MS + Math.floor(Math.random() * 180));
        }
        if (!resolvedProfile?.profileUrl) {
          if (lastProbe?.confirmedLoggedOut) {
            return {
              status: "needs_login",
              error: "确认当前小红书处于未登录或游客态，请先在 Chrome 登录小红书网页版后再添加",
            };
          }
          return {
            status: "transient",
            error: "暂未从该小红书笔记页解析出博主主页 URL，稍后自动重试（或直接粘贴博主主页链接）",
          };
        }
      } else {
        const r1 = await chrome.scripting.executeScript({
          target: { tabId },
          world: "MAIN",
          func: extractAuthorProfileUrlInPage,
          args: [task.platform],
        });
        resolvedProfile = r1?.[0]?.result || null;
        if (!resolvedProfile?.profileUrl) {
          return {
            status: "transient",
            error: "未能从该作品页识别出博主主页，稍后重试或直接粘贴博主主页链接",
          };
        }
      }
      // Navigate the same background tab to the author's real profile page.
      await chrome.tabs.update(tabId, { url: resolvedProfile.profileUrl });
      const loadedProfile = await waitForTabComplete(tabId, 20000);
      if (!loadedProfile) {
        return { status: "transient", error: "跳转到博主主页加载超时或标签页提前关闭，稍后自动重试" };
      }
      if (!isXhs) {
        await sleep(3200 + Math.floor(Math.random() * 1400));
      }
    }

    if (isXhs) {
      const ready = await waitForXhsProfileReady(tabId, XHS_HYDRATION_TIMEOUT_MS);
      if (ready.reason === "risk_control") {
        return {
          status: "risk_control",
          error: "小红书触发安全验证或频率限制，已自动熔断暂停小红书巡检（请在 Chrome 正常浏览过一次验证后再恢复）",
        };
      }
      if (ready.reason === "404") {
        return {
          status: "transient",
          error: "小红书主页返回 404 或暂时无法访问，未判定为未登录",
        };
      }
      if (ready.probe?.authenticated && !ready.probe?.guest && !ready.probe?.hasVisibleCaptcha && !ready.probe?.isCaptchaUrl) {
        void maybeSendXhsAuthHeartbeat(loadConfig, {
          authenticated: true,
          guest: false,
          captcha: false,
          source: "passive_tab",
        });
      }
    }

    // Incremental fast-path (#518): on Douyin & Xiaohongshu with a known watermark,
    // check top screen FIRST before scrolling — if we already hit known content, skip all scrolling!
    let preOut = null;
    if (hasWatermark && !isX) {
      const preRes = await chrome.scripting.executeScript({
        target: { tabId },
        world: "MAIN",
        func: extractor,
        args: [maxItems, knownItemIds],
      }).catch(() => null);
      const cand = preRes?.[0]?.result;
      if (cand && cand.status === "ok" && (cand.unchanged || cand.hitKnown || (cand.posts || []).length >= maxItems)) {
        preOut = cand;
      }
    }

    let out = preOut;
    if (!out) {
      // Polite human-like dwell & smooth scrolling (extra gentle for Xiaohongshu; X runs GraphQL first).
      if (isXhs) {
        await sleep(1600 + Math.floor(Math.random() * 1800));
        await chrome.scripting.executeScript({
          target: { tabId },
          func: () => { try { window.scrollBy({ top: 320, behavior: "smooth" }); } catch {} },
        }).catch(() => {});
        await sleep(1100 + Math.floor(Math.random() * 700));
        await chrome.scripting.executeScript({
          target: { tabId },
          func: () => { try { window.scrollBy({ top: 360, behavior: "smooth" }); } catch {} },
        }).catch(() => {});
        await sleep(1300 + Math.floor(Math.random() * 800));
      } else if (!isX) {
        await chrome.scripting.executeScript({
          target: { tabId },
          func: () => { try { window.scrollBy(0, 680); } catch {} },
        }).catch(() => {});
        await sleep(1600);
      }

      let execArgs = [maxItems, knownItemIds];
      if (isX) {
        const remoteOps = await remoteXOpsPromise;
        const mHandle = String(targetUrl || "").match(/(?:x\.com|twitter\.com)\/([A-Za-z0-9_]{1,30})/i);
        const handleHint = task.platformUserId || (mHandle ? mHandle[1] : "");
        execArgs = [maxItems, handleHint, remoteOps, knownItemIds];
      }
      const results = await chrome.scripting.executeScript({
        target: { tabId },
        world: "MAIN",
        func: extractor,
        args: execArgs,
      });
      out = results?.[0]?.result;
    }
    if (!out || typeof out !== "object") {
      return { status: "transient", error: "页面数据提取返回空结果，稍后自动重试" };
    }
    if (isX && out._discoveredOps) {
      await saveTwitterOpsCache(out._discoveredOps);
      delete out._discoveredOps;
    }
    if (resolvedProfile) {
      out.profile = {
        ...(out.profile || {}),
        name: out.profile?.name || resolvedProfile.name || "",
        profileUrl: resolvedProfile.profileUrl,
        platformUserId: resolvedProfile.platformUserId || out.profile?.platformUserId || "",
      };
    }
    return out;
  } catch (err) {
    return { status: "error", error: err?.message || String(err) };
  } finally {
    if (ownsTab) {
      if (cleanupBgTab) {
        await cleanupBgTab();
      } else if (tabId !== null) {
        await chrome.tabs.remove(tabId).catch(() => {});
      }
    }
    if (isXhs && tabId !== null) unregisterInternalXhsTab(tabId);
  }
}

export async function pollRadarOnce(loadConfig, { force = false } = {}) {
  if (radarBusy) return { ok: true, busy: true };
  const now = Date.now();
  wxRunTimestamps = wxRunTimestamps.filter((ts) => now - ts < 3600 * 1000);
  const xhsBlockInit = await getXhsGuardBlock(now, { force });
  if (!force && now - lastDouyinAt < DOUYIN_COOLDOWN_MS && xhsBlockInit.blocked && now - lastXAt < X_COOLDOWN_MS && now < nextWxAllowedAt) {
    return { ok: true, cooldown: true };
  }
  const cfg = await loadConfig();
  const origin = getLocalOriginFromConfig(cfg);
  if (!origin) {
    const base = normalizeBase(cfg?.clientUrl);
    if (!base || !cfg?.clipToken) return { ok: false, error: "unpaired" };
    try {
      const parsed = new URL(base);
      if (parsed.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(parsed.hostname)) {
        return { ok: false, error: "non-local" };
      }
    } catch {
      return { ok: false, error: "bad-url" };
    }
    return { ok: false, error: "bad-url" };
  }

  radarBusy = true;
  try {
    // Check persistent cooldown / risk_control breaker before pulling a task so we don't lease and drop it.
    const nowCheck = Date.now();
    const xhsBlock = await getXhsGuardBlock(nowCheck, { force });
    const xhsCooling = xhsBlock.blocked;
    const wxCooling = !force && (nowCheck < nextWxAllowedAt || wxRunTimestamps.length >= WX_MAX_PER_HOUR);
    const dyCooling = !force && (nowCheck - lastDouyinAt < DOUYIN_COOLDOWN_MS);
    const xCooling = !force && (nowCheck - lastXAt < X_COOLDOWN_MS);
    const skipList = [];
    if (xhsCooling) skipList.push("xiaohongshu");
    if (wxCooling) skipList.push("wechat_article");
    if (dyCooling) skipList.push("douyin");
    if (xCooling) skipList.push("x_article");
    if (skipList.length >= 4) {
      return { ok: true, cooldown: true, xhsReason: xhsBlock.reason || "" };
    }
    const qs = new URLSearchParams({ v: WORKER_VERSION });
    if (skipList.length) qs.set("skip", skipList.join(","));

    const nextResp = await fetch(`${origin}/api/viral/radar/worker/next?${qs.toString()}`, {
      method: "GET",
      credentials: "omit",
      signal: AbortSignal.timeout(8000),
      headers: {
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
    }).catch(() => null);
    if (!nextResp || !nextResp.ok) {
      return { ok: false, offline: true };
    }
    const nextData = await nextResp.json().catch(() => ({}));
    if (Number(nextData?.guardResumedAt?.xiaohongshu || 0) > 0) {
      await applyServerXhsGuardResume(Number(nextData.guardResumedAt.xiaohongshu));
    }
    const task = nextData?.task || null;
    if (!task || !task.accountId || !task.profileUrl) {
      return { ok: true, idle: true };
    }

    // Hard safety guard: never touch XHS while risk_control circuit breaker is active.
    if (task.platform === "xiaohongshu") {
      const recheck = await getXhsGuardBlock(Date.now(), { force });
      if (recheck.blocked && (recheck.reason === "risk_control" || !force)) {
        return { ok: true, cooldown: true, xhsReason: recheck.reason };
      }
    }

    activeRadarPlatform = task.platform || "";
    const extracted = await runSingleRadarTask(cfg, task, loadConfig);
    await fetch(`${origin}/api/viral/radar/worker/report`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(15000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        accountId: task.accountId,
        workerVersion: WORKER_VERSION,
        mode: "incremental",
        status: extracted.status || "ok",
        error: extracted.error || "",
        unchanged: Boolean(extracted.unchanged),
        skippedExisting: Number(extracted.skippedExisting || 0),
        profile: extracted.profile || null,
        posts: Array.isArray(extracted.posts) ? extracted.posts : [],
      }),
    }).catch(() => {});

    const finNow = Date.now();
    if (task.platform === "xiaohongshu") {
      await recordXhsActivity({ status: extracted.status || "ok", now: finNow, countTowardQuota: true });
    } else if (task.platform === "wechat_article") {
      wxRunTimestamps.push(finNow);
      nextWxAllowedAt = finNow + WX_MIN_COOLDOWN_MS + Math.floor(Math.random() * (WX_MAX_COOLDOWN_MS - WX_MIN_COOLDOWN_MS));
    } else if (task.platform === "x_article") {
      lastXAt = finNow;
      if ((extracted.status || "ok") === "ok") {
        setTimeout(() => void pollRadarOnce(loadConfig, { force: false }), X_COOLDOWN_MS + 1500);
      }
    } else {
      lastDouyinAt = finNow;
      if ((extracted.status || "ok") === "ok") {
        setTimeout(() => void pollRadarOnce(loadConfig, { force: false }), DOUYIN_COOLDOWN_MS + 1500);
      }
    }
    return { ok: true, ran: task.accountId, status: extracted.status || "ok", count: (extracted.posts || []).length };
  } finally {
    activeRadarPlatform = "";
    radarBusy = false;
  }
}

function attachPassiveXhsHeartbeatListener(loadConfig) {
  try {
    chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
      if (changeInfo?.status !== "complete") return;
      if (!tab || tab.discarded) return;
      if (internalXhsTabIds.has(tabId)) return;
      const u = String(tab.url || "");
      if (!/^https:\/\/(?:[^/]+\.)?xiaohongshu\.com\//i.test(u)) return;
      if (xhsHeartbeatInFlight) return;
      xhsHeartbeatInFlight = true;
      void (async () => {
        try {
          const res = await chrome.scripting.executeScript({
            target: { tabId },
            world: "MAIN",
            func: probeXhsPageStateInPage,
          }).catch(() => null);
          const probe = res?.[0]?.result;
          if (probe?.authenticated === true && probe.guest !== true && !probe.isCaptchaUrl && !probe.hasVisibleCaptcha) {
            await maybeSendXhsAuthHeartbeat(loadConfig, {
              authenticated: true,
              guest: false,
              captcha: false,
              source: "passive_tab",
            });
          }
        } catch {
          // Swallow transient offline/config/tab errors in passive observer.
        } finally {
          xhsHeartbeatInFlight = false;
        }
      })();
    });
  } catch {}
}

export function initRadarWorker(loadConfig) {
  const ensureAlarm = () => {
    try {
      chrome.alarms.create(RADAR_ALARM_NAME, { periodInMinutes: 1 });
    } catch {}
  };
  ensureAlarm();
  attachPassiveXhsHeartbeatListener(loadConfig);
  void loadXhsGuardState();
  chrome.runtime.onInstalled.addListener(() => {
    ensureAlarm();
    void pollRadarOnce(loadConfig, { force: true });
  });
  chrome.runtime.onStartup.addListener(() => {
    ensureAlarm();
    void pollRadarOnce(loadConfig, { force: true });
  });
  chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm?.name === RADAR_ALARM_NAME) {
      void pollRadarOnce(loadConfig, { force: false });
    }
  });
  // Immediate initial heartbeat on service worker wake-up.
  void pollRadarOnce(loadConfig, { force: false });
}
