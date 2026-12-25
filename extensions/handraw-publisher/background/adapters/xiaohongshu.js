// 小红书创作中心（creator.xiaohongshu.com）图文草稿箱适配器
// 通过真实标签页 + Content Script DataTransfer 注入，保留原生反爬签名，并自动点击「暂存离开」存入草稿箱 (#279).

import { hasCookies, fetchWithTimeout } from "../dnr.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const XHS_PUBLISH_URL = "https://creator.xiaohongshu.com/publish/publish?target=image";
const XHS_DRAFT_URL = "https://creator.xiaohongshu.com/new/note-manager?tab=draft";
const XHS_PLACEHOLDER_USERNAME = "小红书创作者（已登录）";

function pickHttpUrl(...vals) {
  for (const v of vals) {
    if (typeof v !== "string") continue;
    const s = v.trim();
    if (/^https?:\/\//i.test(s)) {
      return s.startsWith("http://") ? s.replace(/^http:\/\//i, "https://") : s;
    }
  }
  return "";
}

export function extractXhsIdentity(json) {
  if (!json || typeof json !== "object") return null;
  if (json.success === false || (typeof json.code === "number" && json.code !== 0)) return null;
  const d = json.data?.user_info || json.data?.userInfo || json.data || json;
  if (!d || typeof d !== "object" || d.guest === true) return null;
  const str = (v) => (typeof v === "string" || typeof v === "number" ? String(v).trim() : "");
  const userId = str(d.userId) || str(d.user_id) || str(d.userid);
  const username = str(d.nickname) || str(d.nickName) || str(d.userName) || str(d.user_name) || str(d.name);
  const handle = str(d.redId) || str(d.red_id) || str(d.redid);
  const avatar = pickHttpUrl(d.userAvatar, d.avatar, d.imageb, d.images);
  if (!userId && !username && !handle) return null;
  return { userId, username, handle, avatar };
}

export async function checkXiaohongshuAuth() {
  try {
    // Only check genuine authenticated session cookies (exclude guest fingerprint cookie `a1`) (#296).
    const ok = await hasCookies("xiaohongshu.com", [
      "web_session",
      "customer-sso-sid",
      "access-token-creator.xiaohongshu.com",
      "galaxy_creator_session_id",
    ]);
    if (!ok) {
      return {
        platform: "xiaohongshu",
        isAuthenticated: false,
        username: "",
        loginUrl: "https://creator.xiaohongshu.com/login",
      };
    }

    let username = XHS_PLACEHOLDER_USERNAME;
    let userId = "";
    let handle = "";
    let avatar = "";
    let profileUrl = "";

    for (const infoUrl of [
      "https://creator.xiaohongshu.com/api/galaxy/user/info",
      "https://edith.xiaohongshu.com/api/sns/web/v2/user/me",
    ]) {
      try {
        const resp = await fetchWithTimeout(infoUrl, { method: "GET", credentials: "include" }, 6000);
        if (!resp.ok) continue;
        const json = await resp.json().catch(() => null);
        const info = extractXhsIdentity(json);
        if (info) {
          if (username === XHS_PLACEHOLDER_USERNAME && info.username) username = info.username;
          if (!userId && info.userId) userId = info.userId;
          if (!handle && info.handle) handle = info.handle;
          if (!avatar && info.avatar) avatar = info.avatar;
          if (userId) profileUrl = `https://www.xiaohongshu.com/user/profile/${userId}`;
          if (username !== XHS_PLACEHOLDER_USERNAME && userId) break;
        }
      } catch {
        // Cookie auth remains valid even if user info endpoints fail or time out.
      }
    }

    return {
      platform: "xiaohongshu",
      isAuthenticated: true,
      username,
      userId,
      handle,
      avatar,
      profileUrl,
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
