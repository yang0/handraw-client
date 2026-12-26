import { openBackgroundTab } from "./bg-tab.js";
import { initRadarWorker, pollRadarOnce } from "./radar-worker.js";
import { initDeepFetchWorker, pollDeepFetchOnce, extractYouTubePostDeepInPage } from "./deepfetch-worker.js";
import { initBookmarkWorker, pollBookmarkSyncOnce } from "./bookmark-worker.js";

const MENU_ID = "handraw-clip-inspiration";
const DEFAULT_CONFIG = {
  clientUrl: "http://127.0.0.1:18520",
  clipToken: "",
  siteBase: "https://handraw-style.com",
  siteToken: "",
  autoOrganize: true,
};

async function loadBundledDefaults() {
  try {
    const resp = await fetch(chrome.runtime.getURL("defaults.json"), { cache: "no-store" });
    if (!resp.ok) return {};
    const data = await resp.json();
    return data && typeof data === "object" ? data : {};
  } catch {
    return {};
  }
}

async function loadConfig() {
  const [stored, bundled] = await Promise.all([
    chrome.storage.local.get(["config", "lastBundledToken"]),
    loadBundledDefaults(),
  ]);
  const saved = stored.config || {};
  const bundledToken = String(bundled.clipToken || "").trim();
  const bundledUrl = normalizeBase(bundled.clientUrl || "");
  const bundledSite = normalizeBase(bundled.siteBase || "");

  const merged = {
    ...DEFAULT_CONFIG,
    ...(bundledUrl ? { clientUrl: bundledUrl } : {}),
    ...(bundledSite ? { siteBase: bundledSite } : {}),
    ...(bundledToken ? { clipToken: bundledToken } : {}),
    ...saved,
  };

  // Auto-adopt pre-paired token on fresh install or when rotated by the local
  // desktop client (without clobbering an explicit manual user override) (#185).
  const savedToken = String(saved.clipToken || "").trim();
  const lastBundled = String(stored.lastBundledToken || "").trim();
  if (bundledToken && (!savedToken || (lastBundled && savedToken === lastBundled && bundledToken !== lastBundled))) {
    merged.clipToken = bundledToken;
    if (bundledUrl) merged.clientUrl = bundledUrl;
    if (bundledSite && !saved.siteBase) merged.siteBase = bundledSite;
    await chrome.storage.local.set({ config: merged, lastBundledToken: bundledToken });
  }
  return merged;
}

async function saveConfig(next) {
  const merged = { ...(await loadConfig()), ...next };
  await chrome.storage.local.set({ config: merged });
  return merged;
}

async function recordClip(entry) {
  const { recentClips = [] } = await chrome.storage.local.get("recentClips");
  const next = [entry, ...recentClips].slice(0, 12);
  await chrome.storage.local.set({ recentClips: next });
}

function normalizeBase(url) {
  return String(url || "").trim().replace(/\/api\/inspirations\/clip\/?$/i, "").replace(/\/+$/, "");
}

async function pingLocalClient(cfg) {
  const base = normalizeBase(cfg.clientUrl);
  if (!base || !cfg.clipToken) {
    return { ok: false, error: "未配置本机客户端地址或配对 Token" };
  }
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 3500);
  try {
    const resp = await fetch(`${base}/api/inspirations/clip/ping`, {
      method: "GET",
      headers: {
        "X-Handraw-Clip-Token": cfg.clipToken,
      },
      signal: ctrl.signal,
    });
    if (!resp.ok) {
      return { ok: false, error: resp.status === 403 ? "配对 Token 无效，请从手绘风客户端复制最新 Token" : `客户端返回 HTTP ${resp.status}` };
    }
    const data = await resp.json();
    return { ok: Boolean(data?.ok), version: data?.version || "", loggedIn: Boolean(data?.loggedIn) };
  } catch (err) {
    return { ok: false, error: err?.name === "AbortError" ? "连接本机客户端超时" : "未检测到运行中的手绘风客户端" };
  } finally {
    clearTimeout(timer);
  }
}

async function sendToLocalClient(cfg, payload) {
  const base = normalizeBase(cfg.clientUrl);
  if (!base || !cfg.clipToken) {
    return { ok: false, error: "未配置本机客户端地址或配对 Token" };
  }
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 20000);
  try {
    const resp = await fetch(`${base}/api/inspirations/clip`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Handraw-Clip-Token": cfg.clipToken,
      },
      body: JSON.stringify({
        ...payload,
        autoOrganize: typeof payload.autoOrganize === "boolean" ? payload.autoOrganize : (cfg.autoOrganize !== false),
      }),
      signal: ctrl.signal,
    });
    const text = await resp.text();
    let data = {};
    try { data = JSON.parse(text); } catch {}
    if (!resp.ok) {
      return {
        ok: false,
        status: resp.status,
        error: data?.error || (resp.status === 403 ? "配对 Token 不匹配" : `HTTP ${resp.status}`),
      };
    }
    return { ok: true, channel: "local", item: data.item || null, imageWarning: data.imageWarning || "" };
  } catch (err) {
    return { ok: false, error: err?.name === "AbortError" ? "本地接口响应超时" : "无法连接本机客户端" };
  } finally {
    clearTimeout(timer);
  }
}

async function sendToCloudFallback(cfg, payload) {
  const base = normalizeBase(cfg.siteBase || "https://handraw-style.com");
  const token = String(cfg.siteToken || "").trim();
  if (!base || !token) {
    return { ok: false, error: "未配置云端 Token" };
  }
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 15000);
  try {
    const resp = await fetch(`${base}/api/me/inspirations/clip`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Authorization": `Bearer ${token}`,
      },
      body: JSON.stringify(payload),
      signal: ctrl.signal,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      return { ok: false, error: data?.error || `云端返回 HTTP ${resp.status}` };
    }
    return { ok: true, channel: "cloud", item: data.clip || data.item || null };
  } catch (err) {
    return { ok: false, error: err?.message || "云端暂存失败" };
  } finally {
    clearTimeout(timer);
  }
}

async function flashBadge(ok) {
  try {
    await chrome.action.setBadgeText({ text: ok ? "OK" : "!" });
    await chrome.action.setBadgeBackgroundColor({ color: ok ? "#286E49" : "#B8332A" });
    setTimeout(() => {
      chrome.action.setBadgeText({ text: "" }).catch(() => {});
    }, 3000);
  } catch {}
}

async function showPageToast(tabId, message, isError = false) {
  if (!tabId) return;
  try {
    await chrome.scripting.executeScript({
      target: { tabId },
      args: [message, isError],
      func: (msg, err) => {
        const id = "handraw-clipper-toast";
        const old = document.getElementById(id);
        if (old) old.remove();
        const box = document.createElement("div");
        box.id = id;
        box.textContent = msg;
        Object.assign(box.style, {
          position: "fixed",
          right: "20px",
          bottom: "20px",
          zIndex: "2147483647",
          padding: "10px 16px",
          borderRadius: "10px",
          background: err ? "#B8332A" : "#1E1B18",
          color: "#FFFDF9",
          fontFamily: '"PingFang SC", "Microsoft YaHei", system-ui, sans-serif',
          fontSize: "13px",
          fontWeight: "600",
          boxShadow: "0 8px 24px rgba(0,0,0,0.22)",
          border: "1px solid rgba(255,253,249,0.16)",
        });
        document.body.appendChild(box);
        setTimeout(() => box.remove(), 3200);
      },
    });
  } catch {}
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

const MAX_CLIP_IMAGE_BYTES = 10 * 1024 * 1024;

function arrayBufferToBase64(buf) {
  const bytes = new Uint8Array(buf);
  let bin = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode.apply(null, bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

// Fetch the target image inside Chrome's network context (inheriting browser
// proxy extensions & session cookies for ChatGPT/authenticated assets) and pass
// it as a data URL so the local desktop client never hits 403 or proxy gaps (#193, #221).
async function fetchImageAsDataUrl(imageUrl, extraHeaders = null) {
  const url = String(imageUrl || "").trim();
  if (!/^https?:\/\//i.test(url)) return "";
  const isChatGPTOrigin = /^https:\/\/(?:chatgpt\.com|chat\.openai\.com)\//i.test(url);
  const needsAuthCookies =
    isChatGPTOrigin ||
    /^https:\/\/[^/]*\.oaiusercontent\.com\//i.test(url) ||
    /^https:\/\/(?:mp\.weixin\.qq\.com|mmbiz\.qpic\.cn)\//i.test(url);
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 12000);
  try {
    const fetchOpts = {
      method: "GET",
      credentials: needsAuthCookies ? "include" : "omit",
      referrerPolicy: /^https:\/\/(?:mmbiz\.qpic\.cn|[^/]*\.zhimg\.com)\//i.test(url) ? "no-referrer" : "strict-origin-when-cross-origin",
      cache: "force-cache",
      signal: ctrl.signal,
    };
    if (isChatGPTOrigin && extraHeaders && typeof extraHeaders === "object") {
      fetchOpts.headers = extraHeaders;
    }
    const resp = await fetch(url, fetchOpts);
    if (!resp.ok) return "";
    const ct = String(resp.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
    if (ct && !ct.startsWith("image/") && ct !== "application/octet-stream") return "";
    const buf = await resp.arrayBuffer();
    if (!buf || buf.byteLength < 16 || buf.byteLength > MAX_CLIP_IMAGE_BYTES) return "";
    const mime = ct && ct.startsWith("image/") ? ct : "image/png";
    return `data:${mime};base64,${arrayBufferToBase64(buf)}`;
  } catch {
    return "";
  } finally {
    clearTimeout(timer);
  }
}

function mergeMainAndReplies(mainText, replyTexts) {
  const cleanMain = String(mainText || "").trim();
  const cleanReplies = (replyTexts || []).map((t) => String(t || "").trim()).filter(Boolean);
  if (!cleanReplies.length) return cleanMain;
  if (!cleanMain) return cleanReplies.join("\n\n");
  return `[主推文]\n${cleanMain}\n\n[作者评论区补充]\n${cleanReplies.join("\n\n")}`;
}

// Serialize background detail-tab reply fetches so rapid clicking on multiple X
// posts never opens competing throttled tabs that time out (#222).
let bgTabQueueTail = Promise.resolve();
function runSerializedBgTab(fn) {
  const next = bgTabQueueTail.then(fn, fn);
  bgTabQueueTail = next.catch(() => {});
  return next;
}

async function fetchTweetAndAuthorRepliesViaBgTab(sourceUrl, expectedAuthor) {
  if (!/^https:\/\/(?:x|twitter)\.com\/[^/]+\/status\/\d+/i.test(String(sourceUrl || ""))) {
    return null;
  }
  return runSerializedBgTab(() => _fetchTweetAndAuthorRepliesViaBgTabImpl(sourceUrl, expectedAuthor));
}

async function _fetchTweetAndAuthorRepliesViaBgTabImpl(sourceUrl, expectedAuthor) {
  const statusIdMatch = String(sourceUrl).match(/\/status\/(\d+)/i);
  const statusId = statusIdMatch ? statusIdMatch[1] : "";
  let bgTab = null;
  let cleanupBgTab = null;
  try {
    const handle = await openBackgroundTab(sourceUrl);
    cleanupBgTab = handle.cleanup;
    bgTab = handle.tab;
    if (!bgTab?.id) return null;

    const deadline = Date.now() + 14000;
    let firstMainSeenAt = 0;
    let scrolledSteps = 0;
    let lastSnapshot = null;

    while (Date.now() < deadline) {
      await sleep(500);
      const wantScroll = firstMainSeenAt > 0 && (
        (scrolledSteps === 0 && Date.now() - firstMainSeenAt >= 1500) ||
        (scrolledSteps === 1 && Date.now() - firstMainSeenAt >= 3200)
      );
      if (wantScroll) scrolledSteps++;

      let execRes = null;
      try {
        execRes = await chrome.scripting.executeScript({
          target: { tabId: bgTab.id },
          args: [statusId, String(expectedAuthor || ""), wantScroll],
          func: async (targetId, wantAuthor, doScroll) => {
            const showMoreRe = /^(显示更多|Show more|もっと見る|もっと表示|Mostrar más|Voir plus|Mehr anzeigen)$/i;
            const showRepliesRe = /^(显示更多回复|Show more replies|Show additional replies|显示其他回复|Show probable spam|Show)$/i;
            const discoverMoreRe = /^(Discover more|发现更多|More posts|相关帖子|更多帖子|You might also like|你可能还喜欢)$/i;
            const normHandle = (h) => String(h || "").trim().toLowerCase().replace(/^@/, "");

            const isInsideQuoted = (node, art) => {
              const primaryUser = art.querySelector('[data-testid="User-Name"]');
              let cur = node.parentElement;
              while (cur && cur !== art) {
                if (cur.getAttribute("data-testid") === "quoteTweet") return true;
                if (cur.getAttribute("role") === "link" && cur.getAttribute("tabindex") === "0") {
                  const nestedUser = cur.querySelector('[data-testid="User-Name"]');
                  if (nestedUser && nestedUser !== primaryUser) return true;
                }
                cur = cur.parentElement;
              }
              return false;
            };

            const getHandle = (art) => {
              const box = art.querySelector('[data-testid="User-Name"]');
              if (box) {
                const m = (box.innerText || "").match(/@[A-Za-z0-9_]+/);
                if (m) return m[0];
              }
              return "";
            };

            const getCanonicalUrl = (art) => {
              const tEl = art.querySelector("time");
              const tLink = tEl ? tEl.closest('a[href*="/status/"]') : null;
              const link = tLink || art.querySelector('a[href*="/status/"]');
              if (!link?.href) return "";
              try {
                const u = new URL(link.href);
                const m = u.pathname.match(/^\/([^/]+)\/status\/(\d+)/);
                return m ? `https://x.com/${m[1]}/status/${m[2]}` : "";
              } catch {
                return "";
              }
            };

            const readText = (art) => {
              const all = Array.from(art.querySelectorAll('[data-testid="tweetText"]'));
              const own = all.filter((n) => !isInsideQuoted(n, art));
              const use = own.length > 0 ? own : all.slice(0, 1);
              return use
                .map((n) => (n.innerText || n.textContent || "").trim())
                .filter(Boolean)
                .join("\n\n");
            };

            const expandSafe = (art) => {
              const ctrl = art.querySelector('[data-testid="tweet-text-show-more-link"]') ||
                Array.from(art.querySelectorAll('button, [role="button"]')).find((el) => showMoreRe.test((el.textContent || "").trim()));
              if (ctrl && !(ctrl.tagName === "A" && ctrl.getAttribute("href")) && !ctrl.closest("a[href]")) {
                ctrl.click();
                return true;
              }
              return false;
            };

            const hitDiscoverBoundary = (prevArt, nextArt) => {
              const c1 = prevArt.closest('[data-testid="cellInnerDiv"]');
              const c2 = nextArt.closest('[data-testid="cellInnerDiv"]');
              if (!c1 || !c2 || c1.parentElement !== c2.parentElement) return false;
              let cur = c1.nextElementSibling;
              let steps = 0;
              while (cur && cur !== c2 && steps < 12) {
                const txt = (cur.innerText || cur.textContent || "").trim();
                if (txt && txt.length < 40 && discoverMoreRe.test(txt)) return true;
                cur = cur.nextElementSibling;
                steps++;
              }
              return false;
            };

            if (doScroll) {
              // Expand "Show more replies" controls before scrolling further
              for (const b of document.querySelectorAll('button, [role="button"]')) {
                const txt = (b.textContent || "").trim();
                if (txt && txt.length < 40 && showRepliesRe.test(txt)) {
                  try { b.click(); } catch {}
                }
              }
              window.scrollBy(0, 750);
              await new Promise((r) => setTimeout(r, 400));
            }

            const articles = Array.from(document.querySelectorAll('article[data-testid="tweet"]'));
            if (!articles.length) return { ready: false, count: 0 };

            let mainIdx = 0;
            if (targetId) {
              const foundIdx = articles.findIndex((a) => Boolean(a.querySelector(`a[href*="/status/${targetId}"]`)));
              if (foundIdx >= 0) mainIdx = foundIdx;
            }
            const mainArt = articles[mainIdx];
            const authorHandle = getHandle(mainArt) || wantAuthor;
            const wantNorm = normHandle(authorHandle || wantAuthor);

            const isReplyingToOther = (art) => {
              const tweetTextEl = art.querySelector('[data-testid="tweetText"]');
              for (const el of art.querySelectorAll("div, span")) {
                if (tweetTextEl && (el === tweetTextEl || tweetTextEl.contains(el) || el.contains(tweetTextEl))) continue;
                if (isInsideQuoted(el, art)) continue;
                const txt = (el.textContent || "").trim();
                if (!txt || txt.length > 120) continue;
                if (!/(?:Replying to|回复)\s+@/i.test(txt)) continue;
                const handles = Array.from(txt.matchAll(/@([A-Za-z0-9_]{1,30})/g)).map((m) => m[1].toLowerCase());
                if (handles.some((h) => !wantNorm || h !== wantNorm)) return true;
              }
              return false;
            };
            const isChatterReply = (txt) => {
              const s = String(txt || "").trim();
              if (!s || s.length < 6) return true;
              const lm = s.match(/^@([A-Za-z0-9_]{1,30})\b/);
              if (lm && (!wantNorm || lm[1].toLowerCase() !== wantNorm)) return true;
              if (s.length <= 100 && !/(prompt|提示词|咒语|构图|光影|9:16|3:4|16:9|photorealistic|illustration|poster|portrait)/i.test(s)
                  && /^(?:thanks|thank\s*you|thx|haha|lol|glad\s+you|welcome|cheers|谢谢|多谢|感谢|哈哈|是的呢|对的|不错|确实|点个关注)/i.test(s)) {
                return true;
              }
              return false;
            };
            let clickedExpand = expandSafe(mainArt);
            const authorReplyArts = [];
            let prevArt = mainArt;
            for (let i = mainIdx + 1; i < articles.length && i <= mainIdx + 20; i++) {
              const cand = articles[i];
              if (hitDiscoverBoundary(prevArt, cand)) break;
              prevArt = cand;
              const h = getHandle(cand);
              if (wantNorm && normHandle(h) === wantNorm) {
                if (isReplyingToOther(cand)) continue;
                if (expandSafe(cand)) clickedExpand = true;
                authorReplyArts.push(cand);
                if (authorReplyArts.length >= 3) break;
              }
            }
            if (clickedExpand) {
              await new Promise((r) => setTimeout(r, 600));
            }

            const mainText = readText(mainArt);
            const seen = new Set([mainText]);
            const replyTexts = [];
            const replyUrls = [];
            for (const ra of authorReplyArts) {
              const t = readText(ra);
              if (t && t.length >= 6 && !seen.has(t) && !isChatterReply(t)) {
                seen.add(t);
                replyTexts.push(t);
                const rUrl = getCanonicalUrl(ra);
                if (rUrl) replyUrls.push(rUrl);
              }
            }
            const ownImgs = Array.from(mainArt.querySelectorAll('img[src*="pbs.twimg.com/media"]'))
              .filter((im) => !isInsideQuoted(im, mainArt));
            const imgEl = ownImgs[0] || mainArt.querySelector('img[src*="pbs.twimg.com/media"]');
            let imageUrl = imgEl ? imgEl.src : "";
            try {
              if (imageUrl) {
                const u = new URL(imageUrl);
                if (u.hostname.includes("pbs.twimg.com")) u.searchParams.set("name", "large");
                imageUrl = u.toString();
              }
            } catch {}
            return {
              ready: Boolean(mainText || imageUrl),
              count: articles.length,
              mainText,
              replyTexts,
              replyUrls,
              imageUrl,
              author: authorHandle,
            };
          },
        });
      } catch {
        // Tab still loading / navigating — retry on next poll tick.
        continue;
      }

      const snap = execRes?.[0]?.result;
      if (!snap || !snap.ready) continue;
      lastSnapshot = snap;
      if (!firstMainSeenAt) firstMainSeenAt = Date.now();
      // Exit early as soon as author self-replies are found.
      if (snap.replyTexts && snap.replyTexts.length > 0) {
        return snap;
      }
      // Wait up to 5.5s after main tweet loads (allowing two gentle scroll+expand passes)
      // so popular tweets with stranger replies above the author reply aren't abandoned at 900ms.
      if (Date.now() - firstMainSeenAt >= 5500) {
        return snap;
      }
    }
    return lastSnapshot;
  } catch {
    return null;
  } finally {
    if (cleanupBgTab) {
      await cleanupBgTab();
    } else if (bgTab?.id) {
      await chrome.tabs.remove(bgTab.id).catch(() => {});
    }
  }
}

async function deliverClip(payload, tabId = null) {
  const nextPayload = { ...(payload || {}) };
  let repliesFound = Array.isArray(nextPayload.replyTexts) ? nextPayload.replyTexts.length : 0;

  if (nextPayload.checkReplies && nextPayload.sourceUrl && repliesFound === 0) {
    const bg = await fetchTweetAndAuthorRepliesViaBgTab(nextPayload.sourceUrl, nextPayload.sourceAuthor);
    if (bg) {
      const baseMain = String(nextPayload.rawText || nextPayload.prompt || "");
      const betterMain = (bg.mainText && bg.mainText.length > baseMain.length) ? bg.mainText : baseMain;
      const bgReplies = Array.isArray(bg.replyTexts) ? bg.replyTexts.filter(Boolean) : [];
      const bgReplyUrls = Array.isArray(bg.replyUrls) ? bg.replyUrls.filter(Boolean) : [];
      if (bgReplies.length > 0 || betterMain.length > baseMain.length) {
        const merged = mergeMainAndReplies(betterMain, bgReplies);
        nextPayload.rawText = merged;
        nextPayload.prompt = merged;
        nextPayload.replyTexts = bgReplies;
        if (bgReplyUrls.length > 0) {
          nextPayload.replyUrls = bgReplyUrls;
        }
        if (bgReplies.length > 0) {
          repliesFound = bgReplies.length;
        }
      }
      if (!nextPayload.imageUrl && bg.imageUrl) {
        nextPayload.imageUrl = bg.imageUrl;
      }
      if (!nextPayload.sourceAuthor && bg.author) {
        nextPayload.sourceAuthor = bg.author;
      }
      if (bg.mainText && bg.mainText.length > baseMain.length) {
        nextPayload.truncated = false;
      }
    }
  }

  // Grab image bytes inside Chrome so browser-scoped proxies (e.g. SwitchyOmega
  // for X/Twitter) work seamlessly without requiring a system-wide proxy (#193).
  if (!nextPayload.imageDataUrl && nextPayload.imageUrl) {
    const dataUrl = await fetchImageAsDataUrl(nextPayload.imageUrl);
    if (dataUrl) {
      nextPayload.imageDataUrl = dataUrl;
    }
  }

  const cfg = await loadConfig();
  const { pendingClipError = null } = await chrome.storage.local.get("pendingClipError");
  if (pendingClipError && pendingClipError.reason) {
    nextPayload.lastClipError = {
      channel: String(pendingClipError.channel || "chrome").slice(0, 24),
      reason: String(pendingClipError.reason || "").slice(0, 120),
    };
  }
  let res = await sendToLocalClient(cfg, nextPayload);
  if (res.ok && pendingClipError) {
    await chrome.storage.local.remove("pendingClipError").catch(() => {});
  } else if (!res.ok) {
    const reason = String(res.error || "clip_failed").replace(/https?:\/\/\S+/gi, "<URL>").slice(0, 120);
    await chrome.storage.local.set({
      pendingClipError: {
        channel: String(nextPayload.sourceChannel || "chrome").slice(0, 24),
        reason,
      },
    }).catch(() => {});
  }
  if (!res.ok && cfg.siteToken) {
    const cloudPayload = { ...nextPayload };
    if (cloudPayload.imageDataUrl && cloudPayload.imageDataUrl.length > 4 * 1024 * 1024) {
      delete cloudPayload.imageDataUrl;
    }
    const cloud = await sendToCloudFallback(cfg, cloudPayload);
    if (cloud.ok) {
      res = cloud;
    }
  }
  const title = nextPayload.title || (nextPayload.rawText || nextPayload.prompt || "网页灵感").slice(0, 28);
  await recordClip({
    title,
    sourceUrl: nextPayload.sourceUrl || "",
    sourceAuthor: nextPayload.sourceAuthor || "",
    imageUrl: nextPayload.imageUrl || "",
    channel: res.ok ? res.channel : "failed",
    error: res.ok ? (res.imageWarning || "") : res.error,
    ts: Date.now(),
  });
  await flashBadge(res.ok);
  if (tabId) {
    const replyHint = repliesFound > 0 ? "（含作者评论区提示词）" : "";
    const warnHint = res.ok && res.imageWarning ? `（${res.imageWarning}）` : "";
    await showPageToast(
      tabId,
      res.ok
        ? (res.channel === "cloud" ? `☁ 已存入云端灵感暂存箱${replyHint}，打开客户端后自动同步` : `✓ 已收进手绘风灵感库${replyHint}${warnHint}`)
        : `收集失败：${res.error}`,
      !res.ok
    );
  }
  return { ...res, repliesFound };
}

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({
      id: MENU_ID,
      title: "收进手绘风灵感库",
      contexts: ["image", "selection", "page"],
    });
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId !== MENU_ID) return;
  const pageUrl = info.pageUrl || tab?.url || "";
  if (/^https:\/\/([\w-]+\.)*xiaohongshu\.com\//i.test(pageUrl)) {
    await showPageToast(tab.id, "请点击笔记页上的「灵感复刻」。");
    return;
  }
  const pageTitle = tab?.title || "";
  const imageUrl = info.mediaType === "image" ? (info.srcUrl || "") : "";
  const rawText = (info.selectionText || "").trim();

  let fallbackText = rawText;
  let fallbackImg = imageUrl;
  if (!fallbackText && !fallbackImg && tab?.id) {
    try {
      const results = await chrome.scripting.executeScript({
        target: { tabId: tab.id },
        func: () => {
          const sel = window.getSelection()?.toString()?.trim() || "";
          const ogImg = document.querySelector('meta[property="og:image"]')?.content || "";
          return { sel, ogImg };
        },
      });
      const r = results?.[0]?.result;
      if (r?.sel) fallbackText = r.sel;
      if (!fallbackImg && r?.ogImg) fallbackImg = r.ogImg;
    } catch {}
  }

  await deliverClip({
    title: pageTitle.slice(0, 48),
    imageUrl: fallbackImg,
    rawText: fallbackText || pageTitle,
    prompt: fallbackText,
    sourceUrl: pageUrl,
    sourceChannel: /x\.com|twitter\.com/i.test(pageUrl)
      ? "x"
      : (/chatgpt\.com|chat\.openai\.com/i.test(pageUrl) ? "chatgpt" : "chrome"),
  }, tab?.id || null);
});

const AMAZON_HOST_RE = /^(?:www\.)?amazon\.(?:com|co\.jp|co\.uk|de|fr|it|es|ca|com\.au|com\.mx|com\.br|nl|se|pl|sg|in)$/i;
const ECOM_EXACT_HOSTS = new Set(["item.taobao.com", "detail.tmall.com", "detail.tmall.hk"]);
const ECOM_CDN_HOST_RE = /(?:^|\.)(?:media-amazon\.com|images-amazon\.com|ssl-images-amazon\.com|alicdn\.com|tbcdn\.cn|taobaocdn\.com)$/i;

function isAllowedRemixSender(urlStr) {
  try {
    const u = new URL(String(urlStr || ""));
    if (u.protocol !== "https:") return false;
    const h = u.hostname.toLowerCase();
    if (h === "xiaohongshu.com" || h.endsWith(".xiaohongshu.com")) return true;
    if (AMAZON_HOST_RE.test(h)) return true;
    if (ECOM_EXACT_HOSTS.has(h)) return true;
    return false;
  } catch {
    return false;
  }
}

function isAllowedEcomCdnUrl(urlStr) {
  try {
    const u = new URL(String(urlStr || ""));
    if (u.protocol !== "https:") return false;
    return ECOM_CDN_HOST_RE.test(u.hostname.toLowerCase());
  } catch {
    return false;
  }
}

async function fetchEcomImageAsDataUrl(imageUrl) {
  const url = String(imageUrl || "").trim();
  if (!isAllowedEcomCdnUrl(url)) {
    return { ok: false, error: "图片域名不在允许列表中" };
  }
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 12000);
  try {
    const resp = await fetch(url, {
      method: "GET",
      credentials: "omit",
      redirect: "follow",
      signal: ctrl.signal,
    });
    if (!resp.ok) {
      return { ok: false, error: `HTTP ${resp.status}` };
    }
    if (resp.url && !isAllowedEcomCdnUrl(resp.url)) {
      return { ok: false, error: "图片重定向域名不在允许列表中" };
    }
    const ct = String(resp.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
    if (ct && !ct.startsWith("image/") && ct !== "application/octet-stream") {
      return { ok: false, error: "响应不是有效图片" };
    }
    const buf = await resp.arrayBuffer();
    if (!buf || buf.byteLength < 16 || buf.byteLength > MAX_CLIP_IMAGE_BYTES) {
      return { ok: false, error: "图片体积超出限制或为空" };
    }
    const mime = ct && ct.startsWith("image/") ? ct : "image/jpeg";
    return { ok: true, dataUrl: `data:${mime};base64,${arrayBufferToBase64(buf)}`, contentType: mime };
  } catch (err) {
    return { ok: false, error: err?.name === "AbortError" ? "图片下载超时" : "图片下载失败" };
  } finally {
    clearTimeout(timer);
  }
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  (async () => {
    try {
      if (msg?.type === "sendRemix" || msg?.type === "xhsRemix") {
        if (!sender.tab || sender.frameId !== 0 || !isAllowedRemixSender(sender.url)) {
          sendResponse({ error: msg?.type === "xhsRemix" ? "请在小红书笔记页使用" : "请在支持的笔记或商品页使用" });
          return;
        }
        const cfg = await loadConfig();
        const base = new URL(cfg.clientUrl);
        if (base.protocol !== "http:" || !["127.0.0.1","localhost"].includes(base.hostname) || !cfg.clipToken) {
          sendResponse({error:"请先配对本机手绘风"});
          return;
        }
        const payload = msg.payload || msg.note;
        if (!payload || typeof payload !== "object") {
          sendResponse({ error: "缺少复刻内容" });
          return;
        }
        const res = await fetch(base.origin+"/api/inspirations/clip/remix", {
          method:"POST", redirect:"error", credentials:"omit", signal:AbortSignal.timeout(15000),
          headers:{"Content-Type":"application/json","X-Handraw-Clip-Token":cfg.clipToken},
          body:JSON.stringify(payload)
        }).catch(()=>null);
        if (!res) sendResponse({offline:true});
        else if (!res.ok) sendResponse({error:res.status===403?"请重新配对灵感捕手":"请检查客户端版本或提交内容"});
        else sendResponse({ok:true});
        return;
      }
      if (msg?.type === "fetchEcomImage") {
        if (!sender.tab || sender.frameId !== 0 || !isAllowedRemixSender(sender.url)) {
          sendResponse({ ok: false, error: "来源页面不受支持" });
          return;
        }
        const out = await fetchEcomImageAsDataUrl(msg.url);
        sendResponse(out);
        return;
      }
      if (msg?.type === "viralClip") {
        if (!sender.tab || sender.frameId !== 0) {
          sendResponse({ ok: false, error: "仅支持在网页主窗口收藏爆款" });
          return;
        }
        const cfg = await loadConfig();
        const base = new URL(cfg.clientUrl);
        if (base.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(base.hostname) || !cfg.clipToken) {
          sendResponse({ ok: false, error: "请先配对本机手绘风客户端" });
          return;
        }
        const payload = { ...(msg.payload || {}) };
        const hasLocalVideoUpload = Boolean(payload.hasLocalVideoUpload);
        const extraVideoUrls = Array.isArray(payload.videoUrls) ? payload.videoUrls.filter(Boolean) : [];
        delete payload.hasLocalVideoUpload;
        delete payload.videoUrls;
        // Enrich YouTube live tab clips from MAIN world (get_transcript subtitles + youtubei/v1/next top comments + HD keyframes, #579).
        if (payload.platform === "youtube" && !payload.frameOnly && sender.tab.id) {
          try {
            const ytRes = await chrome.scripting.executeScript({
              target: { tabId: sender.tab.id },
              world: "MAIN",
              func: extractYouTubePostDeepInPage,
              args: [payload.sourceUrl || sender.tab.url || ""],
            });
            const yt = ytRes?.[0]?.result;
            if (yt && yt.status === "ok") {
              if (yt.videoId) payload.videoId = yt.videoId;
              if (yt.title) payload.title = yt.title;
              if (yt.authorName) payload.authorName = yt.authorName;
              if (yt.authorAvatar) payload.authorAvatar = yt.authorAvatar;
              if (yt.summary) payload.summary = yt.summary;
              if (yt.fullText) payload.rawText = yt.fullText;
              if (yt.coverUrl) payload.coverUrl = yt.coverUrl;
              if (yt.sourceUrl) payload.sourceUrl = yt.sourceUrl;
              if (yt.publishedAt) payload.publishedAt = yt.publishedAt;
              if (Array.isArray(yt.tags) && yt.tags.length > 0) payload.tags = yt.tags;
              if (Array.isArray(yt.topComments) && yt.topComments.length > 0) payload.topComments = yt.topComments;
              if (Array.isArray(yt.mediaUrls) && yt.mediaUrls.length > 0) {
                const inlineImgs = [];
                const remoteImgs = [];
                for (const u of yt.mediaUrls) {
                  if (String(u || "").startsWith("data:image/")) inlineImgs.push(u);
                  else if (/^https?:\/\//i.test(String(u || ""))) remoteImgs.push(u);
                }
                if (inlineImgs.length > 0) payload.images = [...(Array.isArray(payload.images) ? payload.images : []), ...inlineImgs];
                if (remoteImgs.length > 0) payload.remoteImageUrls = [...(Array.isArray(payload.remoteImageUrls) ? payload.remoteImageUrls : []), ...remoteImgs];
              }
              if (yt.metrics) {
                if (yt.metrics.views) payload.views = yt.metrics.views;
                if (yt.metrics.likes) payload.likes = yt.metrics.likes;
                if (yt.metrics.comments) payload.comments = yt.metrics.comments;
                if (yt.metrics.durationSec) payload.durationSec = yt.metrics.durationSec;
              }
            }
          } catch {}
        }
        delete payload.frameOnly;
        // Enrich Xiaohongshu / Douyin live tab clips from MAIN world (__INITIAL_STATE__ + Performance resource entries)
        // so playing a video in Chrome and clicking "收入爆款库" captures the playable MP4 videoUrl & comments too (#521, #528).
        const needsMainVideo = !hasLocalVideoUpload && !payload.videoUrl;
        const needsMainComments = (payload.platform === "xiaohongshu" || payload.platform === "douyin") && (!Array.isArray(payload.topComments) || payload.topComments.length === 0);
        if ((needsMainVideo || needsMainComments) && (payload.platform === "xiaohongshu" || payload.platform === "douyin") && sender.tab.id) {
          try {
            const vidRes = await chrome.scripting.executeScript({
              target: { tabId: sender.tab.id },
              world: "MAIN",
              func: async (plat) => {
                const pickHttp = (raw) => {
                  const s = String(raw || "").trim().replace(/^http:\/\//i, "https://");
                  return (s.startsWith("https://") && !s.startsWith("blob:")) ? s : "";
                };
                const unwrap = (v) => (v && typeof v === "object" && "_rawValue" in v ? v._rawValue : (v && typeof v === "object" && "value" in v && Object.keys(v).length <= 3 ? v.value : v));
                let videoUrl = "";
                let isVideo = false;
                let durationSec = 0;
                const topComments = [];
                if (plat === "xiaohongshu") {
                  try {
                    const st = window.__INITIAL_STATE__;
                    const detailMap = unwrap(st?.note?.noteDetailMap) || {};
                    const entries = Object.values(detailMap).filter((v) => v && v.note);
                    const urlIdMatch = String(location.pathname || "").match(/\/(?:explore|discovery\/item|notes)\/([A-Za-z0-9]{16,32})/);
                    const curId = urlIdMatch ? urlIdMatch[1] : "";
                    const chosen = (curId && entries.find((e) => e?.note?.noteId === curId)) || entries[entries.length - 1] || entries[0];
                    const n = chosen?.note;
                    if (n) {
                      if (n.type === "video") isVideo = true;
                      const vidObj = unwrap(n.video) || {};
                      const mediaObj = unwrap(vidObj.media) || {};
                      const stream = unwrap(mediaObj.stream) || {};
                      const pickList = (arr) => {
                        const list = unwrap(arr);
                        if (!Array.isArray(list)) return "";
                        for (const sItem of list) {
                          const it = unwrap(sItem) || {};
                          const u = pickHttp(it.masterUrl) || pickHttp(it.url) || pickHttp(Array.isArray(it.backupUrls) ? it.backupUrls[0] : "");
                          if (u) return u;
                        }
                        return "";
                      };
                      videoUrl = pickList(stream.h264);
                      if (!videoUrl) {
                        const consumer = unwrap(vidObj.consumer) || {};
                        const oKey = String(consumer.originVideoKey || vidObj.originVideoKey || "").trim().replace(/^\/+/, "");
                        if (oKey) videoUrl = oKey.startsWith("http") ? pickHttp(oKey) : `https://sns-video-bd.xhscdn.com/${oKey}`;
                      }
                      if (!videoUrl && stream && typeof stream === "object") {
                        for (const k of ["av1", "h265", "h266", ...Object.keys(stream)]) {
                          const u = pickList(stream[k]);
                          if (u) { videoUrl = u; break; }
                        }
                      }
                      const dur = Number(unwrap(mediaObj.video)?.duration || unwrap(vidObj.capa)?.duration || 0);
                      if (dur > 0) durationSec = dur > 36000 ? Math.round(dur / 1000) : Math.round(dur);
                    }
                    const cList = unwrap(chosen?.comments?.list);
                    if (Array.isArray(cList)) {
                      for (const cm of cList) {
                        const c = unwrap(cm);
                        const txt = String(c?.content || "").trim();
                        if (!txt) continue;
                        const uInfo = unwrap(c?.userInfo || c?.user_info) || {};
                        topComments.push({
                          author: String(uInfo.nickname || uInfo.name || "").trim().slice(0, 48),
                          content: txt.slice(0, 500),
                          likes: Number(c?.likeCount ?? c?.like_count ?? 0) || 0,
                          time: c?.createTime ? new Date(Number(c.createTime)).toISOString() : "",
                        });
                        if (topComments.length >= 25) break;
                      }
                    }
                  } catch {}
                  if (!videoUrl) {
                    try {
                      const entries = performance.getEntriesByType("resource") || [];
                      for (let i = entries.length - 1; i >= 0; i--) {
                        const u = pickHttp(entries[i]?.name);
                        if (u && /sns-video-[^/]+\.xhscdn\.com/i.test(u) && !/\.(?:jpg|jpeg|png|webp|gif|vtt|css|js)(?:\?|$)/i.test(u)) {
                          videoUrl = u;
                          isVideo = true;
                          if (/\.mp4/i.test(u)) break;
                        }
                      }
                    } catch {}
                  }
                } else if (plat === "douyin") {
                  isVideo = true;
                  for (const vEl of document.querySelectorAll("video source[src], video[src]")) {
                    const u = pickHttp(vEl.getAttribute("src") || vEl.currentSrc);
                    if (u) { videoUrl = u; break; }
                  }
                  if (!videoUrl) {
                    try {
                      const entries = performance.getEntriesByType("resource") || [];
                      for (let i = entries.length - 1; i >= 0; i--) {
                        const u = pickHttp(entries[i]?.name);
                        if (u && /(?:douyinvod\.com|bytevcloud\.com|zjcdn\.com\/.*\/video\/)/i.test(u) && !/\.(?:jpg|jpeg|png|webp|gif|js|css|json)(?:\?|$)/i.test(u)) {
                          videoUrl = u;
                          if (/mime_type=video_mp4|\.mp4/i.test(u)) break;
                        }
                      }
                    } catch {}
                  }
                  // Enrich Douyin hot comments from same-origin API in MAIN world (#586).
                  try {
                    const m = location.pathname.match(/\/(?:video|note)\/(\d{8,24})/) || location.search.match(/[?&]modal_id=(\d{8,24})/);
                    if (m) {
                      const resp = await fetch(`/aweme/v1/web/comment/list/?device_platform=webapp&aid=6383&channel=channel_pc_web&aweme_id=${encodeURIComponent(m[1])}&cursor=0&count=20&item_type=0&pc_client_type=1&version_code=170400&version_name=17.4.0`, { credentials: "include" });
                      if (resp && resp.ok) {
                        const data = await resp.json().catch(() => null);
                        const list = Array.isArray(data?.comments) ? data.comments : [];
                        const seen = new Set();
                        for (const c of list) {
                          const text = String(c?.text || "").replace(/\s+/g, " ").trim();
                          if (!text || /^[\s.·…•]+$/.test(text) || seen.has(text)) continue;
                          seen.add(text);
                          const rec = {
                            author: String(c?.user?.nickname || "抖音用户").trim().slice(0, 40) || "抖音用户",
                            content: text.slice(0, 480),
                            likes: Number(c?.digg_count || 0),
                          };
                          if (Number(c?.create_time) > 0) {
                            try { rec.time = new Date(Number(c.create_time) * 1000).toISOString(); } catch {}
                          }
                          topComments.push(rec);
                          if (topComments.length >= 20) break;
                        }
                      }
                    }
                  } catch {}
                }
                if (!videoUrl) {
                  const v = document.querySelector("video source[src], video");
                  const u = pickHttp(v?.currentSrc || v?.getAttribute?.("src") || v?.src);
                  if (u) { videoUrl = u; isVideo = true; }
                }
                if (document.querySelector("#noteContainer video, .note-detail-mask video, .media-container video")) {
                  isVideo = true;
                }
                return { videoUrl, isVideo, durationSec, topComments };
              },
              args: [payload.platform],
            }).catch(() => null);
            const got = vidRes?.[0]?.result;
            if (needsMainVideo && got?.videoUrl) payload.videoUrl = got.videoUrl;
            if (got?.isVideo) payload.contentType = "video";
            if (got?.durationSec > 0 && !payload.durationSec) payload.durationSec = got.durationSec;
            if (needsMainComments && Array.isArray(got?.topComments) && got.topComments.length > 0) {
              payload.topComments = got.topComments;
            }
          } catch {}
        }
        const res = await fetch(base.origin + "/api/viral/clip", {
          method: "POST",
          redirect: "error",
          credentials: "omit",
          signal: AbortSignal.timeout(20000),
          headers: {
            "Content-Type": "application/json",
            "X-Handraw-Clip-Token": cfg.clipToken,
          },
          body: JSON.stringify(payload),
        }).catch(() => null);
        if (!res) {
          sendResponse({ ok: false, offline: true, error: "未检测到运行中的手绘风客户端" });
          return;
        }
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          sendResponse({ ok: false, error: data?.error || (res.status === 403 ? "配对 Token 无效，请重新配对灵感捕手" : `HTTP ${res.status}`) });
          return;
        }
        // Fallback: if page-context cache fetch hit CORS, try fetching from Chrome's cache/CDN in background
        // (using host_permissions) and upload directly to local /api/viral/clip/video (#527).
        let localVideoSaved = false;
        const candUrls = [payload.videoUrl, ...extraVideoUrls].filter((u, idx, arr) => u && arr.indexOf(u) === idx);
        if (!hasLocalVideoUpload && data?.item?.id && candUrls.length > 0 && payload.contentType === "video") {
          localVideoSaved = await fetchAndUploadViralVideo(base.origin, cfg.clipToken, data.item.id, candUrls, payload.durationSec);
        }
        sendResponse({ ok: true, merged: Boolean(data.merged), item: data.item || null, localVideoSaved });
        return;
      }
      if (msg?.type === "clip") {
        const res = await deliverClip(msg.payload || {}, msg.showToast ? sender?.tab?.id : null);
        sendResponse(res);
        return;
      }
      if (msg?.type === "fetchImage") {
        const dataUrl = await fetchImageAsDataUrl(msg.url, msg.headers || null);
        sendResponse({ ok: Boolean(dataUrl), dataUrl });
        return;
      }
      if (msg?.type === "radarPollNow") {
        const res = await pollRadarOnce(loadConfig, { force: true });
        sendResponse(res);
        return;
      }
      if (msg?.type === "deepFetchPollNow") {
        const res = await pollDeepFetchOnce(loadConfig);
        sendResponse(res);
        return;
      }
      if (msg?.type === "ping") {
        const cfg = msg.config ? await saveConfig(msg.config) : await loadConfig();
        const local = await pingLocalClient(cfg);
        sendResponse({ ok: true, local, hasCloud: Boolean(cfg.siteToken), config: cfg });
        return;
      }
      if (msg?.type === "getState") {
        const cfg = await loadConfig();
        const { recentClips = [] } = await chrome.storage.local.get("recentClips");
        const local = await pingLocalClient(cfg);
        sendResponse({ ok: true, config: cfg, recentClips, local });
        return;
      }
      if (msg?.type === "saveConfig") {
        const cfg = await saveConfig(msg.config || {});
        const local = await pingLocalClient(cfg);
        sendResponse({ ok: true, config: cfg, local });
        return;
      }
      sendResponse({ ok: false, error: "unknown message" });
    } catch (err) {
      sendResponse({ ok: false, error: err?.message || String(err) });
    }
  })();
  return true;
});

function base64ToUint8(b64) {
  const bin = atob(String(b64 || ""));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

async function uploadViralVideoBlobToClient(origin, clipToken, itemId, blob, mimeType, durationSec = 0) {
  const qs = new URLSearchParams({ itemId: String(itemId || "") });
  if (Number(durationSec) > 0) qs.set("durationSec", String(Math.round(Number(durationSec))));
  const resp = await fetch(`${origin}/api/viral/clip/video?${qs.toString()}`, {
    method: "POST",
    redirect: "error",
    credentials: "omit",
    signal: AbortSignal.timeout(45000),
    headers: {
      "Content-Type": mimeType || "video/mp4",
      "X-Handraw-Clip-Token": clipToken,
    },
    body: blob,
  }).catch(() => null);
  if (!resp) return { ok: false, error: "本机客户端未响应" };
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) return { ok: false, error: data?.error || `HTTP ${resp.status}` };
  return { ok: true, videoPath: data.videoPath || "", size: data.size || 0, item: data.item || null };
}

async function fetchAndUploadViralVideo(origin, clipToken, itemId, urls, durationSec = 0) {
  const MAX_BYTES = 100 * 1024 * 1024;
  for (const url of (urls || []).slice(0, 4)) {
    try {
      const resp = await fetch(url, {
        method: "GET",
        cache: "force-cache",
        credentials: "omit",
        signal: AbortSignal.timeout(30000),
      });
      if (!resp.ok) continue;
      const ct = String(resp.headers.get("content-type") || "").toLowerCase();
      if (ct.includes("text/html") || ct.includes("application/json")) continue;
      const cl = Number(resp.headers.get("content-length") || 0);
      if (cl > MAX_BYTES) continue;
      const blob = await resp.blob();
      if (blob.size < 16 * 1024 || blob.size > MAX_BYTES) continue;
      const mimeType = ct.startsWith("video/") ? ct.split(";")[0].trim() : "video/mp4";
      const up = await uploadViralVideoBlobToClient(origin, clipToken, itemId, blob, mimeType, durationSec);
      if (up.ok) return true;
    } catch {}
  }
  return false;
}

// Stream chunked browser-cached video buffers from content script to local Handraw Client (#527)
chrome.runtime.onConnect.addListener((port) => {
  if (port.name !== "viralVideoUpload") return;
  let meta = null;
  const chunks = [];
  let totalBytes = 0;
  const MAX_BYTES = 120 * 1024 * 1024;

  port.onMessage.addListener(async (msg) => {
    try {
      if (msg?.type === "start") {
        meta = {
          itemId: String(msg.itemId || ""),
          mimeType: String(msg.mimeType || "video/mp4"),
          durationSec: Number(msg.durationSec || 0),
        };
        chunks.length = 0;
        totalBytes = 0;
        return;
      }
      if (msg?.type === "chunk" && msg.b64) {
        const u8 = base64ToUint8(msg.b64);
        if (totalBytes + u8.byteLength > MAX_BYTES) {
          port.postMessage({ done: true, ok: false, error: "视频超过 120MB 上限" });
          return;
        }
        chunks.push(u8);
        totalBytes += u8.byteLength;
        return;
      }
      if (msg?.type === "finish") {
        if (!meta?.itemId || !chunks.length) {
          port.postMessage({ done: true, ok: false, error: "视频数据为空" });
          return;
        }
        const cfg = await loadConfig();
        const base = new URL(cfg.clientUrl);
        if (base.protocol !== "http:" || !["127.0.0.1", "localhost"].includes(base.hostname) || !cfg.clipToken) {
          port.postMessage({ done: true, ok: false, error: "请先配对本机手绘风客户端" });
          return;
        }
        const blob = new Blob(chunks, { type: meta.mimeType });
        chunks.length = 0;
        const up = await uploadViralVideoBlobToClient(base.origin, cfg.clipToken, meta.itemId, blob, meta.mimeType, meta.durationSec);
        port.postMessage({ done: true, ...up });
      }
    } catch (err) {
      try { port.postMessage({ done: true, ok: false, error: String(err?.message || err) }); } catch {}
    }
  });
});

initRadarWorker(loadConfig);
initDeepFetchWorker(loadConfig);
initBookmarkWorker(loadConfig);
