import { api, bindIntentPrefetch, bindRemoteImgRetry, canSoftRefreshView, clear, closeModal, copyText, el, getCachedApi, inkFeedback, isLoggedIn, localImg, onEvent, openURL, prefetchApi, pulseAnchor, remoteThumb, showModal, toast } from "../api.js";
import { createAutoShareMicroPill, createSectionAutoShareToggle } from "../autoshare.js";
import { createCardSizeSwitcher, masonry } from "../masonry.js";
import { openBatchShareInspirationsModal, openInspirationRemixModal, openShareInspirationModal, preheatInspirationDetail } from "./work-remix-modal.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";
import { openPromptPackMarketModal, renderPromptPacksTab } from "./prompt-packs.js";

const SOURCE_LABELS = {
  x: "X 采集",
  chatgpt: "ChatGPT 抓取",
  xiaohongshu: "小红书",
  weixin: "公众号",
  zhihu: "知乎",
  jike: "即刻",
  rss: "RSS 订阅",
  chrome: "浏览器剪藏",
  web: "网页采集",
  local: "我的生图",
  community: "社区收藏",
  import: "手动收集",
};

const UNGROUPED_FOLDER = "__ungrouped__";
const FOLDER_PRESET_SUGGESTIONS = ["小红书封面", "公众号配图", "电商主图", "品牌提案", "待出图参考", "配色灵感"];
const PAGE_SIZE_OPTIONS = [24, 48, 96];
const PAGE_SIZE_STORAGE_KEY = "handraw_insp_page_size";
const INSP_BATCH_SIZE = 24;

function isInspirationImageFile(f) {
  if (!f) return false;
  const type = String(f.type || "").toLowerCase();
  if (type.startsWith("image/")) return true;
  return /\.(png|jpe?g|webp|gif|bmp)$/i.test(String(f.name || ""));
}

function extractClipboardImageFiles(clipboardData) {
  const out = [];
  const items = Array.from(clipboardData?.items || []);
  for (const it of items) {
    if (it && it.kind === "file") {
      const f = it.getAsFile?.();
      if (isInspirationImageFile(f)) out.push(f);
    }
  }
  if (out.length) return out;
  const files = Array.from(clipboardData?.files || []);
  for (const f of files) {
    if (isInspirationImageFile(f)) out.push(f);
  }
  return out;
}

function extractDraggedImageUrl(dataTransfer) {
  if (!dataTransfer) return "";
  const uriList = String(dataTransfer.getData("text/uri-list") || "").trim();
  if (uriList) {
    const first = uriList.split(/\r?\n/).map((s) => s.trim()).find((s) => s && !s.startsWith("#"));
    if (first && /^https?:\/\/\S+/i.test(first)) return first;
  }
  const html = String(dataTransfer.getData("text/html") || "");
  const m = html.match(/<img[^>]+src=["'](https?:\/\/[^"']+)["']/i);
  if (m && m[1]) return m[1];
  return "";
}

function buildInfiniteFeedFooter({
  loadedCount,
  total,
  hasMore,
  loadingMore,
  lastError,
  onLoadMore,
}) {
  const hasMoreGlobal = typeof hasMore === "boolean" ? hasMore : loadedCount < total;

  if (loadingMore) {
    return el("div", { class: "pp-feed-status" },
      el("span", { class: "pp-feed-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
      el("span", null, "正在加载更多灵感…")
    );
  }

  if (lastError) {
    return el("div", { class: "pp-feed-status" },
      el("span", { class: "muted" }, `加载失败：${lastError}`),
      el("button", { type: "button", class: "btn btn-sm", onClick: onLoadMore }, "重试")
    );
  }

  if (hasMoreGlobal) {
    return el("div", { class: "pp-feed-status" },
      el("span", { class: "muted" }, `已加载 ${loadedCount} / ${total} 条`),
      el("button", {
        type: "button",
        class: "btn-link",
        style: { fontSize: "12px" },
        onClick: onLoadMore,
      }, "加载更多")
    );
  }

  return el("div", { class: "pp-feed-end" },
    el("span", null, `— 已浏览全部 ${total} 条 —`)
  );
}

function bindFeedSentinelObserver(sentinelEl, rootEl, onIntersect) {
  if (!sentinelEl || typeof IntersectionObserver === "undefined") return null;
  const scrollRoot = document.getElementById("main") || null;
  const obs = new IntersectionObserver((entries) => {
    if (!rootEl?.isConnected) {
      obs.disconnect();
      return;
    }
    if (entries.some((e) => e.isIntersecting)) {
      void onIntersect();
    }
  }, { root: scrollRoot, rootMargin: "0px 0px 720px 0px" });
  obs.observe(sentinelEl);
  return obs;
}
const PLAZA_CACHE_STORAGE_KEY = "handraw-insp-plaza-cache-v1";
const PLAZA_CACHE_MAX_ENTRIES = 12;
const plazaMemoryCache = new Map();

function readPlazaCacheMap() {
  try {
    const raw = JSON.parse(localStorage.getItem(PLAZA_CACHE_STORAGE_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function writePlazaCacheMap(cacheMap) {
  const entries = Object.entries(cacheMap || {})
    .filter(([, v]) => v && typeof v === "object" && Array.isArray(v.items))
    .sort((a, b) => (Number(b[1]?.cachedAt) || 0) - (Number(a[1]?.cachedAt) || 0))
    .slice(0, PLAZA_CACHE_MAX_ENTRIES);
  while (entries.length >= 0) {
    try {
      localStorage.setItem(PLAZA_CACHE_STORAGE_KEY, JSON.stringify(Object.fromEntries(entries)));
      return;
    } catch {
      if (entries.length === 0) return;
      entries.pop();
    }
  }
}

function readPlazaCacheEntry(cacheKey) {
  const key = String(cacheKey || "").trim();
  if (!key) return null;
  if (plazaMemoryCache.has(key)) return plazaMemoryCache.get(key);
  const map = readPlazaCacheMap();
  const entry = map[key];
  if (!entry || !Array.isArray(entry.items)) return null;
  plazaMemoryCache.set(key, entry);
  return entry;
}

function writePlazaCacheEntry(cacheKey, res) {
  const key = String(cacheKey || "").trim();
  if (!key || !res || !Array.isArray(res.items)) return null;
  const entry = {
    items: res.items,
    total: Number(res.total ?? res.items.length),
    nextOffset: Number.isFinite(Number(res.nextOffset)) ? Number(res.nextOffset) : res.items.length,
    hasMore: typeof res.hasMore === "boolean" ? res.hasMore : (res.items.length < Number(res.total ?? res.items.length)),
    siteBase: res.siteBase || "https://handraw-style.com",
    cachedAt: Date.now(),
  };
  plazaMemoryCache.set(key, entry);
  const map = readPlazaCacheMap();
  map[key] = entry;
  writePlazaCacheMap(map);
  return entry;
}

function plazaPayloadSignature(res) {
  try {
    return JSON.stringify({
      total: Number(res?.total ?? res?.items?.length ?? 0),
      items: (res?.items || []).map((it) => [
        it.id,
        it.title,
        it.price,
        Boolean(it.promptLocked),
        Boolean(it.liked),
        Number(it.likes ?? it.likeCount ?? 0),
        Boolean(it.favorited || it.collected),
        Number(it.favorites ?? it.favoriteCount ?? 0),
        Number(it.unlockCount ?? 0),
        Number(it.commentCount ?? 0),
        it.imageUrl || "",
      ]),
    });
  } catch {
    return "";
  }
}

const VAULT_CACHE_STORAGE_KEY = "handraw-insp-vault-cache-v1";
const VAULT_CACHE_MAX_ENTRIES = 8;
const VAULT_CACHE_MAX_ITEMS = 48;
const vaultMemoryCache = new Map();

function readVaultCacheMap() {
  try {
    const raw = JSON.parse(localStorage.getItem(VAULT_CACHE_STORAGE_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return {};
}

function writeVaultCacheMap(cacheMap) {
  const entries = Object.entries(cacheMap || {})
    .filter(([, v]) => v && typeof v === "object" && Array.isArray(v.items))
    .sort((a, b) => (Number(b[1]?.cachedAt) || 0) - (Number(a[1]?.cachedAt) || 0))
    .slice(0, VAULT_CACHE_MAX_ENTRIES);
  while (entries.length >= 0) {
    try {
      localStorage.setItem(VAULT_CACHE_STORAGE_KEY, JSON.stringify(Object.fromEntries(entries)));
      return;
    } catch {
      if (entries.length === 0) return;
      entries.pop();
    }
  }
}

function readVaultCacheEntry(cacheKey) {
  const key = String(cacheKey || "").trim();
  if (!key) return null;
  if (vaultMemoryCache.has(key)) return vaultMemoryCache.get(key);
  const map = readVaultCacheMap();
  const entry = map[key];
  if (!entry || !Array.isArray(entry.items)) return null;
  vaultMemoryCache.set(key, entry);
  return entry;
}

function writeVaultCacheEntry(cacheKey, res) {
  const key = String(cacheKey || "").trim();
  if (!key || !res || !Array.isArray(res.items)) return null;
  vaultMemoryCache.set(key, res);
  const compactEntry = {
    items: res.items.slice(0, VAULT_CACHE_MAX_ITEMS),
    tags: Array.isArray(res.tags) ? res.tags : [],
    folderItems: Array.isArray(res.folderItems) ? res.folderItems : [],
    folders: Array.isArray(res.folders) ? res.folders : [],
    totalCount: Number(res.totalCount ?? res.items.length),
    favoriteCount: Number(res.favoriteCount ?? 0),
    ungroupedCount: Number(res.ungroupedCount ?? 0),
    siteBase: res.siteBase || "",
    clipEndpoint: res.clipEndpoint || "",
    clipExtensionDir: res.clipExtensionDir || "",
    clipExtensionExists: res.clipExtensionExists,
    cachedAt: Date.now(),
  };
  const map = readVaultCacheMap();
  map[key] = compactEntry;
  writeVaultCacheMap(map);
  return compactEntry;
}

function vaultPayloadSignature(res) {
  try {
    return JSON.stringify({
      total: Number(res?.totalCount ?? res?.items?.length ?? 0),
      fav: Number(res?.favoriteCount ?? 0),
      ungrouped: Number(res?.ungroupedCount ?? 0),
      folders: (res?.folderItems || []).map((f) => [f.name, f.count]),
      tags: (res?.tags || []).map((t) => (typeof t === "string" ? t : [t?.name || t?.tag || "", t?.count || 0])),
      items: (res?.items || []).map((it) => [
        it.id,
        it.title || "",
        it.folder || "",
        Boolean(it.liked),
        Boolean(it.favorite),
        Boolean(it.promptInvalid),
        it.publishedId || "",
        it.localImage || it.imageUrl || "",
      ]),
    });
  } catch {
    return "";
  }
}

function loadSavedPageSize() {
  try {
    const raw = Number(localStorage.getItem(PAGE_SIZE_STORAGE_KEY) || 0);
    if (PAGE_SIZE_OPTIONS.includes(raw)) return raw;
  } catch {}
  return 24;
}

function savePageSize(size) {
  try {
    localStorage.setItem(PAGE_SIZE_STORAGE_KEY, String(size));
  } catch {}
}

function scrollInspirationsTop() {
  const main = document.getElementById("main");
  if (!main) return;
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
  try {
    main.scrollTo({ top: 0, behavior: reduced ? "auto" : "smooth" });
  } catch {
    main.scrollTop = 0;
  }
}

function computePageNumbers(current, totalPages) {
  if (totalPages <= 7) {
    return Array.from({ length: totalPages }, (_, i) => i + 1);
  }
  const pages = [1];
  const left = Math.max(2, current - 1);
  const right = Math.min(totalPages - 1, current + 1);
  if (left > 2) pages.push("…");
  for (let p = left; p <= right; p++) pages.push(p);
  if (right < totalPages - 1) pages.push("…");
  pages.push(totalPages);
  return pages;
}

function buildPaginationBar({ page, pageSize, total, onPageChange, onPageSizeChange }) {
  const totalCount = Math.max(0, Number(total || 0));
  if (totalCount === 0) return null;
  const size = PAGE_SIZE_OPTIONS.includes(Number(pageSize)) ? Number(pageSize) : 24;
  const totalPages = Math.max(1, Math.ceil(totalCount / size));
  const cur = Math.min(Math.max(1, Number(page || 1)), totalPages);

  const goPage = (next) => {
    const target = Math.min(Math.max(1, Number(next || 1)), totalPages);
    if (target === cur) return;
    onPageChange(target);
    scrollInspirationsTop();
  };

  const navBtns = [];
  navBtns.push(el("button", {
    type: "button",
    class: "insp-pager-btn insp-pager-nav-btn",
    dataset: { role: "pager-prev" },
    disabled: cur <= 1,
    onClick: () => goPage(cur - 1),
  }, "‹ 上一页"));

  computePageNumbers(cur, totalPages).forEach((p) => {
    if (p === "…") {
      navBtns.push(el("span", { class: "insp-pager-ellipsis", "aria-hidden": "true" }, "…"));
      return;
    }
    const isCur = p === cur;
    navBtns.push(el("button", {
      type: "button",
      class: "insp-pager-btn" + (isCur ? " is-active" : ""),
      dataset: { page: String(p) },
      "aria-current": isCur ? "page" : undefined,
      onClick: () => goPage(p),
    }, String(p)));
  });

  navBtns.push(el("button", {
    type: "button",
    class: "insp-pager-btn insp-pager-nav-btn",
    dataset: { role: "pager-next" },
    disabled: cur >= totalPages,
    onClick: () => goPage(cur + 1),
  }, "下一页 ›"));

  const sizeSel = el("select", {
    class: "select insp-pager-size",
    "aria-label": "每页显示条数",
    dataset: { role: "pager-size" },
    onChange: () => {
      const nextSize = Number(sizeSel.value);
      if (PAGE_SIZE_OPTIONS.includes(nextSize) && nextSize !== size) {
        savePageSize(nextSize);
        onPageSizeChange(nextSize);
        scrollInspirationsTop();
      }
    },
  }, ...PAGE_SIZE_OPTIONS.map((n) => el("option", { value: String(n), selected: n === size }, `${n} 条/页`)));

  let jumpForm = null;
  if (totalPages > 5) {
    const jumpIn = el("input", {
      type: "number",
      class: "input insp-pager-jump-input",
      min: "1",
      max: String(totalPages),
      placeholder: String(cur),
      "aria-label": "跳转到指定页码",
      dataset: { role: "pager-jump-input" },
    });
    jumpForm = el("form", {
      class: "insp-pager-jump",
      onSubmit: (ev) => {
        ev.preventDefault();
        const val = parseInt(jumpIn.value, 10);
        if (!Number.isNaN(val)) {
          goPage(val);
        }
      },
    },
      el("span", { class: "muted" }, "跳至"),
      jumpIn,
      el("span", { class: "muted" }, "页"),
      el("button", { type: "submit", class: "btn btn-sm" }, "跳转")
    );
  }

  return el("nav", {
    class: "card insp-pager",
    "aria-label": "灵感库分页",
    dataset: { role: "insp-pager", page: String(cur), totalPages: String(totalPages) },
  },
    el("div", { class: "insp-pager-summary", dataset: { role: "pager-summary" } },
      `共 ${totalCount} 条 · 第 ${cur} / ${totalPages} 页`
    ),
    totalPages > 1 ? el("div", { class: "insp-pager-pages" }, ...navBtns) : null,
    el("div", { class: "insp-pager-controls" },
      sizeSel,
      jumpForm
    )
  );
}

const viewState = {
  tab: "vault", // vault | packs | plaza | earnings
  userPickedTab: false,
  packsCount: 0,
  q: "",
  folder: "", // "" = all | "__ungrouped__" | custom folder name
  tags: [], // multi-select tag intersection filter
  onlyFavorited: false,
  vaultWindowStart: 0,
  plazaFilter: "all:latest", // all:latest | all:popular | unlocked:latest | favorited:latest | mine:latest
  plazaQ: "",
  plazaWindowStart: 0,
  pageSize: loadSavedPageSize(),
  batchMode: false,
  selectedIds: new Set(),
  batchPublishing: false,
  pendingRefresh: false,
};

function getShareEligibility(item) {
  if (item?.runPublishedWorkId) return { ok: false, reason: "已在社区作品上架" };
  if (item?.runIsSkill) return { ok: false, reason: "手绘配方作品请去画廊发布" };
  const hasImg = Boolean(item?.imagePath || item?.imageUrl);
  const hasPrompt = Boolean(String(item?.prompt || item?.promptZh || "").trim());
  if (!hasImg) return { ok: false, reason: "缺少图片" };
  if (!hasPrompt) return { ok: false, reason: "缺少提示词" };
  return { ok: true, published: Boolean(item?.publishedId) };
}

function readFileAsDataURL(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () => reject(new Error("读取图片失败"));
    reader.readAsDataURL(file);
  });
}

function applySlotValues(basePrompt, slots, values) {
  let out = String(basePrompt || "");
  if (!Array.isArray(slots) || !slots.length) return out;
  const extras = [];
  for (const s of slots) {
    const key = s?.key || "";
    const defVal = String(s?.defaultValue || "").trim();
    const curVal = String(values[key] ?? defVal).trim();
    if (key && out.includes(`{{${key}}}`)) {
      out = out.split(`{{${key}}}`).join(curVal || defVal);
      continue;
    }
    if (!curVal || curVal === defVal) continue;
    if (defVal && out.includes(defVal)) {
      out = out.split(defVal).join(curVal);
    } else {
      extras.push(`${s.label || key}：${curVal}`);
    }
  }
  if (extras.length) {
    out = `${out}\n\n【本次同款替换要求】${extras.join("；")}`;
  }
  return out;
}

export function openClipperSetupModal(meta = {}) {
  let curToken = meta.clipToken || "";
  let curExtDir = meta.clipExtensionDir || "";
  let curExtExists = meta.clipExtensionExists !== false;
  const ep = String(meta.clipEndpoint || location.origin)
    .replace(/\/api\/inspirations\/clip\/?$/i, "")
    .replace(/\/+$/, "");
  const portMatch = ep.match(/:(\d+)$/);
  const port = portMatch ? portMatch[1] : (location.port || "18520");
  const isDefaultPort = port === "18520";

  const tokenCode = el("code", { class: "mono insp-token-code" }, curToken || "加载中…");
  const extDirCode = el("code", {
    class: "mono",
    dataset: { role: "clip-ext-dir" },
    style: { wordBreak: "break-all" },
  }, curExtDir || "正在获取扩展目录…");

  const copyExtDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    dataset: { role: "clip-ext-copy" },
    disabled: !curExtDir,
    onClick: async () => {
      if (!curExtDir) return;
      toast((await copyText(curExtDir)) ? "已复制扩展文件夹路径" : "复制失败");
    },
  }, "📋 复制路径");

  const openExtDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    dataset: { role: "clip-ext-open" },
    onClick: async () => {
      try {
        const r = await api("POST", "/api/settings/clipper/prepare", { openFolder: true });
        if (r?.clipExtensionDir) {
          curExtDir = r.clipExtensionDir;
          curExtExists = r.clipExtensionExists !== false;
          if (r.clipToken) {
            curToken = r.clipToken;
            tokenCode.textContent = curToken;
          }
          syncExtDirUI();
          await copyText(curExtDir);
        }
        toast(r?.opened
          ? "已打开扩展目录并复制路径：直接把文件夹拖进浏览器扩展页即可（已免填 Token）"
          : "扩展已释放并自动配对，已复制目录路径");
      } catch (e) {
        toast(e?.message || "无法准备或打开扩展目录");
      }
    },
  }, "📂 一键准备并打开扩展目录");

  const syncExtDirUI = () => {
    extDirCode.textContent = curExtDir || "extensions/handraw-clipper";
    copyExtDirBtn.disabled = !curExtDir;
    openExtDirBtn.classList.remove("hidden");
  };

  if (!curExtDir || !curToken) {
    api("GET", "/api/settings").then((r) => {
      if (!curToken && r?.clipToken) {
        curToken = r.clipToken;
        tokenCode.textContent = curToken;
      }
      if (!curExtDir && r?.clipExtensionDir) {
        curExtDir = r.clipExtensionDir;
        curExtExists = r.clipExtensionExists !== false;
        syncExtDirUI();
      }
    }).catch(() => {});
  }

  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("p", { class: "muted", style: { margin: 0 } },
      "内置的「手绘风灵感捕手」扩展已自动释放到本机并预填好配对 Token，装进 Chrome / Edge 后开箱即用，无需手动复制粘贴 Token。"
    ),
    el("div", { class: "card col", style: { gap: "8px", padding: "12px", background: "var(--paper)" } },
      el("strong", null, "2 步完成加载（已自动预配对，免填 Token）"),
      el("ol", { style: { margin: "4px 0 0", paddingLeft: "20px", fontSize: "12.5px", lineHeight: "1.75" } },
        el("li", null,
          "打开 Chrome（", el("code", { class: "mono" }, "chrome://extensions"), "）或 Edge（", el("code", { class: "mono" }, "edge://extensions"), "），打开右上角「开发者模式」。"
        ),
        el("li", null,
          "点击下方按钮打开扩展文件夹，把该文件夹直接拖进扩展页（或点「加载已解压的扩展程序」粘贴路径）即可立刻使用：",
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", marginTop: "6px" } },
            openExtDirBtn,
            copyExtDirBtn
          ),
          el("div", { style: { marginTop: "6px" } }, extDirCode)
        )
      ),
      el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.55" } },
        "更新后无需重装，在 Chrome 扩展页点 ↻ 刷新即可。微信内置浏览器不支持扩展，请使用 Chrome 或 Edge。"
      )
    ),
    el("details", { class: "card col", style: { gap: "8px", padding: "10px 12px" } },
      el("summary", { style: { cursor: "pointer", fontWeight: 600, fontSize: "12.5px" } }, "高级：手动查看或重置配对 Token"),
      el("div", { class: "col", style: { gap: "8px", marginTop: "8px" } },
        el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, isDefaultPort ? "本地桥接地址（已预填）" : "本地桥接地址（默认端口被占用，已自动切换并预填）"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast((await copyText(ep)) ? "已复制本地桥接地址" : "复制失败"),
          }, "复制地址")
        ),
        el("code", { class: "mono muted", style: { wordBreak: "break-all" } }, ep),
        el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", marginTop: "4px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "本机配对 Token（已预填，重置后在浏览器扩展页点刷新即自动同步）"),
          el("div", { class: "row", style: { gap: "6px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => toast((await copyText(curToken)) ? "已复制配对 Token" : "复制失败"),
            }, "📋 复制 Token"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  const r = await api("POST", "/api/settings/clip-token/rotate", {});
                  if (r.clipToken) {
                    curToken = r.clipToken;
                    tokenCode.textContent = curToken;
                    toast("已重置配对 Token 并自动写入扩展配置，在浏览器扩展页点一下刷新即可生效");
                  }
                } catch (e) { toast(e.message); }
              },
            }, "重置 Token")
          )
        ),
        tokenCode
      )
    )
  );

  showModal("配置 Chrome 灵感捕手扩展", body, [
    el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "知道了"),
  ]);
}

export async function renderInspirations(root, ctx, params = {}) {
  let latestVaultMeta = { clipToken: "", clipEndpoint: "", clipExtensionDir: "", clipExtensionExists: false, siteBase: "", folders: [] };
  let prefetchedVaultRes = null;
  let awaitingDefaultTabProbe = false;
  let cachedDefaultVault = null;

  const mergeVaultMeta = (src) => {
    if (!src) return;
    latestVaultMeta = {
      clipToken: src.clipToken || latestVaultMeta.clipToken || "",
      clipEndpoint: src.clipEndpoint || latestVaultMeta.clipEndpoint || "",
      clipExtensionDir: src.clipExtensionDir || latestVaultMeta.clipExtensionDir || "",
      clipExtensionExists: src.clipExtensionExists !== undefined ? src.clipExtensionExists : latestVaultMeta.clipExtensionExists,
      siteBase: src.siteBase || latestVaultMeta.siteBase || "",
      folders: Array.isArray(src.folders) ? src.folders : latestVaultMeta.folders,
    };
  };

  if (params.tab && ["vault", "packs", "plaza", "earnings"].includes(params.tab)) {
    viewState.tab = params.tab;
    viewState.userPickedTab = true;
  } else if (!viewState.userPickedTab) {
    cachedDefaultVault = getCachedApi("/api/inspirations") || readVaultCacheEntry("__all__");
    if (cachedDefaultVault) {
      mergeVaultMeta(cachedDefaultVault);
      const totalLocal = Number(cachedDefaultVault.totalCount ?? (cachedDefaultVault.items || []).length);
      viewState.tab = totalLocal === 0 ? "plaza" : "vault";
    } else {
      awaitingDefaultTabProbe = true;
    }
  }
  clear(root);

  const tabBar = el("div", { class: "tabs" });
  const tabsDef = [
    ["vault", "我的灵感库"],
    ["plaza", "社区灵感广场"],
    ["earnings", "收益"],
    ["packs", "提示词扩展库"],
  ];

  // Fetch installed prompt packs count lightly so the tab badge stays accurate.
  api("GET", "/api/prompt-packs")
    .then((r) => {
      if (!root.isConnected) return;
      const cnt = Array.isArray(r?.packs) ? r.packs.length : 0;
      if (cnt !== viewState.packsCount) {
        viewState.packsCount = cnt;
        drawTabs();
      }
    })
    .catch(() => {});

  const drawTabs = () => {
    clear(tabBar);
    tabsDef.forEach(([id, label]) => {
      const btn = el("button", {
        type: "button",
        class: "tab" + (viewState.tab === id ? " active" : ""),
        dataset: { tab: id },
        onClick: () => {
          if (id !== "vault" && viewState.batchMode) {
            viewState.batchMode = false;
            viewState.selectedIds.clear();
          }
          viewState.userPickedTab = true;
          viewState.tab = id;
          drawTabs();
          syncHeaderActions();
          drawBody();
        },
      },
        label,
        id === "packs" && viewState.packsCount > 0
          ? el("span", { class: "pp-tab-cnt" }, String(viewState.packsCount))
          : null
      );
      bindIntentPrefetch(btn, () => {
        if (id === "vault") {
          void prefetchApi("/api/inspirations");
        } else if (id === "packs") {
          void prefetchApi("/api/prompt-packs");
        } else if (id === "plaza") {
          void prefetchApi(`/api/site/inspirations?limit=${INSP_BATCH_SIZE}&offset=0&sort=latest`);
        } else if (id === "earnings" && isLoggedIn()) {
          void prefetchApi("/api/site/creator-earnings");
        }
      });
      tabBar.appendChild(btn);
    });
  };
  drawTabs();

  const sizeSwitcher = createCardSizeSwitcher({
    storageKey: "handraw_inspirations_size",
    host: root,
  });

  const inspAutoToggle = createSectionAutoShareToggle({
    kind: "inspiration",
    label: "自动发布",
  });

  const syncPublishedBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "将本地所有已发布灵感的最新提示词、标题与标签批量同步更新到官网",
    onClick: async () => {
      if (syncPublishedBtn.disabled) return;
      syncPublishedBtn.disabled = true;
      const orig = syncPublishedBtn.textContent;
      syncPublishedBtn.textContent = "☁ 同步线上中…";
      try {
        const res = await api("POST", "/api/inspirations/sync-published", {});
        const total = Number(res?.total || 0);
        const synced = Number(res?.synced || 0);
        const failed = Number(res?.failed || 0);
        if (total === 0) {
          toast("本地暂无已发布的灵感需要同步");
        } else if (failed === 0) {
          toast(`✓ 已将 ${synced} 条已发布灵感的最新提示词同步到线上！`);
        } else {
          toast(`已同步 ${synced}/${total} 条，${failed} 条失败（请确认官网已更新到最新版接口）`);
        }
      } catch (err) {
        toast(err?.message || "同步失败，请先登录手绘风账号");
      } finally {
        syncPublishedBtn.disabled = false;
        syncPublishedBtn.textContent = orig;
      }
    },
  }, "☁ 同步已发布");

  const clipperBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => openClipperSetupModal(latestVaultMeta),
  }, "🧩 Chrome 灵感捕手");

  const openCollectModal = (extraMeta = {}) => {
    openCreateInspirationModal(ctx, () => {
      viewState.userPickedTab = true;
      if (viewState.tab !== "vault") {
        viewState.tab = "vault";
        drawTabs();
        syncHeaderActions();
      }
      drawBody();
    }, {
      ...latestVaultMeta,
      defaultFolder: (viewState.folder && viewState.folder !== UNGROUPED_FOLDER) ? viewState.folder : "",
      ...extraMeta,
    });
  };

  const collectNewBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    title: "点击收集，或直接拖拽图片 / 按 Ctrl+V 粘贴截图快速入库",
    onClick: () => openCollectModal(),
  }, "＋ 收集新灵感");

  const promptPackMarketHeadBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "浏览、安装或管理开源与社区扩展提示词库",
    onClick: () => {
      if (packsHandle?.openMarket) {
        packsHandle.openMarket();
      } else {
        openPromptPackMarketModal(ctx, {
          onChanged: () => {
            viewState.userPickedTab = true;
            viewState.tab = "packs";
            drawTabs();
            syncHeaderActions();
            drawBody();
          },
          onSelectPack: (pid) => ctx.go("inspirations", { tab: "packs", pack: pid }),
        });
      }
    },
  }, "🧩 扩展提示词库");

  const headerActions = el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } });
  const syncHeaderActions = () => {
    clear(headerActions);
    if (viewState.tab === "packs") {
      headerActions.append(sizeSwitcher.el);
      return;
    }
    headerActions.append(
      inspAutoToggle.el,
      syncPublishedBtn,
      clipperBtn,
      collectNewBtn,
      sizeSwitcher.el
    );
  };
  syncHeaderActions();

  root.appendChild(el("div", { class: "page-head" },
    el("div", { class: "row", style: { gap: "12px", flexWrap: "wrap" } },
      el("h1", { class: "page-title" }, "灵感库"),
      tabBar
    ),
    headerActions
  ));
  root.appendChild(el("div", { class: "asset-role-hint" },
    el("span", null, "💡 支持直接拖拽本地图片或按 Ctrl+V 粘贴截图快速收录 · 查找本机每次生图原片历史或网站收藏？"),
    el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexShrink: "0" } },
      el("button", {
        type: "button",
        class: "btn-link asset-role-jump",
        onClick: () => ctx.go("works", { tab: "collections", bucket: "inspirations" }),
      }, "⭐ 网站收藏"),
      el("button", {
        type: "button",
        class: "btn-link asset-role-jump",
        onClick: () => ctx.go("works"),
      }, "前往作品中心 →")
    )
  ));

  const pageDropTitleEl = el("strong", { class: "insp-page-drop-title" }, "松开即可收进「我的灵感库」");
  const pageDropSubEl = el("span", { class: "insp-page-drop-sub" }, "支持一次拖入多张图片，松手后自动开启 AI 整理与分组");
  const pageDropOverlay = el("div", { class: "insp-page-drop-overlay hidden", "aria-hidden": "true" },
    el("div", { class: "insp-page-drop-card" },
      el("div", { class: "insp-page-drop-ico" }, "🖼"),
      pageDropTitleEl,
      pageDropSubEl
    )
  );
  root.appendChild(pageDropOverlay);

  const stage = el("div", { class: "col", style: { gap: "14px" } });
  root.appendChild(stage);

  // Page-level Drag & Drop + Ctrl/Cmd+V Paste image collection (#853)
  let internalDragActive = false;
  let pageDragDepth = 0;
  const isAnyModalOpen = () => Boolean(document.querySelector("dialog[open], .modal-backdrop"));
  const hasExternalDropPayload = (ev) => {
    if (internalDragActive || isAnyModalOpen()) return false;
    const types = Array.from(ev.dataTransfer?.types || []);
    return types.includes("Files") || types.includes("text/uri-list");
  };
  const showPageDropOverlay = () => {
    const curFolder = (viewState.folder && viewState.folder !== UNGROUPED_FOLDER) ? viewState.folder : "";
    pageDropTitleEl.textContent = curFolder
      ? `松开即可收进「${curFolder}」分组`
      : "松开即可收进「我的灵感库」";
    pageDropOverlay.classList.remove("hidden");
  };
  const hidePageDropOverlay = () => {
    pageDragDepth = 0;
    pageDropOverlay.classList.add("hidden");
  };

  root.addEventListener("dragstart", () => { internalDragActive = true; });
  root.addEventListener("dragend", () => { internalDragActive = false; hidePageDropOverlay(); });
  root.addEventListener("dragenter", (ev) => {
    if (!hasExternalDropPayload(ev)) return;
    ev.preventDefault();
    pageDragDepth++;
    showPageDropOverlay();
  });
  root.addEventListener("dragover", (ev) => {
    if (!hasExternalDropPayload(ev)) return;
    ev.preventDefault();
    if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
    if (pageDropOverlay.classList.contains("hidden")) showPageDropOverlay();
  });
  root.addEventListener("dragleave", (ev) => {
    if (pageDropOverlay.classList.contains("hidden")) return;
    pageDragDepth = Math.max(0, pageDragDepth - 1);
    if (pageDragDepth === 0 || ev.relatedTarget === null) {
      hidePageDropOverlay();
    }
  });
  root.addEventListener("drop", (ev) => {
    if (internalDragActive || isAnyModalOpen()) {
      hidePageDropOverlay();
      return;
    }
    const hadOverlay = !pageDropOverlay.classList.contains("hidden");
    const files = Array.from(ev.dataTransfer?.files || []).filter(isInspirationImageFile);
    const imgUrl = files.length ? "" : extractDraggedImageUrl(ev.dataTransfer);
    hidePageDropOverlay();
    if (!files.length && !imgUrl) {
      if (hadOverlay && (ev.dataTransfer?.files?.length || 0) > 0) {
        ev.preventDefault();
        toast("请拖入图片文件（支持 PNG / JPG / WebP / GIF）");
      }
      return;
    }
    ev.preventDefault();
    openCollectModal({ initialFiles: files, initialImageUrl: imgUrl });
  });

  const onPagePaste = (ev) => {
    if (!root.isConnected) {
      document.removeEventListener("paste", onPagePaste);
      return;
    }
    if (isAnyModalOpen()) return;
    const imgFiles = extractClipboardImageFiles(ev.clipboardData);
    if (!imgFiles.length) return;
    ev.preventDefault();
    openCollectModal({ initialFiles: imgFiles });
  };
  document.addEventListener("paste", onPagePaste);

  let vaultHandle = null;
  let packsHandle = null;

  async function drawBody() {
    clear(stage);
    vaultHandle = null;
    packsHandle = null;
    if (awaitingDefaultTabProbe) {
      stage.appendChild(el("div", { class: "card muted", style: { padding: "24px", textAlign: "center" } }, "正在加载灵感库…"));
      return;
    }
    if (viewState.tab === "vault") {
      const initialRes = prefetchedVaultRes;
      prefetchedVaultRes = null;
      vaultHandle = await renderVaultTab(stage, ctx, (meta) => { mergeVaultMeta(meta); }, initialRes);
    } else if (viewState.tab === "packs") {
      packsHandle = await renderPromptPacksTab(stage, ctx, {
        initialPack: params.pack || "",
        onPacksMeta: ({ count }) => {
          if (count !== viewState.packsCount) {
            viewState.packsCount = count;
            drawTabs();
          }
        },
      });
    } else if (viewState.tab === "plaza") {
      await renderPlazaTab(stage, ctx);
    } else {
      await renderEarningsTab(stage, ctx, () => {
        viewState.userPickedTab = true;
        viewState.tab = "vault";
        drawTabs();
        syncHeaderActions();
        drawBody();
      });
    }
  }

  const unsub = onEvent((msg) => {
    if (!root.isConnected) {
      unsub();
      return;
    }
    if (msg.type === "inspirations" && viewState.tab === "vault") {
      if (msg.data?.socialOnly && !viewState.onlyFavorited) {
        return;
      }
      if (msg.data?.clipped && msg.data?.title) {
        toast(`📌 收到来自浏览器捕手的新灵感：${msg.data.title}`);
      }
      if (viewState.batchPublishing) {
        viewState.pendingRefresh = true;
        return;
      }
      if (vaultHandle) {
        vaultHandle.reload();
      } else {
        drawBody();
      }
    }
  });

  if (!params.tab && !viewState.userPickedTab && (awaitingDefaultTabProbe || !cachedDefaultVault?.clipToken)) {
    const wasProbing = awaitingDefaultTabProbe;
    api("GET", "/api/inspirations")
      .then((probe) => {
        if (!root.isConnected) return;
        if (!probe) {
          if (awaitingDefaultTabProbe) {
            awaitingDefaultTabProbe = false;
            drawTabs();
            syncHeaderActions();
            void drawBody();
          }
          return;
        }
        writeVaultCacheEntry("__all__", probe);
        mergeVaultMeta(probe);
        if (viewState.userPickedTab) {
          if (awaitingDefaultTabProbe) {
            awaitingDefaultTabProbe = false;
            void drawBody();
          }
          return;
        }
        const totalLocal = Number(probe.totalCount ?? (probe.items || []).length);
        const targetTab = totalLocal === 0 ? "plaza" : "vault";
        if (wasProbing || targetTab !== viewState.tab) {
          awaitingDefaultTabProbe = false;
          viewState.tab = targetTab;
          if (targetTab === "vault" && !viewState.q && !viewState.folder && viewState.tags.length === 0 && !viewState.onlyFavorited) {
            prefetchedVaultRes = probe;
          }
          drawTabs();
          syncHeaderActions();
          void drawBody();
        }
      })
      .catch(() => {
        if (!root.isConnected || !awaitingDefaultTabProbe) return;
        awaitingDefaultTabProbe = false;
        drawTabs();
        syncHeaderActions();
        void drawBody();
      });
  }

  await drawBody();
}

function openCreateInspirationModal(ctx, onCreated, clipMeta = {}) {
  const isBareHttpUrl = (s) => /^https?:\/\/\S+$/i.test(String(s || "").trim());
  const isDirectImageUrl = (s) => /^https?:\/\/\S+\.(?:png|jpe?g|webp|gif)(?:[?#]\S*)?$/i.test(String(s || "").trim());
  const extractFirstUrl = (s) => {
    const m = String(s || "").match(/https?:\/\/[^\s<>"{}|\\^`[\]]+/i);
    return m ? m[0] : "";
  };
  const extractFirstHttpUrl = (txt) => {
    const m = String(txt || "").match(/https?:\/\/[A-Za-z0-9\-._~:/?#[\]@!$&'()*+,;=%]+/gi) || [];
    for (const raw of m) {
      const cleaned = raw.replace(/[.,;:!?)\]}'"]+$/g, "");
      if (!isDirectImageUrl(cleaned)) return cleaned;
    }
    return "";
  };

  const isValidFolderName = (v) => {
    const clean = String(v || "").trim();
    return Boolean(clean) && !["全部", "未分组", UNGROUPED_FOLDER, "__new__"].includes(clean);
  };
  const availFolders = (Array.isArray(clipMeta.folders) ? clipMeta.folders : []).filter(isValidFolderName);
  const initFolder = isValidFolderName(clipMeta.defaultFolder) ? String(clipMeta.defaultFolder).trim() : "";
  const folderOpts = Array.from(new Set(initFolder ? [initFolder, ...availFolders] : availFolders));
  const autoFolderOpt = el("option", { value: "" }, "✨ AI 自动分类（默认）");
  const folderSel = el("select", { class: "input insp-create-folder-sel", "aria-label": "所属分组" },
    autoFolderOpt,
    ...folderOpts.map((f) => el("option", { value: f, selected: f === initFolder }, f)),
    el("option", { value: "__new__" }, "＋ 新建分组…")
  );
  const newFolderIn = el("input", {
    type: "text",
    class: "input hidden",
    placeholder: "输入新分组名称",
    "aria-label": "新分组名称",
    style: { width: "140px" },
  });
  const syncNewFolderVis = () => {
    const isNew = folderSel.value === "__new__";
    newFolderIn.classList.toggle("hidden", !isNew);
    if (isNew) requestAnimationFrame(() => newFolderIn.focus());
  };
  folderSel.addEventListener("change", syncNewFolderVis);
  if (initFolder) {
    folderSel.value = initFolder;
  }

  const autoOrgChk = el("input", { type: "checkbox", checked: true });
  autoOrgChk.addEventListener("change", () => {
    autoFolderOpt.textContent = autoOrgChk.checked ? "✨ AI 自动分类（默认）" : "未分组（兜底）";
  });

  let nextEntrySeq = 1;
  let activeEntryId = "";
  let isSubmitting = false;
  let entries = [];

  const listEl = el("div", { class: "insp-q-list", role: "list", "aria-label": "待收录灵感列表" });
  const batchFileIn = el("input", { type: "file", accept: "image/*", multiple: true, class: "hidden" });

  const hasEntryContent = (entry) => Boolean(
    entry.imageDataUrl
    || entry.remoteImageUrl
    || String(entry.rawText || "").trim()
    || String(entry.sourceUrl || "").trim()
  );

  const countFilled = () => entries.filter(hasEntryContent).length;

  let saveBtn = null;
  let cancelBtn = null;
  let addRowBtn = null;
  let batchPickBtn = null;

  const syncSubmitState = () => {
    if (!saveBtn) return;
    const filled = countFilled();
    if (!isSubmitting) {
      saveBtn.disabled = false;
      if (filled > 1) {
        saveBtn.textContent = `批量收进灵感库 (${filled} 条)`;
      } else {
        saveBtn.textContent = "收进灵感库";
      }
    }
    // Update #1/#2 badges & remove buttons cleanly
    entries.forEach((entry, idx) => {
      if (entry.els?.idxBadge) entry.els.idxBadge.textContent = `#${idx + 1}`;
      if (entry.els?.removeCardBtn) {
        entry.els.removeCardBtn.hidden = entries.length <= 1 && !hasEntryContent(entry);
        entry.els.removeCardBtn.title = entries.length > 1 ? "移除此条" : "清空此条内容";
      }
    });
  };

  const setActiveEntry = (id) => {
    activeEntryId = id;
    entries.forEach((entry) => {
      entry.els?.card?.classList.toggle("is-active", entry.id === activeEntryId);
    });
  };

  const scrollCardIntoView = (entry) => {
    if (!entry?.els?.card) return;
    const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
    entry.els.card.scrollIntoView({ block: "nearest", behavior: reduce ? "auto" : "smooth" });
  };

  const createEntry = () => {
    const entry = {
      id: `insp-q-${nextEntrySeq++}`,
      imageDataUrl: "",
      remoteImageUrl: "",
      imageCaption: "",
      sourceUrl: "",
      extractedAuthor: "",
      extractedPlatform: "",
      extractedTitle: "",
      fetchedImages: [],
      selectedFetchedIdx: -1,
      isFetching: false,
      rawText: "",
      status: "idle", // idle | saving | done | error
      statusMsg: "",
      savedItem: null,
      els: {},
    };

    const fileIn = el("input", { type: "file", accept: "image/*", multiple: true, class: "hidden" });
    const previewImg = el("img", { class: "insp-q-thumb", alt: "预览图", referrerpolicy: "no-referrer" });
    const dropEmptyEl = el("div", { class: "insp-q-drop-empty" },
      el("span", { class: "insp-q-drop-ico", "aria-hidden": "true" }, "🖼"),
      el("span", { class: "insp-q-drop-txt" }, "选图 / 拖拽"),
      el("span", { class: "insp-q-drop-sub" }, "或 Ctrl+V")
    );

    const statusBadge = el("span", { class: "insp-q-status hidden" });
    const idxBadge = el("span", { class: "insp-q-idx" }, "#1");
    const parseInlineBtn = el("button", {
      type: "button",
      class: "btn btn-sm hidden",
      dataset: { role: "insp-parse-inline" },
    }, "⚡ 解析链接");
    const removeCardBtn = el("button", {
      type: "button",
      class: "insp-q-remove",
      title: "移除此条",
      "aria-label": "移除此条",
    }, "✕");

    const rawTextIn = el("textarea", {
      class: "input insp-q-textarea",
      rows: 4,
      placeholder: "粘贴提示词、推文原文或链接…（无需填标题，由 AI 自动起名）",
    });

    const sourceChipEl = el("div", { class: "insp-source-chip hidden" });
    const fetchStatusEl = el("div", { class: "insp-fetch-status hidden" });
    const fetchedThumbsEl = el("div", { class: "insp-fetch-thumbs hidden" });

    const renderStatus = () => {
      statusBadge.className = "insp-q-status";
      if (entry.status === "idle") {
        statusBadge.classList.add("hidden");
        statusBadge.textContent = "";
      } else if (entry.status === "saving") {
        statusBadge.classList.add("is-saving");
        statusBadge.textContent = entry.statusMsg || "保存与 AI 整理中…";
      } else if (entry.status === "done") {
        statusBadge.classList.add("is-done");
        statusBadge.textContent = entry.statusMsg || "✓ 已收录";
      } else if (entry.status === "error") {
        statusBadge.classList.add("is-error");
        statusBadge.textContent = entry.statusMsg || "保存失败";
      }
      card.classList.toggle("is-saving", entry.status === "saving");
      card.classList.toggle("is-done", entry.status === "done");
      card.classList.toggle("is-error", entry.status === "error");
    };

    const syncThumbActive = () => {
      fetchedThumbsEl.querySelectorAll(".insp-fetch-thumb").forEach((btn, bi) => {
        btn.classList.toggle("is-active", bi === entry.selectedFetchedIdx);
      });
    };

    const renderImageState = () => {
      const src = entry.imageDataUrl || entry.remoteImageUrl;
      const hasImg = Boolean(src);
      mediaBox.classList.toggle("has-image", hasImg);
      dropEmptyEl.classList.toggle("hidden", hasImg);
      previewWrap.classList.toggle("hidden", !hasImg);
      if (hasImg) {
        previewImg.src = src;
        previewImg.title = entry.imageCaption || (entry.imageDataUrl ? "本地图片" : "远程图片");
      } else {
        previewImg.removeAttribute("src");
        previewImg.removeAttribute("title");
      }
      syncThumbActive();
      syncSubmitState();
    };

    const clearDirectImgStatus = () => {
      if (fetchStatusEl.dataset.kind === "direct-image") {
        delete fetchStatusEl.dataset.kind;
        clear(fetchStatusEl);
        fetchStatusEl.className = "insp-fetch-status hidden";
      }
    };

    const clearPickedImage = (e) => {
      e?.stopPropagation?.();
      if (isSubmitting) return;
      entry.imageDataUrl = "";
      entry.remoteImageUrl = "";
      entry.imageCaption = "";
      entry.selectedFetchedIdx = -1;
      fileIn.value = "";
      clearDirectImgStatus();
      renderImageState();
    };

    const setPickedImage = async (file) => {
      if (!isInspirationImageFile(file)) return;
      try {
        entry.imageDataUrl = await readFileAsDataURL(file);
        entry.remoteImageUrl = "";
        entry.selectedFetchedIdx = -1;
        entry.imageCaption = file.name ? `本地图：${file.name}` : "剪贴板图片";
        clearDirectImgStatus();
        renderImageState();
      } catch (e) { toast(e.message); }
    };

    const setRemoteImage = (url, caption = "远程图片", fetchedIdx = -1) => {
      const clean = String(url || "").trim();
      entry.imageDataUrl = "";
      fileIn.value = "";
      entry.remoteImageUrl = clean;
      entry.selectedFetchedIdx = fetchedIdx;
      entry.imageCaption = clean ? caption : "";
      renderImageState();
    };

    const renderSourceChip = () => {
      clear(sourceChipEl);
      if (!entry.sourceUrl) {
        sourceChipEl.classList.add("hidden");
        return;
      }
      sourceChipEl.classList.remove("hidden");
      const shortUrl = entry.sourceUrl.replace(/^https?:\/\//i, "").slice(0, 44);
      sourceChipEl.append(
        el("span", { class: "muted", style: { fontSize: "11.5px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
          `🔗 来源：${shortUrl}${entry.sourceUrl.length > 52 ? "…" : ""}`
        ),
        el("button", {
          type: "button",
          class: "insp-source-clear",
          title: "清除来源链接",
          onClick: () => {
            if (isSubmitting) return;
            entry.sourceUrl = "";
            entry.extractedPlatform = "";
            entry.extractedAuthor = "";
            renderSourceChip();
            syncSubmitState();
          },
        }, "✕")
      );
    };

    const syncInlineParseBtn = () => {
      const found = extractFirstUrl(rawTextIn.value);
      if (found && !entry.isFetching) {
        parseInlineBtn.classList.remove("hidden");
        parseInlineBtn.textContent = isDirectImageUrl(found) ? "🖼 载入图片" : "⚡ 解析链接";
      } else if (!entry.isFetching) {
        parseInlineBtn.classList.add("hidden");
      }
    };

    const renderFetchedThumbs = () => {
      clear(fetchedThumbsEl);
      if (!entry.fetchedImages.length) {
        fetchedThumbsEl.classList.add("hidden");
        return;
      }
      const applySelectedImage = (idx) => {
        const u = entry.fetchedImages[idx] || "";
        if (!u) return;
        const caption = entry.fetchedImages.length > 1
          ? `已选第 ${idx + 1}/${entry.fetchedImages.length} 张原图`
          : "已自动获取原图封面";
        setRemoteImage(u, caption, idx);
      };
      if (entry.fetchedImages.length > 1) {
        fetchedThumbsEl.classList.remove("hidden");
        fetchedThumbsEl.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px", width: "100%" } }, `抓取到 ${entry.fetchedImages.length} 张原图（点击切换封面）：`));
        entry.fetchedImages.forEach((u, idx) => {
          fetchedThumbsEl.appendChild(el("button", {
            type: "button",
            class: "insp-fetch-thumb" + (idx === entry.selectedFetchedIdx ? " is-active" : ""),
            title: `选用第 ${idx + 1} 张原图`,
            onClick: () => applySelectedImage(idx),
          }, el("img", { src: u, alt: `图 ${idx + 1}`, decoding: "async", referrerpolicy: "no-referrer" })));
        });
      } else {
        fetchedThumbsEl.classList.add("hidden");
      }
      applySelectedImage(0);
    };

    const runFetchUrl = async (explicitUrl, { clearRawIfBare = false } = {}) => {
      const target = String(explicitUrl ?? extractFirstUrl(rawTextIn.value)).trim();
      if (!target || !isBareHttpUrl(target)) {
        toast("未检测到完整的 http:// 或 https:// 链接");
        return;
      }
      if (isDirectImageUrl(target)) {
        entry.fetchedImages = [];
        fetchedThumbsEl.classList.add("hidden");
        clear(fetchStatusEl);
        fetchStatusEl.dataset.kind = "direct-image";
        fetchStatusEl.className = "insp-fetch-status is-ok";
        fetchStatusEl.appendChild(el("span", null, "✓ 已识别图片直链并载入左侧预览"));
        setRemoteImage(target, "远程图片链接", -1);
        if (clearRawIfBare || rawTextIn.value.trim() === target) {
          rawTextIn.value = "";
          entry.rawText = "";
        }
        syncInlineParseBtn();
        syncSubmitState();
        return;
      }
      if (entry.isFetching) return;
      entry.isFetching = true;
      parseInlineBtn.disabled = true;
      parseInlineBtn.classList.remove("hidden");
      parseInlineBtn.textContent = "解析中…";
      clear(fetchStatusEl);
      fetchStatusEl.className = "insp-fetch-status";
      fetchStatusEl.appendChild(el("span", { class: "muted" }, "正在抓取原文与高清原图…"));

      try {
        const res = await api("POST", "/api/inspirations/fetch-url", { url: target });
        const ext = res.extracted || {};
        entry.extractedPlatform = ext.platform || "";
        entry.extractedAuthor = ext.author || "";
        entry.extractedTitle = ext.title || "";
        entry.sourceUrl = ext.sourceUrl || target;
        renderSourceChip();

        if (ext.text) {
          rawTextIn.value = ext.text;
          entry.rawText = ext.text;
        } else if (clearRawIfBare && rawTextIn.value.trim() === target) {
          rawTextIn.value = "";
          entry.rawText = "";
        }

        entry.fetchedImages = Array.isArray(ext.images) ? ext.images.filter(Boolean) : [];
        entry.selectedFetchedIdx = entry.fetchedImages.length ? 0 : -1;
        renderFetchedThumbs();

        clear(fetchStatusEl);
        if (ext.needClipper) {
          fetchStatusEl.className = "insp-fetch-status is-warn";
          fetchStatusEl.append(
            el("span", null, ext.warning || "该平台受登录态或防爬限制，建议用「Chrome 灵感捕手」一键剪藏。"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { alignSelf: "flex-start" },
              onClick: () => {
                closeModal();
                openClipperSetupModal(clipMeta);
              },
            }, "🧩 配置 Chrome 灵感捕手")
          );
        } else {
          fetchStatusEl.className = "insp-fetch-status is-ok";
          const platformName = SOURCE_LABELS[ext.platform] || ext.platform || "网页";
          const parts = [`✓ 已解析（${ext.adapter || platformName}）`];
          if (ext.author) parts.push(`作者 ${ext.author}`);
          if (entry.fetchedImages.length) parts.push(`${entry.fetchedImages.length} 张原图`);
          fetchStatusEl.appendChild(el("span", null, parts.join(" · ")));
          if (ext.warning) {
            fetchStatusEl.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, ext.warning));
          }
        }
      } catch (e) {
        entry.sourceUrl = target;
        renderSourceChip();
        clear(fetchStatusEl);
        fetchStatusEl.className = "insp-fetch-status is-warn";
        fetchStatusEl.appendChild(el("span", null, e?.message || "解析失败，可改用「Chrome 灵感捕手」或直接手动粘贴内容"));
      } finally {
        entry.isFetching = false;
        parseInlineBtn.disabled = false;
        syncInlineParseBtn();
        syncSubmitState();
      }
    };

    const replaceImgBtn = el("button", {
      type: "button",
      class: "insp-q-img-act",
      dataset: { role: "insp-img-replace" },
      title: "更换图片",
      onClick: (e) => {
        e.stopPropagation();
        if (!isSubmitting) fileIn.click();
      },
    }, "更换");

    const removeImgBtn = el("button", {
      type: "button",
      class: "insp-q-img-act is-danger",
      dataset: { role: "insp-img-remove" },
      title: "删除图片",
      onClick: clearPickedImage,
    }, "✕");

    const previewWrap = el("div", { class: "insp-q-thumb-wrap hidden" },
      previewImg,
      el("div", { class: "insp-q-img-acts" }, replaceImgBtn, removeImgBtn)
    );

    const mediaBox = el("div", {
      class: "insp-q-media",
      tabindex: "0",
      onClick: () => {
        setActiveEntry(entry.id);
        if (!isSubmitting && !mediaBox.classList.contains("has-image")) {
          fileIn.click();
        }
      },
    }, dropEmptyEl, previewWrap, fileIn);

    const handleFilesForCard = async (fileList) => {
      const imgs = Array.from(fileList || []).filter(isInspirationImageFile);
      if (!imgs.length) return;
      await setPickedImage(imgs[0]);
      if (imgs.length > 1) {
        await appendImageFiles(imgs.slice(1));
      } else {
        rawTextIn.focus();
      }
    };

    fileIn.addEventListener("change", async () => {
      if (fileIn.files?.length) {
        await handleFilesForCard(fileIn.files);
        fileIn.value = "";
      }
    });

    mediaBox.addEventListener("dragover", (e) => { e.preventDefault(); mediaBox.classList.add("is-drag"); });
    mediaBox.addEventListener("dragleave", () => mediaBox.classList.remove("is-drag"));
    mediaBox.addEventListener("drop", async (e) => {
      e.preventDefault();
      e.stopPropagation();
      mediaBox.classList.remove("is-drag");
      if (isSubmitting) return;
      setActiveEntry(entry.id);
      await handleFilesForCard(e.dataTransfer?.files);
    });

    parseInlineBtn.addEventListener("click", () => runFetchUrl(extractFirstUrl(rawTextIn.value), { clearRawIfBare: true }));
    rawTextIn.addEventListener("focus", () => setActiveEntry(entry.id));
    rawTextIn.addEventListener("input", () => {
      entry.rawText = rawTextIn.value;
      if (entry.status === "error") {
        entry.status = "idle";
        entry.statusMsg = "";
        renderStatus();
      }
      syncInlineParseBtn();
      syncSubmitState();
    });
    rawTextIn.addEventListener("paste", (e) => {
      if (isSubmitting) return;
      const pasted = (e.clipboardData?.getData("text") || "").trim();
      const curVal = rawTextIn.value.trim();
      const replacingAll = !curVal || (rawTextIn.selectionStart === 0 && rawTextIn.selectionEnd === rawTextIn.value.length);
      if (isDirectImageUrl(pasted) && replacingAll) {
        e.preventDefault();
        runFetchUrl(pasted, { clearRawIfBare: true });
        return;
      }
      if (isBareHttpUrl(pasted) && replacingAll) {
        e.preventDefault();
        rawTextIn.value = pasted;
        entry.rawText = pasted;
        runFetchUrl(pasted, { clearRawIfBare: true });
      }
    });

    removeCardBtn.addEventListener("click", () => {
      if (isSubmitting) return;
      if (entries.length <= 1) {
        // Reset single card instead of leaving empty list
        clearPickedImage();
        rawTextIn.value = "";
        entry.rawText = "";
        entry.sourceUrl = "";
        entry.extractedAuthor = "";
        entry.extractedPlatform = "";
        entry.extractedTitle = "";
        entry.fetchedImages = [];
        entry.status = "idle";
        entry.statusMsg = "";
        clear(fetchStatusEl);
        fetchStatusEl.className = "insp-fetch-status hidden";
        renderFetchedThumbs();
        renderSourceChip();
        renderStatus();
        syncInlineParseBtn();
        syncSubmitState();
        rawTextIn.focus();
        return;
      }
      const idx = entries.findIndex((x) => x.id === entry.id);
      if (idx >= 0) {
        entries.splice(idx, 1);
        card.remove();
        if (activeEntryId === entry.id) {
          const next = entries[Math.min(idx, entries.length - 1)];
          if (next) setActiveEntry(next.id);
        }
        syncSubmitState();
      }
    });

    const card = el("div", {
      class: "insp-q-card",
      role: "listitem",
      onClick: () => setActiveEntry(entry.id),
    },
      mediaBox,
      el("div", { class: "insp-q-body" },
        el("div", { class: "insp-q-card-head" },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: 0 } },
            idxBadge,
            statusBadge
          ),
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexShrink: "0" } },
            parseInlineBtn,
            removeCardBtn
          )
        ),
        rawTextIn,
        sourceChipEl,
        fetchStatusEl,
        fetchedThumbsEl
      )
    );

    entry.els = { card, rawTextIn, idxBadge, removeCardBtn, renderStatus, setPickedImage, runFetchUrl };
    return entry;
  };

  const appendEntry = ({ focus = true } = {}) => {
    const entry = createEntry();
    entries.push(entry);
    listEl.appendChild(entry.els.card);
    setActiveEntry(entry.id);
    syncSubmitState();
    if (focus) {
      scrollCardIntoView(entry);
      requestAnimationFrame(() => entry.els.rawTextIn.focus());
    }
    return entry;
  };

  const appendImageFiles = async (files) => {
    const imgs = Array.from(files || []).filter(isInspirationImageFile);
    if (!imgs.length) return;
    let lastEntry = null;
    for (const f of imgs) {
      // Reuse an existing completely empty card (no image & no text) first, otherwise append a new card
      let target = entries.find((e) => !e.imageDataUrl && !e.remoteImageUrl && !String(e.rawText || "").trim() && !e.sourceUrl);
      if (!target) {
        target = appendEntry({ focus: false });
      }
      await target.els.setPickedImage(f);
      lastEntry = target;
    }
    if (lastEntry) {
      setActiveEntry(lastEntry.id);
      scrollCardIntoView(lastEntry);
      requestAnimationFrame(() => lastEntry.els.rawTextIn.focus());
    }
    syncSubmitState();
  };

  // Seed initial card and pre-load any page-level dropped/pasted images (#853)
  const firstSeed = appendEntry({ focus: !(clipMeta.initialFiles?.length || clipMeta.initialImageUrl) });
  if (Array.isArray(clipMeta.initialFiles) && clipMeta.initialFiles.length > 0) {
    void appendImageFiles(clipMeta.initialFiles);
  } else if (clipMeta.initialImageUrl) {
    void firstSeed?.els?.runFetchUrl?.(clipMeta.initialImageUrl, { clearRawIfBare: true });
  }

  batchFileIn.addEventListener("change", async () => {
    if (batchFileIn.files?.length) {
      await appendImageFiles(batchFileIn.files);
      batchFileIn.value = "";
    }
  });

  // Smart Ctrl+V paste: fills active card if it has no image yet, or auto-appends a new card when active card already has an image!
  const onPaste = async (e) => {
    if (isSubmitting) return;
    const imgFiles = extractClipboardImageFiles(e.clipboardData);
    if (!imgFiles.length) return;
    e.preventDefault();

    const active = entries.find((x) => x.id === activeEntryId) || entries[entries.length - 1];
    let idx = 0;
    let focusTarget = active;
    if (active && !active.imageDataUrl && !active.remoteImageUrl) {
      await active.els.setPickedImage(imgFiles[0]);
      idx = 1;
      focusTarget = active;
    }
    for (; idx < imgFiles.length; idx++) {
      const next = appendEntry({ focus: false });
      await next.els.setPickedImage(imgFiles[idx]);
      focusTarget = next;
    }
    if (focusTarget) {
      setActiveEntry(focusTarget.id);
      scrollCardIntoView(focusTarget);
      requestAnimationFrame(() => focusTarget.els.rawTextIn.focus());
    }
    syncSubmitState();
  };
  document.addEventListener("paste", onPaste);

  const cleanup = () => {
    document.removeEventListener("paste", onPaste);
  };

  addRowBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      if (!isSubmitting) appendEntry({ focus: true });
    },
  }, "＋ 再加一条");

  batchPickBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      if (!isSubmitting) batchFileIn.click();
    },
  }, "🖼 批量选图");

  const toolbarRow = el("div", { class: "insp-q-toolbar" },
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } }, addRowBtn, batchPickBtn, batchFileIn),
    el("span", { class: "muted insp-q-hint" }, "支持一次拖入多张图片，或连续 Ctrl+V 粘贴多条图文")
  );

  const optionsRow = el("div", { class: "insp-q-options" },
    el("label", { class: "row insp-q-ai-opt" },
      autoOrgChk,
      el("span", null, "✨ AI 自动起标题并整理（去杂讯、翻译、提炼变量与标签）")
    ),
    el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexShrink: "0", flexWrap: "wrap" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "分组"),
      folderSel,
      newFolderIn
    )
  );

  const body = el("div", { class: "col insp-create-form", style: { gap: "10px" } },
    listEl,
    toolbarRow,
    optionsRow
  );

  let modalDragDepth = 0;
  body.addEventListener("dragenter", (e) => {
    if (isSubmitting) return;
    if (!Array.from(e.dataTransfer?.types || []).includes("Files")) return;
    e.preventDefault();
    modalDragDepth++;
    body.classList.add("is-dragover");
  });
  body.addEventListener("dragover", (e) => {
    if (isSubmitting) return;
    if (!Array.from(e.dataTransfer?.types || []).includes("Files")) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
  });
  body.addEventListener("dragleave", () => {
    modalDragDepth = Math.max(0, modalDragDepth - 1);
    if (modalDragDepth === 0) body.classList.remove("is-dragover");
  });
  body.addEventListener("drop", async (e) => {
    modalDragDepth = 0;
    body.classList.remove("is-dragover");
    if (isSubmitting) return;
    const imgs = Array.from(e.dataTransfer?.files || []).filter(isInspirationImageFile);
    if (!imgs.length) return;
    e.preventDefault();
    await appendImageFiles(imgs);
  });

  const setFormLocked = (locked) => {
    isSubmitting = locked;
    addRowBtn.disabled = locked;
    batchPickBtn.disabled = locked;
    folderSel.disabled = locked;
    newFolderIn.disabled = locked;
    autoOrgChk.disabled = locked;
    if (cancelBtn) cancelBtn.disabled = locked;
    if (saveBtn) saveBtn.disabled = locked;
    entries.forEach((e) => {
      if (e.els?.rawTextIn) e.els.rawTextIn.disabled = locked;
    });
  };

  cancelBtn = el("button", { type: "button", class: "btn", onClick: closeModal }, "取消");

  saveBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      if (isSubmitting) return;
      const targets = entries.filter(hasEntryContent);
      if (!targets.length) {
        toast("请至少粘贴一张图片、一段提示词或链接");
        return;
      }

      const isCreatingFolder = folderSel.value === "__new__";
      let targetFolder = isCreatingFolder ? newFolderIn.value.trim() : String(folderSel.value || "").trim();
      if (isCreatingFolder && !isValidFolderName(targetFolder)) {
        toast("请先输入有效的新分组名称（不能使用「未分组」或「全部」）");
        newFolderIn.focus();
        return;
      }

      setFormLocked(true);
      if (isCreatingFolder) {
        try {
          await api("POST", "/api/inspirations/folders", { name: targetFolder });
        } catch (err) {
          if (!/已存在/.test(String(err?.message || ""))) {
            setFormLocked(false);
            toast(err?.message || "创建分组失败");
            newFolderIn.focus();
            return;
          }
        }
      }
      const total = targets.length;
      let finished = 0;
      let succeeded = 0;
      let lastSaved = null;
      const useAI = autoOrgChk.checked;

      const updateProgressBtn = () => {
        if (total === 1) {
          saveBtn.textContent = useAI ? "正在保存并 AI 起标题…" : "正在保存…";
        } else {
          saveBtn.textContent = `正在收录 ${finished}/${total}…`;
        }
      };
      updateProgressBtn();

      const submitOne = async (entry) => {
        entry.status = "saving";
        entry.statusMsg = useAI ? "保存与 AI 起标题中…" : "正在保存…";
        entry.els.renderStatus();
        try {
          let rawTxt = String(entry.rawText || "").trim();
          let imgData = entry.imageDataUrl || "";
          let imgUrl = imgData ? "" : (entry.remoteImageUrl || "");
          if (!imgData && !imgUrl && isDirectImageUrl(rawTxt)) {
            imgUrl = rawTxt;
            rawTxt = "";
          }
          const effectiveSrc = entry.sourceUrl
            || (isBareHttpUrl(rawTxt) && !isDirectImageUrl(rawTxt) ? rawTxt : "")
            || extractFirstHttpUrl(rawTxt);
          const inferredSource = entry.extractedPlatform
            || (/x\.com|twitter\.com/i.test(effectiveSrc) ? "x" : (/xiaohongshu\.com|xhslink\.com/i.test(effectiveSrc) ? "xiaohongshu" : "import"));

          const res = await api("POST", "/api/inspirations", {
            // Leave title blank when AI organize is enabled so AI names it cleanly (#201).
            title: useAI ? "" : (entry.extractedTitle || ""),
            folder: targetFolder,
            imageDataUrl: imgData,
            imageUrl: imgUrl,
            rawText: rawTxt,
            prompt: rawTxt,
            source: inferredSource,
            sourceUrl: effectiveSrc,
            sourceAuthor: entry.extractedAuthor,
            autoOrganize: useAI,
            autoShareSkip: Boolean(inspAutoSharePill.getValue().skip),
          });
          entry.status = "done";
          entry.savedItem = res.item || null;
          entry.statusMsg = res.item?.title ? `✓ ${res.item.title}` : "✓ 已收录";
          entry.els.renderStatus();
          succeeded++;
          lastSaved = res.item || lastSaved;
        } catch (err) {
          entry.status = "error";
          entry.statusMsg = err?.message || "保存失败";
          entry.els.renderStatus();
        } finally {
          finished++;
          updateProgressBtn();
        }
      };

      // Run with 2-way concurrency so multi-item batches stay fast without flooding AI endpoints
      const queue = [...targets];
      const workerCount = Math.min(2, queue.length);
      await Promise.all(Array.from({ length: workerCount }, async () => {
        while (queue.length) {
          const next = queue.shift();
          if (next) await submitOne(next);
        }
      }));

      if (succeeded > 0) {
        onCreated?.(lastSaved);
      }

      const failed = targets.filter((e) => e.status === "error");
      if (!failed.length) {
        closeModal();
        if (total === 1) {
          inkFeedback(lastSaved?.aiOrganized ? "已保存并整理" : "已收进灵感库", { icon: "heart", tone: "seal" });
        } else {
          toast(useAI ? `已批量收录 ${succeeded} 条灵感，AI 已自动起标题并整理！` : `已批量收录 ${succeeded} 条灵感！`);
        }
        return;
      }

      // Partial failure: remove already-saved cards so retry never duplicates them
      entries = entries.filter((e) => {
        if (e.status === "done") {
          e.els.card.remove();
          return false;
        }
        return true;
      });
      if (!entries.length) appendEntry({ focus: false });
      setActiveEntry(entries[0].id);
      setFormLocked(false);
      syncSubmitState();
      saveBtn.textContent = `重试失败的 ${failed.length} 条`;
      toast(`已收录 ${succeeded} 条，${failed.length} 条失败，请检查后重试`);
    },
  }, "收进灵感库");

  const inspAutoSharePill = createAutoShareMicroPill({ kind: "inspiration" });
  inspAutoSharePill.el.style.marginRight = "auto";

  showModal("收集新灵感", body, [
    inspAutoSharePill.el,
    cancelBtn,
    saveBtn,
  ], {
    className: "modal-create-insp",
    onClose: () => {
      inspAutoSharePill.destroy();
      cleanup();
    },
  });
}

function openCreateFolderModal(existingFolders, onCreated) {
  const existingSet = new Set(Array.isArray(existingFolders) ? existingFolders : []);
  const nameIn = el("input", {
    class: "input",
    placeholder: "输入分组名，例如：小红书封面、茶饮提案、水彩参考",
    maxlength: "40",
  });
  const suggestions = FOLDER_PRESET_SUGGESTIONS.filter((s) => !existingSet.has(s));

  const submit = async () => {
    const name = nameIn.value.trim();
    if (!name) {
      toast("请输入分组名称");
      nameIn.focus();
      return;
    }
    saveBtn.disabled = true;
    saveBtn.textContent = "创建中…";
    try {
      const res = await api("POST", "/api/inspirations/folders", { name });
      closeModal();
      pulseAnchor();
      onCreated?.(res.name || name);
    } catch (e) {
      saveBtn.disabled = false;
      saveBtn.textContent = "创建分组";
      toast(e?.message || "创建分组失败");
    }
  };

  nameIn.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      submit();
    }
  });

  const saveBtn = el("button", { type: "button", class: "btn btn-primary", onClick: submit }, "创建分组");
  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("div", { class: "field" },
      el("label", null, "分组名称"),
      nameIn
    ),
    suggestions.length
      ? el("div", { class: "col", style: { gap: "6px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "常用灵感分组（点击快捷填入）："),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            ...suggestions.map((s) => el("button", {
              type: "button",
              class: "pill-btn",
              onClick: () => {
                nameIn.value = s;
                nameIn.focus();
              },
            }, `＋ ${s}`))
          )
        )
      : null
  );

  showModal("新建分组", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    saveBtn,
  ], { className: "modal-folder-manage" });
  setTimeout(() => nameIn.focus(), 30);
}

function openManageFoldersModal(initialFolderItems, onChanged) {
  let items = Array.isArray(initialFolderItems) ? initialFolderItems.map((x) => ({ ...x })) : [];
  let editingName = "";

  const newIn = el("input", {
    class: "input",
    placeholder: "新建分组名称…",
    maxlength: "40",
    style: { flex: "1", minWidth: "0" },
  });
  const listEl = el("div", { class: "col insp-folder-mgr-list" });

  const addFolder = async () => {
    const name = newIn.value.trim();
    if (!name) return;
    addBtn.disabled = true;
    try {
      const res = await api("POST", "/api/inspirations/folders", { name });
      newIn.value = "";
      items.push({ name: res.name || name, count: 0 });
      renderList();
      onChanged?.();
      pulseAnchor();
    } catch (e) {
      toast(e?.message || "创建失败");
    } finally {
      addBtn.disabled = false;
    }
  };

  newIn.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      addFolder();
    }
  });
  const addBtn = el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: addFolder }, "＋ 新建");

  const renderList = () => {
    clear(listEl);
    if (!items.length) {
      listEl.appendChild(el("div", { class: "muted", style: { padding: "18px 8px", textAlign: "center" } }, "还没有自定义分组，可以在上方新建一个。"));
      return;
    }
    items.forEach((f) => {
      if (editingName === f.name) {
        const editIn = el("input", { class: "input", value: f.name, maxlength: "40", style: { flex: "1", minWidth: "0" } });
        const doSave = async () => {
          const next = editIn.value.trim();
          if (!next || next === f.name) {
            editingName = "";
            renderList();
            return;
          }
          try {
            const res = await api("PATCH", "/api/inspirations/folders", { oldName: f.name, newName: next });
            const renamed = res.newName || next;
            if (viewState.folder === f.name) viewState.folder = renamed;
            f.name = renamed;
            editingName = "";
            renderList();
            onChanged?.();
            pulseAnchor();
          } catch (e) {
            toast(e?.message || "重命名失败");
          }
        };
        editIn.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") { e.preventDefault(); doSave(); }
          if (e.key === "Escape") { editingName = ""; renderList(); }
        });
        listEl.appendChild(el("div", { class: "insp-folder-mgr-row", dataset: { folder: f.name } },
          editIn,
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: doSave }, "保存"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { editingName = ""; renderList(); } }, "取消")
        ));
        setTimeout(() => { editIn.focus(); editIn.select(); }, 20);
        return;
      }

      listEl.appendChild(el("div", { class: "insp-folder-mgr-row", dataset: { folder: f.name } },
        el("div", { class: "row", style: { gap: "8px", flex: "1", minWidth: "0", alignItems: "center" } },
          el("span", { class: "insp-folder-mgr-name", title: f.name }, f.name),
          el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, `${f.count || 0} 条`)
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            dataset: { role: "folder-rename-btn" },
            onClick: () => {
              editingName = f.name;
              renderList();
            },
          }, "重命名"),
          el("button", {
            type: "button",
            class: "btn btn-sm insp-drop-remove-btn",
            dataset: { role: "folder-delete-btn" },
            onClick: async () => {
              try {
                await api("DELETE", `/api/inspirations/folders?name=${encodeURIComponent(f.name)}`);
                if (viewState.folder === f.name) viewState.folder = "";
                items = items.filter((x) => x.name !== f.name);
                renderList();
                onChanged?.();
                pulseAnchor(null, "muted");
              } catch (e) {
                toast(e?.message || "删除分组失败");
              }
            },
          }, "删除")
        )
      ));
    });
  };
  renderList();

  const body = el("div", { class: "col", style: { gap: "12px" } },
    el("div", { class: "row", style: { gap: "8px" } }, newIn, addBtn),
    el("span", { class: "muted", style: { fontSize: "12px" } }, "删除分组不会删除里面的图片和提示词，它们会自动回到「未分组」。"),
    listEl
  );

  showModal("管理分组", body, [
    el("button", { type: "button", class: "btn btn-primary", onClick: closeModal }, "完成"),
  ], { className: "modal-folder-manage" });
}

function openBatchMoveFolderModal(ids, folderItems, onMoved) {
  if (!Array.isArray(ids) || !ids.length) return;
  let picked = "";
  const list = Array.isArray(folderItems) ? folderItems : [];
  const newFolderIn = el("input", {
    class: "input",
    placeholder: "或直接输入新分组名称（自动创建并移入）",
    maxlength: "40",
  });

  const optButtons = [];
  const syncSelection = () => {
    optButtons.forEach(({ val, btn }) => {
      btn.classList.toggle("is-active", !newFolderIn.value.trim() && picked === val);
    });
  };
  newFolderIn.addEventListener("input", syncSelection);

  const optsWrap = el("div", { class: "col insp-folder-mgr-list" });
  const addOpt = (val, label, countText) => {
    const btn = el("button", {
      type: "button",
      class: "insp-folder-pick-btn",
      dataset: { folder: val },
      onClick: () => {
        newFolderIn.value = "";
        picked = val;
        syncSelection();
      },
    },
      el("span", null, label),
      countText ? el("span", { class: "muted", style: { fontSize: "12px" } }, countText) : null
    );
    optButtons.push({ val, btn });
    optsWrap.appendChild(btn);
  };

  addOpt("", "未分组（移除所属分组）", "");
  list.forEach((f) => addOpt(f.name, f.name, `${f.count || 0} 条`));
  if (list.length > 0) picked = list[0].name;
  syncSelection();

  const submitBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    dataset: { role: "batch-move-confirm" },
    onClick: async () => {
      const targetFolder = newFolderIn.value.trim() || picked;
      submitBtn.disabled = true;
      submitBtn.textContent = "移动中…";
      try {
        const res = await api("POST", "/api/inspirations/batch-folder", {
          ids,
          folder: targetFolder,
        });
        closeModal();
        inkFeedback(targetFolder ? `已移入「${targetFolder}」` : "已移回未分组");
        onMoved?.(targetFolder);
      } catch (e) {
        submitBtn.disabled = false;
        submitBtn.textContent = "确认移入";
        toast(e?.message || "移动失败");
      }
    },
  }, "确认移入");

  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("span", { class: "muted", style: { fontSize: "12.5px" } }, `为已选的 ${ids.length} 条灵感选择目标分组：`),
    optsWrap,
    el("div", { class: "field" },
      el("label", null, "或新建分组并移入"),
      newFolderIn
    )
  );

  showModal(`移入分组 (${ids.length} 项)`, body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    submitBtn,
  ], { className: "modal-folder-manage" });
}

function openLocalInspirationDetail(item, ctx, onChanged, availableFolders = [], opts = {}) {
  let cur = { ...item };
  let foldersList = Array.isArray(availableFolders) ? [...availableFolders] : [];
  if (cur.folder && !foldersList.includes(cur.folder)) foldersList.push(cur.folder);
  let showZh = false;
  let showTemplate = false;
  let lastReverseMeta = null;
  let isEditing = Boolean(opts.startEditing);
  let focusField = opts.focusField || "prompt";

  const renderModal = () => {
    const slots = Array.isArray(cur.slots) ? cur.slots : [];
    const slotValues = {};
    slots.forEach((s) => { if (s?.key) slotValues[s.key] = s.defaultValue || ""; });
    const activeTopology = cur.topology || lastReverseMeta?.topology || null;
    const activePanels = Array.isArray(cur.panels) && cur.panels.length
      ? cur.panels
      : (Array.isArray(lastReverseMeta?.panels) ? lastReverseMeta.panels : []);
    const activeTemplateZh = String(cur.editableTemplateZh || lastReverseMeta?.editableTemplateZh || "").trim();
    const topoPanelCount = Math.max(Number(activeTopology?.panelCount || 0), activePanels.length || 0);
    const isMultiPanelTopo = Boolean(topoPanelCount >= 2 || (activeTopology?.kind && activeTopology.kind !== "single"));
    const topoBadgeText = activeTopology
      ? (isMultiPanelTopo
          ? `${activeTopology.label || `${topoPanelCount}宫格`} · ${activeTopology.splitRatio || `${topoPanelCount} 格`}`
          : (activeTopology.label || "单幅整图"))
      : "";

    const imgSrc = cur.imagePath ? localImg(cur.imagePath, 760) : (cur.imageUrl ? remoteThumb(cur.imageUrl, 760) : "");
    const promptDisplay = el("div", { class: "insp-prompt-text" }, "");
    const updatePrompt = () => {
      if (showTemplate && activeTemplateZh) {
        promptDisplay.classList.remove("muted");
        promptDisplay.textContent = activeTemplateZh;
        return;
      }
      const base = (showZh && cur.promptZh) ? cur.promptZh : (cur.prompt || cur.promptZh || "");
      if (base.trim()) {
        promptDisplay.classList.remove("muted");
        promptDisplay.textContent = applySlotValues(base, slots, slotValues);
      } else {
        promptDisplay.classList.add("muted");
        promptDisplay.textContent = "暂无提示词（点右上角「✎ 编辑」即可补充或修改）";
      }
    };
    updatePrompt();

    const orgBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        orgBtn.disabled = true;
        orgBtn.textContent = "✨ AI 整理中…";
        try {
          const r = await api("POST", `/api/inspirations/${encodeURIComponent(cur.id)}/organize`, {});
          if (r.item) {
            cur = r.item;
            if (cur.publishedId) {
              if (r.cloudSynced) toast("AI 已整理并同步更新线上灵感！");
              else toast(`AI 已整理到本地（暂未同步到网上：${r.cloudSyncError || "请先登录账号"}）`);
            } else {
              toast("AI 已提炼干净提示词、中文版与可替换变量！");
            }
            onChanged?.();
            renderModal();
          }
        } catch (e) {
          orgBtn.disabled = false;
          orgBtn.textContent = "✨ 整理提示词";
          toast(e?.message || "AI 整理失败");
        }
      },
    }, cur.aiOrganized ? "✨ 重新整理提示词" : "✨ 整理提示词");

    let activeEditRefs = null;
    const isPlaceholderInspTitle = (t) => {
      const s = String(t || "").trim();
      if (!s) return true;
      const low = s.toLowerCase();
      if (["未命名", "未命名灵感", "无提示词", "暂无提示词", "无效提示词", "纯图", "纯图收藏", "图片灵感", "小红书灵感", "灵感收藏", "untitled", "image"].includes(low)) return true;
      if (/无提示词|暂无提示词|未命名灵感/.test(s)) return true;
      return /^(?:img|dsc|screenshot|snipaste|media|image|photo|wechatimg|wx_camera|微信图片|截屏|屏幕截图)[\s_\-\d().]*$|\.(?:png|jpe?g|webp|gif|bmp|avif)$/i.test(s);
    };
    const reverseBtn = el("button", {
      type: "button", class: "btn btn-sm",
      onClick: async () => {
        reverseBtn.disabled = true;
        reverseBtn.textContent = "🧠 反推中…";
        try {
          const r = await api("POST", `/api/inspirations/${encodeURIComponent(cur.id)}/reverse-prompt`, { apply: true });
          const result = r.result || {};
          const prompt = String(result.prompt || result.promptZh || "").trim();
          const promptZh = String(result.promptZh || "").trim();
          const inferredTitle = String(result.title || "").trim();
          if (!prompt) throw new Error("模型未返回可用的提示词");
          lastReverseMeta = {
            topology: result.topology || r.topology || null,
            panels: Array.isArray(result.panels || r.panels) ? (result.panels || r.panels) : [],
            editableTemplateZh: String(result.editableTemplateZh || r.editableTemplateZh || "").trim(),
            ratio: String(result.ratio || result.topology?.aspectRatio || r.topology?.aspectRatio || "").trim(),
            fromReverse: true,
          };
          showTemplate = false;
          if (promptZh && promptZh !== prompt) showZh = true;
          let nextItem = r.item || null;
          let titleUpdated = Boolean(r.titleUpdated);
          if (!nextItem) {
            const payload = { prompt, rawText: prompt };
            if (promptZh) payload.promptZh = promptZh;
            if (inferredTitle && isPlaceholderInspTitle(cur.title)) {
              payload.title = inferredTitle.slice(0, 24);
              titleUpdated = true;
            }
            const saved = await api("PATCH", `/api/inspirations/${encodeURIComponent(cur.id)}`, payload);
            nextItem = saved.item || { ...cur, ...payload };
          }
          cur = nextItem;
          if (cur.folder && !foldersList.includes(cur.folder)) foldersList.push(cur.folder);
          onChanged?.();
          if (isEditing && activeEditRefs) {
            activeEditRefs.promptIn.value = cur.prompt || prompt;
            activeEditRefs.promptZhIn.value = cur.promptZh || promptZh;
            if (titleUpdated || isPlaceholderInspTitle(activeEditRefs.titleIn.value)) {
              activeEditRefs.titleIn.value = cur.title || inferredTitle;
            }
          } else {
            renderModal();
          }
          toast(titleUpdated ? "已从图片反推提示词并自动更新标题" : "已从图片反推并更新提示词");
        } catch (e) { toast(e?.message || "图片反推提示词失败"); }
        reverseBtn.disabled = false;
        reverseBtn.textContent = "🧠 从图片反推提示词";
      },
    }, "🧠 从图片反推提示词");

    const templateBtn = activeTemplateZh
      ? el("button", {
          type: "button",
          class: "btn btn-sm" + (showTemplate ? " btn-accent-soft" : ""),
          title: "冻结原图宫格构图与画风骨架，只把可替换的主体与文字标为【可替换位】",
          onClick: () => {
            showTemplate = !showTemplate;
            templateBtn.classList.toggle("btn-accent-soft", showTemplate);
            templateBtn.textContent = showTemplate ? "看完整反推词" : "🧩 带【可替换位】模板";
            updatePrompt();
          },
        }, showTemplate ? "看完整反推词" : "🧩 带【可替换位】模板")
      : null;

    const langBtn = cur.promptZh && cur.prompt && cur.promptZh !== cur.prompt
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            showTemplate = false;
            if (templateBtn) {
              templateBtn.classList.remove("btn-accent-soft");
              templateBtn.textContent = "🧩 带【可替换位】模板";
            }
            showZh = !showZh;
            langBtn.textContent = showZh ? "看原版提示词" : "看中文理解版";
            updatePrompt();
          },
        }, showZh ? "看原版提示词" : "看中文理解版")
      : null;

    const slotsEl = !isEditing && slots.length
      ? el("div", { class: "insp-slots-box col" },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "✨ AI 提炼的同款可替换变量（改完直接点下方做同款）："),
          el("div", { class: "insp-slots-grid" },
            ...slots.map((s) => {
              const inp = el("input", { class: "input", value: slotValues[s.key] || "", placeholder: s.defaultValue || s.label });
              inp.addEventListener("input", () => {
                slotValues[s.key] = inp.value;
                updatePrompt();
              });
              return el("label", { class: "insp-slot-field" },
                el("span", { class: "muted" }, s.label || s.key),
                inp
              );
            })
          )
        )
      : null;

    // Interactive Folder selector + Tag editor (#99)
    const folderSel = el("select", {
      class: "input insp-detail-folder-select",
      dataset: { role: "detail-folder-select" },
      "aria-label": "所属分组",
    },
      el("option", { value: "" }, "未分组"),
      ...foldersList.map((f) => el("option", { value: f, selected: cur.folder === f }, f)),
      el("option", { value: "__new__" }, "＋ 新建分组…")
    );
    folderSel.value = cur.folder || "";

    const newFolderRow = el("div", { class: "row hidden", style: { gap: "6px", flex: "1", minWidth: "180px" } });
    const newFolderIn = el("input", { class: "input", placeholder: "输入新分组名…", maxlength: "40", style: { flex: "1", minWidth: "0" } });
    const createAndAssignFolder = async () => {
      const name = newFolderIn.value.trim();
      if (!name) return;
      try {
        const r = await api("PATCH", `/api/inspirations/${encodeURIComponent(cur.id)}`, { folder: name });
        if (r.item) {
          cur = r.item;
          if (!foldersList.includes(cur.folder)) foldersList.push(cur.folder);
          pulseAnchor();
          onChanged?.();
          renderModal();
        }
      } catch (e) { toast(e?.message || "分组保存失败"); }
    };
    newFolderIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); createAndAssignFolder(); }
      if (e.key === "Escape") { newFolderRow.classList.add("hidden"); folderSel.value = cur.folder || ""; }
    });
    newFolderRow.append(
      newFolderIn,
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: createAndAssignFolder }, "确定"),
      el("button", { type: "button", class: "btn btn-sm", onClick: () => { newFolderRow.classList.add("hidden"); folderSel.value = cur.folder || ""; } }, "取消")
    );

    folderSel.addEventListener("change", async () => {
      if (folderSel.value === "__new__") {
        newFolderRow.classList.remove("hidden");
        newFolderIn.value = "";
        newFolderIn.focus();
        return;
      }
      newFolderRow.classList.add("hidden");
      const nextFolder = folderSel.value;
      try {
        const r = await api("PATCH", `/api/inspirations/${encodeURIComponent(cur.id)}`, { folder: nextFolder });
        if (r.item) {
          cur = r.item;
          pulseAnchor();
          onChanged?.();
        }
      } catch (e) {
        folderSel.value = cur.folder || "";
        toast(e?.message || "修改分组失败");
      }
    });

    const addTagIn = el("input", {
      class: "input insp-detail-tag-input",
      placeholder: "＋ 加标签，回车添加",
      dataset: { role: "detail-tag-input" },
    });
    const saveTags = async (nextTags) => {
      try {
        const r = await api("PATCH", `/api/inspirations/${encodeURIComponent(cur.id)}`, { tags: nextTags });
        if (r.item) {
          cur = r.item;
          onChanged?.();
          renderModal();
        }
      } catch (e) { toast(e?.message || "更新标签失败"); }
    };
    addTagIn.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        const raw = addTagIn.value.trim();
        if (!raw) return;
        const added = raw.split(/[,，、\s]+/).map((s) => s.replace(/^#/, "").trim()).filter(Boolean);
        if (!added.length) return;
        const merged = [...(cur.tags || []), ...added];
        saveTags(merged);
      }
    });

    const organizeBar = el("div", { class: "insp-detail-org-box col" },
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "分组"),
        folderSel,
        newFolderRow
      ),
      el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0" } }, "标签"),
        ...(cur.tags || []).map((t) => el("span", { class: "badge insp-detail-tag-chip" },
          `#${t}`,
          el("button", {
            type: "button",
            class: "insp-detail-tag-del",
            title: `移除 #${t}`,
            "aria-label": `移除标签 ${t}`,
            onClick: () => saveTags((cur.tags || []).filter((x) => x !== t)),
          }, "×")
        )),
        addTagIn
      )
    );

    const canRefetchImg = !cur.imagePath && Boolean(cur.imageUrl || cur.sourceUrl);
    const makeRefetchBtn = (label = "↻ 重新拉取本地图") => {
      const btn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          btn.disabled = true;
          btn.textContent = "拉取中…";
          try {
            const r = await api("POST", `/api/inspirations/${encodeURIComponent(cur.id)}/refetch-image`, {});
            if (r?.item) {
              cur = r.item;
              inkFeedback("已保存到本地", { tone: "seal" });
              onChanged?.();
              renderModal();
              return;
            }
          } catch (e) {
            toast(e?.message || "重新拉取图片失败（请确认网络/系统代理可访问原图）");
          }
          btn.disabled = false;
          btn.textContent = label;
        },
      }, label);
      return btn;
    };

    const mediaBox = el("div", { class: "insp-modal-media" });
    if (imgSrc) {
      const detailImg = el("img", {
        src: imgSrc,
        alt: cur.title || "",
        class: "insp-modal-img",
        referrerpolicy: imgSrc.startsWith("http") ? "no-referrer" : undefined,
      });
      detailImg.addEventListener("error", () => {
        clear(mediaBox);
        mediaBox.appendChild(
          el("div", { class: "col", style: { alignItems: "center", gap: "8px", padding: "24px 16px", textAlign: "center" } },
            el("div", { class: "muted", style: { fontSize: "13px" } }, "图片暂无法加载（可能未保存到本地或外链受网络限制）"),
            cur.imageUrl || cur.sourceUrl ? makeRefetchBtn("↻ 重新拉取并保存到本地") : null
          )
        );
      }, { once: true });
      mediaBox.appendChild(detailImg);
      if (canRefetchImg) {
        mediaBox.appendChild(
          el("div", { class: "row", style: { justifyContent: "center", marginTop: "8px" } }, makeRefetchBtn("↻ 保存原图到本地"))
        );
      }
    } else {
      mediaBox.appendChild(el("div", { class: "muted" }, "纯文字提示词灵感"));
    }

    const canPublishToPlaza = !cur.runPublishedWorkId && !cur.runIsSkill;
    let editFocusEl = null;
    let rightCol;

    if (isEditing) {
      const titleIn = el("input", {
        class: "input",
        value: cur.title || "",
        maxlength: "80",
        placeholder: "灵感标题（例如：手绘风四格治愈漫画分镜）",
        dataset: { role: "detail-edit-title" },
      });
      const promptIn = el("textarea", {
        class: "input mono insp-edit-textarea",
        rows: 4,
        placeholder: "输入或粘贴完整生图提示词（英文或中文均可）",
        dataset: { role: "detail-edit-prompt" },
      }, cur.prompt || "");
      const promptZhIn = el("textarea", {
        class: "input insp-edit-textarea insp-edit-textarea-sm",
        rows: 2,
        placeholder: "中文理解版（选填，留空则显示原版提示词）",
        dataset: { role: "detail-edit-prompt-zh" },
      }, cur.promptZh || "");
      const notesIn = el("input", {
        class: "input",
        value: cur.notes || "",
        maxlength: "500",
        placeholder: "使用心得、适配画幅或避坑提示（选填）",
        dataset: { role: "detail-edit-notes" },
      });
      const sourceUrlIn = el("input", {
        class: "input",
        type: "url",
        value: cur.sourceUrl || "",
        placeholder: "原帖链接（https://...，选填）",
        dataset: { role: "detail-edit-source-url" },
      });
      const sourceAuthorIn = el("input", {
        class: "input",
        value: cur.sourceAuthor || "",
        maxlength: "80",
        placeholder: "原作者 / 出处（选填）",
        dataset: { role: "detail-edit-source-author" },
      });
      editFocusEl = focusField === "title" ? titleIn : promptIn;
      activeEditRefs = { titleIn, promptIn, promptZhIn };

      const editSlots = slots.map((s) => ({
        key: String(s?.key || ""),
        label: String(s?.label || s?.key || ""),
        defaultValue: String(s?.defaultValue || ""),
      }));
      const slotsListEl = el("div", { class: "col", style: { gap: "6px" } });
      const drawEditSlots = () => {
        clear(slotsListEl);
        if (!editSlots.length) {
          slotsListEl.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无可替换变量，点击下方按钮可把提示词里的关键词抽成变量"));
          return;
        }
        editSlots.forEach((sl, idx) => {
          const lblIn = el("input", {
            class: "input",
            value: sl.label,
            placeholder: "变量名（如：主体）",
            style: { flex: "1", minWidth: "90px" },
          });
          lblIn.addEventListener("input", () => { sl.label = lblIn.value; });
          const valIn = el("input", {
            class: "input",
            value: sl.defaultValue,
            placeholder: "默认值（如：一只橘猫）",
            style: { flex: "1.4", minWidth: "120px" },
          });
          valIn.addEventListener("input", () => { sl.defaultValue = valIn.value; });
          slotsListEl.appendChild(el("div", { class: "row insp-edit-slot-row" },
            lblIn,
            valIn,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "删除该变量",
              onClick: () => {
                editSlots.splice(idx, 1);
                drawEditSlots();
              },
            }, "×")
          ));
        });
      };
      drawEditSlots();

      let saving = false;
      const cancelEditBtn = el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          if (saving) return;
          isEditing = false;
          renderModal();
        },
      }, "取消");
      const saveLocalBtn = !cur.publishedId ? el("button", {
        type: "button",
        class: "btn",
        dataset: { role: "detail-save-local-btn" },
        onClick: () => handleSave(false),
      }, "💾 仅保存本地") : null;
      const savePrimaryBtn = el("button", {
        type: "button",
        class: "btn btn-primary",
        dataset: { role: cur.publishedId ? "detail-save-sync-btn" : "detail-save-publish-btn" },
        onClick: () => handleSave(true),
      }, cur.publishedId
        ? "💾 保存并同步到网上"
        : (canPublishToPlaza ? "☁ 保存并同步到网上" : "💾 保存修改"));

      const setEditLock = (locked) => {
        saving = locked;
        cancelEditBtn.disabled = locked;
        if (saveLocalBtn) saveLocalBtn.disabled = locked;
        savePrimaryBtn.disabled = locked;
      };

      const handleSave = async (syncOnlineAfter) => {
        if (saving) return;
        const nextTitle = titleIn.value.trim();
        const nextPrompt = promptIn.value.trim();
        const nextPromptZh = promptZhIn.value.trim();
        const nextNotes = notesIn.value.trim();
        const nextSourceUrl = sourceUrlIn.value.trim();
        const nextSourceAuthor = sourceAuthorIn.value.trim();

        if (!nextTitle && !nextPrompt && !nextPromptZh) {
          toast("请至少填写标题或提示词");
          titleIn.focus();
          return;
        }
        if (cur.publishedId && !nextPrompt && !nextPromptZh) {
          toast("已发布到社区的灵感提示词不能为空");
          promptIn.focus();
          return;
        }
        if (nextSourceUrl && !/^https?:\/\//i.test(nextSourceUrl)) {
          toast("来源链接须以 http:// 或 https:// 开头");
          sourceUrlIn.focus();
          return;
        }
        const cleanedSlots = [];
        editSlots.forEach((sl, idx) => {
          const lbl = String(sl.label || "").trim();
          const def = String(sl.defaultValue || "").trim();
          if (!lbl && !def) return;
          const key = String(sl.key || "").trim() || lbl || `slot_${idx + 1}`;
          cleanedSlots.push({ key, label: lbl || key, defaultValue: def });
        });

        setEditLock(true);
        savePrimaryBtn.textContent = cur.publishedId ? "保存并同步中…" : "正在保存…";
        try {
          const r = await api("PATCH", `/api/inspirations/${encodeURIComponent(cur.id)}`, {
            title: nextTitle,
            prompt: nextPrompt,
            promptZh: nextPromptZh,
            notes: nextNotes,
            sourceUrl: nextSourceUrl,
            sourceAuthor: nextSourceAuthor,
            slots: cleanedSlots,
          });
          if (r?.item) cur = r.item;
          onChanged?.();

          if (cur.publishedId) {
            isEditing = false;
            if (r?.cloudSynced === true) {
              inkFeedback("已保存并同步", { tone: "seal" });
            } else {
              toast(`已保存到本地；同步到网上未完成：${r?.cloudSyncError || "请先登录手绘风账号"}`);
            }
            renderModal();
            return;
          }

          if (syncOnlineAfter && canPublishToPlaza) {
            if (!String(cur.prompt || cur.promptZh || "").trim()) {
              isEditing = false;
              toast("已保存到本地；同步发布到网上需要先填写提示词");
              renderModal();
              return;
            }
            if (!(cur.imagePath || cur.imageUrl)) {
              isEditing = false;
              toast("已保存到本地！同步发布到社区广场还需先配一张效果图");
              renderModal();
              return;
            }
            isEditing = false;
            toast("✓ 本地修改已保存，请确认线上发布定价");
            openShareInspirationModal(cur, ctx, (pubRes) => {
              if (pubRes?.item) cur = pubRes.item;
              onChanged?.();
              renderModal();
            });
            return;
          }

          isEditing = false;
          inkFeedback("已保存", { tone: "seal" });
          renderModal();
        } catch (e) {
          setEditLock(false);
          savePrimaryBtn.textContent = cur.publishedId
            ? "💾 保存并同步到网上"
            : (canPublishToPlaza ? "☁ 保存并同步到网上" : "💾 保存修改");
          toast(e?.message || "保存失败");
        }
      };

      rightCol = el("div", { class: "insp-modal-info col" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
          el("strong", { style: { fontSize: "15px" } }, "✎ 编辑灵感内容"),
          cur.publishedId
            ? el("span", { class: "badge badge-ok" }, "保存后将自动同步更新线上灵感")
            : el("span", { class: "muted", style: { fontSize: "12px" } }, "可先存本地，或直接同步发布到社区广场")
        ),
        organizeBar,
        el("div", { class: "insp-edit-form col" },
          el("div", { class: "field" }, el("label", null, "灵感标题"), titleIn),
          el("div", { class: "field" },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
              el("label", null, "完整提示词（原版）"),
              el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, orgBtn, reverseBtn)
            ),
            promptIn
          ),
          el("div", { class: "field" }, el("label", null, "中文理解版（选填）"), promptZhIn),
          el("div", { class: "field" }, el("label", null, "使用心得 / 备注（选填）"), notesIn),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "field", style: { flex: "1.4", minWidth: "170px" } }, el("label", null, "来源链接（选填）"), sourceUrlIn),
            el("div", { class: "field", style: { flex: "1", minWidth: "120px" } }, el("label", null, "来源作者（选填）"), sourceAuthorIn)
          ),
          el("details", { class: "insp-edit-slots-details", open: editSlots.length > 0 },
            el("summary", { style: { cursor: "pointer", fontSize: "12.5px", fontWeight: "600" } },
              `同款可替换变量（${editSlots.length}）`
            ),
            el("div", { class: "col", style: { gap: "8px", marginTop: "8px" } },
              slotsListEl,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { alignSelf: "flex-start" },
                onClick: () => {
                  editSlots.push({ key: `var_${editSlots.length + 1}`, label: "", defaultValue: "" });
                  drawEditSlots();
                },
              }, "＋ 添加可替换变量")
            )
          )
        )
      );

      rightCol._editFooterBtns = [cancelEditBtn, saveLocalBtn, savePrimaryBtn].filter(Boolean);
    } else {
      const syncOneOnlineBtn = cur.publishedId ? el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "insp-sync-online-btn" },
        title: "将当前本地提示词、标题与标签同步覆盖到手绘风网站",
        onClick: async () => {
          if (syncOneOnlineBtn.disabled) return;
          syncOneOnlineBtn.disabled = true;
          const orig = syncOneOnlineBtn.textContent;
          syncOneOnlineBtn.textContent = "☁ 同步中…";
          try {
            const r = await api("POST", "/api/inspirations/sync-published", { ids: [cur.id] });
            if (Number(r?.synced || 0) > 0) {
              inkFeedback("已同步到线上", { tone: "seal" });
            } else {
              const errMsg = r?.errors?.[0]?.error || "请确认已登录账号且提示词不为空";
              toast(`同步到网上失败：${errMsg}`);
            }
          } catch (e) {
            const msg = e?.message || "同步失败";
            toast(/登录|login|401/i.test(msg) ? "请先在「设置 → 账号」登录手绘风账号后再同步" : msg);
          } finally {
            syncOneOnlineBtn.disabled = false;
            syncOneOnlineBtn.textContent = orig;
          }
        },
      }, "☁ 同步到网上") : null;

      rightCol = el("div", { class: "insp-modal-info col" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
          el("div", { class: "col", style: { gap: "4px", minWidth: 0, flex: "1" } },
            el("h3", { style: { margin: 0, fontSize: "17px", wordBreak: "break-word" } }, cur.title || "未命名灵感"),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              el("span", { class: "badge" }, SOURCE_LABELS[cur.source] || cur.source || "灵感"),
              cur.aiOrganized ? el("span", { class: "badge badge-ok" }, "✨ AI 已整理") : null,
              cur.suggestedStyle ? el("span", { class: "badge badge-accent" }, `推荐画风 ${cur.suggestedStyle}`) : null,
              cur.publishedId ? el("span", { class: "badge badge-ok" }, cur.publishedPrice > 0 ? `已分享 · ${cur.publishedPrice} 积分解锁` : "已公开分享") : null,
              cur.promptInvalid ? el("span", { class: "badge badge-warn", title: cur.promptInvalidReason || "该条提示词无效，请修改后再分享" }, "⚠ 无效提示词") : null,
              cur.sourceAuthor ? el("span", { class: "muted" }, `来源：${cur.sourceAuthor}`) : null
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              dataset: { role: "insp-edit-btn" },
              onClick: () => {
                isEditing = true;
                focusField = "prompt";
                renderModal();
              },
            }, "✎ 编辑"),
            cur.sourceUrl ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(cur.sourceUrl) }, "原帖 ↗") : null
          )
        ),
        organizeBar,
        cur.notes ? el("div", { class: "insp-detail-notes" },
          el("span", { class: "muted", style: { fontSize: "12px" } }, `💡 心得：${cur.notes}`)
        ) : null,
        el("div", { class: "insp-prompt-box" },
          el("div", { class: "row", style: { justifyContent: "space-between", marginBottom: "6px", flexWrap: "wrap", gap: "6px" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "12.5px" } }, "提示词内容"),
              topoBadgeText
                ? el("span", { class: "badge badge-accent", title: activeTopology?.divider ? `分隔样式：${activeTopology.divider}` : undefined }, `📐 ${topoBadgeText}`)
                : null
            ),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              orgBtn,
              reverseBtn,
              templateBtn,
              langBtn,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => toast((await copyText(promptDisplay.textContent)) ? (showTemplate ? "已复制带【可替换位】模板" : "提示词已复制") : "复制失败"),
              }, "📋 复制")
            )
          ),
          promptDisplay
        ),
        slotsEl,
        el("div", { class: "insp-remix-actions col" },
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            el("button", {
              type: "button",
              class: "btn btn-accent-soft",
              style: { flex: "1 1 140px" },
              title: (cur.remixImages?.length || cur.imagePath)
                ? "送入「灵感复刻」进行仅换画风、纯词复刻、借风重做、提炼画风/构图或提取角色资产"
                : "基于当前文字灵感直接进入生图台规划小红书多图套图",
              onClick: () => {
                const refs = cur.remixImages?.length ? cur.remixImages : (cur.imagePath ? [cur.imagePath] : []);
                closeModal();
                if (refs.length) {
                  ctx.go("remix", { note: { refs, title: cur.title || "", text: cur.rawText || cur.prompt || "" } });
                } else {
                  ctx.go("create", {
                    xhsSuite: true,
                    theme: String(cur.rawText || cur.prompt || cur.title || "").trim(),
                  });
                }
              },
            }, (cur.remixImages?.length || cur.imagePath) ? "✦ 送入灵感复刻" : "📕 转为小红书套图")
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              const finalPrompt = promptDisplay.textContent;
              const looksStructuredReverse = /宫格|独立画格|版式铁律|【第\s*1\s*格|\[Panel\s*1/i.test(finalPrompt);
              const forceDirect = Boolean(lastReverseMeta?.fromReverse || isMultiPanelTopo || showTemplate || looksStructuredReverse);
              const hasSkill = !forceDirect && Boolean(cur.recipe?.styleIds?.length || cur.recipe?.layoutId);
              const effRatio = activeTopology?.aspectRatio || lastReverseMeta?.ratio || cur.recipe?.ratio || "";
              closeModal();
              ctx.go("create", {
                directPrompt: !hasSkill,
                ...(effRatio ? { ratio: effRatio } : {}),
                forkOf: hasSkill ? (cur.workId || "") : "",
                forkTitle: cur.title || "",
                style: hasSkill ? (cur.recipe?.styleIds?.[0] || cur.suggestedStyle || "") : "",
                recipe: hasSkill ? (cur.recipe || (cur.suggestedStyle ? { styleIds: [cur.suggestedStyle] } : {})) : undefined,
                theme: finalPrompt,
              });
            },
          }, "✨ 一键带入生图工作台做同款"),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            syncOneOnlineBtn,
            canPublishToPlaza ? el("button", {
              type: "button",
              class: "btn btn-accent-soft",
              style: { flex: "1" },
              onClick: () => openShareInspirationModal(cur, ctx, (res) => {
                if (res?.item) cur = res.item;
                onChanged?.();
                renderModal();
              }),
            }, cur.publishedId ? "⚙ 更新定价/详情" : "☁ 分享到社区赚积分") : null
          )
        )
      );
    }

    const body = el("div", { class: "insp-modal-layout" }, mediaBox, rightCol);

    const hasAnyImg = Boolean(cur.imagePath || cur.imageUrl);
    const deleteBtn = el("button", {
      type: "button",
      class: "btn btn-danger",
      style: { marginRight: "auto" },
      onClick: async () => {
        try {
          await api("DELETE", `/api/inspirations/${encodeURIComponent(cur.id)}`);
          closeModal();
          pulseAnchor(null, "muted");
          onChanged?.();
        } catch (e) { toast(e.message); }
      },
    }, "删除");
    const footerBtns = isEditing
      ? [deleteBtn, ...(rightCol._editFooterBtns || [])]
      : [
          deleteBtn,
          hasAnyImg ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openStyleEditorModal({
              image: cur.imagePath || "",
              remoteImageUrl: cur.imageUrl || "",
              prompt: String(cur.promptZh || cur.prompt || cur.rawText || "").trim(),
            }, null, { stacked: true }),
          }, "🎨 提取画风") : null,
          hasAnyImg ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openLayoutEditorModal({
              image: cur.imagePath || "",
              remoteImageUrl: cur.imageUrl || "",
              prompt: String(cur.promptZh || cur.prompt || cur.rawText || "").trim(),
            }, null, { stacked: true }),
          }, "📐 提取图型") : null,
          cur.publishedUrl ? el("button", { type: "button", class: "btn", onClick: () => openURL(cur.publishedUrl) }, "查看社区页 ↗") : null,
          el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
        ].filter(Boolean);
    showModal(isEditing ? "编辑灵感" : "灵感详情", body, footerBtns);

    if (isEditing && editFocusEl) {
      requestAnimationFrame(() => editFocusEl?.focus?.());
    }
  };

  renderModal();
}

function createSvgEl(svgMarkup) {
  const wrap = document.createElement("span");
  wrap.className = "insp-btn-icon";
  wrap.setAttribute("aria-hidden", "true");
  wrap.innerHTML = svgMarkup;
  return wrap;
}

const SEARCH_ICON_SVG = '<svg viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="9" r="5.5"/><path d="m13.5 13.5 3.5 3.5"/></svg>';
const TAG_ICON_SVG = '<svg viewBox="0 0 20 20" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 9.8V4.5a1 1 0 0 1 1-1h5.3a1 1 0 0 1 .7.3l6.2 6.2a1 1 0 0 1 0 1.4l-5.3 5.3a1 1 0 0 1-1.4 0L3.8 10.5a1 1 0 0 1-.3-.7Z"/><circle cx="7.2" cy="7.2" r="1" fill="currentColor" stroke="none"/></svg>';
const BATCH_SHARE_ICON_SVG = '<svg viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="10" height="10" rx="2.2"/><path d="m6 9 1.8 1.8L10.8 7.6"/><path d="M7.5 16.5h7.3a2.2 2.2 0 0 0 2.2-2.2V7"/></svg>';
const CLOSE_BATCH_ICON_SVG = '<svg viewBox="0 0 20 20" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><path d="M5.5 5.5 14.5 14.5M14.5 5.5 5.5 14.5"/></svg>';

async function renderVaultTab(stage, ctx, onMeta, initialRes = null) {
  const searchIn = el("input", {
    class: "insp-search-input",
    type: "search",
    value: viewState.q,
    placeholder: "搜标题、提示词、作者、标签…",
    "aria-label": "搜索个人灵感库",
  });
  const searchWrap = el("div", { class: "insp-search-box" },
    createSvgEl(SEARCH_ICON_SVG),
    searchIn
  );

  // Fine-grained tag picker popover (keeps main view clean even with hundreds of tags #95)
  const tagTriggerLabel = el("span", { class: "insp-tag-trigger-label" }, "标签");
  const tagTriggerCount = el("span", { class: "insp-tag-trigger-count" }, "0");
  const tagTriggerBtn = el("button", {
    type: "button",
    class: "btn btn-sm insp-tag-trigger hidden",
    dataset: { role: "tag-popover-trigger" },
    "aria-expanded": "false",
    "aria-haspopup": "dialog",
  },
    createSvgEl(TAG_ICON_SVG),
    tagTriggerLabel,
    tagTriggerCount,
    el("span", { class: "insp-tag-caret", "aria-hidden": "true" }, "▾")
  );

  const tagSearchIn = el("input", {
    class: "input insp-tag-popover-search",
    type: "search",
    placeholder: "筛选具体标签…",
    "aria-label": "筛选具体标签",
  });
  const tagListWrap = el("div", { class: "insp-tag-popover-list" });
  const tagPopover = el("div", {
    class: "insp-tag-popover hidden",
    role: "dialog",
    "aria-label": "按多维标签筛选",
    dataset: { role: "tag-popover" },
  },
    el("div", { class: "insp-tag-popover-head" },
      el("strong", null, "全部标签（可多选）"),
      el("span", { class: "muted", dataset: { role: "tag-popover-total" } }, "")
    ),
    tagSearchIn,
    tagListWrap
  );
  const tagPickerWrap = el("div", { class: "insp-tag-picker" }, tagTriggerBtn, tagPopover);

  let allFineTags = [];
  let folderItems = [];
  let totalVaultCount = 0;
  let tagPopoverOpen = false;

  const hasSelectedTag = (tag) => viewState.tags.some((t) => t.toLowerCase() === String(tag).toLowerCase());
  const toggleSelectedTag = (tag) => {
    viewState.vaultWindowStart = 0;
    if (hasSelectedTag(tag)) {
      viewState.tags = viewState.tags.filter((t) => t.toLowerCase() !== String(tag).toLowerCase());
    } else {
      viewState.tags = [...viewState.tags, tag];
    }
  };

  const setTagPopoverOpen = (open) => {
    tagPopoverOpen = Boolean(open);
    tagPopover.classList.toggle("hidden", !tagPopoverOpen);
    tagTriggerBtn.setAttribute("aria-expanded", tagPopoverOpen ? "true" : "false");
    tagTriggerBtn.classList.toggle("is-open", tagPopoverOpen);
    if (tagPopoverOpen) {
      tagSearchIn.value = "";
      renderFineTagList("");
      setTimeout(() => tagSearchIn.focus(), 10);
    }
  };

  const renderFineTagList = (filterText) => {
    clear(tagListWrap);
    const needle = String(filterText || "").trim().toLowerCase();
    // Ensure currently selected tags remain visible in the list so they can always be toggled off
    const mergedTags = [...allFineTags];
    const seenKeys = new Set(mergedTags.map((x) => x.tag.toLowerCase()));
    viewState.tags.forEach((t) => {
      if (!seenKeys.has(t.toLowerCase())) {
        mergedTags.unshift({ tag: t, count: 0 });
        seenKeys.add(t.toLowerCase());
      }
    });
    const matched = needle
      ? mergedTags.filter(({ tag }) => tag.toLowerCase().includes(needle))
      : mergedTags;

    if (viewState.tags.length > 0) {
      tagListWrap.appendChild(el("button", {
        type: "button",
        class: "insp-tag-chip is-clear",
        onClick: () => {
          viewState.tags = [];
          renderFineTagList(tagSearchIn.value);
          loadVault();
        },
      }, `✕ 清除全部已选标签 (${viewState.tags.length})`));
    }

    if (!matched.length) {
      tagListWrap.appendChild(el("div", { class: "muted", style: { padding: "12px 4px", textAlign: "center", width: "100%" } }, "没有匹配的标签"));
      return;
    }

    matched.forEach(({ tag, count }) => {
      const active = hasSelectedTag(tag);
      tagListWrap.appendChild(el("button", {
        type: "button",
        class: "insp-tag-chip" + (active ? " is-active" : ""),
        dataset: { tag },
        onClick: () => {
          toggleSelectedTag(tag);
          renderFineTagList(tagSearchIn.value);
          loadVault();
        },
      },
        el("span", null, `${active ? "✓ " : ""}#${tag}`),
        el("span", { class: "insp-tag-chip-cnt" }, String(count))
      ));
    });
  };

  tagTriggerBtn.addEventListener("click", (e) => {
    e.stopPropagation();
    setTagPopoverOpen(!tagPopoverOpen);
  });
  tagPopover.addEventListener("click", (e) => e.stopPropagation());
  tagSearchIn.addEventListener("input", () => renderFineTagList(tagSearchIn.value));

  const onDocClick = (e) => {
    if (!stage.isConnected) {
      document.removeEventListener("click", onDocClick);
      document.removeEventListener("keydown", onDocKey);
      return;
    }
    if (tagPopoverOpen && !tagPickerWrap.contains(e.target)) {
      setTagPopoverOpen(false);
    }
  };
  const onDocKey = (e) => {
    if (!stage.isConnected) {
      document.removeEventListener("click", onDocClick);
      document.removeEventListener("keydown", onDocKey);
      return;
    }
    if (tagPopoverOpen && e.key === "Escape") {
      setTagPopoverOpen(false);
      tagTriggerBtn.focus();
    }
  };
  document.addEventListener("click", onDocClick);
  document.addEventListener("keydown", onDocKey);

  // Batch Manage button (supports both Batch Move Folder & Batch Share #89, #99)
  const batchIconSlot = createSvgEl(BATCH_SHARE_ICON_SVG);
  const batchLabelEl = el("span", { class: "insp-batch-toggle-label" }, "批量管理");
  const batchBadgeEl = el("span", { class: "insp-batch-toggle-badge hidden" }, "");
  const batchToggleBtn = el("button", {
    type: "button",
    class: "btn btn-sm insp-batch-toggle",
    dataset: { role: "batch-toggle" },
    onClick: () => {
      if (!currentItems.length && !viewState.batchMode) {
        toast("当前视图没有可操作的灵感条目");
        return;
      }
      viewState.batchMode = !viewState.batchMode;
      if (!viewState.batchMode) {
        viewState.selectedIds.clear();
      }
      renderVaultGrid(currentItems);
    },
  }, batchIconSlot, batchLabelEl, batchBadgeEl);

  const folderBar = el("div", { class: "insp-category-bar", role: "tablist", "aria-label": "灵感自定义分组", dataset: { role: "folder-bar" } });
  const activeTagsBar = el("div", { class: "row insp-active-tags-bar hidden", dataset: { role: "active-tags-bar" } });
  const batchBar = el("div", { class: "card insp-batch-bar hidden", dataset: { role: "batch-bar" } });
  const gridWrap = el("div");

  let currentItems = [];
  let currentPageItems = [];
  let latestRes = { clipToken: "", clipEndpoint: "", folders: [] };
  const cardRefs = new Map();

  let debounce = null;
  searchIn.addEventListener("input", () => {
    clearTimeout(debounce);
    debounce = setTimeout(() => {
      viewState.q = searchIn.value.trim();
      viewState.vaultWindowStart = 0;
      loadVault();
    }, 180);
  });

  let totalVaultFavCount = 0;
  const favFilterBtn = el("button", {
    type: "button",
    class: "btn btn-sm insp-vault-fav-filter" + (viewState.onlyFavorited ? " is-active" : ""),
    "aria-pressed": viewState.onlyFavorited ? "true" : "false",
    dataset: { role: "vault-fav-filter" },
    onClick: () => {
      viewState.onlyFavorited = !viewState.onlyFavorited;
      viewState.vaultWindowStart = 0;
      syncFavFilterUI();
      loadVault();
    },
  }, "♥ 已收藏");
  const syncFavFilterUI = () => {
    favFilterBtn.classList.toggle("is-active", Boolean(viewState.onlyFavorited));
    favFilterBtn.setAttribute("aria-pressed", viewState.onlyFavorited ? "true" : "false");
    favFilterBtn.textContent = totalVaultFavCount > 0 ? `♥ 已收藏 (${totalVaultFavCount})` : "♥ 已收藏";
  };

  stage.appendChild(el("div", { class: "row insp-vault-toolbar" },
    searchWrap,
    el("div", { class: "row insp-toolbar-actions" },
      favFilterBtn,
      tagPickerWrap,
      batchToggleBtn
    )
  ));
  stage.appendChild(folderBar);
  stage.appendChild(activeTagsBar);
  stage.appendChild(batchBar);
  stage.appendChild(gridWrap);

  const syncBatchUI = () => {
    const visibleIdSet = new Set(currentItems.map((it) => it.id));
    for (const id of Array.from(viewState.selectedIds)) {
      if (!visibleIdSet.has(id)) viewState.selectedIds.delete(id);
    }

    const eligibleItems = currentItems.filter((it) => getShareEligibility(it).ok);
    const unpubEligible = eligibleItems.filter((it) => !it.publishedId);
    const selectedItems = currentItems.filter((it) => viewState.selectedIds.has(it.id));
    const selectedShareEligible = selectedItems.filter((it) => getShareEligibility(it).ok);

    const active = viewState.batchMode && currentItems.length > 0;
    batchToggleBtn.classList.toggle("is-active", active);
    batchToggleBtn.setAttribute("aria-pressed", active ? "true" : "false");
    batchIconSlot.innerHTML = active ? CLOSE_BATCH_ICON_SVG : BATCH_SHARE_ICON_SVG;
    batchLabelEl.textContent = active ? "退出批量" : "批量管理";
    if (!active && unpubEligible.length > 0) {
      batchBadgeEl.textContent = `${unpubEligible.length} 待分享`;
      batchBadgeEl.classList.remove("hidden");
    } else {
      batchBadgeEl.textContent = "";
      batchBadgeEl.classList.add("hidden");
    }
    batchToggleBtn.disabled = !currentItems.length && !viewState.batchMode;

    cardRefs.forEach((ref, id) => {
      const checked = active && viewState.selectedIds.has(id);
      ref.card.classList.toggle("is-selected", checked);
      if (ref.checkBtn) {
        ref.checkBtn.classList.toggle("is-checked", checked);
        ref.checkBtn.setAttribute("aria-checked", checked ? "true" : "false");
        ref.checkBtn.textContent = checked ? "✓" : "";
      }
      if (ref.footHint) {
        if (checked) {
          ref.footHint.textContent = ref.elig.ok ? "✓ 已选中" : "✓ 已选中（仅移入分组）";
        } else {
          ref.footHint.textContent = ref.elig.ok
            ? (ref.elig.published ? "点击选中（移分组/更新分享）" : "点击卡片选中")
            : `点击选中（移入分组 · ${ref.elig.reason}）`;
        }
      }
    });

    if (!active) {
      batchBar.classList.add("hidden");
      clear(batchBar);
      return;
    }

    const selectedCount = selectedItems.length;
    const shareCount = selectedShareEligible.length;
    batchBar.classList.remove("hidden");
    clear(batchBar);
    batchBar.appendChild(el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center" } },
      el("span", { class: "badge badge-accent" }, "批量管理模式"),
      el("strong", { style: { fontSize: "13px" }, dataset: { role: "batch-count" } }, `已选 ${selectedCount} 项`),
      el("span", { class: "muted", style: { fontSize: "12px" } }, `共 ${currentItems.length} 项 · 其中可分享 ${eligibleItems.length} 项（未分享 ${unpubEligible.length} 项）`)
    ));

    const openBatchShareModal = () => {
      if (!selectedShareEligible.length) {
        toast("所选条目中没有可分享的图片+提示词灵感");
        return;
      }
      openBatchShareInspirationsModal(selectedShareEligible, ctx, {
        onStart: () => {
          viewState.batchPublishing = true;
        },
        onFinished: ({ succeededIds }) => {
          for (const sid of succeededIds || []) {
            viewState.selectedIds.delete(sid);
          }
        },
        onClose: ({ anySucceeded, failedIds }) => {
          viewState.batchPublishing = false;
          const shouldRefresh = anySucceeded || viewState.pendingRefresh;
          viewState.pendingRefresh = false;
          if (anySucceeded && (!failedIds || failedIds.length === 0)) {
            viewState.batchMode = false;
            viewState.selectedIds.clear();
          }
          if (shouldRefresh) {
            loadVault();
          } else {
            syncBatchUI();
          }
        },
      });
    };

    const openBatchMoveModal = () => {
      if (!selectedCount) {
        toast("请先勾选要移入分组的灵感");
        return;
      }
      openBatchMoveFolderModal(
        selectedItems.map((it) => it.id),
        folderItems,
        () => {
          viewState.batchMode = false;
          viewState.selectedIds.clear();
          loadVault();
        }
      );
    };

    const openBatchDeleteModal = () => {
      if (!selectedCount) {
        toast("请先勾选要删除的灵感");
        return;
      }
      const ids = selectedItems.map((it) => it.id);
      const confirmBtn = el("button", {
        type: "button",
        class: "btn btn-danger",
        dataset: { role: "batch-delete-confirm" },
        onClick: async () => {
          confirmBtn.disabled = true;
          confirmBtn.textContent = "删除中…";
          try {
            const res = await api("POST", "/api/inspirations/batch-delete", { ids });
            const n = Number(res?.deleted ?? ids.length);
            closeModal();
            ids.forEach((id) => viewState.selectedIds.delete(id));
            if (selectedCount >= currentItems.length) {
              viewState.batchMode = false;
            }
            pulseAnchor(null, "muted");
            await loadVault();
          } catch (e) {
            confirmBtn.disabled = false;
            confirmBtn.textContent = `确认删除 (${ids.length})`;
            toast(e?.message || "批量删除失败");
          }
        },
      }, `确认删除 (${ids.length})`);
      showModal("批量删除灵感", el("div", { class: "col", style: { gap: "10px" } },
        el("p", { style: { margin: 0, lineHeight: "1.6" } },
          `确定要从本地灵感库彻底删除已选中的 `,
          el("strong", null, `${ids.length}`),
          ` 条灵感吗？此操作不可撤销。`
        ),
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
          "说明：仅删除本地灵感库记录与缓存图，不会删除作品目录原图，也不影响已分享到社区的灵感。"
        )
      ), [
        el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
        confirmBtn,
      ]);
    };

    batchBar.appendChild(el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "batch-select-unpublished" },
        disabled: unpubEligible.length === 0,
        onClick: () => {
          viewState.selectedIds.clear();
          unpubEligible.forEach((it) => viewState.selectedIds.add(it.id));
          syncBatchUI();
        },
      }, `全选未分享 (${unpubEligible.length})`),
      currentPageItems.length > 0 && currentPageItems.length < currentItems.length ? el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "batch-select-page" },
        onClick: () => {
          currentPageItems.forEach((it) => viewState.selectedIds.add(it.id));
          syncBatchUI();
        },
      }, `全选本页 (${currentPageItems.length})`) : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "batch-select-all" },
        disabled: currentItems.length === 0,
        onClick: () => {
          currentItems.forEach((it) => viewState.selectedIds.add(it.id));
          syncBatchUI();
        },
      }, `全选当前 (${currentItems.length})`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "batch-clear" },
        disabled: selectedCount === 0,
        onClick: () => {
          viewState.selectedIds.clear();
          syncBatchUI();
        },
      }, "取消全选"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        dataset: { role: "batch-move-folder" },
        disabled: selectedCount === 0,
        onClick: openBatchMoveModal,
      }, `移入分组 (${selectedCount})`),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        dataset: { role: "batch-delete" },
        disabled: selectedCount === 0,
        onClick: openBatchDeleteModal,
      }, `🗑 批量删除 (${selectedCount})`),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        dataset: { role: "batch-share-submit" },
        disabled: shareCount === 0,
        onClick: openBatchShareModal,
      }, `☁ 批量分享 (${shareCount})`)
    ));
  };

  let vaultObserver = null;
  let vaultGridEl = null;
  let vaultFooterEl = null;
  let vaultSentinelEl = null;
  let vaultLoadedInWindow = 0;

  function renderVaultGrid(items) {
    vaultObserver?.disconnect();
    vaultObserver = null;
    currentItems = Array.isArray(items) ? items : [];
    viewState.vaultWindowStart = 0;
    const firstBatch = currentItems.slice(0, INSP_BATCH_SIZE);
    currentPageItems = [...firstBatch];
    vaultLoadedInWindow = firstBatch.length;
    cardRefs.clear();
    clear(gridWrap);

    if (!currentItems.length) {
      currentPageItems = [];
      if (viewState.batchMode) {
        viewState.batchMode = false;
        viewState.selectedIds.clear();
      }
      syncBatchUI();

      // Contextual empty state: distinguish filtered/empty-folder vs truly empty vault (#99)
      if (totalVaultCount > 0) {
        const inNamedFolder = viewState.folder && viewState.folder !== UNGROUPED_FOLDER && !viewState.q && viewState.tags.length === 0;
        const inUngrouped = viewState.folder === UNGROUPED_FOLDER && !viewState.q && viewState.tags.length === 0;
        gridWrap.appendChild(el("div", { class: "card col insp-empty" },
          el("h3", { style: { margin: 0 } },
            inNamedFolder
              ? `分组「${viewState.folder}」里还没有灵感`
              : (inUngrouped ? "✨ 所有灵感都已归入自定义分组" : "没有符合当前筛选条件的灵感")
          ),
          el("p", { class: "muted", style: { margin: "4px 0 8px", maxWidth: "500px" } },
            inNamedFolder
              ? "你可以直接在这里收集新灵感，或切换到「全部」后用「批量管理 → 移入分组」把已有灵感整理进来。"
              : "试试清除部分标签或切换其他分组查看。"
          ),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
            inNamedFolder ? el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: () => openCreateInspirationModal(ctx, loadVault, {
                clipToken: latestRes.clipToken,
                clipEndpoint: latestRes.clipEndpoint,
                clipExtensionDir: latestRes.clipExtensionDir,
                clipExtensionExists: latestRes.clipExtensionExists,
                folders: latestRes.folders || [],
                defaultFolder: viewState.folder,
              }),
            }, `＋ 收集灵感并放入「${viewState.folder}」`) : null,
            el("button", {
              type: "button",
              class: "btn",
              onClick: () => {
                viewState.folder = "";
                viewState.tags = [];
                viewState.q = "";
                searchIn.value = "";
                loadVault();
              },
            }, "查看全部灵感")
          )
        ));
        return;
      }

      gridWrap.appendChild(el("div", { class: "card col insp-empty" },
        el("h3", { style: { margin: 0 } }, "💡 你的个人灵感库还是空的"),
        el("p", { class: "muted", style: { margin: "4px 0 8px", maxWidth: "520px" } },
          "无论是在 X (Twitter) 刷到的神级提示词、在画廊看到的惊艳作品，还是你自己刚画出的得意之作，都可以一键收进这里；用 AI 自动剥离废话、提炼变量，再分享到社区赚积分！"
        ),
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => openCreateInspirationModal(ctx, loadVault, {
              clipToken: latestRes.clipToken,
              clipEndpoint: latestRes.clipEndpoint,
              clipExtensionDir: latestRes.clipExtensionDir,
              clipExtensionExists: latestRes.clipExtensionExists,
              folders: latestRes.folders || [],
            }),
          }, "＋ 粘贴第一条灵感 / 推文"),
          el("button", {
            type: "button",
            class: "btn",
            onClick: () => ctx.go("inspirations", { tab: "packs" }),
          }, "📚 探索提示词扩展库 →"),
          el("button", {
            type: "button",
            class: "btn",
            onClick: () => openClipperSetupModal({
              clipToken: latestRes.clipToken,
              clipEndpoint: latestRes.clipEndpoint,
              clipExtensionDir: latestRes.clipExtensionDir,
              clipExtensionExists: latestRes.clipExtensionExists,
            }),
          }, "🧩 配置 Chrome 灵感捕手"),
          el("button", {
            type: "button",
            class: "btn",
            onClick: () => ctx.go("inspirations", { tab: "plaza" }),
          }, "去社区灵感广场逛逛 →")
        )
      ));
      return;
    }

    const inBatch = viewState.batchMode;
    const buildVaultCardEl = (item) => {
      const imgSrc = item.imagePath ? localImg(item.imagePath, 480) : (item.imageUrl ? remoteThumb(item.imageUrl, 480) : "");
      const excerpt = (item.promptZh || item.prompt || "").replace(/\s+/g, " ").trim().slice(0, 88) || "暂无提示词";
      const elig = getShareEligibility(item);
      const selected = inBatch && viewState.selectedIds.has(item.id);

      const toggleSelect = () => {
        if (viewState.selectedIds.has(item.id)) {
          viewState.selectedIds.delete(item.id);
        } else {
          viewState.selectedIds.add(item.id);
        }
        syncBatchUI();
      };

      let checkBtn = null;
      let cornerOverlay = null;
      if (inBatch) {
        checkBtn = el("button", {
          type: "button",
          role: "checkbox",
          "aria-checked": selected ? "true" : "false",
          "aria-label": `选择 ${item.title || "灵感"}`,
          class: "insp-batch-check" + (selected ? " is-checked" : ""),
          onClick: (e) => {
            e.stopPropagation();
            toggleSelect();
          },
        }, selected ? "✓" : "");
        cornerOverlay = elig.ok
          ? checkBtn
          : el("div", { class: "insp-batch-corner-group" },
              checkBtn,
              el("span", { class: "insp-batch-ineligible-tag insp-batch-inline-note" }, `不可分享 · ${elig.reason}`)
            );
      }

      let footHint = null;
      const footerEl = inBatch
        ? el("footer", { class: "insp-card-foot insp-card-foot-batch" },
            (footHint = el("span", { class: "muted", style: { fontSize: "11.5px", flex: "1" } },
              selected
                ? (elig.ok ? "✓ 已选中" : "✓ 已选中（仅移入分组）")
                : (elig.ok
                    ? (elig.published ? "点击选中（移分组/更新分享）" : "点击卡片选中")
                    : `点击选中（移入分组 · ${elig.reason}）`)
            )),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { flex: "0 0 auto" },
              onClick: (e) => {
                e.stopPropagation();
                openLocalInspirationDetail(item, ctx, loadVault, latestRes.folders || []);
              },
            }, "详情")
          )
        : el("footer", { class: "insp-card-foot" },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                const rawPromptText = String(item.prompt || item.promptZh || item.rawText || item.title || "").trim();
                const looksStructuredReverse = /宫格|独立画格|版式铁律|【第\s*1\s*格|\[Panel\s*1/i.test(rawPromptText) || Number(item.topology?.panelCount || 0) >= 2;
                const hasSkill = !looksStructuredReverse && Boolean(item.recipe?.styleIds?.length || item.recipe?.layoutId);
                const effRatio = item.topology?.aspectRatio || item.recipe?.ratio || "";
                let remixRefs = [];
                let remixRefMeta = [];
                if (Array.isArray(item.refSpecs) && item.refSpecs.length) {
                  const localOnly = item.refSpecs.filter((rf) => rf && rf.localPath);
                  if (localOnly.length === item.refSpecs.length) {
                    remixRefs = localOnly.map((rf) => rf.localPath);
                    remixRefMeta = localOnly;
                  } else {
                    try {
                      const mat = await api("POST", "/api/inspirations/materialize-refs", { refSpecs: item.refSpecs });
                      remixRefs = mat?.paths || [];
                      remixRefMeta = mat?.refs || [];
                    } catch {}
                  }
                }
                ctx.go("create", {
                  directPrompt: !hasSkill,
                  ...(effRatio ? { ratio: effRatio } : {}),
                  forkOf: hasSkill ? (item.workId || "") : "",
                  forkTitle: item.title || "",
                  style: hasSkill ? (item.recipe?.styleIds?.[0] || item.suggestedStyle || "") : "",
                  recipe: hasSkill ? (item.recipe || (item.suggestedStyle ? { styleIds: [item.suggestedStyle] } : {})) : undefined,
                  theme: rawPromptText,
                  ...(remixRefs.length ? { refs: remixRefs, refMeta: remixRefMeta } : {}),
                });
              },
            }, "✨ 做同款"),
            item.runPublishedWorkId || item.runIsSkill
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: !item.runPublishedUrl,
                  title: item.runPublishedWorkId ? "该图已作为社区作品上架，同一张图不可重复发布到灵感库" : "手绘配方作品请前往画廊发布为社区作品",
                  onClick: () => {
                    if (item.runPublishedUrl) openURL(item.runPublishedUrl);
                    else toast("手绘配方作品请前往画廊发布为「社区作品」");
                  },
                }, item.runPublishedWorkId ? "已在作品上架 ↗" : "请去画廊发布")
              : el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => openShareInspirationModal(item, ctx, loadVault),
                }, item.publishedId ? "已分享" : "☁ 分享赚积分")
          );

      let vaultSocialBar = null;
      if (!inBatch) {
        let localLiked = Boolean(item.liked);
        let localFav = Boolean(item.favorite);
        const likeBtn = el("button", {
          type: "button",
          class: "insp-social-btn" + (localLiked ? " is-active" : ""),
          dataset: { role: "vault-like", id: item.id },
          "aria-pressed": localLiked ? "true" : "false",
          title: localLiked ? "取消点赞" : "点赞这条灵感",
        }, localLiked ? "👍 已赞" : "👍 赞");
        const favBtn = el("button", {
          type: "button",
          class: "insp-social-btn" + (localFav ? " is-active" : ""),
          dataset: { role: "vault-fav", id: item.id },
          "aria-pressed": localFav ? "true" : "false",
          title: localFav ? "取消收藏" : "收藏这条灵感",
        }, localFav ? "♥ 已收藏" : "♡ 收藏");

        const syncLocalSocialBtns = () => {
          likeBtn.classList.toggle("is-active", localLiked);
          likeBtn.setAttribute("aria-pressed", localLiked ? "true" : "false");
          likeBtn.title = localLiked ? "取消点赞" : "点赞这条灵感";
          likeBtn.textContent = localLiked ? "👍 已赞" : "👍 赞";
          favBtn.classList.toggle("is-active", localFav);
          favBtn.setAttribute("aria-pressed", localFav ? "true" : "false");
          favBtn.title = localFav ? "取消收藏" : "收藏这条灵感";
          favBtn.textContent = localFav ? "♥ 已收藏" : "♡ 收藏";
        };

        likeBtn.addEventListener("click", async (e) => {
          e.stopPropagation();
          if (likeBtn.disabled) return;
          const prev = localLiked;
          localLiked = !prev;
          item.liked = localLiked;
          syncLocalSocialBtns();
          likeBtn.disabled = true;
          try {
            await api("PATCH", `/api/inspirations/${encodeURIComponent(item.id)}`, { liked: localLiked });
          } catch (err) {
            localLiked = prev;
            item.liked = prev;
            syncLocalSocialBtns();
            toast(err?.message || "点赞操作失败");
          } finally {
            likeBtn.disabled = false;
          }
        });

        favBtn.addEventListener("click", async (e) => {
          e.stopPropagation();
          if (favBtn.disabled) return;
          const prev = localFav;
          localFav = !prev;
          item.favorite = localFav;
          totalVaultFavCount = Math.max(0, totalVaultFavCount + (localFav ? 1 : -1));
          syncLocalSocialBtns();
          syncFavFilterUI();
          favBtn.disabled = true;
          try {
            await api("PATCH", `/api/inspirations/${encodeURIComponent(item.id)}`, { favorite: localFav });
            if (localFav) inkFeedback("已收藏", { icon: "heart", tone: "seal" });
            else pulseAnchor(null, "muted");
            if (viewState.onlyFavorited && !localFav) {
              loadVault();
            }
          } catch (err) {
            localFav = prev;
            item.favorite = prev;
            totalVaultFavCount = Math.max(0, totalVaultFavCount + (prev ? 1 : -1));
            syncLocalSocialBtns();
            syncFavFilterUI();
            toast(err?.message || "收藏操作失败");
          } finally {
            favBtn.disabled = false;
          }
        });

        vaultSocialBar = el("div", { class: "insp-social-bar" },
          el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 } },
            item.sourceAuthor ? `出处 ${item.sourceAuthor}` : (SOURCE_LABELS[item.source] || "本地灵感")
          ),
          el("div", { class: "insp-social-actions" }, likeBtn, favBtn)
        );
      }

      const cardEl = el("article", {
        class: "style-card insp-card"
          + (inBatch ? " is-batch" : "")
          + (selected ? " is-selected" : ""),
        dataset: { id: item.id },
      },
        cornerOverlay,
        el("div", {
          class: "insp-card-click",
          onClick: () => {
            if (inBatch) {
              toggleSelect();
            } else {
              openLocalInspirationDetail(item, ctx, loadVault, latestRes.folders || []);
            }
          },
        },
          imgSrc
            ? (() => {
                const thumb = el("img", {
                  class: "style-thumb",
                  src: imgSrc,
                  alt: item.title || "",
                  loading: "lazy",
                  decoding: "async",
                  referrerpolicy: imgSrc.startsWith("http") ? "no-referrer" : undefined,
                });
                thumb.addEventListener("error", () => {
                  thumb.replaceWith(el("div", { class: "insp-text-cover" }, "🖼 图片暂不可用 · 点进详情重试"));
                }, { once: true });
                return thumb;
              })()
            : el("div", { class: "insp-text-cover" }, excerpt || item.title),
          el("div", { class: "style-body" },
            el("div", { class: "row", style: { justifyContent: "space-between", gap: "4px", flexWrap: "wrap" } },
              el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
                item.folder
                  ? el("span", { class: "badge insp-card-folder-badge", title: `分组：${item.folder}` }, item.folder)
                  : el("span", { class: "badge" }, SOURCE_LABELS[item.source] || item.source || "灵感")
              ),
              item.promptInvalid
                ? el("span", { class: "badge badge-warn", title: item.promptInvalidReason || "该条提示词无效，暂不可发布到社区" }, "⚠ 无效提示词")
                : (item.publishedId
                    ? el("span", { class: "badge badge-ok" }, item.publishedPrice > 0 ? `🔒 ${item.publishedPrice} 积分` : "已分享")
                    : (item.aiOrganized ? el("span", { class: "badge badge-accent" }, "✨ 已整理") : null))
            ),
            el("div", { class: "style-name", title: item.title }, item.title || "未命名灵感"),
            imgSrc && excerpt ? el("p", { class: "style-traits insp-excerpt" }, excerpt) : null,
            (item.tags || []).length
              ? el("div", { class: "row insp-card-tags" },
                  ...item.tags.slice(0, 3).map((t) => el("span", { class: "muted", style: { fontSize: "11px" } }, `#${t}`))
                )
              : null
          )
        ),
        vaultSocialBar,
        footerEl
      );

      cardRefs.set(item.id, { card: cardEl, checkBtn, footHint, item, elig });
      return cardEl;
    };

    const renderVaultFooter = () => {
      if (!vaultFooterEl) return;
      clear(vaultFooterEl);
      vaultFooterEl.appendChild(buildInfiniteFeedFooter({
        loadedCount: vaultLoadedInWindow,
        total: currentItems.length,
        loadingMore: false,
        lastError: "",
        onLoadMore: loadNextVaultBatch,
      }));
    };

    const loadNextVaultBatch = () => {
      if (!vaultGridEl || !gridWrap.isConnected) return;
      if (vaultLoadedInWindow >= currentItems.length) {
        renderVaultFooter();
        return;
      }
      const nextItems = currentItems.slice(vaultLoadedInWindow, vaultLoadedInWindow + INSP_BATCH_SIZE);
      if (!nextItems.length) {
        renderVaultFooter();
        return;
      }
      vaultGridEl.append(...nextItems.map(buildVaultCardEl));
      currentPageItems.push(...nextItems);
      vaultLoadedInWindow += nextItems.length;
      renderVaultFooter();
      syncBatchUI();
    };

    vaultGridEl = masonry({ class: "insp-grid" + (inBatch ? " is-batch-mode" : "") }, firstBatch.map(buildVaultCardEl));
    vaultSentinelEl = el("div", { class: "pp-feed-sentinel", "aria-hidden": "true" });
    vaultFooterEl = el("div", { class: "pp-feed-footer" });
    gridWrap.append(vaultGridEl, vaultSentinelEl, vaultFooterEl);
    renderVaultFooter();
    vaultObserver = bindFeedSentinelObserver(vaultSentinelEl, gridWrap, loadNextVaultBatch);
    syncBatchUI();
  }

  let loadSeq = 0;

  function applyVaultResponse(res, { preserveScroll = false } = {}) {
    latestRes = res;
    onMeta?.({
      clipToken: res.clipToken || "",
      clipEndpoint: res.clipEndpoint || "",
      clipExtensionDir: res.clipExtensionDir || "",
      clipExtensionExists: res.clipExtensionExists,
      siteBase: res.siteBase || "",
      folders: Array.isArray(res.folders) ? res.folders : [],
    });

    allFineTags = Array.isArray(res.tags) ? res.tags : [];
    folderItems = Array.isArray(res.folderItems) ? res.folderItems : [];
    totalVaultCount = Number(res.totalCount ?? (res.items || []).length);
    totalVaultFavCount = Number(res.favoriteCount ?? 0);
    syncFavFilterUI();
    const ungroupedCount = Number(res.ungroupedCount ?? 0);

    // If active custom folder was deleted externally, reset to all
    if (viewState.folder && viewState.folder !== UNGROUPED_FOLDER && !folderItems.some((f) => f.name === viewState.folder)) {
      viewState.folder = "";
    }

    // Sync multi-select tag popover trigger
    tagTriggerBtn.classList.toggle("hidden", allFineTags.length === 0 && viewState.tags.length === 0);
    tagTriggerBtn.classList.toggle("is-filtered", viewState.tags.length > 0);
    if (viewState.tags.length === 0) {
      tagTriggerLabel.textContent = "标签";
      tagTriggerCount.textContent = String(allFineTags.length);
      tagTriggerCount.classList.remove("hidden");
    } else if (viewState.tags.length === 1) {
      tagTriggerLabel.textContent = `#${viewState.tags[0]}`;
      tagTriggerCount.classList.add("hidden");
    } else {
      tagTriggerLabel.textContent = `标签 · ${viewState.tags.length}`;
      tagTriggerCount.classList.add("hidden");
    }
    const popTotal = tagPopover.querySelector('[data-role="tag-popover-total"]');
    if (popTotal) popTotal.textContent = `共 ${allFineTags.length} 个`;
    if (tagPopoverOpen) renderFineTagList(tagSearchIn.value);

    // Render extensible user Custom Folder Strip (#99)
    clear(folderBar);
    const showFolderBar = totalVaultCount > 0 || folderItems.length > 0;
    folderBar.classList.toggle("hidden", !showFolderBar);
    if (showFolderBar) {
      const makeFolderPill = (folderKey, label, count, extraClass = "") => {
        const active = viewState.folder === folderKey;
        return el("button", {
          type: "button",
          role: "tab",
          "aria-selected": active ? "true" : "false",
          dataset: { folder: folderKey },
          class: "insp-cat-pill" + (active ? " is-active" : "") + (extraClass ? " " + extraClass : ""),
          onClick: () => {
            viewState.folder = folderKey;
            viewState.vaultWindowStart = 0;
            loadVault();
          },
        },
          el("span", null, label),
          typeof count === "number" && count > 0 ? el("span", { class: "insp-cat-count" }, String(count)) : null
        );
      };

      folderBar.appendChild(makeFolderPill("", "全部", totalVaultCount));
      folderItems.forEach(({ name, count }) => {
        folderBar.appendChild(makeFolderPill(name, name, count));
      });
      if (folderItems.length > 0 && ungroupedCount > 0) {
        folderBar.appendChild(makeFolderPill(UNGROUPED_FOLDER, "未分组", ungroupedCount));
      }

      folderBar.appendChild(el("button", {
        type: "button",
        class: "insp-cat-pill insp-folder-add-pill",
        dataset: { role: "folder-create-btn" },
        onClick: () => openCreateFolderModal(
          folderItems.map((f) => f.name),
          (createdName) => {
            if (createdName) viewState.folder = createdName;
            loadVault();
          }
        ),
      }, "＋ 新建分组"));

      if (folderItems.length > 0) {
        folderBar.appendChild(el("button", {
          type: "button",
          class: "insp-cat-pill insp-folder-mgr-pill",
          dataset: { role: "folder-manage-btn" },
          onClick: () => openManageFoldersModal(folderItems, () => loadVault()),
        }, "管理分组"));
      }
    }

    // Render active multi-tag chips bar when 1+ tags are selected
    clear(activeTagsBar);
    activeTagsBar.classList.toggle("hidden", viewState.tags.length === 0);
    if (viewState.tags.length > 0) {
      activeTagsBar.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "已选标签（交集）："));
      viewState.tags.forEach((t) => {
        activeTagsBar.appendChild(el("button", {
          type: "button",
          class: "insp-cat-pill is-tag-active",
          title: `移除 #${t}`,
          onClick: () => {
            toggleSelectedTag(t);
            loadVault();
          },
        }, `#${t} ✕`));
      });
      if (viewState.tags.length > 1) {
        activeTagsBar.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            viewState.tags = [];
            loadVault();
          },
        }, "清空标签"));
      }
    }

    const mainEl = preserveScroll ? document.getElementById("main") : null;
    const prevTop = mainEl ? mainEl.scrollTop : 0;
    renderVaultGrid(res.items || []);
    if (mainEl) mainEl.scrollTop = prevTop;
  }

  async function loadVault() {
    const mySeq = ++loadSeq;
    const qs = new URLSearchParams();
    if (viewState.q) qs.set("q", viewState.q);
    if (viewState.folder) qs.set("folder", viewState.folder);
    if (viewState.tags.length > 0) qs.set("tags", viewState.tags.join(","));
    if (viewState.onlyFavorited) qs.set("favorite", "1");
    const qsStr = qs.toString();
    const cacheKey = qsStr || "__all__";
    const apiUrl = qsStr ? `/api/inspirations?${qsStr}` : "/api/inspirations";

    const usePrefetched = Boolean(initialRes) && !qsStr;
    const prefetched = usePrefetched ? initialRes : null;
    initialRes = null;

    if (prefetched) {
      writeVaultCacheEntry(cacheKey, prefetched);
      applyVaultResponse(prefetched);
      return;
    }

    const cached = getCachedApi(apiUrl) || readVaultCacheEntry(cacheKey);
    const paintedSig = cached ? vaultPayloadSignature(cached) : "";
    if (cached) {
      applyVaultResponse(cached);
    }

    const res = await api("GET", apiUrl).catch(() => null);
    if (mySeq !== loadSeq) return;
    if (!res) {
      if (!cached) {
        applyVaultResponse({ items: [], tags: [], folderItems: [], folders: [], totalCount: 0, favoriteCount: 0, ungroupedCount: 0 });
      }
      return;
    }
    writeVaultCacheEntry(cacheKey, res);
    if (cached && vaultPayloadSignature(res) === paintedSig) {
      latestRes = res;
      onMeta?.({
        clipToken: res.clipToken || "",
        clipEndpoint: res.clipEndpoint || "",
        clipExtensionDir: res.clipExtensionDir || "",
        clipExtensionExists: res.clipExtensionExists,
        siteBase: res.siteBase || "",
        folders: Array.isArray(res.folders) ? res.folders : [],
      });
      return;
    }
    applyVaultResponse(res, { preserveScroll: Boolean(cached) });
  }

  await loadVault();
  return { reload: loadVault };
}

async function renderPlazaTab(stage, ctx) {
  const searchIn = el("input", {
    class: "input",
    type: "search",
    value: viewState.plazaQ,
    placeholder: "搜索社区灵感、提示词、标签…",
    style: { maxWidth: "280px" },
  });
  const pricePills = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  const filterTools = el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } });
  const gridWrap = el("div");

  const isPersonalScope = (sc) => sc === "mine" || sc === "unlocked" || sc === "favorited" || sc === "favorites" || sc === "collected";
  const plazaHiddenSet = new Set();
  let plazaHideNsfw = true;
  let plazaPrefBusy = false;
  let undoToastEl = null;
  let undoToastTimer = null;

  const dismissUndoToast = () => {
    if (undoToastTimer) {
      clearTimeout(undoToastTimer);
      undoToastTimer = null;
    }
    if (undoToastEl && undoToastEl.parentNode) {
      undoToastEl.parentNode.removeChild(undoToastEl);
    }
    undoToastEl = null;
  };

  const nsfwToggleBtn = el("button", {
    type: "button",
    class: "pill-btn insp-nsfw-btn is-safe",
    "aria-pressed": "true",
    title: "当前已一键屏蔽 18+/擦边内容，点击切换显示",
    onClick: () => handleTogglePlazaNsfw(),
  }, "🔞 已屏蔽擦边");

  const hiddenManageBtn = el("button", {
    type: "button",
    class: "pill-btn",
    title: "查看并管理已屏蔽的灵感",
    onClick: () => openHiddenInspirationsModal(),
  }, "已屏蔽");

  const syncFilterToolLabels = () => {
    nsfwToggleBtn.classList.toggle("is-safe", plazaHideNsfw);
    nsfwToggleBtn.classList.toggle("is-all", !plazaHideNsfw);
    nsfwToggleBtn.setAttribute("aria-pressed", plazaHideNsfw ? "true" : "false");
    nsfwToggleBtn.disabled = plazaPrefBusy;
    nsfwToggleBtn.textContent = plazaHideNsfw ? "🔞 已屏蔽擦边" : "🔞 显示全部";
    nsfwToggleBtn.title = plazaHideNsfw
      ? "当前已一键屏蔽 18+/擦边内容，点击切换显示"
      : "当前显示全部内容（含 18+/擦边），点击一键屏蔽";
    const cnt = plazaHiddenSet.size;
    hiddenManageBtn.textContent = cnt > 0 ? `已屏蔽 (${cnt})` : "已屏蔽";
  };

  filterTools.append(nsfwToggleBtn, hiddenManageBtn);

  const drawPricePills = () => {
    clear(pricePills);
    [
      ["all:latest", "最新上架"],
      ["all:popular", "热门解锁"],
      ["unlocked:latest", "我已解锁"],
      ["favorited:latest", "♥ 我收藏的"],
      ["mine:latest", "我发布的"],
    ].forEach(([val, lbl]) => {
      pricePills.appendChild(el("button", {
        type: "button",
        class: "pill-btn" + (viewState.plazaFilter === val ? " pill-accent" : ""),
        onClick: () => {
          viewState.plazaFilter = val;
          viewState.plazaWindowStart = 0;
          drawPricePills();
          loadPlaza();
        },
      }, lbl));
    });
  };
  drawPricePills();

  let debounce = null;
  searchIn.addEventListener("input", () => {
    clearTimeout(debounce);
    debounce = setTimeout(() => {
      viewState.plazaQ = searchIn.value.trim();
      viewState.plazaWindowStart = 0;
      loadPlaza();
    }, 200);
  });

  stage.appendChild(el("div", { class: "card row insp-plaza-banner", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "10px" } },
    el("div", { class: "col", style: { gap: "2px" } },
      el("strong", null, "社区灵感广场 · 看图选灵感，积分解锁完整提示词并一键做同款"),
      el("span", { class: "muted" }, "提示词统一采用 1~20 积分解锁（作者享 80% 积分分成），积分仅用于解锁收费提示词、付费画风与收费贴，不兑换生图额度。")
    ),
    el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => ctx.go("inspirations", { tab: "vault" }),
    }, "去分享我的提示词赚积分 →")
  ));
  stage.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "10px" } },
    el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", flex: "1", minWidth: "240px" } }, searchIn, pricePills),
    filterTools
  ));
  stage.appendChild(gridWrap);

  let plazaLoadSeq = 0;
  let plazaObserver = null;
  let plazaGridEl = null;
  let plazaFooterEl = null;
  let plazaSentinelEl = null;
  let plazaLoadedInWindow = 0;
  let plazaNextOffset = 0;
  let plazaHasMore = false;
  let plazaBackfillCount = 0;
  let plazaTotal = 0;
  let plazaLoadingMore = false;
  let plazaLastError = "";

  const showUndoHideToast = (id, title, onUndo) => {
    dismissUndoToast();
    const label = String(title || "该灵感").slice(0, 18);
    undoToastEl = el("div", { class: "insp-undo-toast", role: "status", "aria-live": "polite" },
      el("span", { class: "insp-undo-toast-text" }, `已屏蔽「${label}」`),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          dismissUndoToast();
          await onUndo?.(id);
        },
      }, "撤销"),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          dismissUndoToast();
          openHiddenInspirationsModal();
        },
      }, "已屏蔽列表")
    );
    document.body.appendChild(undoToastEl);
    undoToastTimer = setTimeout(dismissUndoToast, 5000);
  };

  const handleUnhidePlazaItem = async (id, { reload = true } = {}) => {
    const clean = String(id || "").trim();
    if (!clean) return;
    plazaHiddenSet.delete(clean);
    syncFilterToolLabels();
    try {
      const resp = await api("POST", `/api/site/inspirations/${encodeURIComponent(clean)}/unhide`, {});
      if (resp && resp.syncError) {
        toast("已在本地取消屏蔽，云端同步稍后重试");
      } else {
        pulseAnchor();
      }
      if (reload) loadPlaza();
    } catch (err) {
      plazaHiddenSet.add(clean);
      syncFilterToolLabels();
      toast(err?.message || "取消屏蔽失败");
    }
  };

  const openHiddenInspirationsModal = async () => {
    const wrap = el("div", { class: "col", style: { gap: "8px", maxHeight: "60vh", overflowY: "auto" } },
      el("p", { class: "muted" }, "正在加载已屏蔽列表…")
    );
    showModal("已屏蔽的灵感", wrap, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    ]);
    try {
      const res = await api("GET", "/api/site/inspirations/hidden?limit=60&offset=0");
      if (Array.isArray(res?.ids)) {
        plazaHiddenSet.clear();
        res.ids.forEach((x) => { if (x) plazaHiddenSet.add(String(x)); });
        syncFilterToolLabels();
      }
      const list = Array.isArray(res?.items) ? res.items : [];
      const siteBase = String(res?.siteBase || "https://handraw-style.com").replace(/\/+$/, "");
      clear(wrap);
      if (res?.localOnly && list.length > 0) {
        wrap.appendChild(el("p", { class: "muted", style: { fontSize: "12px", margin: "0 0 4px" } },
          isLoggedIn() ? "当前离线，仅展示本机已屏蔽记录。" : "当前未登录，屏蔽记录保存在本机，登录后将自动同步。"
        ));
      }
      if (!list.length) {
        wrap.appendChild(el("p", { class: "muted" }, "暂无已屏蔽的灵感。"));
        return;
      }
      list.forEach((entry) => {
        const eid = String(entry.id || entry.targetId || "").trim();
        const rawImg = String(entry.imageUrl || "");
        const thumbUrl = rawImg ? (/^https?:\/\//i.test(rawImg) ? rawImg : `${siteBase}/${rawImg.replace(/^\/+/, "")}`) : "";
        let rowEl = null;
        rowEl = el("div", { class: "insp-hidden-row" },
          thumbUrl
            ? bindRemoteImgRetry(
                el("img", { class: "insp-hidden-row-thumb", src: remoteThumb(thumbUrl, 160), alt: entry.title || "已屏蔽灵感", loading: "lazy", decoding: "async" }),
                { compact: true }
              )
            : el("div", { class: "insp-hidden-row-thumb insp-hidden-row-thumb-empty" }, "图"),
          el("div", { class: "insp-hidden-row-meta" },
            el("div", { class: "insp-hidden-row-title" }, entry.title || `灵感 #${eid.slice(0, 12)}`),
            el("div", { class: "insp-hidden-row-sub muted" },
              [entry.authorName ? `@${entry.authorName}` : "", entry.hiddenAt ? String(entry.hiddenAt).slice(0, 10) : ""].filter(Boolean).join(" · ")
            )
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async (e) => {
              e.currentTarget.disabled = true;
              await handleUnhidePlazaItem(eid, { reload: true });
              if (rowEl && rowEl.parentNode) rowEl.parentNode.removeChild(rowEl);
              if (!wrap.querySelector(".insp-hidden-row")) {
                clear(wrap);
                wrap.appendChild(el("p", { class: "muted" }, "暂无已屏蔽的灵感。"));
              }
            },
          }, "取消屏蔽")
        );
        wrap.appendChild(rowEl);
      });
    } catch (err) {
      clear(wrap);
      wrap.appendChild(el("p", { class: "muted" }, `读取失败：${err?.message || "网络异常"}`));
    }
  };

  const applyNsfwPreference = async (nextVal) => {
    const prev = plazaHideNsfw;
    plazaHideNsfw = Boolean(nextVal);
    plazaPrefBusy = true;
    syncFilterToolLabels();
    if (plazaHideNsfw && plazaGridEl) {
      plazaGridEl.querySelectorAll('[data-plaza-nsfw="1"]').forEach((node) => {
        if (node.parentNode) node.parentNode.removeChild(node);
      });
    }
    try {
      const resp = await api("POST", "/api/site/preferences/nsfw", { hideNsfw: plazaHideNsfw });
      if (resp && typeof resp.hideNsfw === "boolean") plazaHideNsfw = resp.hideNsfw;
      if (resp && resp.syncError) {
        toast("已在本地更新安全过滤，云端同步稍后重试");
      } else {
        pulseAnchor();
      }
      plazaMemoryCache.clear();
      loadPlaza();
    } catch (err) {
      plazaHideNsfw = prev;
      const msg = err?.message || "更新安全过滤失败";
      toast(/登录|401|未登录/i.test(msg) ? "请先登录手绘风账号后再关闭 18+ 屏蔽" : msg);
    } finally {
      plazaPrefBusy = false;
      syncFilterToolLabels();
    }
  };

  const handleTogglePlazaNsfw = () => {
    if (plazaPrefBusy) return;
    if (!plazaHideNsfw) {
      void applyNsfwPreference(true);
      return;
    }
    if (!isLoggedIn()) {
      toast("请先在「设置 → 账号」登录手绘风账号后再显示 18+ 内容");
      ctx.go("settings", { anchor: "settings-account" });
      return;
    }
    const body = el("p", { class: "muted", style: { lineHeight: "1.6", margin: "4px 0 8px" } },
      "关闭安全过滤后，社区灵感广场将展示已标记为 18+ 或擦边风格的作品。请确认你已满 18 周岁；你随时可以再次点击顶部按钮一键屏蔽。"
    );
    showModal("确认显示 18+ / 擦边内容", body, [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "保持屏蔽"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          closeModal();
          void applyNsfwPreference(false);
        },
      }, "我已满 18 周岁，确认显示"),
    ]);
  };

  async function loadPlaza() {
    const reqSeq = ++plazaLoadSeq;
    plazaObserver?.disconnect();
    plazaObserver = null;
    plazaGridEl = null;
    plazaFooterEl = null;
    plazaSentinelEl = null;
    plazaLoadedInWindow = 0;
    plazaNextOffset = 0;
    plazaHasMore = false;
    plazaBackfillCount = 0;
    plazaLoadingMore = false;
    plazaLastError = "";

    const [scope, sort] = String(viewState.plazaFilter || "all:latest").split(":");
    const personal = isPersonalScope(scope);
    const limit = INSP_BATCH_SIZE;
    const offset = 0;
    const qs = new URLSearchParams({ limit: String(limit), offset: String(offset), sort: sort || "latest" });
    if (viewState.plazaQ) qs.set("q", viewState.plazaQ);
    if (scope && scope !== "all") qs.set("pricing", scope);
    if (!personal) qs.set("hideNsfw", plazaHideNsfw ? "1" : "0");
    const cacheKey = qs.toString();

    const buildPlazaCardEl = (it, siteBase, onCacheMutated) => {
        const rawImg = it.imageUrl || "";
        const imgUrl = rawImg ? (/^https?:\/\//i.test(rawImg) ? rawImg : `${siteBase}/${rawImg.replace(/^\/+/, "")}`) : "";
        const price = Number(it.price || 0);
        const locked = Boolean(it.promptLocked);
        let liked = Boolean(it.liked);
        let likeCnt = Math.max(0, Number(it.likes ?? it.likeCount ?? 0));
        let favorited = Boolean(it.favorited || it.collected);
        let favCnt = Math.max(0, Number(it.favorites ?? it.favoriteCount ?? 0));

        const likeBtn = el("button", {
          type: "button",
          class: "insp-social-btn" + (liked ? " is-active" : ""),
          dataset: { role: "plaza-like", id: it.id },
          "aria-pressed": liked ? "true" : "false",
          title: liked ? "取消点赞" : "点赞这条灵感",
        }, `👍 ${likeCnt}`);
        const favBtn = el("button", {
          type: "button",
          class: "insp-social-btn" + (favorited ? " is-active" : ""),
          dataset: { role: "plaza-fav", id: it.id },
          "aria-pressed": favorited ? "true" : "false",
          title: favorited ? "取消收藏" : "收藏这条灵感",
        }, `${favorited ? "♥" : "♡"} ${favCnt}`);

        const syncPlazaSocial = () => {
          likeBtn.classList.toggle("is-active", liked);
          likeBtn.setAttribute("aria-pressed", liked ? "true" : "false");
          likeBtn.title = liked ? "取消点赞" : "点赞这条灵感";
          likeBtn.textContent = `👍 ${likeCnt}`;
          favBtn.classList.toggle("is-active", favorited);
          favBtn.setAttribute("aria-pressed", favorited ? "true" : "false");
          favBtn.title = favorited ? "取消收藏" : "收藏这条灵感";
          favBtn.textContent = `${favorited ? "♥" : "♡"} ${favCnt}`;
        };

        likeBtn.addEventListener("click", async (e) => {
          e.stopPropagation();
          if (likeBtn.disabled) return;
          const prevLiked = liked;
          const prevCnt = likeCnt;
          liked = !prevLiked;
          likeCnt = Math.max(0, prevCnt + (liked ? 1 : -1));
          it.liked = liked;
          it.likes = likeCnt;
          it.likeCount = likeCnt;
          syncPlazaSocial();
          likeBtn.disabled = true;
          try {
            const resp = await api("POST", "/api/site/interactions/like", {
              targetType: "inspiration",
              id: it.id,
              action: liked ? "set" : "unset",
            });
            if (resp && resp.likes != null) likeCnt = Number(resp.likes);
            if (resp && resp.liked != null) liked = Boolean(resp.liked);
            it.liked = liked;
            it.likes = likeCnt;
            it.likeCount = likeCnt;
            syncPlazaSocial();
            writePlazaCacheEntry(cacheKey, onCacheMutated?.());
            if (resp?.rewarded > 0) {
              toast(`👍 已点赞「${it.title || "灵感"}」！首次点赞激励 +${resp.rewarded} 积分`);
            }
          } catch (err) {
            liked = prevLiked;
            likeCnt = prevCnt;
            it.liked = prevLiked;
            it.likes = prevCnt;
            it.likeCount = prevCnt;
            syncPlazaSocial();
            const msg = err?.message || "点赞失败";
            toast(/登录|401|未登录/i.test(msg) ? "请先登录手绘风账号后再点赞" : msg);
          } finally {
            likeBtn.disabled = false;
          }
        });

        favBtn.addEventListener("click", async (e) => {
          e.stopPropagation();
          if (favBtn.disabled) return;
          const prevFav = favorited;
          const prevCnt = favCnt;
          favorited = !prevFav;
          favCnt = Math.max(0, prevCnt + (favorited ? 1 : -1));
          it.favorited = favorited;
          it.collected = favorited;
          it.favorites = favCnt;
          it.favoriteCount = favCnt;
          syncPlazaSocial();
          favBtn.disabled = true;
          try {
            const resp = await api("POST", "/api/site/collections/toggle", {
              bucket: "inspirations",
              id: it.id,
              title: it.title || it.id,
              action: favorited ? "set" : "unset",
            });
            if (resp && resp.favorites != null) favCnt = Number(resp.favorites);
            if (resp && resp.collected != null) favorited = Boolean(resp.collected);
            it.favorited = favorited;
            it.collected = favorited;
            it.favorites = favCnt;
            it.favoriteCount = favCnt;
            syncPlazaSocial();
            writePlazaCacheEntry(cacheKey, onCacheMutated?.());
            if (favorited) inkFeedback("已收藏", { icon: "heart", tone: "seal" });
            else pulseAnchor(null, "muted");
            if (String(viewState.plazaFilter || "").startsWith("favorited:") && !favorited) {
              loadPlaza();
            }
          } catch (err) {
            favorited = prevFav;
            favCnt = prevCnt;
            it.favorited = prevFav;
            it.collected = prevFav;
            it.favorites = prevCnt;
            it.favoriteCount = prevCnt;
            syncPlazaSocial();
            const msg = err?.message || "收藏失败";
            toast(/登录|401|未登录/i.test(msg) ? "请先登录手绘风账号后再收藏" : msg);
          } finally {
            favBtn.disabled = false;
          }
        });

        let cardEl = null;
        const hideBtn = !personal ? el("button", {
          type: "button",
          class: "insp-hide-btn",
          "aria-label": `不感兴趣，屏蔽 ${it.title || "此灵感"}`,
          title: "不感兴趣 / 屏蔽此图",
          onClick: async (e) => {
            e.preventDefault();
            e.stopPropagation();
            const iid = String(it.id || "").trim();
            if (!iid) return;
            plazaHiddenSet.add(iid);
            syncFilterToolLabels();
            if (cardEl && cardEl.parentNode) cardEl.parentNode.removeChild(cardEl);
            plazaLoadedInWindow = Math.max(0, plazaLoadedInWindow - 1);
            const curPayload = onCacheMutated?.();
            if (curPayload && Array.isArray(curPayload.items)) {
              curPayload.items = curPayload.items.filter((x) => String(x?.id || "") !== iid);
              writePlazaCacheEntry(cacheKey, curPayload);
            }
            renderPlazaFooter();
            showUndoHideToast(iid, it.title, (uid) => handleUnhidePlazaItem(uid, { reload: true }));
            try {
              const resp = await api("POST", `/api/site/inspirations/${encodeURIComponent(iid)}/hide`, {});
              if (resp && resp.syncError) {
                toast("已在本地屏蔽，云端同步稍后重试");
              }
            } catch (err) {
              plazaHiddenSet.delete(iid);
              syncFilterToolLabels();
              toast(err?.message || "屏蔽失败，请稍后重试");
              loadPlaza();
            }
          },
        }, "✕") : null;

        const thumbImgEl = imgUrl
          ? bindRemoteImgRetry(el("img", { class: "style-thumb", src: remoteThumb(imgUrl, 480), alt: it.title || "", loading: "lazy", decoding: "async" }))
          : null;

        cardEl = el("article", {
          class: "style-card insp-card",
          dataset: { plazaId: it.id, plazaNsfw: it.isNsfw ? "1" : "0" },
          onClick: () => {
            const natAr = (thumbImgEl && thumbImgEl.naturalWidth > 0 && thumbImgEl.naturalHeight > 0)
              ? (thumbImgEl.naturalWidth / thumbImgEl.naturalHeight)
              : (Number(it.aspectRatio) || 0);
            openInspirationRemixModal(it.id, ctx, {
              title: it.title,
              author: it.authorName || it.sourceAuthor || "",
              image: imgUrl,
              siteBase,
              originEl: thumbImgEl || cardEl,
              previewImgUrl: thumbImgEl?.currentSrc || thumbImgEl?.getAttribute("src") || "",
              aspectRatio: natAr > 0 ? natAr : undefined,
              onUnlocked: loadPlaza,
              onHiddenChanged: (hid, isHidden) => {
                if (isHidden) plazaHiddenSet.add(String(hid));
                else plazaHiddenSet.delete(String(hid));
                syncFilterToolLabels();
                plazaMemoryCache.clear();
                loadPlaza();
              },
            });
          },
        },
          hideBtn,
          thumbImgEl,
          el("div", { class: "style-body" },
            el("div", { class: "row", style: { justifyContent: "space-between", gap: "4px", flexWrap: "wrap" } },
              el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
                el("span", { class: "badge " + (locked ? "badge-accent" : "badge-ok") }, locked ? `🔒 ${price} 积分解锁` : `🔓 已解锁 (${price} 积分)`),
                it.isNsfw ? el("span", { class: "badge badge-nsfw" }, "18+") : null,
                (personal && (it.hidden || plazaHiddenSet.has(String(it.id)))) ? el("span", { class: "badge" }, "已屏蔽") : null
              ),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${it.unlockCount || 0} 解锁 · 💬 ${it.commentCount || 0}`)
            ),
            el("div", { class: "style-name", title: it.title }, it.title || "社区灵感"),
            it.promptPreview ? el("p", { class: "style-traits insp-excerpt" }, it.promptPreview) : null
          ),
          el("div", { class: "insp-social-bar" },
            el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 } }, it.authorName || it.sourceAuthor || "社区创作者"),
            el("div", { class: "insp-social-actions" }, likeBtn, favBtn)
          )
        );
        if (it.id) {
          let preheatTimer = null;
          const startPreheat = () => {
            if (preheatTimer) clearTimeout(preheatTimer);
            preheatTimer = setTimeout(() => {
              preheatTimer = null;
              if (!cardEl.isConnected) return;
              preheatInspirationDetail(it.id, { image: imgUrl, siteBase });
            }, 60);
          };
          const cancelPreheat = () => {
            if (preheatTimer) {
              clearTimeout(preheatTimer);
              preheatTimer = null;
            }
          };
          cardEl.addEventListener("pointerenter", startPreheat);
          cardEl.addEventListener("pointerleave", cancelPreheat);
          cardEl.addEventListener("focusin", startPreheat);
          cardEl.addEventListener("focusout", (e) => {
            if (!cardEl.contains(e.relatedTarget)) cancelPreheat();
          });
        }
        return cardEl;
    };

    const renderPlazaFooter = () => {
      if (!plazaFooterEl) return;
      clear(plazaFooterEl);
      plazaFooterEl.appendChild(buildInfiniteFeedFooter({
        loadedCount: Math.max(plazaLoadedInWindow, plazaNextOffset),
        total: plazaTotal,
        hasMore: plazaHasMore,
        loadingMore: plazaLoadingMore,
        lastError: plazaLastError,
        onLoadMore: loadNextPlazaBatch,
      }));
    };

    let activePlazaPayload = null;
    const loadNextPlazaBatch = async () => {
      if (plazaLoadingMore || !plazaGridEl || !gridWrap.isConnected) return;
      if (!plazaHasMore) {
        renderPlazaFooter();
        return;
      }
      plazaLoadingMore = true;
      plazaLastError = "";
      renderPlazaFooter();

      const reqOffset = plazaNextOffset;
      const nextQs = new URLSearchParams({ limit: String(INSP_BATCH_SIZE), offset: String(reqOffset), sort: sort || "latest" });
      if (viewState.plazaQ) nextQs.set("q", viewState.plazaQ);
      if (scope && scope !== "all") nextQs.set("pricing", scope);
      if (!personal) nextQs.set("hideNsfw", plazaHideNsfw ? "1" : "0");

      try {
        const nextRes = await api("GET", `/api/site/inspirations?${nextQs.toString()}`);
        if (reqSeq !== plazaLoadSeq || !gridWrap.isConnected || !plazaGridEl) return;
        const rawBatch = nextRes?.items || [];
        const nextItems = personal
          ? rawBatch
          : rawBatch.filter((it) => it && !plazaHiddenSet.has(String(it.id)) && (!plazaHideNsfw || !it.isNsfw));
        const nextSiteBase = (nextRes?.siteBase || activePlazaPayload?.siteBase || "https://handraw-style.com").replace(/\/+$/, "");
        plazaTotal = Number(nextRes?.total ?? plazaTotal);
        const respNextOff = Number(nextRes?.nextOffset);
        plazaNextOffset = Number.isFinite(respNextOff) && respNextOff >= reqOffset
          ? respNextOff
          : (reqOffset + rawBatch.length);
        const progressed = plazaNextOffset > reqOffset;
        plazaHasMore = progressed && (typeof nextRes?.hasMore === "boolean" ? nextRes.hasMore : plazaNextOffset < plazaTotal);
        if (nextItems.length > 0) {
          plazaGridEl.append(...nextItems.map((it) => buildPlazaCardEl(it, nextSiteBase, () => activePlazaPayload)));
          plazaLoadedInWindow += nextItems.length;
        }
      } catch (e) {
        if (reqSeq !== plazaLoadSeq || !gridWrap.isConnected) return;
        plazaLastError = e?.message || "网络异常";
      } finally {
        if (reqSeq === plazaLoadSeq && gridWrap.isConnected) {
          plazaLoadingMore = false;
          renderPlazaFooter();
          if (plazaLoadedInWindow < 8 && plazaHasMore && plazaBackfillCount < 2 && !plazaLastError) {
            plazaBackfillCount += 1;
            void loadNextPlazaBatch();
          }
        }
      }
    };

    const renderPlazaPayload = (res) => {
      activePlazaPayload = res;
      const siteBase = (res.siteBase || "https://handraw-style.com").replace(/\/+$/, "");
      const rawItems = res.items || [];
      const items = personal
        ? rawItems
        : rawItems.filter((it) => it && !plazaHiddenSet.has(String(it.id)) && (!plazaHideNsfw || !it.isNsfw));
      plazaTotal = Number(res.total ?? rawItems.length);
      plazaNextOffset = Number.isFinite(Number(res.nextOffset)) ? Number(res.nextOffset) : rawItems.length;
      plazaHasMore = typeof res.hasMore === "boolean" ? res.hasMore : plazaNextOffset < plazaTotal;
      plazaObserver?.disconnect();
      plazaObserver = null;
      clear(gridWrap);

      if (!items.length && !plazaHasMore) {
        gridWrap.appendChild(el("div", { class: "card col insp-empty" },
          el("h3", { style: { margin: 0 } }, "广场正在等待第一批灵感分享者！"),
          el("p", { class: "muted", style: { margin: "4px 0 8px" } }, "成为首批分享者：在「我的灵感库」分享 1 张好图和提示词，设置 1~20 积分解锁即可赚取 80% 创作者分成。"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => ctx.go("inspirations", { tab: "vault" }),
          }, "去分享第一条灵感 →")
        ));
        return;
      }

      plazaGridEl = masonry({ class: "insp-grid" }, items.map((it) => buildPlazaCardEl(it, siteBase, () => activePlazaPayload)));
      plazaLoadedInWindow = items.length;
      plazaSentinelEl = el("div", { class: "pp-feed-sentinel", "aria-hidden": "true" });
      plazaFooterEl = el("div", { class: "pp-feed-footer" });
      gridWrap.append(plazaGridEl, plazaSentinelEl, plazaFooterEl);
      renderPlazaFooter();
      plazaObserver = bindFeedSentinelObserver(plazaSentinelEl, gridWrap, loadNextPlazaBatch);
      if (plazaLoadedInWindow < 8 && plazaHasMore && plazaBackfillCount < 2) {
        plazaBackfillCount += 1;
        void loadNextPlazaBatch();
      }
    };

    const silentRefreshPlaza = async (baselinePayload) => {
      try {
        const fresh = await api("GET", `/api/site/inspirations?${qs.toString()}&refresh=1`);
        if (reqSeq !== plazaLoadSeq || !gridWrap.isConnected) return;
        writePlazaCacheEntry(cacheKey, fresh);
        if (plazaLoadedInWindow <= INSP_BATCH_SIZE && plazaPayloadSignature(fresh) !== plazaPayloadSignature(baselinePayload)) {
          renderPlazaPayload(fresh);
        }
      } catch {
        // Silent background refresh never interrupts cached view.
      }
    };

    const cached = readPlazaCacheEntry(cacheKey);
    if (cached) {
      renderPlazaPayload(cached);
      silentRefreshPlaza(cached);
      return;
    }

    clear(gridWrap);
    gridWrap.appendChild(el("p", { class: "muted" }, "正在加载社区灵感广场…"));
    try {
      const res = await api("GET", `/api/site/inspirations?${qs.toString()}`);
      if (reqSeq !== plazaLoadSeq || !gridWrap.isConnected) return;
      writePlazaCacheEntry(cacheKey, res);
      renderPlazaPayload(res);
      if (res?.cached) {
        silentRefreshPlaza(res);
      }
    } catch (e) {
      clear(gridWrap);
      const msg = e?.message || "网络异常";
      if (/灰度|内测|feature_not_enabled|403/i.test(msg)) {
        gridWrap.appendChild(el("div", { class: "card col insp-empty" },
          el("h3", { style: { margin: 0 } }, "🚦 社区灵感广场正在灰度内测中"),
          el("p", { class: "muted", style: { margin: "4px 0 8px", maxWidth: "500px" } },
            "当前社区广场按「管理员/运营 → 版主 → 指定内测网友 → 逐步放量」的节奏开放。你的「我的灵感库」（本地收集、Chrome 捕手、AI 整理与做同款）不受影响，可照常使用。"
          ),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => ctx.go("inspirations", { tab: "vault" }),
          }, "返回我的本地灵感库")
        ));
        return;
      }
      gridWrap.appendChild(el("div", { class: "card row muted" },
        `加载社区灵感广场失败：${msg}`,
        el("button", { type: "button", class: "btn btn-sm", onClick: loadPlaza }, "重试")
      ));
    }
  }

  try {
    const syncRes = await api("GET", "/api/site/inspirations/hidden?limit=1&merge=1");
    if (stage.isConnected && syncRes) {
      if (Array.isArray(syncRes.ids)) {
        plazaHiddenSet.clear();
        syncRes.ids.forEach((x) => { if (x) plazaHiddenSet.add(String(x)); });
      }
      if (typeof syncRes.hideNsfw === "boolean") {
        plazaHideNsfw = syncRes.hideNsfw;
      }
      syncFilterToolLabels();
    }
  } catch {
    // non-fatal: proceed with default safe filter & backend-side SQLite filtering
  }

  await loadPlaza();
}

async function renderEarningsTab(stage, ctx, goVault, { listenSWR = true, silent = false } = {}) {
  if (!silent && !getCachedApi("/api/site/creator-earnings")) {
    stage.appendChild(el("p", { class: "muted" }, "正在同步你的创作与积分收益…"));
  }
  try {
    const data = await api("GET", "/api/site/creator-earnings");
    if (!stage.isConnected) return;
    if (listenSWR) {
      let unsub = null;
      unsub = onEvent((msg) => {
        if (!stage.isConnected) {
          unsub?.();
          return;
        }
        if (msg?.type === "creator_earnings_updated" && viewState.tab === "earnings" && canSoftRefreshView()) {
          unsub?.();
          void renderEarningsTab(stage, ctx, goVault, { listenSWR: false, silent: true });
        }
      });
    }
    clear(stage);

    const publishedWorks = Number(data.publishedWorks ?? 0) || 0;
    const publishedInsps = Number(data.publishedInspirations ?? data.inspirationCount ?? 0) || 0;
    const publishedTotal = Number(data.publishedCount ?? (publishedWorks + publishedInsps)) || 0;
    const pendingPoints = Number(data.pendingPoints ?? data.pendingRoyaltyPoints ?? 0) || 0;
    const totalEarned = Number(data.totalEarned ?? data.totalEarnedPoints ?? data.totalPointsEarned ?? 0) || 0;

    const stats = [
      ["已分享灵感 / 作品", String(publishedTotal), publishedInsps || publishedWorks ? `灵感 ${publishedInsps} · 作品 ${publishedWorks}` : "公开或积分解锁"],
      ["被做同款总次数", String(Number(data.totalForks ?? 0) || 0), "每次有效同款 +2 积分"],
      ["被积分解锁次数", String(Number(data.totalUnlocks ?? 0) || 0), "作者享 80% 积分分成"],
      ["累计赚取积分", String(totalEarned), pendingPoints > 0 ? `含待结算 +${pendingPoints}` : "可用于解锁收费画风与提示词"],
    ];

    stage.appendChild(el("div", { class: "insp-stats-grid" },
      ...stats.map(([label, val, sub]) => el("div", { class: "card col insp-stat-card" },
        el("span", { class: "muted" }, label),
        el("strong", { class: "insp-stat-val" }, val),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, sub)
      ))
    ));

    stage.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "10px" } },
      el("div", { class: "col", style: { gap: "3px" } },
        el("strong", null, "积分生态说明"),
        el("span", { class: "muted" }, "灵感提示词统一采用 1~20 积分解锁（作者享 80% 分成），社区公开作品被做同款享 +2 积分/人。积分仅用于解锁收费提示词、付费画风与社区付费贴，不兑换生图额度。")
      ),
      el("button", { type: "button", class: "btn btn-primary btn-sm", onClick: goVault }, "去灵感库继续分享 →")
    ));

    const myItems = Array.isArray(data.items) ? data.items : (Array.isArray(data.inspirations) ? data.inspirations : []);
    if (myItems.length) {
      stage.appendChild(el("h2", { style: { fontSize: "15px", margin: "6px 0 0" } }, "我已分享的社区灵感"));
      const list = el("div", { class: "col", style: { gap: "8px" } });
      myItems.forEach((it) => {
        list.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", padding: "10px 14px" } },
          el("div", { class: "col", style: { gap: "2px" } },
            el("strong", null, it.title || "未命名灵感"),
            el("span", { class: "muted" }, `${it.price > 0 ? `积分解锁 ${it.price} 分 · ${it.unlockCount || 0} 人解锁` : `免费公开 · ${it.forkCount || 0} 人做同款`}`)
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openInspirationRemixModal(it.id, ctx, { title: it.title }),
          }, "查看详情")
        ));
      });
      stage.appendChild(list);
    }

    const events = Array.isArray(data.recentEvents) ? data.recentEvents : (Array.isArray(data.earnings) ? data.earnings : []);
    if (events.length) {
      stage.appendChild(el("h2", { style: { fontSize: "15px", margin: "6px 0 0" } }, "近期积分入账记录"));
      const evBox = el("div", { class: "card col", style: { gap: "8px" } });
      events.slice(0, 20).forEach((ev) => {
        const delta = Number(ev.delta ?? ev.amount ?? ev.points ?? 0);
        evBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", borderBottom: "1px solid var(--line)", paddingBottom: "6px" } },
          el("span", null, ev.note || ev.reason || ev.kind || "创作积分"),
          el("strong", { style: { color: "var(--ok)" } }, `+${delta} 积分`)
        ));
      });
      stage.appendChild(evBox);
    }
  } catch (e) {
    clear(stage);
    const needLogin = /登录|login|401/i.test(e?.message || "");
    stage.appendChild(el("div", { class: "card col insp-empty" },
      el("h3", { style: { margin: 0 } }, needLogin ? "登录后查看你的分享与积分收益" : "暂时无法拉取收益数据"),
      el("p", { class: "muted", style: { margin: "4px 0 8px" } }, needLogin ? "登录手绘风账号后，你分享的每一条灵感与获得的解锁分成、同款积分都会自动汇总在这里。" : (e?.message || "请稍后重试")),
      needLogin
        ? el("button", { type: "button", class: "btn btn-primary", onClick: () => ctx.go("settings", { anchor: "settings-account" }) }, "前往登录手绘风账号")
        : el("button", { type: "button", class: "btn", onClick: () => renderEarningsTab(stage, ctx, goVault) }, "重试")
    ));
  }
}
