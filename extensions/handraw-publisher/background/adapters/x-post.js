// X (Twitter) 图文推文草稿适配器（≤4 张图）
// 打开 x.com/compose/post 注入多图与文案，并保存至 X 草稿箱（绝不自动公开发推）(#279).

import { hasXSessionCookies } from "./x-article.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const X_COMPOSE_URL = "https://x.com/compose/post";
const X_DRAFTS_URL = "https://x.com/compose/post/unsent/drafts";

function waitForTabComplete(tabId, timeoutMs = 25000) {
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
      finish(new Error("打开 X 发布页超时"));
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

export async function publishXPostDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在检查 X 登录态…", 5);
  if (!(await hasXSessionCookies())) {
    throw new Error("未登录 X，请先在浏览器打开 x.com 登录后重试");
  }

  const allMedia = Array.isArray(article.media) ? article.media : [];
  let chosen = allMedia.slice(0, 4);
  if (Array.isArray(overrides?.mediaIndices) && overrides.mediaIndices.length > 0) {
    const idxSet = new Set(overrides.mediaIndices.map(Number));
    chosen = allMedia.filter((m) => idxSet.has(m.idx)).slice(0, 4);
  }

  const files = [];
  for (let i = 0; i < chosen.length; i++) {
    const m = chosen[i];
    reportProgress("running", `正在读取本地图片 ${i + 1}/${chosen.length}…`, 10 + Math.round(((i + 1) / Math.max(1, chosen.length)) * 35));
    const { blob, filename, mime } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    const dataUrl = await blobToDataUrl(blob);
    files.push({ dataUrl, filename, mime });
  }

  reportProgress("running", "正在打开 X 发帖框并写入草稿…", 55);
  const tab = await chrome.tabs.create({ url: X_COMPOSE_URL, active: true });
  await waitForTabComplete(tab.id, 25000);
  const tabInfo = await chrome.tabs.get(tab.id);
  if (/\/i\/flow\/login|\/login/i.test(tabInfo.url || "")) {
    throw new Error("X 登录已失效，请在新标签页登录后重试");
  }

  await chrome.scripting.executeScript({
    target: { tabId: tab.id },
    files: ["content/x-composer.js"],
  });

  const res = await chrome.tabs.sendMessage(tab.id, {
    type: "X_POST_FILL_AND_SAVE_DRAFT",
    payload: {
      text: buildTweetText(article, overrides),
      files,
      saveDraft: true,
    },
  });
  if (!res?.ok) {
    throw new Error(res?.error || "X 发帖框注入失败，请检查打开的 X 标签页");
  }

  return {
    draftUrl: res.savedToDraft ? X_DRAFTS_URL : X_COMPOSE_URL,
    draftOnly: true,
    message: res.savedToDraft
      ? `已注入 ${files.length} 张图与文案并存入 X 草稿箱`
      : `已注入 ${files.length} 张图与文案（停留在 X 编辑框待你确认保存/发布）`,
  };
}
