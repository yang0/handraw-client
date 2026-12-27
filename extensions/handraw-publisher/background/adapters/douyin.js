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
// 12 MiB of base64 chars (multiple of 4 => 9 MiB raw) stays well under Chrome's 64 MiB sendMessage IPC limit.
const DOUYIN_IPC_CHUNK_B64_CHARS = 12 * 1024 * 1024;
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

function isExplicitLoginUrl(url) {
  return /\/login(?:$|[/?#])|passport\.|\/signin(?:$|[/?#])/i.test(String(url || ""));
}

function isRootCreatorUrl(url) {
  try {
    const u = new URL(String(url || ""));
    return u.hostname === "creator.douyin.com" && (u.pathname === "" || u.pathname === "/");
  } catch {
    return false;
  }
}

function isLoginUrl(url) {
  return isExplicitLoginUrl(url) || isRootCreatorUrl(url);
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
    .replace(/\r\n?/g, "\n")
    .replace(/```[\s\S]*?```/g, "")
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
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
    } else {
      // Reserve space for as many missing hashtags as fit cleanly within 1000 chars.
      const keptTags = [];
      let used = 0;
      for (const tag of missingTags) {
        const len = Array.from(tag).length + (keptTags.length ? 1 : 0);
        if (used + len > DOUYIN_MAX_BODY_CHARS - 2) break;
        keptTags.push(tag);
        used += len;
      }
      if (keptTags.length > 0) {
        const keptLine = keptTags.join(" ");
        const keepBudget = DOUYIN_MAX_BODY_CHARS - Array.from(keptLine).length - 2;
        const bodyChars = keepBudget > 0 ? Array.from(text).slice(0, keepBudget).join("").trimEnd() : "";
        text = bodyChars ? `${bodyChars}\n\n${keptLine}` : keptLine;
      }
    }
  }
  return {
    content: Array.from(text).slice(0, DOUYIN_MAX_BODY_CHARS).join(""),
    tags,
  };
}

function splitDataUrlBase64(dataUrl, fallbackMime) {
  const raw = String(dataUrl || "");
  const commaIdx = raw.indexOf(",");
  if (commaIdx === -1) {
    return { mime: fallbackMime || "image/png", base64: raw };
  }
  const header = raw.slice(0, commaIdx);
  const detectedMime = (header.match(/data:([^;]+);/i) || [])[1] || fallbackMime || "image/png";
  return { mime: detectedMime, base64: raw.slice(commaIdx + 1) };
}

async function sendFileToComposer(tabId, sessionId, fileId, filename, mime, size, base64) {
  const totalLen = base64.length;
  if (totalLen <= DOUYIN_IPC_CHUNK_B64_CHARS) {
    const res = await chrome.tabs.sendMessage(tabId, {
      type: "DOUYIN_UPLOAD_FILE",
      sessionId,
      fileId,
      filename,
      mime,
      size,
      data: base64,
      chunkIndex: 0,
      totalChunks: 1,
      done: true,
    });
    if (!res?.ok) {
      throw new Error(res?.error || `发送图片「${filename}」到抖音编辑页失败`);
    }
    return;
  }

  const totalChunks = Math.ceil(totalLen / DOUYIN_IPC_CHUNK_B64_CHARS);
  for (let chunkIndex = 0; chunkIndex < totalChunks; chunkIndex++) {
    const start = chunkIndex * DOUYIN_IPC_CHUNK_B64_CHARS;
    const end = Math.min(totalLen, start + DOUYIN_IPC_CHUNK_B64_CHARS);
    const res = await chrome.tabs.sendMessage(tabId, {
      type: "DOUYIN_UPLOAD_FILE",
      sessionId,
      fileId,
      filename,
      mime,
      size,
      data: base64.slice(start, end),
      chunkIndex,
      totalChunks,
      done: chunkIndex === totalChunks - 1,
    });
    if (!res?.ok) {
      throw new Error(res?.error || `分片发送图片「${filename}」到抖音编辑页失败`);
    }
  }
}

export async function publishDouyinDraft(jobId, article, overrides, reportProgress) {
  reportProgress("running", "正在检查抖音图文素材与登录态…", 5);
  const rawMedia = Array.isArray(article.media) ? article.media : [];
  if (rawMedia.length === 0) {
    throw new Error("抖音图文作品至少需要 1 张图片");
  }

  // Fast pre-check before auth/tab open: fail immediately if every entry is already known to be GIF.
  const nonMetaGifCount = rawMedia.filter((m) => !isGifMedia(m?.filename, m?.mime)).length;
  if (nonMetaGifCount === 0) {
    throw new Error("抖音图文不支持 GIF 格式，请提供 JPG / PNG / WebP 等静态图片");
  }

  // Check login state BEFORE reading or base64-encoding up to 35 images.
  const auth = await checkDouyinAuth();
  if (!auth?.isAuthenticated) {
    throw new Error(`抖音创作者中心未登录，请前往 ${DOUYIN_CREATOR_URL} 登录后重试`);
  }

  reportProgress("running", "正在打开抖音创作者中心…", 15);
  const tab = await chrome.tabs.create({ url: DOUYIN_UPLOAD_URL, active: true });
  await waitForTabComplete(tab.id, 25000);
  const tabInfo = await chrome.tabs.get(tab.id);
  if (isExplicitLoginUrl(tabInfo.url)) {
    throw new Error(`抖音创作者中心未登录，请前往 ${DOUYIN_CREATOR_URL} 登录后重试`);
  }
  if (isRootCreatorUrl(tabInfo.url)) {
    // Re-check auth when redirected to root creator.douyin.com/ and let composer also inspect DOM.
    const liveAuth = await checkDouyinAuth();
    if (!liveAuth?.isAuthenticated) {
      throw new Error(`抖音创作者中心未登录，请前往 ${DOUYIN_CREATOR_URL} 登录后重试`);
    }
  }

  await chrome.scripting.executeScript({
    target: { tabId: tab.id },
    files: ["content/douyin-composer.js"],
  });

  const sessionId = `dy_${jobId || "job"}_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
  const beginRes = await chrome.tabs.sendMessage(tab.id, {
    type: "DOUYIN_UPLOAD_BEGIN",
    sessionId,
    maxFiles: DOUYIN_MAX_IMAGES,
    maxFileBytes: DOUYIN_MAX_FILE_BYTES,
  });
  if (!beginRes?.ok) {
    throw new Error(beginRes?.error || "初始化抖音图文上传会话失败，请检查打开的创作者中心标签页");
  }

  let fillSent = false;
  let stagedCount = 0;
  let skippedGifCount = 0;
  let skippedOversizeCount = 0;
  let truncatedCount = 0;

  try {
    // Stream one image at a time (and chunk large files) to stay under Chrome's 64 MiB IPC limit
    // and backfill from item #36+ when runtime GIF or oversize checks skip earlier entries.
    const totalCandidates = rawMedia.length;
    for (let i = 0; i < totalCandidates; i++) {
      const m = rawMedia[i];
      if (isGifMedia(m?.filename, m?.mime)) {
        skippedGifCount++;
        continue;
      }
      if (stagedCount >= DOUYIN_MAX_IMAGES) {
        truncatedCount++;
        continue;
      }
      const progress = 20 + Math.round(((i + 1) / totalCandidates) * 40);
      reportProgress(
        "running",
        `正在准备并发送第 ${stagedCount + 1} 张图片（${i + 1}/${totalCandidates}）…`,
        progress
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
      const { mime: resolvedMime, base64 } = splitDataUrlBase64(dataUrl, mime);
      await sendFileToComposer(
        tab.id,
        sessionId,
        `f_${i}_${m.idx}`,
        filename,
        resolvedMime,
        blob.size,
        base64
      );
      stagedCount++;
    }

    if (stagedCount === 0) {
      const reasons = [];
      if (skippedGifCount > 0) reasons.push(`跳过 ${skippedGifCount} 张不支持的 GIF`);
      if (skippedOversizeCount > 0) reasons.push(`跳过 ${skippedOversizeCount} 张超过 50MB 的图片`);
      throw new Error(`没有可上传到抖音图文的有效图片${reasons.length ? `（${reasons.join("，")}）` : ""}`);
    }

    const skipNotes = [];
    if (skippedGifCount > 0) skipNotes.push(`已跳过 ${skippedGifCount} 张不支持的 GIF`);
    if (skippedOversizeCount > 0) skipNotes.push(`已跳过 ${skippedOversizeCount} 张超过 50MB 的图片`);
    if (truncatedCount > 0) skipNotes.push(`已忽略超出 35 张上限的 ${truncatedCount} 张图片`);
    if (skipNotes.length > 0) {
      reportProgress("running", `${skipNotes.join("，")}，准备注入 ${stagedCount} 张图片…`, 62);
    }

    reportProgress("running", "正在注入图片、等待上传完成并填写标题与正文…", 65);
    const { content, tags } = buildDouyinBody(article, overrides);
    const payload = {
      sessionId,
      title: trimDouyinTitle(overrides?.title || article.title || ""),
      content,
      tags,
      expectedCount: stagedCount,
      saveDraft: false,
    };

    fillSent = true;
    const res = await chrome.tabs.sendMessage(tab.id, { type: "DOUYIN_FILL_AND_SAVE_DRAFT", payload });
    if (!res?.ok) {
      throw new Error(res?.error || "抖音图文页面填充失败，请检查打开的创作者中心标签页");
    }

    const finalTabInfo = await chrome.tabs.get(tab.id).catch(() => tabInfo);
    const draftUrl = res.url || finalTabInfo?.url || DOUYIN_UPLOAD_URL;
    const suffix = skipNotes.length > 0 ? `（${skipNotes.join("，")}）` : "";
    const uploadedCount = typeof res.uploadedCount === "number" ? res.uploadedCount : null;
    const uploadSummary = res.uploadUnverified
      ? `已注入 ${stagedCount} 张图片（未能自动校验缩略图数量，请核对）`
      : `已上传 ${uploadedCount ?? stagedCount}/${stagedCount} 张图片`;

    return {
      draftUrl,
      url: draftUrl,
      draftOnly: true,
      savedToDraft: false,
      state: "editor_ready",
      uploadedCount: uploadedCount ?? stagedCount,
      expectedCount: stagedCount,
      message: `${uploadSummary}并填入标题与正文，请在打开的抖音创作者页核对话题与封面后手动点击「发布」或「暂存离开」${suffix}`,
    };
  } catch (err) {
    if (!fillSent) {
      await chrome.tabs.sendMessage(tab.id, { type: "DOUYIN_UPLOAD_ABORT", sessionId }).catch(() => {});
    }
    throw err;
  }
}
