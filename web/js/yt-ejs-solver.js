// Lightweight YouTube TVHTML5 stream resolver powered by the client's own WebView V8 engine (#580).
// Eliminates heavy Go JS engines (goja) and muxers (mp4ff) while loading playable muxed MP4
// directly into the manual frame-capture workbench (remix.js).

import { api } from "./api.js";

let solverFnPromise = null;
const preprocessedCache = new Map(); // playerKey -> preprocessed_player string

async function loadEJSSolver() {
  if (solverFnPromise) return solverFnPromise;
  solverFnPromise = (async () => {
    const [libRes, coreRes] = await Promise.all([
      fetch("/vendor/yt-ejs/lib.min.js"),
      fetch("/vendor/yt-ejs/core.min.js"),
    ]);
    if (!libRes.ok || !coreRes.ok) {
      throw new Error("加载 YouTube 流解析脚本失败");
    }
    const [libJS, coreJS] = await Promise.all([libRes.text(), coreRes.text()]);
    const factory = new Function(
      `${libJS}\n` +
      `const _root = (typeof lib !== "undefined" && lib && lib.lib) ? lib.lib : lib;\n` +
      `const require = (name) => { const r = _root ? _root[name] : undefined; if (!r) throw new Error("Missing EJS lib: " + name); return r; };\n` +
      `${coreJS}\n` +
      `return jsc.default || jsc;`
    );
    const jsc = factory();
    if (typeof jsc !== "function") {
      throw new Error("YouTube 流解析器初始化失败");
    }
    return jsc;
  })().catch((err) => {
    solverFnPromise = null;
    throw err;
  });
  return solverFnPromise;
}

export async function solveYouTubeChallengesInWebView({ playerKey, playerJS, encSig, nVal }) {
  const reqs = [];
  if (encSig) reqs.push({ type: "sig", challenges: [encSig] });
  if (nVal) reqs.push({ type: "n", challenges: [nVal] });
  if (reqs.length === 0) return { sig: "", n: "" };

  const jsc = await loadEJSSolver();
  const cachedPre = playerKey ? preprocessedCache.get(playerKey) : "";
  const input = cachedPre
    ? { type: "preprocessed", preprocessed_player: cachedPre, requests: reqs }
    : { type: "player", player: playerJS, requests: reqs, output_preprocessed: true };

  const out = jsc(input);
  if (!out || out.type === "error") {
    throw new Error(out?.error || "YouTube 播放签名求解失败");
  }
  if (playerKey && out.preprocessed_player) {
    if (preprocessedCache.size > 4) preprocessedCache.clear();
    preprocessedCache.set(playerKey, out.preprocessed_player);
  }

  let solvedSig = "";
  let solvedN = "";
  for (const r of (out.responses || [])) {
    if (r?.type !== "result" || !r.data) continue;
    if (encSig && r.data[encSig]) solvedSig = String(r.data[encSig]);
    if (nVal && r.data[nVal]) solvedN = String(r.data[nVal]);
  }
  return { sig: solvedSig, n: solvedN };
}

/**
 * Prepares, solves in WebView V8, and downloads a playable YouTube MP4 to local disk
 * so remix.js can mount <video> for manual timeline scrubbing & frame capture (#580).
 */
export async function ensureYouTubeLocalVideo({ sourceUrl, itemId = "", postId = "", onStage = null }) {
  const report = (msg, pct = 0) => {
    try { onStage?.(msg, pct); } catch {}
  };
  report("正在解析 YouTube 视频流…", 12);
  const prep = await api("POST", "/api/viral/youtube/prepare-stream", {
    url: sourceUrl,
    cachedPlayerKeys: [...preprocessedCache.keys()],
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
