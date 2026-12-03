// 手绘风多平台发布助手 - MV3 Service Worker (#279)
// 负责与本地 handraw-client (127.0.0.1:18520) 维持 WebSocket 连接并调度各平台草稿箱适配器。

import { PublisherBridge, loadConfig, saveConfig } from "./bridge.js";
import { checkWeixinAuth, publishWeixinDraft } from "./adapters/weixin.js";
import { checkXiaohongshuAuth, publishXiaohongshuDraft } from "./adapters/xiaohongshu.js";
import { checkXAuth, publishXArticleDraft } from "./adapters/x-article.js";
import { publishXPostDraft } from "./adapters/x-post.js";

const ALARM_KEEPALIVE = "handraw-publisher-keepalive";

let latestAuth = {};
let latestStatus = { connected: false, lastError: "", version: chrome.runtime.getManifest().version };

async function recordHistory(entry) {
  const { recentPublishes = [] } = await chrome.storage.local.get("recentPublishes");
  const next = [entry, ...recentPublishes].slice(0, 20);
  await chrome.storage.local.set({ recentPublishes: next });
}

async function runCheckAllAuth(platforms = ["weixin", "xiaohongshu", "x"]) {
  const list = Array.isArray(platforms) && platforms.length ? platforms : ["weixin", "xiaohongshu", "x"];
  const tasks = list.map(async (p) => {
    if (p === "weixin") return ["weixin", await checkWeixinAuth()];
    if (p === "xiaohongshu") return ["xiaohongshu", await checkXiaohongshuAuth()];
    if (p === "x") return ["x", await checkXAuth()];
    return [p, { platform: p, isAuthenticated: false }];
  });
  const pairs = await Promise.all(tasks);
  const out = {};
  for (const [k, v] of pairs) {
    out[k] = { ...v, checkedAt: new Date().toISOString() };
  }
  latestAuth = { ...latestAuth, ...out };
  return out;
}

async function handlePublishJob(msg) {
  const jobId = String(msg.jobId || "");
  const targets = Array.isArray(msg.targets) ? msg.targets : [];
  const article = msg.article || {};
  const overrides = msg.overrides || {};

  const sendProgress = (platform, patch) => {
    bridge.send({
      type: "job_progress",
      jobId,
      platform,
      draftOnly: true,
      ...patch,
    });
  };

  // Run targets sequentially so Tab-based adapters (Xiaohongshu / X Post) never fight for tab focus.
  for (const platform of targets) {
    const report = (status, message, progress) => sendProgress(platform, { status, message, progress });
    try {
      let res;
      if (platform === "weixin") {
        res = await publishWeixinDraft(jobId, article, overrides.weixin || {}, report);
      } else if (platform === "xiaohongshu") {
        res = await publishXiaohongshuDraft(jobId, article, overrides.xiaohongshu || {}, report);
      } else if (platform === "x_article") {
        res = await publishXArticleDraft(jobId, article, overrides.x_article || {}, report);
      } else if (platform === "x_post") {
        res = await publishXPostDraft(jobId, article, overrides.x_post || {}, report);
      } else {
        throw new Error(`未知的发布目标平台：${platform}`);
      }
      sendProgress(platform, {
        status: "done",
        progress: 100,
        message: res.message || "已保存到草稿箱",
        draftUrl: res.draftUrl || "",
        draftOnly: true,
      });
      await recordHistory({
        at: new Date().toISOString(),
        jobId,
        platform,
        title: article.title || "未命名",
        ok: true,
        draftUrl: res.draftUrl || "",
        message: res.message || "已保存到草稿箱",
      });
    } catch (err) {
      const errMsg = err?.message || String(err);
      sendProgress(platform, {
        status: "error",
        progress: 0,
        error: errMsg,
        draftOnly: true,
      });
      await recordHistory({
        at: new Date().toISOString(),
        jobId,
        platform,
        title: article.title || "未命名",
        ok: false,
        error: errMsg,
      });
    }
  }
}

async function onBridgeMessage(msg) {
  if (!msg || typeof msg !== "object") return;
  if (msg.type === "check_auth") {
    const platforms = await runCheckAllAuth(msg.platforms);
    bridge.send({
      type: "auth_result",
      requestId: msg.requestId || "",
      platforms,
    });
  } else if (msg.type === "publish_job") {
    await handlePublishJob(msg);
  }
}

const bridge = new PublisherBridge(onBridgeMessage, (status) => {
  latestStatus = status;
  if (status.connected) {
    chrome.action.setBadgeText({ text: "ON" }).catch(() => {});
    chrome.action.setBadgeBackgroundColor({ color: "#2e7d32" }).catch(() => {});
    // Push initial auth state proactively right after connecting.
    runCheckAllAuth().then((platforms) => {
      bridge.send({ type: "auth_result", requestId: "initial", platforms });
    }).catch(() => {});
  } else {
    chrome.action.setBadgeText({ text: "" }).catch(() => {});
  }
});

function ensureAlarm() {
  chrome.alarms.create(ALARM_KEEPALIVE, { periodInMinutes: 1 });
}

chrome.runtime.onInstalled.addListener(() => {
  ensureAlarm();
  bridge.connect();
});

chrome.runtime.onStartup.addListener(() => {
  ensureAlarm();
  bridge.connect();
});

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm?.name === ALARM_KEEPALIVE && !bridge.connected) {
    bridge.connect();
  }
});

// Popup & internal control messages
chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  (async () => {
    if (msg?.type === "GET_STATE") {
      const cfg = await loadConfig();
      const { recentPublishes = [] } = await chrome.storage.local.get("recentPublishes");
      if (!bridge.connected) bridge.connect();
      return {
        ok: true,
        status: latestStatus,
        platforms: latestAuth,
        recentPublishes,
        config: { clientUrl: cfg.clientUrl, hasToken: Boolean(cfg.publishToken) },
      };
    }
    if (msg?.type === "RECONNECT") {
      bridge.connect();
      return { ok: true, status: latestStatus };
    }
    if (msg?.type === "REFRESH_AUTH") {
      const platforms = await runCheckAllAuth();
      if (bridge.connected) {
        bridge.send({ type: "auth_result", requestId: "popup", platforms });
      }
      return { ok: true, platforms };
    }
    if (msg?.type === "SAVE_CONFIG") {
      const next = await saveConfig({
        clientUrl: msg.clientUrl,
        publishToken: msg.publishToken,
      });
      bridge.connect();
      return { ok: true, config: { clientUrl: next.clientUrl, hasToken: Boolean(next.publishToken) } };
    }
    return { ok: false, error: "unknown message" };
  })()
    .then(sendResponse)
    .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
  return true;
});

ensureAlarm();
bridge.connect();
