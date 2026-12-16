// Sandboxed Dedicated Web Worker for YouTube TVHTML5 EJS signature/n solving (#581).
// Physically isolated from the main Window/DOM and explicitly shadows globalThis/window/location
// so core.min.js's `globalThis.location = new URL(...)` can NEVER redirect the client window
// or throw on DedicatedWorkerGlobalScope's read-only WorkerLocation.

let jscPromise = null;
const preprocessedCache = new Map();

self.__runSandboxedEJS = function runSandboxedEJS(code, resultObj) {
  const fakeLoc = new URL("https://www.youtube.com/watch?v=yt-dlp-wins");
  const sb = {
    location: fakeLoc,
    document: Object.create(null),
    navigator: Object.create(null),
    XMLHttpRequest: { prototype: {} },
    URL,
    URLSearchParams,
    console,
    Math,
    Date,
    RegExp,
    Array,
    Object,
    String,
    Number,
    Boolean,
    JSON,
    Error,
    TypeError,
    RangeError,
    Map,
    Set,
    Uint8Array,
    Int32Array,
    decodeURIComponent,
    encodeURIComponent,
    parseInt,
    parseFloat,
    isNaN,
    isFinite,
    atob: typeof atob === "function" ? atob.bind(self) : undefined,
    btoa: typeof btoa === "function" ? btoa.bind(self) : undefined,
  };
  sb.globalThis = sb;
  sb.window = sb;
  sb.self = sb;
  const fn = new Function(
    "_result",
    "globalThis",
    "window",
    "self",
    "location",
    "document",
    "navigator",
    "XMLHttpRequest",
    code
  );
  fn(resultObj, sb, sb, sb, fakeLoc, sb.document, sb.navigator, sb.XMLHttpRequest);
};

async function loadJSC() {
  if (jscPromise) return jscPromise;
  jscPromise = (async () => {
    const [libRes, coreRes] = await Promise.all([
      fetch("/vendor/yt-ejs/lib.min.js"),
      fetch("/vendor/yt-ejs/core.min.js"),
    ]);
    if (!libRes.ok || !coreRes.ok) {
      throw new Error("加载 YouTube 流解析脚本失败");
    }
    const [libJS, rawCoreJS] = await Promise.all([libRes.text(), coreRes.text()]);
    const target = 'Function("_result",e)(r)';
    if (!rawCoreJS.includes(target)) {
      throw new Error("YouTube 流解析器沙箱补丁不匹配");
    }
    const safeCoreJS = rawCoreJS.replace(target, "self.__runSandboxedEJS(e,r)");
    const factory = new Function(
      `${libJS}\n` +
      `const _root = (typeof lib !== "undefined" && lib && lib.lib) ? lib.lib : lib;\n` +
      `const require = (name) => { const r = _root ? _root[name] : undefined; if (!r) throw new Error("Missing EJS lib: " + name); return r; };\n` +
      `${safeCoreJS}\n` +
      `return jsc.default || jsc;`
    );
    const jsc = factory();
    if (typeof jsc !== "function") {
      throw new Error("YouTube 流解析器初始化失败");
    }
    return jsc;
  })().catch((err) => {
    jscPromise = null;
    throw err;
  });
  return jscPromise;
}

self.onmessage = async (ev) => {
  const { id, playerKey, playerJS, encSig, nVal } = ev.data || {};
  try {
    const reqs = [];
    if (encSig) reqs.push({ type: "sig", challenges: [encSig] });
    if (nVal) reqs.push({ type: "n", challenges: [nVal] });
    if (reqs.length === 0) {
      self.postMessage({ id, ok: true, sig: "", n: "", cachedKey: "" });
      return;
    }

    const jsc = await loadJSC();
    const cachedPre = playerKey ? preprocessedCache.get(playerKey) : "";
    const input = cachedPre
      ? { type: "preprocessed", preprocessed_player: cachedPre, requests: reqs }
      : { type: "player", player: playerJS, requests: reqs, output_preprocessed: true };

    const out = jsc(input);
    if (!out || out.type === "error") {
      throw new Error(out?.error || "YouTube 播放签名求解失败");
    }
    let cachedKey = "";
    if (playerKey && out.preprocessed_player) {
      if (preprocessedCache.size > 4) preprocessedCache.clear();
      preprocessedCache.set(playerKey, out.preprocessed_player);
      cachedKey = playerKey;
    }

    let solvedSig = "";
    let solvedN = "";
    for (const r of (out.responses || [])) {
      if (r?.type !== "result" || !r.data) continue;
      if (encSig && r.data[encSig]) solvedSig = String(r.data[encSig]);
      if (nVal && r.data[nVal]) solvedN = String(r.data[nVal]);
    }
    self.postMessage({ id, ok: true, sig: solvedSig, n: solvedN, cachedKey });
  } catch (err) {
    self.postMessage({ id, ok: false, error: err?.message || String(err) });
  }
};
