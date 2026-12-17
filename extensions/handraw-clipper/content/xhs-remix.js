(() => {
// Virtual slides are recycled. Keep only the current note's already rendered
// pixels in memory; neither URLs nor pixels leave this tab until a trusted click.
const limit = 36;
let current;
function remember(root) {
  const title = root.querySelector("#detail-title,.title")?.innerText || "";
  const key = location.pathname + ":" + (root.dataset.noteId || "");
  if (!current || current.key !== key || (title && current.title && title !== current.title)) {
    current = {key, title, bySrc:new Map(), failed:new Set(), total:0, bytes:0};
  }
  const note = current;
  if (title) note.title = title;
  const counter = root.querySelector(".swiper-pagination-total,.fraction,.swiper-pagination-fraction,.note-image-count");
  const count = counter?.innerText?.trim().match(/(?:^|\/\s*)(\d+)$/)?.[1];
  const indicated = Number(count || root.querySelectorAll(".swiper-pagination-bullet").length);
  if (indicated > 0 && indicated < 1000) note.total = Math.max(note.total, indicated);
  const slides = root.querySelectorAll(".swiper-slide:not(.swiper-slide-duplicate)");
  if (slides.length > 1) note.total = Math.max(note.total, slides.length);
  const candidates = root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img, .note-image img, .note-slider img, .img-container img");
  for (const img of candidates) {
    const src = img.currentSrc;
    if (!src || !img.complete || Math.min(img.naturalWidth,img.naturalHeight)<160 ||
        img.closest(".comments-container,.comment-item,.avatar,.recommend-container")) continue;
    const slide = img.closest(".swiper-slide");
    const index = slide?.getAttribute("data-swiper-slide-index") ?? slide?.getAttribute("data-index");
    const order = index !== null && index !== undefined && /^\d+$/.test(index) ? Number(index) : null;
    if (order !== null) note.total = Math.max(note.total,order+1);
    if (note.bySrc.has(src) || note.failed.has(src)) continue;
    if (note.bySrc.size >= limit || note.bytes > 42*1024*1024) {
      note.truncated = true;
      break;
    }
    const canvas = document.createElement("canvas");
    const scale = Math.min(1,1440/Math.max(img.naturalWidth,img.naturalHeight));
    canvas.width = img.naturalWidth*scale;
    canvas.height = img.naturalHeight*scale;
    try {
      canvas.getContext("2d").drawImage(img,0,0,canvas.width,canvas.height);
      const data = canvas.toDataURL("image/jpeg",.88);
      if (!data.startsWith("data:image/jpeg;")) continue;
      note.bySrc.set(src,{order:order ?? note.bySrc.size,data});
      note.bytes += data.length;
    } catch { note.failed.add(src); }
    finally { canvas.width=canvas.height=0; }
  }
  return note;
}
function readMetricText(root, selectors) {
  for (const sel of selectors) {
    const el = root.querySelector(sel);
    const txt = el?.innerText?.trim() || "";
    if (txt && /[0-9]/.test(txt)) return txt;
  }
  return "";
}
function captureVideoFrame(root) {
  const video = root.querySelector("video");
  if (!video || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return "";
  const canvas = document.createElement("canvas");
  const scale = Math.min(1, 1440 / Math.max(video.videoWidth, video.videoHeight));
  canvas.width = Math.max(1, Math.round(video.videoWidth * scale));
  canvas.height = Math.max(1, Math.round(video.videoHeight * scale));
  try {
    canvas.getContext("2d").drawImage(video, 0, 0, canvas.width, canvas.height);
    const data = canvas.toDataURL("image/jpeg", 0.88);
    return data.startsWith("data:image/jpeg;") ? data : "";
  } catch {
    return "";
  } finally {
    canvas.width = canvas.height = 0;
  }
}
function readVideoPosterUrl(root) {
  const v = root.querySelector("video");
  const p = String(v?.poster || v?.getAttribute?.("poster") || "").trim();
  if (/^https?:\/\//i.test(p)) return p.replace(/^http:\/\//i, "https://");
  const posterEl = root.querySelector(".xgplayer-poster, [class*='poster']");
  if (posterEl) {
    const bg = getComputedStyle(posterEl).backgroundImage || "";
    const m = bg.match(/url\(["']?(https?:\/\/[^"')]+)["']?\)/i);
    if (m?.[1]) return m[1].replace(/^http:\/\//i, "https://");
  }
  return "";
}
function readLoadedNote(root) {
  const note = remember(root);
  const images = [...new Set([...note.bySrc.values()].sort((a,b)=>a.order-b.order).map(i=>i.data))];
  if (images.length === 0) {
    const frame = captureVideoFrame(root);
    if (frame) images.push(frame);
  }
  const posterUrl = readVideoPosterUrl(root);
  const authorName = root.querySelector(".author-wrapper .username, .author .name, .user-name, .nickname")?.innerText?.trim() || "";
  const likes = readMetricText(root, [".like-wrapper .count", ".engage-bar .like-wrapper span.count", "[class*='like'] .count"]);
  const collects = readMetricText(root, [".collect-wrapper .count", ".engage-bar .collect-wrapper span.count", "[class*='collect'] .count"]);
  const comments = readMetricText(root, [".chat-wrapper .count", ".engage-bar .chat-wrapper span.count", "[class*='comment'] .count"]);
  const noteId = root.dataset.noteId || (location.pathname.match(/\/(?:explore|discovery\/item|notes)\/([A-Za-z0-9]+)/)?.[1] || "");
  return {
    title: note.title || document.title,
    text: root.querySelector("#detail-desc,.desc")?.innerText?.slice(0,3000) || "",
    sourceUrl: location.href,
    noteId,
    authorName,
    likes,
    collects,
    comments,
    images,
    posterUrl,
    total: Math.max(note.total, images.length),
    blocked: note.failed.size > 0,
    truncated: !!note.truncated,
  };
}

const host = document.createElement("div");
host.style.cssText = "position:fixed;right:24px;bottom:96px;z-index:2147483646";
const shadow = host.attachShadow({mode:"closed"});
const bar = document.createElement("div");
bar.style.cssText = "display:inline-flex;align-items:center;border-radius:24px;overflow:hidden;border:1px solid #ffffff60;box-shadow:0 4px 18px #43200d35;background:#a73521";
const button = document.createElement("button");
button.title = "将标题、正文、社媒数据和已加载图片发送到本机进行灵感复刻。";
button.type = "button";
button.style.cssText = "cursor:pointer;background:transparent;color:#fffaf2;border:none;padding:11px 16px;font:600 14px system-ui";
const label = "✦ 灵感复刻";
button.textContent = label;
const divider = document.createElement("span");
divider.style.cssText = "width:1px;height:20px;background:#ffffff45";
const saveBtn = document.createElement("button");
saveBtn.title = "静默将当前笔记图片、标题描述和赞/藏/评社媒数据收藏到本机手绘风「爆款」库，不打断浏览";
saveBtn.type = "button";
saveBtn.style.cssText = "cursor:pointer;background:#8c2817;color:#fffaf2;border:none;padding:11px 14px;font:600 13.5px system-ui";
const saveLabel = "🔥 收藏";
saveBtn.textContent = saveLabel;
bar.append(button, divider, saveBtn);
shadow.append(bar);
function activeNote() {
  return [...document.querySelectorAll("#noteContainer, .note-container, .note-detail-mask")]
    .find(n=>n.getClientRects().length && n.querySelector("#detail-title,#detail-desc,.swiper-slide img,.note-slider-img,video"));
}
function sync() {
  const root = activeNote();
  if (root) {
    const note = remember(root);
    const hasVideo = Boolean(root.querySelector("video"));
    if (!button.disabled) {
      button.textContent = (hasVideo && note.bySrc.size === 0)
        ? label + " · 视频"
        : label + " · " + note.bySrc.size + (note.total > note.bySrc.size ? "/" + note.total : "") + " 张";
    }
    if (!host.isConnected) document.documentElement.append(host);
  } else { current=null; host.remove(); }
}
let scheduled = false;
function schedule(){
  if (scheduled) return;
  scheduled=true;
  requestAnimationFrame(()=>{scheduled=false;sync();});
}
new MutationObserver(schedule).observe(document.body,{subtree:true,childList:true});
document.addEventListener("load",e=>{if(e.target instanceof HTMLImageElement) schedule();},true);
window.addEventListener("pagehide",()=>{current=null;});
window.addEventListener("pageshow",schedule);
sync();

async function waitLoadedImages(root) {
  const pending = [...root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img")]
    .filter(img=>img.currentSrc && !img.complete);
  if (pending.length) {
    const controller = new AbortController();
    await Promise.race([
      Promise.all(pending.map(img=>new Promise(done=>{
        const opts={once:true,signal:controller.signal};
        img.addEventListener("load",done,opts);
        img.addEventListener("error",done,opts);
      }))),
      new Promise(done=>setTimeout(done,1200)),
    ]);
    controller.abort();
  }
}

button.onclick = async e => {
  if (!e.isTrusted || button.disabled) return;
  const root = activeNote();
  if (!root) return;
  button.disabled = true;
  button.textContent = "正在打开手绘风…";
  try {
    await waitLoadedImages(root);
    if (activeNote() !== root) return;
    const note = readLoadedNote(root);
    if (!note) return;

    const hasVideo = Boolean(root.querySelector("video, .xgplayer, .player-container"));
    let remixNote = { ...note, platform: "xiaohongshu", contentType: hasVideo ? "video" : "note" };

    if (hasVideo) {
      button.textContent = "读取缓存视频…";
      const extracted = await extractPageCachedVideo(note.noteId, true);
      const hasLocalBuf = Boolean(extracted?.ok && extracted?.buffer && extracted.buffer.byteLength >= 1024);
      const domComments = readDomComments(root);
      const topComments = mergeTopComments(extracted?.topComments, domComments);
      const coverUrl = note.images.length === 0 ? (extracted?.posterUrl || note.posterUrl || "") : "";

      // Persist video to local ViralMedia via viralClip + uploadCachedVideoBuffer so Remix Studio
      // receives a locally playable MP4 (bypassing XHS CDN anti-hotlink 403) (#637).
      const sendClip = () => chrome.runtime.sendMessage({
        type: "viralClip",
        payload: {
          platform: "xiaohongshu",
          contentType: "video",
          title: note.title,
          summary: note.text.slice(0, 240),
          rawText: note.text,
          sourceUrl: note.sourceUrl,
          authorName: note.authorName,
          likes: note.likes,
          collects: note.collects,
          comments: note.comments,
          imageCount: note.total,
          images: note.images.slice(0, 24),
          topComments,
          coverUrl,
          videoUrl: extracted?.videoUrl || "",
          videoUrls: Array.isArray(extracted?.videoUrls) ? extracted.videoUrls : [],
          durationSec: Number(extracted?.durationSec || 0),
          hasLocalVideoUpload: hasLocalBuf,
          ingestMode: "clipper",
        },
      });
      let clipRes = await sendClip();
      if (clipRes?.offline) {
        location.href = "handraw://studio";
        for (const delay of [2800, 2500, 3500]) {
          await new Promise(resolve => setTimeout(resolve, delay));
          clipRes = await sendClip();
          if (!clipRes?.offline) break;
        }
      }
      let localVideoPath = clipRes?.item?.videoPath || "";
      if (clipRes?.ok && hasLocalBuf && clipRes.item?.id) {
        button.textContent = "保存本地视频…";
        const up = await uploadCachedVideoBuffer(clipRes.item.id, extracted.buffer, extracted.mimeType, extracted.durationSec);
        if (up?.ok && up.videoPath) localVideoPath = up.videoPath;
      }
      remixNote = {
        ...remixNote,
        viralId: clipRes?.item?.id || "",
        videoPath: localVideoPath,
        videoUrl: extracted?.videoUrl || clipRes?.item?.videoUrl || "",
        durationSec: Number(extracted?.durationSec || 0),
      };
      button.textContent = "正在打开手绘风…";
    }

    const send = () => chrome.runtime.sendMessage({ type: "xhsRemix", note: remixNote });
    let result = await send();
    if (result?.offline) {
      location.href="handraw://studio";
      for (const delay of [2800,2500,3500]) {
        await new Promise(resolve=>setTimeout(resolve,delay));
        result=await send();
        if (!result?.offline) break;
      }
    }
    button.textContent = result?.ok
      ? (hasVideo && (remixNote.videoPath || remixNote.videoUrl) ? "✓ 视频已送入复刻" : "已发送到手绘风")
      : result?.error || "请先打开手绘风再试";
  } catch {
    button.textContent = "请刷新笔记页面后重试";
  } finally {
    setTimeout(()=>{button.textContent=label;button.disabled=false;sync();},1800);
  }
};

function parseLikeCountText(raw) {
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
function readDomComments(root) {
  const scopes = [root, document.querySelector(".comments-container")].filter(Boolean);
  const out = [];
  const seen = new Set();
  for (const scope of scopes) {
    for (const item of scope.querySelectorAll(".comment-item, .parent-comment")) {
      const target = item.classList.contains("parent-comment")
        ? (item.querySelector(":scope > .comment-item") || item)
        : item;
      const contentEl = target.querySelector(":scope > .right > .content, .content .note-text, .note-text, .content");
      const content = (contentEl?.innerText || contentEl?.textContent || "").trim().slice(0, 500);
      if (!content) continue;
      const key = content.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      const author = (target.querySelector(".author-wrapper .name, .author .name, .name")?.innerText || "").trim().slice(0, 48);
      const likes = parseLikeCountText(target.querySelector(".like .count, .like-wrapper .count")?.textContent || "");
      const time = (target.querySelector(".info .date span")?.innerText || "").trim().slice(0, 64);
      out.push({ author, content, likes, time });
      if (out.length >= 30) return out;
    }
  }
  return out;
}
function mergeTopComments(primary, secondary) {
  const out = [];
  const byKey = new Map();
  for (const list of [primary, secondary]) {
    if (!Array.isArray(list)) continue;
    for (const cm of list) {
      const content = String(cm?.content || "").trim().slice(0, 500);
      if (!content) continue;
      const key = content.toLowerCase();
      const author = String(cm?.author || "").trim().slice(0, 48);
      const likes = Math.max(0, Number(cm?.likes || 0) || 0);
      const time = String(cm?.time || "").trim().slice(0, 64);
      const ex = byKey.get(key);
      if (ex) {
        if (!ex.author && author) ex.author = author;
        if (likes > ex.likes) ex.likes = likes;
        if (!ex.time && time) ex.time = time;
        continue;
      }
      if (out.length >= 30) continue;
      const item = { author, content, likes, time };
      byKey.set(key, item);
      out.push(item);
    }
  }
  return out;
}
function extractPageCachedVideo(noteId, includeVideo = true) {
  if (document.documentElement.dataset.handrawXhsHook !== "1") {
    return Promise.resolve(null);
  }
  return new Promise((resolve) => {
    const reqId = `hdv_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
    let done = false;
    const finish = (val) => {
      if (done) return;
      done = true;
      window.removeEventListener("message", onMsg);
      clearTimeout(timer);
      resolve(val);
    };
    const onMsg = (ev) => {
      if (ev.source !== window || ev.data?.__handrawXhsMediaRes !== reqId) return;
      finish(ev.data);
    };
    const timer = setTimeout(() => finish(null), includeVideo ? 18000 : 1200);
    window.addEventListener("message", onMsg);
    try {
      window.postMessage({ __handrawXhsMediaReq: reqId, noteId: noteId || "", includeVideo: Boolean(includeVideo) }, "*");
    } catch {
      finish(null);
    }
  });
}

function uint8ToBase64(u8) {
  let bin = "";
  const step = 0x8000;
  for (let i = 0; i < u8.length; i += step) {
    bin += String.fromCharCode.apply(null, u8.subarray(i, i + step));
  }
  return btoa(bin);
}

function uploadCachedVideoBuffer(itemId, buffer, mimeType, durationSec) {
  return new Promise((resolve) => {
    if (!itemId || !buffer || buffer.byteLength < 1024) {
      resolve({ ok: false, error: "无有效缓存视频" });
      return;
    }
    let port;
    let settled = false;
    const done = (val) => {
      if (settled) return;
      settled = true;
      try { port?.disconnect(); } catch {}
      resolve(val);
    };
    try {
      port = chrome.runtime.connect({ name: "viralVideoUpload" });
    } catch (e) {
      done({ ok: false, error: String(e?.message || e) });
      return;
    }
    port.onMessage.addListener((msg) => {
      if (msg?.done) done(msg);
    });
    port.onDisconnect.addListener(() => {
      done({ ok: false, error: "连接已断开" });
    });
    try {
      const u8 = new Uint8Array(buffer);
      port.postMessage({
        type: "start",
        itemId,
        mimeType: mimeType || "video/mp4",
        durationSec: Number(durationSec || 0),
        totalBytes: u8.byteLength,
      });
      const CHUNK_SIZE = 1536 * 1024; // 1.5 MiB slices
      for (let off = 0; off < u8.byteLength; off += CHUNK_SIZE) {
        const slice = u8.subarray(off, Math.min(u8.byteLength, off + CHUNK_SIZE));
        port.postMessage({ type: "chunk", b64: uint8ToBase64(slice) });
      }
      port.postMessage({ type: "finish" });
    } catch (e) {
      done({ ok: false, error: String(e?.message || e) });
    }
  });
}

saveBtn.onclick = async e => {
  if (!e.isTrusted || saveBtn.disabled) return;
  const root = activeNote();
  if (!root) return;
  saveBtn.disabled = true;
  saveBtn.textContent = "收藏中…";
  try {
    await waitLoadedImages(root);
    if (activeNote() !== root) return;
    const note = readLoadedNote(root);
    if (!note) return;
    const hasVideo = Boolean(root.querySelector("video, .xgplayer, .player-container"));
    if (hasVideo) saveBtn.textContent = "读取缓存视频…";
    const extracted = await extractPageCachedVideo(note.noteId, hasVideo);
    const domComments = readDomComments(root);
    const topComments = mergeTopComments(extracted?.topComments, domComments);
    const hasLocalBuf = Boolean(extracted?.ok && extracted?.buffer && extracted.buffer.byteLength >= 1024);
    const coverUrl = note.images.length === 0 ? (extracted?.posterUrl || note.posterUrl || "") : "";
    const res = await chrome.runtime.sendMessage({
      type: "viralClip",
      payload: {
        platform: "xiaohongshu",
        contentType: (hasVideo || hasLocalBuf || extracted?.videoUrl) ? "video" : "note",
        title: note.title,
        summary: note.text.slice(0, 240),
        rawText: note.text,
        sourceUrl: note.sourceUrl,
        authorName: note.authorName,
        likes: note.likes,
        collects: note.collects,
        comments: note.comments,
        imageCount: note.total,
        images: note.images.slice(0, 24),
        topComments,
        coverUrl,
        videoUrl: extracted?.videoUrl || "",
        videoUrls: Array.isArray(extracted?.videoUrls) ? extracted.videoUrls : [],
        durationSec: Number(extracted?.durationSec || 0),
        hasLocalVideoUpload: hasLocalBuf,
        ingestMode: "clipper",
      },
    });
    if (!res?.ok) {
      saveBtn.textContent = res?.offline ? "客户端未开" : (res?.error || "收藏失败");
      return;
    }
    let localVideoSaved = Boolean(res.localVideoSaved);
    if (hasLocalBuf && res.item?.id) {
      saveBtn.textContent = "保存本地视频…";
      const up = await uploadCachedVideoBuffer(res.item.id, extracted.buffer, extracted.mimeType, extracted.durationSec);
      if (up?.ok) localVideoSaved = true;
    }
    if (localVideoSaved) {
      saveBtn.textContent = "✓ 已存本地视频";
    } else if (hasVideo && (extracted?.videoUrl || res.item?.videoUrl)) {
      saveBtn.textContent = "✓ 已收藏(视频)";
    } else {
      saveBtn.textContent = res.merged ? "✓ 已更新" : "✓ 已收藏";
    }
  } catch {
    saveBtn.textContent = "收藏失败";
  } finally {
    setTimeout(()=>{saveBtn.textContent=saveLabel;saveBtn.disabled=false;}, 2600);
  }
};
})();
