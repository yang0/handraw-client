(() => {
  const hostName = location.hostname.toLowerCase();
  const isYouTube = hostName.includes("youtube.com");
  const isDouyin = hostName.includes("douyin.com");
  const isWechat = hostName === "mp.weixin.qq.com";
  if (!isYouTube && !isDouyin && !isWechat) return;

  function parseCount(raw) {
    const s = String(raw || "").replace(/,/g, "").trim();
    if (!s) return 0;
    const m = s.match(/([0-9]+(?:\.[0-9]+)?)\s*([万亿kKwWmM]?)/);
    if (!m) return 0;
    let n = parseFloat(m[1]) || 0;
    const u = m[2];
    if (u === "万" || u === "w" || u === "W") n *= 10000;
    else if (u === "亿") n *= 100000000;
    else if (u === "k" || u === "K") n *= 1000;
    else if (u === "m" || u === "M") n *= 1000000;
    return Math.max(0, Math.round(n));
  }

  function extractDomComments(items, extractOne) {
    const out = [];
    const seen = new Set();
    for (const item of items) {
      const c = extractOne(item);
      if (!c || !c.content) continue;
      const key = c.content.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({
        author: String(c.author || "").trim().slice(0, 48),
        content: String(c.content || "").trim().slice(0, 500),
        likes: Math.max(0, Number(c.likes || 0) || 0),
        time: String(c.time || "").trim().slice(0, 64),
      });
      if (out.length >= 25) break;
    }
    return out;
  }

  function pickText(selectors, root = document) {
    for (const sel of selectors) {
      const node = root.querySelector(sel);
      const t = node?.innerText?.trim() || node?.textContent?.trim() || "";
      if (t) return t;
    }
    return "";
  }

  function pickMeta(name) {
    const el = document.querySelector(`meta[property="${name}"], meta[name="${name}"]`);
    return el?.getAttribute("content")?.trim() || "";
  }

  function captureVideoFrame(video) {
    if (!video || !video.videoWidth || !video.videoHeight) return "";
    try {
      const canvas = document.createElement("canvas");
      const scale = Math.min(1, 960 / Math.max(video.videoWidth, video.videoHeight));
      canvas.width = Math.round(video.videoWidth * scale);
      canvas.height = Math.round(video.videoHeight * scale);
      canvas.getContext("2d").drawImage(video, 0, 0, canvas.width, canvas.height);
      const dataUrl = canvas.toDataURL("image/jpeg", 0.86);
      canvas.width = canvas.height = 0;
      return dataUrl.startsWith("data:image/jpeg;") ? dataUrl : "";
    } catch {
      return "";
    }
  }

  async function extractYouTube() {
    const url = new URL(location.href);
    let vid = url.searchParams.get("v") || "";
    if (!vid) {
      const m = location.pathname.match(/\/(?:shorts|live|embed)\/([A-Za-z0-9_-]{8,16})/);
      if (m) vid = m[1];
    }
    if (!vid) return null;
    const title = pickText(["h1.ytd-watch-metadata yt-formatted-string", "h1.ytd-video-primary-info-renderer", "yt-shorts-video-title-view-model h2"])
      || pickMeta("og:title")
      || document.title.replace(/^\(\d+\)\s*/, "").replace(/\s*-\s*YouTube$/i, "").trim();
    const authorName = pickText(["#channel-name a", "ytd-channel-name a", "#owner #text a"]);
    const desc = pickText(["#description-inline-expander", "#snippet-text", "ytd-text-inline-expander"]) || pickMeta("og:description");
    const views = pickText(["#info span.bold", "ytd-video-view-count-renderer span.view-count", "#view-count"]);
    const likeBtn = document.querySelector('like-button-view-model button, ytd-segmented-like-dislike-button-renderer button');
    const likes = likeBtn?.getAttribute("aria-label")?.match(/([0-9][0-9.,]*\s*[KMBkmb万亿]?)/)?.[1] || likeBtn?.innerText?.trim() || "";
    const comments = pickText(["#comments #count yt-formatted-string span", "ytd-comments-header-renderer #count"]);
    const video = document.querySelector("video.html5-main-video");
    const durationSec = video && Number.isFinite(video.duration) ? Math.round(video.duration) : 0;
    const coverDataUrl = captureVideoFrame(video);

    let topComments = extractDomComments(document.querySelectorAll("ytd-comment-thread-renderer"), (row) => ({
      author: pickText(["#author-text span", "#author-text"], row),
      content: pickText(["#content-text"], row),
      likes: parseCount(pickText(["#vote-count-middle"], row)),
      time: pickText(["#published-time-text a"], row),
    }));

    // Content script runs in isolated world; inspect rendered transcript DOM if open.
    let transcript = "";
    const domSegs = [...document.querySelectorAll("ytd-transcript-segment-renderer")];
    if (domSegs.length > 0) {
      const lines = [];
      for (const node of domSegs) {
        const txt = pickText([".segment-text", "yt-formatted-string.segment-text"], node).replace(/\s+/g, " ").trim();
        if (!txt) continue;
        const ts = pickText([".segment-timestamp"], node);
        lines.push(ts ? `[${ts}] ${txt}` : txt);
        if (lines.length >= 600) break;
      }
      transcript = lines.join("\n").slice(0, 20000);
    }

    const fullText = desc && transcript ? `${desc}\n\n【视频字幕】\n${transcript}` : (desc || (transcript ? `【视频字幕】\n${transcript}` : ""));
    return {
      platform: "youtube",
      videoId: vid,
      contentType: "video",
      title,
      summary: (desc || transcript || title).slice(0, 400),
      rawText: fullText.slice(0, 32000),
      sourceUrl: `https://www.youtube.com/watch?v=${vid}`,
      authorName,
      coverUrl: `https://i.ytimg.com/vi/${vid}/maxresdefault.jpg`,
      coverDataUrl,
      views,
      likes,
      comments,
      topComments,
      durationSec,
      ingestMode: "clipper",
    };
  }

  function extractDouyin() {
    const videos = [...document.querySelectorAll("video")].filter((v) => v.getClientRects().length && v.videoWidth > 0);
    const activeVideo = videos.find((v) => !v.paused) || videos[0] || null;
    const container = activeVideo?.closest("[data-e2e='feed-active-video'], .swiper-slide-active, .xgplayer-container")?.parentElement || document;
    const title = pickText(["[data-e2e='video-desc']", "[data-e2e='detail-video-info'] h1", ".video-info-detail .title"], container)
      || pickMeta("og:title")
      || document.title;
    const authorName = pickText(["[data-e2e='video-author-name']", "[data-e2e='feed-video-nickname']", ".account-name"], container);
    const likes = pickText(["[data-e2e='video-player-digg'] span", "[data-e2e='detail-video-digg'] span"], container);
    const comments = pickText(["[data-e2e='feed-comment-icon'] span", "[data-e2e='detail-video-comment'] span"], container);
    const collects = pickText(["[data-e2e='video-player-collect'] span", "[data-e2e='detail-video-collect'] span"], container);
    const shares = pickText(["[data-e2e='video-player-share'] span", "[data-e2e='detail-video-share'] span"], container);
    const coverDataUrl = captureVideoFrame(activeVideo);
    const durationSec = activeVideo && Number.isFinite(activeVideo.duration) ? Math.round(activeVideo.duration) : 0;
    const topComments = extractDomComments(document.querySelectorAll('[data-e2e="comment-item"], .comment-itemContainer'), (item) => ({
      author: pickText(['[data-e2e="comment-username"]', ".comment-item-author-name", "a"], item),
      content: pickText(['[data-e2e="comment-content"]', ".comment-item-content"], item),
      likes: parseCount(pickText(['[data-e2e="comment-like-count"]', ".comment-item-like-count"], item)),
    }));
    return {
      platform: "douyin",
      contentType: "video",
      title: title.slice(0, 140),
      summary: title.slice(0, 400),
      rawText: title.slice(0, 2500),
      sourceUrl: location.href,
      authorName,
      coverUrl: activeVideo?.poster || pickMeta("og:image"),
      coverDataUrl,
      likes,
      comments,
      collects,
      shares,
      topComments,
      durationSec,
      ingestMode: "clipper",
    };
  }

  function extractWechat() {
    const title = pickText(["#activity-name", ".rich_media_title"]) || pickMeta("og:title") || document.title;
    const authorName = pickText(["#js_name", ".profile_nickname", "#js_author_name"]);
    const bodyText = pickText(["#js_content", ".share_notice", "#js_image_desc"]);
    const isGallery = Boolean(document.querySelector(".swiper_item_img, .image_content_wrapper, #js_image_content"));
    const imgs = [...document.querySelectorAll("#js_content img, .swiper_item_img img, #js_image_content img")];
    const coverUrl = pickMeta("og:image") || imgs[0]?.getAttribute("data-src") || imgs[0]?.currentSrc || "";
    const topComments = extractDomComments(document.querySelectorAll("#js_cmt_list .discuss_item, .comment_item"), (item) => ({
      author: pickText([".discuss_nick_name", ".nick_name"], item),
      content: pickText([".discuss_message_content", ".comment_content"], item),
      likes: parseCount(pickText([".like_num", ".praise_num"], item)),
    }));
    return {
      platform: isGallery ? "wechat_gallery" : "wechat_article",
      contentType: isGallery ? "gallery" : "article",
      title,
      summary: (pickMeta("og:description") || bodyText).slice(0, 320),
      rawText: bodyText.slice(0, 3000),
      sourceUrl: location.href,
      authorName,
      coverUrl,
      imageCount: imgs.length,
      topComments,
      ingestMode: "clipper",
    };
  }

  function shouldShowButton() {
    if (isYouTube) return /\/(watch|shorts|live)/.test(location.pathname);
    if (isDouyin) return true;
    if (isWechat) return location.pathname.startsWith("/s");
    return false;
  }

  const host = document.createElement("div");
  host.style.cssText = "position:fixed;right:24px;bottom:84px;z-index:2147483646";
  const shadow = host.attachShadow({ mode: "closed" });
  const bar = document.createElement("div");
  bar.style.cssText = "display:flex;gap:8px;align-items:center";
  const btn = document.createElement("button");
  btn.type = "button";
  btn.textContent = "🔥 收入爆款库";
  btn.title = "收藏当前内容的封面、关键帧、字幕、简介与热评到本机手绘风「爆款」库";
  btn.style.cssText = "cursor:pointer;background:#a73521;color:#fffaf2;border:1px solid #ffffff60;border-radius:24px;padding:10px 16px;font:600 13.5px system-ui;box-shadow:0 4px 18px #43200d35";
  bar.append(btn);
  if (isYouTube) {
    const frameBtn = document.createElement("button");
    frameBtn.type = "button";
    frameBtn.textContent = "📸 截帧入库";
    frameBtn.title = "将当前暂停/播放的 YouTube 画面高清截取并追加到该视频的爆款库参考图（可直接用于截帧复刻）";
    frameBtn.style.cssText = "cursor:pointer;background:#2b231d;color:#fffaf2;border:1px solid #ffffff50;border-radius:24px;padding:10px 14px;font:600 13px system-ui;box-shadow:0 4px 18px #43200d35";
    frameBtn.onclick = async (e) => {
      if (!e.isTrusted || frameBtn.disabled) return;
      frameBtn.disabled = true;
      frameBtn.textContent = "截帧中…";
      try {
        const video = document.querySelector("video.html5-main-video");
        const frameDataUrl = captureVideoFrame(video);
        const payload = await extractYouTube();
        if (!payload || !frameDataUrl) {
          frameBtn.textContent = "请先播放视频出画面";
        } else {
          payload.images = [frameDataUrl];
          payload.frameOnly = true;
          const res = await chrome.runtime.sendMessage({ type: "viralClip", payload });
          frameBtn.textContent = res?.ok ? "✓ 已追加当前帧" : (res?.offline ? "请先打开手绘风" : (res?.error || "截帧失败"));
        }
      } catch {
        frameBtn.textContent = "截帧失败";
      } finally {
        setTimeout(() => {
          frameBtn.textContent = "📸 截帧入库";
          frameBtn.disabled = false;
        }, 2000);
      }
    };
    bar.append(frameBtn);
  }
  shadow.append(bar);

  function syncVisible() {
    if (shouldShowButton()) {
      if (!host.isConnected) document.documentElement.append(host);
    } else if (host.isConnected) {
      host.remove();
    }
  }

  btn.onclick = async (e) => {
    if (!e.isTrusted || btn.disabled) return;
    btn.disabled = true;
    btn.textContent = "收藏中…";
    try {
      const payload = isYouTube ? await extractYouTube() : (isDouyin ? extractDouyin() : extractWechat());
      if (!payload) {
        btn.textContent = "请打开具体内容页";
      } else {
        const res = await chrome.runtime.sendMessage({ type: "viralClip", payload });
        btn.textContent = res?.ok
          ? (isWechat ? "✓ 已收藏（数据可截图补全）" : (res.merged ? "✓ 已更新爆款" : "✓ 已收入爆款库"))
          : (res?.offline ? "请先打开手绘风" : (res?.error || "收藏失败"));
      }
    } catch {
      btn.textContent = "收藏失败";
    } finally {
      setTimeout(() => {
        btn.textContent = "🔥 收入爆款库";
        btn.disabled = false;
      }, 2400);
    }
  };

  new MutationObserver(syncVisible).observe(document.body, { childList: true, subtree: true });
  window.addEventListener("popstate", syncVisible);
  syncVisible();
})();
