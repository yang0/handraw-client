// X (Twitter) 图文推文适配器（≤4 张图）(#279, #912)
// 默认保持 draft-only（仅注入图文并保存至 X 草稿箱，绝不自动公开发推）。
// 仅当 overrides.publishMode === "publish" 时启用实发模式，并支持 replyToTweetId / replyToUrl、
// CreateTweet 响应/Toast 捕获 tweetId+url、uncertain 防重发护栏及 backgroundTab/autoCloseTab。

import { hasXSessionCookies, normalizeImageForX } from "./x-article.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const X_COMPOSE_URL = "https://x.com/compose/post";
const X_DRAFTS_URL = "https://x.com/compose/post/unsent/drafts";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function waitForTabComplete(tabId, timeoutMs = 30000) {
  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(listener);
      if (err) reject(err);
      else resolve();
    };
    const timer = setTimeout(() => {
      finish(new Error("打开 X 页面超时"));
    }, timeoutMs);
    const listener = (id, info) => {
      if (id === tabId && info.status === "complete") {
        finish(null);
      }
    };
    chrome.tabs.onUpdated.addListener(listener);
    chrome.tabs.get(tabId).then((t) => {
      if (t?.status === "complete") finish(null);
    }).catch(() => {});
  });
}

function buildTweetText(article, overrides) {
  if (overrides?.text && String(overrides.text).trim()) {
    return String(overrides.text).trim();
  }
  const title = String(article.title || "").trim();
  let body = String(article.plainText || article.summary || article.markdown || "").trim();
  body = body
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
  const tags = Array.isArray(article.tags)
    ? article.tags.map((t) => `#${String(t).replace(/^#+/, "").trim()}`).filter((t) => t.length > 1).slice(0, 4).join(" ")
    : "";
  const combined = [title, body.slice(0, 220), tags].filter(Boolean).join("\n\n");
  return combined.slice(0, 2000);
}

function parseReplyTarget(overrides) {
  let replyToTweetId = String(overrides?.replyToTweetId || "").trim();
  let replyToUrl = String(overrides?.replyToUrl || "").trim();
  if (replyToUrl) {
    const m = replyToUrl.match(/^https?:\/\/(?:www\.|mobile\.)?(?:x|twitter)\.com\/[^/\s]+\/status\/(\d{5,25})(?:[/?#].*)?$/i);
    if (!m) {
      throw new Error(`无效的 replyToUrl：${replyToUrl}`);
    }
    if (!replyToTweetId) replyToTweetId = m[1];
    else if (replyToTweetId !== m[1]) {
      throw new Error(`replyToTweetId (${replyToTweetId}) 与 replyToUrl (${m[1]}) 不一致`);
    }
  }
  if (replyToTweetId && !/^\d{5,25}$/.test(replyToTweetId)) {
    throw new Error(`无效的 replyToTweetId：${replyToTweetId}`);
  }
  const isReply = Boolean(replyToTweetId);
  const targetUrl = isReply ? (replyToUrl || `https://x.com/i/status/${replyToTweetId}`) : X_COMPOSE_URL;
  return { replyToTweetId, replyToUrl: isReply ? targetUrl : "", isReply, targetUrl };
}

function parsePublishMode(overrides) {
  const raw = String(overrides?.publishMode || "draft").trim().toLowerCase();
  if (!raw || raw === "draft") return "draft";
  if (raw === "publish") return "publish";
  throw new Error(`不支持的 publishMode：${raw}（仅支持 "draft" 或 "publish"）`);
}

async function execMain(tabId, func, args = []) {
  const results = await chrome.scripting.executeScript({
    target: { tabId },
    world: "MAIN",
    func,
    args,
  });
  return results?.[0]?.result;
}

// Installed in MAIN world strictly when publishMode === "publish" to capture
// GraphQL CreateTweet response rest_id + screen_name (or explicit API error).
function installCreateTweetHook(replyToTweetId, runSeq) {
  const state = {
    seq: runSeq,
    startedAt: Date.now(),
    replyToTweetId: String(replyToTweetId || ""),
    result: null,
    error: null,
  };
  window.__handrawCreateTweetState = state;

  const parseCreateTweetJson = (json, httpStatus) => {
    const cur = window.__handrawCreateTweetState;
    if (!cur || cur.seq !== runSeq) return;
    try {
      const rawRes = json?.data?.create_tweet?.tweet_results?.result;
      const tweetObj = rawRes?.tweet || rawRes || null;
      const restId = String(tweetObj?.rest_id || tweetObj?.legacy?.id_str || "").trim();
      if (restId && /^\d{5,25}$/.test(restId) && restId !== cur.replyToTweetId) {
        const userRes = tweetObj?.core?.user_results?.result || null;
        const screenName = String(
          userRes?.core?.screen_name ||
          userRes?.legacy?.screen_name ||
          ""
        ).trim().replace(/^@+/, "");
        const url = screenName
          ? `https://x.com/${screenName}/status/${restId}`
          : `https://x.com/i/status/${restId}`;
        cur.result = { tweetId: restId, screenName, url, capturedVia: "network" };
        window.postMessage({ source: "handraw-x-hook", kind: "create_tweet_result", seq: runSeq, ...cur.result }, "*");
        return;
      }
      if (Array.isArray(json?.errors) && json.errors.length > 0) {
        const firstErr = json.errors[0];
        const msg = String(firstErr?.message || firstErr?.code || "CreateTweet API returned an error");
        cur.error = msg;
        window.postMessage({ source: "handraw-x-hook", kind: "create_tweet_error", seq: runSeq, error: msg }, "*");
        return;
      }
      if (typeof httpStatus === "number" && httpStatus >= 400) {
        const msg = `CreateTweet HTTP ${httpStatus}`;
        cur.error = msg;
        window.postMessage({ source: "handraw-x-hook", kind: "create_tweet_error", seq: runSeq, error: msg }, "*");
      }
    } catch {
      // ignore malformed JSON
    }
  };

  const isCreateTweetUrl = (u) => {
    const s = String(u || "");
    return /\/graphql\/[^/]+\/CreateTweet\b/i.test(s) || /\/CreateTweet(?:\?|$)/i.test(s);
  };

  if (window.__handrawCreateTweetHooked) return true;
  window.__handrawCreateTweetHooked = true;

  if (typeof window.fetch === "function") {
    const origFetch = window.fetch;
    window.fetch = function (...args) {
      const req = args[0];
      const init = args[1] || {};
      const url = typeof req === "string" ? req : (req?.url || "");
      const method = String(init?.method || (typeof req === "object" ? req?.method : "") || "GET").toUpperCase();
      const promise = origFetch.apply(this, args);
      if (method === "POST" && isCreateTweetUrl(url)) {
        promise
          .then((resp) => {
            try {
              const cloned = resp.clone();
              cloned.json()
                .then((j) => parseCreateTweetJson(j, resp.status))
                .catch(() => {
                  if (resp.status >= 400) parseCreateTweetJson(null, resp.status);
                });
            } catch {}
          })
          .catch(() => {});
      }
      return promise;
    };
  }

  if (typeof XMLHttpRequest !== "undefined" && XMLHttpRequest.prototype) {
    const origOpen = XMLHttpRequest.prototype.open;
    const origSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.open = function (method, url, ...rest) {
      this.__handrawMethod = String(method || "GET").toUpperCase();
      this.__handrawUrl = String(url || "");
      return origOpen.call(this, method, url, ...rest);
    };
    XMLHttpRequest.prototype.send = function (...args) {
      if (this.__handrawMethod === "POST" && isCreateTweetUrl(this.__handrawUrl)) {
        this.addEventListener("load", () => {
          try {
            const text = typeof this.responseText === "string" ? this.responseText : "";
            const json = text ? JSON.parse(text) : null;
            parseCreateTweetJson(json, this.status);
          } catch {
            if (this.status >= 400) parseCreateTweetJson(null, this.status);
          }
        });
      }
      return origSend.apply(this, args);
    };
  }
  return true;
}

export async function publishXPostDraft(jobId, article, overrides, reportProgress) {
  const publishMode = parsePublishMode(overrides);
  const isPublish = publishMode === "publish";
  const { replyToTweetId, isReply, targetUrl } = parseReplyTarget(overrides);
  const backgroundTab = Boolean(overrides?.backgroundTab);
  const autoCloseTab = Boolean(overrides?.autoCloseTab);

  const report = (status, message, progress, extra = {}) =>
    reportProgress(status, message, progress, {
      mode: publishMode,
      draftOnly: !isPublish,
      ...(replyToTweetId ? { replyToTweetId } : {}),
      ...extra,
    });

  report("running", "正在检查 X 登录态…", 5);
  if (!(await hasXSessionCookies())) {
    throw new Error("未登录 X，请先在浏览器打开 x.com 登录后重试");
  }

  const tweetText = buildTweetText(article, overrides);
  const allMedia = Array.isArray(article.media) ? article.media : [];
  let chosen = allMedia.slice(0, 4);
  if (Array.isArray(overrides?.mediaIndices) && overrides.mediaIndices.length > 0) {
    const idxSet = new Set(overrides.mediaIndices.map(Number));
    chosen = allMedia.filter((m) => idxSet.has(m.idx)).slice(0, 4);
  }
  if (!tweetText && chosen.length === 0) {
    throw new Error("X 推文内容与配图不能同时为空");
  }

  const files = [];
  for (let i = 0; i < chosen.length; i++) {
    const m = chosen[i];
    report(
      "running",
      `正在准备本地图片 ${i + 1}/${chosen.length}…`,
      10 + Math.round(((i + 1) / Math.max(1, chosen.length)) * 30)
    );
    const { blob: rawBlob, filename: rawName, mime: rawMime } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    const norm = await normalizeImageForX(rawBlob, rawName || `image_${i}.png`);
    const dataUrl = await blobToDataUrl(norm.blob);
    files.push({ dataUrl, filename: norm.filename, mime: norm.mime || rawMime || "image/png" });
  }

  report(
    "running",
    isReply
      ? `正在打开 X 原推文页面准备${isPublish ? "发布回复" : "回复草稿"}…`
      : `正在打开 X 发帖框准备${isPublish ? "发布推文" : "写入草稿"}…`,
    45
  );

  let prevActiveTabId = null;
  if (backgroundTab) {
    try {
      const [activeTab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true });
      if (activeTab?.id) prevActiveTabId = activeTab.id;
    } catch {}
  }

  const tab = await chrome.tabs.create({ url: targetUrl, active: !backgroundTab });
  let brieflyActivated = false;
  let confirmedComplete = false;

  const restoreFocusIfNeeded = async () => {
    if (backgroundTab && brieflyActivated && prevActiveTabId && prevActiveTabId !== tab.id) {
      await chrome.tabs.update(prevActiveTabId, { active: true }).catch(() => {});
      brieflyActivated = false;
    }
  };

  try {
    await waitForTabComplete(tab.id, 30000);
    await sleep(isReply ? 1200 : 500);

    const tabInfo = await chrome.tabs.get(tab.id);
    if (/\/i\/flow\/login|\/login/i.test(tabInfo.url || "")) {
      throw new Error("X 登录已失效，请在新标签页登录后重试");
    }

    const runSeq = Date.now();
    if (isPublish) {
      await execMain(tab.id, installCreateTweetHook, [replyToTweetId, runSeq]).catch(() => {});
    }

    await chrome.scripting.executeScript({
      target: { tabId: tab.id },
      files: ["content/x-composer.js"],
    });

    report("running", "正在填入推文文案与图片…", 60);
    const preparePayload = {
      text: tweetText,
      files,
      publishMode,
      isReply,
      replyToTweetId,
      backgroundTab,
    };

    let prepRes = await chrome.tabs.sendMessage(tab.id, {
      type: "X_POST_PREPARE",
      payload: preparePayload,
    });

    // If a background tab could not accept text/focus due to Chrome throttling or Draft.js focus guards,
    // briefly activate it, complete preparation, and restore the user's previous tab right after.
    if (!prepRes?.ok && prepRes?.needsFocus && backgroundTab) {
      await chrome.tabs.update(tab.id, { active: true }).catch(() => {});
      brieflyActivated = true;
      await sleep(300);
      prepRes = await chrome.tabs.sendMessage(tab.id, {
        type: "X_POST_PREPARE",
        payload: { ...preparePayload, backgroundTab: false },
      });
    }

    if (!prepRes?.ok) {
      throw new Error(prepRes?.error || "X 发帖框注入失败，请检查打开的 X 标签页");
    }

    if (!isPublish) {
      report("running", "正在保存至 X 草稿箱…", 82);
      const draftRes = await chrome.tabs.sendMessage(tab.id, {
        type: "X_POST_SAVE_DRAFT",
        payload: {
          saveDraft: true,
          isReply,
          usingDialog: Boolean(prepRes.usingDialog),
        },
      });
      if (!draftRes?.ok) {
        throw new Error(draftRes?.error || "保存 X 草稿失败，请检查打开的 X 标签页");
      }
      const savedToDraft = Boolean(draftRes.savedToDraft);
      const draftUrl = savedToDraft ? X_DRAFTS_URL : (tabInfo.url || targetUrl);
      confirmedComplete = savedToDraft;
      return {
        status: "done",
        state: "draft_saved",
        mode: "draft",
        draftOnly: true,
        tweetId: "",
        url: draftUrl,
        draftUrl,
        replyToTweetId,
        message: savedToDraft
          ? `已注入 ${files.length} 张图与文案并存入 X 草稿箱`
          : `已注入 ${files.length} 张图与文案（停留在 X 编辑框待你确认保存/发布）`,
      };
    }

    // Opt-in live publish mode (publishMode === "publish").
    // Emit >=75 progress BEFORE clicking submit so backend disconnect-failover marks uncertain if WS drops.
    report("running", isReply ? "正在提交发布 X 回复…" : "正在提交发布 X 推文…", 80);

    const submitRes = await chrome.tabs.sendMessage(tab.id, {
      type: "X_POST_SUBMIT",
      payload: {
        publishMode: "publish",
        isReply,
        replyToTweetId,
        usingDialog: Boolean(prepRes.usingDialog),
        runSeq,
        confirmTimeoutMs: 25000,
      },
    });

    if (submitRes?.ok && submitRes?.tweetId) {
      const finalUrl = submitRes.url || `https://x.com/i/status/${submitRes.tweetId}`;
      confirmedComplete = true;
      return {
        status: "done",
        state: "published",
        mode: "publish",
        draftOnly: false,
        tweetId: String(submitRes.tweetId),
        url: finalUrl,
        postUrl: finalUrl,
        replyToTweetId,
        message: isReply
          ? `已发布 X 回复（${submitRes.tweetId}）`
          : `已发布 X 推文（${submitRes.tweetId}）`,
      };
    }

    // Double-check MAIN-world CreateTweet hook before concluding error/uncertain.
    const hookState = await execMain(tab.id, () => window.__handrawCreateTweetState || null).catch(() => null);
    if (hookState?.seq === runSeq && hookState?.result?.tweetId) {
      const tid = String(hookState.result.tweetId);
      const finalUrl = hookState.result.url || `https://x.com/i/status/${tid}`;
      confirmedComplete = true;
      return {
        status: "done",
        state: "published",
        mode: "publish",
        draftOnly: false,
        tweetId: tid,
        url: finalUrl,
        postUrl: finalUrl,
        replyToTweetId,
        message: isReply ? `已发布 X 回复（${tid}）` : `已发布 X 推文（${tid}）`,
      };
    }

    // Explicit API rejection before or on CreateTweet (no tweet created) -> clean error.
    if (hookState?.seq === runSeq && hookState?.error) {
      throw new Error(`X 发布接口返回错误：${hookState.error}`);
    }

    if (submitRes?.submittedClicked || submitRes?.uncertain) {
      // NEVER retry blindly after submit button was clicked!
      return {
        status: "uncertain",
        state: "uncertain",
        mode: "publish",
        draftOnly: false,
        tweetId: "",
        url: "",
        postUrl: "",
        replyToTweetId,
        progress: 90,
        message: "已点击发布但确认超时（状态不确定，请人工核对）",
        error:
          submitRes?.error ||
          "已点击发布按钮但确认超时，推文可能已发出；为防止重复发推已标记为 uncertain，请勿自动重试并人工核对 X 主页",
      };
    }

    throw new Error(submitRes?.error || "X 推文提交失败（未点击发布按钮）");
  } finally {
    await restoreFocusIfNeeded();
    if (autoCloseTab && confirmedComplete) {
      await sleep(600);
      await chrome.tabs.remove(tab.id).catch(() => {});
    }
  }
}
