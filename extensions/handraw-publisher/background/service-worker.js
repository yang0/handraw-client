// 手绘风多平台发布助手 - MV3 Service Worker (#279)
// 负责与本地 handraw-client (127.0.0.1:18520) 维持 WebSocket 连接并调度各平台草稿箱适配器。

import { PublisherBridge, loadConfig, saveConfig } from "./bridge.js";
import { checkWeixinAuth, publishWeixinDraft, uploadWeixinMediaBatch } from "./adapters/weixin.js";
import {
  ALARM_WX_KEEPALIVE,
  getWeixinKeepAliveState,
  updateWeixinKeepAliveConfig,
  runWeixinKeepAlive,
  syncWeixinKeepAliveAlarm,
} from "./adapters/weixin-keepalive.js";
import { checkXiaohongshuAuth, publishXiaohongshuDraft } from "./adapters/xiaohongshu.js";
import { checkDouyinAuth, publishDouyinDraft } from "./adapters/douyin.js";
import { checkXAuth, publishXArticleDraft } from "./adapters/x-article.js";
import { publishXPostDraft } from "./adapters/x-post.js";
import { checkToutiaoAuth, publishToutiaoDraft } from "./adapters/toutiao.js";
import { checkZhihuAuth, publishZhihuDraft } from "./adapters/zhihu.js";
import { checkBaijiahaoAuth, publishBaijiahaoDraft } from "./adapters/baijiahao.js";

const ALARM_KEEPALIVE = "handraw-publisher-keepalive";

let latestAuth = {};
let latestStatus = { connected: false, lastError: "", version: chrome.runtime.getManifest().version };

async function recordHistory(entry) {
  const { recentPublishes = [] } = await chrome.storage.local.get("recentPublishes");
  const next = [entry, ...recentPublishes].slice(0, 20);
  await chrome.storage.local.set({ recentPublishes: next });
}

const ALL_AUTH_PLATFORMS = ["weixin", "xiaohongshu", "douyin", "x", "toutiao", "zhihu", "baijiahao"];

async function runCheckAllAuth(platforms = ALL_AUTH_PLATFORMS) {
  const list = Array.isArray(platforms) && platforms.length ? platforms : ALL_AUTH_PLATFORMS;
  const tasks = list.map(async (p) => {
    if (p === "weixin") return ["weixin", await checkWeixinAuth()];
    if (p === "xiaohongshu") return ["xiaohongshu", await checkXiaohongshuAuth()];
    if (p === "douyin") return ["douyin", await checkDouyinAuth()];
    if (p === "x") return ["x", await checkXAuth()];
    if (p === "toutiao") return ["toutiao", await checkToutiaoAuth()];
    if (p === "zhihu") return ["zhihu", await checkZhihuAuth()];
    if (p === "baijiahao") return ["baijiahao", await checkBaijiahaoAuth()];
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

  const resolveTargetDefaults = (platform) => {
    if (platform === "x_post") {
      const xov = overrides.x_post || {};
      const mode = String(xov.publishMode || "draft").trim().toLowerCase() === "publish" ? "publish" : "draft";
      const replyToTweetId = String(xov.replyToTweetId || "").trim();
      return { mode, draftOnly: mode !== "publish", replyToTweetId };
    }
    return { mode: "draft", draftOnly: true, replyToTweetId: "" };
  };

  const sendProgress = (platform, patch) => {
    const defaults = resolveTargetDefaults(platform);
    bridge.send({
      type: "job_progress",
      jobId,
      platform,
      mode: defaults.mode,
      draftOnly: defaults.draftOnly,
      ...(defaults.replyToTweetId ? { replyToTweetId: defaults.replyToTweetId } : {}),
      ...patch,
    });
  };

  // Acknowledge job immediately so desktop watchdog knows the Service Worker is alive (#300).
  bridge.send({ type: "job_ack", jobId });
  for (const platform of targets) {
    sendProgress(platform, { status: "running", state: "running", progress: 2, message: "已收到任务，正在启动…" });
  }

  const runTarget = async (platform) => {
    const defaults = resolveTargetDefaults(platform);
    const report = (status, message, progress, extra = {}) =>
      sendProgress(platform, { status, state: extra.state || status, message, progress, ...extra });
    try {
      let res;
      if (platform === "weixin") {
        res = await publishWeixinDraft(jobId, article, overrides.weixin || {}, report);
      } else if (platform === "xiaohongshu") {
        res = await publishXiaohongshuDraft(jobId, article, overrides.xiaohongshu || {}, report);
      } else if (platform === "douyin") {
        res = await publishDouyinDraft(jobId, article, overrides.douyin || {}, report);
      } else if (platform === "x_article") {
        res = await publishXArticleDraft(jobId, article, overrides.x_article || {}, report);
      } else if (platform === "x_post") {
        res = await publishXPostDraft(jobId, article, overrides.x_post || {}, report);
      } else if (platform === "toutiao") {
        res = await publishToutiaoDraft(jobId, article, overrides.toutiao || {}, report);
      } else if (platform === "zhihu") {
        res = await publishZhihuDraft(jobId, article, overrides.zhihu || {}, report);
      } else if (platform === "baijiahao") {
        res = await publishBaijiahaoDraft(jobId, article, overrides.baijiahao || {}, report);
      } else {
        throw new Error(`未知的发布目标平台：${platform}`);
      }
      const finalStatus = res.status || (res.state === "uncertain" ? "uncertain" : "done");
      const finalMode = res.mode || defaults.mode;
      const finalDraftOnly = typeof res.draftOnly === "boolean" ? res.draftOnly : finalMode !== "publish";
      const finalState =
        res.state ||
        (finalStatus === "uncertain" ? "uncertain" : (finalDraftOnly ? "draft_saved" : "published"));
      const finalUrl = res.url || res.postUrl || res.draftUrl || "";
      const finalPostUrl = res.postUrl || (finalMode === "publish" && finalStatus === "done" ? finalUrl : "");
      const finalDraftUrl = res.draftUrl || (finalDraftOnly ? finalUrl : "");
      const hasSavedToDraft = typeof res.savedToDraft === "boolean";
      const defaultMsg =
        finalState === "editor_ready" || res.savedToDraft === false
          ? "已填入编辑页，请核对后手动发布或暂存"
          : (finalDraftOnly ? "已保存到草稿箱" : "已发布");

      sendProgress(platform, {
        status: finalStatus,
        state: finalState,
        mode: finalMode,
        tweetId: res.tweetId || "",
        url: finalUrl,
        postUrl: finalPostUrl,
        draftUrl: finalDraftUrl,
        draftId: res.draftId || "",
        replyToTweetId: res.replyToTweetId || defaults.replyToTweetId || "",
        accountKey: res.accountKey || "",
        updatedExisting: Boolean(res.updatedExisting),
        draftOnly: finalDraftOnly,
        ...(hasSavedToDraft ? { savedToDraft: res.savedToDraft } : {}),
        progress: finalStatus === "done" ? 100 : (typeof res.progress === "number" ? res.progress : 90),
        message: res.message || defaultMsg,
        error: res.error || "",
      });
      await recordHistory({
        at: new Date().toISOString(),
        jobId,
        platform,
        title: article.title || "未命名",
        ok: finalStatus === "done",
        status: finalStatus,
        state: finalState,
        mode: finalMode,
        tweetId: res.tweetId || "",
        url: finalUrl,
        postUrl: finalPostUrl,
        draftUrl: finalDraftUrl,
        ...(hasSavedToDraft ? { savedToDraft: res.savedToDraft } : {}),
        message: res.message || defaultMsg,
        error: res.error || "",
      });
    } catch (err) {
      const errMsg = err?.message || String(err);
      const isUncertain = Boolean(err?.uncertain);
      const finalStatus = isUncertain ? "uncertain" : "error";
      sendProgress(platform, {
        status: finalStatus,
        state: finalStatus,
        mode: defaults.mode,
        replyToTweetId: defaults.replyToTweetId || "",
        progress: isUncertain ? 90 : 0,
        error: errMsg,
        draftOnly: defaults.draftOnly,
      });
      await recordHistory({
        at: new Date().toISOString(),
        jobId,
        platform,
        title: article.title || "未命名",
        ok: false,
        status: finalStatus,
        state: finalStatus,
        mode: defaults.mode,
        error: errMsg,
      });
    }
  };

  // Pure-HTTP targets (WeChat long-form news / Zhihu / Baijiahao) run in parallel with tab-based targets
  // (X / Xiaohongshu / Douyin / Toutiao / WeChat newspic), while tab-based targets remain sequential (#300, #595, #927, #963).
  const isWeixinNewspic =
    String(overrides.weixin?.articleType || "news").trim().toLowerCase() === "newspic";
  const isPureHttpTarget = (t) => {
    if (t === "weixin") return !isWeixinNewspic;
    return t === "zhihu" || t === "baijiahao";
  };
  const bgTargets = targets.filter((t) => isPureHttpTarget(t));
  const tabTargets = targets.filter((t) => !isPureHttpTarget(t));
  await Promise.all([
    ...bgTargets.map((p) => runTarget(p)),
    (async () => {
      for (const p of tabTargets) {
        await runTarget(p);
      }
    })(),
  ]);
}

async function pushWeixinKeepAliveStatus(keepAlive, requestId = "") {
  if (!bridge.connected || !keepAlive) return;
  bridge.send({
    type: "weixin_keepalive_status",
    requestId,
    keepAlive,
  });
}

function recordWeixinAuth(auth) {
  if (!auth) return null;
  const entry = { ...auth, checkedAt: new Date().toISOString() };
  latestAuth = { ...latestAuth, weixin: entry };
  return entry;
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
  } else if (msg.type === "weixin_keepalive_control") {
    const reqId = String(msg.requestId || "");
    const action = String(msg.action || "").trim();
    try {
      if (action === "set_config") {
        const prev = await getWeixinKeepAliveState();
        let keepAlive = await updateWeixinKeepAliveConfig(msg);
        if (!prev.enabled && keepAlive.enabled) {
          const res = await runWeixinKeepAlive({ trigger: "manual", forceRenew: false });
          keepAlive = res.state;
          const wxAuth = recordWeixinAuth(res.auth);
          if (wxAuth && bridge.connected) {
            bridge.send({ type: "auth_result", requestId: reqId || "wx_keepalive", platforms: { weixin: wxAuth } });
          }
        }
        await pushWeixinKeepAliveStatus(keepAlive, reqId);
      } else if (action === "trigger_now") {
        const res = await runWeixinKeepAlive({ trigger: "manual", forceRenew: Boolean(msg.forceRenew) });
        const wxAuth = recordWeixinAuth(res.auth);
        if (wxAuth && bridge.connected) {
          bridge.send({ type: "auth_result", requestId: reqId || "wx_keepalive", platforms: { weixin: wxAuth } });
        }
        await pushWeixinKeepAliveStatus(res.state, reqId);
      } else {
        const keepAlive = await getWeixinKeepAliveState();
        await pushWeixinKeepAliveStatus(keepAlive, reqId);
      }
    } catch (err) {
      const fallback = await getWeixinKeepAliveState().catch(() => ({}));
      await pushWeixinKeepAliveStatus(
        { ...fallback, status: "error", lastError: err?.message || String(err) },
        reqId
      );
    }
  } else if (msg.type === "weixin_upload_images") {
    const reqId = String(msg.requestId || "");
    const jobId = String(msg.jobId || "");
    const media = Array.isArray(msg.media) ? msg.media : [];
    try {
      const res = await uploadWeixinMediaBatch(jobId, media);
      bridge.send({
        type: "weixin_upload_images_result",
        requestId: reqId,
        ok: Boolean(res?.ok),
        code: res?.code || "",
        accountKey: res?.accountKey || "",
        urls: res?.urls || {},
        errors: res?.errors || {},
        error: res?.error || "",
      });
    } catch (err) {
      bridge.send({
        type: "weixin_upload_images_result",
        requestId: reqId,
        ok: false,
        code: "upload_failed",
        urls: {},
        errors: {},
        error: err?.message || String(err),
      });
    }
  }
}

const bridge = new PublisherBridge(onBridgeMessage, (status) => {
  latestStatus = status;
  if (status.connected) {
    chrome.action.setBadgeText({ text: "ON" }).catch(() => {});
    chrome.action.setBadgeBackgroundColor({ color: "#2e7d32" }).catch(() => {});
    // Push initial auth state and WeChat keep-alive state proactively right after connecting.
    getWeixinKeepAliveState()
      .then((keepAlive) => {
        bridge.send({ type: "weixin_keepalive_status", requestId: "initial", keepAlive });
        if (keepAlive.enabled && (keepAlive.status === "idle" || !keepAlive.lastHeartbeatAt)) {
          return runWeixinKeepAlive({ trigger: "startup", forceRenew: false }).then(({ state, auth }) => {
            const wxAuth = recordWeixinAuth(auth);
            if (bridge.connected) {
              bridge.send({ type: "weixin_keepalive_status", requestId: "startup", keepAlive: state });
              if (wxAuth) {
                bridge.send({ type: "auth_result", requestId: "wx_keepalive", platforms: { weixin: wxAuth } });
              }
            }
          });
        }
      })
      .catch(() => {});
    runCheckAllAuth().then((platforms) => {
      bridge.send({ type: "auth_result", requestId: "initial", platforms });
    }).catch(() => {});
  } else {
    chrome.action.setBadgeText({ text: "" }).catch(() => {});
  }
});

function ensureAlarm() {
  chrome.alarms.create(ALARM_KEEPALIVE, { periodInMinutes: 1 });
  syncWeixinKeepAliveAlarm().catch(() => {});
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
  if (alarm?.name === ALARM_KEEPALIVE) {
    if (bridge.superseded) return;
    if (!bridge.isHealthy()) {
      bridge.reconnect(false);
    } else {
      bridge.send({ type: "ping", ts: Date.now() });
    }
    return;
  }
  if (alarm?.name === ALARM_WX_KEEPALIVE) {
    runWeixinKeepAlive({ trigger: "alarm", forceRenew: false })
      .then(({ state, auth }) => {
        const wxAuth = recordWeixinAuth(auth);
        if (bridge.connected) {
          bridge.send({ type: "weixin_keepalive_status", requestId: "alarm", keepAlive: state });
          if (wxAuth) {
            bridge.send({ type: "auth_result", requestId: "wx_keepalive", platforms: { weixin: wxAuth } });
          }
        }
      })
      .catch(() => {});
  }
});

// Popup & internal control messages
chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  (async () => {
    if (msg?.type === "GET_STATE") {
      const [cfg, stored, weixinKeepAlive] = await Promise.all([
        loadConfig(),
        chrome.storage.local.get("recentPublishes"),
        getWeixinKeepAliveState(),
      ]);
      const recentPublishes = stored?.recentPublishes || [];
      if (!bridge.connected && !bridge.superseded) bridge.connect(false);
      return {
        ok: true,
        status: latestStatus,
        platforms: latestAuth,
        weixinKeepAlive,
        recentPublishes,
        config: { clientUrl: cfg.clientUrl, hasToken: Boolean(cfg.publishToken) },
      };
    }
    if (msg?.type === "SET_WX_KEEPALIVE") {
      const prev = await getWeixinKeepAliveState();
      let keepAlive = await updateWeixinKeepAliveConfig(msg);
      if (!prev.enabled && keepAlive.enabled) {
        const res = await runWeixinKeepAlive({ trigger: "manual", forceRenew: false });
        keepAlive = res.state;
        const wxAuth = recordWeixinAuth(res.auth);
        if (wxAuth && bridge.connected) {
          bridge.send({ type: "auth_result", requestId: "popup", platforms: { weixin: wxAuth } });
        }
      }
      await pushWeixinKeepAliveStatus(keepAlive, "popup");
      return { ok: true, weixinKeepAlive: keepAlive, platforms: latestAuth };
    }
    if (msg?.type === "TRIGGER_WX_KEEPALIVE") {
      const res = await runWeixinKeepAlive({
        trigger: "manual",
        forceRenew: msg.forceRenew !== false,
      });
      const wxAuth = recordWeixinAuth(res.auth);
      if (wxAuth && bridge.connected) {
        bridge.send({ type: "auth_result", requestId: "popup", platforms: { weixin: wxAuth } });
      }
      await pushWeixinKeepAliveStatus(res.state, "popup");
      return { ok: true, weixinKeepAlive: res.state, platforms: latestAuth };
    }
    if (msg?.type === "RECONNECT") {
      bridge.reconnect(true);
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
