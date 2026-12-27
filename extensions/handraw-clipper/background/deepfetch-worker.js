// Isolated Single-Post Deep Full-Content Fetch Worker for Handraw Clipper (#518).
// Runs strictly on its OWN scheduling lane (/api/viral/deepfetch/worker/*),
// its own alarm, its own busy flag, and its own tab — NEVER blocking or slowing
// down the fast incremental radar worker (radar-worker.js).

import { openBackgroundTab } from "./bg-tab.js";
import {
  WORKER_VERSION,
  getActiveRadarPlatform,
  getXhsGuardBlock,
  normalizeBase,
  probeXhsPageStateInPage,
  recordXhsActivity,
  registerInternalXhsTab,
  sleep,
  unregisterInternalXhsTab,
  waitForTabComplete,
} from "./radar-worker.js";

const DEEPFETCH_ALARM_NAME = "handraw-deepfetch-poll";
const XHS_DEEP_HYDRATION_POLL_MS = 800;
const XHS_DEEP_HYDRATION_TIMEOUT_MS = 11000;
const XHS_DEEP_SETTLED_LOGOUT_MIN_WAIT_MS = 4800;
let deepFetchBusy = false;

async function waitForXhsNoteReady(tabId, maxWaitMs = XHS_DEEP_HYDRATION_TIMEOUT_MS) {
  const start = Date.now();
  let lastProbe = null;
  while (Date.now() - start < maxWaitMs) {
    const res = await chrome.scripting.executeScript({
      target: { tabId },
      world: "MAIN",
      func: probeXhsPageStateInPage,
    }).catch(() => null);
    const probe = res?.[0]?.result || null;
    if (probe) {
      lastProbe = probe;
      if (probe.isCaptchaUrl || probe.hasVisibleCaptcha) {
        return { reason: "risk_control", probe };
      }
      if (probe.hasNoteDetail) {
        return { reason: "note_ready", probe };
      }
      if (probe.is404) {
        return { reason: "404", probe };
      }
      if (probe.hasRiskKeyword) {
        return { reason: "risk_control", probe };
      }
      const elapsed = Date.now() - start;
      if (elapsed >= XHS_DEEP_SETTLED_LOGOUT_MIN_WAIT_MS && probe.confirmedLoggedOut) {
        return { reason: "needs_login", probe };
      }
    }
    await sleep(XHS_DEEP_HYDRATION_POLL_MS + Math.floor(Math.random() * 160));
  }
  return { reason: "timeout", probe: lastProbe };
}

// Executed in page MAIN world on a single Xiaohongshu note page to capture full body,
// ALL high-res gallery images, hashtags, exact metrics, and top comments.
function extractXhsPostDeepInPage() {
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };

  const isElVisible = (el) => {
    if (!el) return false;
    try {
      const st = window.getComputedStyle(el);
      if (!st || st.display === "none" || st.visibility === "hidden" || Number(st.opacity || 1) <= 0.05) {
        return false;
      }
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && (el.offsetParent !== null || st.position === "fixed" || st.position === "sticky");
    } catch {
      return false;
    }
  };
  const isBigVisibleEl = (el, minW = 80, minH = 80) => {
    if (!isElVisible(el)) return false;
    try {
      const r = el.getBoundingClientRect();
      return r.width >= minW && r.height >= minH;
    } catch {
      return false;
    }
  };
  const unwrapUser = (v) => {
    if (!v || typeof v !== "object") return v;
    if ("_rawValue" in v) return v._rawValue;
    if ("value" in v && Object.keys(v).length <= 3) return v.value;
    return v;
  };
  const hasVisibleXhsCaptcha = () => {
    const selectors = [
      ".captcha-container",
      "#captcha-container",
      ".red-captcha",
      ".reds-captcha",
      ".verify-bar-box",
      ".captcha-modal",
      ".xhs-captcha",
      "iframe[src*='website-login/captcha']",
      "iframe[src*='captcha.xiaohongshu']",
      "iframe[src*='verify.xiaohongshu']",
      "iframe[src*='redcaptcha']",
    ];
    for (const sel of selectors) {
      for (const el of document.querySelectorAll(sel)) {
        if (isBigVisibleEl(el, 80, 80)) return true;
      }
    }
    return false;
  };
  const hasVisibleLoginModal = () => {
    for (const sel of [".login-container", ".login-modal", ".reds-modal .login-box", "[class*='login-modal']"]) {
      for (const el of document.querySelectorAll(sel)) {
        if (isBigVisibleEl(el, 160, 120)) return true;
      }
    }
    return false;
  };

  const hrefNow = String(location.href || "");
  if (/\/website-login\/captcha(?:\?|$|\/)/i.test(hrefNow) || hasVisibleXhsCaptcha()) {
    return {
      status: "risk_control",
      error: "小红书笔记页触发安全验证，已暂停小红书抓取并进入冷却保护（请在 Chrome 正常打开小红书过一次验证）",
    };
  }
  const initialBodySnippet = (document.body?.innerText || "").slice(0, 1200);
  if (
    /\/404(?:\?|$)/.test(hrefNow) ||
    /当前笔记暂时无法浏览|页面不见了|你访问的页面不见了/.test(initialBodySnippet)
  ) {
    return { status: "missing_token", error: "小红书笔记链接缺少或已过期访问令牌（页面 404），正在尝试从博主主页刷新有效链接" };
  }

  let loggedIn = null;
  let guest = null;
  let hasUserId = false;
  try {
    const uMod = unwrapUser(window.__INITIAL_STATE__?.user) || {};
    const rawLoggedIn = unwrapUser(uMod.loggedIn);
    if (typeof rawLoggedIn === "boolean") loggedIn = rawLoggedIn;
    const uInfo = unwrapUser(uMod.userInfo) || {};
    if (typeof uInfo.guest === "boolean") guest = uInfo.guest;
    else if (typeof uMod.guest === "boolean") guest = uMod.guest;
    const uid = uInfo.userId || uInfo.user_id || "";
    hasUserId = Boolean(typeof uid === "string" ? uid.trim() : uid);
  } catch {}

  let title = "";
  let fullText = "";
  let publishedAt = "";
  let authorName = "";
  let authorAvatar = "";
  const mediaUrls = [];
  const seenImg = new Set();
  const pushImg = (u) => {
    const s = String(u || "").trim().replace(/^http:\/\//i, "https://");
    if (!s || seenImg.has(s) || mediaUrls.length >= 24) return;
    seenImg.add(s);
    mediaUrls.push(s);
  };
  const tags = [];
  const seenTag = new Set();
  const pushTag = (t) => {
    const s = String(t || "").replace(/^#+/, "").trim();
    if (!s || seenTag.has(s.toLowerCase()) || tags.length >= 20) return;
    seenTag.add(s.toLowerCase());
    tags.push(s);
  };
  const topComments = [];
  const seenC = new Set();
  let likes = 0, collects = 0, comments = 0, shares = 0, durationSec = 0;
  let videoUrl = "";
  let contentType = "";
  const pickHttpVideo = (cand) => {
    const s = String(cand || "").trim().replace(/^http:\/\//i, "https://");
    return (s.startsWith("https://") && !s.startsWith("blob:")) ? s : "";
  };

  // 1. Prefer structured window.__INITIAL_STATE__.note.noteDetailMap
  try {
    const st = window.__INITIAL_STATE__;
    const detailMap = st?.note?.noteDetailMap?._rawValue || st?.note?.noteDetailMap || {};
    const entries = Object.values(detailMap).filter((v) => v && v.note);
    const chosen = entries[0];
    if (chosen?.note) {
      const n = chosen.note;
      title = String(n.title || "").trim();
      fullText = String(n.desc || "").trim();
      if (n.user) {
        authorName = String(n.user.nickname || n.user.nickName || "").trim();
        authorAvatar = String(n.user.avatar || n.user.image || "").trim().replace(/^http:\/\//i, "https://");
      }
      if (n.type === "video") contentType = "video";
      const ts = Number(n.time || n.lastUpdateTime || 0);
      if (ts > 0) {
        const ms = ts > 1e12 ? ts : ts * 1000;
        const d = new Date(ms);
        if (!Number.isNaN(d.getTime())) publishedAt = d.toISOString();
      }
      // Capture playable MP4 stream for Xiaohongshu video notes (#521).
      // Prefer H.264 streams & originVideoKey (direct un-expiring MP4 on sns-video-bd.xhscdn.com)
      // because Windows WebView2 plays H.264 natively without needing HEVC codecs.
      try {
        const unwrap = (v) => (v && typeof v === "object" && "_rawValue" in v ? v._rawValue : (v && typeof v === "object" && "value" in v && Object.keys(v).length <= 3 ? v.value : v));
        const vidObj = unwrap(n.video) || {};
        const mediaObj = unwrap(vidObj.media) || {};
        const stream = unwrap(mediaObj.stream) || {};
        const pickFromCodecList = (arr) => {
          const list = unwrap(arr);
          if (!Array.isArray(list)) return "";
          for (const sItem of list) {
            const it = unwrap(sItem) || {};
            const u = pickHttpVideo(it.masterUrl) || pickHttpVideo(it.url) || pickHttpVideo(Array.isArray(it.backupUrls) ? it.backupUrls[0] : "");
            if (u) return u;
          }
          return "";
        };
        // 1. Prefer H.264 stream first
        videoUrl = pickFromCodecList(stream.h264);
        // 2. Fallback to consumer.originVideoKey (direct MP4 without short-lived signature!)
        if (!videoUrl) {
          const consumer = unwrap(vidObj.consumer) || {};
          const oKey = String(consumer.originVideoKey || vidObj.originVideoKey || "").trim().replace(/^\/+/, "");
          if (oKey) {
            videoUrl = oKey.startsWith("http") ? pickHttpVideo(oKey) : `https://sns-video-bd.xhscdn.com/${oKey}`;
          }
        }
        // 3. Fallback to other codec streams (av1 / h265 / any stream array)
        if (!videoUrl && stream && typeof stream === "object") {
          for (const key of ["av1", "h265", "h266", ...Object.keys(stream)]) {
            const u = pickFromCodecList(stream[key]);
            if (u) { videoUrl = u; break; }
          }
        }
        // 4. Deep recursive scan inside n.video for any sns-video xhscdn URL
        if (!videoUrl) {
          const stack = [vidObj];
          const visited = new Set();
          while (stack.length && !videoUrl) {
            const cur = unwrap(stack.pop());
            if (!cur || typeof cur !== "object" || visited.has(cur)) continue;
            visited.add(cur);
            for (const val of Object.values(cur)) {
              if (typeof val === "string") {
                const cand = pickHttpVideo(val);
                if (cand && /sns-video|xhscdn\.com\/.*(?:\.mp4|spectrum\/)/i.test(cand) && !/\.(?:jpg|jpeg|png|webp|gif)(?:\?|$)/i.test(cand) && !/!n[cd]_/i.test(cand)) {
                  videoUrl = cand;
                  break;
                }
              } else if (val && typeof val === "object") {
                stack.push(val);
              }
            }
          }
        }
        if (videoUrl) contentType = "video";
        const dur = Number(unwrap(mediaObj.video)?.duration || unwrap(vidObj.capa)?.duration || 0);
        if (dur > 0) durationSec = dur > 36000 ? Math.round(dur / 1000) : Math.round(dur);
      } catch {}
      const imgs = Array.isArray(n.imageList) ? n.imageList : [];
      for (const im of imgs) {
        pushImg(im?.urlDefault || im?.urlPre || im?.url || im?.infoList?.[0]?.url);
      }
      const tList = Array.isArray(n.tagList) ? n.tagList : [];
      for (const tg of tList) pushTag(tg?.name || tg);

      const inter = n.interactInfo || {};
      likes = parseCount(inter.likedCount);
      collects = parseCount(inter.collectedCount);
      comments = parseCount(inter.commentCount);
      shares = parseCount(inter.shareCount);
    }
    const cList = chosen?.comments?.list || [];
    for (const c of cList) {
      const content = String(c?.content || "").trim();
      if (!content || seenC.has(content)) continue;
      seenC.add(content);
      topComments.push({
        author: String(c?.userInfo?.nickname || "").trim(),
        content: content.slice(0, 480),
        likes: parseCount(c?.likeCount || 0),
        time: c?.createTime ? new Date(Number(c.createTime)).toISOString() : "",
      });
      if (topComments.length >= 15) break;
    }
  } catch {}

  // 2. DOM fallback & enrichment (captures live loaded images & comments)
  if (!title) {
    title = (document.querySelector("#detail-title, .note-content .title")?.textContent || "").trim();
  }
  if (!fullText) {
    fullText = (document.querySelector("#detail-desc, .note-content .desc")?.innerText || "").trim();
  }
  for (const a of document.querySelectorAll('#detail-desc a.tag, a[href*="/search_result?keyword="]')) {
    pushTag(a.textContent);
  }
  if (!mediaUrls.length) {
    for (const im of document.querySelectorAll(".swiper-slide:not(.swiper-slide-duplicate) img, .note-slider-img img, .media-container img")) {
      const u = im.currentSrc || im.src || "";
      if (u && !/avatar|icon/i.test(u)) pushImg(u);
    }
  }
  if (!likes) likes = parseCount(document.querySelector(".interact-container .like-wrapper .count")?.textContent);
  if (!collects) collects = parseCount(document.querySelector(".interact-container .collect-wrapper .count")?.textContent);
  if (!comments) comments = parseCount(document.querySelector(".interact-container .chat-wrapper .count")?.textContent);

  if (topComments.length < 6) {
    for (const item of document.querySelectorAll(".comment-item, .parent-comment")) {
      const content = (item.querySelector(".content, .note-text")?.innerText || "").trim();
      if (!content || seenC.has(content)) continue;
      seenC.add(content);
      const author = (item.querySelector(".author-wrapper .name, .name")?.textContent || "").trim();
      const cLikes = parseCount(item.querySelector(".like .count, .like-wrapper .count")?.textContent || "0");
      topComments.push({ author, content: content.slice(0, 480), likes: cLikes });
      if (topComments.length >= 15) break;
    }
  }

  if (!videoUrl) {
    // 5. Inspect browser resource timing entries (captures actual MP4 stream loaded by XHS MSE/video player!)
    try {
      const perfEntries = performance.getEntriesByType("resource") || [];
      for (const e of perfEntries) {
        const u = pickHttpVideo(e?.name);
        if (!u) continue;
        if (/sns-video-[^/]+\.xhscdn\.com/i.test(u) && !/\.(?:jpg|jpeg|png|webp|gif|vtt|css|js)(?:\?|$)/i.test(u)) {
          videoUrl = u;
          contentType = "video";
          if (/\.mp4/i.test(u)) break;
        }
      }
    } catch {}
  }
  if (!videoUrl) {
    const vEl = document.querySelector("video source[src], video");
    const vCand = pickHttpVideo(vEl?.currentSrc || vEl?.getAttribute?.("src") || vEl?.src);
    if (vCand) {
      videoUrl = vCand;
      contentType = "video";
    }
  }
  if (!fullText && !title && !mediaUrls.length && !videoUrl) {
    const sysParts = [];
    for (const sel of [
      ".error-page",
      ".error-container",
      ".exception-container",
      ".empty-container",
      ".access-denied",
      ".verify-container",
      ".captcha-container",
      ".toast",
      ".reds-toast",
      ".reds-modal",
      ".login-container",
      ".login-modal",
      "[role='alert']",
      "[role='dialog']",
    ]) {
      for (const el of document.querySelectorAll(sel)) {
        if (isElVisible(el)) sysParts.push(String(el.innerText || "").slice(0, 600));
      }
    }
    const bodySnippet = String(document.body?.innerText || "").slice(0, 1200);
    const riskPool = `${sysParts.join("\n")}\n${bodySnippet}`;
    if (/300011|300012|\b461\b|安全验证|滑块验证|请通过安全验证|访问过于频繁|操作过于频繁/.test(riskPool)) {
      return {
        status: "risk_control",
        error: "小红书笔记页触发安全验证或频率限制，已暂停小红书抓取并进入冷却保护（请在 Chrome 正常打开小红书过一次验证）",
      };
    }
    const loginModalVisible = hasVisibleLoginModal();
    const confirmedLoggedOut =
      (loggedIn === false || guest === true || (loginModalVisible && !hasUserId)) &&
      !(loggedIn === true && guest !== true);
    if (confirmedLoggedOut) {
      return {
        status: "needs_login",
        error: "确认当前小红书处于未登录或游客态，请先在 Chrome 登录小红书网页版后再执行单条深抓",
      };
    }
    if (loggedIn === true && guest !== true) {
      return {
        status: "transient",
        error: "已登录小红书，但该笔记页尚未完成渲染或内容暂不可见，稍后可重试",
      };
    }
    return {
      status: "transient",
      error: "小红书笔记页尚未完成渲染或未读取到完整正文/图片，稍后可重试",
    };
  }
  if (!authorName) {
    authorName = String(document.querySelector(".author-wrapper .username, .user-info .name, a.name")?.textContent || "").trim();
  }
  return {
    status: "ok",
    contentType: contentType || (videoUrl ? "video" : "note"),
    videoUrl,
    title,
    authorName,
    authorAvatar,
    fullText: (title && fullText && !fullText.startsWith(title) ? `${title}\n\n${fullText}` : (fullText || title)).slice(0, 32000),
    coverUrl: mediaUrls[0] || "",
    mediaUrls,
    tags,
    publishedAt,
    topComments,
    metrics: { likes, collects, comments, shares, durationSec, imageCount: mediaUrls.length, metricSource: "clipper" },
  };
}

// Executed in page MAIN world on a single Douyin video/note page to capture full caption,
// hashtags, slide gallery images (if note), exact metrics, and hot comments.
async function extractDouyinPostDeepInPage() {
  const sleepIn = (ms) => new Promise((r) => setTimeout(r, ms));
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    return Math.round(n);
  };

  const isVisibleEl = (el) => {
    if (!el) return false;
    try {
      const st = window.getComputedStyle(el);
      if (!st || st.display === "none" || st.visibility === "hidden" || Number(st.opacity || 1) <= 0.05) return false;
      const r = el.getBoundingClientRect();
      return r.width >= 80 && r.height >= 80;
    } catch {
      return false;
    }
  };
  const hasVisibleCaptcha = () => {
    for (const el of document.querySelectorAll('[class*="captcha"], [id*="captcha"], iframe[src*="verify"], iframe[src*="captcha"]')) {
      if (isVisibleEl(el)) return true;
    }
    return false;
  };
  const bodyText = (document.body?.innerText || "").slice(0, 3500);
  const hasRealContent = Boolean(document.querySelector('[data-e2e="detail-video-info"], [data-e2e="video-desc"], video'));
  if (hasVisibleCaptcha() || (/安全验证|拖动滑块|完成拼图|请完成下列验证/.test(bodyText) && !hasRealContent)) {
    return { status: "needs_login", error: "抖音作品页触发安全验证，请在 Chrome 完成验证后点「重试」" };
  }

  // Gently scroll window & comment container to trigger comment list hydration.
  try { window.scrollBy({ top: 520, behavior: "smooth" }); } catch {}
  try {
    const cBox = document.querySelector('[data-e2e="comment-list"], [class*="comment-mainContent"]');
    if (cBox) cBox.scrollTop = 320;
  } catch {}
  await sleepIn(1400);

  let title = "";
  for (const sel of ['[data-e2e="detail-video-info"] h1', '[data-e2e="video-desc"]', 'h1']) {
    const txt = (document.querySelector(sel)?.innerText || "").trim();
    if (txt && txt.length >= 2 && !/^(抖音|登录)$/.test(txt)) {
      title = txt;
      break;
    }
  }
  const tags = [];
  const seenTag = new Set();
  for (const m of title.matchAll(/#([^\s#]{1,30})/g)) {
    const t = m[1].trim();
    if (t && !seenTag.has(t.toLowerCase())) {
      seenTag.add(t.toLowerCase());
      tags.push(t);
    }
  }

  const mediaUrls = [];
  const seenImg = new Set();
  for (const im of document.querySelectorAll('.focusPanel img, [data-e2e="note-image"] img, .swiper-slide img')) {
    const u = im.currentSrc || im.src || "";
    if (!u || seenImg.has(u) || /avatar|aweme-avatar|icon|emoji/i.test(u)) continue;
    if ((im.naturalWidth || 0) > 0 && im.naturalWidth < 200) continue;
    seenImg.add(u);
    mediaUrls.push(u);
    if (mediaUrls.length >= 20) break;
  }

  const likes = parseCount(document.querySelector('[data-e2e="detail-video-info"] [data-e2e="video-player-digg"], [data-e2e="digg-count"]')?.textContent);
  const comments = parseCount(document.querySelector('[data-e2e="video-player-comment"], [data-e2e="comment-count"]')?.textContent);
  const collects = parseCount(document.querySelector('[data-e2e="video-player-collect"], [data-e2e="collect-count"]')?.textContent);
  const shares = parseCount(document.querySelector('[data-e2e="video-player-share"], [data-e2e="share-count"]')?.textContent);

  const topComments = [];
  const seenC = new Set();
  const stripZeroWidth = (raw) => String(raw || "").replace(/[\u200B-\u200D\uFEFF\u2060]/g, "");
  const isCommentNoiseLine = (raw) => {
    const s = stripZeroWidth(raw).trim();
    if (!s) return true;
    // Filter ellipsis / punctuation-only placeholders like "...", "···", "⋯", "…" (#586).
    if (/^[\s.·…•\u22EE\u22EF\-_~!?！？，。、:：;；/\\|]+$/.test(s)) return true;
    if (!/[\p{L}\p{N}]/u.test(s)) return true;
    if (/^(作者|置顶|赞|赞过|作者赞过|回复|分享|举报|更多|展开|收起|展开\d+条回复|查看\d+条回复|展开更多回复|IP属地.*|刚刚|昨天.*|\d+秒前|\d+分钟前|\d+小时前|\d+天前|\d+周前|\d+月前|\d+年前|\d{2,4}[-/.]\d{1,2}(?:[-/.]\d{1,2})?|\d+(?:\.\d+)?[万wWkK]?)$/.test(s)) return true;
    if (/^\d+(?:\.\d+)?[万wWkK]?\s*赞$/.test(s)) return true;
    return false;
  };
  const pushComment = (author, content, cLikes = 0, ts = "") => {
    const cleanText = stripZeroWidth(content).replace(/\s+/g, " ").trim();
    if (!cleanText || isCommentNoiseLine(cleanText)) return;
    const dedupKey = cleanText.toLowerCase();
    if (seenC.has(dedupKey)) return;
    seenC.add(dedupKey);
    const rec = {
      author: stripZeroWidth(author || "抖音用户").replace(/^@/, "").trim().slice(0, 40) || "抖音用户",
      content: cleanText.slice(0, 480),
      likes: Number(cLikes) || 0,
    };
    if (ts) rec.time = ts;
    topComments.push(rec);
  };

  // 1. Primary: call Douyin's same-origin authenticated comment API from MAIN world
  // so in-page bdms automatically attaches a_bogus and returns structured hot comments (#586).
  try {
    const awemeMatch = location.pathname.match(/\/(?:video|note)\/(\d{8,24})/) || location.search.match(/[?&]modal_id=(\d{8,24})/);
    const awemeId = awemeMatch ? awemeMatch[1] : "";
    if (awemeId) {
      const apiUrl = `/aweme/v1/web/comment/list/?device_platform=webapp&aid=6383&channel=channel_pc_web&aweme_id=${encodeURIComponent(awemeId)}&cursor=0&count=20&item_type=0&pc_client_type=1&version_code=170400&version_name=17.4.0`;
      const resp = await fetch(apiUrl, { credentials: "include" });
      if (resp && resp.ok) {
        const data = await resp.json().catch(() => null);
        const list = Array.isArray(data?.comments) ? data.comments : [];
        for (const c of list) {
          if (!c || typeof c !== "object") continue;
          const author = c.user?.nickname || c.user?.unique_id || "";
          const text = String(c.text || "").trim();
          const cLikes = Number(c.digg_count || 0);
          let ts = "";
          if (Number(c.create_time) > 0) {
            try { ts = new Date(Number(c.create_time) * 1000).toISOString(); } catch {}
          }
          if (text) pushComment(author, text, cLikes, ts);
          if (topComments.length >= 20) break;
        }
      }
    }
  } catch {}

  // 2. Fallback: structured DOM extraction with strict noise filtering (skips "..." more button, timestamps, IP) (#586).
  if (topComments.length < 3) {
    if (!document.querySelector('[data-e2e="comment-item"], .comment-itemContainer')) {
      try {
        const cBtn = document.querySelector('[data-e2e="feed-comment-icon"], [data-e2e="video-player-comment"]');
        if (cBtn) { cBtn.click(); await sleepIn(900); }
      } catch {}
    }
    for (const item of document.querySelectorAll('[data-e2e="comment-item"], .comment-itemContainer')) {
      const authorEl = item.querySelector('[data-e2e="comment-username"], .comment-item-author-name, a[href*="/user/"]');
      let author = String(authorEl?.textContent || "").trim();
      let content = "";
      const explicitContentEl = item.querySelector('[data-e2e="comment-content"], .comment-item-content, [class*="comment-text"]');
      if (explicitContentEl) {
        content = String(explicitContentEl.innerText || explicitContentEl.textContent || "").trim();
      }
      const lines = (item.innerText || "").split("\n").map((s) => s.trim()).filter(Boolean);
      if (!author && lines.length > 0) {
        author = lines.find((l) => !isCommentNoiseLine(l)) || lines[0];
      }
      if (!content || isCommentNoiseLine(content)) {
        // Pick the first substantive non-noise line that isn't the author name.
        content = lines.find((l) => l !== author && !isCommentNoiseLine(l)) || "";
      }
      let cLikes = parseCount(item.querySelector('[data-e2e="comment-item-like-count"], .comment-item-like-count')?.textContent || "0");
      if (!cLikes) {
        // Check pure-numeric line near the bottom action bar (like count next to heart icon).
        for (let i = lines.length - 1; i >= 1; i--) {
          if (/^\d+(?:\.\d+)?[万wWkK]?$/.test(lines[i])) {
            cLikes = parseCount(lines[i]);
            break;
          }
        }
      }
      pushComment(author, content, cLikes);
      if (topComments.length >= 20) break;
    }
  }

  let videoUrl = "";
  for (const vEl of document.querySelectorAll("video source[src], video[src]")) {
    const u = String(vEl.getAttribute("src") || vEl.currentSrc || "").trim();
    if (u.startsWith("http://") || u.startsWith("https://")) {
      videoUrl = u.replace(/^http:\/\//i, "https://");
      break;
    }
  }
  if (!videoUrl) {
    try {
      const perfEntries = performance.getEntriesByType("resource") || [];
      for (const e of perfEntries) {
        const u = String(e?.name || "").trim().replace(/^http:\/\//i, "https://");
        if (!u.startsWith("https://")) continue;
        if (/(?:douyinvod\.com|bytevcloud\.com|zjcdn\.com\/.*\/video\/)/i.test(u) && !/\.(?:jpg|jpeg|png|webp|gif|js|css|json)(?:\?|$)/i.test(u)) {
          videoUrl = u;
          if (/mime_type=video_mp4|\.mp4/i.test(u)) break;
        }
      }
    } catch {}
  }

  if (!title && !mediaUrls.length && !topComments.length && !videoUrl) {
    return { status: "error", error: "未在抖音作品页读取到完整文案或评论（请确认 Chrome 已登录抖音）" };
  }
  let authorName = "";
  let authorAvatar = "";
  const authorNode = document.querySelector('[data-e2e="video-author-name"], [data-e2e="detail-video-info"] a[href*="/user/"], .account-name');
  if (authorNode) authorName = String(authorNode.textContent || "").replace(/^@/, "").trim();
  const avaNode = document.querySelector('[data-e2e="video-author-avatar"] img, .author-avatar img');
  if (avaNode?.src && avaNode.src.startsWith("http")) authorAvatar = avaNode.src.replace(/^http:\/\//i, "https://");
  let publishedAt = "";
  const pubRaw = (document.querySelector('[data-e2e="detail-video-publish-time"], .video-info-detail .time')?.textContent || "").trim();
  const pm = pubRaw.match(/(\d{4}-\d{1,2}-\d{1,2}(?:\s+\d{1,2}:\d{2}(?::\d{2})?)?)/);
  if (pm) {
    const parsedPub = new Date(pm[1].replace(" ", "T"));
    if (!Number.isNaN(parsedPub.getTime())) publishedAt = parsedPub.toISOString();
  }
  return {
    status: "ok",
    contentType: videoUrl ? "video" : (mediaUrls.length > 1 ? "note" : "video"),
    videoUrl,
    title: title.slice(0, 180),
    authorName,
    authorAvatar,
    fullText: title.slice(0, 32000),
    coverUrl: mediaUrls[0] || "",
    mediaUrls,
    tags,
    publishedAt,
    topComments,
    metrics: { likes, comments, collects, shares, imageCount: mediaUrls.length, metricSource: "clipper" },
  };
}

// Executed in page MAIN world on a single X status page to capture untruncated long-form text /
// X Article body, author self-thread continuation, ALL large images, exact metrics, and top replies.
async function extractXPostDeepInPage(targetUrl) {
  const sleepIn = (ms) => new Promise((r) => setTimeout(r, ms));
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/,/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*(亿|万|w|k|m|b)?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    else if (u === "m") n *= 1e6;
    else if (u === "b") n *= 1e9;
    return Math.round(n);
  };

  if (/\/i\/flow\/login|\/account\/access/.test(String(location.href || ""))) {
    return { status: "needs_login", error: "请先在 Chrome 登录 X (x.com)，再执行单条深抓" };
  }

  let ready = false;
  for (let i = 0; i < 18; i++) {
    if (document.querySelector('article[data-testid="tweet"]')) {
      ready = true;
      break;
    }
    await sleepIn(650);
  }
  if (!ready) {
    return { status: "error", error: "X 推文详情页超时未渲染（请确认代理连通与登录态）" };
  }

  const statusId = String(targetUrl || location.href).match(/\/status\/(\d+)/)?.[1] || "";
  const expandShowMore = (root) => {
    let clicked = false;
    const showMoreRe = /^(显示更多|Show more|もっと見る|Mostrar más)$/i;
    for (const el of root.querySelectorAll('[data-testid="tweet-text-show-more-link"], button, [role="button"]')) {
      const txt = (el.textContent || "").trim();
      if (el.getAttribute("data-testid") === "tweet-text-show-more-link" || (txt.length < 24 && showMoreRe.test(txt))) {
        if (!(el.tagName === "A" && el.getAttribute("href"))) {
          try { el.click(); clicked = true; } catch {}
        }
      }
    }
    return clicked;
  };

  // Scroll gently twice to load thread continuations & top replies.
  expandShowMore(document);
  await sleepIn(700);
  try { window.scrollBy({ top: 820, behavior: "smooth" }); } catch {}
  await sleepIn(1200);
  expandShowMore(document);
  try { window.scrollBy({ top: 820, behavior: "smooth" }); } catch {}
  await sleepIn(1100);

  const articles = Array.from(document.querySelectorAll('article[data-testid="tweet"]'));
  if (!articles.length) return { status: "error", error: "未找到推文正文元素" };

  let mainIdx = 0;
  if (statusId) {
    const idx = articles.findIndex((a) => Boolean(a.querySelector(`a[href*="/status/${statusId}"]`)));
    if (idx >= 0) mainIdx = idx;
  }
  const mainArt = articles[mainIdx];

  const getHandle = (art) => {
    const box = art.querySelector('[data-testid="User-Name"]');
    const m = (box?.innerText || "").match(/@([A-Za-z0-9_]{1,30})/);
    return m ? m[1] : "";
  };
  const getAuthorName = (art) => {
    const box = art.querySelector('[data-testid="User-Name"]');
    return (box?.innerText || "").split("\n").map((s) => s.trim()).filter(Boolean)[0] || "";
  };
  const mainHandle = getHandle(mainArt).toLowerCase();

  // Check if this post is a full X Article!
  const articleView = document.querySelector('[data-testid="twitterArticleReadView"], [data-testid="longformRichTextComponent"]');
  const articleTitle = (document.querySelector('[data-testid="twitter-article-title"]')?.innerText || "").trim();
  const mainTweetText = Array.from(mainArt.querySelectorAll('[data-testid="tweetText"]'))
    .map((n) => (n.innerText || "").trim())
    .filter(Boolean)
    .join("\n\n");

  const threadBlocks = [];
  if (articleTitle) threadBlocks.push(articleTitle);
  if (articleView) {
    const body = (articleView.innerText || "").trim();
    if (body && body !== articleTitle) threadBlocks.push(body);
  } else if (mainTweetText) {
    threadBlocks.push(mainTweetText);
  }

  const mediaUrls = [];
  const seenImg = new Set();
  const pushImg = (raw) => {
    let u = String(raw || "").trim();
    if (!u || !u.startsWith("http")) return;
    try {
      const parsed = new URL(u);
      if (parsed.hostname.includes("pbs.twimg.com") && parsed.pathname.includes("/media/")) {
        parsed.searchParams.set("name", "large");
        u = parsed.toString();
      }
    } catch {}
    if (!seenImg.has(u) && mediaUrls.length < 24) {
      seenImg.add(u);
      mediaUrls.push(u);
    }
  };
  const collectImgsFrom = (root) => {
    for (const im of root.querySelectorAll('img[src*="pbs.twimg.com/media"], img[src*="pbs.twimg.com/ext_tw_video_thumb"], img[src*="pbs.twimg.com/amplify_video_thumb"], img[src*="pbs.twimg.com/tweet_video_thumb"], img[src*="pbs.twimg.com/card_img"]')) {
      pushImg(im.currentSrc || im.src || "");
    }
    for (const vd of root.querySelectorAll("video")) {
      if (vd.poster) pushImg(vd.poster);
    }
  };
  collectImgsFrom(articleView || mainArt);

  let videoUrl = "";
  let hasVideoPlayer = Boolean(mainArt.querySelector('[data-testid="videoPlayer"], [data-testid="videoComponent"], video'));
  for (const vd of mainArt.querySelectorAll("video")) {
    const cand = vd.currentSrc || vd.src || vd.querySelector("source")?.src || "";
    if (cand && /^https?:\/\//i.test(cand) && !cand.startsWith("blob:")) {
      videoUrl = cand;
      break;
    }
  }
  // X uses MSE blob: streams in DOM <video>; query in-page GraphQL TweetDetail with
  // logged-in ct0 session cookie to extract highest-bitrate MP4 (works even on
  // protected/subscriber/age-restricted tweets where public FxTwitter fails) (#842).
  if (!videoUrl && hasVideoPlayer && statusId) {
    try {
      const ct0 = (document.cookie.match(/(?:^|;\s*)ct0=([^;]+)/) || [])[1] || "";
      if (ct0) {
        let qid = "";
        const scripts = Array.from(document.querySelectorAll('script[src*="abs.twimg.com/responsive-web/client-web/"]'))
          .map((s) => s.src)
          .sort((a, b) => (b.includes("/main.") ? 1 : 0) - (a.includes("/main.") ? 1 : 0));
        for (const src of scripts.slice(0, 4)) {
          try {
            const sr = await fetch(src, { cache: "force-cache" });
            if (!sr.ok) continue;
            const st = await sr.text();
            const qm = st.match(/queryId:"([A-Za-z0-9_-]+)",operationName:"TweetDetail"/);
            if (qm) { qid = qm[1]; break; }
          } catch {}
        }
        if (qid) {
          const bearer = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";
          const qs = new URLSearchParams({
            variables: JSON.stringify({
              focalTweetId: statusId,
              with_rux_injections: false,
              rankingMode: "Relevance",
              includePromotedContent: true,
              withCommunity: true,
              withQuickPromoteEligibilityTweetFields: true,
              withBirdwatchNotes: true,
              withVoice: true,
            }),
            features: JSON.stringify({
              rweb_video_screen_enabled: false,
              creator_subscriptions_tweet_preview_api_enabled: true,
              responsive_web_graphql_timeline_navigation_enabled: true,
              responsive_web_graphql_skip_user_profile_image_extensions_enabled: false,
              view_counts_everywhere_api_enabled: true,
              longform_notetweets_consumption_enabled: true,
              responsive_web_twitter_article_tweet_consumption_enabled: true,
              tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled: true,
              longform_notetweets_rich_text_read_enabled: true,
              longform_notetweets_inline_media_enabled: true,
              responsive_web_edit_tweet_api_enabled: true,
              graphql_is_translatable_rweb_tweet_is_translatable_enabled: true,
              freedom_of_speech_not_reach_fetch_enabled: true,
              standardized_nudges_misinfo: true,
              responsive_web_enhance_cards_enabled: false,
            }),
          });
          const gr = await fetch(`/i/api/graphql/${qid}/TweetDetail?${qs.toString()}`, {
            method: "GET",
            credentials: "include",
            headers: {
              authorization: `Bearer ${bearer}`,
              "x-csrf-token": decodeURIComponent(ct0),
              "x-twitter-auth-type": "OAuth2Session",
              "x-twitter-active-user": "yes",
            },
          });
          if (gr.ok) {
            const gd = await gr.json();
            const pickFromTweet = (rawRes) => {
              const tr = rawRes?.__typename === "TweetWithVisibilityResults" ? rawRes.tweet : rawRes;
              const medias = tr?.legacy?.extended_entities?.media || tr?.legacy?.entities?.media || [];
              let best = "";
              let bestBr = -1;
              for (const m of medias) {
                const vars = m?.video_info?.variants || [];
                for (const v of vars) {
                  const ct = String(v?.content_type || "").toLowerCase();
                  const u = String(v?.url || "").trim();
                  if (!u || !ct.includes("mp4") || u.toLowerCase().includes(".m3u8")) continue;
                  const br = Number(v?.bitrate || 0);
                  if (!best || br > bestBr) { best = u; bestBr = br; }
                }
              }
              return best;
            };
            const instrs = gd?.data?.threaded_conversation_with_injections_v2?.instructions || [];
            for (const ins of instrs) {
              for (const ent of ins?.entries || []) {
                const r0 = ent?.content?.itemContent?.tweet_results?.result;
                if (r0) {
                  const tr = r0.__typename === "TweetWithVisibilityResults" ? r0.tweet : r0;
                  const tid = String(tr?.rest_id || tr?.legacy?.id_str || "");
                  if (!tid || tid === statusId) {
                    const got = pickFromTweet(r0) || pickFromTweet(tr?.quoted_status_result?.result);
                    if (got) { videoUrl = got; break; }
                  }
                }
              }
              if (videoUrl) break;
            }
          }
        }
      }
    } catch {}
  }

  const topComments = [];
  const seenC = new Set();
  const discoverRe = /^(Discover more|发现更多|More posts|相关帖子|更多帖子)$/i;

  for (let i = mainIdx + 1; i < articles.length && i <= mainIdx + 20; i++) {
    const cand = articles[i];
    const prevCell = cand.closest('[data-testid="cellInnerDiv"]')?.previousElementSibling;
    if (prevCell && discoverRe.test((prevCell.innerText || "").trim())) break;

    const h = getHandle(cand).toLowerCase();
    const txt = Array.from(cand.querySelectorAll('[data-testid="tweetText"]'))
      .map((n) => (n.innerText || "").trim())
      .filter(Boolean)
      .join("\n");
    if (!txt) continue;

    // Author self-thread continuation -> append to main fullText + collect its images!
    if (mainHandle && h === mainHandle && topComments.length === 0) {
      if (!threadBlocks.includes(txt)) {
        threadBlocks.push(txt);
        collectImgsFrom(cand);
      }
      continue;
    }

    if (!seenC.has(txt) && topComments.length < 12) {
      seenC.add(txt);
      const cLikes = parseCount(cand.querySelector('[data-testid="like"]')?.getAttribute("aria-label") || cand.querySelector('[data-testid="like"]')?.innerText || "0");
      topComments.push({
        author: getAuthorName(cand) || (h ? `@${h}` : ""),
        content: txt.slice(0, 480),
        likes: cLikes,
        time: cand.querySelector("time")?.getAttribute("datetime") || "",
      });
    }
  }

  const metricOf = (sel) => {
    const node = mainArt.querySelector(sel);
    if (!node) return 0;
    const aria = node.getAttribute("aria-label") || "";
    if (aria) {
      const v = parseCount(aria);
      if (v > 0) return v;
    }
    return parseCount(node.innerText || "");
  };
  let views = metricOf('a[href*="/analytics"]');
  if (!views) {
    const viewSpan = Array.from(mainArt.querySelectorAll("span")).find((s) => /Views|次查看/i.test(s.textContent || ""));
    if (viewSpan?.parentElement) views = parseCount(viewSpan.parentElement.innerText);
  }

  const fullText = threadBlocks.join("\n\n").trim();
  const tags = Array.from(fullText.matchAll(/#([^\s#]{1,30})/g)).map((m) => m[1]).slice(0, 16);

  const xUserNameEl = mainArt.querySelector('[data-testid="User-Name"]');
  let xAuthorName = "";
  if (xUserNameEl) {
    const firstSpan = xUserNameEl.querySelector("span");
    xAuthorName = String(firstSpan?.textContent || "").trim();
  }
  const xAvaImg = mainArt.querySelector('[data-testid="Tweet-User-Avatar"] img');
  const xAuthorAvatar = (xAvaImg?.src && xAvaImg.src.startsWith("http")) ? xAvaImg.src : "";

  return {
    status: "ok",
    contentType: (videoUrl || hasVideoPlayer) ? "video" : (articleView ? "article" : "note"),
    videoUrl,
    title: (articleTitle || fullText.split("\n")[0] || "").slice(0, 180),
    authorName: xAuthorName,
    authorAvatar: xAuthorAvatar,
    fullText: fullText.slice(0, 32000),
    coverUrl: mediaUrls[0] || "",
    mediaUrls,
    tags,
    publishedAt: mainArt.querySelector("time")?.getAttribute("datetime") || "",
    topComments,
    metrics: {
      views,
      likes: metricOf('[data-testid="like"]'),
      collects: metricOf('[data-testid="bookmark"]'),
      comments: metricOf('[data-testid="reply"]'),
      shares: metricOf('[data-testid="retweet"]'),
      imageCount: mediaUrls.length,
      metricSource: "clipper",
    },
  };
}

export async function extractYouTubePostDeepInPage(targetUrl) {
  const sleepInPage = (ms) => new Promise((r) => setTimeout(r, ms));
  const parseCount = (raw) => {
    const s = String(raw || "").replace(/[,+\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*([亿万wWkKmMbB])?/);
    if (!m) {
      const digits = s.replace(/[^0-9]/g, "");
      return digits ? (parseInt(digits, 10) || 0) : 0;
    }
    let n = parseFloat(m[1]);
    if (!Number.isFinite(n)) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "亿") n *= 1e8;
    else if (u === "万" || u === "w") n *= 1e4;
    else if (u === "k") n *= 1e3;
    else if (u === "m") n *= 1e6;
    else if (u === "b") n *= 1e9;
    return Math.round(n);
  };
  const pickText = (selectors, root = document) => {
    for (const sel of selectors) {
      const node = root.querySelector(sel);
      const t = node?.innerText?.trim() || node?.textContent?.trim() || "";
      if (t) return t;
    }
    return "";
  };
  const pickMeta = (name) => {
    const el = document.querySelector(`meta[property="${name}"], meta[name="${name}"], meta[itemprop="${name}"]`);
    return el?.getAttribute("content")?.trim() || "";
  };

  let vid = "";
  try {
    const curU = new URL(location.href);
    vid = curU.searchParams.get("v") || "";
    if (!vid) {
      const pm = curU.pathname.match(/\/(?:shorts|live|embed)\/([A-Za-z0-9_-]{8,16})/);
      if (pm) vid = pm[1];
    }
    if (!vid && targetUrl) {
      const tu = new URL(targetUrl);
      vid = tu.searchParams.get("v") || "";
      if (!vid && tu.hostname.toLowerCase().includes("youtu.be")) {
        vid = tu.pathname.replace(/^\/+/, "").split("/")[0];
      }
      if (!vid) {
        const pm2 = tu.pathname.match(/\/(?:shorts|live|embed)\/([A-Za-z0-9_-]{8,16})/);
        if (pm2) vid = pm2[1];
      }
    }
  } catch {}

  let pr = null;
  for (let i = 0; i < 8; i++) {
    const candidates = [
      document.querySelector("#movie_player")?.getPlayerResponse?.(),
      document.querySelector("ytd-watch-flexy")?.playerData,
      window.ytInitialPlayerResponse,
    ];
    for (const c of candidates) {
      if (c && c.videoDetails && (!vid || c.videoDetails.videoId === vid)) {
        pr = c;
        break;
      }
    }
    if (pr) break;
    await sleepInPage(350);
  }
  if (!pr) {
    pr = document.querySelector("#movie_player")?.getPlayerResponse?.() || window.ytInitialPlayerResponse || null;
  }

  const playabilityStatus = String(pr?.playabilityStatus?.status || "").toUpperCase();
  const playabilityReason = String(pr?.playabilityStatus?.reason || "").trim();
  const bodySnippet = (document.body?.innerText || "").slice(0, 1800);
  if (
    playabilityStatus === "LOGIN_REQUIRED" ||
    /Sign in to confirm you.?re not a bot|登录即可确认您不是自动程序|请登录并完成验证/i.test(playabilityReason + " " + bodySnippet)
  ) {
    return {
      status: "needs_login",
      error: "YouTube 视频触发登录/人机验证，请在已打开的标签页完成验证后重试",
    };
  }

  const vd = pr?.videoDetails || {};
  const mf = pr?.microformat?.playerMicroformatRenderer || {};
  if (!vid && vd.videoId) vid = String(vd.videoId);

  const initialData =
    document.querySelector("ytd-watch-flexy")?.data ||
    document.querySelector("ytd-app")?.data?.response ||
    window.ytInitialData ||
    null;
  const apiKey = String(window.ytcfg?.get?.("INNERTUBE_API_KEY") || window.ytcfg?.data_?.INNERTUBE_API_KEY || "").trim();
  const innertubeCtx = window.ytcfg?.get?.("INNERTUBE_CONTEXT") || window.ytcfg?.data_?.INNERTUBE_CONTEXT || null;

  const readYtText = (v) => {
    if (!v) return "";
    if (typeof v === "string") return v.trim();
    if (typeof v.simpleText === "string") return v.simpleText.trim();
    if (typeof v.content === "string") return v.content.trim();
    if (Array.isArray(v.runs)) return v.runs.map((r) => String(r?.text || "")).join("").trim();
    return "";
  };

  const findNestedProp = (root, predicate, maxNodes = 8000) => {
    if (!root || typeof root !== "object") return null;
    const stack = [root];
    let visited = 0;
    while (stack.length && visited < maxNodes) {
      const cur = stack.pop();
      visited++;
      if (!cur || typeof cur !== "object") continue;
      const hit = predicate(cur);
      if (hit) return hit;
      if (Array.isArray(cur)) {
        for (let i = cur.length - 1; i >= 0; i--) {
          if (cur[i] && typeof cur[i] === "object") stack.push(cur[i]);
        }
      } else {
        for (const k of Object.keys(cur)) {
          const val = cur[k];
          if (val && typeof val === "object") stack.push(val);
        }
      }
    }
    return null;
  };

  const title = (
    String(vd.title || "").trim() ||
    pickText(["h1.ytd-watch-metadata yt-formatted-string", "h1.ytd-video-primary-info-renderer", "yt-shorts-video-title-view-model h2"]) ||
    pickMeta("og:title") ||
    document.title.replace(/^\(\d+\)\s*/, "").replace(/\s*-\s*YouTube$/i, "").trim()
  ).slice(0, 200);

  const authorName = (
    String(vd.author || "").trim() ||
    String(mf.ownerChannelName || "").trim() ||
    pickText(["#channel-name a", "ytd-channel-name a", "#owner #text a"])
  ).trim();

  const avaEl = document.querySelector("#owner #img, ytd-video-owner-renderer #img, #channel-header #img");
  const authorAvatar = (avaEl?.src && /^https?:\/\//i.test(avaEl.src)) ? avaEl.src : "";

  const desc = (
    String(vd.shortDescription || "").trim() ||
    String(mf.description?.simpleText || "").trim() ||
    pickText(["#description-inline-expander", "#snippet-text", "ytd-text-inline-expander"]) ||
    pickMeta("og:description")
  ).trim();

  // ---- 1. Subtitles / Transcript (Stage 1: Native YouTube Show-Transcript button -> DOM; Stage 2: captionTracks) ----
  let transcript = "";
  const parseDomTranscript = () => {
    const domSegs = [...document.querySelectorAll("transcript-segment-view-model, ytd-transcript-segment-renderer")];
    if (domSegs.length === 0) return "";
    const lines = [];
    let prev = "";
    for (const node of domSegs) {
      let ts = "";
      let txt = "";
      if (node.tagName.toLowerCase() === "transcript-segment-view-model") {
        ts = pickText([".ytwTranscriptSegmentViewModelTimestamp"], node);
        txt = pickText(["span[role='text']", ".yt-core-attributed-string"], node);
        if (!txt) {
          const rawLines = String(node.innerText || "").split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
          txt = rawLines.length > 0 ? rawLines[rawLines.length - 1] : "";
          if (!ts && rawLines.length > 1) ts = rawLines[0];
        }
      } else {
        ts = pickText([".segment-timestamp"], node);
        txt = pickText([".segment-text", "yt-formatted-string.segment-text"], node);
      }
      txt = txt.replace(/\s+/g, " ").trim();
      if (!txt || txt === prev) continue;
      prev = txt;
      lines.push(ts ? `[${ts}] ${txt}` : txt);
      if (lines.length >= 800) break;
    }
    return lines.join("\n").slice(0, 22000);
  };

  transcript = parseDomTranscript();
  if (!transcript) {
    try {
      const expBtn = document.querySelector("#description-inline-expander #expand, ytd-text-inline-expander #expand");
      if (expBtn && typeof expBtn.click === "function") {
        expBtn.click();
        await sleepInPage(450);
      }
      const tBtn = document.querySelector("ytd-video-description-transcript-section-renderer button");
      if (tBtn && typeof tBtn.click === "function") {
        tBtn.click();
        for (let i = 0; i < 14; i++) {
          await sleepInPage(350);
          transcript = parseDomTranscript();
          if (transcript) break;
        }
      }
    } catch {}
  }

  if (!transcript) {
    const tracks = pr?.captions?.playerCaptionsTracklistRenderer?.captionTracks;
    if (Array.isArray(tracks) && tracks.length > 0) {
      const pickTrack = () => {
        const prefs = ["zh-hans", "zh-cn", "zh", "zh-hant", "en"];
        for (const p of prefs) {
          const hit = tracks.find((t) => String(t?.languageCode || "").toLowerCase().startsWith(p));
          if (hit?.baseUrl) return hit;
        }
        return tracks.find((t) => !t?.kind && t?.baseUrl) || tracks.find((t) => t?.baseUrl) || null;
      };
      const trk = pickTrack();
      if (trk?.baseUrl) {
        try {
          const u = trk.baseUrl.includes("fmt=") ? trk.baseUrl : `${trk.baseUrl}&fmt=json3`;
          const resp = await fetch(u, { credentials: "include", signal: AbortSignal.timeout(8000) });
          if (resp.ok) {
            const textBody = await resp.text();
            if (textBody.trim().startsWith("{")) {
              const j = JSON.parse(textBody);
              const lines = [];
              let prev = "";
              for (const ev of (j?.events || [])) {
                const seg = (ev?.segs || []).map((s) => String(s?.utf8 || "")).join("").replace(/\s+/g, " ").trim();
                if (!seg || seg === prev) continue;
                prev = seg;
                lines.push(seg);
                if (lines.length >= 800) break;
              }
              transcript = lines.join("\n").slice(0, 22000);
            } else if (textBody.includes("<text")) {
              const doc = new DOMParser().parseFromString(textBody, "text/xml");
              const lines = [];
              let prev = "";
              for (const node of doc.querySelectorAll("text")) {
                const seg = String(node.textContent || "").replace(/\s+/g, " ").trim();
                if (!seg || seg === prev) continue;
                prev = seg;
                lines.push(seg);
                if (lines.length >= 800) break;
              }
              transcript = lines.join("\n").slice(0, 22000);
            }
          }
        } catch {}
      }
    }
  }

  let fullText = "";
  if (desc && transcript) fullText = `${desc}\n\n【视频字幕】\n${transcript}`;
  else if (desc) fullText = desc;
  else if (transcript) fullText = `【视频字幕】\n${transcript}`;

  const thumbs = Array.isArray(vd.thumbnail?.thumbnails) ? vd.thumbnail.thumbnails : [];
  let coverUrl = thumbs.length ? String(thumbs[thumbs.length - 1]?.url || "").trim() : "";
  if (!coverUrl) coverUrl = pickMeta("og:image") || (vid ? `https://i.ytimg.com/vi/${vid}/hqdefault.jpg` : "");
  const mediaUrls = coverUrl ? [coverUrl] : [];

  const videoEl = document.querySelector("video.html5-main-video");
  const durationSec = Number(vd.lengthSeconds || 0) || (videoEl && Number.isFinite(videoEl.duration) ? Math.round(videoEl.duration) : 0);
  const views = Number(vd.viewCount || 0) || parseCount(pickText(["#info span.bold", "ytd-video-view-count-renderer span.view-count", "#view-count"]));
  const likeBtn = document.querySelector("like-button-view-model button, ytd-segmented-like-dislike-button-renderer button");
  const likesRaw = likeBtn?.getAttribute("aria-label") || likeBtn?.innerText || "";
  const likes = parseCount(likesRaw);
  let commentsCount = parseCount(pickText(["#comments #count yt-formatted-string span", "ytd-comments-header-renderer #count"]));

  // ---- 2. Top Comments (Stage 1: Innertube youtubei/v1/next works in background tabs; Stage 2: DOM fallback) ----
  const topComments = [];
  const seenC = new Set();
  const pushComment = (author, content, likesVal, timeStr) => {
    const body = String(content || "").trim().slice(0, 500);
    if (!body || seenC.has(body) || topComments.length >= 20) return;
    seenC.add(body);
    topComments.push({
      author: String(author || "").trim().slice(0, 48),
      content: body,
      likes: Math.max(0, Number(likesVal || 0) || 0),
      time: String(timeStr || "").trim().slice(0, 64),
    });
  };

  if (apiKey && innertubeCtx && initialData) {
    try {
      // YouTube watch pages use sectionIdentifier "comment-item-section" (or legacy "comments-section").
      const isCommentSec = (obj) => {
        const sid = String(obj?.sectionIdentifier || obj?.targetId || "");
        return sid === "comment-item-section" || sid === "comments-section";
      };
      let cmtToken = "";
      const primaryContents = initialData?.contents?.twoColumnWatchNextResults?.results?.results?.contents || [];
      for (const c of primaryContents) {
        const isr = c?.itemSectionRenderer;
        if (isr && isCommentSec(isr)) {
          cmtToken = findNestedProp(isr, (sub) => {
            const t = sub?.continuationCommand?.token;
            return typeof t === "string" && t.length >= 20 ? t : null;
          }, 1200) || "";
          if (cmtToken) break;
        }
      }
      if (!cmtToken) {
        cmtToken = findNestedProp(initialData, (obj) => {
          if (isCommentSec(obj)) {
            return findNestedProp(obj, (sub) => {
              const t = sub?.continuationCommand?.token;
              return typeof t === "string" && t.length >= 20 ? t : null;
            }, 1200);
          }
          return null;
        }, 15000) || "";
      }
      if (cmtToken) {
        const nxtResp = await fetch(`/youtubei/v1/next?key=${encodeURIComponent(apiKey)}&prettyPrint=false`, {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ context: innertubeCtx, continuation: cmtToken }),
          signal: AbortSignal.timeout(10000),
        });
        if (nxtResp.ok) {
          const nxt = await nxtResp.json().catch(() => null);
          const muts = nxt?.frameworkUpdates?.entityBatchUpdate?.mutations;
          if (Array.isArray(muts)) {
            for (const m of muts) {
              const cep = m?.payload?.commentEntityPayload;
              if (!cep) continue;
              const txt = readYtText(cep?.properties?.content);
              const auth = String(cep?.author?.displayName || "").trim();
              const pubT = String(cep?.properties?.publishedTime || "").trim();
              const likeS = cep?.toolbar?.likeCountNotliked || cep?.toolbar?.likeCountLiked || cep?.toolbar?.likeCountA11y || "0";
              pushComment(auth, txt, parseCount(likeS), pubT);
            }
          }
          const endpoints = nxt?.onResponseReceivedEndpoints || [];
          for (const ep of endpoints) {
            const items =
              ep?.reloadContinuationItemsCommand?.continuationItems ||
              ep?.appendContinuationItemsAction?.continuationItems ||
              [];
            for (const it of items) {
              if (!commentsCount && it?.commentsHeaderRenderer?.countText) {
                commentsCount = parseCount(readYtText(it.commentsHeaderRenderer.countText));
              }
              if (topComments.length < 20) {
                const cr = it?.commentThreadRenderer?.comment?.commentRenderer;
                if (cr) {
                  pushComment(
                    readYtText(cr.authorText),
                    readYtText(cr.contentText),
                    parseCount(readYtText(cr.voteCount)),
                    readYtText(cr.publishedTimeText)
                  );
                }
              }
            }
          }
        }
      }
    } catch {}
  }

  if (topComments.length === 0) {
    try {
      const expBtn = document.querySelector("#description-inline-expander #expand, ytd-text-inline-expander #expand");
      if (expBtn && typeof expBtn.click === "function") expBtn.click();
      const cmtSec = document.querySelector("#comments");
      if (cmtSec) cmtSec.scrollIntoView({ behavior: "instant", block: "start" });
      else window.scrollTo(0, 760);
    } catch {}
    for (let i = 0; i < 8; i++) {
      if (document.querySelectorAll("ytd-comment-thread-renderer").length > 0) break;
      await sleepInPage(300);
    }
    if (!commentsCount) {
      commentsCount = parseCount(pickText(["#comments #count yt-formatted-string span", "ytd-comments-header-renderer #count"]));
    }
    for (const row of document.querySelectorAll("ytd-comment-thread-renderer")) {
      pushComment(
        pickText(["#author-text span", "#author-text"], row),
        pickText(["#content-text"], row),
        parseCount(pickText(["#vote-count-middle"], row)),
        pickText(["#published-time-text a"], row)
      );
    }
  }

  const tags = Array.isArray(vd.keywords)
    ? vd.keywords.map((k) => String(k || "").trim()).filter(Boolean).slice(0, 20)
    : [];

  const publishedAt = String(
    mf.publishDate || mf.uploadDate || pickMeta("publishDate") || pickMeta("datePublished") || ""
  ).trim();

  const canonicalUrl = (vid && !String(location.pathname || "").startsWith("/shorts/"))
    ? `https://www.youtube.com/watch?v=${vid}`
    : (String(location.href || targetUrl || "").split("&t=")[0]);

  const ok = Boolean(title || fullText || topComments.length);
  return {
    status: ok ? "ok" : "error",
    error: ok ? "" : "未能从 YouTube 页面提取到标题或简介信息",
    videoId: vid,
    sourceUrl: canonicalUrl,
    contentType: "video",
    title,
    authorName,
    authorAvatar,
    summary: (desc || transcript || title).slice(0, 360),
    fullText: fullText.slice(0, 32000),
    coverUrl,
    mediaUrls,
    tags,
    publishedAt,
    topComments,
    metrics: {
      views,
      likes,
      comments: commentsCount,
      durationSec,
      metricSource: "clipper",
    },
  };
}

function extractGenericPostDeepInPage() {
  const title = (document.querySelector('meta[property="og:title"]')?.content || document.title || "").trim();
  const root = document.querySelector("article, main") || document.body;
  const fullText = (root?.innerText || "").trim().slice(0, 24000);
  const mediaUrls = [];
  const seen = new Set();
  for (const im of (root || document).querySelectorAll("img")) {
    const u = im.currentSrc || im.src || "";
    if (!u || seen.has(u) || (im.naturalWidth > 0 && im.naturalWidth < 180)) continue;
    seen.add(u);
    mediaUrls.push(u);
    if (mediaUrls.length >= 16) break;
  }
  return {
    status: fullText || mediaUrls.length ? "ok" : "error",
    error: fullText || mediaUrls.length ? "" : "未能从页面读取完整内容",
    title,
    fullText,
    coverUrl: mediaUrls[0] || "",
    mediaUrls,
  };
}

async function postDeepFetchProgress(origin, clipToken, task, progress, stage, message) {
  try {
    const resp = await fetch(`${origin}/api/viral/deepfetch/worker/progress`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(4000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        jobId: task.jobId,
        postId: task.postId,
        progress,
        stage,
        message,
        workerVersion: WORKER_VERSION,
      }),
    });
    if (resp && resp.ok) {
      const data = await resp.json().catch(() => ({}));
      return Boolean(data?.canceled);
    }
  } catch {}
  return false;
}

// Executed in page MAIN world on a Xiaohongshu creator profile page to locate the fresh
// xsec_token URL for a specific noteId (used when an older stored post URL lacks xsec_token).
function resolveXhsNoteUrlFromProfileInPage(noteId) {
  const targetId = String(noteId || "").trim();
  if (!targetId) return "";
  try {
    const st = window.__INITIAL_STATE__;
    const notesBuckets = st?.user?.notes?._rawValue || st?.user?.notes?.value || st?.user?.notes || [];
    const flat = Array.isArray(notesBuckets) ? notesBuckets.flat(2) : [];
    for (const item of flat) {
      const card = item?.noteCard || item;
      const id = String(item?.id || item?.noteId || card?.noteId || card?.id || "").trim();
      const tok = String(item?.xsecToken || item?.xsec_token || card?.xsecToken || card?.xsec_token || "").trim();
      if (id === targetId && tok) {
        return `https://www.xiaohongshu.com/explore/${encodeURIComponent(id)}?xsec_token=${encodeURIComponent(tok)}&xsec_source=pc_user`;
      }
    }
  } catch {}
  try {
    for (const a of document.querySelectorAll(`a[href*="${targetId}"]`)) {
      const href = a.href || "";
      if (href.includes("xsec_token=")) {
        const tok = new URL(href).searchParams.get("xsec_token") || "";
        if (tok) {
          return `https://www.xiaohongshu.com/explore/${encodeURIComponent(targetId)}?xsec_token=${encodeURIComponent(tok)}&xsec_source=pc_user`;
        }
        return href;
      }
    }
  } catch {}
  return "";
}

async function resolveFreshXhsNoteUrl(tabId, noteId, accountProfileUrl, reportProgress) {
  if (!noteId || !accountProfileUrl) return "";
  if (await reportProgress(28, "opening", "笔记缺少访问令牌，正在从博主主页刷新有效链接…")) {
    return "__CANCELED__";
  }
  await chrome.tabs.update(tabId, { url: accountProfileUrl });
  const ok = await waitForTabComplete(tabId, 20000);
  if (!ok) return "";
  await sleep(2400);
  const res = await chrome.scripting.executeScript({
    target: { tabId },
    world: "MAIN",
    func: resolveXhsNoteUrlFromProfileInPage,
    args: [noteId],
  }).catch(() => null);
  return String(res?.[0]?.result || "").trim();
}

async function runSingleDeepFetchTask(task, reportProgress) {
  let tabId = null;
  let cleanupBgTab = null;
  const isXhs = task.platform === "xiaohongshu";
  try {
    let targetUrl = String(task.sourceUrl || "").trim();
    const xhsMatch = isXhs
      ? targetUrl.match(/\/(?:explore|discovery\/item|notes)\/([A-Za-z0-9]{16,32})/)
      : null;
    const xhsNoteId = xhsMatch ? xhsMatch[1] : "";
    const needsPreResolveXhs = isXhs && xhsNoteId && !targetUrl.includes("xsec_token=") && Boolean(task.accountProfileUrl);

    if (await reportProgress(22, "opening", needsPreResolveXhs ? "正在准备小红书有效访问链接…" : "正在后台打开原帖页面…")) {
      return { status: "canceled" };
    }
    const initialUrl = needsPreResolveXhs ? task.accountProfileUrl : targetUrl;
    const handle = await openBackgroundTab(initialUrl);
    cleanupBgTab = handle.cleanup;
    const tab = handle.tab;
    tabId = tab.id;
    if (isXhs) registerInternalXhsTab(tabId);
    let resolvedViaProfile = false;

    if (needsPreResolveXhs) {
      const fresh = await resolveFreshXhsNoteUrl(tabId, xhsNoteId, task.accountProfileUrl, reportProgress);
      if (fresh === "__CANCELED__") return { status: "canceled" };
      if (fresh) {
        targetUrl = fresh;
        resolvedViaProfile = true;
        await chrome.tabs.update(tabId, { url: targetUrl });
      } else {
        await chrome.tabs.update(tabId, { url: targetUrl });
      }
    }

    const loaded = await waitForTabComplete(tabId, 20000);
    if (!loaded) return { status: "transient", error: "单条深抓后台标签页加载超时或提前关闭，稍后可重试" };
    if (await reportProgress(48, "rendering", "页面已加载，等待动态正文与评论渲染…")) {
      return { status: "canceled" };
    }
    if (isXhs) {
      const ready = await waitForXhsNoteReady(tabId, XHS_DEEP_HYDRATION_TIMEOUT_MS);
      if (ready.reason === "risk_control") {
        return {
          status: "risk_control",
          error: "小红书笔记页触发安全验证或频率限制，已暂停小红书抓取并进入冷却保护（请在 Chrome 正常打开小红书过一次验证）",
        };
      }
    } else {
      await sleep(task.platform === "x_article" ? 1400 : 2800);
    }

    if (await reportProgress(72, "extracting", "正在提取完整正文、高清全图与热门评论…")) {
      return { status: "canceled" };
    }
    let func = extractGenericPostDeepInPage;
    let args = [];
    if (isXhs) {
      func = extractXhsPostDeepInPage;
    } else if (task.platform === "douyin") {
      func = extractDouyinPostDeepInPage;
    } else if (task.platform === "x_article") {
      func = extractXPostDeepInPage;
      args = [targetUrl];
    } else if (task.platform === "youtube") {
      func = extractYouTubePostDeepInPage;
      args = [targetUrl];
    }

    const runExtract = async () => {
      const results = await chrome.scripting.executeScript({
        target: { tabId },
        world: "MAIN",
        func,
        args,
      });
      return results?.[0]?.result;
    };

    let out = await runExtract();
    // If Xiaohongshu returned 404 (expired/missing xsec_token) and we haven't tried profile refresh yet, retry once.
    if (out?.status === "missing_token" && isXhs && xhsNoteId && task.accountProfileUrl && !resolvedViaProfile) {
      const fresh = await resolveFreshXhsNoteUrl(tabId, xhsNoteId, task.accountProfileUrl, reportProgress);
      if (fresh === "__CANCELED__") return { status: "canceled" };
      if (fresh) {
        targetUrl = fresh;
        await chrome.tabs.update(tabId, { url: targetUrl });
        const loaded2 = await waitForTabComplete(tabId, 20000);
        if (!loaded2) {
          return { status: "transient", error: "刷新小红书访问令牌后页面加载超时，稍后可重试" };
        }
        await reportProgress(68, "extracting", "已刷新有效令牌，正在重新提取小红书正文与全图…");
        const ready2 = await waitForXhsNoteReady(tabId, 10000);
        if (ready2.reason === "risk_control") {
          return {
            status: "risk_control",
            error: "小红书笔记页触发安全验证或频率限制，已暂停小红书抓取并进入冷却保护",
          };
        }
        out = await runExtract();
      }
    }
    if (!out || typeof out !== "object") {
      return { status: "transient", error: "单条爆款深抓返回空结果，稍后可重试" };
    }
    if (out.status === "missing_token") {
      return {
        status: "transient",
        error: "该小红书笔记在博主主页近期列表中未找到有效访问令牌（xsec_token 已失效或笔记已设为私密），请点击「原帖 ↗」或在博主主页查看",
      };
    }
    if ((out.status || "ok") === "ok") {
      out.sourceUrl = out.sourceUrl || targetUrl;
      await reportProgress(92, "saving", "提取完成，正在回传并写入本地…");
    }
    return out;
  } catch (err) {
    return { status: "error", error: err?.message || String(err) };
  } finally {
    if (cleanupBgTab) {
      await cleanupBgTab();
    } else if (tabId !== null) {
      await chrome.tabs.remove(tabId).catch(() => {});
    }
    if (isXhs && tabId !== null) unregisterInternalXhsTab(tabId);
  }
}

export async function pollDeepFetchOnce(loadConfig) {
  if (deepFetchBusy) return { ok: true, busy: true };
  const cfg = await loadConfig();
  const base = normalizeBase(cfg?.clientUrl);
  if (!base || !cfg?.clipToken) return { ok: false, error: "unpaired" };

  let parsedBase;
  try {
    parsedBase = new URL(base);
    if (parsedBase.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(parsedBase.hostname)) {
      return { ok: false, error: "non-local" };
    }
  } catch {
    return { ok: false, error: "bad-url" };
  }

  deepFetchBusy = true;
  try {
    // Share XHS persistent risk_control breaker, minimum cooldown, and hourly rate limit with radar-worker.
    const activeRadarPlat = getActiveRadarPlatform();
    const xhsBlock = await getXhsGuardBlock(Date.now(), { force: false });
    const qs = new URLSearchParams({ v: WORKER_VERSION });
    if (activeRadarPlat === "xiaohongshu" || xhsBlock.blocked) {
      qs.set("skip", "xiaohongshu");
    }

    const nextResp = await fetch(`${parsedBase.origin}/api/viral/deepfetch/worker/next?${qs.toString()}`, {
      method: "GET",
      credentials: "omit",
      signal: AbortSignal.timeout(8000),
      headers: {
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
    }).catch(() => null);
    if (!nextResp || !nextResp.ok) return { ok: false, offline: true };

    const nextData = await nextResp.json().catch(() => ({}));
    const task = nextData?.task || null;
    if (!task || !task.jobId || !task.postId || !task.sourceUrl) {
      return { ok: true, idle: true };
    }

    if (task.platform === "xiaohongshu") {
      const recheck = await getXhsGuardBlock(Date.now(), { force: false });
      if (recheck.blocked) {
        return { ok: true, cooldown: true, xhsReason: recheck.reason };
      }
    }

    const reportProgress = (pct, stage, msg) => postDeepFetchProgress(parsedBase.origin, cfg.clipToken, task, pct, stage, msg);
    const res = await runSingleDeepFetchTask(task, reportProgress);
    await fetch(`${parsedBase.origin}/api/viral/deepfetch/worker/report`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(15000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        jobId: task.jobId,
        postId: task.postId,
        workerVersion: WORKER_VERSION,
        sourceUrl: res.sourceUrl || "",
        status: res.status || "ok",
        error: res.error || "",
        message: res.message || "",
        title: res.title || "",
        authorName: res.authorName || "",
        authorAvatar: res.authorAvatar || "",
        summary: res.summary || "",
        fullText: res.fullText || "",
        coverUrl: res.coverUrl || "",
        videoUrl: res.videoUrl || "",
        contentType: res.contentType || "",
        mediaUrls: Array.isArray(res.mediaUrls) ? res.mediaUrls : [],
        tags: Array.isArray(res.tags) ? res.tags : [],
        publishedAt: res.publishedAt || "",
        metrics: res.metrics || null,
        topComments: Array.isArray(res.topComments) ? res.topComments : [],
      }),
    }).catch(() => {});

    if (task.platform === "xiaohongshu") {
      await recordXhsActivity({ status: res.status || "ok", now: Date.now(), countTowardQuota: true });
    }

    // Immediately pick up next queued non-cooling task after a polite 3s gap.
    setTimeout(() => void pollDeepFetchOnce(loadConfig), 3000);
    return { ok: true, jobId: task.jobId, status: res.status || "ok" };
  } finally {
    deepFetchBusy = false;
  }
}

export function initDeepFetchWorker(loadConfig) {
  const ensureAlarm = () => {
    try {
      chrome.alarms.create(DEEPFETCH_ALARM_NAME, { periodInMinutes: 0.5 });
    } catch {
      try { chrome.alarms.create(DEEPFETCH_ALARM_NAME, { periodInMinutes: 1 }); } catch {}
    }
  };
  ensureAlarm();
  chrome.runtime.onInstalled.addListener(() => {
    ensureAlarm();
    void pollDeepFetchOnce(loadConfig);
  });
  chrome.runtime.onStartup.addListener(() => {
    ensureAlarm();
    void pollDeepFetchOnce(loadConfig);
  });
  chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm?.name === DEEPFETCH_ALARM_NAME) {
      void pollDeepFetchOnce(loadConfig);
    }
  });
  // Fast poll while service worker is awake so user-clicked deep-fetch feels snappy!
  setInterval(() => {
    if (!deepFetchBusy) void pollDeepFetchOnce(loadConfig);
  }, 3500);
  void pollDeepFetchOnce(loadConfig);
}
