(() => {
  // Passive MAIN-world media & cache observer for Xiaohongshu video notes (#527).
  // Makes zero unsolicited network requests: passively observes the page's own
  // MediaSource/SourceBuffer chunks and SPA feed JSON responses, and reads from
  // Chrome's partitioned browser cache only on an explicit user clip click.
  if (window.__handrawXhsMediaHookInstalled) return;
  window.__handrawXhsMediaHookInstalled = true;
  try { document.documentElement.dataset.handrawXhsHook = "1"; } catch {}

  const MAX_MS_RECORDS = 3;
  const MAX_BUFFER_BYTES = 96 * 1024 * 1024;
  const MAX_FETCH_VIDEO_BYTES = 100 * 1024 * 1024;
  const MAX_NOTES_CACHE = 60;
  const MAX_MEDIA_URLS = 30;

  const msRecords = [];
  const msToRecord = new WeakMap();
  const sbToOwner = new WeakMap();
  const blobToRecord = new Map();
  const notesById = new Map();
  const commentsByNoteId = new Map();
  const recentMediaUrls = [];

  const parseCommentLikes = (v) => {
    if (typeof v === "number" && Number.isFinite(v)) return Math.max(0, Math.round(v));
    const s = String(v || "").replace(/,/g, "").trim();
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
  };

  const formatCommentTime = (rawTime) => {
    if (!rawTime) return "";
    if (typeof rawTime === "number" || /^\d{10,13}$/.test(String(rawTime))) {
      const ms = Number(rawTime) < 1e12 ? Number(rawTime) * 1000 : Number(rawTime);
      const d = new Date(ms);
      return Number.isNaN(d.getTime()) ? "" : d.toISOString();
    }
    return String(rawTime).trim().slice(0, 64);
  };

  const normalizeCommentObj = (raw) => {
    const c = unwrap(raw);
    if (!c || typeof c !== "object") return null;
    const content = String(c.content || c.text || "").trim().slice(0, 500);
    if (!content) return null;
    const userObj = unwrap(c.user_info || c.userInfo || c.user) || {};
    const author = String(userObj.nickname || userObj.nickName || userObj.name || c.author || "").trim().slice(0, 48);
    const likes = parseCommentLikes(c.like_count ?? c.likeCount ?? c.likes ?? 0);
    const time = formatCommentTime(c.create_time ?? c.createTime ?? c.time);
    return { author, content, likes, time };
  };

  const mergeCommentsIntoMap = (noteId, list) => {
    if (!noteId || !Array.isArray(list) || !list.length) return;
    let bucket = commentsByNoteId.get(noteId);
    if (!bucket) {
      bucket = [];
      commentsByNoteId.delete(noteId);
      commentsByNoteId.set(noteId, bucket);
      while (commentsByNoteId.size > MAX_NOTES_CACHE) {
        const firstKey = commentsByNoteId.keys().next().value;
        commentsByNoteId.delete(firstKey);
      }
    }
    const pushItem = (norm) => {
      if (!norm || !norm.content) return;
      const key = norm.content.toLowerCase();
      const existing = bucket.find((x) => x.content.toLowerCase() === key);
      if (existing) {
        if (!existing.author && norm.author) existing.author = norm.author;
        if (norm.likes > existing.likes) existing.likes = norm.likes;
        if (!existing.time && norm.time) existing.time = norm.time;
        return;
      }
      if (bucket.length < 30) bucket.push(norm);
    };
    for (const raw of list) {
      const c = unwrap(raw);
      if (!c) continue;
      pushItem(normalizeCommentObj(c));
      const sub = unwrap(c.sub_comments || c.subComments);
      if (Array.isArray(sub)) {
        for (const sc of sub.slice(0, 3)) {
          pushItem(normalizeCommentObj(sc));
        }
      }
    }
  };

  const pickHttp = (raw) => {
    const s = String(raw || "").trim().replace(/^http:\/\//i, "https://");
    return s.startsWith("https://") && !s.startsWith("blob:") ? s : "";
  };

  const isLikelyVideoUrl = (u) => {
    if (!u || !/^https:\/\//i.test(u)) return false;
    if (/\.(?:jpg|jpeg|png|webp|gif|svg|ico|css|js|json|vtt|woff2?)(?:[?#]|$)/i.test(u)) return false;
    return /sns-video-[^/]+\.xhscdn\.(?:com|net)|sns-bak-[^/]+\.xhscdn\.(?:com|net)|xhscdn\.(?:com|net)\/[^?#]*\.(?:mp4|m4s|mov|webm)|\.mp4(?:[?#]|$)/i.test(u);
  };

  const recordRecentMediaUrl = (url, mime = "") => {
    const clean = pickHttp(url);
    if (!clean) return;
    const lowMime = String(mime || "").toLowerCase();
    if (!isLikelyVideoUrl(clean) && !lowMime.startsWith("video/")) return;
    const idx = recentMediaUrls.findIndex((x) => x.url === clean);
    if (idx >= 0) recentMediaUrls.splice(idx, 1);
    recentMediaUrls.push({ url: clean, mime: lowMime, ts: Date.now() });
    if (recentMediaUrls.length > MAX_MEDIA_URLS) {
      recentMediaUrls.splice(0, recentMediaUrls.length - MAX_MEDIA_URLS);
    }
  };

  const getOrCreateMsRecord = (ms) => {
    let rec = msToRecord.get(ms);
    if (rec) return rec;
    rec = {
      ms,
      blobUrl: "",
      createdAt: Date.now(),
      lastAppendAt: 0,
      buffers: new Map(),
    };
    msToRecord.set(ms, rec);
    msRecords.push(rec);
    while (msRecords.length > MAX_MS_RECORDS) {
      const old = msRecords.shift();
      if (old?.blobUrl) blobToRecord.delete(old.blobUrl);
      if (old?.buffers) old.buffers.clear();
    }
    return rec;
  };

  const chunkFingerprint = (u8) => {
    const len = u8.byteLength;
    let h = String(len) + ":";
    const headN = Math.min(16, len);
    for (let i = 0; i < headN; i++) h += u8[i].toString(16).padStart(2, "0");
    if (len > 32) {
      h += ":";
      const start = len - 16;
      for (let i = start; i < len; i++) h += u8[i].toString(16).padStart(2, "0");
    }
    return h;
  };

  // 1. Passive MediaSource / SourceBuffer / URL.createObjectURL hooks
  try {
    const origCreateObjectURL = URL.createObjectURL.bind(URL);
    URL.createObjectURL = function (obj) {
      const url = origCreateObjectURL(obj);
      try {
        if (typeof MediaSource !== "undefined" && obj instanceof MediaSource && url) {
          const rec = getOrCreateMsRecord(obj);
          rec.blobUrl = url;
          blobToRecord.set(url, rec);
        }
      } catch {}
      return url;
    };
  } catch {}

  try {
    if (typeof MediaSource !== "undefined" && MediaSource.prototype?.addSourceBuffer) {
      const origAddSB = MediaSource.prototype.addSourceBuffer;
      MediaSource.prototype.addSourceBuffer = function (mimeType) {
        const sb = origAddSB.call(this, mimeType);
        try {
          const rec = getOrCreateMsRecord(this);
          const entry = {
            mime: String(mimeType || "").toLowerCase(),
            chunks: [],
            bytes: 0,
            hashes: new Set(),
            capped: false,
          };
          rec.buffers.set(sb, entry);
          sbToOwner.set(sb, { rec, entry });
        } catch {}
        return sb;
      };
    }
  } catch {}

  try {
    if (typeof SourceBuffer !== "undefined" && SourceBuffer.prototype?.appendBuffer) {
      const origAppend = SourceBuffer.prototype.appendBuffer;
      SourceBuffer.prototype.appendBuffer = function (data) {
        try {
          const owner = sbToOwner.get(this);
          if (owner && data && !owner.entry.capped) {
            let view = null;
            if (data instanceof ArrayBuffer) {
              view = new Uint8Array(data);
            } else if (ArrayBuffer.isView(data)) {
              view = new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
            }
            if (view && view.byteLength > 0) {
              const fp = chunkFingerprint(view);
              if (!owner.entry.hashes.has(fp)) {
                if (owner.entry.bytes + view.byteLength <= MAX_BUFFER_BYTES) {
                  const copy = new Uint8Array(view.byteLength);
                  copy.set(view);
                  owner.entry.chunks.push(copy);
                  owner.entry.bytes += copy.byteLength;
                  owner.entry.hashes.add(fp);
                  owner.rec.lastAppendAt = Date.now();
                } else {
                  owner.entry.capped = true;
                }
              }
            }
          }
        } catch {}
        return origAppend.call(this, data);
      };
    }
  } catch {}

  // 2. Passive SPA feed JSON & video URL observer (fetch + XHR)
  const unwrap = (v) =>
    v && typeof v === "object" && "_rawValue" in v
      ? v._rawValue
      : v && typeof v === "object" && "value" in v && Object.keys(v).length <= 3
        ? v.value
        : v;

  const extractVideoInfoFromNoteObj = (rawNote) => {
    const n = unwrap(rawNote);
    if (!n || typeof n !== "object") return null;
    const noteId = String(n.note_id || n.noteId || n.id || "").trim();
    const vidObj = unwrap(n.video) || {};
    const mediaObj = unwrap(vidObj.media) || {};
    const stream = unwrap(mediaObj.stream) || {};
    const urls = [];
    const pushUrl = (raw) => {
      const u = pickHttp(raw);
      if (u && !urls.includes(u)) urls.push(u);
    };
    const readCodecList = (arr) => {
      const list = unwrap(arr);
      if (!Array.isArray(list)) return;
      for (const sItem of list) {
        const it = unwrap(sItem) || {};
        pushUrl(it.master_url || it.masterUrl || it.url);
        const backups = unwrap(it.backup_urls || it.backupUrls);
        if (Array.isArray(backups)) {
          for (const b of backups) pushUrl(b);
        }
      }
    };
    readCodecList(stream.h264);
    const consumer = unwrap(vidObj.consumer) || {};
    const oKey = String(consumer.origin_video_key || consumer.originVideoKey || vidObj.origin_video_key || vidObj.originVideoKey || "")
      .trim()
      .replace(/^\/+/, "");
    if (oKey) {
      pushUrl(oKey.startsWith("http") ? oKey : `https://sns-video-bd.xhscdn.com/${oKey}`);
    }
    if (stream && typeof stream === "object") {
      for (const k of ["av1", "h265", "h266", ...Object.keys(stream)]) {
        if (k === "h264") continue;
        readCodecList(stream[k]);
      }
    }
    const rawDur = Number(unwrap(mediaObj.video)?.duration || unwrap(vidObj.capa)?.duration || 0);
    const durationSec = rawDur > 0 ? (rawDur > 36000 ? Math.round(rawDur / 1000) : Math.round(rawDur)) : 0;
    let posterUrl = "";
    const imgList = unwrap(n.image_list || n.imageList);
    if (Array.isArray(imgList) && imgList.length > 0) {
      const first = unwrap(imgList[0]) || {};
      posterUrl = pickHttp(first.url_default || first.urlDefault || first.url || first.info_list?.[0]?.url || first.infoList?.[0]?.url);
    }
    if (!posterUrl && n.cover) {
      const c = unwrap(n.cover) || {};
      posterUrl = pickHttp(c.url_default || c.urlDefault || c.url);
    }
    if (!urls.length && n.type !== "video") return null;
    return { noteId, videoUrls: urls, posterUrl, durationSec };
  };

  const cacheNoteVideoInfo = (info) => {
    if (!info || !info.noteId || !info.videoUrls.length) return;
    notesById.delete(info.noteId);
    notesById.set(info.noteId, { ...info, updatedAt: Date.now() });
    while (notesById.size > MAX_NOTES_CACHE) {
      const firstKey = notesById.keys().next().value;
      notesById.delete(firstKey);
    }
  };

  const ingestFeedPayload = (json, reqUrl = "") => {
    if (!json || typeof json !== "object") return;
    const items = json?.data?.items || json?.data?.notes || (Array.isArray(json?.items) ? json.items : []);
    if (Array.isArray(items)) {
      for (const item of items) {
        if (!item || typeof item !== "object") continue;
        const card = item.note_card || item.noteCard || item.note || item;
        const info = extractVideoInfoFromNoteObj(card);
        if (info) {
          if (!info.noteId && item.id) info.noteId = String(item.id);
          cacheNoteVideoInfo(info);
        }
        const nid = String(card?.note_id || card?.noteId || item.id || "").trim();
        const cList = item?.comments?.list || card?.comments?.list;
        if (nid && Array.isArray(cList) && cList.length) {
          mergeCommentsIntoMap(nid, cList);
        }
      }
    }
    const commentList = json?.data?.comments || json?.comments || json?.data?.list;
    if (Array.isArray(commentList) && commentList.length) {
      let nid = String(json?.data?.note_id || json?.data?.noteId || "").trim();
      if (!nid && reqUrl) {
        try {
          const uObj = new URL(reqUrl, location.origin);
          nid = String(uObj.searchParams.get("note_id") || uObj.searchParams.get("noteId") || "").trim();
        } catch {}
      }
      if (!nid) {
        nid = String(commentList[0]?.note_id || commentList[0]?.noteId || "").trim() ||
          (String(location.pathname || "").match(/\/(?:explore|discovery\/item|notes)\/([A-Za-z0-9]{16,32})/)?.[1] || "");
      }
      if (nid) mergeCommentsIntoMap(nid, commentList);
    }
  };

  const isFeedOrCommentEndpoint = (url) =>
    /\/api\/sns\/web\/v\d+\/(?:feed|homefeed|user_posted|note|comment\/)/i.test(String(url || ""));

  try {
    const origFetch = window.fetch.bind(window);
    window.fetch = function (input, init) {
      const reqUrl = typeof input === "string" ? input : input?.url || "";
      const p = origFetch(input, init);
      try {
        if (reqUrl) {
          p.then((resp) => {
            if (!resp || !resp.ok) return;
            const ct = String(resp.headers?.get?.("content-type") || "").toLowerCase();
            if (isFeedOrCommentEndpoint(reqUrl) && ct.includes("json")) {
              resp.clone().json().then((j) => ingestFeedPayload(j, reqUrl)).catch(() => {});
            } else if (isLikelyVideoUrl(reqUrl) || ct.startsWith("video/")) {
              recordRecentMediaUrl(reqUrl, ct);
            }
          }).catch(() => {});
        }
      } catch {}
      return p;
    };
  } catch {}

  try {
    const origOpen = XMLHttpRequest.prototype.open;
    const origSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.open = function (method, url, ...rest) {
      try { this.__handrawUrl = String(url || ""); } catch {}
      return origOpen.call(this, method, url, ...rest);
    };
    XMLHttpRequest.prototype.send = function (...args) {
      try {
        const u = this.__handrawUrl || "";
        if (u && (isFeedOrCommentEndpoint(u) || isLikelyVideoUrl(u))) {
          this.addEventListener("load", () => {
            try {
              const ct = String(this.getResponseHeader("content-type") || "").toLowerCase();
              if (isFeedOrCommentEndpoint(u) && ct.includes("json")) {
                const parsed = this.responseType === "json"
                  ? this.response
                  : (typeof this.responseText === "string" && this.responseText ? JSON.parse(this.responseText) : null);
                if (parsed) ingestFeedPayload(parsed, u);
              } else if (isLikelyVideoUrl(u) || ct.startsWith("video/")) {
                recordRecentMediaUrl(this.responseURL || u, ct);
              }
            } catch {}
          }, { once: true });
        }
      } catch {}
      return origSend.apply(this, args);
    };
  } catch {}

  // 3. On-demand extraction triggered only by trusted user click in xhs-remix.js
  const hasValidVideoHeader = (u8) => {
    if (!u8 || u8.byteLength < 16) return false;
    // WebM / Matroska EBML
    if (u8[0] === 0x1a && u8[1] === 0x45 && u8[2] === 0xdf && u8[3] === 0xa3) return true;
    // MP4 / fMP4 ISO BMFF box types at offset 4
    const box = String.fromCharCode(u8[4], u8[5], u8[6], u8[7]);
    if (["ftyp", "moov", "moof", "mdat", "styp", "free", "wide", "sidx"].includes(box)) return true;
    // Ogg
    if (u8[0] === 0x4f && u8[1] === 0x67 && u8[2] === 0x67 && u8[3] === 0x53) return true;
    return false;
  };

  const concatChunks = (chunks, totalBytes) => {
    const out = new Uint8Array(totalBytes);
    let offset = 0;
    for (const c of chunks) {
      out.set(c, offset);
      offset += c.byteLength;
    }
    return out;
  };

  const findActiveVideoEl = () => {
    const containers = document.querySelectorAll("#noteContainer, .note-container, .note-detail-mask");
    for (const c of containers) {
      if (!c.getClientRects().length) continue;
      const v = c.querySelector("video");
      if (v) return v;
    }
    const all = [...document.querySelectorAll("video")];
    return all.find((v) => v.getClientRects().length && (v.currentSrc || v.src)) || all[0] || null;
  };

  const collectInitialStateVideoInfo = (noteId) => {
    try {
      const st = window.__INITIAL_STATE__;
      const detailMap = unwrap(st?.note?.noteDetailMap) || {};
      const entries = Object.values(detailMap).filter((v) => v && v.note);
      const chosen = (noteId && entries.find((e) => e?.note?.noteId === noteId)) || entries[entries.length - 1] || entries[0];
      const cList = unwrap(chosen?.comments?.list);
      const resolvedId = String(chosen?.note?.noteId || noteId || "").trim();
      if (resolvedId && Array.isArray(cList) && cList.length) {
        mergeCommentsIntoMap(resolvedId, cList);
      }
      if (!chosen?.note) return null;
      return extractVideoInfoFromNoteObj(chosen.note);
    } catch {
      return null;
    }
  };

  const readBufferedRatio = (videoEl) => {
    if (!videoEl || !Number.isFinite(videoEl.duration) || videoEl.duration <= 0) return 0;
    try {
      let covered = 0;
      for (let i = 0; i < videoEl.buffered.length; i++) {
        covered += Math.max(0, videoEl.buffered.end(i) - videoEl.buffered.start(i));
      }
      return covered / videoEl.duration;
    } catch {
      return 0;
    }
  };

  const pickMuxedMseEntry = (activeSrc) => {
    let rec = activeSrc && blobToRecord.get(activeSrc);
    if (!rec && msRecords.length > 0) {
      // Fallback to most recently appended MediaSource if blob URL changed
      rec = [...msRecords].sort((a, b) => (b.lastAppendAt || 0) - (a.lastAppendAt || 0))[0];
    }
    if (!rec || !rec.buffers || rec.buffers.size === 0) return null;
    const list = [...rec.buffers.values()].filter((e) => e.bytes >= 16 * 1024 && !e.capped);
    if (!list.length) return null;
    // Prefer single-track muxed buffer (both video & audio, or sole video buffer)
    const muxed = list.find((e) => e.mime.startsWith("video/") && (rec.buffers.size === 1 || /mp4a|opus|aac|vorbis/i.test(e.mime)));
    if (!muxed) return null;
    const ended = rec.ms?.readyState === "ended";
    return { entry: muxed, ended };
  };

  const tryFetchFromBrowserCache = async (urls) => {
    for (const url of urls.slice(0, 4)) {
      try {
        const resp = await window.fetch(url, {
          method: "GET",
          cache: "force-cache",
          credentials: "omit",
          signal: AbortSignal.timeout(25000),
        });
        if (!resp.ok) continue;
        const ct = String(resp.headers.get("content-type") || "").toLowerCase();
        if (ct.includes("text/html") || ct.includes("application/json")) continue;
        const cl = Number(resp.headers.get("content-length") || 0);
        if (cl > MAX_FETCH_VIDEO_BYTES) continue;
        const buf = await resp.arrayBuffer();
        if (buf.byteLength < 16 * 1024 || buf.byteLength > MAX_FETCH_VIDEO_BYTES) continue;
        const u8 = new Uint8Array(buf);
        if (!hasValidVideoHeader(u8)) continue;
        const mimeType = ct.startsWith("video/") ? ct.split(";")[0].trim() : (u8[0] === 0x1a ? "video/webm" : "video/mp4");
        return { buffer: buf, mimeType, videoUrl: url };
      } catch {}
    }
    return null;
  };

  window.addEventListener("message", async (ev) => {
    if (ev.source !== window || !ev.data || !ev.data.__handrawXhsMediaReq) return;
    const reqId = ev.data.__handrawXhsMediaReq;
    const includeVideo = ev.data.includeVideo !== false;
    const noteId = String(ev.data.noteId || "").trim() ||
      (String(location.pathname || "").match(/\/(?:explore|discovery\/item|notes)\/([A-Za-z0-9]{16,32})/)?.[1] || "");

    const reply = (payload, transfer = []) => {
      try {
        window.postMessage({ __handrawXhsMediaRes: reqId, ...payload }, "*", transfer);
      } catch {}
    };

    try {
      const fromInit = collectInitialStateVideoInfo(noteId);
      const topComments = (noteId && commentsByNoteId.get(noteId)) ? [...commentsByNoteId.get(noteId)] : [];

      if (!includeVideo) {
        reply({
          ok: false,
          source: "comments-only",
          topComments,
        });
        return;
      }

      const videoEl = findActiveVideoEl();
      const activeSrc = String(videoEl?.currentSrc || videoEl?.getAttribute?.("src") || videoEl?.src || "").trim();
      let durationSec = videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0
        ? Math.round(videoEl.duration)
        : 0;
      let posterUrl = pickHttp(videoEl?.poster || videoEl?.getAttribute?.("poster") || "");

      const candidates = [];
      const addCand = (raw) => {
        const u = pickHttp(raw);
        if (u && !candidates.includes(u)) candidates.push(u);
      };
      addCand(activeSrc);

      const fromFeed = noteId ? notesById.get(noteId) : null;
      if (fromFeed) {
        for (const u of fromFeed.videoUrls) addCand(u);
        if (!posterUrl && fromFeed.posterUrl) posterUrl = fromFeed.posterUrl;
        if (!durationSec && fromFeed.durationSec) durationSec = fromFeed.durationSec;
      }

      if (fromInit) {
        for (const u of fromInit.videoUrls) addCand(u);
        if (!posterUrl && fromInit.posterUrl) posterUrl = fromInit.posterUrl;
        if (!durationSec && fromInit.durationSec) durationSec = fromInit.durationSec;
      }

      for (let i = recentMediaUrls.length - 1; i >= 0; i--) {
        addCand(recentMediaUrls[i].url);
      }

      try {
        const perf = performance.getEntriesByType("resource") || [];
        for (let i = perf.length - 1; i >= 0; i--) {
          const u = pickHttp(perf[i]?.name);
          if (u && isLikelyVideoUrl(u)) addCand(u);
        }
      } catch {}

      const mse = pickMuxedMseEntry(activeSrc);
      const bufferedRatio = readBufferedRatio(videoEl);

      // Tier 1: Complete single-track muxed MSE buffer already in RAM (0 network!)
      if (mse && (mse.ended || bufferedRatio >= 0.92)) {
        const u8 = concatChunks(mse.entry.chunks, mse.entry.bytes);
        if (hasValidVideoHeader(u8)) {
          const mimeType = mse.entry.mime.includes("webm") ? "video/webm" : "video/mp4";
          reply({
            ok: true,
            source: "mse-ram",
            mimeType,
            videoUrl: candidates[0] || "",
            videoUrls: candidates.slice(0, 4),
            posterUrl,
            durationSec,
            topComments,
            buffer: u8.buffer,
          }, [u8.buffer]);
          return;
        }
      }

      // Tier 2: Read directly from Chrome's partitioned browser HTTP cache inside the tab
      if (candidates.length > 0) {
        const cached = await tryFetchFromBrowserCache(candidates);
        if (cached) {
          reply({
            ok: true,
            source: "browser-cache",
            mimeType: cached.mimeType,
            videoUrl: cached.videoUrl,
            videoUrls: candidates.slice(0, 4),
            posterUrl,
            durationSec,
            topComments,
            buffer: cached.buffer,
          }, [cached.buffer]);
          return;
        }
      }

      // Tier 3: Partial muxed MSE RAM buffer fallback (if direct URL couldn't be read in page)
      if (mse) {
        const u8 = concatChunks(mse.entry.chunks, mse.entry.bytes);
        if (hasValidVideoHeader(u8)) {
          const mimeType = mse.entry.mime.includes("webm") ? "video/webm" : "video/mp4";
          reply({
            ok: true,
            source: "mse-partial",
            mimeType,
            videoUrl: candidates[0] || "",
            videoUrls: candidates.slice(0, 4),
            posterUrl,
            durationSec,
            topComments,
            buffer: u8.buffer,
          }, [u8.buffer]);
          return;
        }
      }

      // Tier 4: Hand candidate URLs to extension background worker (bypasses CORS)
      reply({
        ok: false,
        source: "url-only",
        videoUrl: candidates[0] || "",
        videoUrls: candidates.slice(0, 4),
        posterUrl,
        durationSec,
        topComments,
      });
    } catch (err) {
      reply({ ok: false, error: String(err?.message || err || "extract failed") });
    }
  });
})();
