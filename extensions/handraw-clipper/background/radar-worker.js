// Silent Benchmark Account Radar Worker for Handraw Clipper (#513).
// Runs politely inside the user's real logged-in Chrome browser (zero reverse-engineering,
// serial 1-account-at-a-time with human-like pacing) for Douyin & Xiaohongshu profiles.

const RADAR_ALARM_NAME = "handraw-radar-poll";
const WORKER_VERSION = "1.1.0";
const DOUYIN_COOLDOWN_MS = 28000;
const X_COOLDOWN_MS = 35000;
const XHS_MIN_COOLDOWN_MS = 65000;
const XHS_MAX_COOLDOWN_MS = 135000;
const XHS_MAX_PER_HOUR = 6;

let radarBusy = false;
let lastDouyinAt = 0;
let lastXAt = 0;
let nextXhsAllowedAt = 0;
let xhsRunTimestamps = [];

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function normalizeBase(url) {
  return String(url || "").trim().replace(/\/api\/inspirations\/clip\/?$/i, "").replace(/\/+$/, "");
}

function waitForTabComplete(tabId, timeoutMs = 20000) {
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(onUpdated);
      chrome.tabs.onRemoved.removeListener(onRemoved);
      resolve(ok);
    };
    const onUpdated = (id, info) => {
      if (id === tabId && info.status === "complete") finish(true);
    };
    const onRemoved = (id) => {
      if (id === tabId) finish(false);
    };
    const timer = setTimeout(() => finish(true), timeoutMs);
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.onRemoved.addListener(onRemoved);
    chrome.tabs.get(tabId, (tab) => {
      if (chrome.runtime.lastError) {
        finish(false);
      } else if (tab && tab.status === "complete") {
        finish(true);
      }
    });
  });
}

// Executed in page MAIN world to read Douyin profile header & recent works.
function extractDouyinProfileInPage(maxItems) {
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

  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  const hasCaptcha = /安全验证|拖动滑块|完成验证|请完成下列验证/.test(bodyText)
    || Boolean(document.querySelector('[class*="captcha"], [id*="captcha"], iframe[src*="verify"]'));

  const links = Array.from(document.querySelectorAll('a[href*="/video/"], a[href*="/note/"]'));
  if (!links.length) {
    if (hasCaptcha) {
      return { status: "needs_login", error: "抖音触发了安全验证，请在 Chrome 打开抖音主页过一次验证" };
    }
    const needLogin = /登录后即可查看|扫码登录|登录抖音/.test(bodyText);
    if (needLogin) {
      return { status: "needs_login", error: "请先在 Chrome 中登录抖音网页版，再刷新对标雷达" };
    }
  }

  // Creator header metadata (skip generic site titles)
  const isBadName = (s) => !s || /^(抖音|登录|立即登录|抖音-记录美好生活|记录美好生活)$/.test(s);
  let name = "";
  for (const sel of ['[data-e2e="user-info"] h1', 'h1', '[data-e2e="user-info"] span']) {
    const txt = (document.querySelector(sel)?.textContent || "").trim();
    if (!isBadName(txt)) { name = txt; break; }
  }
  if (isBadName(name)) {
    const t = (document.title || "").replace(/的主页.*|-\s*抖音.*$/g, "").trim();
    if (!isBadName(t)) name = t;
  }
  if (isBadName(name)) {
    const metaDesc = document.querySelector('meta[name="description"]')?.content || "";
    const mm = metaDesc.match(/^([^，,。！？\s]{1,32})的主页/);
    if (mm && !isBadName(mm[1])) name = mm[1];
  }
  // Creator profile avatar: strictly exclude logged-in user's top navbar (<header>/<nav>)
  // and small (<64px) avatars; locate the large profile avatar near <h1> / user-detail.
  let avatarUrl = "";
  const isNavAvatar = (img) => Boolean(img.closest('header, nav, [data-e2e="douyin-header"], [id*="header"], [class*="header-right"]'));
  const isLargeSquareAvatar = (img) => {
    if (!img || !img.src || isNavAvatar(img)) return false;
    const r = img.getBoundingClientRect();
    const w = r.width || img.naturalWidth || 0;
    const h = r.height || img.naturalHeight || 0;
    if (w < 64 || h < 64) return false;
    const ratio = w / h;
    return ratio >= 0.75 && ratio <= 1.35;
  };
  const h1Node = document.querySelector('[data-e2e="user-info"] h1') || document.querySelector("h1");
  let scope = h1Node?.parentElement;
  for (let depth = 0; depth < 5 && scope && !avatarUrl; depth++, scope = scope.parentElement) {
    if (scope === document.body || scope.tagName === "HEADER") break;
    const imgs = Array.from(scope.querySelectorAll("img")).filter(isLargeSquareAvatar);
    const best = imgs.find((im) => /avatar|aweme-avatar|face/i.test(im.src)) || imgs[0];
    if (best?.src) avatarUrl = best.src;
  }
  if (!avatarUrl) {
    const cands = Array.from(document.querySelectorAll('img[src*="aweme-avatar"], img[src*="douyinpic.com"][src*="avatar"]'))
      .filter(isLargeSquareAvatar)
      .sort((a, b) => (b.getBoundingClientRect().width || 0) - (a.getBoundingClientRect().width || 0));
    if (cands[0]?.src) avatarUrl = cands[0].src;
  }

  let followers = 0;
  const fanEl = document.querySelector('[data-e2e="user-info-fans"] [data-e2e="user-info-fans-value"], [data-e2e="user-info-fans"]');
  if (fanEl?.textContent) followers = parseCount(fanEl.textContent);

  const seen = new Set();
  const posts = [];
  for (const a of links) {
    const href = a.href || "";
    const m = href.match(/\/(video|note)\/(\d{10,25})/);
    if (!m) continue;
    const itemId = m[2];
    if (seen.has(itemId)) continue;
    seen.add(itemId);

    const card = a.closest("li") || a;
    const img = card.querySelector("img");
    const coverUrl = img?.currentSrc || img?.src || "";
    const coverWidth = img?.naturalWidth || 0;
    const coverHeight = img?.naturalHeight || 0;

    // Extract title from dedicated caption node, img alt, or link text
    const titleNode = card.querySelector("p") || a.querySelector("p");
    let title = (titleNode?.textContent || img?.alt || "").trim();
    if (!title) {
      title = (card.innerText || "").split("\n").map((x) => x.trim()).filter((x) => x && !/^[0-9.,万wW亿]+$/.test(x) && !/置顶/.test(x))[0] || "";
    }
    if (!title) title = `抖音作品 ${itemId.slice(-6)}`;

    // Find like count (typically a short numeric/万 token inside the card)
    let likes = 0;
    const spans = Array.from(card.querySelectorAll("span"));
    for (const sp of spans) {
      const t = (sp.textContent || "").trim();
      if (/^[0-9]+(?:\.[0-9]+)?[万wW亿kK]?$/.test(t)) {
        const v = parseCount(t);
        if (v > likes) likes = v;
      }
    }

    posts.push({
      itemId,
      title: title.slice(0, 160),
      sourceUrl: `https://www.douyin.com/${m[1]}/${itemId}`,
      coverUrl,
      coverWidth,
      coverHeight,
      contentType: m[1] === "note" ? "note" : "video",
      metrics: { likes, metricSource: "clipper" },
    });
    if (posts.length >= maxItems) break;
  }

  if (!posts.length) {
    return {
      status: hasCaptcha ? "needs_login" : "error",
      error: hasCaptcha ? "抖音触发了安全验证，请在 Chrome 打开主页验证后重试" : "未在抖音主页读取到公开作品列表（可能需要登录抖音网页版）",
      profile: { name, avatarUrl, followers },
    };
  }
  return {
    status: "ok",
    profile: { name, avatarUrl, followers },
    posts,
  };
}

// Executed in page MAIN world to read Xiaohongshu profile & notes via __INITIAL_STATE__ + DOM fallback.
function extractXiaohongshuProfileInPage(maxItems) {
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

  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  const hrefNow = String(location.href || "");
  const hasCaptcha =
    /\/website-login\/captcha|\/404(?:\?|$)/.test(hrefNow) ||
    /安全验证|滑块验证|请通过安全验证|安全限制|访问过于频繁|操作过于频繁|请稍后再试|300011|账号异常/.test(bodyText) ||
    Boolean(document.querySelector(".captcha-container, [class*='captcha'], iframe[src*='captcha']"));
  if (hasCaptcha) {
    return {
      status: "needs_login",
      error: "小红书触发安全验证或频率限制，已自动熔断暂停小红书巡检 4 小时（请去 Chrome 正常浏览过验证后再恢复）",
    };
  }

  let name = "";
  let avatarUrl = "";
  let bio = "";
  let followers = 0;
  const posts = [];
  const seen = new Set();

  // 1. Prefer structured window.__INITIAL_STATE__ (richest metadata + exact aspect ratio)
  try {
    const st = window.__INITIAL_STATE__;
    const uPage = st?.user?.userPageData?._rawValue || st?.user?.userPageData?.value || st?.user?.userPageData;
    const basic = uPage?.basicInfo;
    if (basic) {
      name = String(basic.nickname || "").trim();
      avatarUrl = String(basic.imageb || basic.images || "").trim();
      bio = String(basic.desc || "").trim();
    }
    const interactions = Array.isArray(uPage?.interactions) ? uPage.interactions : [];
    for (const it of interactions) {
      if (it?.type === "fans" || /粉丝/.test(String(it?.name || ""))) {
        followers = parseCount(it.count);
      }
    }
    const rawNotes = st?.user?.notes?._rawValue || st?.user?.notes?.value || st?.user?.notes;
    const flatNotes = Array.isArray(rawNotes) ? rawNotes.flat(2) : [];
    for (const entry of flatNotes) {
      const card = entry?.noteCard || entry;
      const nid = String(entry?.id || card?.noteId || card?.id || "").trim();
      if (!nid || seen.has(nid)) continue;
      seen.add(nid);
      const cover = card?.cover || {};
      const coverUrl = String(cover.urlDefault || cover.urlPre || cover.url || "").trim();
      const title = String(card?.displayTitle || card?.title || "").trim() || `小红书笔记 ${nid.slice(-6)}`;
      const likes = parseCount(card?.interactInfo?.likedCount || 0);
      const xsec = entry?.xsecToken ? `?xsec_token=${encodeURIComponent(entry.xsecToken)}&xsec_source=pc_user` : "";
      posts.push({
        itemId: nid,
        title: title.slice(0, 160),
        sourceUrl: `https://www.xiaohongshu.com/explore/${nid}${xsec}`,
        coverUrl,
        coverWidth: Number(cover.width || 0),
        coverHeight: Number(cover.height || 0),
        contentType: card?.type === "video" ? "video" : "note",
        metrics: { likes, metricSource: "clipper" },
      });
      if (posts.length >= maxItems) break;
    }
  } catch {}

  // 2. DOM fallback if __INITIAL_STATE__ was stripped or empty
  if (!name) {
    name = (document.querySelector(".user-name")?.textContent || document.title.replace(/\s*-\s*小红书.*$/, "")).trim();
  }
  if (!avatarUrl) {
    const xhsAva = Array.from(document.querySelectorAll("#userPageContainer .avatar-wrapper img, .user-info .avatar-wrapper img, .user-info .user-image img"))
      .find((im) => im.src && !im.closest("header, nav, .side-bar") && (im.getBoundingClientRect().width || im.naturalWidth || 0) >= 64);
    if (xhsAva?.src) avatarUrl = xhsAva.src;
  }
  if (!posts.length) {
    const cards = Array.from(document.querySelectorAll("section.note-item"));
    for (const c of cards) {
      const a = c.querySelector('a.cover, a[href*="/explore/"], a[href*="/user/profile/"]');
      const href = a?.href || "";
      const m = href.match(/\/(?:explore|profile\/[^/]+)\/([A-Za-z0-9]{16,32})/);
      const nid = m ? m[1] : "";
      if (!nid || seen.has(nid)) continue;
      seen.add(nid);
      const img = c.querySelector("img");
      const title = (c.querySelector(".title span, .title, a.title")?.textContent || img?.alt || "").trim() || `小红书笔记 ${nid.slice(-6)}`;
      const likes = parseCount(c.querySelector(".like-wrapper .count, .count")?.textContent || "0");
      posts.push({
        itemId: nid,
        title: title.slice(0, 160),
        sourceUrl: `https://www.xiaohongshu.com/explore/${nid}`,
        coverUrl: img?.currentSrc || img?.src || "",
        coverWidth: img?.naturalWidth || 0,
        coverHeight: img?.naturalHeight || 0,
        contentType: c.querySelector(".play-icon") ? "video" : "note",
        metrics: { likes, metricSource: "clipper" },
      });
      if (posts.length >= maxItems) break;
    }
  }

  if (!posts.length) {
    const needLogin = hasCaptcha || /登录后查看|扫码登录|立即登录/.test(bodyText) || Boolean(document.querySelector(".login-container, .login-modal"));
    return {
      status: needLogin ? "needs_login" : "error",
      error: needLogin ? "请先在 Chrome 中登录小红书网页版（或过一次验证），再刷新对标雷达" : "未在小红书主页读取到公开笔记",
      profile: { name, avatarUrl, bio, followers },
    };
  }
  return {
    status: "ok",
    profile: { name, avatarUrl, bio, followers },
    posts,
  };
}

// Executed in page MAIN world to read X (Twitter) creator profile & recent original tweets/articles.
// Uses incremental collection across 2 smooth scrolls so X's virtualized timeline never drops top tweets.
async function extractXProfileInPage(maxItems) {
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

  const hrefNow = String(location.href || "");
  const bodyText = (document.body?.innerText || "").slice(0, 4000);
  if (/\/i\/flow\/login|\/account\/access/.test(hrefNow)) {
    return { status: "needs_login", error: "请先在 Chrome 中登录 X (x.com)，再重新巡检" };
  }

  // Creator metadata (exclude logged-in user's sidebar account switcher!)
  let name = "";
  let handle = "";
  const userNameBlock = document.querySelector('[data-testid="UserName"]');
  if (userNameBlock) {
    const lines = (userNameBlock.innerText || "").split("\n").map((s) => s.trim()).filter(Boolean);
    if (lines[0] && !lines[0].startsWith("@")) name = lines[0];
    const atLine = lines.find((l) => l.startsWith("@"));
    if (atLine) handle = atLine.slice(1);
  }
  if (!handle) {
    const m = location.pathname.match(/^\/([A-Za-z0-9_]{1,30})/);
    if (m) handle = m[1];
  }

  let avatarUrl = "";
  const primaryCol = document.querySelector('[data-testid="primaryColumn"]') || document;
  const avaImg = Array.from(primaryCol.querySelectorAll('a[href$="/photo"] img, [data-testid^="UserAvatar-Container"] img'))
    .find((im) => im.src && /profile_images/i.test(im.src) && !im.closest('[data-testid="SideNav_AccountSwitcher_Button"]') && (im.getBoundingClientRect().width || 0) >= 60);
  if (avaImg?.src) {
    avatarUrl = avaImg.src.replace(/_normal(\.[a-z]+)$/i, "_400x400$1");
  }

  const bio = (primaryCol.querySelector('[data-testid="UserDescription"]')?.innerText || "").trim();
  let followers = 0;
  const folLink = primaryCol.querySelector('a[href$="/verified_followers"], a[href$="/followers"]');
  if (folLink?.innerText) followers = parseCount(folLink.innerText);

  const seen = new Set();
  const posts = [];

  const harvestVisible = () => {
    const articles = Array.from((document.querySelector('[data-testid="primaryColumn"]') || document).querySelectorAll('article[data-testid="tweet"]'));
    for (const art of articles) {
      if (posts.length >= maxItems) break;
      const socialCtx = (art.querySelector('[data-testid="socialContext"]')?.innerText || "").trim();
      if (/reposted|retweeted|转推|转帖/i.test(socialCtx)) continue;

      const timeEl = art.querySelector("time");
      const statusLink = timeEl?.closest('a[href*="/status/"]') || art.querySelector('a[href*="/status/"]');
      const href = statusLink?.href || "";
      const m = href.match(/\/([A-Za-z0-9_]+)\/status\/(\d{10,25})/);
      if (!m) continue;
      const itemId = m[2];
      if (seen.has(itemId)) continue;
      seen.add(itemId);

      const articleTitle = (art.querySelector('[data-testid="twitter-article-title"]')?.innerText || "").trim();
      const tweetText = (art.querySelector('[data-testid="tweetText"]')?.innerText || "").trim();
      const cardText = (art.querySelector('[data-testid="card.wrapper"]')?.innerText || "").trim();
      const fullText = articleTitle
        ? (tweetText ? `${articleTitle}\n${tweetText}` : articleTitle)
        : (tweetText || cardText);
      const titleLine = (articleTitle || tweetText.split("\n")[0] || cardText.split("\n")[0] || `X 推文 ${itemId.slice(-6)}`).trim();
      const summary = fullText && fullText !== titleLine ? fullText.slice(0, 320) : "";

      let coverUrl = "";
      let coverWidth = 0;
      let coverHeight = 0;
      const photoImg = art.querySelector('[data-testid="tweetPhoto"] img, [data-testid="card.layoutLarge.media"] img, [data-testid="card.layoutSmall.media"] img');
      if (photoImg?.src && !/emoji|profile_images/i.test(photoImg.src)) {
        coverUrl = photoImg.currentSrc || photoImg.src;
        coverWidth = photoImg.naturalWidth || 0;
        coverHeight = photoImg.naturalHeight || 0;
      } else {
        const vid = art.querySelector('[data-testid="videoPlayer"] video[poster]');
        if (vid?.poster) {
          coverUrl = vid.poster;
          coverWidth = 16;
          coverHeight = 9;
        }
      }

      const metricOf = (sel) => {
        const node = art.querySelector(sel);
        if (!node) return 0;
        const aria = node.getAttribute("aria-label") || "";
        if (aria) {
          const v = parseCount(aria);
          if (v > 0) return v;
        }
        return parseCount(node.innerText || "");
      };

      const replies = metricOf('[data-testid="reply"]');
      const shares = metricOf('[data-testid="retweet"]');
      const likes = metricOf('[data-testid="like"]');
      const bookmarks = metricOf('[data-testid="bookmark"]');
      const views = metricOf('a[href*="/analytics"]');
      const hasVideo = Boolean(art.querySelector('[data-testid="videoPlayer"]'));

      posts.push({
        itemId,
        title: titleLine.slice(0, 180),
        summary,
        sourceUrl: `https://x.com/${m[1]}/status/${itemId}`,
        coverUrl,
        coverWidth,
        coverHeight,
        contentType: hasVideo ? "video" : "article",
        publishedAt: timeEl?.getAttribute("datetime") || "",
        metrics: {
          views,
          likes,
          collects: bookmarks,
          comments: replies,
          shares,
          metricSource: "clipper",
        },
      });
    }
  };

  harvestVisible();
  for (let step = 0; step < 2 && posts.length < maxItems; step++) {
    try { window.scrollBy({ top: 920, behavior: "smooth" }); } catch {}
    await sleepIn(1400);
    harvestVisible();
  }

  if (!posts.length) {
    if (/Something went wrong|Rate limit|Try again|出错了|稍后再试|Sign in to X|登录 X/.test(bodyText)) {
      return { status: "needs_login", error: "X 页面加载受限或需要登录，请在 Chrome 打开 x.com 确认登录态后重试" };
    }
    return {
      status: "error",
      error: "未读取到该 X 账号的公开推文（请确认 Chrome 已登录 X 且代理连通）",
      profile: { name, handle, avatarUrl, bio, followers },
    };
  }

  return {
    status: "ok",
    profile: { name: name || (handle ? `@${handle}` : ""), handle, avatarUrl, bio, followers, platformUserId: handle.toLowerCase() },
    posts,
  };
}

// Resolve a single Douyin video/note page or Xiaohongshu note page into the author's profile URL.
function extractAuthorProfileUrlInPage(platform) {
  if (platform === "douyin") {
    const a = document.querySelector('a[href*="/user/MS4wLjAB"]')
      || Array.from(document.querySelectorAll('a[href*="/user/"]')).find((el) => /\/user\/[A-Za-z0-9_-]{12,}/.test(el.href || ""));
    if (a?.href) {
      const m = a.href.match(/\/user\/([A-Za-z0-9_-]{10,128})/);
      if (m) {
        const hintName = (a.textContent || "").replace(/^@/, "").trim();
        return { profileUrl: `https://www.douyin.com/user/${m[1]}`, platformUserId: m[1], name: hintName };
      }
    }
    const html = document.documentElement?.innerHTML || "";
    const m = html.match(/\/user\/(MS4wLjAB[A-Za-z0-9_-]{10,120})/);
    if (m) return { profileUrl: `https://www.douyin.com/user/${m[1]}`, platformUserId: m[1] };
    return null;
  }
  if (platform === "xiaohongshu") {
    const a = document.querySelector('a[href*="/user/profile/"]');
    if (a?.href) {
      const m = a.href.match(/\/user\/profile\/([A-Za-z0-9]{16,40})/);
      if (m) return { profileUrl: `https://www.xiaohongshu.com/user/profile/${m[1]}`, platformUserId: m[1] };
    }
    try {
      const st = window.__INITIAL_STATE__;
      const noteMap = st?.note?.noteDetailMap?._rawValue || st?.note?.noteDetailMap || {};
      for (const v of Object.values(noteMap)) {
        const uid = v?.note?.user?.userId;
        if (uid) return { profileUrl: `https://www.xiaohongshu.com/user/profile/${uid}`, platformUserId: String(uid) };
      }
    } catch {}
    return null;
  }
  return null;
}

async function runSingleRadarTask(cfg, task) {
  let tabId = null;
  try {
    let targetUrl = task.profileUrl;
    const isSinglePostUrl =
      (task.platform === "douyin" && /\/(?:video|note)\/\d+/.test(targetUrl)) ||
      (task.platform === "xiaohongshu" && /\/(?:explore|discovery\/item)\//.test(targetUrl));

    const tab = await chrome.tabs.create({ url: targetUrl, active: false });
    tabId = tab.id;
    const loaded = await waitForTabComplete(tabId, 20000);
    if (!loaded) {
      return { status: "error", error: "后台巡检标签页提前关闭" };
    }
    await sleep(3000 + Math.floor(Math.random() * 1400));

    let resolvedProfile = null;
    if (isSinglePostUrl) {
      const r1 = await chrome.scripting.executeScript({
        target: { tabId },
        world: "MAIN",
        func: extractAuthorProfileUrlInPage,
        args: [task.platform],
      });
      resolvedProfile = r1?.[0]?.result || null;
      if (!resolvedProfile?.profileUrl) {
        return {
          status: "needs_login",
          error: "未能从该作品页识别出博主主页（请先在 Chrome 登录该平台，或直接粘贴博主主页链接）",
        };
      }
      // Navigate the same background tab to the author's real profile page.
      await chrome.tabs.update(tabId, { url: resolvedProfile.profileUrl });
      await waitForTabComplete(tabId, 20000);
      await sleep(3200 + Math.floor(Math.random() * 1400));
    }

    // Polite human-like dwell & smooth scrolling (extra gentle for Xiaohongshu & X).
    if (task.platform === "xiaohongshu") {
      await sleep(1600 + Math.floor(Math.random() * 1800));
      await chrome.scripting.executeScript({
        target: { tabId },
        func: () => { try { window.scrollBy({ top: 320, behavior: "smooth" }); } catch {} },
      }).catch(() => {});
      await sleep(1100 + Math.floor(Math.random() * 700));
      await chrome.scripting.executeScript({
        target: { tabId },
        func: () => { try { window.scrollBy({ top: 360, behavior: "smooth" }); } catch {} },
      }).catch(() => {});
      await sleep(1300 + Math.floor(Math.random() * 800));
    } else if (task.platform === "x_article") {
      // extractXProfileInPage performs its own incremental scroll-and-harvest so top tweets stay captured.
      await sleep(1400 + Math.floor(Math.random() * 800));
    } else {
      await chrome.scripting.executeScript({
        target: { tabId },
        func: () => { try { window.scrollBy(0, 680); } catch {} },
      }).catch(() => {});
      await sleep(1600);
    }

    const maxItems = Number(task.maxItems) > 0 ? Number(task.maxItems) : 16;
    const extractor = task.platform === "xiaohongshu"
      ? extractXiaohongshuProfileInPage
      : (task.platform === "x_article" ? extractXProfileInPage : extractDouyinProfileInPage);
    const results = await chrome.scripting.executeScript({
      target: { tabId },
      world: "MAIN",
      func: extractor,
      args: [maxItems],
    });
    const out = results?.[0]?.result;
    if (!out || typeof out !== "object") {
      return { status: "error", error: "页面数据提取返回空结果" };
    }
    if (resolvedProfile) {
      out.profile = {
        ...(out.profile || {}),
        name: out.profile?.name || resolvedProfile.name || "",
        profileUrl: resolvedProfile.profileUrl,
        platformUserId: resolvedProfile.platformUserId || out.profile?.platformUserId || "",
      };
    }
    return out;
  } catch (err) {
    return { status: "error", error: err?.message || String(err) };
  } finally {
    if (tabId !== null) {
      await chrome.tabs.remove(tabId).catch(() => {});
    }
  }
}

export async function pollRadarOnce(loadConfig, { force = false } = {}) {
  if (radarBusy) return { ok: true, busy: true };
  const now = Date.now();
  xhsRunTimestamps = xhsRunTimestamps.filter((ts) => now - ts < 3600 * 1000);
  if (!force && now - lastDouyinAt < DOUYIN_COOLDOWN_MS && now < nextXhsAllowedAt) {
    return { ok: true, cooldown: true };
  }
  const cfg = await loadConfig();
  const base = normalizeBase(cfg?.clientUrl);
  if (!base || !cfg?.clipToken) {
    return { ok: false, error: "unpaired" };
  }
  let parsedBase;
  try {
    parsedBase = new URL(base);
    if (parsedBase.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(parsedBase.hostname)) {
      return { ok: false, error: "non-local" };
    }
  } catch {
    return { ok: false, error: "bad-url" };
  }

  radarBusy = true;
  try {
    // Check local cooldown before pulling a task so we don't lease and drop it.
    const nowCheck = Date.now();
    const xhsCooling = !force && (nowCheck < nextXhsAllowedAt || xhsRunTimestamps.length >= XHS_MAX_PER_HOUR);
    const dyCooling = !force && (nowCheck - lastDouyinAt < DOUYIN_COOLDOWN_MS);
    const xCooling = !force && (nowCheck - lastXAt < X_COOLDOWN_MS);
    const skipList = [];
    if (xhsCooling) skipList.push("xiaohongshu");
    if (dyCooling) skipList.push("douyin");
    if (xCooling) skipList.push("x_article");
    if (skipList.length >= 3) {
      return { ok: true, cooldown: true };
    }
    const qs = new URLSearchParams({ v: WORKER_VERSION });
    if (skipList.length) qs.set("skip", skipList.join(","));

    const nextResp = await fetch(`${parsedBase.origin}/api/viral/radar/worker/next?${qs.toString()}`, {
      method: "GET",
      credentials: "omit",
      signal: AbortSignal.timeout(8000),
      headers: {
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
    }).catch(() => null);
    if (!nextResp || !nextResp.ok) {
      return { ok: false, offline: true };
    }
    const nextData = await nextResp.json().catch(() => ({}));
    const task = nextData?.task || null;
    if (!task || !task.accountId || !task.profileUrl) {
      return { ok: true, idle: true };
    }

    const extracted = await runSingleRadarTask(cfg, task);
    await fetch(`${parsedBase.origin}/api/viral/radar/worker/report`, {
      method: "POST",
      credentials: "omit",
      signal: AbortSignal.timeout(15000),
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
        "X-Handraw-Worker-Version": WORKER_VERSION,
      },
      body: JSON.stringify({
        accountId: task.accountId,
        workerVersion: WORKER_VERSION,
        status: extracted.status || "ok",
        error: extracted.error || "",
        profile: extracted.profile || null,
        posts: Array.isArray(extracted.posts) ? extracted.posts : [],
      }),
    }).catch(() => {});

    const finNow = Date.now();
    if (task.platform === "xiaohongshu") {
      xhsRunTimestamps.push(finNow);
      nextXhsAllowedAt = finNow + XHS_MIN_COOLDOWN_MS + Math.floor(Math.random() * (XHS_MAX_COOLDOWN_MS - XHS_MIN_COOLDOWN_MS));
    } else if (task.platform === "x_article") {
      lastXAt = finNow;
      if ((extracted.status || "ok") === "ok") {
        setTimeout(() => void pollRadarOnce(loadConfig, { force: false }), X_COOLDOWN_MS + 1500);
      }
    } else {
      lastDouyinAt = finNow;
      if ((extracted.status || "ok") === "ok") {
        setTimeout(() => void pollRadarOnce(loadConfig, { force: false }), DOUYIN_COOLDOWN_MS + 1500);
      }
    }
    return { ok: true, ran: task.accountId, status: extracted.status || "ok", count: (extracted.posts || []).length };
  } finally {
    radarBusy = false;
  }
}

export function initRadarWorker(loadConfig) {
  const ensureAlarm = () => {
    try {
      chrome.alarms.create(RADAR_ALARM_NAME, { periodInMinutes: 1 });
    } catch {}
  };
  ensureAlarm();
  chrome.runtime.onInstalled.addListener(() => {
    ensureAlarm();
    void pollRadarOnce(loadConfig, { force: true });
  });
  chrome.runtime.onStartup.addListener(() => {
    ensureAlarm();
    void pollRadarOnce(loadConfig, { force: true });
  });
  chrome.alarms.onAlarm.addListener((alarm) => {
    if (alarm?.name === RADAR_ALARM_NAME) {
      void pollRadarOnce(loadConfig, { force: false });
    }
  });
  // Immediate initial heartbeat on service worker wake-up.
  void pollRadarOnce(loadConfig, { force: false });
}
