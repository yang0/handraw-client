// Lightweight YouTube TVHTML5 stream resolver powered by a sandboxed Web Worker (#580, #581).
// Eliminates heavy Go JS engines (goja) and muxers (mp4ff) while loading playable muxed MP4
// directly into the manual frame-capture workbench (remix.js) without ever touching window.location.

import { api } from "./api.js";

let workerInstance = null;
let reqSeq = 1;
const pending = new Map();
const knownCachedKeys = new Set();

function getEJSWorker() {
  if (workerInstance) return workerInstance;
  const w = new Worker("/js/yt-ejs-worker.js");
  w.onmessage = (ev) => {
    const { id, ok, sig, n, cachedKey, error } = ev.data || {};
    if (cachedKey) {
      if (knownCachedKeys.size > 4) knownCachedKeys.clear();
      knownCachedKeys.add(cachedKey);
    }
    const entry = pending.get(id);
    if (!entry) return;
    pending.delete(id);
    if (ok) entry.resolve({ sig: sig || "", n: n || "" });
    else entry.reject(new Error(error || "YouTube 播放签名求解失败"));
  };
  w.onerror = (ev) => {
    const err = new Error(ev?.message || "YouTube 流解析 Worker 异常");
    for (const entry of pending.values()) entry.reject(err);
    pending.clear();
    try { w.terminate(); } catch {}
    workerInstance = null;
  };
  workerInstance = w;
  return w;
}

export async function solveYouTubeChallengesInWebView({ playerKey, playerJS, encSig, nVal }) {
  if (!encSig && !nVal) return { sig: "", n: "" };
  const w = getEJSWorker();
  const id = reqSeq++;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      if (pending.has(id)) {
        pending.delete(id);
        reject(new Error("YouTube 播放签名计算超时"));
      }
    }, 25000);
    pending.set(id, {
      resolve: (v) => { clearTimeout(timer); resolve(v); },
      reject: (e) => { clearTimeout(timer); reject(e); },
    });
    w.postMessage({ id, playerKey: playerKey || "", playerJS: playerJS || "", encSig: encSig || "", nVal: nVal || "" });
  });
}

/**
 * Prepares, solves in a sandboxed Web Worker, and downloads a playable YouTube MP4 to local disk
 * so remix.js can mount <video> for manual timeline scrubbing & frame capture (#580, #581).
 */
export async function ensureYouTubeLocalVideo({ sourceUrl, itemId = "", postId = "", onStage = null }) {
  const report = (msg, pct = 0) => {
    try { onStage?.(msg, pct); } catch {}
  };
  report("正在解析 YouTube 视频流…", 12);
  const prep = await api("POST", "/api/viral/youtube/prepare-stream", {
    url: sourceUrl,
    cachedPlayerKeys: [...knownCachedKeys],
  });
  if (!prep?.rawUrl) {
    throw new Error(prep?.error || "未能获取到可缓存的 YouTube 视频流");
  }

  let finalUrl = prep.rawUrl;
  if (prep.encSig || prep.nVal) {
    report("正在计算视频播放签名…", 28);
    const { sig, n } = await solveYouTubeChallengesInWebView({
      playerKey: prep.playerKey || "",
      playerJS: prep.playerJS || "",
      encSig: prep.encSig || "",
      nVal: prep.nVal || "",
    });
    const u = new URL(prep.rawUrl);
    if (prep.encSig && sig) u.searchParams.set(prep.sigParam || "sig", sig);
    if (prep.nVal && n) u.searchParams.set("n", n);
    finalUrl = u.toString();
  }

  const totalMB = prep.contentLength > 0 ? (prep.contentLength / (1024 * 1024)).toFixed(1) : "";
  report(totalMB ? `正在下载 MP4 到本机（约 ${totalMB} MB），完成后可自由拖动截帧…` : "正在下载 MP4 到本机，完成后可自由拖动截帧…", 45);
  const cached = await api("POST", "/api/viral/youtube/cache-mp4", {
    itemId,
    postId,
    finalUrl,
    userAgent: prep.userAgent || "",
    contentLength: prep.contentLength || 0,
    durationSec: prep.durationSec || 0,
  });
  if (!cached?.videoPath) {
    throw new Error(cached?.error || "下载 YouTube 视频到本地失败");
  }
  report("✓ 视频已就绪，可自由拖动进度条手动截帧", 100);
  return cached;
}
