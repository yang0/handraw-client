// 抖音创作者中心（creator.douyin.com）图文填充适配器 (#963)
// 通过真实标签页 + Content Script DataTransfer 注入图片与文案，保留 /post/image 编辑页供人工核对。
// 绝不点击「发布」按钮，绝不触碰任何验证码/风控 iframe。

import { fetchWithTimeout } from "../dnr.js";
import { fetchJobMedia, blobToDataUrl } from "../bridge.js";

const DOUYIN_CREATOR_URL = "https://creator.douyin.com/";
const DOUYIN_USER_INFO_URL = "https://creator.douyin.com/web/api/media/user/info/";
const DOUYIN_UPLOAD_URL =
  "https://creator.douyin.com/creator-micro/content/upload?default-tab=3&enter_from=dou_web";
const DOUYIN_PLACEHOLDER_USERNAME = "抖音创作者（已登录）";

const DOUYIN_MAX_IMAGES = 35;
const DOUYIN_MAX_FILE_BYTES = 50 * 1024 * 1024;
const DOUYIN_MAX_TITLE_CHARS = 20;
const DOUYIN_MAX_BODY_CHARS = 1000;
const DOUYIN_MAX_TAGS = 10;

function pickHttpUrl(...vals) {
  for (const v of vals) {
    if (typeof v === "string") {
      const s = v.trim();
      if (/^https?:\/\//i.test(s)) {
        return s.startsWith("http://") ? s.replace(/^http:\/\//i, "https://") : s;
      }
      continue;
    }
    if (v && typeof v === "object" && Array.isArray(v.url_list)) {
      const nested = pickHttpUrl(...v.url_list);
      if (nested) return nested;
    }
  }
  return "";
}

function isGifMedia(filename, mime) {
  const lowerMime = String(mime || "").trim().toLowerCase();
  const lowerName = String(filename || "").trim().toLowerCase();
  return lowerMime === "image/gif" || lowerMime.endsWith("/gif") || /\.gif(?:$|\?)/.test(lowerName);
}

function isLoginUrl(url) {
  return /\/login(?:$|[/?#])|passport\.|\/signin(?:$|[/?#])/i.test(String(url || ""));
}

export function extractDouyinIdentity(json) {
  if (!json || typeof json !== "object") return null;
  if (json.status_code !== 0) return null;
  const user = json.user;
  if (!user || typeof user !== "object") return null;
  const str = (v) => (typeof v === "string" || typeof v === "number" ? String(v).trim() : "");
  const userId = str(user.uid);
  if (!userId) return null;
  const username = str(user.nickname) || str(user.nick_name) || DOUYIN_PLACEHOLDER_USERNAME;
  const handle = str(user.unique_id) || str(user.short_id);
  const avatar = pickHttpUrl(
    user.avatar_thumb,
    user.avatar_medium,
    user.avatar_larger,
    user.avatar_url,
    user.avatar
  );
  return { userId, username, handle, avatar };
}

export async function checkDouyinAuth() {
  try {
    const resp = await fetchWithTimeout(
      DOUYIN_USER_INFO_URL,
      { method: "GET", credentials: "include" },
      8000
    );
    if (!resp.ok) {
      return {
        platform: "douyin",
        isAuthenticated: false,
        username: "",
        loginUrl: DOUYIN_CREATOR_URL,
      };
    }
    const json = await resp.json().catch(() => null);
    const info = extractDouyinIdentity(json);
    if (!info) {
      return {
        platform: "douyin",
        isAuthenticated: false,
        username: "",
        loginUrl: DOUYIN_CREATOR_URL,
      };
    }
    return {
      platform: "douyin",
      isAuthenticated: true,
      username: info.username,
      userId: info.userId,
      handle: info.handle,
      avatar: info.avatar,
      profileUrl: DOUYIN_CREATOR_URL,
      loginUrl: DOUYIN_CREATOR_URL,
    };
  } catch (err) {
    return {
      platform: "douyin",
      isAuthenticated: false,
      username: "",
      error: err?.message || "检测抖音登录态失败",
      loginUrl: DOUYIN_CREATOR_URL,
    };
  }
}

function waitForTabComplete(tabId, timeoutMs = 25000) {
  return new Promise((resolve, reject) => {
    let settled = false;
    const cleanup = () => {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
    };
    const done = (fn, arg) => {
      if (settled) return;
      settled = true;
      cleanup();
      fn(arg);
    };
    const timer = setTimeout(() => {
      done(reject, new Error("打开抖音创作者中心超时"));
    }, timeoutMs);
    const onUpdated = (id, info) => {
      if (id === tabId && info.status === "complete") {
        done(resolve);
      }
    };
    const onRemoved = (id) => {
      if (id === tabId) {
        done(reject, new Error("抖音创作者中心标签页已被关闭"));
      }
    };
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);
    chrome.tabs.get(tabId)
      .then((tab) => {
        if (tab?.status === "complete") done(resolve);
      })
      .catch(() => {});
  });
}

function trimDouyinTitle(raw) {
  const s = String(raw || "").trim().replace(/\s+/g, " ");
  return Array.from(s).slice(0, DOUYIN_MAX_TITLE_CHARS).join("");
}

function stripMarkdownForDouyin(raw) {
  return String(raw || "")
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/```[^\n]*\n?/g, "")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/^>\s?/gm, "")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/\*([^*\n]+)\*/g, "$1")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function normalizeDouyinTags(article, overrides) {
  const rawTags = Array.isArray(overrides?.tags)
    ? overrides.tags
    : (Array.isArray(article.tags) ? article.tags : []);
  const seen = new Set();
  const out = [];
  for (const t of rawTags) {
    const clean = String(t || "").trim().replace(/^#+/, "").replace(/\s+/g, "");
    if (!clean) continue;
    const key = clean.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(`#${clean}`);
    if (out.length >= DOUYIN_MAX_TAGS) break;
  }
  return out;
}

function buildDouyinBody(article, overrides) {
  let text = stripMarkdownForDouyin(overrides?.content || article.plainText || article.markdown || "");
  const tags = normalizeDouyinTags(article, overrides);
  const missingTags = tags.filter((tag) => !text.includes(tag));
  const tagLine = missingTags.join(" ");

  if (tagLine) {
    const tagChars = Array.from(tagLine);
    const sep = text ? "\n\n" : "";
    const budget = DOUYIN_MAX_BODY_CHARS - tagChars.length - sep.length;
    if (budget > 0) {
      const bodyChars = Array.from(text).slice(0, budget).join("").trimEnd();
      text = bodyChars ? `${bodyChars}\n\n${tagLine}` : tagLine;
    } else if (!text) {
      text = tagChars.slice(0, DOUYIN_MAX_BODY_CHARS).join("");
    }
  }
  return {
    content: Array.from(text).slice(0, DOUYIN_MAX_BODY_CHARS).join(""),
    tags,
  };
}

export async function publishDouyinDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在准备抖音图文素材…", 5);
  const rawMedia = Array.isArray(article.media) ? article.media : [];
  if (rawMedia.length === 0) {
    throw new Error("抖音图文作品至少需要 1 张图片");
  }

  let skippedGifCount = 0;
  let skippedOversizeCount = 0;
  const candidateMedia = [];
  for (const m of rawMedia) {
    if (isGifMedia(m?.filename, m?.mime)) {
      skippedGifCount++;
      continue;
    }
    candidateMedia.push(m);
    if (candidateMedia.length >= DOUYIN_MAX_IMAGES) break;
  }

  if (candidateMedia.length === 0) {
    throw new Error("抖音图文不支持 GIF 格式，请提供 JPG / PNG / WebP 等静态图片");
  }

  const files = [];
  for (let i = 0; i < candidateMedia.length; i++) {
    const m = candidateMedia[i];
    reportProgress(
      "running",
      `正在读取本地图片 ${i + 1}/${candidateMedia.length}…`,
      8 + Math.round(((i + 1) / candidateMedia.length) * 32)
    );
    const { blob, filename, mime } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
    if (isGifMedia(filename, mime)) {
      skippedGifCount++;
      continue;
    }
    if (blob.size > DOUYIN_MAX_FILE_BYTES) {
      skippedOversizeCount++;
      continue;
    }
    const dataUrl = await blobToDataUrl(blob);
    files.push({ dataUrl, filename, mime });
  }

  if (files.length === 0) {
    const reasons = [];
    if (skippedGifCount > 0) reasons.push(`跳过 ${skippedGifCount} 张不支持的 GIF`);
    if (skippedOversizeCount > 0) reasons.push(`跳过 ${skippedOversizeCount} 张超过 50MB 的图片`);
    throw new Error(`没有可上传到抖音图文的有效图片${reasons.length ? `（${reasons.join("，")}）` : ""}`);
  }

  const skipNotes = [];
  if (skippedGifCount > 0) skipNotes.push(`已跳过 ${skippedGifCount} 张不支持的 GIF`);
  if (skippedOversizeCount > 0) skipNotes.push(`已跳过 ${skippedOversizeCount} 张超过 50MB 的图片`);
  if (skipNotes.length > 0) {
    reportProgress("running", `${skipNotes.join("，")}，准备上传 ${files.length} 张图片…`, 42);
  }

  reportProgress("running", "正在打开抖音创作者中心…", 45);
  const tab = await chrome.tabs.create({ url: DOUYIN_UPLOAD_URL, active: true });
  await waitForTabComplete(tab.id, 25000);
  const tabInfo = await chrome.tabs.get(tab.id);
  if (isLoginUrl(tabInfo.url)) {
    throw new Error(`抖音创作者中心未登录，请前往 ${DOUYIN_CREATOR_URL} 登录后重试`);
  }

  reportProgress("running", "正在注入图片并填写标题与正文…", 60);
  await chrome.scripting.executeScript({
    target: { tabId: tab.id },
    files: ["content/douyin-composer.js"],
  });

  const { content, tags } = buildDouyinBody(article, overrides);
  const payload = {
    title: trimDouyinTitle(overrides?.title || article.title || ""),
    content,
    tags,
    files,
    saveDraft: false,
  };

  const res = await chrome.tabs.sendMessage(tab.id, { type: "DOUYIN_FILL_AND_SAVE_DRAFT", payload });
  if (!res?.ok) {
    throw new Error(res?.error || "抖音图文页面填充失败，请检查打开的创作者中心标签页");
  }

  const finalTabInfo = await chrome.tabs.get(tab.id).catch(() => tabInfo);
  const draftUrl = res.url || finalTabInfo?.url || DOUYIN_UPLOAD_URL;
  const suffix = skipNotes.length > 0 ? `（${skipNotes.join("，")}）` : "";

  return {
    draftUrl,
    draftOnly: true,
    message: `已上传 ${files.length} 张图片并填入标题与正文，请在打开的抖音创作者页核对话题与封面后手动点击「发布」或「暂存离开」${suffix}`,
  };
}
