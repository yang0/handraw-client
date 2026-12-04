// 小红书创作中心（creator.xiaohongshu.com）图文草稿箱适配器
// 通过真实标签页 + Content Script DataTransfer 注入，保留原生反爬签名，并自动点击「暂存离开」存入草稿箱 (#279).

import { hasCookies } from "../dnr.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const XHS_PUBLISH_URL = "https://creator.xiaohongshu.com/publish/publish?target=image";
const XHS_DRAFT_URL = "https://creator.xiaohongshu.com/new/note-manager?tab=draft";

export async function checkXiaohongshuAuth() {
  try {
    // Only check genuine authenticated session cookies (exclude guest fingerprint cookie `a1`) (#296).
    const ok = await hasCookies("xiaohongshu.com", [
      "web_session",
      "customer-sso-sid",
      "access-token-creator.xiaohongshu.com",
      "galaxy_creator_session_id",
    ]);
    return {
      platform: "xiaohongshu",
      isAuthenticated: ok,
      username: ok ? "小红书创作者（已登录）" : "",
      loginUrl: "https://creator.xiaohongshu.com/login",
    };
  } catch (err) {
    return {
      platform: "xiaohongshu",
      isAuthenticated: false,
      error: err?.message || "检测小红书登录态失败",
      loginUrl: "https://creator.xiaohongshu.com/login",
    };
  }
}

function waitForTabComplete(tabId, timeoutMs = 25000) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      chrome.tabs.onUpdated.removeListener(listener);
      reject(new Error("打开小红书创作中心超时"));
    }, timeoutMs);
    const listener = (id, info) => {
      if (id === tabId && info.status === "complete") {
        clearTimeout(timer);
        chrome.tabs.onUpdated.removeListener(listener);
        resolve();
      }
    };
    chrome.tabs.onUpdated.addListener(listener);
  });
}

function trimXhsTitle(raw) {
  const s = String(raw || "").trim().replace(/\s+/g, " ");
  return Array.from(s).slice(0, 20).join("");
}

function buildXhsBody(article, overrides) {
  let text = String(overrides?.content || article.plainText || article.markdown || "").trim();
  // Strip markdown image/heading markers if plainText wasn't pre-cleaned.
  text = text
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
  const tags = Array.isArray(overrides?.tags) ? overrides.tags : (Array.isArray(article.tags) ? article.tags : []);
  const tagLine = tags
    .map((t) => String(t || "").trim().replace(/^#+/, ""))
    .filter(Boolean)
    .slice(0, 8)
    .map((t) => `#${t}`)
    .join(" ");
  if (tagLine && !text.includes(tagLine)) {
    text = text ? `${text}\n\n${tagLine}` : tagLine;
  }
  return Array.from(text).slice(0, 980).join("");
}

export async function publishXiaohongshuDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在准备小红书图文素材…", 5);
  const mediaList = (Array.isArray(article.media) ? article.media : []).slice(0, 18);
  if (mediaList.length === 0) {
    throw new Error("小红书图文笔记至少需要 1 张图片");
  }

  const files = [];
  for (let i = 0; i < mediaList.length; i++) {
    const m = mediaList[i];
    reportProgress("running", `正在读取本地图片 ${i + 1}/${mediaList.length}…`, 8 + Math.round(((i + 1) / mediaList.length) * 32));
    const { blob, filename, mime } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    const dataUrl = await blobToDataUrl(blob);
    files.push({ dataUrl, filename, mime });
  }

  reportProgress("running", "正在打开小红书创作中心…", 45);
  const tab = await chrome.tabs.create({ url: XHS_PUBLISH_URL, active: true });
  await waitForTabComplete(tab.id, 25000);
  const tabInfo = await chrome.tabs.get(tab.id);
  if (/login/i.test(tabInfo.url || "")) {
    throw new Error("小红书创作中心未登录，请在新打开的页面扫码登录后重试");
  }

  reportProgress("running", "正在注入图片与文案并存入小红书草稿箱…", 60);
  await chrome.scripting.executeScript({
    target: { tabId: tab.id },
    files: ["content/xhs-composer.js"],
  });

  const payload = {
    title: trimXhsTitle(overrides?.title || article.title || "图文分享"),
    content: buildXhsBody(article, overrides),
    files,
    saveDraft: true,
  };

  const res = await chrome.tabs.sendMessage(tab.id, { type: "XHS_FILL_AND_SAVE_DRAFT", payload });
  if (!res?.ok) {
    throw new Error(res?.error || "小红书页面填充失败，请检查打开的创作中心标签页");
  }

  return {
    draftUrl: res.savedToDraft ? XHS_DRAFT_URL : (tabInfo.url || XHS_PUBLISH_URL),
    draftOnly: true,
    message: res.savedToDraft
      ? `已上传 ${files.length} 张图并存入小红书草稿箱`
      : `已上传 ${files.length} 张图并填好标题/正文（请在新标签页点击「暂存离开」或确认发布）`,
  };
}
