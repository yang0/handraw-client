// Polite Bookmark / Favorites Sync Worker for Handraw Clipper (#865).
// Uses the user's real logged-in Chrome browser (serial 1 job at a time)
// to import forgotten bookmarks from X, Xiaohongshu, Bilibili, and Douyin into the Viral Vault.

import { openBackgroundTab } from "./bg-tab.js";

const BOOKMARK_ALARM_NAME = "handraw-bookmark-poll";
let bookmarkBusy = false;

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
      if (chrome.runtime.lastError) finish(false);
      else if (tab && tab.status === "complete") finish(true);
    });
  });
}

async function reportProgress(base, token, jobId, percent, stageLabel) {
  try {
    await fetch(`${base}/api/viral/bookmarks/worker/progress`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": token,
      },
      body: JSON.stringify({ jobId, percent, stageLabel }),
    });
  } catch {}
}

async function reportResult(base, token, payload) {
  try {
    await fetch(`${base}/api/viral/bookmarks/worker/report`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": token,
      },
      body: JSON.stringify(payload),
    });
  } catch {}
}

// --- In-page extractors (executed in page MAIN world) ---

async function extractXBookmarksInPage(maxItems) {
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const txt = (document.body?.innerText || "").slice(0, 2000);
  if (/Sign in to X|Log in to X|登录 X/.test(txt) && !document.querySelector('article[data-testid="tweet"]')) {
    return { status: "needs_login", error: "请先在 Chrome 登录 X（Twitter），再同步书签" };
  }
  const byUrl = new Map();
  const parseMetric = (raw) => {
    const s = String(raw || "").replace(/[,\s]/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*([kmbw万亿])?/i);
    if (!m) return 0;
    let n = parseFloat(m[1]);
    const u = (m[2] || "").toLowerCase();
    if (u === "k") n *= 1e3;
    else if (u === "m") n *= 1e6;
    else if (u === "w" || u === "万") n *= 1e4;
    else if (u === "b" || u === "亿") n *= 1e8;
    return Math.round(n);
  };

  for (let step = 0; step < 10 && byUrl.size < maxItems; step++) {
    for (const art of document.querySelectorAll('article[data-testid="tweet"]')) {
      const linkEl = art.querySelector('a[href*="/status/"]');
      const href = linkEl ? new URL(linkEl.getAttribute("href"), "https://x.com").href.split("?")[0] : "";
      if (!href || byUrl.has(href)) continue;
      const bodyEl = art.querySelector('[data-testid="tweetText"]');
      const bodyText = (bodyEl?.innerText || "").trim();
      const userEl = art.querySelector('[data-testid="User-Name"]');
      const userLines = (userEl?.innerText || "").split("\n").map((s) => s.trim()).filter(Boolean);
      const authorName = userLines[0] || "";
      const authorHandle = (userLines.find((s) => s.startsWith("@")) || "").replace(/^@/, "");
      const imgEl = art.querySelector('[data-testid="tweetPhoto"] img, video[poster]');
      const coverUrl = imgEl?.getAttribute("src") || imgEl?.getAttribute("poster") || "";
      const timeEl = art.querySelector("time");
      const publishedAt = timeEl?.getAttribute("datetime") || "";
      const metricOf = (sel) => parseMetric(art.querySelector(sel)?.getAttribute("aria-label") || art.querySelector(sel)?.innerText || "");
      byUrl.set(href, {
        title: bodyText.slice(0, 56) || `${authorName || "X"} 书签`,
        summary: bodyText.slice(0, 260),
        rawText: bodyText.slice(0, 2000),
        sourceUrl: href,
        authorName,
        authorHandle,
        coverUrl,
        folder: "X 书签",
        contentType: art.querySelector("video") ? "video" : "article",
        publishedAt,
        metrics: {
          likes: metricOf('[data-testid="like"]'),
          comments: metricOf('[data-testid="reply"]'),
          shares: metricOf('[data-testid="retweet"]'),
          collects: metricOf('[data-testid="bookmark"]'),
        },
      });
      if (byUrl.size >= maxItems) break;
    }
    window.scrollBy(0, window.innerHeight * 1.6);
    await wait(1200);
  }
  return { status: "ok", items: Array.from(byUrl.values()) };
}

async function extractBilibiliFavsInPage(maxItems) {
  try {
    const navResp = await fetch("https://api.bilibili.com/x/web-interface/nav", { credentials: "include" });
    const nav = await navResp.json();
    const mid = nav?.data?.mid;
    if (!mid || !nav?.data?.isLogin) {
      return { status: "needs_login", error: "请先在 Chrome 登录 B站网页版，再同步收藏夹" };
    }
    const listResp = await fetch(`https://api.bilibili.com/x/v3/fav/folder/created/list-all?up_mid=${mid}`, { credentials: "include" });
    const listData = await listResp.json();
    const folders = listData?.data?.list || [];
    const items = [];
    const seen = new Set();
    for (const f of folders) {
      if (items.length >= maxItems) break;
      const folderName = String(f.title || "B站收藏夹").trim();
      const ps = Math.min(20, Math.max(1, maxItems - items.length));
      const resResp = await fetch(`https://api.bilibili.com/x/v3/fav/resource/list?media_id=${f.id}&pn=1&ps=${ps}&order=mtime&type=0`, { credentials: "include" });
      const resData = await resResp.json();
      const medias = resData?.data?.medias || [];
      for (const m of medias) {
        if (!m?.bvid || seen.has(m.bvid) || m.title === "已失效视频") continue;
        seen.add(m.bvid);
        items.push({
          title: String(m.title || "").trim(),
          summary: String(m.intro || "").trim().slice(0, 240),
          sourceUrl: `https://www.bilibili.com/video/${m.bvid}`,
          authorName: String(m.upper?.name || "").trim(),
          coverUrl: String(m.cover || "").replace(/^http:/, "https:"),
          folder: folderName,
          contentType: "video",
          publishedAt: m.fav_time ? new Date(m.fav_time * 1000).toISOString() : "",
          metrics: {
            views: Number(m.cnt_info?.play || 0),
            collects: Number(m.cnt_info?.collect || 0),
            comments: Number(m.cnt_info?.danmaku || 0),
            durationSec: Number(m.duration || 0),
          },
        });
        if (items.length >= maxItems) break;
      }
    }
    return { status: "ok", items };
  } catch (err) {
    return { status: "error", error: String(err?.message || err) };
  }
}

async function extractXhsFavsInPage(maxItems) {
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const bodyTxt = (document.body?.innerText || "").slice(0, 2000);
  if (/登录后查看|扫码登录/.test(bodyTxt) && !document.querySelector("section.note-item")) {
    return { status: "needs_login", error: "请先在 Chrome 登录小红书网页版，再同步收藏夹" };
  }
  // Click "收藏" tab if present
  for (const tab of document.querySelectorAll('.reds-tab-item, [role="tab"], .sub-tab-list div, span')) {
    if ((tab.textContent || "").trim() === "收藏") {
      try { tab.click(); await wait(1600); break; } catch {}
    }
  }
  const byUrl = new Map();
  for (let step = 0; step < 8 && byUrl.size < maxItems; step++) {
    for (const card of document.querySelectorAll("section.note-item")) {
      const a = card.querySelector('a.cover, a[href*="/explore/"], a[href*="/discovery/item/"]');
      const rawHref = a?.getAttribute("href") || "";
      if (!rawHref) continue;
      const href = new URL(rawHref, "https://www.xiaohongshu.com").href;
      const key = href.split("?")[0];
      if (byUrl.has(key)) continue;
      const title = (card.querySelector(".title, .footer .title span")?.innerText || "").trim();
      const author = (card.querySelector(".author .name, .name")?.innerText || "").trim();
      const cover = card.querySelector("img")?.getAttribute("src") || "";
      byUrl.set(key, {
        title: title || "小红书收藏笔记",
        summary: title,
        sourceUrl: href,
        authorName: author,
        coverUrl: cover,
        folder: "小红书收藏",
        contentType: card.querySelector(".play-icon") ? "video" : "note",
        metrics: {},
      });
      if (byUrl.size >= maxItems) break;
    }
    window.scrollBy(0, window.innerHeight * 1.6);
    await wait(1200);
  }
  return { status: "ok", items: Array.from(byUrl.values()) };
}

async function extractDouyinFavsInPage(maxItems) {
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const bodyTxt = (document.body?.innerText || "").slice(0, 2000);
  if (/扫码登录|登录后即可查看/.test(bodyTxt) && !document.querySelector('a[href*="/video/"]')) {
    return { status: "needs_login", error: "请先在 Chrome 登录抖音网页版，再同步收藏夹" };
  }
  const byUrl = new Map();
  for (let step = 0; step < 8 && byUrl.size < maxItems; step++) {
    for (const a of document.querySelectorAll('a[href*="/video/"], a[href*="/note/"]')) {
      const href = new URL(a.getAttribute("href"), "https://www.douyin.com").href.split("?")[0];
      if (byUrl.has(href)) continue;
      const title = (a.innerText || a.getAttribute("title") || "").trim().replace(/\n+/g, " ").slice(0, 90);
      const cover = a.querySelector("img")?.getAttribute("src") || "";
      byUrl.set(href, {
        title: title || "抖音收藏视频",
        summary: title,
        sourceUrl: href,
        coverUrl: cover,
        folder: "抖音收藏",
        contentType: href.includes("/note/") ? "note" : "video",
        metrics: {},
      });
      if (byUrl.size >= maxItems) break;
    }
    window.scrollBy(0, window.innerHeight * 1.5);
    await wait(1200);
  }
  return { status: "ok", items: Array.from(byUrl.values()) };
}

async function runBookmarkJob(base, token, job) {
  const targetMap = {
    x_article: { url: "https://x.com/i/bookmarks", fn: extractXBookmarksInPage, label: "X 书签" },
    bilibili: { url: "https://space.bilibili.com/", fn: extractBilibiliFavsInPage, label: "B站收藏夹" },
    xiaohongshu: { url: "https://www.xiaohongshu.com/user/profile/me", fn: extractXhsFavsInPage, label: "小红书收藏" },
    douyin: { url: "https://www.douyin.com/user/self?showTab=favorite_collection", fn: extractDouyinFavsInPage, label: "抖音收藏" },
  };
  const cfg = targetMap[job.platform];
  if (!cfg) {
    await reportResult(base, token, { jobId: job.id, status: "error", error: `暂不支持平台 ${job.platform}` });
    return;
  }

  let tab = null;
  let cleanupBgTab = null;
  try {
    await reportProgress(base, token, job.id, 35, `正在打开${cfg.label}页面…`);
    const handle = await openBackgroundTab(cfg.url);
    cleanupBgTab = handle?.cleanup || null;
    tab = handle?.tab || null;
    if (!tab?.id) {
      await reportResult(base, token, { jobId: job.id, status: "error", error: `打开${cfg.label}后台标签页失败` });
      return;
    }
    await waitForTabComplete(tab.id, 20000);
    await sleep(2200);
    await reportProgress(base, token, job.id, 62, `正在读取${cfg.label}列表（最多 ${job.maxItems || 60} 条）…`);

    const [{ result }] = await chrome.scripting.executeScript({
      target: { tabId: tab.id },
      world: "MAIN",
      func: cfg.fn,
      args: [Number(job.maxItems || 60)],
    });
    if (!result) {
      await reportResult(base, token, { jobId: job.id, status: "error", error: "未获取到页面收藏夹数据" });
      return;
    }
    await reportResult(base, token, {
      jobId: job.id,
      status: result.status || "ok",
      error: result.error || "",
      items: Array.isArray(result.items) ? result.items : [],
    });
  } catch (err) {
    await reportResult(base, token, { jobId: job.id, status: "error", error: String(err?.message || err) });
  } finally {
    if (cleanupBgTab) {
      try { await cleanupBgTab(); } catch {}
    } else if (tab?.id) {
      try { await chrome.tabs.remove(tab.id); } catch {}
    }
  }
}

export async function pollBookmarkSyncOnce(loadConfig) {
  if (bookmarkBusy) return;
  const cfg = await loadConfig();
  const base = normalizeBase(cfg?.clientUrl);
  const token = String(cfg?.clipToken || "").trim();
  if (!base || !token) return;

  bookmarkBusy = true;
  try {
    const resp = await fetch(`${base}/api/viral/bookmarks/worker/next`, {
      method: "GET",
      headers: { "X-Handraw-Clip-Token": token },
    });
    if (!resp.ok) return;
    const data = await resp.json();
    const job = data?.job;
    if (!job?.id) return;
    await runBookmarkJob(base, token, job);
  } catch {
    // ignore transient offline errors
  } finally {
    bookmarkBusy = false;
  }
}

export function initBookmarkWorker(loadConfig) {
  try {
    chrome.alarms.create(BOOKMARK_ALARM_NAME, { periodInMinutes: 0.5 });
    chrome.alarms.onAlarm.addListener((alarm) => {
      if (alarm?.name === BOOKMARK_ALARM_NAME) {
        void pollBookmarkSyncOnce(loadConfig);
      }
    });
  } catch {}
  setTimeout(() => void pollBookmarkSyncOnce(loadConfig), 4000);
}
