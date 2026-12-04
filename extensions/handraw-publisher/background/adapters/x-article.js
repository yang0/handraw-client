// X (Twitter) Articles 长文草稿箱适配器
// 基于 ct0 CSRF Cookie + upload.x.com 分片上传 + GraphQL 动态 QueryID，只存草稿箱绝不自动发布 (#279).

import { fetchWithTimeout, getCookieValue, withHeaderRules } from "../dnr.js";
import { fetchJobMedia } from "../bridge.js";

const X_HEADER_RULES = [
  {
    urlFilter: "*://upload.x.com/*",
    headers: {
      Origin: "https://x.com",
      Referer: "https://x.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://upload.twitter.com/*",
    headers: {
      Origin: "https://x.com",
      Referer: "https://x.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://x.com/i/api/*",
    headers: {
      Origin: "https://x.com",
      Referer: "https://x.com/compose/articles",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
  {
    urlFilter: "*://api.x.com/*",
    headers: {
      Origin: "https://x.com",
      Referer: "https://x.com/",
    },
    resourceTypes: ["xmlhttprequest", "other"],
  },
];

const X_MAX_IMAGE_BYTES = 4.8 * 1024 * 1024; // X upload.x.com tweet_image cap is 5 MB
const X_CHUNK_BYTES = 1024 * 1024; // 1 MB per APPEND segment

const BEARER_TOKEN =
  "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs=1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";

const OPERATIONS = {
  createDraft: "ArticleEntityDraftCreate",
  updateTitle: "ArticleEntityUpdateTitle",
  updateContent: "ArticleEntityUpdateContent",
  updateCoverMedia: "ArticleEntityUpdateCoverMedia",
};

const FALLBACK_QUERY_IDS = {
  ArticleEntityDraftCreate: "t5-e2kJcCqqJ_MsZ0c07Rg",
  ArticleEntityUpdateTitle: "5wp_YbfxSfYJTiLWb4tYnA",
  ArticleEntityUpdateContent: "IzVdegTuct9uoXRK5L93Qg",
  ArticleEntityUpdateCoverMedia: "AbzX20PDk6TTzqmN67hiPQ",
};

const GRAPHQL_FEATURES = {
  profile_label_improvements_pcf_label_in_post_enabled: true,
  responsive_web_profile_redirect_enabled: false,
  rweb_tipjar_consumption_enabled: true,
  verified_phone_label_enabled: false,
  responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
  responsive_web_graphql_timeline_navigation_enabled: true,
};

const CACHE_KEY = "x_article_query_ids_v1";
const CACHE_TTL_MS = 24 * 60 * 60 * 1000;

export async function checkXAuth() {
  try {
    const ct0 = (await getCookieValue("https://x.com", "ct0")) || (await getCookieValue("https://twitter.com", "ct0"));
    const authToken = (await getCookieValue("https://x.com", "auth_token")) || (await getCookieValue("https://twitter.com", "auth_token"));
    const ok = Boolean(ct0 && authToken);
    if (!ok) {
      return { platform: "x", isAuthenticated: false, loginUrl: "https://x.com/i/flow/login" };
    }
    let username = "X 账号（已登录）";
    try {
      const resp = await fetchWithTimeout(
        "https://api.x.com/1.1/account/verify_credentials.json",
        {
          method: "GET",
          credentials: "include",
          headers: {
            authorization: `Bearer ${BEARER_TOKEN}`,
            "x-csrf-token": ct0,
            "x-twitter-auth-type": "OAuth2Session",
            "x-twitter-active-user": "yes",
          },
        },
        10000
      );
      if (resp.ok) {
        const j = await resp.json();
        if (j?.screen_name) username = `@${j.screen_name}`;
      }
    } catch {
      // Cookie auth is still valid even if verify_credentials is blocked/rate-limited.
    }
    return {
      platform: "x",
      isAuthenticated: true,
      username,
      loginUrl: "https://x.com/compose/articles",
    };
  } catch (err) {
    return {
      platform: "x",
      isAuthenticated: false,
      error: err?.message || "检查 X 登录态失败",
      loginUrl: "https://x.com/i/flow/login",
    };
  }
}

async function getXHeaders() {
  const ct0 = (await getCookieValue("https://x.com", "ct0")) || (await getCookieValue("https://twitter.com", "ct0"));
  if (!ct0) throw new Error("未登录 X，请先在浏览器打开 x.com 登录后重试");
  return {
    authorization: `Bearer ${BEARER_TOKEN}`,
    "x-csrf-token": ct0,
    "x-twitter-auth-type": "OAuth2Session",
    "x-twitter-active-user": "yes",
    "x-twitter-client-language": "zh-cn",
  };
}

async function discoverQueryIds() {
  const pages = ["https://x.com/compose/articles", "https://x.com/explore"];
  const bundleUrls = new Set();
  const reBundle = /https:\/\/abs\.twimg\.com\/responsive-web\/client-web(?:-legacy)?\/[A-Za-z0-9.-]+\.js/g;
  for (const url of pages) {
    try {
      const resp = await fetchWithTimeout(url, { method: "GET", credentials: "include" }, 15000);
      const html = await resp.text();
      for (const m of html.matchAll(reBundle)) {
        bundleUrls.add(m[0]);
      }
      if (bundleUrls.size > 0) break;
    } catch {}
  }

  const targetOps = new Set(Object.values(OPERATIONS));
  const found = {};
  const patterns = [
    /queryId\s*:\s*["']([A-Za-z0-9_-]+)["']\s*,\s*operationName\s*:\s*["']([^"']+)["']/g,
    /operationName\s*:\s*["']([^"']+)["']\s*,\s*queryId\s*:\s*["']([A-Za-z0-9_-]+)["']/g,
  ];

  const urls = Array.from(bundleUrls).slice(0, 20);
  for (const bu of urls) {
    if (Object.keys(found).length >= targetOps.size) break;
    try {
      const js = await (await fetchWithTimeout(bu, { method: "GET", credentials: "omit" }, 15000)).text();
      for (const m of js.matchAll(patterns[0])) {
        if (targetOps.has(m[2])) found[m[2]] = m[1];
      }
      for (const m of js.matchAll(patterns[1])) {
        if (targetOps.has(m[1])) found[m[1]] = m[2];
      }
    } catch {}
  }

  if (Object.keys(found).length > 0) {
    await chrome.storage.local.set({
      [CACHE_KEY]: { ids: found, fetchedAt: Date.now() },
    });
  }
  return found;
}

async function getQueryId(opKey, forceRefresh = false) {
  const opName = OPERATIONS[opKey];
  if (!forceRefresh) {
    const stored = (await chrome.storage.local.get(CACHE_KEY))[CACHE_KEY];
    if (stored && Date.now() - stored.fetchedAt < CACHE_TTL_MS && stored.ids?.[opName]) {
      return stored.ids[opName];
    }
  }
  const discovered = await discoverQueryIds();
  return discovered[opName] || FALLBACK_QUERY_IDS[opName];
}

async function xGraphQL(opKey, variables) {
  const run = async (forceRefresh) => {
    const queryId = await getQueryId(opKey, forceRefresh);
    const opName = OPERATIONS[opKey];
    const headers = await getXHeaders();
    const resp = await fetchWithTimeout(
      `https://x.com/i/api/graphql/${queryId}/${opName}`,
      {
        method: "POST",
        credentials: "include",
        headers: { ...headers, "content-type": "application/json" },
        body: JSON.stringify({ variables, features: GRAPHQL_FEATURES, queryId }),
      },
      30000
    );
    const text = await resp.text();
    let data = {};
    try { data = JSON.parse(text); } catch {}
    return { status: resp.status, data, text };
  };

  let res = await run(false);
  if (res.status === 404) {
    res = await run(true);
  }
  if (res.status >= 400 || res.data?.errors?.length) {
    const msg = res.data?.errors?.[0]?.message || `X GraphQL ${opKey} 失败（HTTP ${res.status}）`;
    throw new Error(msg);
  }
  return res.data;
}

async function readShortErrText(resp) {
  try {
    const t = (await resp.text()).trim();
    if (!t) return "";
    try {
      const j = JSON.parse(t);
      const msg = j?.error || j?.errors?.[0]?.message || j?.title || j?.detail || "";
      if (msg) return String(msg).slice(0, 140);
    } catch {}
    return t.replace(/\s+/g, " ").slice(0, 140);
  } catch {
    return "";
  }
}

// Convert WebP / unsupported formats or >4.8 MB PNGs to JPEG inside the MV3 Service Worker
// so upload.x.com (5 MB limit, JPEG/PNG/GIF) accepts high-res Handraw exports reliably (#296).
async function normalizeImageForX(blob, filename) {
  let curBlob = blob;
  let mime = String(curBlob?.type || "").toLowerCase();
  const safeMimes = new Set(["image/jpeg", "image/png", "image/gif"]);
  const needsConvert = !safeMimes.has(mime) || curBlob.size > X_MAX_IMAGE_BYTES;
  if (!needsConvert) {
    return { blob: curBlob, mime, filename: filename || "image.png" };
  }
  if (typeof createImageBitmap !== "function" || typeof OffscreenCanvas === "undefined") {
    return { blob: curBlob, mime: safeMimes.has(mime) ? mime : "image/png", filename: filename || "image.png" };
  }

  const bitmap = await createImageBitmap(curBlob);
  try {
    const scales = [1, 0.85, 0.7, 0.55];
    const qualities = [0.9, 0.82, 0.72, 0.6];
    let bestBlob = null;
    for (const scale of scales) {
      const maxDim = Math.round(2560 * scale);
      let w = bitmap.width;
      let h = bitmap.height;
      if (Math.max(w, h) > maxDim) {
        const ratio = maxDim / Math.max(w, h);
        w = Math.max(1, Math.round(w * ratio));
        h = Math.max(1, Math.round(h * ratio));
      } else if (scale < 1) {
        w = Math.max(1, Math.round(w * scale));
        h = Math.max(1, Math.round(h * scale));
      }
      const canvas = new OffscreenCanvas(w, h);
      const ctx = canvas.getContext("2d");
      ctx.fillStyle = "#ffffff";
      ctx.fillRect(0, 0, w, h);
      ctx.drawImage(bitmap, 0, 0, w, h);
      for (const q of qualities) {
        const out = await canvas.convertToBlob({ type: "image/jpeg", quality: q });
        bestBlob = out;
        if (out.size <= X_MAX_IMAGE_BYTES) {
          const base = String(filename || "image").replace(/\.[^.]+$/, "");
          return { blob: out, mime: "image/jpeg", filename: `${base}.jpg` };
        }
      }
    }
    if (bestBlob) {
      const base = String(filename || "image").replace(/\.[^.]+$/, "");
      return { blob: bestBlob, mime: "image/jpeg", filename: `${base}.jpg` };
    }
  } finally {
    try { bitmap.close(); } catch {}
  }
  return { blob: curBlob, mime: safeMimes.has(mime) ? mime : "image/png", filename: filename || "image.png" };
}

async function uploadImageToX(rawBlob, rawFilename) {
  const headers = await getXHeaders();
  const { blob, mime, filename } = await normalizeImageForX(rawBlob, rawFilename);
  const uploadBase = "https://upload.x.com/i/media/upload.json";

  // 1. INIT (query params match X web client; DNR injects Origin/Referer: https://x.com)
  const initQuery = new URLSearchParams({
    command: "INIT",
    total_bytes: String(blob.size),
    media_type: mime || "image/jpeg",
    media_category: "tweet_image",
  });
  const initResp = await fetchWithTimeout(
    `${uploadBase}?${initQuery.toString()}`,
    {
      method: "POST",
      credentials: "include",
      headers,
    },
    30000
  );
  if (!initResp.ok) {
    const detail = await readShortErrText(initResp);
    throw new Error(`X 图片上传 INIT 失败（HTTP ${initResp.status}${detail ? `: ${detail}` : ""}）`);
  }
  const initJson = await initResp.json();
  const mediaId = String(initJson.media_id_string || initJson.media_id || "");
  if (!mediaId) throw new Error("X 未返回 media_id");

  // 2. APPEND in <= 1 MB segments
  const totalBytes = blob.size;
  let segmentIndex = 0;
  for (let offset = 0; offset < totalBytes; offset += X_CHUNK_BYTES) {
    const chunk = blob.slice(offset, Math.min(offset + X_CHUNK_BYTES, totalBytes), mime);
    const appendQuery = new URLSearchParams({
      command: "APPEND",
      media_id: mediaId,
      segment_index: String(segmentIndex),
    });
    const appendForm = new FormData();
    appendForm.append("media", chunk, filename || "image.jpg");
    const appendResp = await fetchWithTimeout(
      `${uploadBase}?${appendQuery.toString()}`,
      { method: "POST", credentials: "include", headers, body: appendForm },
      45000
    );
    if (!appendResp.ok) {
      const detail = await readShortErrText(appendResp);
      throw new Error(`X 图片上传 APPEND #${segmentIndex} 失败（HTTP ${appendResp.status}${detail ? `: ${detail}` : ""}）`);
    }
    segmentIndex++;
  }

  // 3. FINALIZE
  const finQuery = new URLSearchParams({ command: "FINALIZE", media_id: mediaId });
  const finResp = await fetchWithTimeout(
    `${uploadBase}?${finQuery.toString()}`,
    {
      method: "POST",
      credentials: "include",
      headers,
    },
    30000
  );
  if (!finResp.ok) {
    const detail = await readShortErrText(finResp);
    throw new Error(`X 图片上传 FINALIZE 失败（HTTP ${finResp.status}${detail ? `: ${detail}` : ""}）`);
  }
  let finJson = {};
  try { finJson = await finResp.json(); } catch {}

  // 4. Optional async processing poll
  let proc = finJson?.processing_info;
  let polls = 0;
  while (proc && (proc.state === "pending" || proc.state === "in_progress") && polls < 12) {
    polls++;
    const waitMs = Math.min(5000, Math.max(800, Number(proc.check_after_secs || 1) * 1000));
    await new Promise((r) => setTimeout(r, waitMs));
    const stQuery = new URLSearchParams({ command: "STATUS", media_id: mediaId });
    const stResp = await fetchWithTimeout(`${uploadBase}?${stQuery.toString()}`, { method: "GET", credentials: "include", headers }, 15000);
    if (!stResp.ok) break;
    const stJson = await stResp.json().catch(() => ({}));
    proc = stJson?.processing_info;
    if (proc?.state === "failed") {
      throw new Error(`X 图片处理失败：${proc?.error?.message || proc?.error?.name || "unknown"}`);
    }
  }
  return mediaId;
}

function randomBlockKey() {
  return Math.random().toString(36).slice(2, 7);
}

// Convert Markdown into X Articles Draft.js contentState blocks (supporting headings, paragraphs,
// quotes, lists, inline bold/italic/code, horizontal dividers, and uploaded media atomic blocks).
function markdownToDraftState(markdown, mediaIdByPlaceholder, mediaIdByFilename, unusedInlineMediaIds) {
  const lines = String(markdown || "").replace(/\r\n/g, "\n").split("\n");
  const blocks = [];
  const entityMap = [];
  let entityKeyCounter = 0;

  const pushAtomicMedia = (mediaId) => {
    const key = String(entityKeyCounter++);
    entityMap.push({
      key,
      value: {
        type: "MEDIA",
        mutability: "IMMUTABLE",
        data: {
          mediaItems: [{ localMediaId: mediaId, mediaCategory: "DraftTweetImage", mediaId }],
        },
      },
    });
    blocks.push({
      key: randomBlockKey(),
      text: " ",
      type: "atomic",
      depth: 0,
      inlineStyleRanges: [],
      entityRanges: [{ key: Number(key), length: 1, offset: 0 }],
      data: {},
    });
  };

  const pushDivider = () => {
    const key = String(entityKeyCounter++);
    entityMap.push({
      key,
      value: { type: "DIVIDER", mutability: "IMMUTABLE", data: {} },
    });
    blocks.push({
      key: randomBlockKey(),
      text: " ",
      type: "atomic",
      depth: 0,
      inlineStyleRanges: [],
      entityRanges: [{ key: Number(key), length: 1, offset: 0 }],
      data: {},
    });
  };

  const pushStyledText = (type, rawText) => {
    // Strip basic markdown emphasis while recording Bold/Italic/Code ranges cleanly.
    const inlineStyleRanges = [];
    let clean = "";
    const tokenRe = /(\*\*([^*]+)\*\*|`([^`]+)`|\*([^*]+)\*)/g;
    let last = 0;
    for (const m of rawText.matchAll(tokenRe)) {
      clean += rawText.slice(last, m.index);
      const offset = clean.length;
      if (m[2] !== undefined) {
        clean += m[2];
        inlineStyleRanges.push({ offset, length: m[2].length, style: "Bold" });
      } else if (m[3] !== undefined) {
        clean += m[3];
        inlineStyleRanges.push({ offset, length: m[3].length, style: "Code" });
      } else if (m[4] !== undefined) {
        clean += m[4];
        inlineStyleRanges.push({ offset, length: m[4].length, style: "Italic" });
      }
      last = m.index + m[0].length;
    }
    clean += rawText.slice(last);
    blocks.push({
      key: randomBlockKey(),
      text: clean,
      type,
      depth: 0,
      inlineStyleRanges,
      entityRanges: [],
      data: {},
    });
  };

  const usedMediaIds = new Set();
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) continue;
    if (line.startsWith("# ")) continue; // Article title lives in title field
    if (line === "---" || line === "***") {
      pushDivider();
      continue;
    }
    const imgMatch = line.match(/^!\[([^\]]*)\]\(([^)]+)\)$/);
    if (imgMatch) {
      const target = imgMatch[2].trim();
      let mediaId = mediaIdByPlaceholder.get(target) || "";
      if (!mediaId) {
        for (const [fname, mid] of mediaIdByFilename.entries()) {
          if (target.includes(fname)) {
            mediaId = mid;
            break;
          }
        }
      }
      if (mediaId) {
        usedMediaIds.add(mediaId);
        pushAtomicMedia(mediaId);
      }
      continue;
    }
    if (line.startsWith("## ")) {
      pushStyledText("header-two", line.slice(3).trim());
    } else if (line.startsWith("### ")) {
      pushStyledText("header-three", line.slice(4).trim());
    } else if (line.startsWith("> ")) {
      pushStyledText("blockquote", line.slice(2).trim());
    } else if (/^[-*+]\s+/.test(line)) {
      pushStyledText("unordered-list-item", line.replace(/^[-*+]\s+/, ""));
    } else if (/^\d+\.\s+/.test(line)) {
      pushStyledText("ordered-list-item", line.replace(/^\d+\.\s+/, ""));
    } else {
      pushStyledText("unstyled", line);
    }
  }

  for (const mid of unusedInlineMediaIds) {
    if (mid && !usedMediaIds.has(mid)) {
      pushAtomicMedia(mid);
    }
  }

  if (blocks.length === 0) {
    pushStyledText("unstyled", " ");
  }
  return { blocks, entityMap };
}

export async function publishXArticleDraft(jobId, article, overrides, reportProgress) {
  return withHeaderRules(X_HEADER_RULES, async () => {
    reportProgress("running", "正在检查 X 登录态…", 5);
    const auth = await checkXAuth();
    if (!auth.isAuthenticated) {
      throw new Error("未登录 X，请先在浏览器打开 x.com 登录后重试");
    }

    const mediaList = Array.isArray(article.media) ? article.media : [];
    let coverMediaId = "";
    const mediaIdByPlaceholder = new Map();
    const mediaIdByFilename = new Map();
    const inlineMediaIds = [];

    for (let i = 0; i < mediaList.length; i++) {
      const m = mediaList[i];
      reportProgress("running", `正在上传 X 长文配图 ${i + 1}/${mediaList.length}…`, 10 + Math.round(((i + 0.5) / Math.max(1, mediaList.length)) * 50));
      const { blob, filename } = await fetchJobMedia(jobId, m.idx, m.filename, m.mime);
      const mediaId = await uploadImageToX(blob, filename);
      if (m.idx === article.coverMediaIdx || (!coverMediaId && m.role === "cover")) {
        coverMediaId = mediaId;
      } else {
        inlineMediaIds.push(mediaId);
      }
      if (m.placeholder) mediaIdByPlaceholder.set(m.placeholder, mediaId);
      if (m.filename) mediaIdByFilename.set(m.filename, mediaId);
    }

    reportProgress("running", "正在创建 X Articles 草稿…", 68);
    const createRes = await xGraphQL("createDraft", {});
    const draftId =
      createRes?.data?.article_entity_draft_create?.article_entity?.rest_id ||
      createRes?.data?.article_entity_draft_create?.rest_id ||
      "";
    if (!draftId) {
      throw new Error("创建 X Articles 草稿失败（请确认当前 X 账号已开通 X Premium 长文权限）");
    }

    const title = String(overrides?.title || article.title || "Untitled Article").trim();
    reportProgress("running", "正在写入标题、封面与正文到 X 草稿箱…", 82);
    await xGraphQL("updateTitle", { articleEntityId: draftId, title });

    if (coverMediaId) {
      await xGraphQL("updateCoverMedia", { articleEntityId: draftId, mediaId: coverMediaId }).catch(() => {});
    }

    const contentState = markdownToDraftState(
      article.markdown || article.plainText || "",
      mediaIdByPlaceholder,
      mediaIdByFilename,
      inlineMediaIds
    );
    await xGraphQL("updateContent", { articleEntityId: draftId, contentState });

    const draftUrl = `https://x.com/compose/articles/edit/${draftId}`;
    return {
      draftUrl,
      draftOnly: true,
      message: "已保存到 X Articles 草稿箱",
    };
  });
}
