// 微信公众号（mp.weixin.qq.com）2 级会话保活器 (#941)
// L1：15 分钟定时心跳（复用 checkWeixinAuth，检测并维持会话活跃）
// L2：每日一次免扫码同号切换续期（switchacct?action=get_acct_list + action=switch）
// 原则：纯浏览器原生 Cookie + scoped DNR，不伪造 UA/vendor、不开隐藏窗口、绝不关闭用户编辑页。

import { withHeaderRules, fetchWithTimeout } from "../dnr.js";
import { checkWeixinAuth, getCachedWeixinMeta, WEIXIN_HEADER_RULES } from "./weixin.js";

export const ALARM_WX_KEEPALIVE = "handraw-publisher-wx-keepalive";

const STORAGE_STATE_KEY = "wxKeepAliveState";
const STORAGE_META_KEY = "wxKeepAliveMeta";
const STORAGE_FP_KEY = "wxKeepAliveFingerprint";

const DEFAULT_INTERVAL_MINUTES = 15;
const MIN_INTERVAL_MINUTES = 5;
const MAX_INTERVAL_MINUTES = 60;
const LOGGED_OUT_THROTTLE_MS = 60 * 60 * 1000;
const RENEW_TTL_MS = 72 * 3600 * 1000;

const VALID_STATUSES = new Set([
  "active",
  "renewed",
  "heartbeat_only",
  "deferred_open_tab",
  "logged_out",
  "disabled",
  "error",
  "idle",
]);

let inFlightPromise = null;
let inFlightForced = false;

export function clampIntervalMinutes(val) {
  const n = Math.round(Number(val));
  if (!Number.isFinite(n)) return DEFAULT_INTERVAL_MINUTES;
  return Math.max(MIN_INTERVAL_MINUTES, Math.min(MAX_INTERVAL_MINUTES, n));
}

export function localCalendarDate(nowMs = Date.now()) {
  const ts = typeof nowMs === "number" && Number.isFinite(nowMs) ? nowMs : Date.now();
  const d = new Date(ts);
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

export function shouldAttemptDailyRenew(state, nowMs = Date.now(), forceRenew = false) {
  if (!state || !state.enabled) return false;
  if (forceRenew) return true;
  if (!state.autoRenew) return false;
  if (state.switchPermit === false) return false;
  return state.lastRenewedDate !== localCalendarDate(nowMs);
}

export function parseSwitchAcctListResp(json) {
  if (!json || typeof json !== "object") {
    return { ok: false, unauthorized: false, switchPermit: false, errMsg: "invalid response" };
  }
  const ret = json?.base_resp?.ret;
  const errMsg = String(json?.base_resp?.err_msg || "");
  if (ret === 200040 || ret === 200003) {
    return {
      ok: false,
      unauthorized: true,
      switchPermit: false,
      errMsg: errMsg || "invalid session",
    };
  }
  if (ret === 0) {
    return {
      ok: true,
      unauthorized: false,
      switchPermit: Boolean(json?.scan_login_ctx?.account_switch_permit),
      errMsg,
    };
  }
  return {
    ok: false,
    unauthorized: false,
    switchPermit: false,
    errMsg: errMsg || (ret !== undefined && ret !== null ? `ret=${ret}` : "unknown error"),
  };
}

export function computeExpiryInfo(cookieExpSec, lastRenewedMs, nowMs = Date.now()) {
  const now = typeof nowMs === "number" && Number.isFinite(nowMs) ? nowMs : Date.now();
  const expSec = Number(cookieExpSec);
  if (Number.isFinite(expSec) && expSec > 0 && expSec * 1000 > now) {
    return {
      estimatedExpireAt: new Date(Math.round(expSec * 1000)).toISOString(),
      expireSource: "cookie",
    };
  }
  const renewedMs =
    typeof lastRenewedMs === "number"
      ? lastRenewedMs
      : typeof lastRenewedMs === "string" && lastRenewedMs
        ? Date.parse(lastRenewedMs)
        : NaN;
  if (Number.isFinite(renewedMs) && renewedMs > 0) {
    return {
      estimatedExpireAt: new Date(renewedMs + RENEW_TTL_MS).toISOString(),
      expireSource: "estimate",
    };
  }
  return { estimatedExpireAt: "", expireSource: "" };
}

export function computeEstimatedExpireAt(cookieExpSec, lastRenewedMs, nowMs = Date.now()) {
  return computeExpiryInfo(cookieExpSec, lastRenewedMs, nowMs).estimatedExpireAt;
}

function applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs) {
  const info = computeExpiryInfo(cookieExpSec, lastRenewedMs, nowMs);
  state.estimatedExpireAt = info.estimatedExpireAt;
  state.expireSource = info.expireSource;
}

export function hasActiveWeixinEditorTab(tabs) {
  if (!Array.isArray(tabs) || tabs.length === 0) return false;
  for (const tab of tabs) {
    const url = String(tab?.url || tab?.pendingUrl || "");
    if (!/^https?:\/\/mp\.weixin\.qq\.com\//i.test(url)) continue;
    if (/\/cgi-bin\/(appmsg|masssendpage)\b/i.test(url) || /appmsg_edit/i.test(url)) {
      return true;
    }
    if (Boolean(tab?.active) && /\/cgi-bin\//i.test(url)) {
      return true;
    }
  }
  return false;
}

function createDefaultState() {
  return {
    enabled: true,
    autoRenew: true,
    intervalMinutes: DEFAULT_INTERVAL_MINUTES,
    status: "idle",
    switchPermit: null,
    accountName: "",
    userName: "",
    lastHeartbeatAt: "",
    lastRenewedAt: "",
    lastRenewedDate: "",
    estimatedExpireAt: "",
    expireSource: "",
    nextHeartbeatAt: "",
    failCount: 0,
    lastMessage: "等待首次保活检测",
    lastError: "",
  };
}

function normalizeState(raw) {
  const base = createDefaultState();
  if (!raw || typeof raw !== "object") return base;
  const enabled = typeof raw.enabled === "boolean" ? raw.enabled : base.enabled;
  const autoRenew = typeof raw.autoRenew === "boolean" ? raw.autoRenew : base.autoRenew;
  const intervalMinutes = clampIntervalMinutes(raw.intervalMinutes ?? base.intervalMinutes);
  const status = VALID_STATUSES.has(raw.status) ? raw.status : (enabled ? "idle" : "disabled");
  const switchPermit = typeof raw.switchPermit === "boolean" ? raw.switchPermit : null;
  const failCount = Number.isFinite(Number(raw.failCount)) ? Math.max(0, Math.floor(Number(raw.failCount))) : 0;
  const estimatedExpireAt = String(raw.estimatedExpireAt || "");
  const expireSource = estimatedExpireAt && (raw.expireSource === "cookie" || raw.expireSource === "estimate")
    ? raw.expireSource
    : "";
  return {
    enabled,
    autoRenew,
    intervalMinutes,
    status,
    switchPermit,
    accountName: String(raw.accountName || ""),
    userName: String(raw.userName || ""),
    lastHeartbeatAt: String(raw.lastHeartbeatAt || ""),
    lastRenewedAt: String(raw.lastRenewedAt || ""),
    lastRenewedDate: String(raw.lastRenewedDate || ""),
    estimatedExpireAt,
    expireSource,
    nextHeartbeatAt: String(raw.nextHeartbeatAt || ""),
    failCount,
    lastMessage: String(raw.lastMessage || ""),
    lastError: String(raw.lastError || ""),
  };
}

async function loadInternalState() {
  const stored = await chrome.storage.local.get([STORAGE_STATE_KEY, STORAGE_META_KEY]);
  const state = normalizeState(stored?.[STORAGE_STATE_KEY]);
  const metaRaw = stored?.[STORAGE_META_KEY];
  const meta = {
    lastCheckAt: Number.isFinite(Number(metaRaw?.lastCheckAt)) ? Number(metaRaw.lastCheckAt) : 0,
    switchCheckedDate: String(metaRaw?.switchCheckedDate || ""),
  };
  return { state, meta };
}

async function saveInternalState(state, meta = null) {
  const cleanState = normalizeState(state);
  const patch = { [STORAGE_STATE_KEY]: cleanState };
  if (meta && typeof meta === "object") {
    patch[STORAGE_META_KEY] = {
      lastCheckAt: Number.isFinite(Number(meta.lastCheckAt)) ? Number(meta.lastCheckAt) : 0,
      switchCheckedDate: String(meta.switchCheckedDate || ""),
    };
  }
  await chrome.storage.local.set(patch);
  return cleanState;
}

async function getOrCreateFingerprint() {
  try {
    const stored = await chrome.storage.local.get(STORAGE_FP_KEY);
    const existing = String(stored?.[STORAGE_FP_KEY] || "").trim();
    if (/^[0-9a-f]{32}$/.test(existing)) return existing;
  } catch {
    // fall through and generate
  }
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  let fp = "";
  for (let i = 0; i < bytes.length; i++) {
    fp += bytes[i].toString(16).padStart(2, "0");
  }
  await chrome.storage.local.set({ [STORAGE_FP_KEY]: fp }).catch(() => {});
  return fp;
}

async function readWeixinCookieExpirySec() {
  try {
    const sid = await chrome.cookies.get({ url: "https://mp.weixin.qq.com/", name: "slave_sid" });
    if (sid?.expirationDate && Number.isFinite(sid.expirationDate)) {
      return sid.expirationDate;
    }
    const ticket = await chrome.cookies.get({ url: "https://mp.weixin.qq.com/", name: "data_ticket" });
    if (ticket?.expirationDate && Number.isFinite(ticket.expirationDate)) {
      return ticket.expirationDate;
    }
  } catch {
    // ignore cookie API errors
  }
  return 0;
}

async function queryWeixinTabs() {
  try {
    return await chrome.tabs.query({ url: "https://mp.weixin.qq.com/*" });
  } catch {
    return [];
  }
}

export async function getWeixinKeepAliveState() {
  const { state } = await loadInternalState();
  return state;
}

export async function syncWeixinKeepAliveAlarm(stateOverride = null) {
  const state = stateOverride ? normalizeState(stateOverride) : await getWeixinKeepAliveState();
  if (!state.enabled) {
    await chrome.alarms.clear(ALARM_WX_KEEPALIVE).catch(() => {});
    return false;
  }
  const period = clampIntervalMinutes(state.intervalMinutes);
  const existing = await chrome.alarms.get(ALARM_WX_KEEPALIVE).catch(() => null);
  if (!existing || existing.periodInMinutes !== period) {
    await chrome.alarms.create(ALARM_WX_KEEPALIVE, {
      delayInMinutes: period,
      periodInMinutes: period,
    });
  }
  return true;
}

export async function updateWeixinKeepAliveConfig(patch = {}) {
  const { state: prev, meta } = await loadInternalState();
  const next = { ...prev };

  if (typeof patch.enabled === "boolean") {
    next.enabled = patch.enabled;
  }
  if (typeof patch.autoRenew === "boolean") {
    next.autoRenew = patch.autoRenew;
  }
  if (patch.intervalMinutes !== undefined && patch.intervalMinutes !== null) {
    next.intervalMinutes = clampIntervalMinutes(patch.intervalMinutes);
  }

  if (!next.enabled) {
    next.status = "disabled";
    next.nextHeartbeatAt = "";
    next.lastError = "";
    next.lastMessage = "公众号登录保活已关闭";
  } else if (!prev.enabled && next.enabled) {
    next.status = "idle";
    next.lastError = "";
    next.nextHeartbeatAt = new Date(Date.now() + next.intervalMinutes * 60 * 1000).toISOString();
    next.lastMessage = "已开启公众号保活，准备检测登录态";
  } else if (prev.autoRenew !== next.autoRenew) {
    if (!next.autoRenew && (next.status === "active" || next.status === "renewed" || next.status === "deferred_open_tab")) {
      next.status = "heartbeat_only";
      next.lastMessage = `已关闭每日自动续期，当前为 ${next.intervalMinutes} 分钟心跳保活`;
    } else if (next.autoRenew && next.status === "heartbeat_only" && next.switchPermit !== false) {
      next.status = "active";
      next.lastMessage = "已开启每日自动免扫码续期（关闭浏览器或无权限时可能提前失效）";
    }
  } else if (prev.intervalMinutes !== next.intervalMinutes && next.enabled) {
    next.nextHeartbeatAt = new Date(Date.now() + next.intervalMinutes * 60 * 1000).toISOString();
  }

  const saved = await saveInternalState(next, meta);
  await syncWeixinKeepAliveAlarm(saved);
  return saved;
}

async function executeWeixinKeepAlive({ trigger = "alarm", forceRenew = false } = {}) {
  const { state, meta } = await loadInternalState();
  const nowMs = Date.now();
  const nowIso = new Date(nowMs).toISOString();
  const today = localCalendarDate(nowMs);

  if (!state.enabled) {
    state.status = "disabled";
    state.nextHeartbeatAt = "";
    state.lastError = "";
    state.lastMessage = "公众号登录保活已关闭";
    const saved = await saveInternalState(state, meta);
    await syncWeixinKeepAliveAlarm(saved);
    return { state: saved, auth: null };
  }

  // Throttle alarm checks to once per 60 minutes after 3 consecutive logged-out detections.
  if (trigger === "alarm" && state.status === "logged_out" && state.failCount >= 3) {
    if (meta.lastCheckAt > 0 && nowMs - meta.lastCheckAt < LOGGED_OUT_THROTTLE_MS) {
      state.nextHeartbeatAt = new Date(meta.lastCheckAt + LOGGED_OUT_THROTTLE_MS).toISOString();
      const saved = await saveInternalState(state, meta);
      return { state: saved, auth: null, throttled: true };
    }
  }

  meta.lastCheckAt = nowMs;
  const nextHeartbeatAt = new Date(nowMs + state.intervalMinutes * 60 * 1000).toISOString();

  // Step 1 (L1 Heartbeat): check active WeChat MP session.
  const auth = await checkWeixinAuth();
  if (!auth?.isAuthenticated) {
    const nextFailCount = (state.failCount || 0) + 1;
    state.status = "logged_out";
    state.failCount = nextFailCount;
    state.estimatedExpireAt = "";
    state.expireSource = "";
    state.lastError = String(auth?.error || "");
    state.lastMessage = "公众号登录已失效，请前往 mp.weixin.qq.com 重新扫码登录";
    state.nextHeartbeatAt =
      nextFailCount >= 3
        ? new Date(nowMs + LOGGED_OUT_THROTTLE_MS).toISOString()
        : nextHeartbeatAt;
    const saved = await saveInternalState(state, meta);
    return { state: saved, auth };
  }

  const wxMeta = getCachedWeixinMeta();
  const prevStatus = state.status;
  const nextAccountName = String(wxMeta?.nickName || auth.username || state.accountName || "");
  const nextUserName = String(wxMeta?.userName || auth.userId || state.userName || "");
  const accountChanged = Boolean(state.userName && nextUserName && state.userName !== nextUserName);

  // Reset permission cache after re-login, switching MP accounts, or on a new calendar day.
  if (
    prevStatus === "logged_out" ||
    accountChanged ||
    (state.switchPermit === false && meta.switchCheckedDate && meta.switchCheckedDate !== today)
  ) {
    state.switchPermit = null;
    meta.switchCheckedDate = "";
    if (accountChanged) {
      state.lastRenewedAt = "";
      state.lastRenewedDate = "";
    }
  }

  state.failCount = 0;
  state.lastError = "";
  state.lastHeartbeatAt = nowIso;
  state.accountName = nextAccountName;
  state.userName = nextUserName;

  let cookieExpSec = await readWeixinCookieExpirySec();
  const lastRenewedMs = state.lastRenewedAt ? Date.parse(state.lastRenewedAt) : NaN;

  // Step 2 (L2 Daily Self-Switch Renewal).
  if (shouldAttemptDailyRenew(state, nowMs, forceRenew)) {
    const openTabs = await queryWeixinTabs();
    if (!forceRenew && hasActiveWeixinEditorTab(openTabs)) {
      state.status = "deferred_open_tab";
      applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
      state.nextHeartbeatAt = nextHeartbeatAt;
      state.lastMessage = "检测到公众号后台编辑页已打开，本次仅做心跳保活，关闭编辑页后将自动续期";
      const saved = await saveInternalState(state, meta);
      return { state: saved, auth };
    }

    if (wxMeta?.token) {
      try {
        const renewOutcome = await withHeaderRules(WEIXIN_HEADER_RULES, async () => {
          const fp = await getOrCreateFingerprint();
          const listUrl =
            `https://mp.weixin.qq.com/cgi-bin/switchacct?action=get_acct_list` +
            `&fingerprint=${encodeURIComponent(fp)}` +
            `&token=${encodeURIComponent(wxMeta.token)}` +
            `&lang=zh_CN&f=json&ajax=1`;
          const listResp = await fetchWithTimeout(listUrl, { method: "GET", credentials: "include" }, 15000);
          const listJson = await listResp.json().catch(() => null);
          const parsedList = parseSwitchAcctListResp(listJson);

          if (parsedList.unauthorized) {
            return { kind: "unauthorized", errMsg: parsedList.errMsg };
          }
          if (!parsedList.ok || !parsedList.switchPermit) {
            return { kind: "no_permit", errMsg: parsedList.errMsg };
          }
          if (!wxMeta.userName) {
            return { kind: "missing_username" };
          }

          const fd = new FormData();
          fd.append("f", "json");
          fd.append("username", wxMeta.userName);
          fd.append("fingerprint", fp);
          fd.append("token", wxMeta.token);
          fd.append("lang", "zh_CN");
          fd.append("ajax", "1");

          const swResp = await fetchWithTimeout(
            "https://mp.weixin.qq.com/cgi-bin/switchacct?action=switch",
            { method: "POST", credentials: "include", body: fd },
            15000
          );
          const swJson = await swResp.json().catch(() => null);
          const swRet = swJson?.base_resp?.ret;
          if (swRet === 200040 || swRet === 200003) {
            return { kind: "unauthorized", errMsg: String(swJson?.base_resp?.err_msg || "invalid session") };
          }
          if (swRet !== 0) {
            return {
              kind: "switch_failed",
              errMsg: String(swJson?.base_resp?.err_msg || `switchacct ret=${swRet ?? "unknown"}`),
            };
          }
          return { kind: "switched" };
        });

        if (renewOutcome.kind === "unauthorized") {
          state.status = "logged_out";
          state.failCount = (state.failCount || 0) + 1;
          state.estimatedExpireAt = "";
          state.expireSource = "";
          state.lastError = renewOutcome.errMsg || "";
          state.lastMessage = "公众号登录已失效，请前往 mp.weixin.qq.com 重新扫码登录";
          state.nextHeartbeatAt = nextHeartbeatAt;
          const saved = await saveInternalState(state, meta);
          return { state: saved, auth: { ...auth, isAuthenticated: false } };
        }

        if (renewOutcome.kind === "no_permit") {
          state.switchPermit = false;
          meta.switchCheckedDate = today;
          state.status = "heartbeat_only";
          applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
          state.nextHeartbeatAt = nextHeartbeatAt;
          state.lastError = "";
          state.lastMessage = "当前公众号暂不支持免扫码续期（仅保持心跳，浏览器关闭或满约 72h 后需重新扫码）";
          const saved = await saveInternalState(state, meta);
          return { state: saved, auth };
        }

        if (renewOutcome.kind === "missing_username") {
          state.switchPermit = true;
          state.status = "heartbeat_only";
          applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
          state.nextHeartbeatAt = nextHeartbeatAt;
          state.lastError = "";
          state.lastMessage = `未能读取公众号原始 ID，暂仅保持 ${state.intervalMinutes} 分钟心跳（关闭浏览器或到期后需重新扫码）`;
          const saved = await saveInternalState(state, meta);
          return { state: saved, auth };
        }

        if (renewOutcome.kind === "switch_failed") {
          state.switchPermit = true;
          state.status = "error";
          state.lastError = renewOutcome.errMsg || "switchacct failed";
          applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
          state.nextHeartbeatAt = nextHeartbeatAt;
          state.lastMessage = "心跳保活正常，但本次免扫码续期未成功，将在下次周期重试";
          const saved = await saveInternalState(state, meta);
          return { state: saved, auth };
        }

        // Follow up with checkWeixinAuth() to capture newly rotated token & re-read cookie expiry.
        const refreshedAuth = await checkWeixinAuth();
        if (!refreshedAuth?.isAuthenticated) {
          state.status = "logged_out";
          state.failCount = (state.failCount || 0) + 1;
          state.estimatedExpireAt = "";
          state.expireSource = "";
          state.lastError = String(refreshedAuth?.error || "");
          state.lastMessage = "公众号登录已失效，请前往 mp.weixin.qq.com 重新扫码登录";
          state.nextHeartbeatAt = nextHeartbeatAt;
          const saved = await saveInternalState(state, meta);
          return { state: saved, auth: refreshedAuth };
        }

        const refreshedMeta = getCachedWeixinMeta();
        const renewNowMs = Date.now();
        const renewNowIso = new Date(renewNowMs).toISOString();
        cookieExpSec = await readWeixinCookieExpirySec();

        state.status = "renewed";
        state.switchPermit = true;
        state.accountName = String(refreshedMeta?.nickName || refreshedAuth.username || state.accountName || "");
        state.userName = String(refreshedMeta?.userName || refreshedAuth.userId || state.userName || "");
        state.lastHeartbeatAt = renewNowIso;
        state.lastRenewedAt = renewNowIso;
        state.lastRenewedDate = localCalendarDate(renewNowMs);
        applyExpiry(state, cookieExpSec, renewNowMs, renewNowMs);
        state.nextHeartbeatAt = new Date(renewNowMs + state.intervalMinutes * 60 * 1000).toISOString();
        state.failCount = 0;
        state.lastError = "";
        const renewLabel = trigger === "manual" || forceRenew ? "已完成手动免扫码续期" : "已完成每日免扫码续期";
        const expireHint = state.expireSource === "cookie" ? "已读取实际 Cookie 到期时间" : "按 72h 估算";
        state.lastMessage = `${renewLabel}（${expireHint}；关闭浏览器或 Cookie 提前失效时需重新扫码）`;
        const saved = await saveInternalState(state, meta);
        return { state: saved, auth: refreshedAuth };
      } catch (err) {
        state.status = "error";
        state.lastError = err?.message || String(err);
        applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
        state.nextHeartbeatAt = nextHeartbeatAt;
        state.lastMessage = "心跳保活正常，但本次免扫码续期请求异常，稍后将自动重试";
        const saved = await saveInternalState(state, meta);
        return { state: saved, auth };
      }
    } else {
      state.status = forceRenew ? "error" : "heartbeat_only";
      applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
      state.nextHeartbeatAt = nextHeartbeatAt;
      state.lastError = forceRenew ? "missing_token" : "";
      state.lastMessage = "心跳保活正常，但未获取到公众号会话 token，本次未执行免扫码续期";
      const saved = await saveInternalState(state, meta);
      return { state: saved, auth };
    }
  }

  // L1 heartbeat succeeded; daily renew not needed or disabled.
  const heartbeatOnly = state.switchPermit === false || !state.autoRenew;
  state.status = heartbeatOnly ? "heartbeat_only" : "active";
  applyExpiry(state, cookieExpSec, lastRenewedMs, nowMs);
  state.nextHeartbeatAt = nextHeartbeatAt;
  state.lastError = "";
  if (!state.autoRenew) {
    state.lastMessage = `心跳保活正常（每 ${state.intervalMinutes} 分钟，未开启自动续期；可点「立即续期」手动尝试，关闭浏览器可能提前失效）`;
  } else if (state.switchPermit === false) {
    state.lastMessage = "当前公众号暂不支持免扫码续期（仅保持心跳，浏览器关闭或满约 72h 后需重新扫码）";
  } else if (state.lastRenewedDate === today) {
    const expireHint = state.expireSource === "cookie"
      ? "按实际 Cookie 到期"
      : (state.expireSource === "estimate" ? "按 72h 估算" : "待读取到期时间");
    state.lastMessage = `心跳保活正常，今日已完成免扫码续期（${expireHint}，关闭浏览器可能提前失效）`;
  } else {
    state.lastMessage = `心跳保活正常（每 ${state.intervalMinutes} 分钟，等待下次自动续期或点击「立即续期」）`;
  }

  const saved = await saveInternalState(state, meta);
  return { state: saved, auth };
}

export async function runWeixinKeepAlive(options = {}) {
  const trigger = options?.trigger || "alarm";
  const forceRenew = Boolean(options?.forceRenew);
  if (inFlightPromise) {
    if (!forceRenew || inFlightForced) {
      return inFlightPromise;
    }
    await inFlightPromise.catch(() => {});
  }
  inFlightForced = forceRenew;
  const p = executeWeixinKeepAlive({ trigger, forceRenew }).finally(() => {
    if (inFlightPromise === p) {
      inFlightPromise = null;
      inFlightForced = false;
    }
  });
  inFlightPromise = p;
  return p;
}
